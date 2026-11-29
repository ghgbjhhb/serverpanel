package agent

import "runtime"

func agentFeatures() []string {
	features := []string{"capabilities.v1", "project_files.v1", "extended_exec", "chunked_files", "exec.v1", "exec.stream.v1", "file_ops.v1", "metrics.core.v1", "network_probe.v1", "cert_watch.v1", "docker_view.v1", "log_sources.v1", "file_ops.archive.v1", "service_control.v1", "host_inspect.v1", "net_dial.v1", "agent.reboot.v1"}
	if terminalAvailable() {
		features = append(features, "terminal.v1")
	}
	if runtime.GOOS == "windows" {
		features = append(features, "service_watch.windows.v1", "service_control.windows.v1", "logs.eventlog.snapshot.v1", "firewall.windows.v1", "firewall.inspect.v1")
	}
	if runtime.GOOS == "linux" {
		features = append(features, "service_watch.systemd.v1", "logs.systemd.v1", "firewall.linux.v1", "firewall.inspect.v1", "realm.linux.v1", "frp.linux.v1", "agent.restart.v1", "agent.upgrade.v1", "docker_op.v1", "logs.docker.v1")
	}
	return features
}
