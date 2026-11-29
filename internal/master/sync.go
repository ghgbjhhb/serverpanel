package master

import (
	"time"

	"github.com/example/server-panel/internal/modules"
	"github.com/example/server-panel/internal/proto"
)

// ModulePushResult 是逐模块配置下发的结果，供手动重推接口回显。
type ModulePushResult struct {
	Module string `json:"module"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
}

// pushAgentConfig re-applies module config after Agent (re)connects.
// Each module implements modules.ServerSyncer; frp itself skips pushing when
// no frps address is configured (default 127.0.0.1:7000 would produce false
// "push failed" markers on machines without frpc).
func (a *App) pushAgentConfig(serverID string) {
	results := a.pushAgentConfigReport(serverID)
	for _, r := range results {
		if !r.OK {
			logHub("module " + r.Module + " sync " + serverID + ": " + r.Error)
		}
	}
}

// pushAgentConfigReport 逐个推送所有实现 ServerSyncer 的模块配置与网络探测
// 目标，返回逐项结果（不中断后续模块）。
func (a *App) pushAgentConfigReport(serverID string) []ModulePushResult {
	results := make([]ModulePushResult, 0, len(modules.All())+1)
	for _, m := range modules.All() {
		syncer, ok := m.(modules.ServerSyncer)
		if !ok {
			continue
		}
		err := syncer.PushServer(serverID)
		result := ModulePushResult{Module: m.Name(), OK: err == nil}
		if err != nil {
			result.Error = err.Error()
		}
		results = append(results, result)
	}
	cfg := a.loadSettings()
	probeErr := a.Hub.Send(serverID, proto.CmdApplyNetworkProbes, proto.CarrierProbeTargetsPayload{
		Targets: carrierProbeTargets(cfg),
	})
	probeResult := ModulePushResult{Module: "network_probes", OK: probeErr == nil}
	if probeErr != nil {
		probeResult.Error = probeErr.Error()
	}
	results = append(results, probeResult)
	return results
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
