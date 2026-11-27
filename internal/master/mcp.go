package master

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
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

func mcpLinkAllowed(link MCPLink, name string) bool {
	set, ok := mcpScopeTools[link.Scope]
	if !ok {
		return true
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
	if link.RevokedAt != nil || time.Now().After(link.ExpiresAt) {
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

type mcpRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type mcpServerView struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Group         string     `json:"group,omitempty"`
	Tags          []string   `json:"tags,omitempty"`
	IPv4          string     `json:"ipv4,omitempty"`
	IPv6          string     `json:"ipv6,omitempty"`
	OS            string     `json:"os,omitempty"`
	Arch          string     `json:"arch,omitempty"`
	AgentVersion  string     `json:"agent_version,omitempty"`
	Status        string     `json:"status"`
	LastHeartbeat *time.Time `json:"last_heartbeat,omitempty"`
}

type mcpExecResult struct {
	ServerID   string `json:"server_id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Completed  bool   `json:"completed"`
	Output     string `json:"output"`
	Exit       int    `json:"exit"`
	Err        string `json:"err,omitempty"`
	Signal     string `json:"signal,omitempty"`
	Truncated  bool   `json:"truncated"`
	Bytes      int    `json:"bytes,omitempty"`
	Limit      int    `json:"limit,omitempty"`
	DurationMs int64  `json:"duration_ms"`
}

func mcpRPCResultObj(id json.RawMessage, result any) gin.H {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return gin.H{"jsonrpc": "2.0", "id": id, "result": result}
}

func mcpRPCErrorObj(id json.RawMessage, code int, message string) gin.H {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	return gin.H{"jsonrpc": "2.0", "id": id, "error": gin.H{"code": code, "message": message}}
}

func mcpRPCResult(c *gin.Context, id json.RawMessage, result any) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, mcpRPCResultObj(id, result))
}

func mcpRPCError(c *gin.Context, id json.RawMessage, code int, message string) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, mcpRPCErrorObj(id, code, message))
}

// softWrapLongLines breaks ultra-long single lines (>maxRunes without \n) on UTF-8 rune boundaries
// so web AI clients rendering Markdown never stall the browser DOM thread.
func softWrapLongLines(input string, maxRunes int) string {
	if maxRunes <= 0 || len(input) <= maxRunes {
		return input
	}
	var b strings.Builder
	b.Grow(len(input) + len(input)/maxRunes)
	lineRunes := 0
	for _, r := range input {
		if r == '\n' {
			b.WriteRune(r)
			lineRunes = 0
			continue
		}
		if lineRunes >= maxRunes {
			b.WriteByte('\n')
			lineRunes = 0
		}
		b.WriteRune(r)
		lineRunes++
	}
	return b.String()
}

// 超过该体积时 content[0].text 只给摘要，完整 JSON 由 structuredContent 承载，
// 避免同一结果在响应里双份内联（规范建议的双轨保持，但为超大结果让路）。
const mcpTextInlineLimit = 256 << 10

func mcpToolResult(data any) gin.H {
	body, _ := json.Marshal(data)
	text := softWrapLongLines(string(body), 600)
	if len(body) > mcpTextInlineLimit {
		text = fmt.Sprintf("Structured result too large to inline (%d bytes); read structuredContent instead.", len(body))
	}
	return gin.H{
		"content":           []gin.H{{"type": "text", "text": text}},
		"structuredContent": data,
	}
}

// mcpToolError 工具自身执行失败按规范用 isError=true 标记（而非 JSON-RPC 错误），
// 客户端可统一判定失败，同时保留 structuredContent 供程序化读取。
func mcpToolError(id json.RawMessage, msg string) gin.H {
	return mcpRPCResultObj(id, gin.H{
		"isError":           true,
		"content":           []gin.H{{"type": "text", "text": "Error: " + msg}},
		"structuredContent": gin.H{"ok": false, "error": msg},
	})
}

func mcpReadOnlyAnnotations() gin.H {
	return gin.H{
		"readOnlyHint":    true,
		"destructiveHint": false,
		"idempotentHint":  true,
	}
}

// destructiveHint 保持 false：true 会让网页 AI 客户端对工具强制逐次审批，
// 面板的审批面在连接器会话层（见 mcp_protocol_test.go 的既定决策）。
func mcpMutatingAnnotations() gin.H {
	return gin.H{
		"readOnlyHint":    false,
		"destructiveHint": false,
		"idempotentHint":  false,
	}
}

func mcpToolDefinitions() []gin.H {
	return []gin.H{
		{
			"name":        "list_servers",
			"description": "List servers managed by this panel with their current online status, group, tags, and basic system information.",
			"inputSchema": gin.H{"type": "object", "properties": gin.H{}, "additionalProperties": false},
			"annotations": mcpReadOnlyAnnotations(),
		},
		{
			"name":        "check_servers",
			"description": "Check the current status of selected managed servers by server ID, name, IP, or group:/tag: selector.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_ids"}, "additionalProperties": false,
				"properties": gin.H{"server_ids": gin.H{"type": "array", "minItems": 1, "maxItems": 50, "items": gin.H{"type": "string"}}},
			},
			"annotations": mcpReadOnlyAnnotations(),
		},
		{
			"name":        "execute_command",
			"description": "Execute Bash commands on Linux or PowerShell commands on Windows. Each target runs in an independent one-shot process. Long-running commands (builds, installs, downloads, or timeout >20s) automatically switch to background mode and return job_id unless async=false is explicitly set.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_ids", "command"}, "additionalProperties": false,
				"properties": gin.H{
					"server_ids":      gin.H{"type": "array", "minItems": 1, "maxItems": 50, "items": gin.H{"type": "string"}},
					"command":         gin.H{"type": "string", "minLength": 1, "maxLength": mcpMaxScript},
					"cwd":             gin.H{"type": "string", "description": "Optional absolute working directory on target servers"},
					"timeout_seconds": gin.H{"type": "integer", "minimum": 5, "maximum": 600, "default": 30},
					"async":           gin.H{"type": "boolean", "description": "Run in background and return job IDs to poll with check_job; auto-enabled for heavy commands or timeout >20s."},
					"group_identical": gin.H{"type": "boolean", "default": true, "description": "When running on multiple servers, also return a grouped summary of identical outputs."},
				},
			},
			"annotations": mcpMutatingAnnotations(),
		},
		{
			"name":        "check_job",
			"description": "Get the state and incremental output of a background job or transfer. Pass next_offset from previous call as offset to read only new log bytes without repeating old output. Pass wait_seconds (max 30) to long-poll until the job finishes instead of returning immediately.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"job_id"}, "additionalProperties": false,
				"properties": gin.H{
					"job_id":       gin.H{"type": "string"},
					"offset":       gin.H{"type": "integer", "default": 0, "description": "Byte offset to read from (default 0; pass previous next_offset for incremental logs, or -1 for tail preview)"},
					"max_bytes":    gin.H{"type": "integer", "minimum": 1024, "maximum": 262144, "default": 32768, "description": "Maximum bytes to return per poll (default 32768)"},
					"wait_seconds": gin.H{"type": "integer", "minimum": 0, "maximum": 30, "default": 0, "description": "Long-poll: wait up to N seconds for the job to finish before returning (recommended for web clients)"},
				},
			},
			"annotations": mcpReadOnlyAnnotations(),
		},
		{
			"name":        "build_and_deploy",
			"description": "Build an artifact, transfer it, and schedule an independent service replacement with rollback. Use check_job to follow progress.",
			"inputSchema": gin.H{"type": "object", "required": []string{"build_server", "project_dir", "build_command", "artifact_path", "target_server", "target_path", "service"}, "additionalProperties": false, "properties": gin.H{"build_server": gin.H{"type": "string"}, "project_dir": gin.H{"type": "string"}, "build_command": gin.H{"type": "string"}, "artifact_path": gin.H{"type": "string"}, "target_server": gin.H{"type": "string"}, "target_path": gin.H{"type": "string"}, "service": gin.H{"type": "string"}, "health_command": gin.H{"type": "string"}, "timeout_seconds": gin.H{"type": "integer", "minimum": 5, "maximum": 600}}},
			"annotations": mcpMutatingAnnotations(),
		},
		{
			"name":        "get_project_overview",
			"description": "[Explore First] Inspect a project directory on a target server in one call: returns clean directory tree (ignoring .git, node_modules, __pycache__, .venv, dist, build), git status, and recent 5 commits.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_id", "project_dir"}, "additionalProperties": false,
				"properties": gin.H{
					"server_id":   gin.H{"type": "string", "description": "Target server UUID from list_servers"},
					"project_dir": gin.H{"type": "string", "description": "Absolute path to the project root directory"},
					"max_depth":   gin.H{"type": "integer", "minimum": 1, "maximum": 5, "default": 3},
				},
			},
			"annotations": mcpReadOnlyAnnotations(),
		},
		{
			"name":        "list_dir",
			"description": "List files and subdirectories in a directory on a target server using native file protocol (no shell overhead).",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_id", "path"}, "additionalProperties": false,
				"properties": gin.H{
					"server_id": gin.H{"type": "string", "description": "Target server UUID, name, or IP"},
					"path":      gin.H{"type": "string", "description": "Absolute directory path"},
				},
			},
			"annotations": mcpReadOnlyAnnotations(),
		},
		{
			"name":        "read_file_lines",
			"description": "Read a file on a target server with line numbers (1-indexed), or batch-read several files in one call via paths. Uses native chunked file protocol (supports files up to 32MB, up to 1500 lines per file). Prefer this over execute_command(cat/head/tail) for reading files.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_id"}, "additionalProperties": false,
				"properties": gin.H{
					"server_id":  gin.H{"type": "string"},
					"path":       gin.H{"type": "string", "description": "Absolute file path (single-file read)"},
					"paths":      gin.H{"type": "array", "maxItems": 20, "items": gin.H{"type": "string"}, "description": "Absolute file paths for batch read (use instead of path; the same line range applies to each file)"},
					"start_line": gin.H{"type": "integer", "minimum": 1, "default": 1},
					"end_line":   gin.H{"type": "integer", "minimum": 1, "default": 400},
				},
			},
			"annotations": mcpReadOnlyAnnotations(),
		},
		{
			"name":        "edit_file_block",
			"description": "[Preferred for Code Edits] Atomically replace one or multiple code blocks inside an existing file on a target server (supports single target_text/replacement_text or multi-block edits array, trailing-whitespace tolerant, files up to 32MB).",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_id", "path"}, "additionalProperties": false,
				"properties": gin.H{
					"server_id":        gin.H{"type": "string"},
					"path":             gin.H{"type": "string", "description": "Absolute file path"},
					"target_text":      gin.H{"type": "string", "description": "Exact existing snippet to match (when editing a single block)"},
					"replacement_text": gin.H{"type": "string", "description": "New snippet to replace target_text with"},
					"edits": gin.H{
						"type":        "array",
						"description": "Optional list of multiple non-overlapping replacements to apply atomically in one call",
						"items": gin.H{
							"type": "object", "required": []string{"target_text", "replacement_text"}, "additionalProperties": false,
							"properties": gin.H{
								"target_text":      gin.H{"type": "string"},
								"replacement_text": gin.H{"type": "string"},
							},
						},
					},
				},
			},
			"annotations": mcpMutatingAnnotations(),
		},
		{
			"name":        "write_file",
			"description": "Create, overwrite, or append to a file on a target server using native binary-safe chunked transfer (auto-creates parent directories, up to 8MB per call; use transfer_file for larger files).",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_id", "path", "content"}, "additionalProperties": false,
				"properties": gin.H{
					"server_id": gin.H{"type": "string"},
					"path":      gin.H{"type": "string", "description": "Absolute file path"},
					"content":   gin.H{"type": "string", "description": "Full UTF-8 file content (or chunk to append when append=true)"},
					"append":    gin.H{"type": "boolean", "default": false, "description": "If true, append content to existing file instead of overwriting"},
				},
			},
			"annotations": mcpMutatingAnnotations(),
		},
		{
			"name":        "search_code",
			"description": "Search for a text pattern or regex across files in a project directory on a target server, returning file paths, line numbers, and matching lines (up to 80 hits, long lines truncated).",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_id", "project_dir", "query"}, "additionalProperties": false,
				"properties": gin.H{
					"server_id":     gin.H{"type": "string"},
					"project_dir":   gin.H{"type": "string", "description": "Absolute path to project directory"},
					"query":         gin.H{"type": "string", "description": "Text or regex pattern to search"},
					"is_regex":      gin.H{"type": "boolean", "default": false},
					"file_glob":     gin.H{"type": "string", "description": "Optional filename glob filter, e.g. '*.go' or '*.vue'"},
					"context_lines": gin.H{"type": "integer", "minimum": 0, "maximum": 3, "default": 0},
				},
			},
			"annotations": mcpReadOnlyAnnotations(),
		},
		{
			"name":        "git_checkpoint",
			"description": "Manage Git safety snapshots in a project directory: 'status' checks working tree, 'checkpoint' commits all current changes as a restore point, 'diff' shows unstaged diff, 'rollback' resets hard to HEAD.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_id", "project_dir", "action"}, "additionalProperties": false,
				"properties": gin.H{
					"server_id":   gin.H{"type": "string"},
					"project_dir": gin.H{"type": "string", "description": "Absolute path to Git repository"},
					"action":      gin.H{"type": "string", "enum": []string{"status", "checkpoint", "diff", "rollback"}},
					"message":     gin.H{"type": "string", "description": "Optional commit message for checkpoint action"},
				},
			},
			"annotations": mcpMutatingAnnotations(),
		},
		{
			"name":        "transfer_file",
			"description": "Transfer a file or entire directory (up to 1GB, including compiled binaries) between any two managed servers or 'master' with 2MB parallel chunked streaming, resume support, and SHA256 verification. Directories and files >5MB automatically run in background unless async=false.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"src_server", "src_path", "dst_server", "dst_path"}, "additionalProperties": false,
				"properties": gin.H{
					"src_server":  gin.H{"type": "string", "description": "Source server UUID, name, IP, or 'master'"},
					"src_path":    gin.H{"type": "string", "description": "Absolute source file or directory path"},
					"dst_server":  gin.H{"type": "string", "description": "Destination server UUID, name, IP, or 'master'"},
					"dst_path":    gin.H{"type": "string", "description": "Absolute destination file or directory path"},
					"chmod":       gin.H{"type": "string", "description": "Optional octal mode on destination, e.g. '0755'"},
					"transfer_id": gin.H{"type": "string", "description": "Reuse the transfer ID to resume an interrupted transfer."},
					"async":       gin.H{"type": "boolean", "description": "Return a job ID immediately; use check_job for progress."},
				},
			},
			"annotations": mcpMutatingAnnotations(),
		},
		{
			"name":        "inspect_service",
			"description": "Quickly diagnose a systemd service, Docker container, or listening port on a server in one call (status + recent logs).",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_id", "target"}, "additionalProperties": false,
				"properties": gin.H{
					"server_id": gin.H{"type": "string", "description": "Target server UUID, name, or IP"},
					"target":    gin.H{"type": "string", "description": "Linux systemd unit, container name, or port; Windows service name, process name, or port"},
					"lines":     gin.H{"type": "integer", "minimum": 10, "maximum": 200, "default": 40},
				},
			},
			"annotations": mcpReadOnlyAnnotations(),
		},
	}
}

const mcpServerInstructions = "Server parameters accept UUID, server name, IPv4, group:<name>, tag:<name>, or 'master' (for transfer_file). For coding tasks: use get_project_overview, list_dir, and search_code (with optional file_glob) to explore; read_file_lines (up to 32MB, 1500 lines/call, accepts a paths array for batch reads) to inspect code; edit_file_block (supports single block or multi-block edits array, trailing-whitespace tolerant) for atomic edits with auto .bak and diff; write_file (supports append=true, up to 8MB per call) for creating/appending files; git_checkpoint to save/rollback snapshots; transfer_file (files or entire directories up to 1GB via parallel chunks with SHA256 verification) to sync code/binaries across servers; inspect_service to check systemd/docker/ports; and execute_command (with optional cwd) for builds and restarts. Long-running commands automatically switch to background mode—poll with check_job(job_id, offset=next_offset, wait_seconds=30) for incremental logs; wait_seconds long-polls so a single call returns as soon as the job finishes. Prefer standard paths (/opt, /srv, /var/log) and ps/ss over /proc/<pid>/cmdline or /root."

// handleMCPLegacySSE implements the MCP 2024-11-05 HTTP+SSE dual-endpoint handshake (GET /:token/sse)
// so legacy SSE web/desktop clients receive `event: endpoint` and stream JSON-RPC responses via SSE.
func (a *App) handleMCPLegacySSE(c *gin.Context) {
	token := c.Param("token")
	link, ok := a.mcpLinkFromRequest(c)
	if !ok {
		mcpNotFound(c)
		return
	}
	sessionID := a.mcpIssueSession(link.ID)
	msgCh := make(chan []byte, 64)
	a.mcpSSEMu.Lock()
	if a.mcpSSEStreams == nil {
		a.mcpSSEStreams = make(map[string]chan []byte)
	}
	a.mcpSSEStreams[sessionID] = msgCh
	a.mcpSSEMu.Unlock()
	defer func() {
		a.mcpSSEMu.Lock()
		delete(a.mcpSSEStreams, sessionID)
		a.mcpSSEMu.Unlock()
	}()

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)

	// legacy 客户端对相对 URI 解析不一致，给绝对地址最稳。
	endpoint := fmt.Sprintf("%s/api/v1/mcp/%s/messages?sessionId=%s", publicBase(c), token, sessionID)
	_, _ = fmt.Fprintf(c.Writer, "event: endpoint\ndata: %s\n\n", endpoint)
	c.Writer.Flush()

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-c.Request.Context().Done():
			return
		case <-ticker.C:
			_, _ = c.Writer.Write([]byte(": ping\n\n"))
			c.Writer.Flush()
		case payload := <-msgCh:
			_, _ = fmt.Fprintf(c.Writer, "event: message\ndata: %s\n\n", payload)
			c.Writer.Flush()
		}
	}
}

// handleMCPLegacyMessages handles POST /:token/messages for HTTP+SSE dual-endpoint MCP clients.
func (a *App) handleMCPLegacyMessages(c *gin.Context) {
	link, ok := a.mcpLinkFromRequest(c)
	if !ok {
		mcpNotFound(c)
		return
	}
	sessionID := strings.TrimSpace(c.Query("sessionId"))
	if sessionID == "" {
		sessionID = strings.TrimSpace(c.GetHeader("Mcp-Session-Id"))
	}
	a.mcpSSEMu.Lock()
	msgCh := a.mcpSSEStreams[sessionID]
	a.mcpSSEMu.Unlock()
	if msgCh == nil || !a.mcpSessionValid(sessionID, link.ID) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	rawBody, err := io.ReadAll(io.LimitReader(c.Request.Body, mcpMaxRequestBody))
	if err != nil {
		c.JSON(http.StatusBadRequest, mcpRPCErrorObj(nil, -32700, "invalid JSON-RPC request"))
		return
	}
	reqs, isBatch, ok := parseMCPRPCBatch(rawBody)
	if !ok {
		c.JSON(http.StatusBadRequest, mcpRPCErrorObj(nil, -32700, "invalid JSON-RPC request"))
		return
	}
	now := time.Now()
	a.DB.Model(&MCPLink{}).Where("id = ?", link.ID).Updates(map[string]any{"last_used_at": &now, "last_used_ip": truncateRunes(c.ClientIP(), 64)})

	var responses []gin.H
	for _, req := range reqs {
		resp, hasResp, _ := a.dispatchMCPRPC(c, req, link)
		if hasResp {
			responses = append(responses, resp)
		}
	}
	if len(responses) > 0 {
		var wire []byte
		if isBatch {
			wire, _ = json.Marshal(responses)
		} else {
			wire, _ = json.Marshal(responses[0])
		}
		select {
		case msgCh <- wire:
		default:
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "sse stream buffer full"})
			return
		}
	}
	c.Status(http.StatusAccepted)
}

func parseMCPRPCBatch(raw []byte) ([]mcpRPCRequest, bool, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, false, false
	}
	if trimmed[0] == '[' {
		var batch []mcpRPCRequest
		if err := json.Unmarshal(trimmed, &batch); err != nil || len(batch) == 0 || len(batch) > 50 {
			return nil, true, false
		}
		for _, item := range batch {
			if item.JSONRPC != "2.0" || item.Method == "" {
				return nil, true, false
			}
		}
		return batch, true, true
	}
	var single mcpRPCRequest
	if err := json.Unmarshal(trimmed, &single); err != nil || single.JSONRPC != "2.0" || single.Method == "" {
		return nil, false, false
	}
	return []mcpRPCRequest{single}, false, true
}

func (a *App) handleMCP(c *gin.Context) {
	link, ok := a.mcpLinkFromRequest(c)
	if !ok {
		mcpNotFound(c)
		return
	}
	rawBody, err := io.ReadAll(io.LimitReader(c.Request.Body, mcpMaxRequestBody))
	if err != nil {
		c.JSON(http.StatusBadRequest, mcpRPCErrorObj(nil, -32700, "invalid JSON-RPC request"))
		return
	}
	reqs, isBatch, ok := parseMCPRPCBatch(rawBody)
	if !ok {
		c.JSON(http.StatusBadRequest, mcpRPCErrorObj(nil, -32700, "invalid JSON-RPC request"))
		return
	}
	allInit := true
	for _, r := range reqs {
		if r.Method != "initialize" {
			allInit = false
			break
		}
	}
	if !allInit && !a.mcpSessionValid(c.GetHeader("Mcp-Session-Id"), link.ID) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	now := time.Now()
	a.DB.Model(&MCPLink{}).Where("id = ?", link.ID).Updates(map[string]any{"last_used_at": &now, "last_used_ip": truncateRunes(c.ClientIP(), 64)})

	var responses []gin.H
	for _, req := range reqs {
		resp, hasResp, newSessionID := a.dispatchMCPRPC(c, req, link)
		if newSessionID != "" {
			c.Header("Mcp-Session-Id", newSessionID)
		}
		if hasResp {
			responses = append(responses, resp)
		}
	}
	if len(responses) == 0 {
		c.Status(http.StatusAccepted)
		return
	}
	c.Header("Cache-Control", "no-store")
	if isBatch {
		c.JSON(http.StatusOK, responses)
		return
	}
	c.JSON(http.StatusOK, responses[0])
}

func (a *App) dispatchMCPRPC(c *gin.Context, req mcpRPCRequest, link MCPLink) (gin.H, bool, string) {
	switch req.Method {
	case "initialize":
		// 版本协商：请求版本在支持集合内则原样回显（兼容 2024-11-05 老 SSE 客户端），
		// 未知/更新版本回服务器最新版，由客户端决定是否接受。
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		version := strings.TrimSpace(params.ProtocolVersion)
		switch version {
		case "2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25":
		default:
			version = "2025-11-25"
		}
		sessionID := a.mcpIssueSession(link.ID)
		instructions := mcpServerInstructions
		if link.Scope == mcpScopeProject {
			instructions = "Read-only project access. Use list_servers for the allowed server ID and project_root, then list_dir and read_file_lines with absolute paths inside that root. No commands, writes, or transfers."
		}
		return mcpRPCResultObj(req.ID, gin.H{
			"protocolVersion": version,
			"capabilities":    gin.H{"tools": gin.H{"listChanged": false}},
			"serverInfo":      gin.H{"name": "server-panel-mcp", "version": MasterVersion},
			"instructions":    instructions,
		}), true, sessionID
	case "notifications/initialized", "notifications/cancelled":
		return nil, false, ""
	case "ping":
		return mcpRPCResultObj(req.ID, gin.H{}), true, ""
	case "tools/list":
		tools := make([]gin.H, 0, len(mcpToolDefinitions()))
		for _, t := range mcpToolDefinitions() {
			if name, _ := t["name"].(string); mcpLinkAllowed(link, name) {
				tools = append(tools, t)
			}
		}
		return mcpRPCResultObj(req.ID, gin.H{"tools": tools}), true, ""
	case "tools/call":
		return a.evalMCPToolCall(c, req, link), true, ""
	default:
		if strings.HasPrefix(req.Method, "notifications/") {
			return nil, false, ""
		}
		return mcpRPCErrorObj(req.ID, -32601, "method not found"), true, ""
	}
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func (a *App) resolveMCPServer(ref string) (string, string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", "", errors.New("server reference is required")
	}
	var srv Server
	if a.DB.Select("id", "name").Where("id = ?", ref).First(&srv).Error == nil {
		return srv.ID, srv.Name, nil
	}
	var exact []Server
	if err := a.DB.Select("id", "name").Where("name = ? OR ipv4 = ?", ref, ref).Find(&exact).Error; err != nil {
		return "", "", err
	}
	if len(exact) == 1 {
		return exact[0].ID, exact[0].Name, nil
	}
	if len(exact) > 1 {
		return "", "", fmt.Errorf("ambiguous server reference %q; use UUID", ref)
	}
	var all []Server
	if a.DB.Select("id", "name", "ipv4").Find(&all).Error == nil {
		low := strings.ToLower(ref)
		var matched []Server
		for _, s := range all {
			if strings.Contains(strings.ToLower(s.Name), low) {
				matched = append(matched, s)
			}
		}
		if len(matched) == 1 {
			return matched[0].ID, matched[0].Name, nil
		}
		if len(matched) > 1 {
			return "", "", fmt.Errorf("ambiguous server name %q matched %d servers; use exact name or UUID", ref, len(matched))
		}
	}
	return "", "", fmt.Errorf("server not found: %s", ref)
}

func (a *App) resolveMCPServerIDs(refs []string) ([]string, error) {
	out := make([]string, 0, len(refs))
	seen := make(map[string]bool)
	for _, r := range refs {
		if strings.HasPrefix(strings.ToLower(r), "group:") || strings.HasPrefix(strings.ToLower(r), "tag:") {
			parts := strings.SplitN(r, ":", 2)
			value := strings.TrimSpace(parts[1])
			if value == "" {
				return nil, fmt.Errorf("empty selector %q", r)
			}
			var servers []Server
			if err := a.DB.Select("id", "group_name", "tags").Find(&servers).Error; err != nil {
				return nil, err
			}
			matched := 0
			for _, server := range servers {
				match := strings.EqualFold(parts[0], "group") && (strings.EqualFold(value, "all") || strings.EqualFold(server.Group, value))
				for _, tag := range server.Tags {
					if strings.EqualFold(parts[0], "tag") && strings.EqualFold(tag, value) {
						match = true
					}
				}
				if match {
					matched++
					if !seen[server.ID] {
						out = append(out, server.ID)
						seen[server.ID] = true
					}
				}
			}
			if matched == 0 {
				return nil, fmt.Errorf("no servers match %q", r)
			}
			continue
		}
		id, _, err := a.resolveMCPServer(r)
		if err != nil {
			return nil, err
		}
		if !seen[id] {
			out = append(out, id)
			seen[id] = true
		}
	}
	if len(out) > 50 {
		return nil, errors.New("at most 50 servers may be selected")
	}
	return out, nil
}

func (a *App) mcpFileOp(serverID string, p proto.FileOpPayload) (*proto.FileOpResultPayload, error) {
	if _, ok := a.capabilityOf(serverID); !ok {
		return nil, errors.New("server not found")
	}
	if !a.hasCapability(serverID, "files") {
		return nil, errors.New("agent 0.5.0+ required for file operations")
	}
	payload := map[string]any{
		"op": p.Op, "path": p.Path, "path2": p.Path2, "content_b64": p.ContentB64,
	}
	if p.Offset != 0 {
		payload["offset"] = p.Offset
	}
	if p.Length != 0 {
		payload["length"] = p.Length
	}
	if p.Mode != 0 {
		payload["mode"] = p.Mode
	}
	trace, err := a.Hub.SendTrace(serverID, proto.CmdFileOp, payload)
	if errors.Is(err, errUnsupported) {
		return nil, fmt.Errorf("MCP file operations are unsupported on this agent: %w", err)
	}
	if err == errOffline {
		return nil, errors.New("agent offline")
	}
	if err == errPendingFull {
		return nil, errors.New("too many pending commands on agent")
	}
	if err != nil {
		return nil, errors.New("failed to send file op to agent")
	}
	defer a.Hub.Forget(trace)
	raw, ok := a.Hub.Wait(trace, fileOpWait)
	if !ok {
		return nil, errors.New("file operation timed out")
	}
	var res proto.FileOpResultPayload
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, errors.New("malformed agent file response")
	}
	if res.Status != "ok" {
		if res.Error != "" {
			return nil, errors.New(res.Error)
		}
		return nil, errors.New("file operation failed")
	}
	return &res, nil
}

const (
	mcpFileDirectChunk = 5 << 20  // 5MB native single-frame limit (base64 ~6.7MB < 8MB WS limit)
	mcpMaxEditableFile = 32 << 20 // 32MB max for read_file_lines / edit_file_block
)

func (a *App) mcpReadFileAll(serverID, filePath string) ([]byte, error) {
	if !a.agentSupports(serverID, "chunked_files") {
		res, err := a.mcpFileOp(serverID, proto.FileOpPayload{Op: "read", Path: filePath})
		if err != nil {
			return nil, err
		}
		return base64.StdEncoding.DecodeString(res.ContentB64)
	}
	st, err := a.mcpFileOp(serverID, proto.FileOpPayload{Op: "stat", Path: filePath})
	if err != nil {
		return nil, err
	}
	if !st.Exists {
		return nil, errors.New("file not found")
	}
	if st.IsDir {
		return nil, errors.New("target is a directory")
	}
	if st.Size > mcpMaxEditableFile {
		return nil, fmt.Errorf("file size (%d bytes) exceeds 32MB limit; use transfer_file or shell tools", st.Size)
	}
	if st.Size <= mcpFileDirectChunk {
		res, err := a.mcpFileOp(serverID, proto.FileOpPayload{Op: "read", Path: filePath})
		if err != nil {
			return nil, err
		}
		return base64.StdEncoding.DecodeString(res.ContentB64)
	}
	buf := make([]byte, 0, st.Size)
	for offset := int64(0); offset < st.Size; offset += mcpFileDirectChunk {
		length := int(min(int64(mcpFileDirectChunk), st.Size-offset))
		chunkRes, err := a.mcpFileOp(serverID, proto.FileOpPayload{
			Op:     "read_chunk",
			Path:   filePath,
			Offset: offset,
			Length: length,
		})
		if err != nil {
			return nil, err
		}
		part, err := base64.StdEncoding.DecodeString(chunkRes.ContentB64)
		if err != nil {
			return nil, errors.New("failed to decode file chunk")
		}
		buf = append(buf, part...)
	}
	return buf, nil
}

func (a *App) mcpWriteFileAll(serverID, filePath string, data []byte) error {
	if len(data) > mcpMaxEditableFile {
		return errors.New("content exceeds 32MB limit")
	}
	if len(data) <= mcpFileDirectChunk || !a.agentSupports(serverID, "chunked_files") {
		b64 := base64.StdEncoding.EncodeToString(data)
		_, err := a.mcpFileOp(serverID, proto.FileOpPayload{Op: "write", Path: filePath, ContentB64: b64})
		return err
	}
	tmp := filePath + ".mcp-write." + uuid.NewString()[:8]
	for offset := 0; offset < len(data); offset += mcpFileDirectChunk {
		end := min(len(data), offset+mcpFileDirectChunk)
		b64 := base64.StdEncoding.EncodeToString(data[offset:end])
		if _, err := a.mcpFileOp(serverID, proto.FileOpPayload{
			Op:         "write_at",
			Path:       tmp,
			Offset:     int64(offset),
			ContentB64: b64,
			Mode:       0644,
		}); err != nil {
			_, _ = a.mcpFileOp(serverID, proto.FileOpPayload{Op: "delete", Path: tmp})
			return err
		}
	}
	if _, err := a.mcpFileOp(serverID, proto.FileOpPayload{Op: "replace", Path: tmp, Path2: filePath}); err != nil {
		_, _ = a.mcpFileOp(serverID, proto.FileOpPayload{Op: "delete", Path: tmp})
		return err
	}
	return nil
}

var heavyMCPCommandKeywords = []string{
	"apt ", "apt-get ", "yum ", "dnf ", "apk ",
	"go build", "go test", "go mod ", "cargo build", "make", "cmake",
	"docker build", "docker pull", "docker compose", "docker-compose",
	"npm install", "npm ci", "npm run build", "pnpm ", "yarn ",
	"pip install", "pip3 install", "uv pip",
	"git clone", "wget ", "curl -o", "curl -O", "rsync ", "tar ", "unzip ", "certbot",
}

func shouldAutoAsyncCommand(command string, timeoutSec int) bool {
	if timeoutSec > 20 {
		return true
	}
	lower := strings.ToLower(command)
	for _, kw := range heavyMCPCommandKeywords {
		if strings.Contains(lower, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}

// applySingleBlockEdit performs an exact unique replacement, falling back to trailing-whitespace-tolerant
// line matching if exact match finds 0 occurrences.
func applySingleBlockEdit(normOrig, normTarget, normRepl string) (string, error) {
	count := strings.Count(normOrig, normTarget)
	if count == 1 {
		return strings.Replace(normOrig, normTarget, normRepl, 1), nil
	}
	if count > 1 {
		return "", fmt.Errorf("target_text matched %d places; include more surrounding lines to make it unique", count)
	}

	origLines := strings.Split(normOrig, "\n")
	targetLines := strings.Split(normTarget, "\n")
	if len(targetLines) == 0 || len(targetLines) > len(origLines) {
		return "", errors.New("target_text not found in file; use read_file_lines to verify exact text and indentation")
	}
	trimmedTarget := make([]string, len(targetLines))
	for i, l := range targetLines {
		trimmedTarget[i] = strings.TrimRight(l, " \t")
	}

	var matchStarts []int
	for i := 0; i <= len(origLines)-len(targetLines); i++ {
		matched := true
		for j := 0; j < len(targetLines); j++ {
			if strings.TrimRight(origLines[i+j], " \t") != trimmedTarget[j] {
				matched = false
				break
			}
		}
		if matched {
			matchStarts = append(matchStarts, i)
		}
	}
	if len(matchStarts) == 0 {
		return "", errors.New("target_text not found in file; use read_file_lines to verify exact text and indentation")
	}
	if len(matchStarts) > 1 {
		return "", fmt.Errorf("target_text matched %d places (ignoring trailing whitespace); include more surrounding lines to make it unique", len(matchStarts))
	}

	pos := matchStarts[0]
	replLines := strings.Split(normRepl, "\n")
	merged := make([]string, 0, len(origLines)-len(targetLines)+len(replLines))
	merged = append(merged, origLines[:pos]...)
	merged = append(merged, replLines...)
	merged = append(merged, origLines[pos+len(targetLines):]...)
	return strings.Join(merged, "\n"), nil
}

func (a *App) evalMCPToolCall(c *gin.Context, req mcpRPCRequest, link MCPLink) gin.H {
	var call struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &call); err != nil || call.Name == "" {
		return mcpRPCErrorObj(req.ID, -32602, "invalid tool call")
	}
	if !mcpLinkAllowed(link, call.Name) {
		return mcpRPCErrorObj(req.ID, -32602, "tool not available for this link (scope: "+link.Scope+")")
	}

	switch call.Name {
	case "list_servers":
		var servers []Server
		if err := a.DB.Omit("LastMetrics").Order("created_at desc").Find(&servers).Error; err != nil {
			return mcpRPCErrorObj(req.ID, -32603, "server list unavailable")
		}
		items := make([]mcpServerView, 0, len(servers))
		for i := range servers {
			if link.Scope == mcpScopeProject && servers[i].ID != link.ProjectServerID {
				continue
			}
			a.fillLive(&servers[i], false)
			items = append(items, mcpServerView{ID: servers[i].ID, Name: servers[i].Name, Group: servers[i].Group, Tags: servers[i].Tags, IPv4: servers[i].IPv4, IPv6: servers[i].IPv6, OS: servers[i].OS, Arch: servers[i].Arch, AgentVersion: servers[i].AgentVersion, Status: servers[i].Status, LastHeartbeat: servers[i].LastHeartbeat})
		}
		out := gin.H{"servers": items}
		if link.Scope == mcpScopeProject {
			out["project_root"] = link.ProjectRoot
		}
		return mcpRPCResultObj(req.ID, mcpToolResult(out))

	case "check_servers":
		var args struct {
			ServerIDs []string `json:"server_ids"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || len(args.ServerIDs) == 0 || len(args.ServerIDs) > 50 {
			return mcpRPCErrorObj(req.ID, -32602, "server_ids must contain 1..50 server IDs")
		}
		if link.Scope == mcpScopeProject {
			for _, id := range args.ServerIDs {
				if id != link.ProjectServerID {
					return mcpToolError(req.ID, "server is outside this project link")
				}
			}
		}
		ids, err := a.resolveMCPServerIDs(args.ServerIDs)
		if err != nil {
			return mcpRPCErrorObj(req.ID, -32602, err.Error())
		}
		items := make([]any, 0, len(ids))
		for _, id := range ids {
			var server Server
			if a.DB.Omit("LastMetrics").Where("id = ?", id).First(&server).Error != nil {
				items = append(items, gin.H{"id": id, "status": "not_found"})
				continue
			}
			a.fillLive(&server, false)
			items = append(items, mcpServerView{ID: server.ID, Name: server.Name, Group: server.Group, Tags: server.Tags, IPv4: server.IPv4, IPv6: server.IPv6, OS: server.OS, Arch: server.Arch, AgentVersion: server.AgentVersion, Status: server.Status, LastHeartbeat: server.LastHeartbeat})
		}
		return mcpRPCResultObj(req.ID, mcpToolResult(gin.H{"servers": items}))

	case "execute_command":
		var args struct {
			ServerIDs      []string `json:"server_ids"`
			Command        string   `json:"command"`
			Cwd            string   `json:"cwd"`
			Timeout        int      `json:"timeout_seconds"`
			Async          *bool    `json:"async"`
			GroupIdentical *bool    `json:"group_identical"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || len(args.ServerIDs) == 0 || len(args.ServerIDs) > 50 || strings.TrimSpace(args.Command) == "" || len(args.Command) > mcpMaxScript {
			return mcpRPCErrorObj(req.ID, -32602, "server_ids must contain 1..50 IDs and command must be 1..524288 bytes")
		}
		if args.Cwd != "" && !mcpAbsolutePath(args.Cwd) {
			return mcpRPCErrorObj(req.ID, -32602, "cwd must be an absolute path")
		}
		autoAsync := false
		runAsync := false
		if args.Async != nil {
			runAsync = *args.Async
		} else if shouldAutoAsyncCommand(args.Command, args.Timeout) {
			runAsync = true
			autoAsync = true
		}
		if args.Timeout == 0 && !runAsync {
			args.Timeout = 30
		}
		if (args.Timeout != 0 && args.Timeout < 5) || args.Timeout > 600 {
			return mcpRPCErrorObj(req.ID, -32602, "timeout_seconds must be 5..600")
		}
		resolvedIDs, rerr := a.resolveMCPServerIDs(args.ServerIDs)
		if rerr != nil {
			return mcpRPCErrorObj(req.ID, -32602, rerr.Error())
		}
		commands := make(map[string]string, len(resolvedIDs))
		windows := make(map[string]bool, len(resolvedIDs))
		for _, id := range resolvedIDs {
			windows[id] = a.mcpWindows(id)
			if windows[id] {
				if args.Cwd != "" && !mcpWindowsPath(args.Cwd) {
					return mcpRPCErrorObj(req.ID, -32602, "Windows cwd must be a drive-rooted path")
				}
				commands[id] = mcpWindowsCommandCwd(args.Command, args.Cwd)
				continue
			}
			if args.Cwd != "" && !strings.HasPrefix(args.Cwd, "/") {
				return mcpRPCErrorObj(req.ID, -32602, "Linux cwd must be absolute")
			}
			commands[id] = applyMCPCommandCwd(args.Command, args.Cwd)
		}
		if runAsync {
			jobTimeout := args.Timeout
			if autoAsync && jobTimeout == 0 {
				jobTimeout = 300
			}
			jobs := make([]gin.H, 0, len(resolvedIDs))
			var logs []AuditLog
			now := time.Now()
			for _, serverID := range resolvedIDs {
				var jobID string
				var err error
				if windows[serverID] {
					jobID, err = a.startWindowsMCPJob(serverID, commands[serverID], jobTimeout)
				} else {
					jobID, err = a.startMCPJob(c.Request.Context(), serverID, commands[serverID], jobTimeout, "")
				}
				if err != nil {
					jobs = append(jobs, gin.H{"server_id": serverID, "error": err.Error()})
					continue
				}
				jobs = append(jobs, gin.H{"server_id": serverID, "job_id": jobID})
				logs = append(logs, AuditLog{UserID: link.CreatedBy, ServerID: serverID, Action: "MCP async execute", Target: "/api/v1/mcp/****", IP: c.ClientIP(), Status: "ok", Detail: "sha=" + scriptHash(commands[serverID]), CreatedAt: now})
			}
			if len(logs) > 0 {
				_ = retrySQLiteWrite(func() error { return a.DB.Create(&logs).Error })
			}
			resp := gin.H{"jobs": jobs, "async": true}
			if autoAsync {
				resp["auto_async"] = true
				resp["note"] = "Command detected as long-running and automatically started in background to avoid HTTP timeouts. Poll with check_job(job_id, offset=0)."
			}
			return mcpRPCResultObj(req.ID, mcpToolResult(resp))
		}
		for _, serverID := range resolvedIDs {
			if (len(commands[serverID]) > 64<<10 || args.Timeout > 60) && !a.agentSupports(serverID, "extended_exec") {
				return mcpRPCErrorObj(req.ID, -32602, "agent upgrade required for long scripts or timeouts")
			}
		}
		results := make([]mcpExecResult, len(resolvedIDs))
		logs := make([]AuditLog, len(resolvedIDs))
		var wg sync.WaitGroup
		for i, serverID := range resolvedIDs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i] = a.runMCPCommandForOS(c.Request.Context(), serverID, commands[serverID], args.Timeout, windows[serverID])
				status := "ok"
				if results[i].Status != "completed" {
					status = "fail"
				}
				logs[i] = AuditLog{UserID: link.CreatedBy, ServerID: serverID, Action: "MCP execute_command", Target: "/api/v1/mcp/****", IP: c.ClientIP(), Status: status, Detail: "sha=" + scriptHash(commands[serverID]) + " len=" + strconv.Itoa(len(commands[serverID])), CreatedAt: time.Now()}
			}()
		}
		wg.Wait()
		if len(logs) > 0 {
			_ = retrySQLiteWrite(func() error { return a.DB.Create(&logs).Error })
		}
		out := gin.H{"results": results}
		groupIdentical := args.GroupIdentical == nil || *args.GroupIdentical
		if groupIdentical && len(results) > 1 {
			out["summary"] = summarizeMCPExecResults(results)
		}
		return mcpRPCResultObj(req.ID, mcpToolResult(out))

	case "check_job":
		var args struct {
			JobID       string `json:"job_id"`
			Offset      int64  `json:"offset"`
			MaxBytes    int    `json:"max_bytes"`
			WaitSeconds int    `json:"wait_seconds"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.JobID == "" {
			return mcpRPCErrorObj(req.ID, -32602, "job_id required")
		}
		wait := args.WaitSeconds
		if wait < 0 {
			wait = 0
		}
		if wait > 30 {
			wait = 30
		}
		deadline := time.Now().Add(time.Duration(wait) * time.Second)
		for {
			res := a.checkMCPJob(c.Request.Context(), args.JobID, args.Offset, args.MaxBytes)
			// 仅当 ok 显式为 false 时才是失败；transfer 快照/磁盘记录不带 ok 键，
			// 属于合法的 running/completed 状态，不能误判。
			if okv, has := res["ok"].(bool); has && !okv {
				return mcpToolError(req.ID, fmt.Sprint(res["error"]))
			}
			state, _ := res["state"].(string)
			if state != "running" || wait == 0 || !time.Now().Before(deadline) {
				return mcpRPCResultObj(req.ID, mcpToolResult(res))
			}
			sleep := 2 * time.Second
			if !time.Now().Add(sleep).Before(deadline) {
				sleep = time.Until(deadline)
				if sleep < 100*time.Millisecond {
					sleep = 100 * time.Millisecond
				}
			}
			select {
			case <-c.Request.Context().Done():
				return mcpToolError(req.ID, "request cancelled")
			case <-time.After(sleep):
			}
		}

	case "build_and_deploy":
		var args mcpDeployRequest
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.BuildServer == "" || args.TargetServer == "" || args.Service == "" || strings.TrimSpace(args.BuildCommand) == "" || len(args.BuildCommand) > mcpMaxScript || !strings.HasPrefix(args.ProjectDir, "/") || !strings.HasPrefix(args.ArtifactPath, "/") || !strings.HasPrefix(args.TargetPath, "/") {
			return mcpRPCErrorObj(req.ID, -32602, "build server, paths, command, target and service are required")
		}
		targetID, _, err := a.resolveMCPServer(args.TargetServer)
		if err != nil {
			return mcpRPCErrorObj(req.ID, -32602, err.Error())
		}
		id, deployID := uuid.NewString(), uuid.NewString()
		state := &mcpTransferState{state: "running"}
		a.mcpTransferMu.Lock()
		a.mcpTransfers[id] = state
		a.mcpTransferMu.Unlock()
		a.recordTask("transfer."+id, "deploy", targetID)
		userID, clientIP := link.CreatedBy, c.ClientIP()
		go func() {
			result := a.runMCPDeploy(context.Background(), args, id, deployID, state)
			finishMCPTransfer(state, result)
			state.persist(id, true)
			a.updateTask("transfer."+id, state.snapshot(id))
			status := "fail"
			if result["ok"] == true {
				status = "ok"
			}
			a.DB.Create(&AuditLog{UserID: userID, ServerID: args.TargetServer, Action: "MCP build_and_deploy", Target: args.TargetPath, IP: clientIP, Status: status, Detail: "sha=" + scriptHash(args.BuildCommand), CreatedAt: time.Now()})
		}()
		return mcpRPCResultObj(req.ID, mcpToolResult(gin.H{"job_id": "transfer." + id, "deploy_job_id": targetID + "." + deployID, "state": "running"}))

	case "get_project_overview":
		var args struct {
			ServerID   string `json:"server_id"`
			ProjectDir string `json:"project_dir"`
			MaxDepth   int    `json:"max_depth"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || !mcpAbsolutePath(args.ProjectDir) {
			return mcpRPCErrorObj(req.ID, -32602, "server_id and absolute project_dir are required")
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			return mcpRPCErrorObj(req.ID, -32602, rerr.Error())
		}
		args.ServerID = resolvedSrvID
		if args.MaxDepth < 1 || args.MaxDepth > 5 {
			args.MaxDepth = 3
		}
		qDir := shellSingleQuote(args.ProjectDir)
		cmd := fmt.Sprintf("if [ ! -d %s ]; then echo \"ERROR: directory not found\"; exit 1; fi\n"+
			"echo \"=== FILE TREE (depth <= %d) ===\"\n"+
			"cd %s && find . -maxdepth %d \\( -name .git -o -name node_modules -o -name __pycache__ -o -name .venv -o -name venv -o -name dist -o -name build -o -name .next \\) -prune -o -print | sort | head -n 250\n"+
			"echo \"\"\n"+
			"echo \"=== GIT STATUS & RECENT COMMITS ===\"\n"+
			"if [ -d %s/.git ] || git -C %s rev-parse --is-inside-work-tree >/dev/null 2>&1; then\n"+
			"  git -C %s status -s\n"+
			"  echo \"--- Recent Logs ---\"\n"+
			"  git -C %s log -n 5 --oneline 2>/dev/null || true\n"+
			"else\n"+
			"  echo \"(not a git repository)\"\n"+
			"fi", qDir, args.MaxDepth, qDir, args.MaxDepth, qDir, qDir, qDir, qDir)
		windows := a.mcpWindows(args.ServerID)
		if windows {
			cmd = mcpWindowsOverview(args.ProjectDir, args.MaxDepth)
		}
		res := a.runMCPCommandForOS(c.Request.Context(), args.ServerID, cmd, 20, windows)
		return mcpRPCResultObj(req.ID, mcpToolResult(res))

	case "list_dir":
		var args struct {
			ServerID string `json:"server_id"`
			Path     string `json:"path"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || !mcpAbsolutePath(args.Path) {
			return mcpRPCErrorObj(req.ID, -32602, "server_id and absolute path are required")
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			return mcpRPCErrorObj(req.ID, -32602, rerr.Error())
		}
		var listRes *proto.FileOpResultPayload
		var err error
		if link.Scope == mcpScopeProject {
			listRes, err = a.projectFile(link, resolvedSrvID, args.Path, "project_list")
		} else {
			listRes, err = a.mcpFileOp(resolvedSrvID, proto.FileOpPayload{Op: "list", Path: args.Path})
		}
		if err != nil {
			return mcpToolError(req.ID, err.Error())
		}
		return mcpRPCResultObj(req.ID, mcpToolResult(gin.H{
			"ok":        true,
			"path":      args.Path,
			"entries":   listRes.Entries,
			"truncated": listRes.Truncated,
		}))

	case "read_file_lines":
		var args struct {
			ServerID  string   `json:"server_id"`
			Path      string   `json:"path"`
			Paths     []string `json:"paths"`
			StartLine int      `json:"start_line"`
			EndLine   int      `json:"end_line"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" {
			return mcpRPCErrorObj(req.ID, -32602, "server_id is required")
		}
		if (args.Path == "") == (len(args.Paths) == 0) {
			return mcpRPCErrorObj(req.ID, -32602, "exactly one of path or paths is required")
		}
		if len(args.Paths) > 20 {
			return mcpRPCErrorObj(req.ID, -32602, "at most 20 paths per batch read")
		}
		paths := args.Paths
		if args.Path != "" {
			paths = []string{args.Path}
		}
		for _, p := range paths {
			if !mcpAbsolutePath(p) {
				return mcpRPCErrorObj(req.ID, -32602, "paths must be absolute")
			}
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			return mcpRPCErrorObj(req.ID, -32602, rerr.Error())
		}
		args.ServerID = resolvedSrvID
		if args.StartLine < 1 {
			args.StartLine = 1
		}
		if args.EndLine < args.StartLine {
			args.EndLine = args.StartLine + 399
		}
		if args.EndLine-args.StartLine > 1500 {
			args.EndLine = args.StartLine + 1500
		}
		readOne := func(p string) gin.H {
			rawBytes, err := a.mcpReadLinkFile(link, args.ServerID, p)
			if err != nil {
				return gin.H{"ok": false, "path": p, "error": err.Error()}
			}
			allLines := strings.Split(strings.ReplaceAll(string(rawBytes), "\r\n", "\n"), "\n")
			total := len(allLines)
			start := args.StartLine
			if start > total {
				start = total
			}
			end := args.EndLine
			if end > total {
				end = total
			}
			var sb strings.Builder
			fmt.Fprintf(&sb, "File: %s (total_lines=%d, showing=%d..%d)\n", p, total, start, end)
			if total > 0 && start >= 1 {
				for i := start - 1; i < end; i++ {
					fmt.Fprintf(&sb, "%4d | %s\n", i+1, allLines[i])
				}
			}
			return gin.H{
				"ok":          true,
				"path":        p,
				"total_lines": total,
				"start_line":  start,
				"end_line":    end,
				"content":     sb.String(),
			}
		}
		if args.Path != "" {
			return mcpRPCResultObj(req.ID, mcpToolResult(readOne(args.Path)))
		}
		results := make([]gin.H, 0, len(paths))
		for _, p := range paths {
			results = append(results, readOne(p))
		}
		return mcpRPCResultObj(req.ID, mcpToolResult(gin.H{"ok": true, "results": results}))

	case "edit_file_block":
		type blockEdit struct {
			TargetText      string `json:"target_text"`
			ReplacementText string `json:"replacement_text"`
		}
		var args struct {
			ServerID        string      `json:"server_id"`
			Path            string      `json:"path"`
			TargetText      string      `json:"target_text"`
			ReplacementText string      `json:"replacement_text"`
			Edits           []blockEdit `json:"edits"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || !mcpAbsolutePath(args.Path) {
			return mcpRPCErrorObj(req.ID, -32602, "server_id and absolute path are required")
		}
		var edits []blockEdit
		if args.TargetText != "" {
			edits = append(edits, blockEdit{TargetText: args.TargetText, ReplacementText: args.ReplacementText})
		}
		for _, e := range args.Edits {
			if e.TargetText == "" {
				return mcpRPCErrorObj(req.ID, -32602, "each item in edits must have non-empty target_text")
			}
			edits = append(edits, e)
		}
		if len(edits) == 0 {
			return mcpRPCErrorObj(req.ID, -32602, "target_text or non-empty edits array is required")
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			return mcpRPCErrorObj(req.ID, -32602, rerr.Error())
		}
		args.ServerID = resolvedSrvID
		rawBytes, err := a.mcpReadFileAll(args.ServerID, args.Path)
		if err != nil {
			return mcpToolError(req.ID, err.Error())
		}
		original := string(rawBytes)
		useCRLF := strings.Contains(original, "\r\n")
		normOrig := strings.ReplaceAll(original, "\r\n", "\n")

		normWorking := normOrig
		var diffs []string
		for idx, ed := range edits {
			normTarget := strings.ReplaceAll(ed.TargetText, "\r\n", "\n")
			normRepl := strings.ReplaceAll(ed.ReplacementText, "\r\n", "\n")
			nextContent, aerr := applySingleBlockEdit(normWorking, normTarget, normRepl)
			if aerr != nil {
				msg := aerr.Error()
				if len(edits) > 1 {
					msg = fmt.Sprintf("edit #%d failed: %s", idx+1, msg)
				}
				return mcpToolError(req.ID, msg)
			}
			if d := buildUnifiedContextDiff(args.Path, normWorking, nextContent, normTarget, normRepl); d != "" {
				diffs = append(diffs, d)
			}
			normWorking = nextContent
		}
		if verr := validateEditedFileSyntax(args.Path, normWorking); verr != nil {
			return mcpToolError(req.ID, verr.Error())
		}
		updated := normWorking
		if useCRLF {
			updated = strings.ReplaceAll(updated, "\n", "\r\n")
		}
		if len(updated) > mcpMaxEditableFile {
			return mcpToolError(req.ID, "updated file exceeds 32MB limit")
		}
		backupPath := args.Path + ".bak"
		if normWorking != normOrig {
			_ = a.mcpWriteFileAll(args.ServerID, backupPath, rawBytes)
		}
		if err := a.mcpWriteFileAll(args.ServerID, args.Path, []byte(updated)); err != nil {
			return mcpToolError(req.ID, err.Error())
		}
		_ = retrySQLiteWrite(func() error {
			return a.DB.Create(&AuditLog{UserID: link.CreatedBy, ServerID: args.ServerID, Action: "MCP edit_file_block", Target: args.Path, IP: c.ClientIP(), Status: "ok", Detail: fmt.Sprintf("bytes=%d edits=%d", len(updated), len(edits)), CreatedAt: time.Now()}).Error
		})
		return mcpRPCResultObj(req.ID, mcpToolResult(gin.H{
			"ok":     true,
			"path":   args.Path,
			"bytes":  len(updated),
			"edits":  len(edits),
			"backup": backupPath,
			"diff":   strings.Join(diffs, "\n"),
		}))

	case "write_file":
		var args struct {
			ServerID string `json:"server_id"`
			Path     string `json:"path"`
			Content  string `json:"content"`
			Append   bool   `json:"append"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || !mcpAbsolutePath(args.Path) {
			return mcpRPCErrorObj(req.ID, -32602, "server_id and absolute path are required")
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			return mcpRPCErrorObj(req.ID, -32602, rerr.Error())
		}
		args.ServerID = resolvedSrvID
		parent := mcpParent(args.Path)
		if parent != "/" && parent != "." {
			_, _ = a.mcpFileOp(args.ServerID, proto.FileOpPayload{Op: "mkdir", Path: parent})
		}
		payload := []byte(args.Content)
		if args.Append {
			if existing, rerr := a.mcpReadFileAll(args.ServerID, args.Path); rerr == nil {
				combined := make([]byte, 0, len(existing)+len(payload))
				combined = append(combined, existing...)
				combined = append(combined, payload...)
				payload = combined
			}
		}
		if len(payload) > mcpMaxWriteFile {
			return mcpToolError(req.ID, "content exceeds 8MB limit; use transfer_file for larger files")
		}
		if err := a.mcpWriteFileAll(args.ServerID, args.Path, payload); err != nil {
			return mcpToolError(req.ID, err.Error())
		}
		_ = retrySQLiteWrite(func() error {
			return a.DB.Create(&AuditLog{UserID: link.CreatedBy, ServerID: args.ServerID, Action: "MCP write_file", Target: args.Path, IP: c.ClientIP(), Status: "ok", Detail: fmt.Sprintf("bytes=%d append=%v", len(payload), args.Append), CreatedAt: time.Now()}).Error
		})
		return mcpRPCResultObj(req.ID, mcpToolResult(gin.H{"ok": true, "path": args.Path, "bytes": len(payload), "append": args.Append}))

	case "search_code":
		var args struct {
			ServerID     string `json:"server_id"`
			ProjectDir   string `json:"project_dir"`
			Query        string `json:"query"`
			IsRegex      bool   `json:"is_regex"`
			FileGlob     string `json:"file_glob"`
			ContextLines int    `json:"context_lines"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || !mcpAbsolutePath(args.ProjectDir) || strings.TrimSpace(args.Query) == "" {
			return mcpRPCErrorObj(req.ID, -32602, "server_id, absolute project_dir, and non-empty query are required")
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			return mcpRPCErrorObj(req.ID, -32602, rerr.Error())
		}
		args.ServerID = resolvedSrvID
		if args.ContextLines < 0 {
			args.ContextLines = 0
		}
		if args.ContextLines > 3 {
			args.ContextLines = 3
		}
		cmd := buildMCPSearchCommand(args.ProjectDir, args.Query, args.IsRegex, args.FileGlob, args.ContextLines)
		windows := a.mcpWindows(args.ServerID)
		if windows {
			cmd = mcpWindowsSearch(args.ProjectDir, args.Query, args.IsRegex, args.FileGlob, args.ContextLines)
		}
		res := a.runMCPCommandForOS(c.Request.Context(), args.ServerID, cmd, 20, windows)
		return mcpRPCResultObj(req.ID, mcpToolResult(res))

	case "git_checkpoint":
		var args struct {
			ServerID   string `json:"server_id"`
			ProjectDir string `json:"project_dir"`
			Action     string `json:"action"`
			Message    string `json:"message"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || !mcpAbsolutePath(args.ProjectDir) {
			return mcpRPCErrorObj(req.ID, -32602, "server_id, absolute project_dir, and action are required")
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			return mcpRPCErrorObj(req.ID, -32602, rerr.Error())
		}
		args.ServerID = resolvedSrvID
		qDir := shellSingleQuote(args.ProjectDir)
		message := strings.TrimSpace(args.Message)
		if message == "" {
			message = "mcp checkpoint " + time.Now().Format("2006-01-02 15:04:05")
		}
		var cmd string
		switch args.Action {
		case "status":
			cmd = fmt.Sprintf("git -C %s status -s && echo \"---\" && git -C %s log -n 5 --oneline", qDir, qDir)
		case "diff":
			cmd = fmt.Sprintf("git -C %s diff | head -n 400", qDir)
		case "checkpoint":
			cmd = fmt.Sprintf("cd %s && git add -A && (git diff --cached --quiet && echo \"Nothing to commit, working tree clean\" || git commit -m %s)", qDir, shellSingleQuote(message))
		case "rollback":
			cmd = fmt.Sprintf("cd %s && git reset --hard HEAD && git status -s", qDir)
		default:
			return mcpRPCErrorObj(req.ID, -32602, "action must be one of: status, checkpoint, diff, rollback")
		}
		windows := a.mcpWindows(args.ServerID)
		if windows {
			cmd = mcpWindowsGit(args.ProjectDir, args.Action, message)
		}
		res := a.runMCPCommandForOS(c.Request.Context(), args.ServerID, cmd, 20, windows)
		a.DB.Create(&AuditLog{UserID: link.CreatedBy, ServerID: args.ServerID, Action: "MCP git_" + args.Action, Target: args.ProjectDir, IP: c.ClientIP(), Status: "ok", Detail: args.Action, CreatedAt: time.Now()})
		return mcpRPCResultObj(req.ID, mcpToolResult(res))

	case "transfer_file":
		var args struct {
			SrcServer  string `json:"src_server"`
			SrcPath    string `json:"src_path"`
			DstServer  string `json:"dst_server"`
			DstPath    string `json:"dst_path"`
			Chmod      string `json:"chmod"`
			TransferID string `json:"transfer_id"`
			Async      *bool  `json:"async"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.SrcServer == "" || args.DstServer == "" || !mcpAbsolutePath(args.SrcPath) || !mcpAbsolutePath(args.DstPath) {
			return mcpRPCErrorObj(req.ID, -32602, "src_server, dst_server, and absolute src_path/dst_path are required")
		}
		id, err := newMCPTransferID(args.TransferID)
		if err != nil {
			return mcpRPCErrorObj(req.ID, -32602, "invalid transfer_id")
		}
		state := &mcpTransferState{state: "running"}
		a.mcpTransferMu.Lock()
		if previous := a.mcpTransfers[id]; previous != nil {
			previous.mu.Lock()
			running := previous.state == "running"
			previous.mu.Unlock()
			if running {
				a.mcpTransferMu.Unlock()
				return mcpRPCErrorObj(req.ID, -32602, "transfer already running")
			}
		}
		a.mcpTransfers[id] = state
		a.mcpTransferMu.Unlock()
		a.recordTask("transfer."+id, "transfer", args.SrcServer+" → "+args.DstServer)
		userID, clientIP := link.CreatedBy, c.ClientIP()
		run := func(ctx context.Context) gin.H {
			res := a.mcpTransfer(ctx, args.SrcServer, args.SrcPath, args.DstServer, args.DstPath, args.Chmod, id, state)
			finishMCPTransfer(state, res)
			state.persist(id, true)
			a.updateTask("transfer."+id, state.snapshot(id))
			status := "fail"
			if res["ok"] == true {
				status = "ok"
			}
			a.DB.Create(&AuditLog{UserID: userID, ServerID: args.DstServer, Action: "MCP transfer_file", Target: args.SrcServer + ":" + args.SrcPath + " -> " + args.DstPath, IP: clientIP, Status: status, Detail: fmt.Sprintf("%v", res["bytes"]), CreatedAt: time.Now()})
			return res
		}
		runAsync := false
		if args.Async != nil {
			runAsync = *args.Async
		} else {
			runAsync = a.mcpSourceNeedsAsync(args.SrcServer, args.SrcPath)
		}
		if runAsync {
			go run(context.Background())
			return mcpRPCResultObj(req.ID, mcpToolResult(gin.H{"job_id": "transfer." + id, "transfer_id": id, "state": "running"}))
		}
		return mcpRPCResultObj(req.ID, mcpToolResult(run(c.Request.Context())))

	case "inspect_service":
		var args struct {
			ServerID string `json:"server_id"`
			Target   string `json:"target"`
			Lines    int    `json:"lines"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || strings.TrimSpace(args.Target) == "" {
			return mcpRPCErrorObj(req.ID, -32602, "server_id and target are required")
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			return mcpRPCErrorObj(req.ID, -32602, rerr.Error())
		}
		if args.Lines < 10 || args.Lines > 200 {
			args.Lines = 40
		}
		if a.mcpWindows(resolvedSrvID) {
			res := a.runMCPCommandForOS(c.Request.Context(), resolvedSrvID, mcpWindowsInspect(strings.TrimSpace(args.Target)), 20, true)
			return mcpRPCResultObj(req.ID, mcpToolResult(res))
		}
		qTgt := shellSingleQuote(strings.TrimSpace(args.Target))
		cmd := fmt.Sprintf(`T=%s
if echo "$T" | grep -qE '^[0-9]+$'; then
  echo "=== PORT $T ==="
  ss -tulpn | grep -E "(^|[[:space:]:*])$T([[:space:]]|$)" || echo "(no listener on port $T)"
elif systemctl list-unit-files "$T*" 2>/dev/null | grep -q "$T"; then
  echo "=== SYSTEMD: $T ==="
  systemctl status "$T" --no-pager -n %d || true
elif command -v docker >/dev/null 2>&1 && docker ps -a --format '{{.Names}}' | grep -qx "$T"; then
  echo "=== DOCKER: $T ==="
  docker ps -a --filter "name=^/${T}$"
  echo "--- Logs ---"
  docker logs --tail %d "$T" 2>&1 || true
else
  echo "=== PROCESS / SERVICE CHECK: $T ==="
  systemctl status "$T" --no-pager -n %d 2>&1 || ps aux | grep -F "$T" | grep -v grep || true
fi`, qTgt, args.Lines, args.Lines, args.Lines)
		res := a.runMCPCommand(c.Request.Context(), resolvedSrvID, cmd, 20)
		return mcpRPCResultObj(req.ID, mcpToolResult(res))

	default:
		return mcpRPCErrorObj(req.ID, -32602, "unknown tool: "+call.Name)
	}
}

func wrapMCPCommandEnv(command string) string {
	trimmed := strings.TrimLeft(command, " \t\r\n")
	if strings.HasPrefix(trimmed, "#!") {
		return command
	}
	return `export PATH="/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:$PATH"; ` + command
}

func (a *App) runMCPCommand(ctx context.Context, serverID, command string, timeout int) mcpExecResult {
	return a.runMCPCommandForOS(ctx, serverID, command, timeout, false)
}

func (a *App) runMCPCommandForOS(ctx context.Context, serverID, command string, timeout int, windows bool) mcpExecResult {
	return a.runMCPCommandStream(ctx, serverID, command, timeout, windows, nil)
}

func (a *App) runMCPCommandStream(ctx context.Context, serverID, command string, timeout int, windows bool, onChunk func(string)) mcpExecResult {
	start := time.Now()
	result := mcpExecResult{ServerID: serverID, Status: "error", Exit: -1}
	var server Server
	if a.DB.Select("id", "name", "agent_version", "os").Where("id = ?", serverID).First(&server).Error != nil {
		result.Status = "not_found"
		result.Err = "server not found"
		result.DurationMs = time.Since(start).Milliseconds()
		return result
	}
	result.Name = server.Name
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(server.OS)), "windows") != windows {
		result.Status = "unsupported"
		result.Err = "MCP shell script does not match agent operating system"
		return result
	}
	if !a.hasCapability(serverID, "exec_stream") {
		result.Status = "unsupported"
		result.Err = "agent too old, please upgrade to 0.6.0+"
		result.DurationMs = time.Since(start).Milliseconds()
		return result
	}

	session := "mcp-" + uuid.NewString()[:8]
	ch, unsub := a.Hub.SubscribeExec(session)
	defer unsub()
	send := a.Hub.SendPOSIX
	if windows {
		send = a.Hub.Send
		command = "$ErrorActionPreference = 'Stop'\n" + command + "\nif (-not $?) { if ($LASTEXITCODE) { exit $LASTEXITCODE }; exit 1 }"
	} else {
		command = wrapMCPCommandEnv(command)
	}
	if err := send(serverID, proto.CmdExecStream, map[string]any{"session": session, "op": "start", "script": command, "timeout": timeout}); err != nil {
		if err == errOffline {
			result.Status = "offline"
			result.Err = "agent offline"
		} else if errors.Is(err, errUnsupported) {
			result.Status = "unsupported"
			result.Err = err.Error()
		} else {
			result.Err = "send fail"
		}
		result.DurationMs = time.Since(start).Milliseconds()
		return result
	}

	deadline := time.NewTimer(time.Duration(timeout+15) * time.Second)
	defer deadline.Stop()
	var output strings.Builder
	for {
		select {
		case <-ctx.Done():
			_ = a.Hub.Send(serverID, proto.CmdExecStream, map[string]any{"session": session, "op": "stop"})
			result.Status = "cancelled"
			result.Output = softWrapLongLines(output.String(), 600)
			result.Err = "request cancelled"
			result.DurationMs = time.Since(start).Milliseconds()
			return result
		case <-deadline.C:
			_ = a.Hub.Send(serverID, proto.CmdExecStream, map[string]any{"session": session, "op": "stop"})
			result.Status = "timeout"
			result.Output = softWrapLongLines(output.String(), 600)
			result.Err = "command timeout"
			result.DurationMs = time.Since(start).Milliseconds()
			return result
		case raw, ok := <-ch:
			if !ok {
				result.Output = softWrapLongLines(output.String(), 600)
				result.Err = "exec stream closed"
				result.DurationMs = time.Since(start).Milliseconds()
				return result
			}
			var payload proto.ExecChunkPayload
			if json.Unmarshal(raw, &payload) != nil {
				continue
			}
			if payload.Data != "" {
				output.WriteString(payload.Data)
				if onChunk != nil {
					onChunk(payload.Data)
				}
			}
			if !payload.Done {
				continue
			}
			result.Status = "completed"
			result.Completed = true
			result.Output = softWrapLongLines(output.String(), 600)
			result.Exit = payload.Exit
			result.Err = payload.Err
			result.Signal = payload.Signal
			result.Truncated = payload.Truncated
			result.Bytes = payload.Bytes
			result.Limit = payload.Limit
			result.DurationMs = payload.DurationMs
			if result.DurationMs == 0 {
				result.DurationMs = time.Since(start).Milliseconds()
			}
			return result
		}
	}
}

var mcpLimitBucket = newBucket(600, time.Minute)

func mcpLimitMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		token := c.Param("token")
		key := c.ClientIP() + "|"
		if len(token) >= 8 {
			key += token[:8]
		}
		if !mcpLimitBucket.allow(key) {
			c.Header("Cache-Control", "no-store")
			c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
			c.Abort()
			return
		}
		c.Next()
	}
}

func mcpCORSMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if origin != "" {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Vary", "Origin")
		} else {
			c.Header("Access-Control-Allow-Origin", "*")
		}
		c.Header("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Accept, Authorization, Mcp-Session-Id, MCP-Protocol-Version, Mcp-Method, Mcp-Name, Last-Event-ID")
		c.Header("Access-Control-Expose-Headers", "Mcp-Session-Id, MCP-Protocol-Version")
		if c.Request.Method == http.MethodOptions {
			c.Status(http.StatusNoContent)
			c.Abort()
			return
		}
		c.Next()
	}
}

func mcpDiagnostics() gin.HandlerFunc {
	return func(c *gin.Context) {
		fingerprint := shareTokenHash(c.Param("token"))[:10]
		log.Printf("mcp request method=%s link=%s ip=%s agent=%q", c.Request.Method, fingerprint, c.ClientIP(), truncateRunes(c.GetHeader("User-Agent"), 100))
		c.Next()
		log.Printf("mcp response method=%s link=%s status=%d", c.Request.Method, fingerprint, c.Writer.Status())
	}
}

func applyMCPCommandCwd(command, cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return command
	}
	return "cd " + shellSingleQuote(cwd) + " && " + command
}

type mcpExecSummaryGroup struct {
	Servers []string `json:"servers"`
	Count   int      `json:"count"`
	Status  string   `json:"status"`
	Exit    int      `json:"exit"`
	Output  string   `json:"output"`
}

func summarizeMCPExecResults(results []mcpExecResult) []mcpExecSummaryGroup {
	type key struct {
		status string
		exit   int
		output string
	}
	groups := make([]mcpExecSummaryGroup, 0, len(results))
	index := make(map[key]int, len(results))
	for _, r := range results {
		label := r.Name
		if label == "" {
			label = r.ServerID
		}
		k := key{status: r.Status, exit: r.Exit, output: strings.TrimRight(r.Output, "\r\n")}
		if idx, ok := index[k]; ok {
			groups[idx].Servers = append(groups[idx].Servers, label)
			groups[idx].Count++
			continue
		}
		index[k] = len(groups)
		groups = append(groups, mcpExecSummaryGroup{
			Servers: []string{label},
			Count:   1,
			Status:  r.Status,
			Exit:    r.Exit,
			Output:  k.output,
		})
	}
	return groups
}

func validateEditedFileSyntax(filePath, content string) error {
	lower := strings.ToLower(filePath)
	switch {
	case strings.HasSuffix(lower, ".json"):
		if !json.Valid([]byte(content)) {
			return errors.New("syntax check failed: edited content is not valid JSON; file was not modified")
		}
	case strings.HasSuffix(lower, ".yaml") || strings.HasSuffix(lower, ".yml"):
		var doc yaml.Node
		if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
			return fmt.Errorf("syntax check failed: edited content is not valid YAML (%v); file was not modified", err)
		}
	}
	return nil
}

func buildUnifiedContextDiff(filePath, normOrig, normUpdated, normTarget, normRepl string) string {
	idx := strings.Index(normOrig, normTarget)
	if idx < 0 {
		return ""
	}
	origLines := strings.Split(normOrig, "\n")
	updLines := strings.Split(normUpdated, "\n")
	startLine := strings.Count(normOrig[:idx], "\n")
	targetLineCount := strings.Count(normTarget, "\n") + 1
	replLineCount := strings.Count(normRepl, "\n") + 1

	ctxBefore := max(0, startLine-2)
	origEnd := min(len(origLines), startLine+targetLineCount+2)
	updEnd := min(len(updLines), startLine+replLineCount+2)

	var sb strings.Builder
	fmt.Fprintf(&sb, "--- a%s\n+++ b%s\n@@ -%d,%d +%d,%d @@\n",
		filePath, filePath,
		ctxBefore+1, origEnd-ctxBefore,
		ctxBefore+1, updEnd-ctxBefore,
	)
	for i := ctxBefore; i < startLine && i < len(origLines); i++ {
		sb.WriteString(" " + origLines[i] + "\n")
	}
	for i := startLine; i < startLine+targetLineCount && i < len(origLines); i++ {
		sb.WriteString("-" + origLines[i] + "\n")
	}
	for i := startLine; i < startLine+replLineCount && i < len(updLines); i++ {
		sb.WriteString("+" + updLines[i] + "\n")
	}
	afterStart := startLine + targetLineCount
	for i := afterStart; i < origEnd && i < len(origLines); i++ {
		sb.WriteString(" " + origLines[i] + "\n")
	}
	return sb.String()
}

func buildMCPSearchCommand(projectDir, query string, isRegex bool, fileGlob string, contextLines int) string {
	qDir := shellSingleQuote(projectDir)
	qQuery := shellSingleQuote(query)
	rgMode := "-F"
	grepMode := "-rnF"
	if isRegex {
		rgMode = "-E"
		grepMode = "-rnE"
	}
	rgExtras := ""
	grepExtras := ""
	if strings.TrimSpace(fileGlob) != "" {
		qGlob := shellSingleQuote(strings.TrimSpace(fileGlob))
		rgExtras += " -g " + qGlob
		grepExtras += " --include=" + qGlob
	}
	if contextLines > 0 {
		rgExtras += fmt.Sprintf(" -C %d", contextLines)
		grepExtras += fmt.Sprintf(" -C %d", contextLines)
	}
	return fmt.Sprintf(`if [ ! -d %s ]; then echo "ERROR: directory not found"; exit 1; fi
if command -v rg >/dev/null 2>&1; then
  rg --line-number --no-heading --color=never --max-columns=300 --max-columns-preview %s%s -- %s %s | head -n 80 || true
else
  grep %s --exclude-dir=.git --exclude-dir=node_modules --exclude-dir=__pycache__ --exclude-dir=.venv --exclude-dir=venv --exclude-dir=dist --exclude-dir=build%s -- %s %s | cut -c 1-300 | head -n 80 || true
fi`, qDir, rgMode, rgExtras, qQuery, qDir, grepMode, grepExtras, qQuery, qDir)
}
