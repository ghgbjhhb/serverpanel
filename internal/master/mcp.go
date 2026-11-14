package master

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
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

const (
	mcpTTLMin    = 3600
	mcpTTLMax    = 10 * 365 * 24 * 3600
	mcpMaxScript = 64 << 10 // 64KB, matching Agent execMaxScript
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
			"transfer_file", "inspect_service",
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
	result := gin.H{
		"content":           []gin.H{{"type": "text", "text": string(body)}},
		"structuredContent": data,
	}
	if modern {
		result["resultType"] = "complete"
	}
	return result
}

func mcpToolDefinitions() []gin.H {
	return []gin.H{
		{
			"name":        "list_servers",
			"description": "List servers managed by this panel with their current online status and basic system information.",
			"inputSchema": gin.H{"type": "object", "properties": gin.H{}, "additionalProperties": false},
		},
		{
			"name":        "check_servers",
			"description": "Check the current status of selected managed servers by server ID.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_ids"}, "additionalProperties": false,
				"properties": gin.H{"server_ids": gin.H{"type": "array", "minItems": 1, "maxItems": 50, "items": gin.H{"type": "string"}}},
			},
		},
		{
			"name":        "execute_command",
			"description": "Execute one shell command on one or more managed servers. Each target runs in an independent one-shot process (use && to chain commands).",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_ids", "command"}, "additionalProperties": false,
				"properties": gin.H{
					"server_ids":      gin.H{"type": "array", "minItems": 1, "maxItems": 50, "items": gin.H{"type": "string"}},
					"command":         gin.H{"type": "string", "minLength": 1, "maxLength": mcpMaxScript},
					"timeout_seconds": gin.H{"type": "integer", "minimum": 5, "maximum": 60, "default": 30},
				},
			},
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
		},
		{
			"name":        "search_code",
			"description": "Search for a text pattern or regex across files in a project directory on a target server, returning file paths, line numbers, and matching lines (up to 60 hits).",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"server_id", "project_dir", "query"}, "additionalProperties": false,
				"properties": gin.H{
					"server_id":   gin.H{"type": "string"},
					"project_dir": gin.H{"type": "string", "description": "Absolute path to project directory"},
					"query":       gin.H{"type": "string", "description": "Text or regex pattern to search"},
					"is_regex":    gin.H{"type": "boolean", "default": false},
				},
			},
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
		},
		{
			"name":        "transfer_file",
			"description": "Transfer a file (up to 100MB, including compiled binaries) between any two managed servers or 'master' with SHA256 verification. Server parameters accept UUID, server name, IP, or 'master'.",
			"inputSchema": gin.H{
				"type": "object", "required": []string{"src_server", "src_path", "dst_server", "dst_path"}, "additionalProperties": false,
				"properties": gin.H{
					"src_server": gin.H{"type": "string", "description": "Source server UUID, name, IP, or 'master'"},
					"src_path":   gin.H{"type": "string", "description": "Absolute source file path"},
					"dst_server": gin.H{"type": "string", "description": "Destination server UUID, name, IP, or 'master'"},
					"dst_path":   gin.H{"type": "string", "description": "Absolute destination file path"},
					"chmod":      gin.H{"type": "string", "description": "Optional octal mode on destination, e.g. '0755'"},
				},
			},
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
		},
	}
}

