//go:build !windows

package agent

import (
	"os/exec"
	"strings"
	"syscall"
)

func setExecPgid(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func killExecGroup(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// execSignal 进程被信号杀死时的信号名（SIGKILL 风格大写）；正常退出/非信号死亡返回 ""。
func execSignal(ee *exec.ExitError) string {
	st, ok := ee.Sys().(syscall.WaitStatus)
	if !ok || !st.Signaled() {
		return ""
	}
	// Go 的 Signal.String() 返回小写动词（killed/terminated），统一成 SIG* 方便 AI 断言。
	switch st.Signal() {
	case syscall.SIGKILL:
		return "SIGKILL"
	case syscall.SIGTERM:
		return "SIGTERM"
	case syscall.SIGHUP:
		return "SIGHUP"
	case syscall.SIGINT:
		return "SIGINT"
	case syscall.SIGQUIT:
		return "SIGQUIT"
	default:
		return "SIG" + strings.ToUpper(st.Signal().String())
	}
}
