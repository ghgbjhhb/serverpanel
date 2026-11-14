package master

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ShareLink 终端"复制远程链接"：给 AI 助手用的临时命令执行凭证。
// 语义 = 可管理的一次性 ticket 放大版：绑定单机、有有效期、可限次数、可撤销、全审计。
//
// 安全要点（与 wsticket.go 同源）：
//   - URL 里只有 256bit 随机值，库里只存 sha256 hash；明文只在创建响应里返回一次。
//   - 命令只走 POST body，不走 GET query（防浏览器历史/反代日志/爬虫预取落盘）。
//   - 任何失败一律 404（过期/用完/撤销/不存在不区分，防枚举）。
//   - 审计与日志里绝不出现 token 明文（见 auditMiddleware 的 share 掩码分支）。
//   - 执行身份 = Agent 进程身份（多为 root），链接本身不携带任何系统凭证。
type ShareLink struct {
	ID         uint       `gorm:"primaryKey" json:"id"`
	ServerID   string     `gorm:"index;size:36" json:"server_id"`
	TokenHash  string     `gorm:"uniqueIndex;size:64" json:"-"`
	Label      string     `gorm:"size:128" json:"label"`
	CreatedBy  uint       `json:"created_by"`
	ExpiresAt  time.Time  `gorm:"index" json:"expires_at"`
	MaxUses    int        `gorm:"not null;default:0" json:"max_uses"` // 0 = 不限次数
	UsedCount  int        `gorm:"not null;default:0" json:"used_count"`
	LastUsedAt *time.Time `json:"last_used_at"`
	LastUsedIP string     `gorm:"size:64" json:"-"`
	RevokedAt  *time.Time `gorm:"index" json:"revoked_at"`
	CreatedAt  time.Time  `json:"created_at"`
}

const (
	// shareTTLMin/Max 创建时有效期上下限：最短 1 分钟，最长 24 小时。
	shareTTLMin = 60
	shareTTLMax = 86400
	// shareTokenBytes URL token 熵：32 字节。
	shareTokenBytes = 32
	// shareMaxScript 与一次性 exec 对齐：单命令 8KB。
	// SSE 总时长 = 执行超时(5..60s)+15s 收尾余量，按请求动态计算。
	shareMaxScript = 512 << 10
)

