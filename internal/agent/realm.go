package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const realmTOMLPath = "/etc/realm/config.toml"
const realmBakPath = "/etc/realm/config.toml.bak"

// cmdTimeout 系统命令超时：realm check / systemctl 挂起时熔断。
const cmdTimeout = 30 * time.Second

func runRealm(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

func runRealmDo(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Run()
}

// ApplyRealm 落盘 TOML -> realm -c check -> systemd restart，
// 失败自动回滚上一份有效配置（需求 §8.4）。
func ApplyRealm(toml string) error {
	if strings.TrimSpace(toml) == "endpoints = []" {
		if _, err := exec.LookPath("realm"); err != nil {
			return nil
		}
		return runRealmDo("systemctl", "stop", "realm")
	}
	if _, err := exec.LookPath("realm"); err != nil {
		return fmt.Errorf("realm binary not found: %w", err)
	}
	if err := os.MkdirAll("/etc/realm", 0755); err != nil {
		return err
	}
	if cur, err := os.ReadFile(realmTOMLPath); err == nil {
		_ = os.WriteFile(realmBakPath, cur, 0600)
	}
	if err := os.WriteFile(realmTOMLPath, []byte(toml), 0600); err != nil {
		return err
	}
	if out, err := runRealm("realm", "-c", realmTOMLPath, "check"); err != nil {
		rollback()
		return &RealmCheckError{Out: string(out), Err: err}
	}
	if err := runRealmDo("systemctl", "restart", "realm"); err != nil {
		rollback()
		return err
	}
	return nil
}

func rollback() {
	if bak, err := os.ReadFile(realmBakPath); err == nil {
		_ = os.WriteFile(realmTOMLPath, bak, 0600)
		_ = runRealmDo("systemctl", "restart", "realm")
	}
}

// RealmCheckError 配置校验失败明细。
type RealmCheckError struct {
	Out string
	Err error
}

func (e *RealmCheckError) Error() string {
	parts := []string{"realm check failed"}
	if out := strings.TrimSpace(e.Out); out != "" {
		parts = append(parts, out)
	}
	if e.Err != nil {
		parts = append(parts, e.Err.Error())
	}
	return strings.Join(parts, ": ")
}

func (e *RealmCheckError) Unwrap() error { return e.Err }
