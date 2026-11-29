package master

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// mcpToolHandlers 是 tools/call 的分发表：工具名 → 处理函数。
// 处理函数签名统一为 (app, gin 上下文, JSON-RPC 请求 id, 链接, 工具 arguments)，
// 保证每个工具里的 mcpToolError / mcpRPCErrorObj 都使用准确的 req.ID。
var mcpToolHandlers = map[string]func(*App, *gin.Context, json.RawMessage, MCPLink, json.RawMessage) gin.H{
	"list_servers":         (*App).mcpToolListServers,
	"check_servers":        (*App).mcpToolCheckServers,
	"execute_command":      (*App).mcpToolExecuteCommand,
	"check_job":            (*App).mcpToolCheckJob,
	"build_and_deploy":     (*App).mcpToolBuildAndDeploy,
	"get_project_overview": (*App).mcpToolGetProjectOverview,
	"list_dir":             (*App).mcpToolListDir,
	"read_file_lines":      (*App).mcpToolReadFileLines,
	"edit_file_block":      (*App).mcpToolEditFileBlock,
	"write_file":           (*App).mcpToolWriteFile,
	"search_code":          (*App).mcpToolSearchCode,
	"git_checkpoint":       (*App).mcpToolGitCheckpoint,
	"transfer_file":        (*App).mcpToolTransferFile,
	"inspect_service":      (*App).mcpToolInspectService,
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
	handler, ok := mcpToolHandlers[call.Name]
	if !ok {
		return mcpRPCErrorObj(req.ID, -32602, "unknown tool: "+call.Name)
	}
	return handler(a, c, req.ID, link, call.Arguments)
}

