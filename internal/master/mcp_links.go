package master

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type MCPLink struct {
	ID              uint       `gorm:"primaryKey" json:"id"`
	TokenHash       string     `gorm:"uniqueIndex;size:64" json:"-"`
	Label           string     `gorm:"size:128" json:"label"`
	Scope           string     `gorm:"size:16;default:full" json:"scope"`
	ProjectServerID string     `gorm:"size:36" json:"project_server_id,omitempty"`
	ProjectRoot     string     `gorm:"type:text" json:"project_root,omitempty"`
	CreatedBy       uint       `json:"created_by"`
	ExpiresAt       time.Time  `gorm:"index" json:"expires_at"`
	LastUsedAt      *time.Time `json:"last_used_at"`
	LastUsedIP      string     `gorm:"size:64" json:"-"`
	RevokedAt       *time.Time `gorm:"index" json:"revoked_at"`
	CreatedAt       time.Time  `json:"created_at"`
}

// 链接作用域：full 全量；debug 远程调试编程（去掉传输/部署管线）；readonly 只读巡检。
// 白名单按 tools/list 过滤 + tools/call 校验双重生效，对客户端零协议风险。
const (
	mcpScopeFull     = "full"
	mcpScopeDebug    = "debug"
	mcpScopeReadOnly = "readonly"
)

var mcpScopeTools = map[string][]string{
	mcpScopeProject: {"list_servers", "check_servers", "list_dir", "read_file_lines"},
	mcpScopeDebug: {
		"list_servers", "check_servers", "get_project_overview", "list_dir",
		"read_file_lines", "search_code", "edit_file_block", "write_file",
		"git_checkpoint", "check_job", "inspect_service", "execute_command",
	},
	mcpScopeReadOnly: {
		"list_servers", "check_servers", "get_project_overview", "list_dir",
		"read_file_lines", "search_code", "inspect_service", "check_job",
	},
}

func mcpValidScope(scope string) bool {
	switch scope {
	case mcpScopeFull, mcpScopeDebug, mcpScopeReadOnly, mcpScopeProject:
		return true
	}
	return false
}

func mcpLinkAllowed(link MCPLink, name string) bool {
	if link.Scope == mcpScopeFull {
		return true
	}
	set, ok := mcpScopeTools[link.Scope]
	if !ok {
		return false
	}
	for _, n := range set {
		if n == name {
			return true
		}
	}
	return false
}

type mcpSession struct {
	linkID  uint
	expires time.Time
}

