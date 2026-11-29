//go:build !windows

package agent

import (
	"github.com/example/server-panel/internal/proto"
)

// inspectWindowsFirewall 在非 Windows 平台返回空快照。
func inspectWindowsFirewall() proto.FirewallInspectResult {
	return proto.FirewallInspectResult{
		Engine: "none",
		Rules:  []proto.FirewallLiveRule{},
	}
}

// applyWindowsFirewall 在非 Windows 平台返回 unsupported 错误。
func applyWindowsFirewall(_ []proto.FirewallRule) error {
	return ErrWindowsOpsUnsupported
}
