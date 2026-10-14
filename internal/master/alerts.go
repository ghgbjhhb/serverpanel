package master

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

// sscanfInt 简单十进制解析（alert 分页用，避免引入多余依赖）。
func sscanfInt(s string, out *int) (int, error) {
	n, err := strconv.Atoi(s)
	if err == nil {
		*out = n
	}
	return n, err
}

// alertStreaks 告警去抖计数：key = serverID|kind。
// 正数 = 连续超限次数（触发用），负数 = 连续恢复次数（解除用）。
// 持久化：bump 标脏，metricsLoop 每 30s 落库，NewApp 启动时加载——
// 重启后去抖窗口不归零，持续超限的指标不会白等 N 个周期才告警。
type alertStreaks struct {
	mu    sync.Mutex
	m     map[string]int
	dirty map[string]bool
}

func (s *alertStreaks) bump(key string, breach bool) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]int{}
	}
	if s.dirty == nil {
		s.dirty = map[string]bool{}
	}
	if breach {
		if s.m[key] > 0 {
			s.m[key]++
		} else {
			s.m[key] = 1
		}
	} else {
		if s.m[key] < 0 {
			s.m[key]--
		} else {
			s.m[key] = -1
		}
	}
	s.dirty[key] = true
	return s.m[key]
}

func (s *alertStreaks) set(key string, n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]int{}
	}
	s.m[key] = n
}

func (s *alertStreaks) dirtySnapshot() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.dirty) == 0 {
		return nil
	}
	out := make(map[string]int, len(s.dirty))
	for k := range s.dirty {
		out[k] = s.m[k]
	}
	s.dirty = map[string]bool{}
	return out
}

func (s *alertStreaks) load() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]int, len(s.m))
	for k, v := range s.m {
		out[k] = v
	}
	return out
}

// loadStreaks 启动时从 DB 恢复去抖计数（NewApp 调用一次）。
func (a *App) loadStreaks() {
	var rows []AlertStreak
	if err := a.DB.Find(&rows).Error; err != nil {
		return
	}
	for _, r := range rows {
		a.alertStreaks.set(r.Key, r.N)
	}
}

// flushStreaks 把脏计数落库（metricsLoop 每 30s 调用；失败只记日志）。
func (a *App) flushStreaks() {
	for k, v := range a.alertStreaks.dirtySnapshot() {
		if err := a.DB.Save(&AlertStreak{Key: k, N: v}).Error; err != nil {
			logHub("streak persist fail: " + err.Error())
			return
		}
	}
}

func (a *App) evalMetricsAlerts(serverID string, m proto.MetricsPayload) {
	cfg := a.loadSettings()
	a.resolveAlert(serverID, "offline")

	mem := 0.0
	if m.MemTotal > 0 {
		mem = float64(m.MemUsed) / float64(m.MemTotal) * 100
	}
	disk := proto.DiskUsage(m.Disks, false)

	n := cfg.AlertStreak
	a.threshold("cpu", serverID, m.CPUUsage, cfg.CPUWarn, "CPU %.0f%% ≥ %.0f%%", n)
	a.threshold("mem", serverID, mem, cfg.MemWarn, "内存 %.0f%% ≥ %.0f%%", n)
	a.threshold("disk", serverID, disk, cfg.DiskWarn, "磁盘 %.0f%% ≥ %.0f%%", n)
	a.certThreshold(serverID, m.CertExpiry, cfg.CertWarnDays)
	a.serviceThresholds(serverID, m.ServiceStatus, n)
}

// serviceThresholds 清单内 systemd 服务停止/失败告警（去抖同全局阈值）。
// unknown 视为未上报不判定；仅 active 触发恢复。
func (a *App) serviceThresholds(serverID string, services map[string]string, n int) {
	if len(services) == 0 {
		return
	}
	for name, state := range services {
		if state == "unknown" {
			continue
		}
		key := serverID + "|service|" + name
		if state == "inactive" || state == "failed" {
			if a.alertStreaks.bump(key, true) >= n {
				a.fireAlertSub(serverID, "service", name, "服务 "+name+" 状态 "+state, 0)
			}
			continue
		}
		if a.alertStreaks.bump(key, false) <= -n {
			a.resolveAlertSub(serverID, "service", name)
		}
	}
	// 自愈路径：不再上报的服务（清单移除/改名）自动恢复其告警，
	// 否则移除监控项后告警会永远挂着。
	var firing []AlertEvent
	if a.DB.Where("server_id = ? AND kind = ? AND status = ?", serverID, "service", "firing").Find(&firing).Error != nil {
		return
	}
	for _, ev := range firing {
		if _, ok := services[ev.Sub]; !ok {
			now := time.Now()
			res := a.DB.Model(&AlertEvent{}).Where("id = ? AND status = ?", ev.ID, "firing").Updates(map[string]any{"status": "resolved", "resolved_at": now})
			if res.Error == nil && res.RowsAffected > 0 {
				a.alertStreaks.set(serverID+"|service|"+ev.Sub, 0)
			}
		}
	}
}

