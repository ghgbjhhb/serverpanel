//go:build windows

package agent

import (
	"os/exec"
	"strconv"
)

func setExecPgid(cmd *exec.Cmd) {}

func killExecGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		// Ask Windows to terminate the process tree before falling back to the parent.
		_ = exec.Command("taskkill.exe", "/PID", strconv.Itoa(cmd.Process.Pid), "/T", "/F").Run()
		_ = cmd.Process.Kill()
	}
}

// execSignal Windows 无 unix 信号语义，恒返回 ""（退出码足够）。
func execSignal(_ *exec.ExitError) string { return "" }
