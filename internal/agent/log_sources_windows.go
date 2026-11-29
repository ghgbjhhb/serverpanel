//go:build windows

package agent

// resolveWevtutilPath 在 Windows 上定位系统目录下的 wevtutil.exe。
func resolveWevtutilPath() (string, error) {
	return windowsSystemExecutable("wevtutil.exe")
}
