package master

import (
	"net/http"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

// handleRestartAgent asks the Agent to exit; systemd brings it back.
func (a *App) handleRestartAgent(c *gin.Context) {
	if err := a.Hub.Send(c.Param("id"), proto.CmdRestart, map[string]any{}); err == errOffline {
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline"})
		return
	} else if err != nil {
		c.JSON(500, gin.H{"error": "send fail"})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}
