package master

import (
	"github.com/example/server-panel/internal/modules/firewall"
	"github.com/example/server-panel/internal/modules/realm"
	"github.com/gin-gonic/gin"
)

// handleDeleteServer removes a server and its tokens/metrics/rules.
// Audit trail rows are kept. Online agents drop on next heartbeat.
func (a *App) handleDeleteServer(c *gin.Context) {
	id := c.Param("id")
	a.DB.Where("server_id = ?", id).Delete(&AgentToken{})
	a.DB.Where("server_id = ?", id).Delete(&ServerMetric{})
	a.DB.Where("server_id = ?", id).Delete(&firewall.Rule{})
	a.DB.Where("server_id = ?", id).Delete(&realm.Rule{})
	if err := a.DB.Delete(&Server{}, "id = ?", id).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}
