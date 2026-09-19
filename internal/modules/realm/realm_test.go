package realm

import (
	"strings"
	"testing"
)

func TestValidateRuleOK(t *testing.T) {
	r := &Rule{Name: "web", Protocol: "tcp", ListenAddr: "0.0.0.0:10000", RemoteAddr: "1.1.1.1:20000"}
	if err := ValidateRule(r); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestValidateRuleRejects(t *testing.T) {
	cases := []Rule{
		{Protocol: "http", ListenAddr: "0.0.0.0:1", RemoteAddr: "1.1.1.1:2"},
		{Protocol: "tcp", ListenAddr: `0.0.0.0:1"`, RemoteAddr: "1.1.1.1:2"},
		{Protocol: "tcp", ListenAddr: "0.0.0.0:1\nremote=\"evil\"", RemoteAddr: "1.1.1.1:2"},
		{Protocol: "tcp", ListenAddr: "noport", RemoteAddr: "1.1.1.1:2"},
		{Protocol: "tcp", ListenAddr: "0.0.0.0:0", RemoteAddr: "1.1.1.1:2"},
		{Protocol: "tcp", ListenAddr: "0.0.0.0:99999", RemoteAddr: "1.1.1.1:2"},
		{Protocol: "tcp", ListenAddr: "0.0.0.0:1", RemoteAddr: ""},
	}
	for i, c := range cases {
		if err := ValidateRule(&c); err == nil {
			t.Fatalf("case %d should fail: %+v", i, c)
		}
	}
}

func TestRenderTOMLEscapesQuotes(t *testing.T) {
	toml := RenderTOML([]Rule{{ListenAddr: `0.0.0.0:1`, RemoteAddr: "1.1.1.1:2", Protocol: "tcp"}})
	if !strings.Contains(toml, `listen = "0.0.0.0:1"`) {
		t.Fatalf("bad toml: %s", toml)
	}
	// 注入载荷即使绕过校验也不会破坏 TOML 结构（%q 转义）。
	evil := RenderTOML([]Rule{{ListenAddr: `a"b`, RemoteAddr: "c\nd", Protocol: "tcp"}})
	if strings.Contains(evil, "listen = \"a\"b\"") {
		t.Fatalf("unescaped injection: %s", evil)
	}
}
