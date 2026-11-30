package agent

import (
	"reflect"
	"strings"
	"testing"

	"github.com/example/server-panel/internal/proto"
)

// ============ parseSSHConfigPorts ============

func TestParseSSHConfigPorts(t *testing.T) {
	content := `# SSH config
Port 22
Port 2222
# Port 3333
Port 4444,5555
  PORT 6666
ListenAddress 0.0.0.0
`
	got := parseSSHConfigPorts(content)
	want := []int{22, 2222, 4444, 5555, 6666}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parseSSHConfigPorts() = %v, want %v", got, want)
	}
	// 去重 + 升序
	got2 := parseSSHConfigPorts("Port 8080\nPort 22\nPort 8080\nPort 100\n")
	want2 := []int{22, 100, 8080}
	if !reflect.DeepEqual(got2, want2) {
		t.Fatalf("dedup/sort = %v, want %v", got2, want2)
	}
	// 无 Port 指令
	if got := parseSSHConfigPorts("PermitRootLogin no\n"); len(got) != 0 {
		t.Fatalf("no ports = %v, want empty", got)
	}
	// 无效端口忽略
	if got := parseSSHConfigPorts("Port 0\nPort 99999\nPort abc\nPort 22\n"); !reflect.DeepEqual(got, []int{22}) {
		t.Fatalf("invalid ports = %v, want [22]", got)
	}
}

// ============ guardSSHRules ============

func TestGuardSSHRulesPrioritySort(t *testing.T) {
	rules := []proto.FirewallRule{
		{PortStart: 100, Action: "allow", Priority: 10},
		{PortStart: 200, Action: "allow", Priority: -5},
		{PortStart: 300, Action: "allow", Priority: 0},
	}
	got := guardSSHRules(rules, nil)
	wantPorts := []int{200, 300, 100}
	for i, p := range wantPorts {
		if got[i].PortStart != p {
			t.Fatalf("sorted rule %d port = %d, want %d", i, got[i].PortStart, p)
		}
	}
}

func TestGuardSSHRulesNoDenyUnchanged(t *testing.T) {
	rules := []proto.FirewallRule{
		{PortStart: 80, Action: "allow", Enabled: true},
	}
	got := guardSSHRules(rules, []int{22})
	if len(got) != 1 || got[0].PortStart != 80 {
		t.Fatalf("no deny should not add guard, got %+v", got)
	}
}

func TestGuardSSHRulesAntiLockout(t *testing.T) {
	// 全局 deny 覆盖 SSH 端口时应被拦截（丢弃），避免锁死。
	rules := []proto.FirewallRule{
		{Protocol: "tcp", PortStart: 1, PortEnd: 65535, Source: "any", Action: "deny", Enabled: true},
	}
	got := guardSSHRules(rules, []int{22, 2222})
	if len(got) != 0 {
		t.Fatalf("global deny covering SSH should be blocked, got %d rules: %+v", len(got), got)
	}

	// 全局 deny 覆盖 SSH + 其他非 SSH 端口 deny：SSH deny 被丢弃，其余保留并补保护。
	rules1b := []proto.FirewallRule{
		{Protocol: "tcp", PortStart: 1, PortEnd: 65535, Source: "any", Action: "deny", Enabled: true},
		{Protocol: "tcp", PortStart: 8080, Source: "any", Action: "deny", Enabled: true},
	}
	got1b := guardSSHRules(rules1b, []int{22})
	if len(got1b) != 2 {
		t.Fatalf("expected 2 rules (8080 deny + 1 guard), got %d: %+v", len(got1b), got1b)
	}
	guards := 0
	for _, r := range got1b {
		if r.Comment == "panel ssh guard" && r.Action == "allow" && r.PortStart == 22 {
			guards++
		}
	}
	if guards != 1 {
		t.Fatalf("expected 1 guard for port 22, got %d", guards)
	}

	// 已存在 allow 规则覆盖 SSH 端口时，不重复插入。
	rules2 := []proto.FirewallRule{
		{Protocol: "tcp", PortStart: 8080, Source: "any", Action: "deny", Enabled: true},
		{Protocol: "tcp", PortStart: 22, Source: "any", Action: "allow", Enabled: true},
		{Protocol: "tcp", PortStart: 2222, Source: "any", Action: "allow", Enabled: true},
	}
	got2 := guardSSHRules(rules2, []int{22, 2222})
	if len(got2) != 3 {
		t.Fatalf("should not duplicate guards, got %d: %+v", len(got2), got2)
	}

	// 带来源的 deny 不是全局 deny（不会被丢弃）；但存在 deny 仍需补 SSH 放行保护。
	rules3 := []proto.FirewallRule{
		{Protocol: "tcp", PortStart: 22, Source: "10.0.0.0/8", Action: "deny", Enabled: true},
	}
	got3 := guardSSHRules(rules3, []int{22})
	if len(got3) != 2 {
		t.Fatalf("source-specific deny retained + guard expected, got %+v", got3)
	}
	if got3[0].Comment != "panel ssh guard" || got3[1].Action != "deny" {
		t.Fatalf("unexpected rules: %+v", got3)
	}
}

