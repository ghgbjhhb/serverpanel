package master

import (
	"time"
)

// Keep real samples (including counters) rather than averaging counters.
// SQLite returns one representative per time bucket across the entire range,
// avoiding the old LIMIT 2000 which cut off the newest part of long ranges.
func (a *App) queryMetricHistory(id string, since, now time.Time) ([]ServerMetric, error) {
	rows := []ServerMetric{}
	seconds := int64(now.Sub(since) / time.Second)
	step := max(int64(1), seconds/int64(metricsChartPoints)+1)
	err := a.metricsDB().Raw(`
		SELECT * FROM server_metrics
		WHERE id IN (
			SELECT MAX(id) FROM server_metrics
			WHERE server_id = ? AND created_at >= ?
			  AND julianday(created_at) >= julianday(?) AND julianday(created_at) <= julianday(?)
			GROUP BY (CAST(strftime('%s',created_at) AS INTEGER) - ?) / ?
		)
		ORDER BY julianday(created_at), id
	`, id, since.Add(-24*time.Hour).UTC().Format("2006-01-02"), since, now, since.Unix(), step).Scan(&rows).Error
	return rows, err
}

// Bound each maintenance write transaction. The normal ten-minute janitor
// has ample capacity for the current fleet, while leaving large backlogs for
// subsequent passes. Keep raw counters for existing hourly traffic queries.
func (a *App) pruneMetricHistory(cutoff time.Time) error {
	return a.metricsDB().Exec(`DELETE FROM server_metrics WHERE id IN (
		SELECT id FROM server_metrics WHERE created_at < ? AND julianday(created_at) < julianday(?)
		ORDER BY created_at LIMIT 20000
	)`, cutoff.Add(24*time.Hour).UTC().Format("2006-01-02 15:04:05"), cutoff).Error
}
