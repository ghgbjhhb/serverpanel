package master

import (
	"time"

	"github.com/example/server-panel/internal/modules"
	"github.com/example/server-panel/internal/proto"
)

// pushAgentConfig re-applies module config after Agent (re)connects.
// Each module implements modules.ServerSyncer; frp itself skips pushing when
// no frps address is configured (default 127.0.0.1:7000 would produce false
// "push failed" markers on machines without frpc).
func (a *App) pushAgentConfig(serverID string) {
	for _, m := range modules.All() {
		syncer, ok := m.(modules.ServerSyncer)
		if !ok {
			continue
		}
		if err := syncer.PushServer(serverID); err != nil {
			logHub("module " + m.Name() + " sync " + serverID + ": " + err.Error())
		}
	}
	cfg := a.loadSettings()
	a.pushNetworkProbeConfig(serverID, cfg)
}

func (a *App) pushNetworkProbeConfig(serverID string, cfg Settings) {
	_ = a.Hub.Send(serverID, proto.CmdApplyNetworkProbes, proto.CarrierProbeTargetsPayload{
		Targets: carrierProbeTargets(cfg),
	})
}

func (a *App) pushNetworkProbeConfigToAll() {
	cfg := a.loadSettings()
	var servers []Server
	if err := a.DB.Select("id").Find(&servers).Error; err != nil {
		return
	}
	for _, server := range servers {
		a.pushNetworkProbeConfig(server.ID, cfg)
	}
}

func (a *App) schedulePush(serverID string) {
	go func() {
		time.Sleep(400 * time.Millisecond)
		a.pushAgentConfig(serverID)
		a.resolveAlert(serverID, "offline")
	}()
}
