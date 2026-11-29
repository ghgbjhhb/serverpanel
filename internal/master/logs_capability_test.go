package master

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/example/server-panel/internal/proto"
)

func TestAgentVersionAtLeast(t *testing.T) {
	cases := []struct {
		ver, min string
		want     bool
	}{
		{"0.2.0", "0.3.0", false},
		{"0.3.0", "0.3.0", true},
		{"0.3.1", "0.3.0", true},
		{"1.0.0", "0.3.0", true},
		{"0.4.0", "0.5.0", false},
		{"0.5.0", "0.5.0", true},
		{"", "0.3.0", false},
		{"dev", "0.3.0", false},
		{"garbage", "0.3.0", false},
	}
	for _, c := range cases {
		if got := agentVersionAtLeast(c.ver, c.min); got != c.want {
			t.Fatalf("agentVersionAtLeast(%q, %q) = %v, want %v", c.ver, c.min, got, c.want)
		}
	}
}

func TestCompleteCapabilitiesAndDownlink(t *testing.T) {
	app := testApp(t)
	s := Server{ID: "win-cap", OS: "windows", AgentVersion: "9.0.0", AgentFeatures: `["capabilities.v1","exec.stream.v1","file_ops.v1","service_watch.windows.v1"]`}
	if err := app.DB.Create(&s).Error; err != nil {
		t.Fatal(err)
	}
	caps := app.capabilitiesForServer(s)
	if !caps["files"] || !caps["exec_stream"] || !caps["service_watch"] || caps["terminal"] || caps["log_stream"] || caps["firewall"] {
		t.Fatalf("wrong capability mapping: %#v", caps)
	}
	ac := &AgentConn{ServerID: s.ID, osName: "windows", features: map[string]bool{capabilitySet: true, "file_ops.v1": true, "exec.stream.v1": true, "service_watch.windows.v1": true}}
	app.Hub.agents[s.ID] = ac
	for _, cmd := range []string{proto.CmdApplyFW, proto.CmdApplyRealm, proto.CmdApplyFRP, proto.CmdFetchLogs, proto.CmdTerminal, proto.CmdExec} {
		if err := app.Hub.Send(s.ID, cmd, nil); !errors.Is(err, errUnsupported) {
			t.Fatalf("%s: %v", cmd, err)
		}
	}
	if err := ac.commandAllowedLocked(proto.CmdApplyServices); err != nil {
		t.Fatalf("SCM service watch: %v", err)
	}
	if _, err := app.Hub.SendTrace(s.ID, proto.CmdDockerView, nil); !errors.Is(err, errUnsupported) {
		t.Fatalf("docker: %v", err)
	}
	if len(app.Hub.pending) != 0 {
		t.Fatalf("rejected trace leaked pending slot")
	}
	if err := app.Hub.SendPOSIX(s.ID, proto.CmdExecStream, nil); !errors.Is(err, errUnsupported) {
		t.Fatalf("POSIX command on Windows: %v", err)
	}
	if _, err := app.Hub.SendTracePOSIX(s.ID, proto.CmdFileOp, nil); !errors.Is(err, errUnsupported) {
		t.Fatalf("MCP file op on Windows: %v", err)
	}
	if got := app.runMCPCommand(context.Background(), s.ID, "id", 5); got.Status != "unsupported" {
		t.Fatalf("MCP: %#v", got)
	}
	ac.awaitingRegister = true
	if err := app.Hub.Send(s.ID, proto.CmdApplyFW, nil); !errors.Is(err, errUnsupported) {
		t.Fatalf("unregistered connection: %v", err)
	}
	legacy := &AgentConn{features: map[string]bool{"extended_exec": true}}
	if err := legacy.commandAllowedLocked(proto.CmdApplyFW); err != nil {
		t.Fatalf("legacy compatibility: %v", err)
	}
}

func TestWindowsInstallCommand(t *testing.T) {
	cmd := windowsInstallCommand("https://example.test", "to'ken", "id")
	if !strings.Contains(cmd, "to''ken") || !strings.Contains(cmd, "/install-agent-windows.ps1") || !strings.Contains(cmd, "-ServerId 'id'") {
		t.Fatal(cmd)
	}
	if !allowedDownload("agent-windows-amd64.exe") || !allowedDownload("agent-windows-arm64.exe") || allowedDownload("agent-windows-other.exe") {
		t.Fatal("incorrect Windows binary whitelist")
	}
	if !strings.Contains(installAgentWindowsPS1, "agent-windows-$arch.exe") {
		t.Fatal("wrong embedded installer")
	}
}

func TestValidateLogsStart(t *testing.T) {
	if err := validateLogsStart("journal", "nginx", ""); err != nil {
		t.Fatalf("journal nginx should pass: %v", err)
	}
	if err := validateLogsStart("journal", "nginx;reboot", ""); err == nil {
		t.Fatal("journal injection should fail")
	}
	if err := validateLogsStart("file", "", "/var/log/../etc/shadow"); err == nil {
		t.Fatal("path traversal should fail")
	}
	if err := validateLogsStart("file", "", "/var/log/syslog"); err != nil {
		t.Fatalf("/var/log/syslog should pass: %v", err)
	}
	if err := validateLogsStart("weird", "", ""); err == nil {
		t.Fatal("unknown source should fail")
	}
}

// logPathAllow 对齐流式白名单：/var/log 下无后缀的系统日志必须放行，
// 遍历/管道注入/根目录仍拒绝。
func TestLogPathAllow(t *testing.T) {
	allowed := []string{
		"/var/log/syslog", "/var/log/messages", "/var/log/auth.log",
		"/var/log/kern.log", "/var/log/dpkg.log", "/var/log/nginx/error.log",
	}
	for _, p := range allowed {
		if !logPathAllow(p) {
			t.Fatalf("%s should be allowed", p)
		}
	}
	denied := []string{
		"", "/var/log/", "/var/log/../etc/shadow", "/var/log/x|y",
		"/etc/passwd", "/var/log/x y", strings.Repeat("a", 300),
		"/var/log/syslog;rm", "/opt/log/app.log",
	}
	for _, p := range denied {
		if logPathAllow(p) {
			t.Fatalf("%q should be denied", p)
		}
	}
}
