package master

import (
	"time"

	"github.com/example/server-panel/internal/modules/firewall"
	"github.com/example/server-panel/internal/modules/frp"
	"github.com/example/server-panel/internal/modules/realm"
)

// pushAgentConfig re-applies firewall/realm/frp after Agent (re)connects.
func (a *App) pushAgentConfig(serverID string) {
	firewall.PushAll(a.DB, serverID)
	realm.PushAll(a.DB, serverID)
	cfg := a.loadSettings()
	frp.PushAll(a.DB, serverID, cfg.FrpsAddr, cfg.FrpsToken)
}

func (a *App) schedulePush(serverID string) {
	go func() {
		time.Sleep(400 * time.Millisecond)
		a.pushAgentConfig(serverID)
		a.resolveAlert(serverID, "offline")
	}()
}
