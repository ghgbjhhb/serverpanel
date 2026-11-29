package master

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

// handleDockerView requests a read-only container snapshot from the Agent
// over the trace rendezvous. The Agent runs a fixed whitelist of docker
// commands; nothing here accepts user input into the command path.
func (a *App) handleDockerView(c *gin.Context) {
	serverID := c.Param("id")
	var s Server
	if err := a.DB.First(&s, "id = ?", serverID).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return
	}
	trace := c.Query("trace")
	if trace == "" {
		var err error
		trace, err = a.Hub.SendTrace(serverID, proto.CmdDockerView, map[string]any{})
		if errors.Is(err, errUnsupported) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "unsupported"})
			return
		}
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline or command queue full"})
			return
		}
	} else {
		a.Hub.pendMu.Lock()
		pending := a.Hub.pending[trace]
		a.Hub.pendMu.Unlock()
		if pending == nil || pending.serverID != serverID || pending.msgType != proto.CmdDockerView || time.Since(pending.at) > a.Hub.pendingTTL() {
			c.JSON(http.StatusNotFound, gin.H{"error": "snapshot trace not found or expired", "code": "trace_expired"})
			return
		}
	}
	raw, ok := a.Hub.Wait(trace, 20*time.Second)
	if !ok {
		// Result slots are retained until TTL, so a slow snapshot can still
		// be picked up by re-polling the same trace.
		c.JSON(http.StatusAccepted, gin.H{"trace": trace, "status": "pending"})
		return
	}
	var p struct {
		Status   string          `json:"status"`
		Error    string          `json:"error"`
		Snapshot json.RawMessage `json:"snapshot"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "malformed agent response"})
		return
	}
	if p.Status != "ok" {
		c.JSON(http.StatusBadGateway, gin.H{"error": p.Error, "status": p.Status})
		return
	}
	c.Data(http.StatusOK, "application/json", p.Snapshot)
}