// list_servers：列出受管服务器及在线状态；project 作用域链接只能看到自己的服务器。
func (a *App) mcpToolListServers(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	var servers []Server
	if err := a.DB.Omit("LastMetrics").Order("created_at desc").Find(&servers).Error; err != nil {
		return mcpRPCErrorObj(id, -32603, "server list unavailable")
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
	return mcpRPCResultObj(id, mcpToolResult(out))
}

func (a *App) mcpToolCheckServers(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	var in struct {
		ServerIDs []string `json:"server_ids"`
	}
	if err := json.Unmarshal(args, &in); err != nil || len(in.ServerIDs) == 0 || len(in.ServerIDs) > 50 {
		return mcpRPCErrorObj(id, -32602, "server_ids must contain 1..50 server IDs")
	}
	if link.Scope == mcpScopeProject {
		for _, sid := range in.ServerIDs {
			if sid != link.ProjectServerID {
				return mcpToolError(id, "server is outside this project link")
			}
		}
	}
	ids, err := a.resolveMCPServerIDs(in.ServerIDs)
	if err != nil {
		return mcpRPCErrorObj(id, -32602, err.Error())
	}
	items := make([]any, 0, len(ids))
	for _, sid := range ids {
		var server Server
		if a.DB.Omit("LastMetrics").Where("id = ?", sid).First(&server).Error != nil {
			items = append(items, gin.H{"id": sid, "status": "not_found"})
			continue
		}
		a.fillLive(&server, false)
		items = append(items, mcpServerView{ID: server.ID, Name: server.Name, Group: server.Group, Tags: server.Tags, IPv4: server.IPv4, IPv6: server.IPv6, OS: server.OS, Arch: server.Arch, AgentVersion: server.AgentVersion, Status: server.Status, LastHeartbeat: server.LastHeartbeat})
	}
	return mcpRPCResultObj(id, mcpToolResult(gin.H{"servers": items}))
}

func (a *App) mcpToolExecuteCommand(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	var in struct {
		ServerIDs      []string `json:"server_ids"`
		Command        string   `json:"command"`
		Cwd            string   `json:"cwd"`
		Timeout        int      `json:"timeout_seconds"`
		Async          *bool    `json:"async"`
		GroupIdentical *bool    `json:"group_identical"`
	}
	if err := json.Unmarshal(args, &in); err != nil || len(in.ServerIDs) == 0 || len(in.ServerIDs) > 50 || strings.TrimSpace(in.Command) == "" || len(in.Command) > mcpMaxScript {
		return mcpRPCErrorObj(id, -32602, "server_ids must contain 1..50 IDs and command must be 1..524288 bytes")
	}
	if in.Cwd != "" && !mcpAbsolutePath(in.Cwd) {
		return mcpRPCErrorObj(id, -32602, "cwd must be an absolute path")
	}
	autoAsync := false
	runAsync := false
	if in.Async != nil {
		runAsync = *in.Async
	} else if shouldAutoAsyncCommand(in.Command, in.Timeout) {
		runAsync = true
		autoAsync = true
	}
	if in.Timeout == 0 && !runAsync {
		in.Timeout = 30
	}
	if (in.Timeout != 0 && in.Timeout < 5) || in.Timeout > 600 {
		return mcpRPCErrorObj(id, -32602, "timeout_seconds must be 5..600")
	}
	resolvedIDs, rerr := a.resolveMCPServerIDs(in.ServerIDs)
	if rerr != nil {
		return mcpRPCErrorObj(id, -32602, rerr.Error())
	}
	commands := make(map[string]string, len(resolvedIDs))
	windows := make(map[string]bool, len(resolvedIDs))
	for _, serverID := range resolvedIDs {
		windows[serverID] = a.mcpWindows(serverID)
		if windows[serverID] {
			if in.Cwd != "" && !mcpWindowsPath(in.Cwd) {
				return mcpRPCErrorObj(id, -32602, "Windows cwd must be a drive-rooted path")
			}
			commands[serverID] = mcpWindowsCommandCwd(in.Command, in.Cwd)
			continue
		}
		if in.Cwd != "" && !strings.HasPrefix(in.Cwd, "/") {
			return mcpRPCErrorObj(id, -32602, "Linux cwd must be absolute")
		}
		commands[serverID] = applyMCPCommandCwd(in.Command, in.Cwd)
	}
	if runAsync {
		jobTimeout := in.Timeout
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
		return mcpRPCResultObj(id, mcpToolResult(resp))
	}
	for _, serverID := range resolvedIDs {
		if (len(commands[serverID]) > 64<<10 || in.Timeout > 60) && !a.agentSupports(serverID, "extended_exec") {
			return mcpRPCErrorObj(id, -32602, "agent upgrade required for long scripts or timeouts")
		}
	}
	results := make([]mcpExecResult, len(resolvedIDs))
	logs := make([]AuditLog, len(resolvedIDs))
	var wg sync.WaitGroup
	for i, serverID := range resolvedIDs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = a.runMCPCommandForOS(c.Request.Context(), serverID, commands[serverID], in.Timeout, windows[serverID])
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
	groupIdentical := in.GroupIdentical == nil || *in.GroupIdentical
	if groupIdentical && len(results) > 1 {
		out["summary"] = summarizeMCPExecResults(results)
	}
	return mcpRPCResultObj(id, mcpToolResult(out))
}

func (a *App) mcpToolCheckJob(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	var in struct {
		JobID       string `json:"job_id"`
		Offset      int64  `json:"offset"`
		MaxBytes    int    `json:"max_bytes"`
		WaitSeconds int    `json:"wait_seconds"`
	}
	if err := json.Unmarshal(args, &in); err != nil || in.JobID == "" {
		return mcpRPCErrorObj(id, -32602, "job_id required")
	}
	wait := in.WaitSeconds
	if wait < 0 {
		wait = 0
	}
	if wait > 30 {
		wait = 30
	}
	deadline := time.Now().Add(time.Duration(wait) * time.Second)
	for {
		res := a.checkMCPJob(c.Request.Context(), in.JobID, in.Offset, in.MaxBytes)
		// 仅当 ok 显式为 false 时才是失败；transfer 快照/磁盘记录不带 ok 键，
		// 属于合法的 running/completed 状态，不能误判。
		if okv, has := res["ok"].(bool); has && !okv {
			return mcpToolError(id, fmt.Sprint(res["error"]))
		}
		state, _ := res["state"].(string)
		if state != "running" || wait == 0 || !time.Now().Before(deadline) {
			return mcpRPCResultObj(id, mcpToolResult(res))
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
			return mcpToolError(id, "request cancelled")
		case <-time.After(sleep):
		}
	}
}

func (a *App) mcpToolBuildAndDeploy(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	var in mcpDeployRequest
	if err := json.Unmarshal(args, &in); err != nil || in.BuildServer == "" || in.TargetServer == "" || in.Service == "" || strings.TrimSpace(in.BuildCommand) == "" || len(in.BuildCommand) > mcpMaxScript || !strings.HasPrefix(in.ProjectDir, "/") || !strings.HasPrefix(in.ArtifactPath, "/") || !strings.HasPrefix(in.TargetPath, "/") {
		return mcpRPCErrorObj(id, -32602, "build server, paths, command, target and service are required")
	}
	targetID, _, err := a.resolveMCPServer(in.TargetServer)
	if err != nil {
		return mcpRPCErrorObj(id, -32602, err.Error())
	}
	transferID, deployID := uuid.NewString(), uuid.NewString()
	state := &mcpTransferState{state: "running"}
	a.mcpTransferMu.Lock()
	a.mcpTransfers[transferID] = state
	a.mcpTransferMu.Unlock()
	a.recordTask("transfer."+transferID, "deploy", targetID)
	userID, clientIP := link.CreatedBy, c.ClientIP()
	go func() {
		result := a.runMCPDeploy(context.Background(), in, transferID, deployID, state)
		finishMCPTransfer(state, result)
		state.persist(transferID, true)
		a.updateTask("transfer."+transferID, state.snapshot(transferID))
		status := "fail"
		if result["ok"] == true {
			status = "ok"
		}
		a.DB.Create(&AuditLog{UserID: userID, ServerID: in.TargetServer, Action: "MCP build_and_deploy", Target: in.TargetPath, IP: clientIP, Status: status, Detail: "sha=" + scriptHash(in.BuildCommand), CreatedAt: time.Now()})
	}()
	return mcpRPCResultObj(id, mcpToolResult(gin.H{"job_id": "transfer." + transferID, "deploy_job_id": targetID + "." + deployID, "state": "running"}))
}

func (a *App) mcpToolGetProjectOverview(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	var in struct {
		ServerID   string `json:"server_id"`
		ProjectDir string `json:"project_dir"`
		MaxDepth   int    `json:"max_depth"`
	}
	if err := json.Unmarshal(args, &in); err != nil || in.ServerID == "" || !mcpAbsolutePath(in.ProjectDir) {
		return mcpRPCErrorObj(id, -32602, "server_id and absolute project_dir are required")
	}
	resolvedSrvID, _, rerr := a.resolveMCPServer(in.ServerID)
	if rerr != nil {
		return mcpRPCErrorObj(id, -32602, rerr.Error())
	}
	in.ServerID = resolvedSrvID
	if in.MaxDepth < 1 || in.MaxDepth > 5 {
		in.MaxDepth = 3
	}
	qDir := shellSingleQuote(in.ProjectDir)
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
		"fi", qDir, in.MaxDepth, qDir, in.MaxDepth, qDir, qDir, qDir, qDir)
	windows := a.mcpWindows(in.ServerID)
	if windows {
		cmd = mcpWindowsOverview(in.ProjectDir, in.MaxDepth)
	}
	res := a.runMCPCommandForOS(c.Request.Context(), in.ServerID, cmd, 20, windows)
	return mcpRPCResultObj(id, mcpToolResult(res))
}

