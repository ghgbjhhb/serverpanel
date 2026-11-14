package agent

import (
	"context"
	"os"
	"os/exec"
	"runtime"
)

func buildExecCommand(ctx context.Context, script string) (*exec.Cmd, func(), error) {
	if len(script) <= 64<<10 {
		if runtime.GOOS == "windows" {
			return exec.CommandContext(ctx, "cmd", "/C", script), func() {}, nil
		}
		return exec.CommandContext(ctx, "bash", "-c", script), func() {}, nil
	}
	file, err := os.CreateTemp("", "panel-exec-*.cmd")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.Remove(file.Name()) }
	if _, err = file.WriteString(script); err != nil {
		_ = file.Close()
		cleanup()
		return nil, nil, err
	}
	if err = file.Close(); err != nil {
		cleanup()
		return nil, nil, err
	}
	if runtime.GOOS == "windows" {
		return exec.CommandContext(ctx, "cmd", "/C", file.Name()), cleanup, nil
	}
	return exec.CommandContext(ctx, "bash", file.Name()), cleanup, nil
}
