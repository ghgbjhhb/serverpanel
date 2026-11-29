package master

import (
	"database/sql"
	"net/http"
	"sort"
	"time"

	"github.com/gin-gonic/gin"
)

type statusMonitorBucket struct {
	Start time.Time `json:"start"`
	End   time.Time `json:"end"`
	State string    `json:"state"`
}

type statusMonitorItem struct {
	ServerID      string                 `json:"server_id"`
	Name          string                 `json:"name"`
	Address       string                 `json:"address"`
	Status        string                 `json:"status"`
	LastSeen      *time.Time             `json:"last_seen"`
	UptimePercent *float64               `json:"uptime_percent"`
	History       []statusMonitorBucket  `json:"history"`
	Network       []statusMonitorNetwork `json:"network"`
}

type statusMonitorInterval struct {
	start time.Time
	end   time.Time
}

func (a *App) handleStatusMonitor(c *gin.Context) {
	rangeName := c.DefaultQuery("range", "24h")
	var window time.Duration
	switch rangeName {
	case "24h":
		window = 24 * time.Hour
	case "7d":
		window = 7 * 24 * time.Hour
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "range must be 24h or 7d"})
		return
	}

	bucketName := c.DefaultQuery("bucket", "30m")
	bucketDuration, err := time.ParseDuration(bucketName)
	if err != nil || (bucketDuration != 30*time.Second && bucketDuration != time.Minute && bucketDuration != 10*time.Minute && bucketDuration != 30*time.Minute) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bucket must be 30s, 1m, 10m, or 30m"})
		return
	}
	if rangeName == "7d" && bucketDuration < 10*time.Minute {
		c.JSON(http.StatusBadRequest, gin.H{"error": "7d range supports 10m or 30m buckets; use 24h for finer granularity"})
		return
	}
	bucketCount := int(window / bucketDuration)

	to := time.Now().UTC()
	from := to.Add(-window)
	var servers []Server
	if err := a.DB.Order("name ASC").Find(&servers).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "status monitor query failed"})
		return
	}
	if len(servers) == 0 {
		c.JSON(http.StatusOK, gin.H{
			"range": rangeName, "from": from, "to": to, "updated_at": to,
			"bucket_seconds": int64(bucketDuration.Seconds()), "items": []statusMonitorItem{},
		})
		return
	}

	ids := make([]string, 0, len(servers))
	for i := range servers {
		ids = append(ids, servers[i].ID)
		a.fillLive(&servers[i], false)
	}
	networkByServer, err := a.loadStatusMonitorNetworks(ids, from, to, bucketCount, bucketDuration)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "network probe history query failed"})
		return
	}

	// First metric in the selected range marks when history becomes known for
	// servers that were added or connected partway through the selected window.
	var firstMetrics []struct {
		ServerID string
		FirstAt  sql.NullString
		LastAt   sql.NullString
	}
	if err := a.metricsDB().Model(&ServerMetric{}).
		Select("server_id, MIN(CASE WHEN created_at >= ? THEN created_at END) AS first_at, MAX(created_at) AS last_at", from).
		Where("server_id IN ? AND created_at >= ? AND created_at <= ?", ids, from.Add(-7*24*time.Hour), to).
		Group("server_id").Scan(&firstMetrics).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "status monitor query failed"})
		return
	}
	firstMetricByID := make(map[string]time.Time, len(firstMetrics))
	lastMetricByID := make(map[string]time.Time, len(firstMetrics))
	for _, row := range firstMetrics {
		if row.FirstAt.Valid {
			if at, ok := parseStatusMonitorTime(row.FirstAt.String); ok {
				firstMetricByID[row.ServerID] = at
			}
		}
		if row.LastAt.Valid {
			if at, ok := parseStatusMonitorTime(row.LastAt.String); ok {
				lastMetricByID[row.ServerID] = at
			}
		}
	}

	var offlineEvents []AlertEvent
	if err := a.DB.Where("server_id IN ? AND kind = ? AND created_at < ? AND (resolved_at IS NULL OR resolved_at > ?)",
		ids, "offline", to, from).Order("created_at ASC").Find(&offlineEvents).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "status monitor query failed"})
		return
	}
	eventsByServer := make(map[string][]statusMonitorInterval, len(servers))
	for _, ev := range offlineEvents {
		end := to
		if ev.ResolvedAt != nil {
			end = *ev.ResolvedAt
		}
		start := ev.CreatedAt
		if start.Before(from) {
			start = from
		}
		if end.After(to) {
			end = to
		}
		if end.After(start) {
			eventsByServer[ev.ServerID] = append(eventsByServer[ev.ServerID], statusMonitorInterval{start: start, end: end})
		}
	}

	items := make([]statusMonitorItem, 0, len(servers))
	online, offline, unknown := 0, 0, 0
	for _, server := range servers {
		currentState := "unknown"
		if server.Status == "online" {
			currentState = "up"
			online++
		} else if server.LastHeartbeat != nil {
			currentState = "down"
			offline++
		} else {
			unknown++
		}

		address := server.IPv4
		if address == "" {
			address = server.Hostname
		}
		var lastSeen *time.Time
		if server.Status == "online" {
			lastSeen = server.LastHeartbeat
		} else if at, ok := lastMetricByID[server.ID]; ok && !at.IsZero() {
			lastSeen = &at
		}
		item := statusMonitorItem{
			ServerID: server.ID, Name: server.Name, Address: address,
			Status: currentState, LastSeen: lastSeen,
			History: make([]statusMonitorBucket, bucketCount), Network: networkByServer[server.ID],
		}

		knownFrom := to
		if server.LastHeartbeat != nil {
			knownFrom = from
			if server.CreatedAt.After(knownFrom) {
				knownFrom = server.CreatedAt
			}
			if firstAt, ok := firstMetricByID[server.ID]; ok && firstAt.After(knownFrom) {
				knownFrom = firstAt
			}
		}

		intervals := eventsByServer[server.ID]
		clipped := make([]statusMonitorInterval, 0, len(intervals))
		for _, interval := range intervals {
			if interval.start.Before(knownFrom) {
				interval.start = knownFrom
			}
			if interval.end.After(interval.start) {
				clipped = append(clipped, interval)
			}
		}
		intervals = mergeStatusIntervals(clipped)
		knownSeconds := to.Sub(knownFrom).Seconds()
		if knownSeconds > 0 {
			downSeconds := 0.0
			for _, interval := range intervals {
				downSeconds += interval.end.Sub(interval.start).Seconds()
			}
			pct := (1 - downSeconds/knownSeconds) * 100
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
			item.UptimePercent = &pct
		}

		for i := 0; i < bucketCount; i++ {
			start := from.Add(time.Duration(i) * bucketDuration)
			end := start.Add(bucketDuration)
			if end.After(to) {
				end = to
			}
			state := "unknown"
			if !knownFrom.After(start) {
				state = "up"
				for _, interval := range intervals {
					if interval.start.Before(end) && interval.end.After(start) {
						state = "down"
						break
					}
				}
			}
			item.History[i] = statusMonitorBucket{Start: start, End: end, State: state}
		}
		items = append(items, item)
	}

	c.JSON(http.StatusOK, gin.H{
		"range": rangeName, "from": from, "to": to, "updated_at": to,
		"bucket_seconds": int64(bucketDuration.Seconds()),
		"online":         online, "offline": offline, "unknown": unknown, "items": items,
	})
}

func parseStatusMonitorTime(value string) (time.Time, bool) {
	for _, layout := range []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	} {
		at, err := time.Parse(layout, value)
		if err == nil {
			return at.UTC(), true
		}
	}
	return time.Time{}, false
}

func mergeStatusIntervals(intervals []statusMonitorInterval) []statusMonitorInterval {
	if len(intervals) < 2 {
		return intervals
	}
	sort.Slice(intervals, func(i, j int) bool { return intervals[i].start.Before(intervals[j].start) })
	merged := make([]statusMonitorInterval, 0, len(intervals))
	for _, interval := range intervals {
		if len(merged) == 0 || interval.start.After(merged[len(merged)-1].end) {
			merged = append(merged, interval)
			continue
		}
		last := &merged[len(merged)-1]
		if interval.end.After(last.end) {
			last.end = interval.end
		}
	}
	return merged
}