// threshold 带去抖：连续 n 次超限才 fire，连续 n 次低于阈值-5% 才 resolve，
// 防单点抖动/瞬时毛刺刷告警（历史痛点：远端机器闪断 2 天刷了 33 条）。
func (a *App) threshold(kind, serverID string, value, warn float64, msgFmt string, n int) {
	if warn <= 0 {
		return
	}
	key := serverID + "|" + kind
	if value >= warn {
		if a.alertStreaks.bump(key, true) >= n {
			a.fireAlert(serverID, kind, fmt.Sprintf(msgFmt, value, warn), value)
		}
		return
	}
	if value < warn-5 {
		if a.alertStreaks.bump(key, false) <= -n {
			a.resolveAlert(serverID, kind)
		}
	}
}

// certThreshold 站点证书到期：取剩余天数最少的域名判定，全部健康才解除。
// expiry nil 表示 Agent 未上报（旧版本），不动告警状态。
func (a *App) certThreshold(serverID string, expiry map[string]int, warnDays int) {
	if expiry == nil || warnDays <= 0 {
		return
	}
	worst, worstDomain := -1, ""
	for d, days := range expiry {
		if days < 0 {
			continue // -1 是探测失败：未知不算健康，也不应把别的域名拉到底
		}
		if worstDomain == "" || days < worst {
			worst, worstDomain = days, d
		}
	}
	if worstDomain == "" {
		return
	}
	if worst >= 0 && worst <= warnDays {
		a.fireAlert(serverID, "cert", "站点证书 "+worstDomain+" 剩余 "+strconv.Itoa(worst)+" 天到期", float64(worst))
		return
	}
	a.resolveAlert(serverID, "cert")
}

func (a *App) fireAlert(serverID, kind, msg string, value float64) {
	a.fireAlertSub(serverID, kind, "", msg, value)
}

// fireAlertSub 带 sub 维度（服务告警=服务名）：同类多实例各自独立去重。
func (a *App) fireAlertSub(serverID, kind, sub, msg string, value float64) {
	if serverID == "" {
		return
	}
	// 维护静默窗口内不触发新告警（恢复判定不受影响）；
	// 静默是"已知要做运维"的显式动作，避免重启/换线期间被轰炸。
	if cfg := a.loadSettings(); cfg.MuteUntil != nil && time.Now().Before(*cfg.MuteUntil) {
		return
	}
	var ev AlertEvent
	if err := a.DB.Where("server_id = ? AND kind = ? AND sub = ? AND status IN ?", serverID, kind, sub, []string{"firing", "acked"}).First(&ev).Error; err == nil {
		return
	}
	ev = AlertEvent{ServerID: serverID, Kind: kind, Sub: sub, Message: msg, Value: value, Status: "firing", CreatedAt: time.Now()}
	if err := a.DB.Create(&ev).Error; err == nil {
		go a.webhook(ev)
	}
}

func (a *App) resolveAlert(serverID, kind string) {
	a.resolveAlertSub(serverID, kind, "")
}

func (a *App) resolveAlertSub(serverID, kind, sub string) {
	var events []AlertEvent
	if a.DB.Where("server_id = ? AND kind = ? AND sub = ? AND status IN ?", serverID, kind, sub, []string{"firing", "acked"}).Find(&events).Error != nil {
		return
	}
	for _, original := range events {
		now := time.Now()
		res := a.DB.Model(&AlertEvent{}).Where("id = ? AND status IN ?", original.ID, []string{"firing", "acked"}).Updates(map[string]any{"status": "resolved", "resolved_at": now})
		if res.Error != nil || res.RowsAffected == 0 {
			continue
		}
		// Send a value copy only after the conditional transition succeeds.
		recovered := original
		recovered.Status, recovered.ResolvedAt = "resolved", &now
		go a.webhook(recovered)
	}
}

