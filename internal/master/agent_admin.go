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

func (a *App) handleUpgradeAgent(c *gin.Context) {
	var s Server
	if err := a.DB.Where("id = ?", c.Param("id")).First(&s).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	arch := s.Arch
	switch arch {
	case "", "x86_64", "amd64":
		arch = "amd64"
	case "aarch64", "arm64":
		arch = "arm64"
	}
	name := "agent-linux-" + arch
	// The new Agent refuses unhashed upgrades, so hash the served binary
	// from the same downloads/release directories /dl uses.
	sum := binaryHash(name)
	if sum == "" {
		c.JSON(503, gin.H{"error": "agent binary not found in downloads/ or release/"})
		return
	}
	url := publicBase(c) + "/dl/" + name
	if err := a.Hub.Send(c.Param("id"), proto.CmdUpgrade, map[string]any{"url": url, "sha256": sum}); err == errOffline {
		c.JSON(http.StatusBadGateway, gin.H{"error": "agent offline"})
		return
	} else if err != nil {
		c.JSON(500, gin.H{"error": "send fail"})
		return
	}
	c.JSON(200, gin.H{"ok": true, "url": url, "sha256": sum})
}
