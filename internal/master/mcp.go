package master

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path"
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
	ID         uint       `gorm:"primaryKey" json:"id"`
	TokenHash  string     `gorm:"uniqueIndex;size:64" json:"-"`
	Label      string     `gorm:"size:128" json:"label"`
	CreatedBy  uint       `json:"created_by"`
	ExpiresAt  time.Time  `gorm:"index" json:"expires_at"`
	LastUsedAt *time.Time `json:"last_used_at"`
	LastUsedIP string     `gorm:"size:64" json:"-"`
	RevokedAt  *time.Time `gorm:"index" json:"revoked_at"`
	CreatedAt  time.Time  `json:"created_at"`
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
	link, ok := a.lookupMCPLink(c.Param("token"))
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

func mcpNotFound(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
}

func (a *App) handleCreateMCPLink(c *gin.Context) {
	var in struct {
		Label string `json:"label"`
		TTL   int    `json:"ttl_seconds"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	if in.TTL == 0 {
		in.TTL = 10 * 365 * 24 * 3600
	}
	if in.TTL < mcpTTLMin || in.TTL > mcpTTLMax {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ttl_seconds must be 3600..315360000"})
		return
	}
	raw, err := newShareToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "token generation failed"})
		return
	}
	uid, _ := c.Get("uid")
	createdBy, _ := uid.(uint)
	link := MCPLink{
		TokenHash: shareTokenHash(raw), Label: truncateRunes(in.Label, 128), CreatedBy: createdBy,
		ExpiresAt: time.Now().Add(time.Duration(in.TTL) * time.Second),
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
		"id": link.ID, "label": link.Label, "expires_at": link.ExpiresAt,
		"mcp_url": publicBase(c) + "/api/v1/mcp/" + raw,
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
	link, ok := a.lookupMCPLink(c.Param("token"))
	if !ok {
		mcpNotFound(c)
		return
	}
	if !a.mcpSessionValid(c.GetHeader("Mcp-Session-Id"), link.ID) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	// Streamable HTTP MCP clients (including OpenAI) may open an SSE stream via GET with Accept: text/event-stream.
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
		for {
			select {
			case <-c.Request.Context().Done():
				return
			case <-ticker.C:
				_, _ = c.Writer.Write([]byte(": ping\n\n"))
				c.Writer.Flush()
			}
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{
		"name": "server-panel-mcp", "expires_at": link.ExpiresAt,
		"tools": []string{
			"list_servers", "check_servers", "execute_command",
			"get_project_overview", "read_file_lines", "edit_file_block",
			"write_file", "search_code", "git_checkpoint",
			"transfer_file", "inspect_service", "check_job", "batch_execute", "build_and_deploy",
		},
	})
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

func mcpRPCResult(c *gin.Context, id json.RawMessage, result any) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": id, "result": result})
}

func mcpRPCError(c *gin.Context, id json.RawMessage, code int, message string) {
	if len(id) == 0 {
		id = json.RawMessage("null")
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"jsonrpc": "2.0", "id": id, "error": gin.H{"code": code, "message": message}})
}

func mcpToolResult(data any, modern bool) gin.H {
	body, _ := json.Marshal(data)
	text := string(body)
	if modern && len(body) > 32<<10 {
		text = fmt.Sprintf("Structured result returned (%d bytes; see structuredContent).", len(body))
	}
	result := gin.H{
		"content":           []gin.H{{"type": "text", "text": text}},
		"structuredContent": data,
	}
	if modern {
		result["resultType"] = "complete"
	}
	return result
}

func mcpReadOnlyAnnotations() gin.H {
	return gin.H{
		"readOnlyHint":    true,
		"destructiveHint": false,
		"idempotentHint":  true,
	}
}

func mcpMutatingAnnotations() gin.H {
	return gin.H{
		"readOnlyHint":    false,
		"destructiveHint": true,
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
			"description": "Execute one shell command on one or more managed servers. Each target runs in an independent one-shot process (use && to chain commands). Set async=true for commands expected to exceed 15s (e.g. builds, package installs) to avoid web client timeouts.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_ids", "command"}, "additionalProperties": false,
				"properties": gin.H{
					"server_ids":      gin.H{"type": "array", "minItems": 1, "maxItems": 50, "items": gin.H{"type": "string"}},
					"command":         gin.H{"type": "string", "minLength": 1, "maxLength": mcpMaxScript},
					"cwd":             gin.H{"type": "string", "description": "Optional absolute working directory on target servers"},
					"timeout_seconds": gin.H{"type": "integer", "minimum": 5, "maximum": 600, "default": 30},
					"async":           gin.H{"type": "boolean", "description": "Recommended when command may take >15s. Runs in background and returns job IDs to poll with check_job; timeout 0 means no deadline."},
					"group_identical": gin.H{"type": "boolean", "default": true, "description": "When running on multiple servers, also return a grouped summary of identical outputs."},
				},
			},
			"annotations": mcpMutatingAnnotations(),
		},
		{
			"name":        "check_job",
			"description": "Get the state and last 64KB of output of a background job or transfer.",
			"inputSchema": gin.H{"type": "object", "required": []string{"job_id"}, "additionalProperties": false, "properties": gin.H{"job_id": gin.H{"type": "string"}}},
			"annotations": mcpReadOnlyAnnotations(),
		},
		{
			"name":        "build_and_deploy",
			"description": "Build an artifact, transfer it, and schedule an independent service replacement with rollback. Use check_job to follow progress.",
			"inputSchema": gin.H{"type": "object", "required": []string{"build_server", "project_dir", "build_command", "artifact_path", "target_server", "target_path", "service"}, "additionalProperties": false, "properties": gin.H{"build_server": gin.H{"type": "string"}, "project_dir": gin.H{"type": "string"}, "build_command": gin.H{"type": "string"}, "artifact_path": gin.H{"type": "string"}, "target_server": gin.H{"type": "string"}, "target_path": gin.H{"type": "string"}, "service": gin.H{"type": "string"}, "health_command": gin.H{"type": "string"}, "timeout_seconds": gin.H{"type": "integer", "minimum": 5, "maximum": 600}}},
			"annotations": mcpMutatingAnnotations(),
		},
		{
			"name":        "batch_execute",
			"description": "Run ordered commands on named servers; optionally stop after a failed step.",
			"inputSchema": gin.H{"type": "object", "required": []string{"steps"}, "additionalProperties": false, "properties": gin.H{"steps": gin.H{"type": "array", "minItems": 1, "maxItems": 50, "items": gin.H{"type": "object", "required": []string{"server_id", "command"}, "additionalProperties": false, "properties": gin.H{"server_id": gin.H{"type": "string"}, "command": gin.H{"type": "string", "maxLength": mcpMaxScript}, "cwd": gin.H{"type": "string"}, "timeout_seconds": gin.H{"type": "integer", "minimum": 5, "maximum": 600}, "stop_on_error": gin.H{"type": "boolean"}}}}}},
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
			"name":        "read_file_lines",
			"description": "Read a file on a target server with line numbers (1-indexed). Uses native file protocol (no shell escaping issues) and supports line slicing to avoid truncation.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_id", "path"}, "additionalProperties": false,
				"properties": gin.H{
					"server_id":  gin.H{"type": "string"},
					"path":       gin.H{"type": "string", "description": "Absolute file path"},
					"start_line": gin.H{"type": "integer", "minimum": 1, "default": 1},
					"end_line":   gin.H{"type": "integer", "minimum": 1, "default": 250},
				},
			},
			"annotations": mcpReadOnlyAnnotations(),
		},
		{
			"name":        "edit_file_block",
			"description": "[Preferred for Code Edits] Atomically replace an exact unique code block inside an existing file on a target server. Fails safely if target_text is not found or matches multiple locations.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_id", "path", "target_text", "replacement_text"}, "additionalProperties": false,
				"properties": gin.H{
					"server_id":        gin.H{"type": "string"},
					"path":             gin.H{"type": "string", "description": "Absolute file path"},
					"target_text":      gin.H{"type": "string", "description": "Exact existing snippet to match (must appear once in file)"},
					"replacement_text": gin.H{"type": "string", "description": "New snippet to replace target_text with"},
				},
			},
			"annotations": mcpMutatingAnnotations(),
		},
		{
			"name":        "write_file",
			"description": "Create or overwrite a file on a target server using native binary-safe base64 transfer (auto-creates missing parent directories). Best for new files or small configs.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_id", "path", "content"}, "additionalProperties": false,
				"properties": gin.H{
					"server_id": gin.H{"type": "string"},
					"path":      gin.H{"type": "string", "description": "Absolute file path"},
					"content":   gin.H{"type": "string", "description": "Full UTF-8 file content"},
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
			"description": "Transfer a file (up to 1GB, including compiled binaries) between any two managed servers or 'master' with 2MB parallel chunked streaming, resume support, and SHA256 verification. Server parameters accept UUID, server name, IP, or 'master'.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"src_server", "src_path", "dst_server", "dst_path"}, "additionalProperties": false,
				"properties": gin.H{
					"src_server":  gin.H{"type": "string", "description": "Source server UUID, name, IP, or 'master'"},
					"src_path":    gin.H{"type": "string", "description": "Absolute source file path"},
					"dst_server":  gin.H{"type": "string", "description": "Destination server UUID, name, IP, or 'master'"},
					"dst_path":    gin.H{"type": "string", "description": "Absolute destination file path"},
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
					"target":    gin.H{"type": "string", "description": "Systemd unit name, container name, or port number"},
					"lines":     gin.H{"type": "integer", "minimum": 10, "maximum": 200, "default": 40},
				},
			},
			"annotations": mcpReadOnlyAnnotations(),
		},
	}
}

const mcpServerInstructions = "Server parameters accept UUID, server name, IPv4, group:<name>, tag:<name>, or 'master' (for transfer_file). For coding tasks: use get_project_overview and search_code (with optional file_glob) to locate files, read_file_lines to inspect code with line numbers, edit_file_block for surgical block replacements (auto-saves .bak, validates JSON/YAML, and returns diff), git_checkpoint to save/rollback snapshots, transfer_file (up to 1GB via 2MB parallel chunks; set async=true for files >5MB) to push binaries across servers with SHA256 verification, inspect_service to check systemd/docker/ports, and execute_command (with optional cwd) for builds and restarts. For commands taking longer than 15 seconds, set async=true and poll with check_job so web HTTP requests never time out. Prefer standard paths (/opt, /srv, /var/log) and ps/ss over /proc/<pid>/cmdline or /root."

func (a *App) handleMCP(c *gin.Context) {
	link, ok := a.lookupMCPLink(c.Param("token"))
	if !ok {
		mcpNotFound(c)
		return
	}
	var req mcpRPCRequest
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil || req.JSONRPC != "2.0" || req.Method == "" {
		c.JSON(http.StatusBadRequest, gin.H{"jsonrpc": "2.0", "id": nil, "error": gin.H{"code": -32700, "message": "invalid JSON-RPC request"}})
		return
	}
	if req.Method != "initialize" && !a.mcpSessionValid(c.GetHeader("Mcp-Session-Id"), link.ID) {
		c.AbortWithStatus(http.StatusNotFound)
		return
	}
	now := time.Now()
	a.DB.Model(&MCPLink{}).Where("id = ?", link.ID).Updates(map[string]any{"last_used_at": &now, "last_used_ip": truncateRunes(c.ClientIP(), 64)})
	modern := c.GetHeader("MCP-Protocol-Version") == "2026-07-28" || req.Method == "server/discover"

	switch req.Method {
	case "server/discover":
		mcpRPCResult(c, req.ID, gin.H{
			"resultType": "complete", "supportedVersions": []string{"2026-07-28"},
			"capabilities": gin.H{"tools": gin.H{}},
			"_meta":        gin.H{"io.modelcontextprotocol/serverInfo": gin.H{"name": "server-panel-mcp", "version": MasterVersion}},
			"instructions": mcpServerInstructions,
			"ttlMs":        60000, "cacheScope": "private",
		})
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		version := strings.TrimSpace(params.ProtocolVersion)
		switch version {
		case "2025-03-26", "2025-06-18", "2025-11-25":
		default:
			version = "2025-11-25"
		}
		sessionID := a.mcpIssueSession(link.ID)
		c.Header("Mcp-Session-Id", sessionID)
		mcpRPCResult(c, req.ID, gin.H{
			"protocolVersion": version,
			"capabilities":    gin.H{"tools": gin.H{"listChanged": false}},
			"serverInfo":      gin.H{"name": "server-panel-mcp", "version": MasterVersion},
			"instructions":    mcpServerInstructions,
		})
	case "notifications/initialized", "notifications/cancelled":
		c.Status(http.StatusAccepted)
	case "ping":
		result := gin.H{}
		if modern {
			result["resultType"] = "complete"
		}
		mcpRPCResult(c, req.ID, result)
	case "tools/list":
		result := gin.H{"tools": mcpToolDefinitions()}
		if modern {
			result["resultType"] = "complete"
			result["ttlMs"] = 60000
			result["cacheScope"] = "private"
		}
		mcpRPCResult(c, req.ID, result)
	case "tools/call":
		a.handleMCPToolCall(c, req, link, modern)
	default:
		if strings.HasPrefix(req.Method, "notifications/") {
			c.Status(http.StatusAccepted)
			return
		}
		mcpRPCError(c, req.ID, -32601, "method not found")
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
			if value == "" { return nil, fmt.Errorf("empty selector %q", r) }
			var servers []Server
			if err := a.DB.Select("id", "group_name", "tags").Find(&servers).Error; err != nil { return nil, err }
			matched := 0
			for _, server := range servers {
				match := strings.EqualFold(parts[0], "group") && (strings.EqualFold(value, "all") || strings.EqualFold(server.Group, value))
				for _, tag := range server.Tags {
					if strings.EqualFold(parts[0], "tag") && strings.EqualFold(tag, value) { match = true }
				}
				if match {
					matched++
					if !seen[server.ID] { out = append(out, server.ID); seen[server.ID] = true }
				}
			}
			if matched == 0 { return nil, fmt.Errorf("no servers match %q", r) }
			continue
		}
		id, _, err := a.resolveMCPServer(r)
		if err != nil {
			return nil, err
		}
		if !seen[id] { out = append(out, id); seen[id] = true }
	}
	if len(out) > 50 { return nil, errors.New("at most 50 servers may be selected") }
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

func (a *App) handleMCPToolCall(c *gin.Context, req mcpRPCRequest, link MCPLink, modern bool) {
	var call struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &call); err != nil || call.Name == "" {
		mcpRPCError(c, req.ID, -32602, "invalid tool call")
		return
	}

	switch call.Name {
	case "list_servers":
		var servers []Server
		if err := a.DB.Omit("LastMetrics").Order("created_at desc").Find(&servers).Error; err != nil {
			mcpRPCError(c, req.ID, -32603, "server list unavailable")
			return
		}
		items := make([]mcpServerView, 0, len(servers))
		for i := range servers {
			a.fillLive(&servers[i], false)
			items = append(items, mcpServerView{ID: servers[i].ID, Name: servers[i].Name, Group: servers[i].Group, Tags: servers[i].Tags, IPv4: servers[i].IPv4, IPv6: servers[i].IPv6, OS: servers[i].OS, Arch: servers[i].Arch, AgentVersion: servers[i].AgentVersion, Status: servers[i].Status, LastHeartbeat: servers[i].LastHeartbeat})
		}
		mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"servers": items}, modern))

	case "check_servers":
		var args struct {
			ServerIDs []string `json:"server_ids"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || len(args.ServerIDs) == 0 || len(args.ServerIDs) > 50 {
			mcpRPCError(c, req.ID, -32602, "server_ids must contain 1..50 server IDs")
			return
		}
		ids, err := a.resolveMCPServerIDs(args.ServerIDs)
		if err != nil { mcpRPCError(c, req.ID, -32602, err.Error()); return }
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
		mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"servers": items}, modern))

	case "execute_command":
		var args struct {
			ServerIDs      []string `json:"server_ids"`
			Command        string   `json:"command"`
			Cwd            string   `json:"cwd"`
			Timeout        int      `json:"timeout_seconds"`
			Async          bool     `json:"async"`
			GroupIdentical *bool    `json:"group_identical"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || len(args.ServerIDs) == 0 || len(args.ServerIDs) > 50 || strings.TrimSpace(args.Command) == "" || len(args.Command) > mcpMaxScript {
			mcpRPCError(c, req.ID, -32602, "server_ids must contain 1..50 IDs and command must be 1..524288 bytes")
			return
		}
		if args.Cwd != "" && !strings.HasPrefix(args.Cwd, "/") {
			mcpRPCError(c, req.ID, -32602, "cwd must be an absolute path")
			return
		}
		if args.Timeout == 0 && !args.Async {
			args.Timeout = 30
		}
		if (args.Timeout != 0 && args.Timeout < 5) || args.Timeout > 600 {
			mcpRPCError(c, req.ID, -32602, "timeout_seconds must be 5..600")
			return
		}
		resolvedIDs, rerr := a.resolveMCPServerIDs(args.ServerIDs)
		if rerr != nil {
			mcpRPCError(c, req.ID, -32602, rerr.Error())
			return
		}
		effectiveCmd := applyMCPCommandCwd(args.Command, args.Cwd)
		if args.Async {
			jobs := make([]gin.H, 0, len(resolvedIDs))
			var logs []AuditLog
			now := time.Now()
			for _, serverID := range resolvedIDs {
				jobID, err := a.startMCPJob(c.Request.Context(), serverID, effectiveCmd, args.Timeout, "")
				if err != nil {
					jobs = append(jobs, gin.H{"server_id": serverID, "error": err.Error()})
					continue
				}
				jobs = append(jobs, gin.H{"server_id": serverID, "job_id": jobID})
				logs = append(logs, AuditLog{UserID: link.CreatedBy, ServerID: serverID, Action: "MCP async execute", Target: "/api/v1/mcp/****", IP: c.ClientIP(), Status: "ok", Detail: "sha=" + scriptHash(effectiveCmd), CreatedAt: now})
			}
			if len(logs) > 0 {
				_ = retrySQLiteWrite(func() error { return a.DB.Create(&logs).Error })
			}
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"jobs": jobs}, modern))
			return
		}
		for _, serverID := range resolvedIDs {
			if (len(effectiveCmd) > 64<<10 || args.Timeout > 60) && !a.agentSupports(serverID, "extended_exec") {
				mcpRPCError(c, req.ID, -32602, "agent upgrade required for long scripts or timeouts")
				return
			}
		}
		results := make([]mcpExecResult, len(resolvedIDs))
		logs := make([]AuditLog, len(resolvedIDs))
		var wg sync.WaitGroup
		for i, serverID := range resolvedIDs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i] = a.runMCPCommand(c.Request.Context(), serverID, effectiveCmd, args.Timeout)
				status := "ok"
				if results[i].Status != "completed" {
					status = "fail"
				}
				logs[i] = AuditLog{UserID: link.CreatedBy, ServerID: serverID, Action: "MCP execute_command", Target: "/api/v1/mcp/****", IP: c.ClientIP(), Status: status, Detail: "sha=" + scriptHash(effectiveCmd) + " len=" + strconv.Itoa(len(effectiveCmd)), CreatedAt: time.Now()}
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
		mcpRPCResult(c, req.ID, mcpToolResult(out, modern))

	case "check_job":
		var args struct { JobID string `json:"job_id"` }
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.JobID == "" { mcpRPCError(c, req.ID, -32602, "job_id required"); return }
		mcpRPCResult(c, req.ID, mcpToolResult(a.checkMCPJob(c.Request.Context(), args.JobID), modern))

	case "build_and_deploy":
		var args mcpDeployRequest
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.BuildServer == "" || args.TargetServer == "" || args.Service == "" || strings.TrimSpace(args.BuildCommand) == "" || len(args.BuildCommand) > mcpMaxScript || !strings.HasPrefix(args.ProjectDir, "/") || !strings.HasPrefix(args.ArtifactPath, "/") || !strings.HasPrefix(args.TargetPath, "/") { mcpRPCError(c, req.ID, -32602, "build server, paths, command, target and service are required"); return }
		targetID, _, err := a.resolveMCPServer(args.TargetServer)
		if err != nil { mcpRPCError(c, req.ID, -32602, err.Error()); return }
		id, deployID := uuid.NewString(), uuid.NewString()
		state := &mcpTransferState{state: "running"}
		a.mcpTransferMu.Lock(); a.mcpTransfers[id] = state; a.mcpTransferMu.Unlock()
		userID, clientIP := link.CreatedBy, c.ClientIP()
		go func() {
			result := a.runMCPDeploy(context.Background(), args, id, deployID, state)
			status := "fail"; if result["ok"] == true { status = "ok" }
			state.mu.Lock(); state.result = result; state.state = "completed"; if status != "ok" { state.state = "failed" }; state.mu.Unlock()
			a.DB.Create(&AuditLog{UserID: userID, ServerID: args.TargetServer, Action: "MCP build_and_deploy", Target: args.TargetPath, IP: clientIP, Status: status, Detail: "sha=" + scriptHash(args.BuildCommand), CreatedAt: time.Now()})
		}()
		mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"job_id": "transfer." + id, "deploy_job_id": targetID + "." + deployID, "state": "running"}, modern))

	case "batch_execute":
		var args struct {
			Steps []struct {
				ServerID    string `json:"server_id"`
				Command     string `json:"command"`
				Cwd         string `json:"cwd"`
				Timeout     int    `json:"timeout_seconds"`
				StopOnError bool   `json:"stop_on_error"`
			} `json:"steps"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || len(args.Steps) == 0 || len(args.Steps) > 50 {
			mcpRPCError(c, req.ID, -32602, "steps must contain 1..50 items")
			return
		}
		for i := range args.Steps {
			step := &args.Steps[i]
			id, _, err := a.resolveMCPServer(step.ServerID)
			if err != nil || strings.TrimSpace(step.Command) == "" || len(step.Command) > mcpMaxScript {
				mcpRPCError(c, req.ID, -32602, "invalid step server or command")
				return
			}
			if step.Cwd != "" && !strings.HasPrefix(step.Cwd, "/") {
				mcpRPCError(c, req.ID, -32602, "step cwd must be an absolute path")
				return
			}
			step.Command = applyMCPCommandCwd(step.Command, step.Cwd)
			if step.Timeout == 0 {
				step.Timeout = 30
			}
			if step.Timeout < 5 || step.Timeout > 600 || ((len(step.Command) > 64<<10 || step.Timeout > 60) && !a.agentSupports(id, "extended_exec")) {
				mcpRPCError(c, req.ID, -32602, "invalid step timeout or agent capability")
				return
			}
			step.ServerID = id
		}
		results := make([]mcpExecResult, 0, len(args.Steps))
		logs := make([]AuditLog, 0, len(args.Steps))
		for _, step := range args.Steps {
			id := step.ServerID
			result := a.runMCPCommand(c.Request.Context(), id, step.Command, step.Timeout)
			results = append(results, result)
			logs = append(logs, AuditLog{UserID: link.CreatedBy, ServerID: id, Action: "MCP batch_execute", Target: "/api/v1/mcp/****", IP: c.ClientIP(), Status: result.Status, Detail: "sha=" + scriptHash(step.Command), CreatedAt: time.Now()})
			if step.StopOnError && (result.Status != "completed" || result.Exit != 0) {
				break
			}
		}
		if len(logs) > 0 {
			_ = retrySQLiteWrite(func() error { return a.DB.Create(&logs).Error })
		}
		mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"results": results}, modern))

	case "get_project_overview":
		var args struct {
			ServerID   string `json:"server_id"`
			ProjectDir string `json:"project_dir"`
			MaxDepth   int    `json:"max_depth"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || !strings.HasPrefix(args.ProjectDir, "/") {
			mcpRPCError(c, req.ID, -32602, "server_id and absolute project_dir are required")
			return
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			mcpRPCError(c, req.ID, -32602, rerr.Error())
			return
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
		res := a.runMCPCommand(c.Request.Context(), args.ServerID, cmd, 20)
		mcpRPCResult(c, req.ID, mcpToolResult(res, modern))

	case "read_file_lines":
		var args struct {
			ServerID  string `json:"server_id"`
			Path      string `json:"path"`
			StartLine int    `json:"start_line"`
			EndLine   int    `json:"end_line"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || !strings.HasPrefix(args.Path, "/") {
			mcpRPCError(c, req.ID, -32602, "server_id and absolute path are required")
			return
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			mcpRPCError(c, req.ID, -32602, rerr.Error())
			return
		}
		args.ServerID = resolvedSrvID
		if args.StartLine < 1 {
			args.StartLine = 1
		}
		if args.EndLine < args.StartLine {
			args.EndLine = args.StartLine + 249
		}
		if args.EndLine-args.StartLine > 800 {
			args.EndLine = args.StartLine + 800
		}
		fileRes, err := a.mcpFileOp(args.ServerID, proto.FileOpPayload{Op: "read", Path: args.Path})
		if err != nil {
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": false, "error": err.Error()}, modern))
			return
		}
		rawBytes, err := base64.StdEncoding.DecodeString(fileRes.ContentB64)
		if err != nil {
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": false, "error": "failed to decode file content"}, modern))
			return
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
		fmt.Fprintf(&sb, "File: %s (total_lines=%d, showing=%d..%d)\n", args.Path, total, start, end)
		if total > 0 && start >= 1 {
			for i := start - 1; i < end; i++ {
				fmt.Fprintf(&sb, "%4d | %s\n", i+1, allLines[i])
			}
		}
		mcpRPCResult(c, req.ID, mcpToolResult(gin.H{
			"ok":          true,
			"path":        args.Path,
			"total_lines": total,
			"start_line":  start,
			"end_line":    end,
			"content":     sb.String(),
		}, modern))

	case "edit_file_block":
		var args struct {
			ServerID        string `json:"server_id"`
			Path            string `json:"path"`
			TargetText      string `json:"target_text"`
			ReplacementText string `json:"replacement_text"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || !strings.HasPrefix(args.Path, "/") || args.TargetText == "" {
			mcpRPCError(c, req.ID, -32602, "server_id, absolute path, and non-empty target_text are required")
			return
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			mcpRPCError(c, req.ID, -32602, rerr.Error())
			return
		}
		args.ServerID = resolvedSrvID
		fileRes, err := a.mcpFileOp(args.ServerID, proto.FileOpPayload{Op: "read", Path: args.Path})
		if err != nil {
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": false, "error": err.Error()}, modern))
			return
		}
		rawBytes, err := base64.StdEncoding.DecodeString(fileRes.ContentB64)
		if err != nil {
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": false, "error": "failed to decode original file"}, modern))
			return
		}
		original := string(rawBytes)
		useCRLF := strings.Contains(original, "\r\n")
		normOrig := strings.ReplaceAll(original, "\r\n", "\n")
		normTarget := strings.ReplaceAll(args.TargetText, "\r\n", "\n")
		normRepl := strings.ReplaceAll(args.ReplacementText, "\r\n", "\n")

		count := strings.Count(normOrig, normTarget)
		if count == 0 {
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": false, "error": "target_text not found in file; use read_file_lines to verify exact text and indentation"}, modern))
			return
		}
		if count > 1 {
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": false, "error": fmt.Sprintf("target_text matched %d places; include more surrounding lines to make it unique", count)}, modern))
			return
		}
		normUpdated := strings.Replace(normOrig, normTarget, normRepl, 1)
		if verr := validateEditedFileSyntax(args.Path, normUpdated); verr != nil {
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": false, "error": verr.Error()}, modern))
			return
		}
		updated := normUpdated
		if useCRLF {
			updated = strings.ReplaceAll(updated, "\n", "\r\n")
		}
		if len(updated) > 2<<20 {
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": false, "error": "updated file exceeds 2MB limit"}, modern))
			return
		}
		backupPath := args.Path + ".bak"
		if normUpdated != normOrig {
			_, _ = a.mcpFileOp(args.ServerID, proto.FileOpPayload{Op: "write", Path: backupPath, ContentB64: fileRes.ContentB64})
		}
		b64 := base64.StdEncoding.EncodeToString([]byte(updated))
		if _, err := a.mcpFileOp(args.ServerID, proto.FileOpPayload{Op: "write", Path: args.Path, ContentB64: b64}); err != nil {
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": false, "error": err.Error()}, modern))
			return
		}
		diffSnippet := buildUnifiedContextDiff(args.Path, normOrig, normUpdated, normTarget, normRepl)
		_ = retrySQLiteWrite(func() error {
			return a.DB.Create(&AuditLog{UserID: link.CreatedBy, ServerID: args.ServerID, Action: "MCP edit_file_block", Target: args.Path, IP: c.ClientIP(), Status: "ok", Detail: fmt.Sprintf("bytes=%d", len(updated)), CreatedAt: time.Now()}).Error
		})
		mcpRPCResult(c, req.ID, mcpToolResult(gin.H{
			"ok":     true,
			"path":   args.Path,
			"bytes":  len(updated),
			"backup": backupPath,
			"diff":   diffSnippet,
		}, modern))

	case "write_file":
		var args struct {
			ServerID string `json:"server_id"`
			Path     string `json:"path"`
			Content  string `json:"content"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || !strings.HasPrefix(args.Path, "/") {
			mcpRPCError(c, req.ID, -32602, "server_id and absolute path are required")
			return
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			mcpRPCError(c, req.ID, -32602, rerr.Error())
			return
		}
		args.ServerID = resolvedSrvID
		if len(args.Content) > 2<<20 {
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": false, "error": "content exceeds 2MB limit"}, modern))
			return
		}
		parent := path.Dir(args.Path)
		if parent != "/" && parent != "." {
			_, _ = a.mcpFileOp(args.ServerID, proto.FileOpPayload{Op: "mkdir", Path: parent})
		}
		b64 := base64.StdEncoding.EncodeToString([]byte(args.Content))
		if _, err := a.mcpFileOp(args.ServerID, proto.FileOpPayload{Op: "write", Path: args.Path, ContentB64: b64}); err != nil {
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": false, "error": err.Error()}, modern))
			return
		}
		_ = retrySQLiteWrite(func() error {
			return a.DB.Create(&AuditLog{UserID: link.CreatedBy, ServerID: args.ServerID, Action: "MCP write_file", Target: args.Path, IP: c.ClientIP(), Status: "ok", Detail: fmt.Sprintf("bytes=%d", len(args.Content)), CreatedAt: time.Now()}).Error
		})
		mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": true, "path": args.Path, "bytes": len(args.Content)}, modern))

	case "search_code":
		var args struct {
			ServerID     string `json:"server_id"`
			ProjectDir   string `json:"project_dir"`
			Query        string `json:"query"`
			IsRegex      bool   `json:"is_regex"`
			FileGlob     string `json:"file_glob"`
			ContextLines int    `json:"context_lines"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || !strings.HasPrefix(args.ProjectDir, "/") || strings.TrimSpace(args.Query) == "" {
			mcpRPCError(c, req.ID, -32602, "server_id, absolute project_dir, and non-empty query are required")
			return
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			mcpRPCError(c, req.ID, -32602, rerr.Error())
			return
		}
		args.ServerID = resolvedSrvID
		if args.ContextLines < 0 {
			args.ContextLines = 0
		}
		if args.ContextLines > 3 {
			args.ContextLines = 3
		}
		cmd := buildMCPSearchCommand(args.ProjectDir, args.Query, args.IsRegex, args.FileGlob, args.ContextLines)
		res := a.runMCPCommand(c.Request.Context(), args.ServerID, cmd, 20)
		mcpRPCResult(c, req.ID, mcpToolResult(res, modern))

	case "git_checkpoint":
		var args struct {
			ServerID   string `json:"server_id"`
			ProjectDir string `json:"project_dir"`
			Action     string `json:"action"`
			Message    string `json:"message"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || !strings.HasPrefix(args.ProjectDir, "/") {
			mcpRPCError(c, req.ID, -32602, "server_id, absolute project_dir, and action are required")
			return
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			mcpRPCError(c, req.ID, -32602, rerr.Error())
			return
		}
		args.ServerID = resolvedSrvID
		qDir := shellSingleQuote(args.ProjectDir)
		var cmd string
		switch args.Action {
		case "status":
			cmd = fmt.Sprintf("git -C %s status -s && echo \"---\" && git -C %s log -n 5 --oneline", qDir, qDir)
		case "diff":
			cmd = fmt.Sprintf("git -C %s diff | head -n 400", qDir)
		case "checkpoint":
			msg := strings.TrimSpace(args.Message)
			if msg == "" {
				msg = "mcp checkpoint " + time.Now().Format("2006-01-02 15:04:05")
			}
			cmd = fmt.Sprintf("cd %s && git add -A && (git diff --cached --quiet && echo \"Nothing to commit, working tree clean\" || git commit -m %s)", qDir, shellSingleQuote(msg))
		case "rollback":
			cmd = fmt.Sprintf("cd %s && git reset --hard HEAD && git status -s", qDir)
		default:
			mcpRPCError(c, req.ID, -32602, "action must be one of: status, checkpoint, diff, rollback")
			return
		}
		res := a.runMCPCommand(c.Request.Context(), args.ServerID, cmd, 20)
		a.DB.Create(&AuditLog{UserID: link.CreatedBy, ServerID: args.ServerID, Action: "MCP git_" + args.Action, Target: args.ProjectDir, IP: c.ClientIP(), Status: "ok", Detail: args.Action, CreatedAt: time.Now()})
		mcpRPCResult(c, req.ID, mcpToolResult(res, modern))

	case "transfer_file":
		var args struct {
			SrcServer string `json:"src_server"`
			SrcPath   string `json:"src_path"`
			DstServer string `json:"dst_server"`
			DstPath   string `json:"dst_path"`
			Chmod     string `json:"chmod"`
			TransferID string `json:"transfer_id"`
			Async bool `json:"async"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.SrcServer == "" || args.DstServer == "" || !strings.HasPrefix(args.SrcPath, "/") || !strings.HasPrefix(args.DstPath, "/") {
			mcpRPCError(c, req.ID, -32602, "src_server, dst_server, and absolute src_path/dst_path are required")
			return
		}
		id, err := newMCPTransferID(args.TransferID)
		if err != nil { mcpRPCError(c, req.ID, -32602, "invalid transfer_id"); return }
		state := &mcpTransferState{state: "running"}
		a.mcpTransferMu.Lock()
		if previous := a.mcpTransfers[id]; previous != nil {
			previous.mu.Lock()
			running := previous.state == "running"
			previous.mu.Unlock()
			if running { a.mcpTransferMu.Unlock(); mcpRPCError(c, req.ID, -32602, "transfer already running"); return }
		}
		a.mcpTransfers[id] = state
		a.mcpTransferMu.Unlock()
		userID, clientIP := link.CreatedBy, c.ClientIP()
		run := func(ctx context.Context) gin.H {
			res := a.mcpTransfer(ctx, args.SrcServer, args.SrcPath, args.DstServer, args.DstPath, args.Chmod, id, state)
			status := "fail"
			if res["ok"] == true { status = "ok" }
			state.mu.Lock(); state.result = res; state.state = "completed"; if status != "ok" { state.state = "failed" }; state.mu.Unlock()
			a.DB.Create(&AuditLog{UserID: userID, ServerID: args.DstServer, Action: "MCP transfer_file", Target: args.SrcServer + ":" + args.SrcPath + " -> " + args.DstPath, IP: clientIP, Status: status, Detail: fmt.Sprintf("%v", res["bytes"]), CreatedAt: time.Now()})
			return res
		}
		if args.Async {
			go run(context.Background())
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"job_id": "transfer." + id, "transfer_id": id, "state": "running"}, modern))
			return
		}
		mcpRPCResult(c, req.ID, mcpToolResult(run(c.Request.Context()), modern))

	case "inspect_service":
		var args struct {
			ServerID string `json:"server_id"`
			Target   string `json:"target"`
			Lines    int    `json:"lines"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.ServerID == "" || strings.TrimSpace(args.Target) == "" {
			mcpRPCError(c, req.ID, -32602, "server_id and target are required")
			return
		}
		resolvedSrvID, _, rerr := a.resolveMCPServer(args.ServerID)
		if rerr != nil {
			mcpRPCError(c, req.ID, -32602, rerr.Error())
			return
		}
		if args.Lines < 10 || args.Lines > 200 {
			args.Lines = 40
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
		mcpRPCResult(c, req.ID, mcpToolResult(res, modern))

	default:
		mcpRPCError(c, req.ID, -32602, "unknown tool: "+call.Name)
	}
}

func (a *App) runMCPCommand(ctx context.Context, serverID, command string, timeout int) mcpExecResult {
	start := time.Now()
	result := mcpExecResult{ServerID: serverID, Status: "error", Exit: -1}
	var server Server
	if a.DB.Select("id", "name", "agent_version").Where("id = ?", serverID).First(&server).Error != nil {
		result.Status = "not_found"
		result.Err = "server not found"
		result.DurationMs = time.Since(start).Milliseconds()
		return result
	}
	result.Name = server.Name
	if !serverCapabilities(server.AgentVersion)["exec_stream"] {
		result.Status = "unsupported"
		result.Err = "agent too old, please upgrade to 0.6.0+"
		result.DurationMs = time.Since(start).Milliseconds()
		return result
	}

	session := "mcp-" + uuid.NewString()[:8]
	ch, unsub := a.Hub.SubscribeExec(session)
	defer unsub()
	if err := a.Hub.Send(serverID, proto.CmdExecStream, map[string]any{"session": session, "op": "start", "script": command, "timeout": timeout}); err != nil {
		if err == errOffline {
			result.Status = "offline"
			result.Err = "agent offline"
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
			result.Output = output.String()
			result.Err = "request cancelled"
			result.DurationMs = time.Since(start).Milliseconds()
			return result
		case <-deadline.C:
			_ = a.Hub.Send(serverID, proto.CmdExecStream, map[string]any{"session": session, "op": "stop"})
			result.Status = "timeout"
			result.Output = output.String()
			result.Err = "command timeout"
			result.DurationMs = time.Since(start).Milliseconds()
			return result
		case raw, ok := <-ch:
			if !ok {
				result.Output = output.String()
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
			}
			if !payload.Done {
				continue
			}
			result.Status = "completed"
			result.Completed = true
			result.Output = output.String()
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
