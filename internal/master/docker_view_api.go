package master

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/example/server-panel/internal/proto"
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
	trace, err := a.Hub.SendTrace(serverID, proto.CmdDockerView, map[string]any{})
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline or command queue full"})
		return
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
