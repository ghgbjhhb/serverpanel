package master

import (
	"encoding/json"
	"fmt"

	"github.com/example/server-panel/internal/proto"
)

const capabilitySet = "capabilities.v1"

var commandFeatures = map[string]string{
	proto.CmdTerminal:              "terminal.v1",
	proto.CmdExec:                  "exec.v1",
	proto.CmdExecStream:            "exec.stream.v1",
	proto.CmdFileOp:                "file_ops.v1",
	proto.CmdFetchLogs:             "logs.systemd.v1",
	proto.CmdApplyFW:               "firewall.linux.v1",
	proto.CmdApplyRealm:            "realm.linux.v1",
	proto.CmdApplyFRP:              "frp.linux.v1",
	proto.CmdApplyServices:         "service_watch.systemd.v1",
	proto.CmdWindowsServiceControl: "service_control.windows.v1",
	proto.CmdApplyCerts:            "cert_watch.v1",
	proto.CmdApplyNetworkProbes:    "network_probe.v1",
	proto.CmdDockerView:            "docker_view.v1",
	proto.CmdFirewallInspect:       "firewall.inspect.v1",
	proto.CmdLogSources:            "log_sources.v1",
	proto.CmdDockerOp:              "docker_op.v1",
	proto.CmdServiceControl:        "service_control.v1",
	proto.CmdProbeCerts:            "cert_watch.v1",
	proto.CmdHostInspect:           "host_inspect.v1",
	proto.CmdPowerOp:               "agent.reboot.v1",
	proto.CmdNetDial:               "net_dial.v1",
	proto.CmdRestart:               "agent.restart.v1",
	proto.CmdUpgrade:               "agent.upgrade.v1",
}

var exposedFeatures = map[string]string{
	"terminal": "terminal.v1", "exec": "exec.v1", "exec_stream": "exec.stream.v1",
	"files": "file_ops.v1", "log_stream": "logs.systemd.v1", "metrics": "metrics.core.v1",
	"service_watch": "service_watch.systemd.v1", "logs": "logs.systemd.v1",
	"firewall": "firewall.linux.v1", "realm": "realm.linux.v1", "frp": "frp.linux.v1",
	"network_probe": "network_probe.v1", "cert_watch": "cert_watch.v1",
	"docker_view": "docker_view.v1", "agent_restart": "agent.restart.v1", "agent_upgrade": "agent.upgrade.v1",
	"firewall_inspect": "firewall.inspect.v1",
	"log_sources":      "log_sources.v1", "docker_op": "docker_op.v1", "service_control": "service_control.v1",
	"file_archive": "file_ops.archive.v1", "logs_docker": "logs.docker.v1",
	"host_inspect": "host_inspect.v1", "agent_reboot": "agent.reboot.v1",
	"net_dial": "net_dial.v1",
}

func (a *App) agentSupports(serverID, feature string) bool {
	connection, ok := a.Hub.Get(serverID)
	if !ok {
		return false
	}
	connection.mu.Lock()
	defer connection.mu.Unlock()
	return connection.features[feature]
}

// capabilitiesForServer uses the last registered complete capability set even
// while offline. Legacy registrations retain the original version-derived flags.
func (a *App) capabilitiesForServer(s Server) map[string]bool {
	features := map[string]bool{}
	var saved []string
	if json.Unmarshal([]byte(s.AgentFeatures), &saved) == nil {
		for _, feature := range saved {
			features[feature] = true
		}
	}
	if ac, ok := a.Hub.Get(s.ID); ok {
		ac.mu.Lock()
		if !ac.awaitingRegister {
			features = make(map[string]bool, len(ac.features))
			for feature, present := range ac.features {
				features[feature] = present
			}
		} else {
			// Do not expose capabilities before the new connection registers.
			ac.mu.Unlock()
			return map[string]bool{}
		}
		ac.mu.Unlock()
	}
	if !features[capabilitySet] {
		return serverCapabilities(s.AgentVersion)
	}
	out := make(map[string]bool, len(exposedFeatures)+len(features))
	for name, feature := range exposedFeatures {
		out[name] = features[feature]
		out[feature] = features[feature]
	}
	out["service_watch"] = features["service_watch.systemd.v1"] || features["service_watch.windows.v1"]
	for feature, present := range features {
		out[feature] = present
	}
	return out
}

