package agent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const realmTOMLPath = "/etc/realm/config.toml"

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

// readExisting 读取现有配置；文件不存在返回 ok=false 且不报错，其余 I/O 错误返回。
func readExisting(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, false, nil
		}
		return nil, false, err
	}
	return data, true, nil
}

// restoreConfig 用本次读取到的旧配置回滚：有旧配置写回，无旧配置移除本次新文件。
func restoreConfig(path string, old []byte, hadOld bool) error {
	if hadOld {
		return os.WriteFile(path, old, 0600)
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// ApplyRealm 落盘 TOML -> realm -c check -> systemd restart，
// 失败恢复本次读取到的旧配置（需求 §8.4）。
func ApplyRealm(toml string) error {
	if strings.TrimSpace(toml) == "endpoints = []" {
		if _, err := exec.LookPath("realm"); err != nil {
			_, hadOld, readErr := readExisting(realmTOMLPath)
			if readErr != nil {
				return readErr
			}
			if !hadOld {
				return nil
			}
		}
		if err := os.MkdirAll("/etc/realm", 0755); err != nil {
			return err
		}
		if err := os.WriteFile(realmTOMLPath, []byte(toml), 0600); err != nil {
			return err
		}
		return runRealmDo("systemctl", "stop", "realm")
	}
	if _, err := exec.LookPath("realm"); err != nil {
		return fmt.Errorf("realm binary not found: %w", err)
	}
	if err := os.MkdirAll("/etc/realm", 0755); err != nil {
		return err
	}
	old, hadOld, err := readExisting(realmTOMLPath)
	if err != nil {
		return err
	}
	if err := os.WriteFile(realmTOMLPath, []byte(toml), 0600); err != nil {
		return err
	}
	if out, err := runRealm("realm", "-c", realmTOMLPath, "check"); err != nil {
		if rerr := restoreConfig(realmTOMLPath, old, hadOld); rerr != nil {
			return rerr
		}
		return &RealmCheckError{Out: string(out), Err: err}
	}
	if err := runRealmDo("systemctl", "restart", "realm"); err != nil {
		if rerr := restoreConfig(realmTOMLPath, old, hadOld); rerr != nil {
			return rerr
		}
		if hadOld {
			return errors.Join(err, runRealmDo("systemctl", "restart", "realm"))
		}
		return err
	}
	return nil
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