const mcpServerInstructions = "Server parameters accept UUID, server name, IPv4, or 'master' (for transfer_file). For coding tasks: use get_project_overview and search_code to locate files, read_file_lines to inspect code with line numbers, edit_file_block for surgical block replacements (or write_file for new files), git_checkpoint to save/rollback snapshots, transfer_file to push binaries/artifacts across servers with SHA256 verification, inspect_service to check systemd/docker/ports, and execute_command (chaining steps with &&) for builds and restarts."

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
		if version == "" {
			version = "2025-03-26"
		}
		c.Header("Mcp-Session-Id", uuid.NewString())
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
	if a.DB.Select("id", "name").Where("name = ? OR ipv4 = ?", ref, ref).First(&srv).Error == nil {
		return srv.ID, srv.Name, nil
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
	for _, r := range refs {
		id, _, err := a.resolveMCPServer(r)
		if err != nil {
			return nil, err
		}
		out = append(out, id)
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
	trace, err := a.Hub.SendTrace(serverID, proto.CmdFileOp, map[string]any{
		"op": p.Op, "path": p.Path, "path2": p.Path2, "content_b64": p.ContentB64,
	})
	if err == errOffline {
		return nil, errors.New("agent offline")
	}
	if err == errPendingFull {
		return nil, errors.New("too many pending commands on agent")
	}
	if err != nil {
		return nil, errors.New("failed to send file op to agent")
	}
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
			items = append(items, mcpServerView{ID: servers[i].ID, Name: servers[i].Name, IPv4: servers[i].IPv4, IPv6: servers[i].IPv6, OS: servers[i].OS, Arch: servers[i].Arch, AgentVersion: servers[i].AgentVersion, Status: servers[i].Status, LastHeartbeat: servers[i].LastHeartbeat})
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
		items := make([]any, 0, len(args.ServerIDs))
		for _, rawID := range args.ServerIDs {
			id, _, rerr := a.resolveMCPServer(rawID)
			if rerr != nil {
				items = append(items, gin.H{"id": rawID, "status": "not_found", "error": rerr.Error()})
				continue
			}
			var server Server
			if a.DB.Omit("LastMetrics").Where("id = ?", id).First(&server).Error != nil {
				items = append(items, gin.H{"id": rawID, "status": "not_found"})
				continue
			}
			a.fillLive(&server, false)
			items = append(items, mcpServerView{ID: server.ID, Name: server.Name, IPv4: server.IPv4, IPv6: server.IPv6, OS: server.OS, Arch: server.Arch, AgentVersion: server.AgentVersion, Status: server.Status, LastHeartbeat: server.LastHeartbeat})
		}
		mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"servers": items}, modern))

	case "execute_command":
		var args struct {
			ServerIDs []string `json:"server_ids"`
			Command   string   `json:"command"`
			Timeout   int      `json:"timeout_seconds"`
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || len(args.ServerIDs) == 0 || len(args.ServerIDs) > 50 || strings.TrimSpace(args.Command) == "" || len(args.Command) > mcpMaxScript {
			mcpRPCError(c, req.ID, -32602, "server_ids must contain 1..50 IDs and command must be 1..65536 bytes")
			return
		}
		if args.Timeout == 0 {
			args.Timeout = 30
		}
		if args.Timeout < 5 || args.Timeout > 60 {
			mcpRPCError(c, req.ID, -32602, "timeout_seconds must be 5..60")
			return
		}
		resolvedIDs, rerr := a.resolveMCPServerIDs(args.ServerIDs)
		if rerr != nil {
			mcpRPCError(c, req.ID, -32602, rerr.Error())
			return
		}
		results := make([]mcpExecResult, len(resolvedIDs))
		var wg sync.WaitGroup
		for i, serverID := range resolvedIDs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i] = a.runMCPCommand(c.Request.Context(), serverID, args.Command, args.Timeout)
				status := "ok"
				if results[i].Status != "completed" {
					status = "fail"
				}
				a.DB.Create(&AuditLog{UserID: link.CreatedBy, ServerID: serverID, Action: "MCP execute_command", Target: "/api/v1/mcp/****", IP: c.ClientIP(), Status: status, Detail: "sha=" + scriptHash(args.Command) + " len=" + strconv.Itoa(len(args.Command)), CreatedAt: time.Now()})
			}()
		}
		wg.Wait()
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
		updated := strings.Replace(normOrig, normTarget, normRepl, 1)
		if useCRLF {
			updated = strings.ReplaceAll(updated, "\n", "\r\n")
		}
		if len(updated) > 2<<20 {
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": false, "error": "updated file exceeds 2MB limit"}, modern))
			return
		}
		b64 := base64.StdEncoding.EncodeToString([]byte(updated))
		if _, err := a.mcpFileOp(args.ServerID, proto.FileOpPayload{Op: "write", Path: args.Path, ContentB64: b64}); err != nil {
			mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": false, "error": err.Error()}, modern))
			return
		}
		a.DB.Create(&AuditLog{UserID: link.CreatedBy, ServerID: args.ServerID, Action: "MCP edit_file_block", Target: args.Path, IP: c.ClientIP(), Status: "ok", Detail: fmt.Sprintf("bytes=%d", len(updated)), CreatedAt: time.Now()})
		mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": true, "path": args.Path, "bytes": len(updated)}, modern))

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
		a.DB.Create(&AuditLog{UserID: link.CreatedBy, ServerID: args.ServerID, Action: "MCP write_file", Target: args.Path, IP: c.ClientIP(), Status: "ok", Detail: fmt.Sprintf("bytes=%d", len(args.Content)), CreatedAt: time.Now()})
		mcpRPCResult(c, req.ID, mcpToolResult(gin.H{"ok": true, "path": args.Path, "bytes": len(args.Content)}, modern))

	case "search_code":
		var args struct {
			ServerID   string `json:"server_id"`
			ProjectDir string `json:"project_dir"`
			Query      string `json:"query"`
			IsRegex    bool   `json:"is_regex"`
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
		grepFlag := "-rnF"
		if args.IsRegex {
			grepFlag = "-rnE"
		}
		qDir := shellSingleQuote(args.ProjectDir)
		qQuery := shellSingleQuote(args.Query)
		cmd := fmt.Sprintf("if [ ! -d %s ]; then echo \"ERROR: directory not found\"; exit 1; fi\n"+
			"grep %s --exclude-dir=.git --exclude-dir=node_modules --exclude-dir=__pycache__ --exclude-dir=.venv --exclude-dir=venv --exclude-dir=dist --exclude-dir=build -- %s %s | head -n 60 || true", qDir, grepFlag, qQuery, qDir)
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
		}
		if err := json.Unmarshal(call.Arguments, &args); err != nil || args.SrcServer == "" || args.DstServer == "" || !strings.HasPrefix(args.SrcPath, "/") || !strings.HasPrefix(args.DstPath, "/") {
			mcpRPCError(c, req.ID, -32602, "src_server, dst_server, and absolute src_path/dst_path are required")
			return
		}
		res := a.runMCPTransferFile(c.Request.Context(), args.SrcServer, args.SrcPath, args.DstServer, args.DstPath, args.Chmod)
		status := "ok"
		if okVal, _ := res["ok"].(bool); !okVal {
			status = "fail"
		}
		a.DB.Create(&AuditLog{UserID: link.CreatedBy, ServerID: args.DstServer, Action: "MCP transfer_file", Target: args.SrcServer + ":" + args.SrcPath + " -> " + args.DstPath, IP: c.ClientIP(), Status: status, Detail: fmt.Sprintf("%v", res["bytes"]), CreatedAt: time.Now()})
		mcpRPCResult(c, req.ID, mcpToolResult(res, modern))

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
  ss -tulpn | grep -E ":$T" || echo "(no listener on port $T)"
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

