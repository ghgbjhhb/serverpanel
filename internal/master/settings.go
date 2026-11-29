package master

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func defaultProbeAddresses(carrier string) string {
	var addresses []string
	for _, target := range proto.DefaultCarrierProbeTargets() {
		if target.Carrier == carrier {
			addresses = append(addresses, target.Address)
		}
	}
	return strings.Join(addresses, ",")
}

func carrierProbeTargets(s Settings) []proto.CarrierProbeTarget {
	var targets []proto.CarrierProbeTarget
	for _, entry := range []struct{ carrier, addresses string }{
		{"telecom", s.ProbeTelecom}, {"unicom", s.ProbeUnicom}, {"mobile", s.ProbeMobile},
	} {
		for _, address := range strings.Split(entry.addresses, ",") {
			address = strings.TrimSpace(address)
			if address != "" {
				targets = append(targets, proto.CarrierProbeTarget{Carrier: entry.carrier, Address: address})
			}
		}
	}
	return targets
}

func (a *App) ensureSettings() {
	var n int64
	a.DB.Model(&Settings{}).Count(&n)
	if n > 0 {
		return
	}
	if err := retrySQLiteWrite(func() error {
		return a.DB.Create(&Settings{CPUWarn: 90, MemWarn: 90, DiskWarn: 90, OfflineSec: 60, Timezone: DefaultTimezone}).Error
	}); err != nil {
		logHub("ensure settings: " + err.Error())
	}
}

// DefaultTimezone 全局显示时区默认值：上海（北京时间）。
const DefaultTimezone = "Asia/Shanghai"

// normalizeTimezone 入库/回显兜底：空或非法 IANA 名一律回默认，保证老数据与坏数据不炸展示层。
func normalizeTimezone(tz string) string {
	if tz == "" || len(tz) > 64 {
		return DefaultTimezone
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return DefaultTimezone
	}
	return tz
}

func (a *App) LoadSettings() Settings { return a.loadSettings() }

// loadSettings 带缓存读取：命中缓存零 DB 开销；PUT /settings 与 ensureSettings 写入缓存。
func (a *App) loadSettings() Settings {
	if p := a.settingsCache.Load(); p != nil {
		return *p
	}
	var s Settings
	if err := a.DB.First(&s).Error; err != nil {
		// 读失败（锁/损坏）绝不缓存默认值：一旦缓存了 ID=0 的 Settings，
		// 后续 put 会走 Save(INSERT) 造出第二行，且 ensureSettings 的重试
		// 被缓存短路永远无效。只在成功读取后才固定缓存。
		return Settings{CPUWarn: 90, MemWarn: 90, DiskWarn: 90, OfflineSec: 60, Timezone: DefaultTimezone}
	}
	normalizeSettings(&s)
	a.settingsCache.Store(&s)
	return s
}

func normalizeSettings(s *Settings) {
	if s.CPUWarn <= 0 {
		s.CPUWarn = 90
	}
	if s.MemWarn <= 0 {
		s.MemWarn = 90
	}
	if s.DiskWarn <= 0 {
		s.DiskWarn = 90
	}
	if s.OfflineSec <= 0 {
		s.OfflineSec = 60
	}
	if s.AlertStreak <= 0 {
		s.AlertStreak = 2
	}
	if s.CertWarnDays <= 0 {
		s.CertWarnDays = 30
	}
	s.Timezone = normalizeTimezone(s.Timezone)
	if strings.TrimSpace(s.ProbeTelecom) == "" {
		s.ProbeTelecom = defaultProbeAddresses("telecom")
	}
	if strings.TrimSpace(s.ProbeUnicom) == "" {
		s.ProbeUnicom = defaultProbeAddresses("unicom")
	}
	if strings.TrimSpace(s.ProbeMobile) == "" {
		s.ProbeMobile = defaultProbeAddresses("mobile")
	}
	// 过期的静默窗口视为无静默，避免缓存里残留历史时间。
	if s.MuteUntil != nil && !s.MuteUntil.After(time.Now()) {
		s.MuteUntil = nil
	}
}

