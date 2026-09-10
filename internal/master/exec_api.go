package master

import (
	"net/http"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

// handleExecPost runs a one-shot script on the Agent (logs, service checks).
// Returns trace ID; poll handleExecGet for the result.
func (a *App) handleExecPost(c *gin.Context) {
	var in struct {
		Script string `json:"script"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.Script == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "script required"})
		return
	}
	if len(in.Script) > 8000 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "script too long"})
		return
	}
	trace, err := a.Hub.SendTrace(c.Param("id"), proto.CmdExec, map[string]any{"script": in.Script})
	if err == errOffline {
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline"})
		return
	}
	if err != nil {
		c.JSON(500, gin.H{"error": "send fail"})
		return
	}
	c.JSON(202, gin.H{"trace_id": trace})
}

// handleExecGet polls a command result (200 done, 202 pending, 404 unknown).
func (a *App) handleExecGet(c *gin.Context) {
	res, ok := a.Hub.Wait(c.Param("trace"), 20*time.Second)
	if !ok {
		c.JSON(202, gin.H{"status": "pending"})
		return
	}
	c.Data(200, "application/json", res)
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
	if in.Lines <= 0 || in.Lines > 2000 {
		in.Lines = 200
	}
	var script string
	switch {
	case in.Path != "":
		script = "tail -n " + itoa(in.Lines) + " " + shQuote(in.Path) + " 2>&1"
	case in.Service != "":
		script = "journalctl -n " + itoa(in.Lines) + " --no-pager -u " + shQuote(in.Service) + " 2>&1 || systemctl status " + shQuote(in.Service) + " --no-pager 2>&1"
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "service or path required"})
		return
	}
	trace, err := a.Hub.SendTrace(c.Param("id"), proto.CmdExec, map[string]any{"script": script})
	if err == errOffline {
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline"})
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
	var b [16]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte(n%10) + '0'
		n /= 10
	}
	return string(b[i:])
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
