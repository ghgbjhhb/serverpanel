//go:build windows

package agent

import (
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/UserExistsError/conpty"
)

type windowsTerminal struct {
	pty  *conpty.ConPty
	once sync.Once
}

func (t *windowsTerminal) Read(b []byte) (int, error)  { return t.pty.Read(b) }
func (t *windowsTerminal) Write(b []byte) (int, error) { return t.pty.Write(b) }
func (t *windowsTerminal) Resize(cols, rows int) error { return t.pty.Resize(cols, rows) }
func (t *windowsTerminal) Close() error                { t.once.Do(func() { _ = t.pty.Close() }); return nil }
func terminalAvailable() bool                          { return conpty.IsConPtyAvailable() }
func startTerminal() (terminalProcess, error) {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	shell := filepath.Join(root, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	p, err := conpty.Start(syscall.EscapeArg(shell)+" -NoLogo -NoProfile", conpty.ConPtyDimensions(80, 25), conpty.ConPtyWorkDir(root), conpty.ConPtyEnv(scrubExecEnv()))
	if err != nil {
		return nil, err
	}
	return &windowsTerminal{pty: p}, nil
}