func (a *App) mcpSessionSign(payload string) string {
	secret := a.Cfg.JWTSecret
	if secret == "" {
		secret = "server-panel-mcp-session"
	}
	mac := hmac.New(sha256.New, []byte("mcp-session:"+secret))
	_, _ = mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

func (a *App) mcpIssueSession(linkID uint) string {
	exp := time.Now().Add(24 * time.Hour).Unix()
	nonce := strings.ReplaceAll(uuid.NewString(), "-", "")
	body := fmt.Sprintf("%d.%d.%s", linkID, exp, nonce)
	return body + "." + a.mcpSessionSign(body)
}

func (a *App) mcpSessionValid(sessionID string, linkID uint) bool {
	if sessionID == "" {
		return true
	}
	parts := strings.Split(sessionID, ".")
	if len(parts) != 4 {
		return false
	}
	parsedLink, err1 := strconv.ParseUint(parts[0], 10, 64)
	exp, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil || uint(parsedLink) != linkID || time.Now().Unix() > exp {
		return false
	}
	body := parts[0] + "." + parts[1] + "." + parts[2]
	if !hmac.Equal([]byte(parts[3]), []byte(a.mcpSessionSign(body))) {
		return false
	}
	a.mcpSessionMu.Lock()
	defer a.mcpSessionMu.Unlock()
	if a.mcpSessions != nil {
		if revoked, ok := a.mcpSessions[sessionID]; ok {
			if time.Now().After(revoked.expires) {
				delete(a.mcpSessions, sessionID)
			}
			return false
		}
	}
	return true
}

func (a *App) handleMCPDelete(c *gin.Context) {
	link, ok := a.mcpLinkFromRequest(c)
	if !ok {
		mcpNotFound(c)
		return
	}
	id := c.GetHeader("Mcp-Session-Id")
	if !a.mcpSessionValid(id, link.ID) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	if id != "" {
		a.mcpSessionMu.Lock()
		if a.mcpSessions == nil {
			a.mcpSessions = make(map[string]mcpSession)
		}
		now := time.Now()
		for k, v := range a.mcpSessions {
			if now.After(v.expires) {
				delete(a.mcpSessions, k)
			}
		}
		a.mcpSessions[id] = mcpSession{linkID: link.ID, expires: now.Add(24 * time.Hour)}
		a.mcpSessionMu.Unlock()
	}
	c.Status(http.StatusNoContent)
}

const (
	mcpTTLMin    = 3600
	mcpTTLMax    = 10 * 365 * 24 * 3600
	mcpMaxScript = 512 << 10
	// JSON-RPC 批量与转义膨胀余量：write_file 内容按 8MB × 2 倍最坏转义膨胀留足。
	mcpMaxRequestBody = 16 << 20
	// write_file 单次内容上限（受请求体限制约束；更大的文件走 transfer_file）。
	mcpMaxWriteFile = 8 << 20
	// SSE 服务器→客户端流的最长存活时间，防止空闲连接与 goroutine 无限堆积。
	mcpSSEMaxLifetime = 10 * time.Minute
)

func (a *App) lookupMCPLink(token string) (MCPLink, bool) {
	var link MCPLink
	if token == "" || a.DB.Where("token_hash = ?", shareTokenHash(token)).First(&link).Error != nil {
		return MCPLink{}, false
	}
	if link.RevokedAt != nil || time.Now().After(link.ExpiresAt) || !mcpValidScope(link.Scope) {
		return MCPLink{}, false
	}
	return link, true
}

// mcpLinkFromRequest 凭证双轨：URL path token 优先（网页客户端"无认证"模式必用），
// 其次 Authorization: Bearer <token>（桌面/CLI 客户端可避免 token 进入 URL 与反代日志）。
func (a *App) mcpLinkFromRequest(c *gin.Context) (MCPLink, bool) {
	if link, ok := a.lookupMCPLink(c.Param("token")); ok {
		return link, true
	}
	if h := c.GetHeader("Authorization"); strings.HasPrefix(h, "Bearer ") {
		return a.lookupMCPLink(strings.TrimSpace(h[len("Bearer "):]))
	}
	return MCPLink{}, false
}

// mcpPublicURLBase 面板展示用的 MCP 链接前缀：反代到标准 443 时用 MCP_PUBLIC_BASE
// 覆盖，避免生成带非标端口的 URL（网页连接器对 443 最友好）。
func (a *App) mcpPublicURLBase(c *gin.Context) string {
	if a.Cfg.MCPPublicBase != "" {
		return strings.TrimRight(a.Cfg.MCPPublicBase, "/")
	}
	return publicBase(c) + "/api/v1/mcp"
}

func mcpNotFound(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
}

func (a *App) handleCreateMCPLink(c *gin.Context) {
	var in struct {
		Label           string `json:"label"`
		TTL             int    `json:"ttl_seconds"`
		Scope           string `json:"scope"`
		ProjectServerID string `json:"project_server_id"`
		ProjectRoot     string `json:"project_root"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	if in.TTL == 0 {
		in.TTL = 30 * 86400
	}
	if in.TTL < mcpTTLMin || in.TTL > mcpTTLMax {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ttl_seconds must be 3600..315360000"})
		return
	}
	scope := strings.TrimSpace(in.Scope)
	if scope == "" {
		scope = mcpScopeFull
	}
	if scope != mcpScopeFull && scope != mcpScopeDebug && scope != mcpScopeReadOnly && scope != mcpScopeProject {
		c.JSON(http.StatusBadRequest, gin.H{"error": "scope must be full, debug, readonly, or project"})
		return
	}
	if scope == mcpScopeProject {
		var target Server
		in.ProjectRoot = strings.TrimSpace(in.ProjectRoot)
		if a.DB.First(&target, "id = ?", in.ProjectServerID).Error != nil || len(in.ProjectRoot) > 4096 || !mcpAbsolutePath(in.ProjectRoot) || mcpWindowsPath(in.ProjectRoot) != strings.HasPrefix(strings.ToLower(target.OS), "windows") {
			c.JSON(400, gin.H{"error": "project scope requires a server and an absolute root on its filesystem"})
			return
		}
		if _, err := projectRelative(in.ProjectRoot, in.ProjectRoot); err != nil {
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}
	} else {
		in.ProjectServerID, in.ProjectRoot = "", ""
	}
	raw, err := newShareToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "token generation failed"})
		return
	}
	uid, _ := c.Get("uid")
	createdBy, _ := uid.(uint)
	link := MCPLink{
		TokenHash: shareTokenHash(raw), Label: truncateRunes(in.Label, 128), Scope: scope, CreatedBy: createdBy,
		ExpiresAt: time.Now().Add(time.Duration(in.TTL) * time.Second), ProjectServerID: in.ProjectServerID, ProjectRoot: in.ProjectRoot,
	}
	if link.Label == "" {
		link.Label = "MCP access"
	}
	if err := a.DB.Create(&link).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "create failed"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusCreated, gin.H{
		"id": link.ID, "label": link.Label, "scope": link.Scope, "expires_at": link.ExpiresAt,
		"mcp_url": a.mcpPublicURLBase(c) + "/" + raw,
	})
}

func (a *App) handleListMCPLinks(c *gin.Context) {
	var links []MCPLink
	if err := a.DB.Order("created_at desc").Find(&links).Error; err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "mcp links temporarily unavailable"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"links": links})
}

func (a *App) handleRevokeMCPLink(c *gin.Context) {
	now := time.Now()
	res := a.DB.Model(&MCPLink{}).Where("id = ? AND revoked_at IS NULL", c.Param("linkID")).Update("revoked_at", &now)
	if res.Error != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "revoke failed"})
		return
	}
	if res.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (a *App) handleMCPInfo(c *gin.Context) {
	link, ok := a.mcpLinkFromRequest(c)
	if !ok {
		mcpNotFound(c)
		return
	}
	if !a.mcpSessionValid(c.GetHeader("Mcp-Session-Id"), link.ID) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	// Streamable HTTP 规范：GET + Accept: text/event-stream 打开服务器→客户端 SSE 流。
	if strings.Contains(c.GetHeader("Accept"), "text/event-stream") {
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-store")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")
		c.Status(http.StatusOK)
		_, _ = c.Writer.Write([]byte(": connected\n\n"))
		c.Writer.Flush()
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		lifetime := time.NewTimer(mcpSSEMaxLifetime)
		defer lifetime.Stop()
		for {
			select {
			case <-c.Request.Context().Done():
				return
			case <-ticker.C:
				_, _ = c.Writer.Write([]byte(": ping\n\n"))
				c.Writer.Flush()
			case <-lifetime.C:
				// 规范允许服务器主动关闭 SSE 流，客户端按重连语义处理。
				return
			}
		}
	}
	// 规范要求：不带 SSE Accept 的 GET 必须 405（链接信息走面板内部 /mcp-links 接口）。
	c.Header("Allow", "POST, DELETE, GET")
	c.Header("Cache-Control", "no-store")
	c.Status(http.StatusMethodNotAllowed)
}
