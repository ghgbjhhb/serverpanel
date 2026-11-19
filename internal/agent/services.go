package agent

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// watchedServices 用户自定义清单（Master 经 CmdApplyServices 下发）。
// 默认不主动探测任何第三方服务，仅当 Master 下发清单后才按需探测，避免产生假告警。
var watchedServices []string

var watchMu sync.RWMutex

// SetWatchlist 规范化并替换服务监控清单（去重、截断 32、剔除空项）。
// 空清单即清空服务探测（不回退为内置服务，避免产生假告警）。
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
	watchMu.Lock()
	watchedServices = out
	watchMu.Unlock()
	svcMu.Lock()
	svcAt = time.Time{} // 强制下次采样重探
	svcMu.Unlock()
}

func defaultWatchlist() []string {
	return nil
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
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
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
	if len(list) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(list))
	for _, s := range list {
		out[s] = "unknown"
	}
	if runtime.GOOS == "windows" {
		results, err := QueryWindowsServices(list)
		if err == nil {
			for _, name := range list {
				if result, ok := results[name]; ok && result.Error == "" {
					out[name] = result.Status
				}
			}
		}
		return out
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
