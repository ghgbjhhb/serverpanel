package master

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// StartJanitor prunes metrics/audit and repairs stuck online flags.
// Call from process main; tests invoke janitorOnce directly.
func (a *App) StartJanitor() {
	go func() {
		a.janitorOnce()
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for range t.C {
			a.janitorOnce()
		}
	}()
}

func (a *App) janitorOnce() {
	now := time.Now()
	if rt, ok := maintenanceApps.Load(a); ok {
		a.CheckMaintenance(rt.(maintenanceRuntime).certPath)
	}
	if a.Cfg.MetricKeep > 0 {
		if err := a.pruneMetricHistory(now.Add(-a.Cfg.MetricKeep)); err != nil {
			logHub("metric retention: " + err.Error())
		}
	}
	if a.Cfg.AuditKeep > 0 {
		if err := retrySQLiteWrite(func() error {
			return a.DB.Where("created_at < ?", now.Add(-a.Cfg.AuditKeep)).Delete(&AuditLog{}).Error
		}); err != nil {
			logHub("janitor audit retention: " + err.Error())
		}
	}
	// 降采样 24 小时 ~ 7 天的历史探针数据：10 分钟仅保留 1 条代表采样点，97% 冗余秒级数据瘦身
	cut24h := now.Add(-24 * time.Hour)
	cut7d := now.Add(-7 * 24 * time.Hour)
	if err := retrySQLiteWrite(func() error {
		return a.metricsDB().Exec(`
			DELETE FROM network_probe_samples
			WHERE sampled_at < ? AND sampled_at >= ?
			  AND id NOT IN (
			    SELECT MIN(id)
			    FROM network_probe_samples
			    WHERE sampled_at < ? AND sampled_at >= ?
			    GROUP BY server_id, carrier, CAST(strftime('%s', sampled_at) AS INTEGER) / 600
			  )
		`, cut24h, cut7d, cut24h, cut7d).Error
	}); err != nil {
		logHub("janitor probe downsampling: " + err.Error())
	}
	// 清理 7 天前的三网探针采样（最长仅支持 7 天视图），防止数据无限膨胀拖慢查询
	if err := retrySQLiteWrite(func() error {
		return a.metricsDB().Where("sampled_at < ?", cut7d).Delete(&NetworkProbeSample{}).Error
	}); err != nil {
		logHub("janitor probe retention: " + err.Error())
	}
	// 独立时序库开启 auto_vacuum(INCREMENTAL) 后，每周期温和回收空页，防止长跑膨胀。
	if a.MetricsDB != nil && a.MetricsDB != a.DB {
		if err := a.metricsDB().Exec("PRAGMA incremental_vacuum(2000)").Error; err != nil {
			logHub("janitor metrics incremental_vacuum: " + err.Error())
		}
	}
	// 已恢复告警保留 90 天供回溯，firing/acked 永不清理。
	if err := retrySQLiteWrite(func() error {
		return a.DB.Where("status = ? AND resolved_at < ?", "resolved", now.Add(-90*24*time.Hour)).Delete(&AlertEvent{}).Error
	}); err != nil {
		logHub("janitor alert retention: " + err.Error())
	}
	// share 临时链接：过期/撤销 30 天后清行（活跃期内即使过期也保留供审计回溯）。
	a.janitorShareLinks()
	// MCP 传输状态回收：内存 map 已结束条目 + 磁盘断点记录。
	a.janitorMCPTransfers()
	a.pruneTaskIndex(now)
	// Agent 自动升级巡检：在线但旧版本的 Linux Agent 自动推升级包
	a.JanitorAutoUpgrade()
	// 流量限额巡检：月流量达到预警百分比或超额自动触发通道通知
	a.CheckTrafficLimits()
	a.CheckAssetRenewals(now)
	// 去抖计数：已删服务器的键不再有恢复机会，直接清掉（master 键保留）。
	var ids []string
	a.DB.Model(&Server{}).Pluck("id", &ids)
	live := map[string]bool{"master": true}
	for _, id := range ids {
		live[id] = true
	}
	var streaks []AlertStreak
	a.DB.Find(&streaks)
	for _, st := range streaks {
		sid := st.Key
		if i := strings.LastIndex(sid, "|"); i > 0 {
			sid = sid[:i]
		}
		if !live[sid] {
			if err := retrySQLiteWrite(func() error {
				return a.DB.Delete(&AlertStreak{}, "key = ?", st.Key).Error
			}); err != nil {
				logHub("janitor alert streak cleanup: " + err.Error())
			}
		}
	}
	var online []Server
	a.DB.Select("id", "last_heartbeat").Where("status = ?", "online").Find(&online)
	cutoff := a.Cfg.OfflineAfter
	if cutoff <= 0 {
		cutoff = 60 * time.Second
	}
	var newlyOffline []string
	for i := range online {
		if _, ok := a.Hub.Get(online[i].ID); ok {
			continue
		}
		if hb := online[i].LastHeartbeat; hb != nil && now.Sub(*hb) < cutoff {
			continue
		}
		newlyOffline = append(newlyOffline, online[i].ID)
	}

	if len(newlyOffline) >= 3 {
		// 告警雪崩抑制：单周期 ≥3 台机器同时失联，聚合为 1 条集群告警，阻止多渠道消息风暴轰炸
		for _, sid := range newlyOffline {
			if err := retrySQLiteWrite(func() error {
				return a.DB.Model(&Server{}).Where("id = ? AND status = ?", sid, "online").Update("status", "offline").Error
			}); err != nil {
				logHub("janitor offline status update: " + err.Error())
			}
			ev := AlertEvent{ServerID: sid, Kind: "offline", Message: "Agent 离线 (雪崩合并抑制推送)", Status: "firing", CreatedAt: now}
			if err := retrySQLiteWrite(func() error { return a.DB.Create(&ev).Error }); err != nil {
				logHub("janitor avalanche offline alert create: " + err.Error())
			}
		}
		clusterMsg := fmt.Sprintf("检测到 %d 台服务器同时离线: %s，疑似机房中断或主控网络波动", len(newlyOffline), strings.Join(newlyOffline, ", "))
		// 全局维护静默窗口：与 fireAlertSub 同款 mute_until 判定，静音期内
		// 不触发集群雪崩告警及推送（逐机离线告警也由 fireAlert 自行静默）。
		muted := false
		if cfg := a.loadSettings(); cfg.MuteUntil != nil && time.Now().Before(*cfg.MuteUntil) {
			muted = true
		}
		if !muted {
			clusterEv := AlertEvent{ServerID: "cluster", Kind: "avalanche_offline", Message: clusterMsg, Status: "firing", CreatedAt: now}
			if err := retrySQLiteWrite(func() error { return a.DB.Create(&clusterEv).Error }); err == nil {
				go a.webhook(clusterEv)
			} else {
				logHub("janitor avalanche alert create: " + err.Error())
			}
		}
	} else if len(newlyOffline) > 0 {
		for _, sid := range newlyOffline {
			if err := retrySQLiteWrite(func() error {
				return a.DB.Model(&Server{}).Where("id = ? AND status = ?", sid, "online").Update("status", "offline").Error
			}); err != nil {
				logHub("janitor offline status update: " + err.Error())
			}
			a.fireAlert(sid, "offline", "Agent 离线", 0)
		}
	} else {
		// 集群在线状况平稳时，自愈集群雪崩告警
		a.resolveAlert("cluster", "avalanche_offline")
	}

	// 运维指令下发故障同步：旧行按 last_apply 前缀判定；新行按
	// last_apply_by_kind 逐模块判定，避免单列被后到的 ok 回执覆盖后
	// 漏报，也避免 last_apply 残留的 fail 文本对已恢复模块误报。
	var failedServers []Server
	a.DB.Select("id", "last_apply").Where(`(last_apply LIKE ? OR last_apply LIKE ?)
		AND (last_apply_by_kind IS NULL OR last_apply_by_kind = '')`, "fail%", "error%").Find(&failedServers)
	for _, s := range failedServers {
		low := strings.ToLower(s.LastApply)
		if strings.Contains(low, "already running requested binary") {
			continue
		}
		sub := "general"
		if strings.Contains(low, "upgrade") {
			sub = "upgrade"
		} else if strings.Contains(low, "firewall") {
			sub = "firewall"
		} else if strings.Contains(low, "realm") {
			sub = "realm"
		} else if strings.Contains(low, "frp") {
			sub = "frp"
		}
		alertMsg := fmt.Sprintf("下发失败(%s): %s", sub, s.LastApply)
		if len(alertMsg) > 250 {
			alertMsg = alertMsg[:250]
		}
		a.fireAlertSub(s.ID, "apply", sub, alertMsg, 0)
	}
	var byKindServers []Server
	a.DB.Select("id", "last_apply_by_kind").Where("last_apply_by_kind IS NOT NULL AND last_apply_by_kind != ''").Find(&byKindServers)
	for _, s := range byKindServers {
		var records map[string]ApplyRecord
		if json.Unmarshal([]byte(s.LastApplyByKindJSON), &records) != nil {
			continue
		}
		for kind, rec := range records {
			if strings.EqualFold(rec.Status, "ok") {
				a.resolveAlertSub(s.ID, "apply", kind)
				continue
			}
			if !strings.EqualFold(rec.Status, "fail") && !strings.EqualFold(rec.Status, "error") {
				continue
			}
			if strings.Contains(strings.ToLower(rec.Message), "already running requested binary") {
				a.resolveAlertSub(s.ID, "apply", kind)
				continue
			}
			alertMsg := fmt.Sprintf("下发失败(%s): %s", kind, rec.Message)
			if len(alertMsg) > 250 {
				alertMsg = alertMsg[:250]
			}
			a.fireAlertSub(s.ID, "apply", kind, alertMsg, 0)
		}
	}
}
