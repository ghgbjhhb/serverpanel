//go:build !windows

package agent

import "context"

func QueryWindowsEvents(context.Context, WindowsEventQuery) (WindowsEventSnapshot, error) {
	return WindowsEventSnapshot{}, ErrWindowsOpsUnsupported
}

func QueryWindowsServices([]string) (map[string]WindowsServiceResult, error) {
	return nil, ErrWindowsOpsUnsupported
}

func ControlWindowsService(string, string) error { return ErrWindowsOpsUnsupported }

func RestartWindowsService(context.Context, string) error { return ErrWindowsOpsUnsupported }

func ChangeWindowsFirewallRule(context.Context, FirewallRule, bool) error {
	return ErrWindowsOpsUnsupported
}
