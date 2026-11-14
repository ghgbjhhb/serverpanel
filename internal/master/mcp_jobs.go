package master

import (
	"context"
	"encoding/base64"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func (a *App) startMCPJob(ctx context.Context, serverID, script string, timeout int, id string) (string, error) {
	if id == "" {
		id = uuid.NewString()
	}
	dir := path.Join("/tmp/panel-mcp-jobs", id)
	prepare := a.runMCPCommand(ctx, serverID, "umask 077; mkdir -p "+shellSingleQuote(dir)+" && chmod 700 "+shellSingleQuote(dir), 15)
	if prepare.Exit != 0 {
		return "", fmt.Errorf("create job directory: %s", prepare.Err)
	}
	if _, err := a.mcpFileOp(serverID, proto.FileOpPayload{Op: "write", Path: path.Join(dir, "script"), ContentB64: base64.StdEncoding.EncodeToString([]byte(script))}); err != nil {
		return "", err
	}
	wrapper := `set +e
if [ "$4" -gt 0 ]; then timeout --signal=TERM --kill-after=5 "$4" bash "$1"; else bash "$1"; fi >"$2" 2>&1
rc=$?
printf '%s\n' "$rc" > "$3.tmp"
mv "$3.tmp" "$3"`
	qUnit := shellSingleQuote("panel-mcp-" + id)
	qWrap := shellSingleQuote(wrapper)
	qScript := shellSingleQuote(path.Join(dir, "script"))
	qLog := shellSingleQuote(path.Join(dir, "output.log"))
	qStatus := shellSingleQuote(path.Join(dir, "status"))
	command := fmt.Sprintf(
		"if command -v systemd-run >/dev/null 2>&1 && systemd-run --unit=%s --collect /bin/bash -c %s _ %s %s %s %d >/dev/null 2>&1; then exit 0; fi; nohup setsid /bin/bash -c %s _ %s %s %s %d </dev/null >/dev/null 2>&1 &",
		qUnit, qWrap, qScript, qLog, qStatus, timeout,
		qWrap, qScript, qLog, qStatus, timeout,
	)
	started := a.runMCPCommand(ctx, serverID, command, 15)
	if started.Exit != 0 {
		return "", fmt.Errorf("start job: %s %s", started.Err, started.Output)
	}
	return serverID + "." + id, nil
}

func (a *App) checkMCPJob(ctx context.Context, jobID string) gin.H {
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
	dir := path.Join("/tmp/panel-mcp-jobs", parts[1])
	qDir := shellSingleQuote(dir)
	cmd := fmt.Sprintf(`if [ ! -d %s ]; then echo "job not found"; exit 1; fi
if [ -f %s/status ]; then printf 'STATE:completed:%%s\n' "$(cat %s/status)"; else echo 'STATE:running'; fi
if [ -f %s/output.log ]; then
  printf 'BYTES:%%s\n' "$(wc -c < %s/output.log)"
  echo '---OUTPUT---'
  tail -c 65536 %s/output.log
else
  echo 'BYTES:0'
  echo '---OUTPUT---'
fi`, qDir, qDir, qDir, qDir, qDir, qDir)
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
	return gin.H{
		"ok":     true,
		"job_id": jobID,
		"state":  state,
		"exit":   exitCode,
		"bytes":  byteCount,
		"output": body,
	}
}
