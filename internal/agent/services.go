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

// watchMu 保护用户自定义清单（Master 经 CmdApplyServices 下发，0.4.0+）。
// 空清单 = 使用内置默认；修改后立即强制重探。
var watchMu sync.RWMutex

// SetWatchlist 规范化并替换服务监控清单（去重、截断 32、剔除空项）。
func SetWatchlist(services []string) {
	seen := map[string]bool{}
	out := make([]string, 0, len(services))
	for _, s := range services {
		s = strings.TrimSpace(s)
		if s == "" || len(s) > 128 || seen[s] || !logsNameAllow.MatchString(s) {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if len(out) >= 32 {
			break
		}
	}
	if len(out) == 0 {
		out = defaultWatchlist()
	}
	watchMu.Lock()
	watchedServices = out
	watchMu.Unlock()
	svcMu.Lock()
	svcAt = time.Time{} // 强制下次采样重探
	svcMu.Unlock()
}

// defaultWatchlist 返回内置默认清单的拷贝。
func defaultWatchlist() []string {
	return append([]string(nil), []string{
		"server-panel-agent", "realm", "frpc", "docker", "nginx", "sshd",
	}...)
}

func currentWatchlist() []string {
	watchMu.RLock()
	defer watchMu.RUnlock()
	return watchedServices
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
	list := currentWatchlist()
	out := make(map[string]string, len(list))
	for _, s := range list {
		out[s] = "unknown"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	args := append([]string{"is-active"}, list...)
	b, _ := exec.CommandContext(ctx, "systemctl", args...).Output()
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i, s := range list {
		if i >= len(lines) || lines[i] == "" {
			break
		}
		out[s] = strings.TrimSpace(lines[i])
	}
	return out
}
