package master

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

// handleWindowsServiceControl requires confirmation and an explicitly declared
// capability. A successful response means SCM accepted the request, not that
// the service has reached its final state.
func (a *App) handleWindowsServiceControl(c *gin.Context) {
	var req struct {
		Name    string `json:"name"`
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
	p := proto.WindowsServiceControlPayload{Name: req.Name, Action: req.Action}
	if !proto.ValidWindowsServiceControl(p) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid service name or action"})
		return
	}
	c.Set("service_control_detail", req.Action+" "+req.Name)
	var server Server
	if err := a.DB.Where("id = ?", c.Param("id")).First(&server).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return
	}
	if !a.capabilitiesForServer(server)["service_control.windows.v1"] {
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent does not support Windows service control", "code": "unsupported"})
		return
	}
	trace, err := a.Hub.SendTrace(server.ID, proto.CmdWindowsServiceControl, map[string]any{"name": p.Name, "action": p.Action})
	switch {
	case errors.Is(err, errOffline):
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline"})
		return
	case errors.Is(err, errUnsupported):
		c.JSON(http.StatusBadRequest, gin.H{"error": "agent does not support Windows service control", "code": "unsupported"})
		return
	case errors.Is(err, errPendingFull):
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many pending commands"})
		return
	case err != nil:
		c.JSON(http.StatusBadGateway, gin.H{"error": "could not send request"})
		return
	}
	defer a.Hub.Forget(trace)
	raw, ok := a.Hub.Wait(trace, 40*time.Second)
	if !ok {
		c.JSON(http.StatusGatewayTimeout, gin.H{"error": "operation timed out; its final state is unknown, check the service before retrying", "code": "outcome_unknown"})
		return
	}
	var result proto.WindowsServiceControlResult
	if err := json.Unmarshal(raw, &result); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "invalid agent response"})
		return
	}
	switch result.Status {
	case "accepted":
		c.JSON(http.StatusOK, gin.H{"status": "accepted"})
	case "busy":
		c.JSON(http.StatusTooManyRequests, gin.H{"error": result.Error})
	case "fail":
		c.JSON(http.StatusBadGateway, gin.H{"error": result.Error})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"error": "invalid agent response"})
	}
}
