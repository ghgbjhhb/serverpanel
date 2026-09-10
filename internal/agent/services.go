package agent

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// watchedServices units probed each sample (linux only, best-effort).
var watchedServices = []string{
	"server-panel-agent", "server-panel-master",
	"realm", "frps", "frpc", "docker", "nginx", "sshd", "xray",
}

// ServiceStatus returns active/inactive/unknown per unit.
func ServiceStatus() map[string]string {
	if runtime.GOOS != "linux" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out := make(map[string]string, len(watchedServices))
	for _, s := range watchedServices {
		st := "unknown"
		if b, err := exec.CommandContext(ctx, "systemctl", "is-active", s).Output(); err == nil {
			st = strings.TrimSpace(string(b))
		} else if ctx.Err() != nil {
			break
		}
		out[s] = st
	}
	return out
}
