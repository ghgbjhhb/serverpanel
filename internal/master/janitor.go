package master

import "time"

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