func (a *App) mcpToolListDir(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	var in struct {
		ServerID string `json:"server_id"`
		Path     string `json:"path"`
	}
	if err := json.Unmarshal(args, &in); err != nil || in.ServerID == "" || !mcpAbsolutePath(in.Path) {
		return mcpRPCErrorObj(id, -32602, "server_id and absolute path are required")
	}
	resolvedSrvID, _, rerr := a.resolveMCPServer(in.ServerID)
	if rerr != nil {
		return mcpRPCErrorObj(id, -32602, rerr.Error())
	}
	var listRes *proto.FileOpResultPayload
	var err error
	if link.Scope == mcpScopeProject {
		listRes, err = a.projectFile(link, resolvedSrvID, in.Path, "project_list")
	} else {
		listRes, err = a.mcpFileOp(resolvedSrvID, proto.FileOpPayload{Op: "list", Path: in.Path})
	}
	if err != nil {
		return mcpToolError(id, err.Error())
	}
	return mcpRPCResultObj(id, mcpToolResult(gin.H{
		"ok":        true,
		"path":      in.Path,
		"entries":   listRes.Entries,
		"truncated": listRes.Truncated,
	}))
}

func (a *App) mcpToolReadFileLines(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	var in struct {
		ServerID  string   `json:"server_id"`
		Path      string   `json:"path"`
		Paths     []string `json:"paths"`
		StartLine int      `json:"start_line"`
		EndLine   int      `json:"end_line"`
	}
	if err := json.Unmarshal(args, &in); err != nil || in.ServerID == "" {
		return mcpRPCErrorObj(id, -32602, "server_id is required")
	}
	if (in.Path == "") == (len(in.Paths) == 0) {
		return mcpRPCErrorObj(id, -32602, "exactly one of path or paths is required")
	}
	if len(in.Paths) > 20 {
		return mcpRPCErrorObj(id, -32602, "at most 20 paths per batch read")
	}
	paths := in.Paths
	if in.Path != "" {
		paths = []string{in.Path}
	}
	for _, p := range paths {
		if !mcpAbsolutePath(p) {
			return mcpRPCErrorObj(id, -32602, "paths must be absolute")
		}
	}
	resolvedSrvID, _, rerr := a.resolveMCPServer(in.ServerID)
	if rerr != nil {
		return mcpRPCErrorObj(id, -32602, rerr.Error())
	}
	in.ServerID = resolvedSrvID
	if in.StartLine < 1 {
		in.StartLine = 1
	}
	if in.EndLine < in.StartLine {
		in.EndLine = in.StartLine + 399
	}
	if in.EndLine-in.StartLine > 1500 {
		in.EndLine = in.StartLine + 1500
	}
	readOne := func(p string) gin.H {
		rawBytes, err := a.mcpReadLinkFile(link, in.ServerID, p)
		if err != nil {
			return gin.H{"ok": false, "path": p, "error": err.Error()}
		}
		allLines := strings.Split(strings.ReplaceAll(string(rawBytes), "\r\n", "\n"), "\n")
		total := len(allLines)
		start := in.StartLine
		if start > total {
			start = total
		}
		end := in.EndLine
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
	if in.Path != "" {
		return mcpRPCResultObj(id, mcpToolResult(readOne(in.Path)))
	}
	results := make([]gin.H, 0, len(paths))
	for _, p := range paths {
		results = append(results, readOne(p))
	}
	return mcpRPCResultObj(id, mcpToolResult(gin.H{"ok": true, "results": results}))
}

func (a *App) mcpToolEditFileBlock(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	type blockEdit struct {
		TargetText      string `json:"target_text"`
		ReplacementText string `json:"replacement_text"`
	}
	var in struct {
		ServerID        string      `json:"server_id"`
		Path            string      `json:"path"`
		TargetText      string      `json:"target_text"`
		ReplacementText string      `json:"replacement_text"`
		Edits           []blockEdit `json:"edits"`
	}
	if err := json.Unmarshal(args, &in); err != nil || in.ServerID == "" || !mcpAbsolutePath(in.Path) {
		return mcpRPCErrorObj(id, -32602, "server_id and absolute path are required")
	}
	var edits []blockEdit
	if in.TargetText != "" {
		edits = append(edits, blockEdit{TargetText: in.TargetText, ReplacementText: in.ReplacementText})
	}
	for _, e := range in.Edits {
		if e.TargetText == "" {
			return mcpRPCErrorObj(id, -32602, "each item in edits must have non-empty target_text")
		}
		edits = append(edits, e)
	}
	if len(edits) == 0 {
		return mcpRPCErrorObj(id, -32602, "target_text or non-empty edits array is required")
	}
	resolvedSrvID, _, rerr := a.resolveMCPServer(in.ServerID)
	if rerr != nil {
		return mcpRPCErrorObj(id, -32602, rerr.Error())
	}
	in.ServerID = resolvedSrvID
	rawBytes, err := a.mcpReadFileAll(in.ServerID, in.Path)
	if err != nil {
		return mcpToolError(id, err.Error())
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
			return mcpToolError(id, msg)
		}
		if d := buildUnifiedContextDiff(in.Path, normWorking, nextContent, normTarget, normRepl); d != "" {
			diffs = append(diffs, d)
		}
		normWorking = nextContent
	}
	if verr := validateEditedFileSyntax(in.Path, normWorking); verr != nil {
		return mcpToolError(id, verr.Error())
	}
	updated := normWorking
	if useCRLF {
		updated = strings.ReplaceAll(updated, "\n", "\r\n")
	}
	if len(updated) > mcpMaxEditableFile {
		return mcpToolError(id, "updated file exceeds 32MB limit")
	}
	backupPath := in.Path + ".bak"
	if normWorking != normOrig {
		_ = a.mcpWriteFileAll(in.ServerID, backupPath, rawBytes)
	}
	if err := a.mcpWriteFileAll(in.ServerID, in.Path, []byte(updated)); err != nil {
		return mcpToolError(id, err.Error())
	}
	_ = retrySQLiteWrite(func() error {
		return a.DB.Create(&AuditLog{UserID: link.CreatedBy, ServerID: in.ServerID, Action: "MCP edit_file_block", Target: in.Path, IP: c.ClientIP(), Status: "ok", Detail: fmt.Sprintf("bytes=%d edits=%d", len(updated), len(edits)), CreatedAt: time.Now()}).Error
	})
	return mcpRPCResultObj(id, mcpToolResult(gin.H{
		"ok":     true,
		"path":   in.Path,
		"bytes":  len(updated),
		"edits":  len(edits),
		"backup": backupPath,
		"diff":   strings.Join(diffs, "\n"),
	}))
}

