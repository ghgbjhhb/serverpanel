package agent

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

var watchedServices = []string{
	"server-panel-agent", "server-panel-master",
	"realm", "frps", "frpc", "docker", "nginx", "sshd", "xray",
}

var (
	svcMu    sync.Mutex
	svcAt    time.Time
	svcCache map[string]string
)

const svcTTL = 60 * time.Second

// ServiceStatus returns active/inactive/unknown per unit (cached).
// 返回拷贝：调用方改 map 不会污染缓存。
func ServiceStatus() map[string]string {
	if runtime.GOOS != "linux" {
		return nil
	}
	svcMu.Lock()
	if svcCache != nil && time.Since(svcAt) < svcTTL {
		out := make(map[string]string, len(svcCache))
		for k, v := range svcCache {
			out[k] = v
		}
		svcMu.Unlock()
		return out
	}
	svcMu.Unlock()

	probed := probeServices()

	svcMu.Lock()
	svcCache, svcAt = probed, time.Now()
	out := make(map[string]string, len(probed))
	for k, v := range probed {
		out[k] = v
	}
	svcMu.Unlock()
	return out
}

func probeServices() map[string]string {
	out := make(map[string]string, len(watchedServices))
	for _, s := range watchedServices {
		out[s] = "unknown"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	args := append([]string{"is-active"}, watchedServices...)
	b, _ := exec.CommandContext(ctx, "systemctl", args...).Output()
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i, s := range watchedServices {
		if i >= len(lines) || lines[i] == "" {
			break
		}
		out[s] = strings.TrimSpace(lines[i])
	}
	return out
}