func (a *App) handleGetSettings(c *gin.Context) {
	s := a.loadSettings()
	s.FrpsToken = maskToken(s.FrpsToken)
	s.SmtpPass = maskToken(s.SmtpPass)
	// Keep the flat Settings response for existing clients; add a read-only
	// flag derived from startup config (no DB schema change, PUT ignores it).
	body := gin.H{}
	if raw, err := json.Marshal(s); err == nil {
		_ = json.Unmarshal(raw, &body)
	}
	body["auto_upgrade_enabled"] = a.Cfg.AutoUpgrade
	c.JSON(200, body)
}

// maskToken 回显脱敏：只留首尾各 2 位，空不处理。
func maskToken(t string) string {
	if t == "" {
		return ""
	}
	if len(t) <= 6 {
		return "******"
	}
	return t[:2] + "******" + t[len(t)-2:]
}

func (a *App) handlePutSettings(c *gin.Context) {
	var in Settings
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	// 数值范围校验：非法阈值会导致告警永不触发；WebhookURL 防 SSRF 到内网。
	if in.CPUWarn < 1 || in.CPUWarn > 100 || in.MemWarn < 1 || in.MemWarn > 100 || in.DiskWarn < 1 || in.DiskWarn > 100 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "threshold must be 1-100"})
		return
	}
	if in.OfflineSec < 10 || in.OfflineSec > 3600 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "offline_sec must be 10-3600"})
		return
	}
	if in.AlertStreak < 1 || in.AlertStreak > 10 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "alert_streak must be 1-10"})
		return
	}
	if in.CertWarnDays < 1 || in.CertWarnDays > 365 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "cert_warn_days must be 1-365"})
		return
	}
	// 显示时区：空视为默认上海；非空必须为有效 IANA 名（time.LoadLocation 校验）。
	if in.Timezone == "" {
		in.Timezone = DefaultTimezone
	} else if _, err := time.LoadLocation(in.Timezone); err != nil || len(in.Timezone) > 64 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid timezone"})
		return
	}
	// 静默窗口：空/过去时间即取消静默；未来时间直接生效（上限 30 天防手滑）。
	if in.MuteUntil != nil {
		if in.MuteUntil.After(time.Now()) {
			if time.Until(*in.MuteUntil) > 30*24*time.Hour {
				c.JSON(http.StatusBadRequest, gin.H{"error": "mute window must be within 30 days"})
				return
			}
		} else {
			in.MuteUntil = nil
		}
	}
	if in.WebhookURL != "" {
		if err := validateWebhookURL(in.WebhookURL); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "webhook_url: " + err.Error()})
			return
		}
	}
	var err error
	if in.ProbeTelecom != "" {
		if in.ProbeTelecom, err = normalizeProbeAddresses("电信", in.ProbeTelecom); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	if in.ProbeUnicom != "" {
		if in.ProbeUnicom, err = normalizeProbeAddresses("联通", in.ProbeUnicom); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	if in.ProbeMobile != "" {
		if in.ProbeMobile, err = normalizeProbeAddresses("移动", in.ProbeMobile); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	cur := a.loadSettings()
	if cur.ID == 0 {
		a.ensureSettings()
		cur = a.loadSettings()
	}
	if cur.ID == 0 {
		c.JSON(500, gin.H{"error": "settings unavailable, db read failed"})
		return
	}
	cur.CPUWarn, cur.MemWarn, cur.DiskWarn = in.CPUWarn, in.MemWarn, in.DiskWarn
	cur.OfflineSec = in.OfflineSec
	cur.AlertStreak, cur.CertWarnDays, cur.MuteUntil = in.AlertStreak, in.CertWarnDays, in.MuteUntil
	cur.WebhookURL, cur.FrpsAddr = in.WebhookURL, in.FrpsAddr
	cur.Timezone = in.Timezone
	if in.ProbeTelecom != "" {
		cur.ProbeTelecom = in.ProbeTelecom
	}
	if in.ProbeUnicom != "" {
		cur.ProbeUnicom = in.ProbeUnicom
	}
	if in.ProbeMobile != "" {
		cur.ProbeMobile = in.ProbeMobile
	}
	cur.SmtpHost, cur.SmtpPort, cur.SmtpUser = in.SmtpHost, in.SmtpPort, in.SmtpUser
	cur.SmtpFrom, cur.NotifyMail, cur.LoginNotify = in.SmtpFrom, in.NotifyMail, in.LoginNotify
	// token 脱敏回显：空或含星号视为未修改，避免覆盖成掩码。
	if in.FrpsToken != "" && !strings.Contains(in.FrpsToken, "*") {
		cur.FrpsToken = in.FrpsToken
	}
	if in.SmtpPass != "" && !strings.Contains(in.SmtpPass, "*") {
		cur.SmtpPass = in.SmtpPass
	}
	if err := validateSMTP(&cur); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := retrySQLiteWrite(func() error { return a.DB.Save(&cur).Error }); err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	normalizeSettings(&cur)
	a.settingsCache.Store(&cur)
	go a.pushNetworkProbeConfigToAll()
	cur.FrpsToken = maskToken(cur.FrpsToken)
	cur.SmtpPass = maskToken(cur.SmtpPass)
	c.JSON(200, cur)
}

func normalizeProbeAddresses(label, raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		switch label {
		case "电信":
			return defaultProbeAddresses("telecom"), nil
		case "联通":
			return defaultProbeAddresses("unicom"), nil
		default:
			return defaultProbeAddresses("mobile"), nil
		}
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\r' || r == '\n'
	})
	if len(parts) == 0 || len(parts) > 12 {
		return "", errors.New(label + "探测目标需填写 1-12 个 IPv4 地址")
	}
	addresses := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		ip := net.ParseIP(strings.TrimSpace(part))
		if ip == nil || ip.To4() == nil {
			return "", errors.New(label + "探测目标必须是 IPv4 地址")
		}
		address := ip.To4().String()
		if !seen[address] {
			seen[address] = true
			addresses = append(addresses, address)
		}
	}
	if len(addresses) == 0 {
		return "", errors.New(label + "至少需要一个探测目标")
	}
	return strings.Join(addresses, ","), nil
}

