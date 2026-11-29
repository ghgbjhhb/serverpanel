package master

import (
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

const serviceControlWait = 25 * time.Second

var unifiedServiceActions = map[string]bool{
	"start": true, "stop": true, "restart": true,
	"enable": true, "disable": true, "pause": true, "continue": true,
}

// serviceNameAllow 统一服务名白名单：systemd 单元名或 Windows SCM 服务键名，
// 禁止任何 shell/路径注入字符。
var serviceNameAllow = regexp.MustCompile(`^[A-Za-z0-9_.@:\\-]{1,256}$`)

// handleUnifiedServiceControl 统一 Linux systemd / Windows SCM 服务控制，强制二次确认。
func (a *App) handleUnifiedServiceControl(c *gin.Context) {
	var req struct {
		Action  string `json:"action"`
		Confirm bool   `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	if !req.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"error": "explicit confirmation required", "code": "confirmation_required"})
		return
	}
	name := c.Param("name")
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if !serviceNameAllow.MatchString(name) || !unifiedServiceActions[action] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid service name or action"})
		return
	}
	serverID := c.Param("id")
	if _, ok := a.capabilityOf(serverID); !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return
	}
	c.Set("service_control_detail", action+" "+name)
	trace, err := a.Hub.SendTrace(serverID, proto.CmdServiceControl, map[string]any{"name": name, "action": action})
	switch {
	case errors.Is(err, errUnsupported):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "unsupported"})
		return
	case errors.Is(err, errOffline):
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline"})
		return
	case errors.Is(err, errPendingFull):
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many pending commands"})
		return
	case err != nil:
		c.JSON(http.StatusBadGateway, gin.H{"error": "could not send request"})
		return
	}
	defer a.Hub.Forget(trace)
	raw, ok := a.Hub.Wait(trace, serviceControlWait)
	if !ok {
		c.JSON(http.StatusGatewayTimeout, gin.H{"error": "operation timed out; its final state is unknown, check the service before retrying", "code": "outcome_unknown"})
		return
	}
	var result proto.ServiceControlResult
	if err := json.Unmarshal(raw, &result); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "invalid agent response"})
		return
	}
	c.JSON(http.StatusOK, result)
}

// handleProbeCertsNow 请求 Agent 立即重测监控清单中的 TLS 证书（fire-and-forget）。
func (a *App) handleProbeCertsNow(c *gin.Context) {
	serverID := c.Param("id")
	if _, ok := a.capabilityOf(serverID); !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return
	}
	if err := a.Hub.Send(serverID, proto.CmdProbeCerts, nil); err != nil {
		if errors.Is(err, errUnsupported) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "unsupported"})
			return
		}
		if errors.Is(err, errOffline) {
			c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline"})
			return
		}
		c.JSON(http.StatusBadGateway, gin.H{"error": "could not send request"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}