// CheckServerCapability checks a module's desired configuration before it is
// persisted. Legacy agents keep their existing offline configuration behavior.
func (a *App) CheckServerCapability(serverID, feature string) (bool, error) {
	var server Server
	if err := a.DB.Where("id = ?", serverID).First(&server).Error; err != nil {
		return false, err
	}
	if ac, ok := a.Hub.Get(serverID); ok {
		ac.mu.Lock()
		if !ac.awaitingRegister && ac.features[capabilitySet] {
			allowed := ac.features[feature]
			ac.mu.Unlock()
			return allowed, nil
		}
		ac.mu.Unlock()
	}
	var saved []string
	if err := json.Unmarshal([]byte(server.AgentFeatures), &saved); err == nil {
		features := make(map[string]bool, len(saved))
		for _, item := range saved {
			features[item] = true
		}
		if features[capabilitySet] {
			return features[feature], nil
		}
	}
	return true, nil
}

// commandAllowedLocked is called while holding the connection write lock.
func (ac *AgentConn) commandAllowedLocked(msgType string) error {
	if ac.awaitingRegister {
		return fmt.Errorf("%w: agent has not registered", errUnsupported)
	}
	if msgType == proto.CmdWindowsServiceControl && (!ac.features[capabilitySet] || !ac.features["service_control.windows.v1"] || ac.osName != "windows") {
		return fmt.Errorf("%w: requires Windows service control", errUnsupported)
	}
	if msgType == proto.CmdApplyServices && ac.features[capabilitySet] && ac.features["service_watch.windows.v1"] {
		return nil
	}
	if msgType == proto.CmdFetchLogs && ac.features[capabilitySet] && ac.features["logs.eventlog.snapshot.v1"] {
		return nil
	}
	// 防火墙下发同时兼容 Linux 与 Windows 节点；只要声明了其中一种即可放行。
	if msgType == proto.CmdApplyFW && ac.features[capabilitySet] &&
		(ac.features["firewall.linux.v1"] || ac.features["firewall.windows.v1"]) {
		return nil
	}
	// 防火墙实时巡检按独立能力门控（旧 Agent 无该能力时回退只读脚本）。
	if msgType == proto.CmdFirewallInspect && ac.features[capabilitySet] && ac.features["firewall.inspect.v1"] {
		return nil
	}
	if feature, known := commandFeatures[msgType]; known && ac.features[capabilitySet] && !ac.features[feature] {
		return fmt.Errorf("%w: requires %s", errUnsupported, feature)
	}
	return nil
}

// logCommandAllowedLocked checks the selected source on the actual connection,
// including after a reconnect between the browser request and command delivery.
func (ac *AgentConn) logCommandAllowedLocked(message []byte) error {
	var env struct {
		Payload struct {
			Op     string `json:"op"`
			Source string `json:"source"`
			Follow bool   `json:"follow"`
		} `json:"payload"`
	}
	if err := json.Unmarshal(message, &env); err != nil {
		return fmt.Errorf("%w: invalid log command", errUnsupported)
	}
	if env.Payload.Op == "stop" {
		return nil
	}
	switch env.Payload.Source {
	case "eventlog":
		if env.Payload.Follow || !ac.features[capabilitySet] || !ac.features["logs.eventlog.snapshot.v1"] {
			return fmt.Errorf("%w: requires event log snapshot support", errUnsupported)
		}
	case "docker":
		if ac.features[capabilitySet] && !ac.features["logs.docker.v1"] && !ac.features["docker_view.v1"] {
			return fmt.Errorf("%w: requires docker log support", errUnsupported)
		}
	case "journal", "file":
		if ac.features[capabilitySet] && !ac.features["logs.systemd.v1"] {
			return fmt.Errorf("%w: requires system log support", errUnsupported)
		}
	default:
		return fmt.Errorf("%w: unknown log source", errUnsupported)
	}
	return nil
}
