package master

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
)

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