func TestGuardSSHRulesAnySources(t *testing.T) {
	for _, src := range []string{"", "any", "0.0.0.0/0", "::/0", "ANY"} {
		rules := []proto.FirewallRule{
			{Protocol: "tcp", PortStart: 22, Source: src, Action: "deny", Enabled: true},
		}
		got := guardSSHRules(rules, []int{22})
		if len(got) != 0 {
			t.Errorf("source %q: global deny on SSH port should be blocked, got %+v", src, got)
		}
	}
}

func TestGuardSSHRulesICMP(t *testing.T) {
	// ICMP deny 不针对 SSH 端口，不会被拦截；但存在 deny 时仍补 TCP 放行保护。
	rules := []proto.FirewallRule{
		{Protocol: "icmp", PortStart: 1, PortEnd: 65535, Source: "any", Action: "deny", Enabled: true},
	}
	got := guardSSHRules(rules, []int{22})
	if len(got) != 2 {
		t.Fatalf("icmp deny retained + tcp guard expected, got %+v", got)
	}
	if got[0].Comment != "panel ssh guard" || got[1].Action != "deny" {
		t.Fatalf("unexpected rules: %+v", got)
	}
}

// ============ parseUFWStatus ============

func TestParseUFWStatus(t *testing.T) {
	out := `Status: active
Logging: on (low)
Default: deny (incoming), allow (outgoing), disabled (routed)
New profiles: skip

To                         Action      From
--                         ------      ----
22/tcp                     ALLOW IN    Anywhere
8000/tcp                   DENY IN     Anywhere
80/tcp                     ALLOW IN    Anywhere                   # comment "panel managed"
22/tcp (v6)                ALLOW IN    Anywhere (v6)
`
	engine, active, din, dout, rules := parseUFWStatus(out)
	if engine != "ufw" || !active {
		t.Fatalf("engine=%q active=%v", engine, active)
	}
	if !strings.Contains(din, "deny") || !strings.Contains(dout, "allow") {
		t.Fatalf("defaults din=%q dout=%q", din, dout)
	}
	if len(rules) < 3 {
		t.Fatalf("expected >=3 rules, got %d: %+v", len(rules), rules)
	}
	foundAllow22 := false
	foundDeny8000 := false
	foundManaged := false
	for _, r := range rules {
		if r.Port == "22" && r.Action == "allow" {
			foundAllow22 = true
		}
		if r.Port == "8000" && r.Action == "deny" {
			foundDeny8000 = true
		}
		if r.Managed {
			foundManaged = true
		}
	}
	if !foundAllow22 || !foundDeny8000 || !foundManaged {
		t.Fatalf("missing expected rules: allow22=%v deny8000=%v managed=%v; rules=%+v", foundAllow22, foundDeny8000, foundManaged, rules)
	}

	// 未激活
	_, active2, _, _, _ := parseUFWStatus("Status: inactive\n")
	if active2 {
		t.Fatal("inactive ufw should not be active")
	}
}

// ============ parseFirewalldStatus ============

func TestParseFirewalldStatus(t *testing.T) {
	out := `public (active)
  target: default
  services: ssh dhcpv6-client
  ports: 80/tcp 443/tcp 8000:8100/tcp
  protocols: icmp
  rich rules:
	rule family="ipv4" source address="192.0.2.0/24" port port="3306" protocol="tcp" accept
	rule protocol value="icmp" accept
	rule family="ipv4" port port="8080" protocol="tcp" reject
`
	engine, active, rules := parseFirewalldStatus(out)
	if engine != "firewalld" || !active {
		t.Fatalf("engine=%q active=%v", engine, active)
	}
	if len(rules) < 6 {
		t.Fatalf("expected >=6 rules, got %d: %+v", len(rules), rules)
	}
	foundICMP := false
	foundDeny := false
	foundPortRange := false
	for _, r := range rules {
		if r.Protocol == "icmp" {
			foundICMP = true
		}
		if r.Action == "deny" {
			foundDeny = true
		}
		if r.Port == "8000:8100" {
			foundPortRange = true
		}
	}
	if !foundICMP || !foundDeny || !foundPortRange {
		t.Fatalf("missing: icmp=%v deny=%v range=%v; rules=%+v", foundICMP, foundDeny, foundPortRange, rules)
	}
}

