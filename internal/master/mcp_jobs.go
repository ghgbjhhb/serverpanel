package master

import (
	"context"
	"encoding/base64"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	mcpJobDefaultMaxBytes = 32 << 10  // 32KB incremental poll window
	mcpJobMaxBytesLimit   = 256 << 10 // 256KB max per check_job call
)

func (a *App) startMCPJob(ctx context.Context, serverID, script string, timeout int, id string) (string, error) {
	if id == "" {
		id = uuid.NewString()
	}
	dir := path.Join("/tmp/panel-mcp-jobs", id)
	// 顺带清掉 7 天前的历史 job 目录（脚本+日志），避免 agent 磁盘无限膨胀。
	prepare := a.runMCPCommand(ctx, serverID, "umask 077; mkdir -p "+shellSingleQuote(dir)+" && chmod 700 "+shellSingleQuote(dir)+"; find /tmp/panel-mcp-jobs -mindepth 1 -maxdepth 1 -type d -mtime +7 -exec rm -rf -- {} + 2>/dev/null", 15)
	if prepare.Exit != 0 {
		return "", fmt.Errorf("create job directory: %s", prepare.Err)
	}
	if _, err := a.mcpFileOp(serverID, proto.FileOpPayload{Op: "write", Path: path.Join(dir, "script"), ContentB64: base64.StdEncoding.EncodeToString([]byte(script))}); err != nil {
		return "", err
	}
	wrapper := `export PATH="/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:$PATH"
set +e
printf '%s\n' "$$" > "$5"
if [ "$4" -gt 0 ]; then timeout --signal=TERM --kill-after=5 "$4" bash "$1"; else bash "$1"; fi >"$2" 2>&1
rc=$?
printf '%s\n' "$rc" > "$3.tmp"
mv "$3.tmp" "$3"`
	qUnit := shellSingleQuote("panel-mcp-" + id)
	qWrap := shellSingleQuote(wrapper)
	qScript := shellSingleQuote(path.Join(dir, "script"))
	qLog := shellSingleQuote(path.Join(dir, "output.log"))
	qStatus := shellSingleQuote(path.Join(dir, "status"))
	qPid := shellSingleQuote(path.Join(dir, "pid"))
	command := fmt.Sprintf(
		"if command -v systemd-run >/dev/null 2>&1 && systemd-run --unit=%s --collect /bin/bash -c %s _ %s %s %s %s %d >/dev/null 2>&1; then exit 0; fi; nohup setsid /bin/bash -c %s _ %s %s %s %s %d </dev/null >/dev/null 2>&1 &",
		qUnit, qWrap, qScript, qLog, qStatus, qPid, timeout,
		qWrap, qScript, qLog, qStatus, qPid, timeout,
	)
	started := a.runMCPCommand(ctx, serverID, command, 15)
	if started.Exit != 0 {
		return "", fmt.Errorf("start job: %s %s", started.Err, started.Output)
	}
	jobID := serverID + "." + id
	a.recordTask(jobID, "command", serverID)
	return jobID, nil
}

// cancelPOSIXMCPJob 终止 Agent 侧的 POSIX 后台作业。优先 systemctl stop
// （systemd-run 路径），其次按 pid 文件 kill -TERM 整个进程组（setsid 路径）；
// 两条路径均尽力而为（|| true），最后若作业尚未写 status 文件则补写 143
// （SIGTERM 默认退出码），让后续 checkMCPJob 轮询读到终止状态而不是永远
// running。老任务（无 pid 文件）仅依赖 systemctl 路径，保持兼容。
func (a *App) cancelPOSIXMCPJob(ctx context.Context, jobID string) error {
	parts := strings.Split(jobID, ".")
	if len(parts) != 2 {
		return fmt.Errorf("invalid job_id")
	}
	serverID, id := parts[0], parts[1]
	dir := path.Join("/tmp/panel-mcp-jobs", id)
	script := fmt.Sprintf(
		`systemctl stop %s 2>/dev/null || true
if [ -f %[2]s ]; then pid=$(cat %[2]s 2>/dev/null); case "$pid" in ''|*[!0-9]*) ;; *) kill -TERM -"$pid" "$pid" 2>/dev/null || true;; esac; fi
if [ ! -f %[3]s ]; then printf '143\n' > %[3]s; fi`,
		shellSingleQuote("panel-mcp-"+id+".service"), shellSingleQuote(path.Join(dir, "pid")), shellSingleQuote(path.Join(dir, "status")),
	)
	result := a.runMCPCommand(ctx, serverID, script, 10)
	if result.Exit != 0 {
		return fmt.Errorf("stop job: %s %s", result.Err, result.Output)
	}
	return nil
}