func shareTokenHash(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func newShareToken() (string, error) {
	var b [shareTokenBytes]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// shareNotFound 统一 404：过期/用完/撤销/不存在一律相同响应，防枚举。
func shareNotFound(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
}

// lookupShareLink 校验并返回有效链接；调用方须在执行业务前再做次数扣减（consumeShareUse）。
func (a *App) lookupShareLink(token string) (ShareLink, bool) {
	if token == "" {
		return ShareLink{}, false
	}
	var l ShareLink
	if err := a.DB.Where("token_hash = ?", shareTokenHash(token)).First(&l).Error; err != nil {
		return ShareLink{}, false
	}
	if l.RevokedAt != nil || time.Now().After(l.ExpiresAt) {
		return ShareLink{}, false
	}
	if l.MaxUses > 0 && l.UsedCount >= l.MaxUses {
		return ShareLink{}, false
	}
	return l, true
}

// consumeShareUse 原子扣一次使用次数；并发超用时返回 false（调用方回 404）。
func (a *App) consumeShareUse(id uint, maxUses int, ip string) bool {
	now := time.Now()
	q := a.DB.Model(&ShareLink{}).Where("id = ? AND revoked_at IS NULL AND expires_at > ?", id, now)
	if maxUses > 0 {
		q = q.Where("used_count < ?", maxUses)
	}
	r := q.Updates(map[string]any{
		"used_count":   gorm.Expr("used_count + 1"),
		"last_used_at": &now,
		"last_used_ip": truncateRunes(ip, 64),
	})
	return r.Error == nil && r.RowsAffected == 1
}

// handleCreateShareLink 建链接（authed）：明文 URL 只返回这一次，前端负责展示+复制。
func (a *App) handleCreateShareLink(c *gin.Context) {
	serverID := c.Param("id")
	var s Server
	if err := a.DB.Where("id = ?", serverID).First(&s).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return
	}
	var in struct {
		Label   string `json:"label"`
		TTL     int    `json:"ttl_seconds"`
		MaxUses int    `json:"max_uses"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	if in.TTL <= 0 {
		in.TTL = 3600
	}
	if in.TTL < shareTTLMin || in.TTL > shareTTLMax {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ttl_seconds must be 60..86400"})
		return
	}
	if in.MaxUses < 0 || in.MaxUses > 100000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "max_uses must be 0..100000 (0 = unlimited)"})
		return
	}
	raw, err := newShareToken()
	if err != nil {
		c.JSON(500, gin.H{"error": "token generation failed"})
		return
	}
	uid, _ := c.Get("uid")
	var createdBy uint
	if u, ok := uid.(uint); ok {
		createdBy = u
	}
	l := ShareLink{
		ServerID: serverID, TokenHash: shareTokenHash(raw),
		Label: truncateRunes(in.Label, 128), CreatedBy: createdBy,
		ExpiresAt: time.Now().Add(time.Duration(in.TTL) * time.Second),
		MaxUses:   in.MaxUses,
	}
	if err := a.DB.Create(&l).Error; err != nil {
		c.JSON(500, gin.H{"error": "create failed"})
		return
	}
	base := publicBase(c)
	c.Header("Cache-Control", "no-store")
	c.JSON(201, gin.H{
		"id": l.ID, "label": l.Label,
		"exec_url":   base + "/api/v1/s/" + raw + "/exec",
		"info_url":   base + "/api/v1/s/" + raw,
		"expires_at": l.ExpiresAt, "max_uses": l.MaxUses,
	})
}

// handleListShareLinks 链接列表（authed）：绝不返回 token 明文/hash。
func (a *App) handleListShareLinks(c *gin.Context) {
	var list []ShareLink
	a.DB.Where("server_id = ?", c.Param("id")).Order("created_at desc").Find(&list)
	c.JSON(200, gin.H{"links": list})
}

// handleRevokeShareLink 撤销（authed）：软删，正在跑的 SSE 下次心跳即断（会话级 stop 见 exec 端点）。
func (a *App) handleRevokeShareLink(c *gin.Context) {
	now := time.Now()
	r := a.DB.Model(&ShareLink{}).
		Where("id = ? AND server_id = ? AND revoked_at IS NULL", c.Param("linkID"), c.Param("id")).
		Update("revoked_at", &now)
	if r.Error != nil {
		c.JSON(500, gin.H{"error": "revoke failed"})
		return
	}
	if r.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

// handleShareInfo 公开：token 有效性探测（AI 先 GET 确认再 POST 命令），不执行任何命令。
func (a *App) handleShareInfo(c *gin.Context) {
	l, ok := a.lookupShareLink(c.Param("token"))
	if !ok {
		shareNotFound(c)
		return
	}
	var s Server
	name := l.ServerID
	if err := a.DB.Where("id = ?", l.ServerID).First(&s).Error; err == nil && s.Name != "" {
		name = s.Name
	}
	usesLeft := -1 // -1 = 不限
	if l.MaxUses > 0 {
		usesLeft = l.MaxUses - l.UsedCount
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{
		"server_id": l.ServerID, "server_name": name,
		"expires_at": l.ExpiresAt, "uses_left": usesLeft,
	})
}

// handleShareExec 公开：POST 命令 → SSE 实时回输出。
// 事件流：`event: chunk / data: {"data":"..."}` … `event: done / data: {"exit":0}`。
func (a *App) handleShareExec(c *gin.Context) {
	l, ok := a.lookupShareLink(c.Param("token"))
	if !ok {
		shareNotFound(c)
		return
	}
	var in struct {
		Command string `json:"command"`
		Timeout int    `json:"timeout_seconds"`
	}
	dec := json.NewDecoder(c.Request.Body)
	if err := dec.Decode(&in); err != nil {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid json: " + err.Error()})
		return
	}
	if strings.TrimSpace(in.Command) == "" {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing field: command"})
		return
	}
	if len(in.Command) > shareMaxScript {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusBadRequest, gin.H{"error": "command too long"})
		return
	}
	if len(in.Command) > 64<<10 && !a.agentSupports(l.ServerID, "extended_exec") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent upgrade required for scripts over 64KB"})
		return
	}
	// 超时可配 5..60s（缺省 30s），Agent 侧再钳一次；SSE 总DDL=执行超时+15s 收尾余量。
	timeout := 30
	if in.Timeout != 0 {
		if in.Timeout < 5 || in.Timeout > 600 {
			c.Header("Cache-Control", "no-store")
			c.JSON(http.StatusBadRequest, gin.H{"error": "timeout_seconds must be 5..600"})
			return
		}
		if in.Timeout > 60 && !a.agentSupports(l.ServerID, "extended_exec") {
			c.JSON(http.StatusBadRequest, gin.H{"error": "agent upgrade required for timeouts over 60s"})
			return
		}
		timeout = in.Timeout
	}
	// 旧 Agent 不懂 exec_stream（未知类型直接忽略）：不断 SSE 干等 40s，
	// 直接明示升级，避免 AI 对着超时干等。放扣次之前：没执行就不扣不审。
	if !a.hasCapability(l.ServerID, "exec_stream") {
		c.Header("Cache-Control", "no-store")
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent too old, please upgrade to 0.6.0+"})
		return
	}
	// 先扣次数：扣不上说明并发用完/刚过期，统一 404。
	if !a.consumeShareUse(l.ID, l.MaxUses, c.ClientIP()) {
		shareNotFound(c)
		return
	}
	// 审计只记 hash + 长度，与一次性 exec 口径一致，绝不记命令原文/token 明文。
	a.DB.Create(&AuditLog{UserID: l.CreatedBy, ServerID: l.ServerID,
		Action: "POST /s/:token/exec", Target: "/api/v1/s/****/exec",
		IP: c.ClientIP(), Status: "ok",
		Detail: "share exec sha=" + scriptHash(in.Command) + " len=" + strconv.Itoa(len(in.Command)),
		CreatedAt: time.Now()})

	session := "share-" + uuid.NewString()[:8]
	ch, unsub := a.Hub.SubscribeExec(session)
	defer unsub()
	if err := a.Hub.Send(l.ServerID, proto.CmdExecStream, map[string]any{
		"session": session, "op": "start", "script": in.Command, "timeout": timeout,
	}); err == errOffline {
		writeSSEErr(c, "agent offline")
		return
	} else if err != nil {
		writeSSEErr(c, "send fail")
		return
	}
	// 最后一个订阅者退出才让 Agent 停流：defer 里 unsub 后若无人订阅则补 stop。
	defer func() {
		if a.Hub.ExecSubCount(session) == 0 {
			_ = a.Hub.Send(l.ServerID, proto.CmdExecStream, map[string]any{"session": session, "op": "stop"})
		}
	}()

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store")
	c.Header("X-Accel-Buffering", "no")
	c.Status(200)
	flusher, _ := c.Writer.(http.Flusher)

	writeEvent := func(event string, payload any) bool {
		b, err := json.Marshal(payload)
		if err != nil {
			return false
		}
		_, _ = c.Writer.Write([]byte("event: " + event + "\n"))
		_, _ = c.Writer.Write([]byte("data: " + string(b) + "\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		return true
	}
	// 首帧即连通确认：AI 无需等命令输出就知道链路已建立。
	if !writeEvent("ready", gin.H{"session": session}) {
		return
	}

	deadline := time.Now().Add(time.Duration(timeout+15) * time.Second)
	for {
		timeout := time.Until(deadline)
		if timeout <= 0 {
			_ = a.Hub.Send(l.ServerID, proto.CmdExecStream, map[string]any{"session": session, "op": "stop"})
			writeEvent("done", gin.H{"exit": -1, "err": "share sse timeout"})
			return
		}
		select {
		case <-c.Request.Context().Done():
			// 调用方断开：defer 补 stop 杀 Agent 侧命令。
			return
		case <-time.After(timeout):
			_ = a.Hub.Send(l.ServerID, proto.CmdExecStream, map[string]any{"session": session, "op": "stop"})
			writeEvent("done", gin.H{"exit": -1, "err": "share sse timeout"})
			return
		case raw, ok := <-ch:
			if !ok {
				return
			}
			var p proto.ExecChunkPayload
			if err := json.Unmarshal(raw, &p); err != nil {
				continue
			}
			if p.Done {
				writeEvent("done", gin.H{
					"exit": p.Exit, "err": p.Err, "signal": p.Signal,
					"truncated": p.Truncated, "bytes": p.Bytes, "limit": p.Limit,
					"duration_ms": p.DurationMs,
				})
				return
			}
			if p.Data != "" {
				if !writeEvent("chunk", gin.H{"seq": p.Seq, "data": p.Data}) {
					return
				}
			}
		}
	}
}

// writeSSEErr Agent 不在线/下发失败时：仍以 SSE 语义回（AI 按流式解析只需一种解析器）。
func writeSSEErr(c *gin.Context, msg string) {
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store")
	c.Header("X-Accel-Buffering", "no")
	c.Status(200)
	_, _ = c.Writer.Write([]byte("event: done\n"))
	b, _ := json.Marshal(gin.H{"exit": -1, "err": msg})
	_, _ = c.Writer.Write([]byte("data: " + string(b) + "\n\n"))
}

// shareDBHandle 已移除：lookup/consume 均为 App 方法，直接用 a.DB。
// shareLimitBucket 公开 share 端口独立限流：30 次/分钟/IP+token前缀，防 token 爆破与滥用。
// 包级桶 + 测试可重置（同 loginIPBucket 模式）。
var shareLimitBucket = newBucket(30, time.Minute)

func shareLimitMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		tk := c.Param("token")
		key := c.ClientIP() + "|"
		if len(tk) >= 8 {
			key += tk[:8]
		}
		if !shareLimitBucket.allow(key) {
			c.Header("Cache-Control", "no-store")
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
			return
		}
		c.Next()
	}
}

// janitorShareLinks 定时清理过期/已撤销 30 天以上的链接行（由 janitor.go 常驻任务调用）。
func (a *App) janitorShareLinks() {
	cutoff := time.Now().Add(-30 * 24 * time.Hour)
	a.DB.Where("expires_at < ? OR (revoked_at IS NOT NULL AND revoked_at < ?)", cutoff, cutoff).
		Delete(&ShareLink{})
}
