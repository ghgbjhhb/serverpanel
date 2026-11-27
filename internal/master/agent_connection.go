package master

import (
	"encoding/json"
	"net"
	"net/url"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type AgentConnectionRecord struct {
	ServerID         string     `gorm:"primaryKey;size:36" json:"server_id"`
	ConnectedAt      time.Time  `json:"connected_at"`
	DisconnectedAt   *time.Time `json:"disconnected_at"`
	Connections      int        `gorm:"not null;default:0" json:"connections"`
	Peer             string     `gorm:"size:128" json:"peer"`
	Host             string     `gorm:"size:255" json:"host"`
	DisconnectReason string     `gorm:"size:255" json:"disconnect_reason"`
	ReportJSON       string     `gorm:"type:text" json:"-"`
	ReportedAt       *time.Time `json:"reported_at"`
}

func (a *App) recordAgentConnected(id, peer, host string, at time.Time) {
	row := AgentConnectionRecord{ServerID: id, ConnectedAt: at, Connections: 1, Peer: truncateRunes(peer, 128), Host: truncateRunes(host, 255)}
	if err := a.DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "server_id"}}, DoUpdates: clause.Assignments(map[string]any{
		"connected_at": at, "connections": gorm.Expr("connections + 1"), "peer": row.Peer, "host": row.Host,
	})}).Create(&row).Error; err != nil {
		logHub("agent connection: " + err.Error())
	}
}

func (a *App) recordAgentDisconnected(id string, connectedAt time.Time, reason string) {
	if err := a.DB.Model(&AgentConnectionRecord{}).Where("server_id = ? AND connected_at = ?", id, connectedAt).Updates(map[string]any{
		"disconnected_at": time.Now(), "disconnect_reason": truncateRunes(reason, 255),
	}).Error; err != nil {
		logHub("agent disconnect: " + err.Error())
	}
}

func (a *App) recordAgentReport(id string, connectedAt time.Time, report *proto.ConnectionReport) {
	if report == nil {
		return
	}
	// Only the origin is retained. Never persist credentials, query strings,
	// paths or raw transport errors received from an Agent.
	u, err := url.Parse(report.MasterBase)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return
	}
	clean := proto.ConnectionReport{MasterBase: truncateRunes(u.Scheme+"://"+u.Host, 255), Peer: truncateRunes(report.Peer, 128), Failures: max(0, report.Failures), LastFailureAt: report.LastFailureAt, LastError: truncateRunes(report.LastError, 128)}
	for _, ip := range report.DNS {
		if len(clean.DNS) >= 16 {
			break
		}
		if parsed := net.ParseIP(ip); parsed != nil {
			clean.DNS = append(clean.DNS, parsed.String())
		}
	}
	switch clean.LastError {
	case "", "dns", "timeout", "tls", "refused", "unreachable", "handshake", "disconnected", "other":
	default:
		clean.LastError = "other"
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return
	}
	if err := a.DB.Model(&AgentConnectionRecord{}).Where("server_id = ? AND connected_at = ?", id, connectedAt).Updates(map[string]any{
		"report_json": string(raw), "reported_at": time.Now(),
	}).Error; err != nil {
		logHub("agent report: " + err.Error())
	}
}

func (a *App) handleAgentConnection(c *gin.Context) {
	id := c.Param("id")
	var s Server
	if err := a.DB.First(&s, "id = ?", id).Error; err != nil {
		c.JSON(404, gin.H{"error": "服务器不存在"})
		return
	}
	a.fillLive(&s, false)
	var record AgentConnectionRecord
	a.DB.First(&record, "server_id = ?", id)
	var report *proto.ConnectionReport
	if record.ReportJSON != "" {
		_ = json.Unmarshal([]byte(record.ReportJSON), &report)
	}
	c.JSON(200, gin.H{"status": s.Status, "last_heartbeat": s.LastHeartbeat, "agent_version": s.AgentVersion, "capabilities": s.Capabilities, "connection": record, "report": report})
}
