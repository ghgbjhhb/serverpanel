package master

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// handleLogin username/password login, returns JWT.
func (a *App) handleLogin(c *gin.Context) {
	var in struct {
		Username  string `json:"username"`
		Password  string `json:"password"`
		OTP       string `json:"otp"`
		CaptchaID string `json:"captcha_id"`
		Captcha   string `json:"captcha"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	// App 装配后走 App 级 IP 桶（与 loginUser 同源配置）；仅未装配时退化到包级默认桶。
	var ipAllowed bool
	if a.limiters != nil {
		ipAllowed = a.limiters.loginIP.allow(c.ClientIP())
	} else {
		ipAllowed = loginAllow(c.ClientIP())
	}
	if !ipAllowed {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many attempts, retry in a minute"})
		return
	}
	if a.limiters != nil && !a.limiters.loginUser.allow("user:"+in.Username) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many attempts, retry in a minute"})
		return
	}
	// 失败 ≥3 次后必须附带有效验证码（防字典爆破；成功一次即清零，不锁死正常用户）。
	ip := c.ClientIP()
	if loginFailCount(ip, in.Username) >= captchaFailNeed && !consumeCaptcha(in.CaptchaID, in.Captcha) {
		recordLoginFail(ip, in.Username)
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "captcha required", "code": "captcha_required"})
		return
	}
	// OTP 多次失败锁定：第二因子是防爆破的最后一道，不能只靠图片验证码。
	if mfaLocked(in.Username, ip) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many verification attempts, locked for 15 minutes"})
		return
	}
	var u User
	if err := a.DB.Where("username = ?", in.Username).First(&u).Error; err != nil {
		// 不存在的用户名也跑一次完整 bcrypt：否则“用户不存在”回包明显更快，可定时枚举账号。
		CheckPassword(dummyPasswordHash, in.Password)
		recordLoginFail(ip, in.Username)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid credentials"})
		return
	}
	if u.Status != "active" || !CheckPassword(u.PasswordHash, in.Password) {
		recordLoginFail(ip, in.Username)
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid credentials"})
		return
	}
	if u.MFAEnabled && in.OTP == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "verification code required", "mfa_required": true})
		return
	}
	err := a.DB.Transaction(func(tx *gorm.DB) error {
		if u.MFAEnabled {
			if err := consumeMFA(tx, &u, in.OTP, true); err != nil {
				return err
			}
		}
		result := tx.Model(&User{}).Where("id = ? AND token_version = ? AND status = ?", u.ID, u.TokenVersion, "active").Update("last_login", time.Now())
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errMFAInvalid
		}
		return nil
	})
	if err != nil {
		recordLoginFail(ip, in.Username)
		if u.MFAEnabled && in.OTP != "" {
			recordMFAFail(in.Username, ip)
		}
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid credentials or verification code"})
		return
	}
	clearLoginFail(ip, in.Username)
	if u.MFAEnabled {
		clearMFAFail(in.Username, ip)
	}
	a.notifyLogin(u.Username, ip)
	a.sessionResponse(c, &u, gin.H{"username": u.Username})
}

// agentVersionAtLeast 比较 major.minor 是否 ≥ 最低要求（dev/无法解析一律 false）。
func agentVersionAtLeast(ver, min string) bool {
	var vmaj, vmin, mmaj, mmin int
	if _, err := fmt.Sscanf(strings.TrimSpace(ver), "%d.%d", &vmaj, &vmin); err != nil {
		return false
	}
	if _, err := fmt.Sscanf(strings.TrimSpace(min), "%d.%d", &mmaj, &mmin); err != nil {
		return false
	}
	return vmaj > mmaj || (vmaj == mmaj && vmin >= mmin)
}

// serverCapabilities 按 Agent 版本推导能力标记（返回给前端门控 UI/接口）。
func serverCapabilities(ver string) map[string]bool {
	return map[string]bool{
		"terminal": true, "exec": true, "logs": true,
		"log_stream":  agentVersionAtLeast(ver, "0.3.0"),
		"files":       agentVersionAtLeast(ver, "0.5.0"),
		"exec_stream": agentVersionAtLeast(ver, "0.6.0"),
	}
}

// hasCapability 服务端能力校验（旧 Agent 直接 400 并提示升级）。
func (a *App) hasCapability(serverID, cap string) bool {
	var s Server
	if err := a.DB.Select("id", "agent_version", "agent_features").Where("id = ?", serverID).First(&s).Error; err != nil {
		return false
	}
	return a.capabilitiesForServer(s)[cap]
}

// capabilityOf 返回服务器存在性与能力集。
func (a *App) capabilityOf(serverID string) (map[string]bool, bool) {
	var s Server
	if err := a.DB.Select("id", "agent_version", "agent_features").Where("id = ?", serverID).First(&s).Error; err != nil {
		return nil, false
	}
	return a.capabilitiesForServer(s), true
}

// handleCreateServer add server: ServerID + one-time token + install cmd.
func (a *App) handleCreateServer(c *gin.Context) {
	var in struct {
		Name  string   `json:"name"`
		Group string   `json:"group"`
		Note  string   `json:"note"`
		Tags  []string `json:"tags"`
	}
	_ = c.ShouldBindJSON(&in)
	if in.Name == "" {
		in.Name = "server-" + time.Now().Format("0102-1504")
	}
	id := uuid.NewString()
	raw, hash, err := NewInstallToken()
	if err != nil {
		c.JSON(500, gin.H{"error": "token fail"})
		return
	}
	srv := Server{ID: id, Name: in.Name, Group: in.Group, Note: in.Note, Tags: in.Tags, Status: "offline"}
	if err := a.DB.Create(&srv).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	exp := time.Now().Add(365 * 24 * time.Hour)
	if err := a.DB.Create(&AgentToken{ServerID: id, TokenHash: hash, ExpiresAt: &exp, CreatedAt: time.Now()}).Error; err != nil {
		_ = a.DB.Delete(&Server{}, "id = ?", id)
		c.JSON(500, gin.H{"error": "token persist failed; retry"})
		return
	}
	// install_cmd 含一次性 token：只返回一次，审计仅记 hash（见 auditMiddleware）。
	base := publicBase(c)
	c.JSON(200, gin.H{
		"server":              srv,
		"token":               raw,
		"install_cmd":         "curl -fsSL " + shellQuote(base+"/install-agent.sh") + " | bash -s -- --token " + shellQuote(raw) + " --server-id " + shellQuote(id) + " --master " + shellQuote(base),
		"install_cmd_windows": windowsInstallCommand(base, raw, id),
	})
}

func publicBase(c *gin.Context) string {
	// PublicBase 优先使用显式配置，避免信任 Host/X-Forwarded-Proto 头
	// 被投毒后拼出恶意升级/下载 URL（Host 头默认不可信）。
	if base := c.GetString("public_base"); base != "" {
		return base
	}
	// 只有中间件已判定直连 IP 为可信反代（trusted_proxy 标记）才采信
	// X-Forwarded-Proto，否则按直连 TLS 状态判定，防止 scheme 被伪造。
	scheme := "https"
	if c.Request.TLS == nil {
		scheme = "http"
	}
	if v, ok := c.Get("trusted_proxy"); ok {
		if trusted, _ := v.(bool); trusted {
			if p := c.GetHeader("X-Forwarded-Proto"); p != "" {
				scheme = p
			}
		}
	}
	return scheme + "://" + c.Request.Host
}

// handleListServers server cards.
func (a *App) handleListServers(c *gin.Context) {
	var list []Server
	q := a.DB.Omit("LastMetrics").Order("created_at desc")
	if g := c.Query("group"); g != "" {
		q = q.Where("group_name = ?", g)
	}
	if err := q.Find(&list).Error; err != nil {
		// A temporary SQLite error must not look like an empty fleet. The
		// frontend retains its last good snapshot on non-2xx responses.
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "server list temporarily unavailable"})
		return
	}
	probes := a.GetLatestProbes()
	out := make([]Server, 0, len(list))
	want := c.Query("status")
	for i := range list {
		a.fillLive(&list[i], false)
		if p, ok := probes[list[i].ID]; ok {
			list[i].Probes = p
		}
		if want != "" && list[i].Status != want {
			continue
		}
		out = append(out, list[i])
	}
	c.JSON(200, gin.H{"items": out})
}

// handleGetServer server detail incl. latest metrics snapshot.
func (a *App) handleGetServer(c *gin.Context) {
	var s Server
	if err := a.DB.Where("id = ?", c.Param("id")).First(&s).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	a.fillLive(&s, true)
	probes := a.GetLatestProbes()
	if p, ok := probes[s.ID]; ok {
		s.Probes = p
	}
	c.JSON(200, s)
}

func (a *App) handlePatchServer(c *gin.Context) {
	// 按 key 是否存在决定更新哪些字段：调用方可能只改其中一项
	//（如列表行内重命名只发 {name}），缺席的字段必须保持原值，
	//不能用零值覆盖掉分组/备注。
	var in map[string]any
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	getStr := func(key string) (string, bool) {
		v, ok := in[key]
		if !ok || v == nil {
			return "", false
		}
		s, _ := v.(string)
		return s, true
	}
	up := map[string]any{}
	if name, ok := getStr("name"); ok {
		name = strings.TrimSpace(name)
		if name == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "name required"})
			return
		}
		up["name"] = name
	}
	if group, ok := getStr("group"); ok {
		up["group_name"] = group
	}
	if note, ok := getStr("note"); ok {
		up["note"] = note
	}
	if raw, ok := in["tags"]; ok {
		encoded, err := json.Marshal(raw)
		var tags []string
		if err != nil || json.Unmarshal(encoded, &tags) != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "tags must be an array of strings"})
			return
		}
		up["tags"] = string(encoded)
	}
	if v, ok := in["traffic_limit_gb"]; ok && v != nil {
		switch val := v.(type) {
		case float64:
			if val >= 0 {
				up["traffic_limit_gb"] = val
			}
		case int:
			if val >= 0 {
				up["traffic_limit_gb"] = float64(val)
			}
		}
	}
	if v, ok := in["traffic_alert_pct"]; ok && v != nil {
		switch val := v.(type) {
		case float64:
			if val >= 10 && val <= 100 {
				up["traffic_alert_pct"] = int(val)
			}
		case int:
			if val >= 10 && val <= 100 {
				up["traffic_alert_pct"] = val
			}
		}
	}
	if v, ok := in["traffic_reset_day"]; ok && v != nil {
		var day int
		valid := true
		switch val := v.(type) {
		case float64:
			if val == math.Trunc(val) && val >= 1 && val <= 31 {
				day = int(val)
			} else {
				valid = false
			}
		case int:
			if val >= 1 && val <= 31 {
				day = val
			} else {
				valid = false
			}
		case json.Number:
			n, err := val.Int64()
			if err != nil || n < 1 || n > 31 {
				valid = false
			} else {
				day = int(n)
			}
		default:
			valid = false
		}
		if !valid {
			c.JSON(http.StatusBadRequest, gin.H{"error": "traffic_reset_day must be an integer 1-31"})
			return
		}
		up["traffic_reset_day"] = day
	}
	if v, ok := in["traffic_billing_mode"]; ok && v != nil {
		mode, ok := v.(string)
		if !ok {
			c.JSON(http.StatusBadRequest, gin.H{"error": "traffic_billing_mode must be a string"})
			return
		}
		if mode == "" {
			mode = "rx_tx"
		}
		if mode != "rx_tx" && mode != "tx" && mode != "max" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "traffic_billing_mode must be rx_tx, tx or max"})
			return
		}
		up["traffic_billing_mode"] = mode
	}
	if v, ok := in["traffic_offset_gb"]; ok && v != nil {
		var offset float64
		valid := true
		switch val := v.(type) {
		case float64:
			offset = val
		case int:
			offset = float64(val)
		case json.Number:
			n, err := val.Float64()
			if err != nil {
				valid = false
			} else {
				offset = n
			}
		default:
			valid = false
		}
		if !valid || math.IsNaN(offset) || math.IsInf(offset, 0) || offset < 0 || offset > 1e7 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "traffic_offset_gb must be a number in 0..1e7"})
			return
		}
		up["traffic_offset_gb"] = offset
	}
	if len(up) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "nothing to update"})
		return
	}
	_ = retrySQLiteWrite(func() error {
		return a.DB.Model(&Server{}).Where("id = ?", c.Param("id")).Updates(up).Error
	})
	if _, ok := up["traffic_limit_gb"]; ok {
		go a.CheckTrafficLimits()
	} else if _, ok := up["traffic_alert_pct"]; ok {
		go a.CheckTrafficLimits()
	} else {
		for _, k := range []string{"traffic_reset_day", "traffic_billing_mode", "traffic_offset_gb"} {
			if _, found := up[k]; found {
				go a.CheckTrafficLimits()
				break
			}
		}
	}
	var s Server
	if err := a.DB.Where("id = ?", c.Param("id")).First(&s).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	a.fillLive(&s, true)
	c.JSON(200, s)
}

func (a *App) fillLive(s *Server, full bool) {
	// 分模块下发回执：旧行 last_apply_by_kind 为空时映射留 nil（omitempty），
	// 前端可回退到 last_apply；JSON 损坏时忽略，不影响主流程。
	if s.LastApplyByKindJSON != "" {
		var records map[string]ApplyRecord
		if json.Unmarshal([]byte(s.LastApplyByKindJSON), &records) == nil && len(records) > 0 {
			s.LastApplyByKind = records
		}
	}
	if ac, ok := a.Hub.Get(s.ID); ok {
		s.Status = "online"
		t := ac.LastSeen()
		s.LastHeartbeat = &t
	} else if s.Status == "online" {
		s.Status = "offline"
	}
	s.Capabilities = a.capabilitiesForServer(*s)
	raw, ok := a.Hub.GetLive(s.ID)
	if !ok && s.LastMetrics != "" {
		raw = json.RawMessage(s.LastMetrics)
		ok = true
	}
	if !ok {
		return
	}
	if full {
		s.LastMetricsView = raw
		return
	}
	s.LastMetricsView = slimMetrics(raw)
}

func slimMetrics(raw json.RawMessage) json.RawMessage {
	var m proto.MetricsPayload
	if err := json.Unmarshal(raw, &m); err != nil {
		return raw
	}
	m.Procs = nil
	m.ServiceStatus = nil
	m.Disks = nil
	b, err := json.Marshal(m)
	if err != nil {
		return raw
	}
	return b
}

const metricsChartPoints = 360

func downsampleMetrics(rows []ServerMetric, max int) []ServerMetric {
	n := len(rows)
	if max <= 1 || n <= max {
		return rows
	}
	out := make([]ServerMetric, 0, max)
	for i := 0; i < max; i++ {
		idx := i * (n - 1) / (max - 1)
		out = append(out, rows[idx])
	}
	return out
}

// handleQueryMetrics history (range=1h/6h/24h/7d).
func (a *App) handleQueryMetrics(c *gin.Context) {
	now := time.Now()
	since := now.Add(-1 * time.Hour)
	switch c.Query("range") {
	case "6h":
		since = now.Add(-6 * time.Hour)
	case "24h":
		since = now.Add(-24 * time.Hour)
	case "7d":
		since = now.Add(-7 * 24 * time.Hour)
	}
	rows, err := a.queryMetricHistory(c.Param("id"), since, now)
	if err != nil {
		c.JSON(500, gin.H{"error": "历史指标查询失败"})
		return
	}
	c.JSON(200, gin.H{"items": rows})
}

// handleResetToken keeps the legacy route but requires explicit confirmation.
func (a *App) handleResetToken(c *gin.Context) {
	a.handleRotateToken(c)
}

// auditView 在原 AuditLog 全部字段之上附加操作人用户名（零破坏性兼容）。
type auditView struct {
	AuditLog
	Username string `json:"username,omitempty"`
}

// handleListAudit audit logs.
func (a *App) handleListAudit(c *gin.Context) {
	page, size := auditPage(c)
	q := a.DB.Order("id desc").Limit(size).Offset((page - 1) * size)
	countQ := a.DB.Model(&AuditLog{})
	if sid := c.Query("server_id"); sid != "" {
		q = q.Where("server_id = ?", sid)
		countQ = countQ.Where("server_id = ?", sid)
	}
	if act := c.Query("action"); act != "" {
		q = q.Where("action = ?", act)
		countQ = countQ.Where("action = ?", act)
	}
	var rows []AuditLog
	if err := q.Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "audit list unavailable"})
		return
	}
	var total int64
	if err := countQ.Count(&total).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "audit count unavailable"})
		return
	}
	// 批量查出涉及的 UserID -> Username，避免逐条查库（N+1）。
	names := map[uint]string{}
	if len(rows) > 0 {
		ids := make([]uint, 0, len(rows))
		seen := map[uint]bool{}
		for _, row := range rows {
			if row.UserID != 0 && !seen[row.UserID] {
				seen[row.UserID] = true
				ids = append(ids, row.UserID)
			}
		}
		if len(ids) > 0 {
			var users []User
			if err := a.DB.Select("id", "username").Where("id IN ?", ids).Find(&users).Error; err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "audit users unavailable"})
				return
			}
			for _, u := range users {
				names[u.ID] = u.Username
			}
		}
	}
	out := make([]auditView, 0, len(rows))
	for _, row := range rows {
		out = append(out, auditView{AuditLog: row, Username: names[row.UserID]})
	}
	c.JSON(200, gin.H{"items": out, "page": page, "size": size, "total": total})
}

// auditPage 分页参数：默认 1/100，上限 500。
func auditPage(c *gin.Context) (page, size int) {
	page, size = 1, 100
	if p := c.Query("page"); p != "" {
		if n, err := strconv.Atoi(p); err == nil && n > 0 && n <= 10000 {
			page = n
		}
	}
	if s := c.Query("size"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n > 0 && n <= 500 {
			size = n
		}
	}
	return page, size
}

// handleListBackups lists snapshots (create/download/restore in backups.go).
