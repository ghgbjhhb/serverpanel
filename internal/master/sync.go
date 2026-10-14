package master

import (
	"time"

	"github.com/example/server-panel/internal/modules/firewall"
	"github.com/example/server-panel/internal/modules/frp"
	"github.com/example/server-panel/internal/modules/realm"
	"github.com/example/server-panel/internal/modules/watchlist"
	"github.com/example/server-panel/internal/proto"
)

// pushAgentConfig re-applies firewall/realm/frp/watchlist after Agent (re)connects.
// frp 仅在面板已配置 frps 地址时随注册重推：未配置时推出去的只是
// 127.0.0.1:7000 默认段，没装 frpc 的机器会凭空产生"下发失败"红标。
func (a *App) pushAgentConfig(serverID string) {
	firewall.PushAll(a.DB, serverID)
	realm.PushAll(a.DB, serverID)
	cfg := a.loadSettings()
	if cfg.FrpsAddr != "" {
		frp.PushAll(a.DB, serverID, cfg.FrpsAddr, cfg.FrpsToken)
	}
	watchlist.PushAll(a.DB, serverID)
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
