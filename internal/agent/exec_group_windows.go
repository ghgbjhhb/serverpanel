//go:build windows

package agent

import (
	"os/exec"
)

func setExecPgid(cmd *exec.Cmd) {}

func killExecGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

// execSignal Windows 无 unix 信号语义，恒返回 ""（退出码足够）。
func execSignal(_ *exec.ExitError) string { return "" }
