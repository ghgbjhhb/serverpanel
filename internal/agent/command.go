package agent

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"os"
	"os/exec"
	"runtime"
	"unicode/utf16"
)

func buildExecCommand(ctx context.Context, script string) (*exec.Cmd, func(), error) {
	if runtime.GOOS == "windows" {
		return buildWindowsExecCommand(ctx, script)
	}
	if len(script) <= 64<<10 {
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
	return exec.CommandContext(ctx, "bash", file.Name()), cleanup, nil
}

func buildWindowsExecCommand(ctx context.Context, script string) (*exec.Cmd, func(), error) {
	prefix := "[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding $false\n"
	if len(script) <= 6000 {
		chars := utf16.Encode([]rune(prefix + script))
		buf := make([]byte, len(chars)*2)
		for i, c := range chars {
			binary.LittleEndian.PutUint16(buf[i*2:], c)
		}
		return exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(buf)), func() {}, nil
	}
	f, err := os.CreateTemp("", "panel-exec-*.ps1")
	if err != nil {
		return nil, nil, err
	}
	cleanup := func() { _ = os.Remove(f.Name()) }
	_, err = f.WriteString("\xef\xbb\xbf" + prefix + script)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		cleanup()
		return nil, nil, err
	}
	return exec.CommandContext(ctx, "powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", f.Name()), cleanup, nil
}
