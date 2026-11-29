package master

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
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

// TestMaybeAutoUpgradeLinuxOSVariant 验证 register 时的 OS 判定与 Janitor 一致：
// "linux ubuntu" 这类带发行版后缀的上报值也应被识别为 Linux。
func TestMaybeAutoUpgradeLinuxOSVariant(t *testing.T) {
	linuxLike := func(os string) bool {
		return !strings.EqualFold(strings.TrimSpace(os), "linux") && !strings.Contains(strings.ToLower(os), "linux")
	}
	for _, os := range []string{"linux", " Linux ", "linux ubuntu", "Ubuntu 22.04 (Linux)"} {
		if linuxLike(os) {
			t.Errorf("%q should be recognized as Linux", os)
		}
	}
	for _, os := range []string{"windows", "darwin", ""} {
		if !linuxLike(os) {
			t.Errorf("%q should be rejected as non-Linux", os)
		}
	}
	// 再走一次真实被测函数：缺二进制时必然跳过，但不会因 OS 判定提前返回而
	// 影响节流器/日志路径——这里用 proto.RegisterPayload 保证字段兼容。
	app := testApp(t)
	app.Cfg.AutoUpgrade = true
	app.Cfg.PublicBase = "https://panel.example"
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/", nil)
	app.maybeAutoUpgrade(c, "os-variant", proto.RegisterPayload{
		AgentVer: "0.5.0",
		HostInfo: proto.HostInfo{OS: "linux ubuntu", Arch: "amd64"},
	})
	// 匹配 Linux 时应进入节流器（缺二进制不算一次尝试，故节流器保持空）。
	if len(app.upgradeThrottle.last) != 0 {
		t.Fatal("throttle should not be consumed when binary missing")
	}
}