// alignUTF8Window trims incomplete leading/trailing multi-byte UTF-8 sequences and returns valid text + adjusted byte offsets.
func alignUTF8Window(raw string, startOffset int64, hasMore bool) (string, int64, int64) {
	b := []byte(raw)
	leadTrim := 0
	for leadTrim < len(b) && leadTrim < 4 && !utf8.RuneStart(b[leadTrim]) {
		leadTrim++
	}
	b = b[leadTrim:]
	actualStart := startOffset + int64(leadTrim)

	if hasMore {
		for len(b) > 0 {
			r, size := utf8.DecodeLastRune(b)
			if r == utf8.RuneError && size == 1 {
				b = b[:len(b)-1]
				continue
			}
			break
		}
	}
	return string(b), actualStart, actualStart + int64(len(b))
}

func (a *App) readMCPJob(ctx context.Context, jobID string, offset int64, maxBytes int) gin.H {
	if strings.HasPrefix(jobID, "windows.") {
		return a.checkWindowsMCPJob(jobID, offset, maxBytes)
	}
	if strings.HasPrefix(jobID, "transfer.") {
		return a.mcpTransferStatus(strings.TrimPrefix(jobID, "transfer."))
	}
	parts := strings.Split(jobID, ".")
	if len(parts) != 2 {
		return gin.H{"ok": false, "error": "invalid job_id"}
	}
	if _, err := uuid.Parse(parts[0]); err != nil {
		return gin.H{"ok": false, "error": "invalid job_id"}
	}
	if _, err := uuid.Parse(parts[1]); err != nil {
		return gin.H{"ok": false, "error": "invalid job_id"}
	}
	if maxBytes <= 0 {
		maxBytes = mcpJobDefaultMaxBytes
	}
	if maxBytes > mcpJobMaxBytesLimit {
		maxBytes = mcpJobMaxBytesLimit
	}

	dir := path.Join("/tmp/panel-mcp-jobs", parts[1])
	qDir := shellSingleQuote(dir)
	var readSnippet string
	if offset < 0 {
		readSnippet = fmt.Sprintf("  tail -c %d %s/output.log", maxBytes, qDir)
	} else {
		// tail -c +N is 1-indexed in POSIX/GNU
		readSnippet = fmt.Sprintf("  tail -c +%d %s/output.log | head -c %d", offset+1, qDir, maxBytes)
	}
	cmd := fmt.Sprintf(`if [ ! -d %s ]; then echo "job not found"; exit 1; fi
if [ -f %s/status ]; then printf 'STATE:completed:%%s\n' "$(cat %s/status)"; else echo 'STATE:running'; fi
if [ -f %s/output.log ]; then
  printf 'BYTES:%%s\n' "$(wc -c < %s/output.log | tr -d ' ')"
  echo '---OUTPUT---'
%s
else
  echo 'BYTES:0'
  echo '---OUTPUT---'
fi`, qDir, qDir, qDir, qDir, qDir, readSnippet)

	result := a.runMCPCommand(ctx, parts[0], cmd, 15)
	if result.Exit != 0 {
		return gin.H{"ok": false, "error": strings.TrimSpace(result.Err + " " + result.Output)}
	}
	idx := strings.Index(result.Output, "\n---OUTPUT---\n")
	if idx < 0 {
		return gin.H{"ok": false, "error": "invalid job response"}
	}
	header := result.Output[:idx]
	body := result.Output[idx+len("\n---OUTPUT---\n"):]
	state := "running"
	var exitCode any = nil
	var byteCount int64
	for _, line := range strings.Split(header, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "STATE:completed:") {
			state = "completed"
			if code, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "STATE:completed:"))); err == nil {
				exitCode = code
			}
		} else if strings.HasPrefix(line, "BYTES:") {
			byteCount, _ = strconv.ParseInt(strings.TrimSpace(strings.TrimPrefix(line, "BYTES:")), 10, 64)
		}
	}

	reqStart := offset
	if reqStart < 0 {
		if byteCount > int64(maxBytes) {
			reqStart = byteCount - int64(maxBytes)
		} else {
			reqStart = 0
		}
	}
	if reqStart > byteCount {
		reqStart = byteCount
	}
	hasMore := reqStart+int64(len(body)) < byteCount
	cleanBody, actualStart, nextOffset := alignUTF8Window(body, reqStart, hasMore)
	hasMore = nextOffset < byteCount

	return gin.H{
		"ok":          true,
		"job_id":      jobID,
		"state":       state,
		"exit":        exitCode,
		"bytes":       byteCount,
		"offset":      actualStart,
		"next_offset": nextOffset,
		"has_more":    hasMore,
		"output":      softWrapLongLines(cleanBody, 600),
	}
}
