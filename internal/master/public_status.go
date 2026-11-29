package master

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

// GetLatestProbes returns at most three current carrier samples per server.
// An indexed (server_id, carrier, sampled_at) seek avoids decoding thousands of
// 15-minute history rows on every /servers and /public/status refresh.
func (a *App) GetLatestProbes() map[string]map[string]ProbeSummary {
	return a.getLatestProbesSince(time.Now().UTC().Add(-15 * time.Minute))
}

func (a *App) getLatestProbesSince(since time.Time) map[string]map[string]ProbeSummary {
	since = since.UTC()
	var rows []NetworkProbeSample
	// servers 在主库、探针在时序库，不能跨 sqlite 文件 JOIN：先取有效 server ID，
	// 再从 metricsDB 查最新样本，最后按 ID 集合过滤（语义等同旧的 JOIN servers）。
	var serverIDs []string
	if err := a.DB.Model(&Server{}).Pluck("id", &serverIDs).Error; err != nil {
		logHub("latest network probes server query failed")
		return map[string]map[string]ProbeSummary{}
	}
	valid := make(map[string]bool, len(serverIDs))
	for _, id := range serverIDs {
		valid[id] = true
	}
	// Three explicitly supported carriers, 1 indexed lookup each per server.
	// SQLite's existing idx_probe_sid_carrier_at is a covering seek for this
	// correlated subquery; ROW_NUMBER() scans/sorts much more history.
	const query = `
SELECT p.* FROM network_probe_samples AS p
WHERE p.id = (
    SELECT id FROM network_probe_samples
    WHERE server_id = p.server_id AND carrier = p.carrier AND sampled_at >= ?
    ORDER BY sampled_at DESC, id DESC LIMIT 1
)
AND p.carrier IN ('telecom','unicom','mobile')`
	if err := a.metricsDB().Raw(query, since).Scan(&rows).Error; err != nil {
		logHub("latest network probes query failed")
		return map[string]map[string]ProbeSummary{}
	}
	res := make(map[string]map[string]ProbeSummary, len(rows)/3)
	for _, r := range rows {
		if !valid[r.ServerID] {
			continue
		}
		if res[r.ServerID] == nil {
			res[r.ServerID] = make(map[string]ProbeSummary, 3)
		}
		loss := 0.0
		if r.Sent > 0 {
			loss = float64(r.Sent-r.Received) * 100.0 / float64(r.Sent)
		}
		res[r.ServerID][r.Carrier] = ProbeSummary{
			LatencyMS:   math.Round(r.LatencyMS*10) / 10,
			LossPercent: math.Round(loss*10) / 10,
		}
	}
	return res
}

type PublicServerItem struct {
	ID            string                  `json:"id"`
	Name          string                  `json:"name"`
	Group         string                  `json:"group"`
	Region        string                  `json:"region"`
	Flag          string                  `json:"flag"`
	Status        string                  `json:"status"`
	OS            string                  `json:"os"`
	Arch          string                  `json:"arch"`
	CPUUsage      float64                 `json:"cpu_usage"`
	MemUsed       uint64                  `json:"mem_used"`
	MemTotal      uint64                  `json:"mem_total"`
	MemPercent    float64                 `json:"mem_percent"`
	DiskUsage     float64                 `json:"disk_usage"`
	NetRxBps      uint64                  `json:"net_rx_bps"`
	NetTxBps      uint64                  `json:"net_tx_bps"`
	NetTotalRx    uint64                  `json:"net_total_rx"`
	NetTotalTx    uint64                  `json:"net_total_tx"`
	BootTime      uint64                  `json:"boot_time"`
	LastHeartbeat *time.Time              `json:"last_heartbeat"`
	Probes        map[string]ProbeSummary `json:"probes,omitempty"`
}

type PublicClusterStats struct {
	TotalServers     int       `json:"total_servers"`
	OnlineServers    int       `json:"online_servers"`
	OfflineServers   int       `json:"offline_servers"`
	ClusterUptimePct float64   `json:"cluster_uptime_pct"`
	ClusterRxBps     uint64    `json:"cluster_rx_bps"`
	ClusterTxBps     uint64    `json:"cluster_tx_bps"`
	AvgTelecomMs     float64   `json:"avg_telecom_ms"`
	AvgUnicomMs      float64   `json:"avg_unicom_ms"`
	AvgMobileMs      float64   `json:"avg_mobile_ms"`
	HealthStatus     string    `json:"health_status"` // "operational", "degraded", "critical"
	UpdatedAt        time.Time `json:"updated_at"`
}

