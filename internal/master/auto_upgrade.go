package master

import (
	"log"
	"math/rand"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

// Agent 自动升级（0.6.0+）：手动升级口（POST /servers/:id/upgrade）保留，
// Master 在 Agent register 时比对版本，旧版本自动推一次升级包。
// 触发时机选 register 而非 heartbeat：master 重启会断开全部 Agent 长连，
// 它们退避重连即 register，一次重启即全量覆盖，无需常驻轮询。
// 失败回退：升级失败的 Agent 不退出、保持旧版本在线；节流器保证每台最多 1 小时推一次，
// 避免坏包/坏环境下每次重连都全量下载。

// autoUpgradeInterval 同一台机器两次自动推送的最小间隔。
const autoUpgradeInterval = time.Hour

// upgradeThrottler 每 server 节流（锁粒度小，可单测）。
type upgradeThrottler struct {
	mu       sync.Mutex
	interval time.Duration
	last     map[string]time.Time
}

func newUpgradeThrottler(d time.Duration) *upgradeThrottler {
	return &upgradeThrottler{interval: d, last: map[string]time.Time{}}
}

// allow 首次或距上次超间隔才放行并记时间。
func (t *upgradeThrottler) allow(serverID string) bool {
	now := time.Now()
	t.mu.Lock()
	defer t.mu.Unlock()
	if last, ok := t.last[serverID]; ok && now.Sub(last) < t.interval {
		return false
	}
	t.last[serverID] = now
	return true
}

// agentArchName 上报 arch → 分发文件名后缀（与手动升级口同一映射）。
func agentArchName(arch string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "", "x86_64", "amd64":
		return "amd64", true
	case "aarch64", "arm64":
		return "arm64", true
	}
	return "", false
}

// versionOlderThan agent 是否低于 master（semver 三段，不足补 0；
// 任一无法解析则保守返回 false，不推）。
func versionOlderThan(agentVer, masterVer string) bool {
	parse := func(s string) (int, int, int, bool) {
		// Agent reports plain numeric versions. Reject suffixes, leading
		// signs, extra components and overflow instead of partially accepting
		// a malformed registration and inadvertently scheduling an upgrade.
		parts := strings.Split(strings.TrimSpace(s), ".")
		if len(parts) != 2 && len(parts) != 3 {
			return 0, 0, 0, false
		}
		values := [3]int{}
		for i, part := range parts {
			if len(part) == 0 || len(part) > 9 {
				return 0, 0, 0, false
			}
			for _, c := range part {
				if c < '0' || c > '9' {
					return 0, 0, 0, false
				}
			}
			value, err := strconv.Atoi(part)
			if err != nil {
				return 0, 0, 0, false
			}
			values[i] = value
		}
		return values[0], values[1], values[2], true
	}
	amaj, amin, apat, ok1 := parse(agentVer)
	mmaj, mmin, mpat, ok2 := parse(masterVer)
	if !ok1 || !ok2 {
		return false
	}
	if amaj != mmaj {
		return amaj < mmaj
	}
	if amin != mmin {
		return amin < mmin
	}
	return apat < mpat
}

// upgradeTarget 组装某 arch 的下载 URL + sha256；包不存在返回 false（静默跳过）。
func upgradeTarget(base, arch string) (url, sum string, ok bool) {
	name, ok := agentArchName(arch)
	if !ok {
		return "", "", false
	}
	name = "agent-linux-" + name
	sum = binaryHash(name)
	if sum == "" {
		return "", "", false
	}
	return base + "/dl/" + name, sum, true
}

