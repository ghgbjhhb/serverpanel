package master

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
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

func (a *App) evalMetricsAlerts(serverID string, m proto.MetricsPayload) {
	cfg := a.loadSettings()
	a.resolveAlert(serverID, "offline")

	mem := 0.0
	if m.MemTotal > 0 {
		mem = float64(m.MemUsed) / float64(m.MemTotal) * 100
	}
	disk := proto.DiskUsage(m.Disks, false)

	a.threshold("cpu", serverID, m.CPUUsage, cfg.CPUWarn, "CPU %.0f%% ≥ %.0f%%")
	a.threshold("mem", serverID, mem, cfg.MemWarn, "内存 %.0f%% ≥ %.0f%%")
	a.threshold("disk", serverID, disk, cfg.DiskWarn, "磁盘 %.0f%% ≥ %.0f%%")
}

func (a *App) threshold(kind, serverID string, value, warn float64, msgFmt string) {
	if warn <= 0 {
		return
	}
	if value >= warn {
		a.fireAlert(serverID, kind, fmt.Sprintf(msgFmt, value, warn), value)
		return
	}
	if value < warn-5 {
		a.resolveAlert(serverID, kind)
	}
}

func (a *App) fireAlert(serverID, kind, msg string, value float64) {
	if serverID == "" {
		return
	}
	var ev AlertEvent
	if err := a.DB.Where("server_id = ? AND kind = ? AND status IN ?", serverID, kind, []string{"firing", "acked"}).First(&ev).Error; err == nil {
		return
	}
	ev = AlertEvent{ServerID: serverID, Kind: kind, Message: msg, Value: value, Status: "firing", CreatedAt: time.Now()}
	if err := a.DB.Create(&ev).Error; err == nil {
		go a.webhook(ev)
	}
}

func (a *App) resolveAlert(serverID, kind string) {
	var events []AlertEvent
	if a.DB.Where("server_id = ? AND kind = ? AND status IN ?", serverID, kind, []string{"firing", "acked"}).Find(&events).Error != nil {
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
