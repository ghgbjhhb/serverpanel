package master

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

// allowlistLogs 仅允许日志/服务只读命令经快捷入口执行。
func scriptHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:16]
}

// handleExecPost runs a one-shot script on the Agent (logs, service checks).
// Returns trace ID; poll handleExecGet for the result.
// 安全门：裸脚本下发默认要求显式 confirm:true，防止误触/CSRF；生产建议只用白名单 logs 通道。
func (a *App) handleExecPost(c *gin.Context) {
	var in struct {
		Script  string `json:"script"`
		Confirm bool   `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Script == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "script required"})
		return
	}
	if !in.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"error": "explicit confirmation required", "code": "confirmation_required"})
		return
	}
	if len(in.Script) > 8000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "script too long"})
		return
	}
	trace, err := a.Hub.SendTrace(c.Param("id"), proto.CmdExec, map[string]any{"script": in.Script})
	if errors.Is(err, errUnsupported) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "unsupported"})
		return
	}
	if err == errOffline {
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline"})
		return
	}
	if err == errPendingFull {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many pending commands"})
		return
	}
	if err != nil {
		c.JSON(500, gin.H{"error": "send fail"})
		return
	}
	// 审计记脚本 hash + 长度，不存原文。
	a.DB.Create(&AuditLog{ServerID: c.Param("id"),
		Action: "POST /servers/:id/exec", Target: c.Request.URL.Path,
		IP: c.ClientIP(), Status: "ok",
		Detail:    "sha=" + scriptHash(in.Script) + " len=" + strconv.Itoa(len(in.Script)),
		CreatedAt: time.Now()})
	c.JSON(202, gin.H{"trace_id": trace})
}

// handleExecGet polls a command result (200 done, 202 pending, 404 unknown).
func (a *App) handleExecGet(c *gin.Context) {
	a.Hub.pendMu.Lock()
	pending := a.Hub.pending[c.Param("trace")]
	a.Hub.pendMu.Unlock()
	if pending == nil || pending.serverID != c.Param("id") || pending.msgType != proto.CmdExec || time.Since(pending.at) > a.Hub.pendingTTL() {
		c.JSON(http.StatusNotFound, gin.H{"error": "exec trace not found or expired", "code": "trace_expired"})
		return
	}
	select {
	case <-pending.done:
		c.Data(http.StatusOK, "application/json", pending.res)
	case <-time.After(3 * time.Second):
		c.JSON(http.StatusAccepted, gin.H{"status": "pending"})
	}
}

// logServiceAllow 服务名白名单：systemd 单元名，防止 journalctl -u 拼接越权。
var logServiceAllow = regexp.MustCompile(`^[A-Za-z0-9_.@:-]{1,128}$`)

// logPathAllow 日志文件白名单：仅 /var/log 下的常规日志文件，禁 .. 与管道符。
// 不强制 .log/.txt 后缀——/var/log/syslog、messages 是主流来源，对齐流式通道
// agent_ws.go logsPathAllow 的语义（旧后缀强制是日志页"不完整"的根因之一）；
// symlink 逃逸由 Agent 侧 Lstat 兜底（见 RunExecLog）。
func logPathAllow(p string) bool {
	if p == "" || len(p) > 256 || strings.Contains(p, "..") {
		return false
	}
	if !path.IsAbs(p) {
		return false
	}
	if !strings.HasPrefix(p, "/var/log/") || p == "/var/log/" {
		return false
	}
	if strings.ContainsAny(p, "|;&$`\"'\\") {
		return false
	}
	base := path.Base(p)
	return base != "" && logServiceAllow.MatchString(base)
}

// handleLogsPost builds a log-fetch script and dispatches it via exec.
// Body: {service, path, lines}. Exactly one of service/path.
func (a *App) handleLogsPost(c *gin.Context) {
	var in struct {
		Service string `json:"service"`
		Path    string `json:"path"`
		Lines   int    `json:"lines"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	// 行数上限 5000（与流式通道一致）；未指定(<=0)默认 200，超限钳位到 5000。
	if in.Lines <= 0 {
		in.Lines = 200
	} else if in.Lines > 5000 {
		in.Lines = 5000
	}
	var script string
	switch {
	case in.Path != "":
		if !logPathAllow(in.Path) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "path must be a file under /var/log/"})
			return
		}
		script = "tail -n " + itoa(in.Lines) + " " + shQuote(in.Path) + " 2>&1"
	case in.Service != "":
		if !logServiceAllow.MatchString(in.Service) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid service name"})
			return
		}
		script = "journalctl -n " + itoa(in.Lines) + " --no-pager -u " + shQuote(in.Service) + " 2>&1 || systemctl status " + shQuote(in.Service) + " --no-pager 2>&1"
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "service or path required"})
		return
	}
	if !a.hasCapability(c.Param("id"), "logs") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent does not support Linux logs", "code": "unsupported"})
		return
	}
	trace, err := a.Hub.SendTracePOSIX(c.Param("id"), proto.CmdExec, map[string]any{"script": script})
	if errors.Is(err, errUnsupported) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "unsupported"})
		return
	}
	if err == errOffline {
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline"})
		return
	}
	if err == errPendingFull {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many pending commands"})
		return
	}
	if err != nil {
		c.JSON(500, gin.H{"error": "send fail"})
		return
	}
	c.JSON(202, gin.H{"trace_id": trace})
}

func itoa(n int) string {
	if n <= 0 {
		return "0"
	}
	return strconv.Itoa(n)
}

// shQuote single-quotes a shell arg (no $ expansion games on either side).
func shQuote(s string) string {
	out := "'"
	for _, r := range s {
		if r == '\'' {
			out += "'\"'\"'"
		} else {
			out += string(r)
		}
	}
	return out + "'"
}
