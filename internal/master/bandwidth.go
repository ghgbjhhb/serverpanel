package master

import (
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Bandwidth is derived from monotonic byte counters already persisted for
// each Agent; it does not require another collector or a new database table.
// Intervals are attributed to the minute containing their END sample.
// Missing intervals remain null, not zero; counter resets and gaps >2 minutes
// are discarded, as they cannot yield a reliable instantaneous speed.
type BandwidthMinute struct {
	Minute  string   `json:"minute"`
	RXMbps  *float64 `json:"rx_mbps"`
	TXMbps  *float64 `json:"tx_mbps"`
	Sources int      `json:"sources"`
}

type BandwidthTrend struct {
	Minutes  int               `json:"minutes"`
	ServerID string            `json:"server_id,omitempty"`
	Unit     string            `json:"unit"`
	Method   string            `json:"method"`
	Points   []BandwidthMinute `json:"points"`
}

type bandwidthSQLRow struct {
	Minute  string  `gorm:"column:minute"`
	RXBps   float64 `gorm:"column:rx_bps"`
	TXBps   float64 `gorm:"column:tx_bps"`
	Sources int     `gorm:"column:sources"`
}

const bandwidthSQL = `
WITH ordered AS (
 SELECT server_id, created_at, network_rx, network_tx,
  LAG(created_at) OVER (PARTITION BY server_id ORDER BY created_at, id) AS prev_at,
  LAG(network_rx) OVER (PARTITION BY server_id ORDER BY created_at, id) AS prev_rx,
  LAG(network_tx) OVER (PARTITION BY server_id ORDER BY created_at, id) AS prev_tx
 FROM server_metrics
 WHERE created_at >= ? AND (? = '' OR server_id = ?)
),
intervals AS (
 SELECT strftime('%Y-%m-%dT%H:%M:00Z',created_at) AS minute, server_id,
  (julianday(created_at)-julianday(prev_at))*86400.0 AS seconds,
  network_rx-prev_rx AS rx_bytes, network_tx-prev_tx AS tx_bytes
 FROM ordered
 WHERE prev_at IS NOT NULL AND julianday(created_at) >= julianday(?)
),
per_server AS (
 SELECT minute,server_id, 8.0*SUM(rx_bytes)/SUM(seconds) AS rx_bps,
  8.0*SUM(tx_bytes)/SUM(seconds) AS tx_bps
 FROM intervals
 WHERE seconds > 0 AND seconds <= 120 AND rx_bytes >= 0 AND tx_bytes >= 0
 GROUP BY minute, server_id
)
SELECT minute, SUM(rx_bps) AS rx_bps, SUM(tx_bps) AS tx_bps,
 COUNT(*) AS sources
FROM per_server GROUP BY minute ORDER BY minute
`

func validBandwidthHours(hours int) bool { return hours == 1 || hours == 3 || hours == 6 }

func (a *App) QueryBandwidth(hours int, serverID string, now time.Time) (BandwidthTrend, error) {
	if !validBandwidthHours(hours) {
		return BandwidthTrend{}, fmt.Errorf("unsupported bandwidth range")
	}
	// Query includes 3 minutes of overlap for the first minute's baseline.
	// This cannot include gaps >120 seconds in the displayed trend.
	end := now.UTC().Truncate(time.Minute)
	start := end.Add(-time.Duration(hours*60-1) * time.Minute)
	after := start.Add(-3 * time.Minute)
	var rows []bandwidthSQLRow
	// SQLite stores the original offset in created_at; the newest sample
	// reveals the current encoding. Use that offset for an indexed text seek
	// even if Master runs in UTC while prior data was saved as +08:00.
	// julianday() below validates actual intervals across any mixed offsets.
	var newest ServerMetric
	err := a.metricsDB().Select("created_at").Order("id DESC").Take(&newest).Error
	if err != nil && err != gorm.ErrRecordNotFound {
		return BandwidthTrend{}, err
	}
	seek := after.In(time.Local)
	if err == nil && !newest.CreatedAt.IsZero() {
		seek = after.In(newest.CreatedAt.Location())
	}
	if err := a.metricsDB().Raw(bandwidthSQL, seek, serverID, serverID, start).
		Scan(&rows).Error; err != nil {
		return BandwidthTrend{}, err
	}
	result := BandwidthTrend{
		Minutes: hours * 60, ServerID: serverID, Unit: "Mbps",
		Method: "byte_counter_delta_per_elapsed_second_end_minute_utc",
		Points: make([]BandwidthMinute, hours*60),
	}
	for i := range result.Points {
		result.Points[i].Minute = start.Add(time.Duration(i) * time.Minute).Format("2006-01-02T15:04:00Z")
	}
	for _, row := range rows {
		minute, err := time.Parse("2006-01-02T15:04:00Z", row.Minute)
		if err != nil || minute.Before(start) || minute.After(end) ||
			math.IsNaN(row.RXBps) || math.IsInf(row.RXBps, 0) || row.RXBps < 0 ||
			math.IsNaN(row.TXBps) || math.IsInf(row.TXBps, 0) || row.TXBps < 0 {
			continue
		}
		index := int(minute.Sub(start) / time.Minute)
		rx := math.Round(row.RXBps/1000) / 1000 // Mbps, 3 decimal places
		tx := math.Round(row.TXBps/1000) / 1000
		result.Points[index].RXMbps = &rx
		result.Points[index].TXMbps = &tx
		result.Points[index].Sources = row.Sources
	}
	return result, nil
}

func (a *App) handleTrafficBandwidth(c *gin.Context) {
	hours := 1
	switch c.DefaultQuery("hours", "1") {
	case "1":
	case "3":
		hours = 3
	case "6":
		hours = 6
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "hours must be 1, 3 or 6"})
		return
	}
	sid := c.Query("server_id")
	if sid != "" {
		var exists int64
		if err := a.DB.Model(&Server{}).Where("id = ?", sid).Count(&exists).Error; err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"error": "server database unavailable"})
			return
		}
		if exists == 0 {
			c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
			return
		}
	}
	trend, err := a.QueryBandwidth(hours, sid, time.Now())
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "bandwidth trend unavailable"})
		return
	}
	c.JSON(http.StatusOK, trend)
}