func (a *App) mcpToolWriteFile(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	var in struct {
		ServerID string `json:"server_id"`
		Path     string `json:"path"`
		Content  string `json:"content"`
		Append   bool   `json:"append"`
	}
	if err := json.Unmarshal(args, &in); err != nil || in.ServerID == "" || !mcpAbsolutePath(in.Path) {
		return mcpRPCErrorObj(id, -32602, "server_id and absolute path are required")
	}
	resolvedSrvID, _, rerr := a.resolveMCPServer(in.ServerID)
	if rerr != nil {
		return mcpRPCErrorObj(id, -32602, rerr.Error())
	}
	in.ServerID = resolvedSrvID
	parent := mcpParent(in.Path)
	if parent != "/" && parent != "." {
		_, _ = a.mcpFileOp(in.ServerID, proto.FileOpPayload{Op: "mkdir", Path: parent})
	}
	payload := []byte(in.Content)
	if in.Append {
		if existing, rerr := a.mcpReadFileAll(in.ServerID, in.Path); rerr == nil {
			combined := make([]byte, 0, len(existing)+len(payload))
			combined = append(combined, existing...)
			combined = append(combined, payload...)
			payload = combined
		}
	}
	if len(payload) > mcpMaxWriteFile {
		return mcpToolError(id, "content exceeds 8MB limit; use transfer_file for larger files")
	}
	if err := a.mcpWriteFileAll(in.ServerID, in.Path, payload); err != nil {
		return mcpToolError(id, err.Error())
	}
	_ = retrySQLiteWrite(func() error {
		return a.DB.Create(&AuditLog{UserID: link.CreatedBy, ServerID: in.ServerID, Action: "MCP write_file", Target: in.Path, IP: c.ClientIP(), Status: "ok", Detail: fmt.Sprintf("bytes=%d append=%v", len(payload), in.Append), CreatedAt: time.Now()}).Error
	})
	return mcpRPCResultObj(id, mcpToolResult(gin.H{"ok": true, "path": in.Path, "bytes": len(payload), "append": in.Append}))
}