func detectFlagAndRegion(name, note, group string) (string, string) {
	text := strings.ToLower(name + " " + note + " " + group)
	if strings.Contains(text, "hk") || strings.Contains(text, "香港") || strings.Contains(text, "hongkong") {
		return "🇭🇰", "中国香港"
	}
	if strings.Contains(text, "美") || strings.Contains(text, "us") || strings.Contains(text, "usa") || strings.Contains(text, "cn2") || strings.Contains(text, "joy") {
		return "🇺🇸", "美国"
	}
	if strings.Contains(text, "英") || strings.Contains(text, "uk") || strings.Contains(text, "london") {
		return "🇬🇧", "英国"
	}
	if strings.Contains(text, "新") || strings.Contains(text, "sg") || strings.Contains(text, "singapore") || strings.Contains(text, "新加坡") {
		return "🇸🇬", "新加坡"
	}
	if strings.Contains(text, "日") || strings.Contains(text, "jp") || strings.Contains(text, "japan") || strings.Contains(text, "tokyo") {
		return "🇯🇵", "日本"
	}
	if strings.Contains(text, "韩") || strings.Contains(text, "kr") || strings.Contains(text, "korea") || strings.Contains(text, "seoul") {
		return "🇰🇷", "韩国"
	}
	if strings.Contains(text, "德") || strings.Contains(text, "de") || strings.Contains(text, "germany") || strings.Contains(text, "frankfurt") {
		return "🇩🇪", "德国"
	}
	if strings.Contains(text, "加") || strings.Contains(text, "ca") || strings.Contains(text, "canada") {
		return "🇨🇦", "加拿大"
	}
	if strings.Contains(text, "国内") || strings.Contains(text, "北京") || strings.Contains(text, "上海") || strings.Contains(text, "广州") || strings.Contains(text, "深圳") || strings.Contains(text, "9929") || strings.Contains(text, "929") {
		return "🇨🇳", "中国大陆"
	}
	return "🌐", "全球节点"
}

// handlePublicStatus 提供免登录的集群公共状态大屏数据（脱敏，安全）
func (a *App) handlePublicStatus(c *gin.Context) {
	var servers []Server
	if err := a.DB.Order("created_at desc").Find(&servers).Error; err != nil {
		c.JSON(500, gin.H{"error": "db query failed"})
		return
	}

	probes := a.GetLatestProbes()
	items := make([]PublicServerItem, 0, len(servers))
	onlineCount := 0
	var totalRxBps, totalTxBps uint64
	var sumCT, sumCU, sumCM float64
	var countCT, countCU, countCM int

	for i := range servers {
		a.fillLive(&servers[i], false)
		flag, region := detectFlagAndRegion(servers[i].Name, servers[i].Note, servers[i].Group)
		item := PublicServerItem{
			ID:            servers[i].ID,
			Name:          servers[i].Name,
			Group:         servers[i].Group,
			Region:        region,
			Flag:          flag,
			Status:        servers[i].Status,
			OS:            servers[i].OS,
			Arch:          servers[i].Arch,
			BootTime:      servers[i].BootTime,
			LastHeartbeat: servers[i].LastHeartbeat,
		}

		if servers[i].Status == "online" {
			onlineCount++
			if len(servers[i].LastMetricsView) > 0 {
				var m proto.MetricsPayload
				if err := json.Unmarshal(servers[i].LastMetricsView, &m); err == nil {
					item.CPUUsage = math.Round(m.CPUUsage*10) / 10
					item.MemUsed = m.MemUsed
					item.MemTotal = m.MemTotal
					if m.MemTotal > 0 {
						item.MemPercent = math.Round(float64(m.MemUsed)/float64(m.MemTotal)*1000) / 10
					}
					item.DiskUsage = math.Round(proto.DiskUsage(m.Disks, true)*10) / 10
					item.NetRxBps = m.NetRxBps
					item.NetTxBps = m.NetTxBps
					item.NetTotalRx = m.NetTotalRx
					item.NetTotalTx = m.NetTotalTx
					totalRxBps += m.NetRxBps
					totalTxBps += m.NetTxBps
				}
			}
		}

		if p, ok := probes[servers[i].ID]; ok {
			item.Probes = p
			if ct, has := p["telecom"]; has && ct.LatencyMS > 0 {
				sumCT += ct.LatencyMS
				countCT++
			}
			if cu, has := p["unicom"]; has && cu.LatencyMS > 0 {
				sumCU += cu.LatencyMS
				countCU++
			}
			if cm, has := p["mobile"]; has && cm.LatencyMS > 0 {
				sumCM += cm.LatencyMS
				countCM++
			}
		}

		items = append(items, item)
	}

	total := len(servers)
	offlineCount := total - onlineCount
	uptimePct := 100.0
	if total > 0 {
		uptimePct = float64(onlineCount) / float64(total) * 100.0
	}

	health := "operational"
	if offlineCount > 0 && offlineCount < 3 {
		health = "degraded"
	} else if offlineCount >= 3 {
		health = "critical"
	}

	var avgCT, avgCU, avgCM float64
	if countCT > 0 {
		avgCT = math.Round(sumCT/float64(countCT)*10) / 10
	}
	if countCU > 0 {
		avgCU = math.Round(sumCU/float64(countCU)*10) / 10
	}
	if countCM > 0 {
		avgCM = math.Round(sumCM/float64(countCM)*10) / 10
	}

	stats := PublicClusterStats{
		TotalServers:     total,
		OnlineServers:    onlineCount,
		OfflineServers:   offlineCount,
		ClusterUptimePct: math.Round(uptimePct*100) / 100,
		ClusterRxBps:     totalRxBps,
		ClusterTxBps:     totalTxBps,
		AvgTelecomMs:     avgCT,
		AvgUnicomMs:      avgCU,
		AvgMobileMs:      avgCM,
		HealthStatus:     health,
		UpdatedAt:        time.Now(),
	}

	c.JSON(200, gin.H{
		"cluster": stats,
		"servers": items,
	})
}