// ============ parseNftRuleset ============

func TestParseNftRuleset(t *testing.T) {
	out := `table inet panel {
	chain input {
		type filter hook input priority -5; policy accept;
		tcp dport 22 accept
		ip saddr 10.0.0.0/8 tcp dport 80 accept
		ip protocol icmp accept comment "panel managed"
		ip6 nexthdr icmpv6 accept
		tcp dport 8080 drop
	}
}
`
	engine, rules := parseNftRuleset(out)
	if engine != "nftables" {
		t.Fatalf("engine=%q", engine)
	}
	if len(rules) != 5 {
		t.Fatalf("expected 5 rules, got %d: %+v", len(rules), rules)
	}
	foundICMP := false
	foundDeny := false
	foundManaged := false
	foundSource := false
	for _, r := range rules {
		if r.Protocol == "icmp" {
			foundICMP = true
		}
		if r.Action == "deny" {
			foundDeny = true
		}
		if r.Managed {
			foundManaged = true
		}
		if r.Source == "10.0.0.0/8" {
			foundSource = true
		}
	}
	if !foundICMP || !foundDeny || !foundManaged || !foundSource {
		t.Fatalf("missing: icmp=%v deny=%v managed=%v source=%v; rules=%+v", foundICMP, foundDeny, foundManaged, foundSource, rules)
	}
}

// ============ parseIptablesSave ============

func TestParseIptablesSave(t *testing.T) {
	out := `# Generated by iptables-save
*filter
:INPUT ACCEPT [0:0]
-A INPUT -p tcp --dport 22 -j ACCEPT
-A INPUT -s 10.0.0.0/8 -p tcp --dport 80 -j ACCEPT
-A INPUT -p icmp -j ACCEPT
-A INPUT -p tcp --dport 8080 -j DROP
-A INPUT -p tcp --dport 3306 -m comment --comment "panel managed" -j REJECT
COMMIT
`
	engine, rules := parseIptablesSave(out)
	if engine != "iptables" {
		t.Fatalf("engine=%q", engine)
	}
	if len(rules) != 5 {
		t.Fatalf("expected 5 rules, got %d: %+v", len(rules), rules)
	}
	foundDeny := false
	foundReject := false
	foundSource := false
	foundManaged := false
	foundICMP := false
	for _, r := range rules {
		if r.Action == "deny" {
			foundDeny = true
		}
		if r.Action == "reject" {
			foundReject = true
		}
		if r.Source == "10.0.0.0/8" {
			foundSource = true
		}
		if r.Managed {
			foundManaged = true
		}
		if r.Protocol == "icmp" {
			foundICMP = true
		}
	}
	if !foundDeny || !foundReject || !foundSource || !foundManaged || !foundICMP {
		t.Fatalf("missing: deny=%v reject=%v source=%v managed=%v icmp=%v; rules=%+v",
			foundDeny, foundReject, foundSource, foundManaged, foundICMP, rules)
	}
}

func TestNFTICMPSourceFamily(t *testing.T) {
	for _, tc := range []struct{ source, want, forbidden string }{
		{"192.0.2.0/24", "ip saddr 192.0.2.0/24 ip protocol icmp accept", "ipv6-icmp"},
		{"2001:db8::/32", "ip6 saddr 2001:db8::/32 meta l4proto ipv6-icmp accept", "ip protocol icmp"},
		{"any", "ip protocol icmp accept", ""},
	} {
		script := strings.Join(nftTableCommands([]FirewallRule{{Protocol: "icmp", Source: tc.source, Action: "allow", Enabled: true}}), "\n")
		if !strings.Contains(script, tc.want) || tc.forbidden != "" && strings.Contains(script, tc.forbidden) {
			t.Fatalf("source %s: %s", tc.source, script)
		}
		if tc.source == "any" && !strings.Contains(script, "meta l4proto ipv6-icmp accept") {
			t.Fatal("unrestricted ICMP should cover IPv6 too")
		}
	}
}
