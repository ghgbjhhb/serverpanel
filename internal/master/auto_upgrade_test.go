package master

import (
	"testing"
	"time"
)

func TestVersionOlderThan(t *testing.T) {
	cases := []struct {
		agent, master string
		older         bool
	}{
		{"0.5.0", "0.6.0", true},
		{"0.6.0", "0.6.1", true},
		{"0.6.1", "0.6.1", false},
		{"0.6.0", "0.6.0", false},
		{"0.7.0", "0.6.0", false},
		{"1.0.0", "0.9.9", false},
		{"0.5.9", "0.6.0", true},
		{"0.6", "0.6.1", true},
		{"", "0.6.0", false},      // 无法解析保守不推
		{"dev", "0.6.0", false},   // 无法解析保守不推
		{"0.6.0", "bogus", false}, // master 侧不可能，防御而已
		{"0.7.0evil", "0.8.1", false},
		{"0.7.0.1", "0.8.1", false},
		{"+0.7.0", "0.8.1", false},
		{"0.7.0", "0.8.1rc1", false},
		{"999999999999.1.2", "0.8.1", false},
		{"0.8.1", "0.8.1", false},
		{"0.8.1", "0.8.2", true},
	}
	for _, c := range cases {
		if got := versionOlderThan(c.agent, c.master); got != c.older {
			t.Errorf("versionOlderThan(%q,%q)=%v want %v", c.agent, c.master, got, c.older)
		}
	}
}

func TestAgentArchName(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"", "amd64", true},
		{"x86_64", "amd64", true},
		{"amd64", "amd64", true},
		{"aarch64", "arm64", true},
		{"arm64", "arm64", true},
		{"AMD64", "amd64", true},
		{"mips", "", false},
		{"../x", "", false},
	}
	for _, c := range cases {
		got, ok := agentArchName(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("agentArchName(%q)=(%q,%v) want (%q,%v)", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestUpgradeThrottler(t *testing.T) {
	th := newUpgradeThrottler(time.Hour)
	if !th.allow("s1") {
		t.Fatal("first allow rejected")
	}
	if th.allow("s1") {
		t.Fatal("immediate second allow accepted")
	}
	if !th.allow("s2") {
		t.Fatal("other server rejected")
	}
	th.interval = 0
	if !th.allow("s1") {
		t.Fatal("expired throttle rejected")
	}
}

func TestUpgradeTargetMissingBinary(t *testing.T) {
	// 单测工作目录无 downloads/release，必然缺包 → 静默跳过分支。
	if _, _, ok := upgradeTarget("https://panel.example", "x86_64"); ok {
		t.Fatal("missing binary accepted")
	}
	if _, _, ok := upgradeTarget("https://panel.example", "mips"); ok {
		t.Fatal("unknown arch accepted")
	}
}