func (a *App) webhook(ev AlertEvent) {
	cfg, err := a.maintenanceConfig()
	if err != nil {
		return
	} // Fail closed, including legacy WebhookURL.
	stamp := ev.CreatedAt
	if ev.Status == "resolved" && ev.ResolvedAt != nil {
		stamp = *ev.ResolvedAt
	}
	body, _ := json.Marshal(map[string]any{
		"event_id": ev.ID, "server_id": ev.ServerID, "kind": ev.Kind, "message": ev.Message, "value": ev.Value,
		"status": ev.Status, "created_at": ev.CreatedAt, "resolved_at": ev.ResolvedAt, "ts": stamp.Unix(),
	})
	if cfg.WebhookEnabled && cfg.WebhookURL != "" {
		a.sendMaintenanceNotification(ev, "webhook", cfg.WebhookURL, body)
	}
	if cfg.TelegramEnabled && cfg.TelegramToken != "" && cfg.TelegramChatID != "" {
		text := fmt.Sprintf("[%s] %s / %s\n%s\n%s", ev.Status, ev.ServerID, ev.Kind, ev.Message, stamp.Format(time.RFC3339))
		payload, _ := json.Marshal(map[string]any{"chat_id": cfg.TelegramChatID, "text": text})
		a.sendMaintenanceNotification(ev, "telegram", "https://api.telegram.org/bot"+cfg.TelegramToken+"/sendMessage", payload)
	}
}

func (a *App) sendMaintenanceNotification(ev AlertEvent, channel, target string, body []byte) {
	success := false
	for i := 0; i < 3; i++ {
		current, err := a.maintenanceConfig()
		if err != nil || (channel == "webhook" && (!current.WebhookEnabled || current.WebhookURL != target)) || (channel == "telegram" && (!current.TelegramEnabled || "https://api.telegram.org/bot"+current.TelegramToken+"/sendMessage" != target)) {
			return
		}
		if postWebhook(target, body) {
			success = true
			break
		}
		if i < 2 {
			time.Sleep(time.Duration(1<<i) * time.Second)
		}
	}
	// Store only IDs/channel/outcome. Never URLs, response bodies or network errors (tokens).
	a.DB.Create(&MaintenanceNotification{EventID: ev.ID, Channel: channel, EventStatus: ev.Status, Success: success, CreatedAt: time.Now()})
}

func postWebhook(url string, body []byte) bool {
	cli := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cli.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func (a *App) handleListAlerts(c *gin.Context) {
	st := c.Query("status")
	page, size := alertPage(c)
	q := a.DB.Order("id desc").Limit(size).Offset((page - 1) * size)
	switch st {
	case "all":
	case "":
		q = q.Where("status = ?", "firing")
	default:
		q = q.Where("status = ?", st)
	}
	if sid := c.Query("server_id"); sid != "" {
		q = q.Where("server_id = ?", sid)
	}
	var rows []AlertEvent
	q.Find(&rows)
	var n int64
	a.DB.Model(&AlertEvent{}).Where("status = ?", "firing").Count(&n)
	var total int64
	countQ := a.DB.Model(&AlertEvent{})
	switch st {
	case "all":
	case "":
		countQ = countQ.Where("status = ?", "firing")
	default:
		countQ = countQ.Where("status = ?", st)
	}
	if sid := c.Query("server_id"); sid != "" {
		countQ = countQ.Where("server_id = ?", sid)
	}
	countQ.Count(&total)
	c.JSON(200, gin.H{"items": rows, "firing": n, "page": page, "size": size, "total": total})
}

// alertPage 分页参数：默认 1/100，上限 500。
func alertPage(c *gin.Context) (page, size int) {
	page, size = 1, 100
	if p := c.Query("page"); p != "" {
		var n int
		if _, err := sscanfInt(p, &n); err == nil && n > 0 && n <= 10000 {
			page = n
		}
	}
	if s := c.Query("size"); s != "" {
		var n int
		if _, err := sscanfInt(s, &n); err == nil && n > 0 && n <= 500 {
			size = n
		}
	}
	return page, size
}

func (a *App) handleAckAlert(c *gin.Context) {
	res := a.DB.Model(&AlertEvent{}).Where("id = ? AND status = ?", c.Param("id"), "firing").Update("status", "acked")
	if res.Error != nil {
		c.JSON(500, gin.H{"error": "ack failed"})
		return
	}
	if res.RowsAffected == 0 {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}
