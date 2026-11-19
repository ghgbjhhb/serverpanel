//go:build windows

package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

const windowsOpsOutputLimit = 2 << 20

type windowsLimitedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *windowsLimitedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errors.New("command output limit exceeded")
	}
	return b.Buffer.Write(p)
}

func windowsSystemExecutable(parts ...string) (string, error) {
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return "", err
	}
	return filepath.Join(append([]string{dir}, parts...)...), nil
}

// QueryWindowsEvents reads a bounded snapshot using wevtutil. The caller can cancel ctx.
// Security requires appropriate channel permissions; errors are returned to the caller.
func QueryWindowsEvents(ctx context.Context, query WindowsEventQuery) (WindowsEventSnapshot, error) {
	query, err := validateWindowsEventQuery(query)
	if err != nil {
		return WindowsEventSnapshot{}, err
	}
	name, err := windowsSystemExecutable("wevtutil.exe")
	if err != nil {
		return WindowsEventSnapshot{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, "qe", query.Channel, fmt.Sprintf("/c:%d", query.Lines), "/rd:true", "/f:xml", "/e:Events", "/uni:true")
	out := &windowsLimitedBuffer{limit: 4*windowsOpsOutputLimit + 2}
	stderr := &windowsLimitedBuffer{limit: 8192}
	cmd.Stdout, cmd.Stderr = out, stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return WindowsEventSnapshot{}, fmt.Errorf("event query failed: %w", ctx.Err())
		}
		return WindowsEventSnapshot{}, fmt.Errorf("event query failed: %w (channel may be inaccessible)", err)
	}
	data := out.Bytes()
	if len(data) >= 2 && data[0] == 0xff && data[1] == 0xfe {
		data = data[2:]
	}
	if len(data)%2 != 0 {
		return WindowsEventSnapshot{}, errors.New("invalid UTF-16 event output")
	}
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(data[i*2:])
	}
	text := string(utf16.Decode(units))
	if len(text) > windowsOpsOutputLimit {
		return WindowsEventSnapshot{}, errors.New("event output limit exceeded")
	}
	decoder := xml.NewDecoder(strings.NewReader(text))
	for {
		_, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return WindowsEventSnapshot{}, fmt.Errorf("invalid event XML: %w", err)
		}
	}
	return WindowsEventSnapshot{XML: text}, nil
}

func windowsOpenService(name string, access uint32) (windows.Handle, error) {
	if len(name) == 0 || len(name) > 256 || strings.ContainsAny(name, "\x00/\\") {
		return 0, errors.New("invalid Windows service name")
	}
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return 0, err
	}
	defer windows.CloseServiceHandle(manager)
	return windows.OpenService(manager, ptr, access)
}

func windowsServiceState(state uint32) string {
	switch svc.State(state) {
	case svc.Running:
		return "active"
	case svc.Stopped:
		return "inactive"
	default:
		return "unknown"
	}
}

// QueryWindowsServices queries at most 32 named SCM services using query-only rights.
// Each failure is reported as unknown with its underlying error, not inactive.
func QueryWindowsServices(names []string) (map[string]WindowsServiceResult, error) {
	if len(names) > 32 {
		return nil, errors.New("at most 32 services may be queried")
	}
	out := make(map[string]WindowsServiceResult, len(names))
	for _, name := range names {
		h, err := windowsOpenService(name, windows.SERVICE_QUERY_STATUS)
		if err != nil {
			out[name] = WindowsServiceResult{Status: "unknown", Error: err.Error()}
			continue
		}
		var status windows.SERVICE_STATUS_PROCESS
		var needed uint32
		err = windows.QueryServiceStatusEx(h, windows.SC_STATUS_PROCESS_INFO, (*byte)(unsafe.Pointer(&status)), uint32(unsafe.Sizeof(status)), &needed)
		windows.CloseServiceHandle(h)
		if err != nil {
			out[name] = WindowsServiceResult{Status: "unknown", Error: err.Error()}
		} else {
			out[name] = WindowsServiceResult{Status: windowsServiceState(status.CurrentState)}
		}
	}
	return out, nil
}

func windowsServiceCommand(action string) (access, control uint32, err error) {
	switch action {
	case "start":
		access = windows.SERVICE_START
	case "stop":
		access, control = windows.SERVICE_STOP, windows.SERVICE_CONTROL_STOP
	case "pause":
		access, control = windows.SERVICE_PAUSE_CONTINUE, windows.SERVICE_CONTROL_PAUSE
	case "continue":
		access, control = windows.SERVICE_PAUSE_CONTINUE, windows.SERVICE_CONTROL_CONTINUE
	default:
		err = errors.New("action must be start, stop, pause, or continue")
	}
	return
}

// ControlWindowsService submits start, stop, pause, or continue to SCM and returns
// once SCM accepts the request. It does not wait for the service to reach its target state.
func ControlWindowsService(name, action string) error {
	access, control, err := windowsServiceCommand(action)
	if err != nil {
		return err
	}
	h, err := windowsOpenService(name, access)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(h)
	if action == "start" {
		return windows.StartService(h, 0, nil)
	}
	var status windows.SERVICE_STATUS
	return windows.ControlService(h, control, &status)
}