// maybeAutoUpgrade register 时的自动升级判决与推送（读循环内调用，推送走异步）。
// 只要 Linux：可靠升级要求 Linux+root+systemd，非 Linux 推了也 fail，白白记审计。
func (a *App) maybeAutoUpgrade(c *gin.Context, serverID string, rp proto.RegisterPayload) {
	if !a.Cfg.AutoUpgrade {
		return
	}
	if !versionOlderThan(rp.AgentVer, proto.AgentVersion) {
		return
	}
	if !strings.EqualFold(strings.TrimSpace(rp.HostInfo.OS), "linux") && !strings.Contains(strings.ToLower(rp.HostInfo.OS), "linux") {
		return
	}
	url, sum, ok := upgradeTarget(publicBase(c), rp.HostInfo.Arch)
	if !ok {
		log.Printf("auto-upgrade %s: no binary for arch %q, skip", serverID, rp.HostInfo.Arch)
		return
	}
	// A missing release artifact must not consume a one-hour throttle slot.
	if !a.upgradeThrottle.allow(serverID) {
		return
	}
	from := rp.AgentVer
	go func() {
		// 主重启会让全部 Agent 在数秒内重连，若各自立刻收包就会形成
		// 下载风暴 + 同步重启波。开 0-10 分钟抖动把推送错开（节流器
		// 已保证每机 1h 一次，不会重复触发）。
		time.Sleep(time.Duration(rand.Int63n(int64(10 * time.Minute))))
		err := a.Hub.SendPOSIX(serverID, proto.CmdUpgrade, map[string]any{"url": url, "sha256": sum})
		status := "ok"
		if err != nil {
			status = "fail: " + err.Error()
		}
		log.Printf("auto-upgrade %s: %s -> %s %s", serverID, from, proto.AgentVersion, status)
		a.DB.Create(&AuditLog{ServerID: serverID,
			Action: "auto upgrade push", Target: "/dl/" + url[strings.LastIndex(url, "/")+1:],
			IP: "", Status: map[bool]string{true: "ok", false: "fail"}[err == nil],
			Detail:    "agent " + from + " -> " + proto.AgentVersion,
			CreatedAt: time.Now()})
	}()
}

// JanitorAutoUpgrade 巡检时对在线但版本过旧的 Agent 触发自动升级检查（长连接不重连也能自动覆盖）
func (a *App) JanitorAutoUpgrade() {
	if !a.Cfg.AutoUpgrade {
		return
	}
	base := a.Cfg.PublicBase
	if base == "" {
		return
	}
	var online []Server
	if err := a.DB.Where("status = ?", "online").Find(&online).Error; err != nil {
		return
	}
	for _, s := range online {
		if !versionOlderThan(s.AgentVersion, proto.AgentVersion) {
			// 当前版本已与 Master 目标版本一致：自愈消除历史残留的下发升级告警
			a.resolveAlertSub(s.ID, "apply", "upgrade")
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(s.OS), "linux") && !strings.Contains(strings.ToLower(s.OS), "linux") {
			continue
		}
		url, sum, ok := upgradeTarget(base, s.Arch)
		if !ok {
			continue
		}
		// Only rate-limit actual upgrade attempts, never missing binaries.
		if !a.upgradeThrottle.allow(s.ID) {
			continue
		}
		sid := s.ID
		fromVer := s.AgentVersion
		go func(targetSid, from, targetUrl, targetSum string) {
			time.Sleep(time.Duration(rand.Int63n(int64(5 * time.Minute))))
			err := a.Hub.SendPOSIX(targetSid, proto.CmdUpgrade, map[string]any{"url": targetUrl, "sha256": targetSum})
			status := "ok"
			if err != nil {
				status = "fail: " + err.Error()
			}
			log.Printf("auto-upgrade(janitor) %s: %s -> %s %s", targetSid, from, proto.AgentVersion, status)
			a.DB.Create(&AuditLog{ServerID: targetSid,
				Action: "auto upgrade push", Target: "/dl/" + targetUrl[strings.LastIndex(targetUrl, "/")+1:],
				IP: "", Status: map[bool]string{true: "ok", false: "fail"}[err == nil],
				Detail:    "agent " + from + " -> " + proto.AgentVersion,
				CreatedAt: time.Now()})
		}(sid, fromVer, url, sum)
	}
}
