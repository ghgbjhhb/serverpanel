package agent

import (
	"strings"
	"testing"
)

func TestValidateUnifiedServiceOpNames(t *testing.T) {
	valid := []string{
		"sshd", "nginx.service", "my_service", "a.b:c@d-e", "svc:1",
		strings.Repeat("a", 128), "-leading-dash",
	}
	for _, name := range valid {
		if err := validateUnifiedServiceOp("linux", name, "restart"); err != nil {
			t.Errorf("valid name %q rejected: %v", name, err)
		}
	}

	invalid := []string{
		"", "a b", "has space", "../etc/passwd", "a/b", "a\\b", "a;b", "a|b",
		"$(id)", "a\nb", "a\tb", "服务", strings.Repeat("a", 129),
	}
	for _, name := range invalid {
		if err := validateUnifiedServiceOp("linux", name, "restart"); err == nil {
			t.Errorf("invalid name %q accepted", name)
		}
	}
}

func TestValidateUnifiedServiceOpLinuxActions(t *testing.T) {
	for _, action := range []string{"start", "stop", "restart", "enable", "disable"} {
		if err := validateUnifiedServiceOp("linux", "sshd", action); err != nil {
			t.Errorf("linux action %q rejected: %v", action, err)
		}
	}
	// Windows 专属动作在 Linux 上必须拒绝。
	for _, action := range []string{"pause", "continue", "RESTART", "", "rm", "mask"} {
		if err := validateUnifiedServiceOp("linux", "sshd", action); err == nil {
			t.Errorf("linux must reject action %q", action)
		}
	}
}

func TestValidateUnifiedServiceOpWindowsActions(t *testing.T) {
	for _, action := range []string{"start", "stop", "restart", "pause", "continue"} {
		if err := validateUnifiedServiceOp("windows", "EventLog", action); err != nil {
			t.Errorf("windows action %q rejected: %v", action, err)
		}
	}
	// Linux 专属动作在 Windows 上必须拒绝。
	for _, action := range []string{"enable", "disable", "pause ", "PAUSE"} {
		if err := validateUnifiedServiceOp("windows", "EventLog", action); err == nil {
			t.Errorf("windows must reject action %q", action)
		}
	}
}

func TestValidateUnifiedServiceOpUnsupportedPlatform(t *testing.T) {
	for _, goos := range []string{"darwin", "freebsd", "", "LINUX"} {
		if err := validateUnifiedServiceOp(goos, "svc", "start"); err == nil {
			t.Errorf("unsupported GOOS %q accepted", goos)
		}
	}
}

func TestValidateUnifiedServiceOpIsPure(t *testing.T) {
	// 校验为纯函数：相同入参必须得到一致结论，且大小写不归一化（动作严格小写）。
	for i := 0; i < 2; i++ {
		if err := validateUnifiedServiceOp("linux", "nginx.service", "restart"); err != nil {
			t.Fatalf("pass %d: %v", i, err)
		}
		if err := validateUnifiedServiceOp("linux", "nginx.service", "Restart"); err == nil {
			t.Fatalf("pass %d: mixed-case action accepted", i)
		}
	}
}