// RestartWindowsService requests a stop, waits up to 30 seconds for the stopped
// state, then requests a start. It returns when SCM accepts the start request,
// not when the service is running. On timeout a stop may still be in progress.
func RestartWindowsService(ctx context.Context, name string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	h, err := windowsOpenService(name, windows.SERVICE_QUERY_STATUS|windows.SERVICE_STOP|windows.SERVICE_START)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(h)
	query := func() (svc.State, error) {
		var status windows.SERVICE_STATUS_PROCESS
		var needed uint32
		err := windows.QueryServiceStatusEx(h, windows.SC_STATUS_PROCESS_INFO, (*byte)(unsafe.Pointer(&status)), uint32(unsafe.Sizeof(status)), &needed)
		return svc.State(status.CurrentState), err
	}
	stop := func() error {
		var status windows.SERVICE_STATUS
		return windows.ControlService(h, windows.SERVICE_CONTROL_STOP, &status)
	}
	start := func() error { return windows.StartService(h, 0, nil) }
	wait := func(ctx context.Context) error {
		timer := time.NewTimer(250 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}
	return restartWindowsService(ctx, query, stop, start, wait)
}

func restartWindowsService(ctx context.Context, query func() (svc.State, error), stop, start func() error, wait func(context.Context) error) error {
	stopRequested := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		state, err := query()
		if err != nil {
			return fmt.Errorf("query service before restart: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		switch state {
		case svc.Stopped:
			if err := start(); err != nil {
				return fmt.Errorf("start service during restart: %w", err)
			}
			return nil
		case svc.Running, svc.Paused:
			if !stopRequested {
				if err := stop(); err != nil {
					return fmt.Errorf("stop service during restart: %w", err)
				}
				stopRequested = true
			}
		case svc.StopPending, svc.StartPending, svc.PausePending, svc.ContinuePending:
		default:
			return fmt.Errorf("unrecognized service state %d", state)
		}
		if err := wait(ctx); err != nil {
			return fmt.Errorf("wait for service during restart: %w", err)
		}
	}
}

const windowsFirewallScript = `$ErrorActionPreference = 'Stop'
$specs = @(ConvertFrom-Json ([Console]::In.ReadToEnd()))
foreach ($s in $specs) {
  $matches = @(Get-NetFirewallRule -PolicyStore PersistentStore -ErrorAction Stop | Where-Object { $_.Name -ceq $s.name })
  if ($matches.Count -gt 1) { throw 'multiple rules with managed name' }
  if ($matches.Count -eq 1) {
    $existing = $matches[0]
    if ($existing.Group -cne 'Server Panel Managed' -or $existing.Description -cne ('Server Panel managed rule ' + $s.name)) { throw 'managed rule name collision' }
    if (-not $s.enabled) { $existing | Remove-NetFirewallRule -ErrorAction Stop }
  } elseif ($s.enabled) {
    $verdict = if ($s.action -eq 'allow') { 'Allow' } else { 'Block' }
    New-NetFirewallRule -PolicyStore PersistentStore -Name $s.name -DisplayName $s.name -Group 'Server Panel Managed' -Description ('Server Panel managed rule ' + $s.name) -Direction Inbound -Action $verdict -Protocol $s.protocol -LocalPort $s.port -RemoteAddress $s.source -Profile Any -Enabled True -ErrorAction Stop | Out-Null
  }
}`

func windowsEncodedCommand(s string) string {
	units := utf16.Encode([]rune(s))
	data := make([]byte, len(units)*2)
	for i, u := range units {
		binary.LittleEndian.PutUint16(data[i*2:], u)
	}
	return base64.StdEncoding.EncodeToString(data)
}

// ChangeWindowsFirewallRule modifies only the explicit panel-owned rule. confirmed
// must represent an affirmative, per-operation user confirmation. Enabled=false
// removes the matching rule. This is not a full desired-state reconciliation; a
// change to rule fields requires explicitly removing the old identity as well.
// Multiple protocols can partially succeed; retrying the same operation is safe.
func ChangeWindowsFirewallRule(ctx context.Context, rule FirewallRule, confirmed bool) error {
	if !confirmed {
		return errors.New("explicit firewall change confirmation required")
	}
	specs, err := windowsFirewallSpecs(rule)
	if err != nil {
		return err
	}
	input, err := json.Marshal(specs)
	if err != nil {
		return err
	}
	name, err := windowsSystemExecutable("WindowsPowerShell", "v1.0", "powershell.exe")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", windowsEncodedCommand(windowsFirewallScript))
	cmd.Stdin = bytes.NewReader(input)
	stderr := &windowsLimitedBuffer{limit: 8192}
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return fmt.Errorf("firewall change failed (some rules may already have changed): %w; %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
