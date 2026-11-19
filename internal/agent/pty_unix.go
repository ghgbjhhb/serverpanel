//go:build !windows

package agent

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"github.com/creack/pty"
)

type unixTerminal struct {
	file *os.File
	cmd  *exec.Cmd
	once sync.Once
}

func (t *unixTerminal) Read(b []byte) (int, error)  { return t.file.Read(b) }
func (t *unixTerminal) Write(b []byte) (int, error) { return t.file.Write(b) }
func (t *unixTerminal) Resize(cols, rows int) error {
	return pty.Setsize(t.file, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}
func (t *unixTerminal) Close() error {
	t.once.Do(func() {
		_ = t.file.Close()
		if t.cmd.Process != nil {
			_ = t.cmd.Process.Kill()
		}
		go func() { _ = t.cmd.Wait() }()
	})
	return nil
}
func terminalAvailable() bool { return true }
func startTerminal() (terminalProcess, error) {
	shell := "/bin/bash"
	if env := os.Getenv("SHELL"); env != "" {
		switch filepath.Base(env) {
		case "bash", "sh", "zsh", "fish", "dash":
			shell = env
		}
	}
	cmd := exec.Command(shell)
	f, err := pty.Start(cmd)
	if err != nil {
		return nil, err
	}
	return &unixTerminal{file: f, cmd: cmd}, nil
}
