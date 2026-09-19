package agent

import (
	"context"
	"os"
	"os/exec"
)

const frpTOMLPath = "/etc/frp/frpc.toml"
const frpBakPath = "/etc/frp/frpc.toml.bak"

func runFrp(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

func runFrpDo(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), cmdTimeout)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Run()
}

func ApplyFRP(toml string) error {
	if err := os.MkdirAll("/etc/frp", 0755); err != nil {
		return err
	}
	if cur, err := os.ReadFile(frpTOMLPath); err == nil {
		_ = os.WriteFile(frpBakPath, cur, 0600)
	}
	if err := os.WriteFile(frpTOMLPath, []byte(toml), 0600); err != nil {
		return err
	}
	if _, err := exec.LookPath("frpc"); err != nil {
		return err
	}
	// verify 失败必须阻断 restart：否则坏配置直接把隧道干掉。
	// 同时恢复 .bak：坏文件不留盘，下次 restart 仍用上一份有效配置。
	if out, err := runFrp("frpc", "verify", "-c", frpTOMLPath); err != nil {
		if bak, e := os.ReadFile(frpBakPath); e == nil {
			_ = os.WriteFile(frpTOMLPath, bak, 0600)
		} else {
			_ = os.Remove(frpTOMLPath)
		}
		return &FrpCheckError{Out: string(out), Err: err}
	}
	if err := runFrpDo("systemctl", "restart", "frpc"); err != nil {
		if bak, e := os.ReadFile(frpBakPath); e == nil {
			_ = os.WriteFile(frpTOMLPath, bak, 0600)
			_ = runFrpDo("systemctl", "restart", "frpc")
		}
		return err
	}
	return nil
}

// FrpCheckError frpc verify 失败明细。
type FrpCheckError struct {
	Out string
	Err error
}

func (e *FrpCheckError) Error() string { return "frpc verify failed: " + e.Out }