func (a *App) runMCPTransferFile(ctx context.Context, srcRef, srcPath, dstRef, dstPath, chmodMode string) gin.H {
	const maxTransferBytes = 100 << 20 // 100MB
	const chunkBytes = 1500 * 1024    // 1.5MB raw (<2MB Agent fileOp limit)

	readFrom := func(ref, p string) ([]byte, error) {
		if strings.EqualFold(strings.TrimSpace(ref), "master") || strings.EqualFold(strings.TrimSpace(ref), "local") {
			st, err := os.Stat(p)
			if err != nil {
				return nil, err
			}
			if st.IsDir() {
				return nil, errors.New("source path is a directory")
			}
			if st.Size() > maxTransferBytes {
				return nil, fmt.Errorf("file exceeds %dMB limit", maxTransferBytes>>20)
			}
			return os.ReadFile(p)
		}
		srvID, _, err := a.resolveMCPServer(ref)
		if err != nil {
			return nil, err
		}
		if fileRes, err := a.mcpFileOp(srvID, proto.FileOpPayload{Op: "read", Path: p}); err == nil {
			return base64.StdEncoding.DecodeString(fileRes.ContentB64)
		}
		sizeRes := a.runMCPCommand(ctx, srvID, fmt.Sprintf("stat -c %%s %s", shellSingleQuote(p)), 15)
		if sizeRes.Exit != 0 {
			return nil, fmt.Errorf("stat failed on %s: %s", ref, strings.TrimSpace(sizeRes.Output))
		}
		totalSize, err := strconv.ParseInt(strings.TrimSpace(sizeRes.Output), 10, 64)
		if err != nil || totalSize < 0 {
			return nil, fmt.Errorf("invalid remote file size: %s", sizeRes.Output)
		}
		if totalSize > maxTransferBytes {
			return nil, fmt.Errorf("file exceeds %dMB limit", maxTransferBytes>>20)
		}
		var buf []byte
		for offset := int64(0); offset < totalSize; offset += chunkBytes {
			length := int64(chunkBytes)
			if offset+length > totalSize {
				length = totalSize - offset
			}
			cmd := fmt.Sprintf("python3 -c \"import base64; f=open(%s,'rb'); f.seek(%d); print(base64.b64encode(f.read(%d)).decode(), end='')\"",
				shellSingleQuote(p), offset, length)
			chunkRes := a.runMCPCommand(ctx, srvID, cmd, 30)
			if chunkRes.Exit != 0 {
				return nil, fmt.Errorf("chunk read failed at offset %d: %s", offset, chunkRes.Err)
			}
			part, err := base64.StdEncoding.DecodeString(strings.TrimSpace(chunkRes.Output))
			if err != nil {
				return nil, fmt.Errorf("base64 decode failed at offset %d: %v", offset, err)
			}
			buf = append(buf, part...)
		}
		return buf, nil
	}

	writeTo := func(ref, p string, data []byte, mode string) error {
		if strings.EqualFold(strings.TrimSpace(ref), "master") || strings.EqualFold(strings.TrimSpace(ref), "local") {
			if err := os.MkdirAll(path.Dir(p), 0755); err != nil {
				return err
			}
			tmp := p + ".tmp." + uuid.NewString()[:8]
			if err := os.WriteFile(tmp, data, 0644); err != nil {
				return err
			}
			if mode != "" {
				if m, err := strconv.ParseUint(mode, 8, 32); err == nil {
					_ = os.Chmod(tmp, os.FileMode(m))
				}
			}
			return os.Rename(tmp, p)
		}
		srvID, _, err := a.resolveMCPServer(ref)
		if err != nil {
			return err
		}
		parent := path.Dir(p)
		if parent != "/" && parent != "." {
			_, _ = a.mcpFileOp(srvID, proto.FileOpPayload{Op: "mkdir", Path: parent})
		}
		if len(data) <= 2<<20 {
			b64 := base64.StdEncoding.EncodeToString(data)
			if _, err := a.mcpFileOp(srvID, proto.FileOpPayload{Op: "write", Path: p, ContentB64: b64}); err != nil {
				return err
			}
		} else {
			tmpDir := "/tmp/.mcp_xfer_" + uuid.NewString()[:8]
			_, _ = a.mcpFileOp(srvID, proto.FileOpPayload{Op: "mkdir", Path: tmpDir})
			var partPaths []string
			for i := 0; i*chunkBytes < len(data); i++ {
				start := i * chunkBytes
				end := start + chunkBytes
				if end > len(data) {
					end = len(data)
				}
				partFile := fmt.Sprintf("%s/part_%04d", tmpDir, i)
				b64 := base64.StdEncoding.EncodeToString(data[start:end])
				if _, err := a.mcpFileOp(srvID, proto.FileOpPayload{Op: "write", Path: partFile, ContentB64: b64}); err != nil {
					_ = a.runMCPCommand(ctx, srvID, "rm -rf "+shellSingleQuote(tmpDir), 10)
					return fmt.Errorf("write chunk %d failed: %v", i, err)
				}
				partPaths = append(partPaths, shellSingleQuote(partFile))
			}
			tmpTarget := p + ".tmp." + uuid.NewString()[:8]
			assembleCmd := fmt.Sprintf("cat %s > %s && rm -rf %s && mv %s %s",
				strings.Join(partPaths, " "),
				shellSingleQuote(tmpTarget),
				shellSingleQuote(tmpDir),
				shellSingleQuote(tmpTarget),
				shellSingleQuote(p),
			)
			asmRes := a.runMCPCommand(ctx, srvID, assembleCmd, 30)
			if asmRes.Exit != 0 {
				return fmt.Errorf("assemble failed: %s %s", asmRes.Err, asmRes.Output)
			}
		}
		if mode != "" {
			if _, err := strconv.ParseUint(mode, 8, 32); err == nil {
				_ = a.runMCPCommand(ctx, srvID, fmt.Sprintf("chmod %s %s", mode, shellSingleQuote(p)), 10)
			}
		}
		return nil
	}

	start := time.Now()
	data, err := readFrom(srcRef, srcPath)
	if err != nil {
		return gin.H{"ok": false, "error": "read source failed: " + err.Error()}
	}
	sum := sha256.Sum256(data)
	expectedSHA := hex.EncodeToString(sum[:])

	if err := writeTo(dstRef, dstPath, data, strings.TrimSpace(chmodMode)); err != nil {
		return gin.H{"ok": false, "error": "write destination failed: " + err.Error()}
	}

	var actualSHA string
	if strings.EqualFold(strings.TrimSpace(dstRef), "master") || strings.EqualFold(strings.TrimSpace(dstRef), "local") {
		if dstBytes, err := os.ReadFile(dstPath); err == nil {
			s := sha256.Sum256(dstBytes)
			actualSHA = hex.EncodeToString(s[:])
		}
	} else if dstID, _, err := a.resolveMCPServer(dstRef); err == nil {
		vRes := a.runMCPCommand(ctx, dstID, fmt.Sprintf("sha256sum %s | awk '{print $1}'", shellSingleQuote(dstPath)), 15)
		actualSHA = strings.TrimSpace(vRes.Output)
	}

	if actualSHA != "" && actualSHA != expectedSHA {
		return gin.H{"ok": false, "error": fmt.Sprintf("SHA256 mismatch: expected %s, got %s", expectedSHA, actualSHA)}
	}

	return gin.H{
		"ok":          true,
		"src":         srcRef + ":" + srcPath,
		"dst":         dstRef + ":" + dstPath,
		"bytes":       len(data),
		"sha256":      expectedSHA,
		"duration_ms": time.Since(start).Milliseconds(),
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
		c.Header("Access-Control-Allow-Headers", "Content-Type, Accept, Authorization, Mcp-Session-Id, MCP-Protocol-Version, Last-Event-ID")
		c.Header("Access-Control-Expose-Headers", "Mcp-Session-Id, MCP-Protocol-Version")
		if c.Request.Method == http.MethodOptions {
			c.Status(http.StatusNoContent)
			c.Abort()
			return
		}
		c.Next()
	}
}