func (a *App) handleMe(c *gin.Context) {
	uid, _ := c.Get("uid")
	var u User
	if err := a.DB.First(&u, uid).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"username": u.Username, "must_change": u.MustChange, "mfa_enabled": u.MFAEnabled})
}

func (a *App) handleChangePassword(c *gin.Context) {
	var in struct {
		Old string `json:"old"`
		New string `json:"new"`
		OTP string `json:"otp"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.New) < 8 || len(in.New) > 72 || in.New == in.Old {
		c.JSON(http.StatusBadRequest, gin.H{"error": "new password must differ and be 8–72 bytes"})
		return
	}
	u, ok := a.accountUser(c)
	if !ok {
		return
	}
	if !CheckPassword(u.PasswordHash, in.Old) {
		c.JSON(http.StatusForbidden, gin.H{"error": "old password wrong"})
		return
	}
	hash, err := HashPassword(in.New)
	if err != nil {
		c.JSON(500, gin.H{"error": "hash fail"})
		return
	}
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		if u.MFAEnabled {
			if err := consumeMFA(tx, u, in.OTP, true); err != nil {
				return err
			}
		}
		result := tx.Model(&User{}).Where("id = ? AND token_version = ?", u.ID, u.TokenVersion).Updates(map[string]any{
			"password_hash": hash, "must_change": false, "token_version": u.TokenVersion + 1,
			"mfa_pending": "", "mfa_pending_at": nil,
		})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return errMFAInvalid
		}
		return nil
	})
	if err != nil {
		c.JSON(403, gin.H{"error": "invalid verification code or account changed; retry"})
		return
	}
	u.TokenVersion++
	u.MustChange = false
	a.sessionResponse(c, u, nil)
}

// validateWebhookURL 仅允许公网 http/https，禁内网/凭据/非 http 协议（防 SSRF）。
func validateWebhookURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return errBadWebhookURL()
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errBadWebhookURL()
	}
	if u.User != nil {
		return errBadWebhookURL()
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil {
		if !ip.IsGlobalUnicast() || ip.IsLoopback() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
			return errBadWebhookURL()
		}
		return nil
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") {
		return errBadWebhookURL()
	}
	return nil
}

func errBadWebhookURL() error { return errWebhookBlocked }
