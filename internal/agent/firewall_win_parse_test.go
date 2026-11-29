package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/example/server-panel/internal/proto"
)

func TestParseWindowsFirewallJSON(t *testing.T) {
	raw := []byte(`{
		"profiles": [
			{"Name":"Domain","Enabled":false,"DefaultInboundAction":"Block","DefaultOutboundAction":"Allow"},
			{"Name":"Private","Enabled":true,"DefaultInboundAction":"NotConfigured","DefaultOutboundAction":"NotConfigured"}
		],
		"rules": [
			{"Name":"server-panel-abc","DisplayName":"Panel TCP 8080","Group":"Server Panel Managed","Direction":"Inbound","Action":"Allow","Enabled":true,"Protocol":"TCP","LocalPort":"8080","RemoteAddress":"Any"},
			{"Name":"{guid-1234}","DisplayName":"Block 3389","Group":"Custom","Direction":"Inbound","Action":"Block","Enabled":false,"Protocol":"TCP","LocalPort":["3389","22"],"RemoteAddress":["1.2.3.4","0.0.0.0/0"]}
		]
	}`)
	got := parseWindowsFirewallJSON(raw)
	if got.Engine != "windows" {
		t.Fatalf("engine = %q, want windows", got.Engine)
	}
	if !got.Active {
		t.Fatal("active = false, want true (Private profile enabled)")
	}
	if got.DefaultIn != "deny" {
		t.Fatalf("default_in = %q, want deny", got.DefaultIn)
	}
	if got.DefaultOut != "allow" {
		t.Fatalf("default_out = %q, want allow", got.DefaultOut)
	}
	if len(got.SSHPorts) != 2 || got.SSHPorts[0] != 3389 || got.SSHPorts[1] != 22 {
		t.Fatalf("ssh_ports = %v, want [3389 22]", got.SSHPorts)
	}
	if got.ObservedAt == "" {
		t.Fatal("observed_at is empty")
	}
	if len(got.Rules) != 2 {
		t.Fatalf("rules = %d, want 2", len(got.Rules))
	}
	if !got.Rules[0].Managed {
		t.Fatal("rule 0 not managed, want Server Panel Managed")
	}
	if got.Rules[0].Action != "allow" || got.Rules[0].Port != "8080" || got.Rules[1].Action != "deny" {
		t.Fatalf("unexpected rules: %+v", got.Rules)
	}
	if got.Rules[1].Managed {
		t.Fatal("rule 1 unexpectedly managed")
	}
	if got.Rules[1].Port != "3389,22" {
		t.Fatalf("rule 1 port = %q, want 3389,22", got.Rules[1].Port)
	}
}

func TestParseWindowsFirewallJSONSingleObject(t *testing.T) {
	// PowerShell ConvertTo-Json 单元素输出对象而非数组。
	raw := []byte(`{
		"profiles": {"Name":"Private","Enabled":true,"DefaultInboundAction":"Allow","DefaultOutboundAction":"Allow"},
		"rules": {"Name":"only","DisplayName":"Only","Group":"Server Panel Managed","Direction":"Inbound","Action":"Allow","Enabled":true,"Protocol":"UDP","LocalPort":"53","RemoteAddress":"Any"}
	}`)
	got := parseWindowsFirewallJSON(raw)
	if got.Error != "" {
		t.Fatalf("unexpected error: %s", got.Error)
	}
	if !got.Active || len(got.Rules) != 1 {
		t.Fatalf("active=%v rules=%d, want true/1", got.Active, len(got.Rules))
	}
	if !got.Rules[0].Managed || got.Rules[0].Protocol != "udp" {
		t.Fatalf("unexpected rule: %+v", got.Rules[0])
	}
}

func TestParseWindowsFirewallJSONInvalid(t *testing.T) {
	got := parseWindowsFirewallJSON([]byte(`not json`))
	if got.Engine != "windows" || got.Error == "" {
		t.Fatalf("invalid input: engine=%q error=%q", got.Engine, got.Error)
	}
}

func TestGuardWindowsCriticalPorts(t *testing.T) {
	rules := []proto.FirewallRule{
		{Protocol: "tcp", PortStart: 3389, Action: "deny", Enabled: true, Source: ""},                   // 拦截：全局 RDP deny
		{Protocol: "tcp", PortStart: 22, Action: "deny", Enabled: true, Source: "any"},                  // 拦截：全局 SSH deny
		{Protocol: "tcp", PortStart: 22, Action: "deny", Enabled: true, Source: "0.0.0.0/0"},            // 拦截
		{Protocol: "tcp", PortStart: 3389, Action: "deny", Enabled: true, Source: "::/0"},               // 拦截
		{Protocol: "tcp", PortStart: 3300, PortEnd: 3400, Action: "deny", Enabled: true, Source: "any"}, // 拦截：范围含 3389
		{Protocol: "tcp", PortStart: 3389, Action: "deny", Enabled: true, Source: "1.2.3.4"},            // 保留：非全局源
		{Protocol: "tcp", PortStart: 3389, Action: "allow", Enabled: true, Source: "any"},               // 保留：allow
		{Protocol: "tcp", PortStart: 3389, Action: "deny", Enabled: false, Source: "any"},               // 保留：未启用
		{Protocol: "udp", PortStart: 22, Action: "deny", Enabled: true, Source: "any"},                  // 保留：UDP deny 不影响 TCP SSH
		{Protocol: "tcp", PortStart: 8080, Action: "deny", Enabled: true, Source: "any"},                // 保留：普通端口
	}
	got := guardWindowsCriticalPorts(rules)
	if len(got) != 5 {
		t.Fatalf("got %d rules, want 5: %+v", len(got), got)
	}
	// 校验保留集合按协议/源/动作/起始端口唯一标识。
	seen := map[string]bool{}
	for _, r := range got {
		key := strings.Join([]string{r.Protocol, r.Source, r.Action, jsonNumber(r.PortStart)}, "|")
		seen[key] = true
	}
	for _, want := range []string{
		"tcp|1.2.3.4|deny|3389",
		"tcp|any|allow|3389",
		"tcp|any|deny|3389", // 未启用的那条
		"udp|any|deny|22",
		"tcp|any|deny|8080",
	} {
		if !seen[want] {
			t.Errorf("missing kept rule %q in %v", want, seen)
		}
	}
}

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
