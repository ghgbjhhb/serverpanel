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