func (a *App) mcpToolSearchCode(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	var in struct {
		ServerID     string `json:"server_id"`
		ProjectDir   string `json:"project_dir"`
		Query        string `json:"query"`
		IsRegex      bool   `json:"is_regex"`
		FileGlob     string `json:"file_glob"`
		ContextLines int    `json:"context_lines"`
	}
	if err := json.Unmarshal(args, &in); err != nil || in.ServerID == "" || !mcpAbsolutePath(in.ProjectDir) || strings.TrimSpace(in.Query) == "" {
		return mcpRPCErrorObj(id, -32602, "server_id, absolute project_dir, and non-empty query are required")
	}
	resolvedSrvID, _, rerr := a.resolveMCPServer(in.ServerID)
	if rerr != nil {
		return mcpRPCErrorObj(id, -32602, rerr.Error())
	}
	in.ServerID = resolvedSrvID
	if in.ContextLines < 0 {
		in.ContextLines = 0
	}
	if in.ContextLines > 3 {
		in.ContextLines = 3
	}
	cmd := buildMCPSearchCommand(in.ProjectDir, in.Query, in.IsRegex, in.FileGlob, in.ContextLines)
	windows := a.mcpWindows(in.ServerID)
	if windows {
		cmd = mcpWindowsSearch(in.ProjectDir, in.Query, in.IsRegex, in.FileGlob, in.ContextLines)
	}
	res := a.runMCPCommandForOS(c.Request.Context(), in.ServerID, cmd, 20, windows)
	return mcpRPCResultObj(id, mcpToolResult(res))
}

