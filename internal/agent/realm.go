package agent

import (
	"os"
	"os/exec"
)

const realmTOMLPath = "/etc/realm/config.toml"
const realmBakPath = "/etc/realm/config.toml.bak"

// ApplyRealm 落盘 TOML -> realm -c check -> systemd restart，
// 失败自动回滚上一份有效配置（需求 §8.4）。
func ApplyRealm(toml string) error {
	if err := os.MkdirAll("/etc/realm", 0755); err != nil {
		return err
	}
	if cur, err := os.ReadFile(realmTOMLPath); err == nil {
		_ = os.WriteFile(realmBakPath, cur, 0644)
	}
	if err := os.WriteFile(realmTOMLPath, []byte(toml), 0644); err != nil {
		return err
	}
	if out, err := exec.Command("realm", "-c", realmTOMLPath, "check").CombinedOutput(); err != nil {
		rollback()
		return &RealmCheckError{Out: string(out), Err: err}
	}
	if err := exec.Command("systemctl", "restart", "realm").Run(); err != nil {
		rollback()
		return err
	}
	return nil
}

func rollback() {
	if bak, err := os.ReadFile(realmBakPath); err == nil {
		_ = os.WriteFile(realmTOMLPath, bak, 0644)
		_ = exec.Command("systemctl", "restart", "realm").Run()
	}
}

// RealmCheckError 配置校验失败明细。
type RealmCheckError struct {
	Out string
	Err error
}

func (e *RealmCheckError) Error() string { return "realm check failed: " + e.Out }
