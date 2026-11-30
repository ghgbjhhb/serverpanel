package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
)

const frpTOMLPath = "/etc/frp/frpc.toml"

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
	if _, err := exec.LookPath("frpc"); err != nil {
		return err
	}
	if err := os.MkdirAll("/etc/frp", 0755); err != nil {
		return err
	}
	old, hadOld, err := readExisting(frpTOMLPath)
	if err != nil {
		return err
	}
	if err := os.WriteFile(frpTOMLPath, []byte(toml), 0600); err != nil {
		return err
	}
	// verify 失败必须阻断 restart：坏配置不留在盘上。
	if out, err := runFrp("frpc", "verify", "-c", frpTOMLPath); err != nil {
		if rerr := restoreConfig(frpTOMLPath, old, hadOld); rerr != nil {
			return rerr
		}
		return &FrpCheckError{Out: string(out), Err: err}
	}
	if err := runFrpDo("systemctl", "restart", "frpc"); err != nil {
		if rerr := restoreConfig(frpTOMLPath, old, hadOld); rerr != nil {
			return rerr
		}
		if hadOld {
			return errors.Join(err, runFrpDo("systemctl", "restart", "frpc"))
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