func (a *App) mcpToolGitCheckpoint(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	var in struct {
		ServerID   string `json:"server_id"`
		ProjectDir string `json:"project_dir"`
		Action     string `json:"action"`
		Message    string `json:"message"`
	}
	if err := json.Unmarshal(args, &in); err != nil || in.ServerID == "" || !mcpAbsolutePath(in.ProjectDir) {
		return mcpRPCErrorObj(id, -32602, "server_id, absolute project_dir, and action are required")
	}
	resolvedSrvID, _, rerr := a.resolveMCPServer(in.ServerID)
	if rerr != nil {
		return mcpRPCErrorObj(id, -32602, rerr.Error())
	}
	in.ServerID = resolvedSrvID
	qDir := shellSingleQuote(in.ProjectDir)
	message := strings.TrimSpace(in.Message)
	if message == "" {
		message = "mcp checkpoint " + time.Now().Format("2006-01-02 15:04:05")
	}
	var cmd string
	switch in.Action {
	case "status":
		cmd = fmt.Sprintf("git -C %s status -s && echo \"---\" && git -C %s log -n 5 --oneline", qDir, qDir)
	case "diff":
		cmd = fmt.Sprintf("git -C %s diff | head -n 400", qDir)
	case "checkpoint":
		cmd = fmt.Sprintf("cd %s && git add -A && (git diff --cached --quiet && echo \"Nothing to commit, working tree clean\" || git commit -m %s)", qDir, shellSingleQuote(message))
	case "rollback":
		cmd = fmt.Sprintf("cd %s && git reset --hard HEAD && git status -s", qDir)
	default:
		return mcpRPCErrorObj(id, -32602, "action must be one of: status, checkpoint, diff, rollback")
	}
	windows := a.mcpWindows(in.ServerID)
	if windows {
		cmd = mcpWindowsGit(in.ProjectDir, in.Action, message)
	}
	res := a.runMCPCommandForOS(c.Request.Context(), in.ServerID, cmd, 20, windows)
	a.DB.Create(&AuditLog{UserID: link.CreatedBy, ServerID: in.ServerID, Action: "MCP git_" + in.Action, Target: in.ProjectDir, IP: c.ClientIP(), Status: "ok", Detail: in.Action, CreatedAt: time.Now()})
	return mcpRPCResultObj(id, mcpToolResult(res))
}

