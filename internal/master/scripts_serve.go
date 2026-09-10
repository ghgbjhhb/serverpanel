package master

import (
	_ "embed"
	"strings"

	"github.com/gin-gonic/gin"
)

//go:embed scripts/install-agent.sh
var installAgentSh string

//go:embed scripts/install-master.sh
var installMasterSh string

// serveInstallAgent serves the one-key agent installer with Master base prefilled.
func (a *App) serveInstallAgent(c *gin.Context) {
	c.Header("Content-Type", "text/x-shellscript")
	c.String(200, strings.ReplaceAll(installAgentSh, "{{BASE}}", publicBase(c)))
}

// serveInstallMaster serves the master installer.
func (a *App) serveInstallMaster(c *gin.Context) {
	c.Header("Content-Type", "text/x-shellscript")
	c.String(200, strings.ReplaceAll(installMasterSh, "{{BASE}}", publicBase(c)))
}
