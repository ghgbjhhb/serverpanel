package master

import (
	"errors"
	"net/http"
	"strings"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

// handleRestartAgent asks the Agent to exit; systemd brings it back.
func (a *App) handleRestartAgent(c *gin.Context) {
	if err := a.Hub.Send(c.Param("id"), proto.CmdRestart, map[string]any{}); err == errOffline {
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline"})
		return
	} else if errors.Is(err, errUnsupported) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "unsupported"})
		return
	} else if err != nil {
		c.JSON(500, gin.H{"error": "send fail"})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

func (a *App) handleUpgradeAgent(c *gin.Context) {
	var s Server
	if err := a.DB.Where("id = ?", c.Param("id")).First(&s).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(s.OS)), "linux") {
		c.JSON(http.StatusBadRequest, gin.H{"error": "manual upgrade is only supported for Linux agents", "code": "unsupported"})
		return
	}
	// The new Agent refuses unhashed upgrades, so hash the served binary
	// from the same downloads/release directories /dl uses.
	url, sum, ok := upgradeTarget(publicBase(c), s.Arch)
	if !ok {
		c.JSON(503, gin.H{"error": "agent binary not found in downloads/ or release/"})
		return
	}
	if err := a.Hub.SendPOSIX(c.Param("id"), proto.CmdUpgrade, map[string]any{"url": url, "sha256": sum}); err == errOffline {
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline"})
		return
	} else if errors.Is(err, errUnsupported) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "unsupported"})
		return
	} else if err != nil {
		c.JSON(500, gin.H{"error": "send fail"})
		return
	}
	c.JSON(200, gin.H{"ok": true, "url": url, "sha256": sum})
}
