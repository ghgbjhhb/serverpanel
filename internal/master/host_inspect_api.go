package master

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

const (
	hostInspectWait = 12 * time.Second
	powerOpWait     = 10 * time.Second
)

// handleHostInspect 请求 Agent 采集本机监听端口/网卡/内核的只读快照。
// 旧 Agent 不支持 host_inspect.v1 时优雅降级为 {"supported":false}。
func (a *App) handleHostInspect(c *gin.Context) {
	serverID := c.Param("id")
	if _, ok := a.capabilityOf(serverID); !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return
	}
	trace, err := a.Hub.SendTrace(serverID, proto.CmdHostInspect, map[string]any{})
	switch {
	case errors.Is(err, errUnsupported):
		c.JSON(http.StatusOK, gin.H{"supported": false})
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
	raw, ok := a.Hub.Wait(trace, hostInspectWait)
	if !ok {
		c.JSON(http.StatusOK, gin.H{"supported": true, "status": "pending", "trace": trace})
		return
	}
	var result proto.HostInspectResult
	if err := json.Unmarshal(raw, &result); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "malformed agent response"})
		return
	}
	resp := gin.H{"supported": true}
	b, _ := json.Marshal(result)
	_ = json.Unmarshal(b, &resp)
	c.JSON(http.StatusOK, resp)
}

// handlePowerOp 执行经显式确认的系统重启/关机操作。
// action 限定 reboot|shutdown，confirm 必须显式为 true；不猜测超时后的最终状态。
func (a *App) handlePowerOp(c *gin.Context) {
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
	action := strings.ToLower(strings.TrimSpace(req.Action))
	if action != "reboot" && action != "shutdown" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "action must be reboot or shutdown"})
		return
	}
	serverID := c.Param("id")
	if _, ok := a.capabilityOf(serverID); !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return
	}
	trace, err := a.Hub.SendTrace(serverID, proto.CmdPowerOp, map[string]any{"action": action})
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
	raw, ok := a.Hub.Wait(trace, powerOpWait)
	if !ok {
		c.JSON(http.StatusAccepted, gin.H{"status": "pending", "trace": trace})
		return
	}
	var result proto.PowerOpResult
	if err := json.Unmarshal(raw, &result); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "malformed agent response"})
		return
	}
	c.JSON(http.StatusOK, result)
}
