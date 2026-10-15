package master

import (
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
		a.DB.Where("created_at < ?", now.Add(-a.Cfg.MetricKeep)).Delete(&ServerMetric{})
	}
	if a.Cfg.AuditKeep > 0 {
		a.DB.Where("created_at < ?", now.Add(-a.Cfg.AuditKeep)).Delete(&AuditLog{})
	}
	// 清理 7 天前的三网探针采样（最长仅支持 7 天视图），防止数据无限膨胀拖慢查询
	a.DB.Where("sampled_at < ?", now.Add(-7*24*time.Hour)).Delete(&NetworkProbeSample{})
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

	// 运维指令下发故障同步：如果机器最后一次下发状态为 fail/error，触发告警闭环
	var failedServers []Server
	a.DB.Select("id", "last_apply").Where("last_apply LIKE ? OR last_apply LIKE ?", "fail%", "error%").Find(&failedServers)
	for _, s := range failedServers {
		sub := "general"
		low := strings.ToLower(s.LastApply)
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
}
