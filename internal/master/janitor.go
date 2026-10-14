package master

import (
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
		a.DB.Where("created_at < ?", now.Add(-a.Cfg.MetricKeep)).Delete(&ServerMetric{})
	}
	if a.Cfg.AuditKeep > 0 {
		a.DB.Where("created_at < ?", now.Add(-a.Cfg.AuditKeep)).Delete(&AuditLog{})
	}
	// 已恢复告警保留 90 天供回溯，firing/acked 永不清理。
	a.DB.Where("status = ? AND resolved_at < ?", "resolved", now.Add(-90*24*time.Hour)).Delete(&AlertEvent{})
	// share 临时链接：过期/撤销 30 天后清行（活跃期内即使过期也保留供审计回溯）。
	a.janitorShareLinks()
	// Agent 自动升级巡检：在线但旧版本的 Linux Agent 自动推升级包
	a.JanitorAutoUpgrade()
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
			a.DB.Delete(&AlertStreak{}, "key = ?", st.Key)
		}
	}
	var online []Server
	a.DB.Select("id", "last_heartbeat").Where("status = ?", "online").Find(&online)
	cutoff := a.Cfg.OfflineAfter
	if cutoff <= 0 {
		cutoff = 60 * time.Second
	}
	for i := range online {
		if _, ok := a.Hub.Get(online[i].ID); ok {
			continue
		}
		if hb := online[i].LastHeartbeat; hb != nil && now.Sub(*hb) < cutoff {
			continue
		}
		a.DB.Model(&Server{}).Where("id = ? AND status = ?", online[i].ID, "online").Update("status", "offline")
		a.fireAlert(online[i].ID, "offline", "Agent 离线", 0)
	}
}
