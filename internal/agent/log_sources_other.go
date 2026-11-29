//go:build !windows

package agent

import "errors"

// resolveWevtutilPath 在非 Windows 平台不可用（事件通道发现仅 Windows 支持）。
func resolveWevtutilPath() (string, error) {
	return "", errors.New("Windows event channels are unavailable on this platform")
}