func (a *App) mcpToolTransferFile(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	var in struct {
		SrcServer  string `json:"src_server"`
		SrcPath    string `json:"src_path"`
		DstServer  string `json:"dst_server"`
		DstPath    string `json:"dst_path"`
		Chmod      string `json:"chmod"`
		TransferID string `json:"transfer_id"`
		Async      *bool  `json:"async"`
	}
	if err := json.Unmarshal(args, &in); err != nil || in.SrcServer == "" || in.DstServer == "" || !mcpAbsolutePath(in.SrcPath) || !mcpAbsolutePath(in.DstPath) {
		return mcpRPCErrorObj(id, -32602, "src_server, dst_server, and absolute src_path/dst_path are required")
	}
	transferID, err := newMCPTransferID(in.TransferID)
	if err != nil {
		return mcpRPCErrorObj(id, -32602, "invalid transfer_id")
	}
	state := &mcpTransferState{state: "running"}
	a.mcpTransferMu.Lock()
	if previous := a.mcpTransfers[transferID]; previous != nil {
		previous.mu.Lock()
		running := previous.state == "running"
		previous.mu.Unlock()
		if running {
			a.mcpTransferMu.Unlock()
			return mcpRPCErrorObj(id, -32602, "transfer already running")
		}
	}
	a.mcpTransfers[transferID] = state
	a.mcpTransferMu.Unlock()
	a.recordTask("transfer."+transferID, "transfer", in.SrcServer+" → "+in.DstServer)
	userID, clientIP := link.CreatedBy, c.ClientIP()
	run := func(ctx context.Context) gin.H {
		res := a.mcpTransfer(ctx, in.SrcServer, in.SrcPath, in.DstServer, in.DstPath, in.Chmod, transferID, state)
		finishMCPTransfer(state, res)
		state.persist(transferID, true)
		a.updateTask("transfer."+transferID, state.snapshot(transferID))
		status := "fail"
		if res["ok"] == true {
			status = "ok"
		}
		a.DB.Create(&AuditLog{UserID: userID, ServerID: in.DstServer, Action: "MCP transfer_file", Target: in.SrcServer + ":" + in.SrcPath + " -> " + in.DstPath, IP: clientIP, Status: status, Detail: fmt.Sprintf("%v", res["bytes"]), CreatedAt: time.Now()})
		return res
	}
	runAsync := false
	if in.Async != nil {
		runAsync = *in.Async
	} else {
		runAsync = a.mcpSourceNeedsAsync(in.SrcServer, in.SrcPath)
	}
	if runAsync {
		go run(context.Background())
		return mcpRPCResultObj(id, mcpToolResult(gin.H{"job_id": "transfer." + transferID, "transfer_id": transferID, "state": "running"}))
	}
	return mcpRPCResultObj(id, mcpToolResult(run(c.Request.Context())))
}

func (a *App) mcpToolInspectService(c *gin.Context, id json.RawMessage, link MCPLink, args json.RawMessage) gin.H {
	var in struct {
		ServerID string `json:"server_id"`
		Target   string `json:"target"`
		Lines    int    `json:"lines"`
	}
	if err := json.Unmarshal(args, &in); err != nil || in.ServerID == "" || strings.TrimSpace(in.Target) == "" {
		return mcpRPCErrorObj(id, -32602, "server_id and target are required")
	}
	resolvedSrvID, _, rerr := a.resolveMCPServer(in.ServerID)
	if rerr != nil {
		return mcpRPCErrorObj(id, -32602, rerr.Error())
	}
	if in.Lines < 10 || in.Lines > 200 {
		in.Lines = 40
	}
	if a.mcpWindows(resolvedSrvID) {
		res := a.runMCPCommandForOS(c.Request.Context(), resolvedSrvID, mcpWindowsInspect(strings.TrimSpace(in.Target)), 20, true)
		return mcpRPCResultObj(id, mcpToolResult(res))
	}
	qTgt := shellSingleQuote(strings.TrimSpace(in.Target))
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
fi`, qTgt, in.Lines, in.Lines, in.Lines)
	res := a.runMCPCommand(c.Request.Context(), resolvedSrvID, cmd, 20)
	return mcpRPCResultObj(id, mcpToolResult(res))
}
