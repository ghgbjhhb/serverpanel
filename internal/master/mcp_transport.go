package master

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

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
