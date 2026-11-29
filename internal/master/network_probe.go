package master

import (
	"database/sql"
	"time"
)

type statusMonitorNetworkBucket struct {
	Start       time.Time `json:"start"`
	End         time.Time `json:"end"`
	LatencyMS   *float64  `json:"latency_ms"`
	LossPercent *float64  `json:"loss_percent"`
	Samples     int       `json:"samples"`
	Sent        int       `json:"sent"`
	Received    int       `json:"received"`
	Errors      int       `json:"errors"`
}

type statusMonitorNetwork struct {
	Carrier     string                       `json:"carrier"`
	Target      string                       `json:"target"`
	SampledAt   *time.Time                   `json:"sampled_at"`
	Fresh       bool                         `json:"fresh"`
	Sent        int                          `json:"sent"`
	Received    int                          `json:"received"`
	LatencyMS   *float64                     `json:"latency_ms"`
	LossPercent *float64                     `json:"loss_percent"`
	Error       string                       `json:"error"`
	History     []statusMonitorNetworkBucket `json:"history"`
}

func (a *App) loadStatusMonitorNetworks(ids []string, from, to time.Time, bucketCount int, bucketDuration time.Duration) (map[string][]statusMonitorNetwork, error) {
	type aggregate struct {
		ServerID    string
		Carrier     string
		BucketIndex int64
		LatencyMS   sql.NullFloat64
		Samples     int64
		Sent        int64
		Received    int64
		Errors      int64
	}
	seconds := int64(bucketDuration.Seconds())
	var rows []aggregate
	if err := a.metricsDB().Model(&NetworkProbeSample{}).
		Select("server_id, carrier, CAST((CAST(strftime('%s', sampled_at) AS INTEGER) - ?) / ? AS INTEGER) AS bucket_index, SUM(latency_ms * received) / NULLIF(SUM(received), 0) AS latency_ms, COUNT(*) AS samples, COALESCE(SUM(sent), 0) AS sent, COALESCE(SUM(received), 0) AS received, SUM(CASE WHEN error <> '' THEN 1 ELSE 0 END) AS errors", from.Unix(), seconds).
		Where("server_id IN ? AND sampled_at >= ? AND sampled_at <= ?", ids, from, to).
		Group("server_id, carrier, bucket_index").Scan(&rows).Error; err != nil {
		return nil, err
	}

	result := make(map[string][]statusMonitorNetwork, len(ids))
	carrierIndexes := map[string]int{}
	for i, carrier := range []string{"telecom", "unicom", "mobile"} {
		carrierIndexes[carrier] = i
	}
	for _, id := range ids {
		items := make([]statusMonitorNetwork, 3)
		for i, carrier := range []string{"telecom", "unicom", "mobile"} {
			items[i] = statusMonitorNetwork{Carrier: carrier, History: make([]statusMonitorNetworkBucket, bucketCount)}
			for bucket := 0; bucket < bucketCount; bucket++ {
				start := from.Add(time.Duration(bucket) * bucketDuration)
				end := start.Add(bucketDuration)
				if end.After(to) {
					end = to
				}
				items[i].History[bucket] = statusMonitorNetworkBucket{Start: start, End: end}
			}
		}
		result[id] = items
	}
	for _, row := range rows {
		items, ok := result[row.ServerID]
		index, carrierOK := carrierIndexes[row.Carrier]
		if !ok || !carrierOK || row.BucketIndex < 0 || row.BucketIndex >= int64(bucketCount) {
			continue
		}
		bucket := &items[index].History[int(row.BucketIndex)]
		bucket.Samples = int(row.Samples)
		bucket.Sent = int(row.Sent)
		bucket.Received = int(row.Received)
		bucket.Errors = int(row.Errors)
		if row.LatencyMS.Valid {
			latency := row.LatencyMS.Float64
			bucket.LatencyMS = &latency
		}
		if row.Sent > 0 {
			loss := 100 * float64(row.Sent-row.Received) / float64(row.Sent)
			bucket.LossPercent = &loss
		}
	}

	type latest struct {
		ServerID  string
		Carrier   string
		Target    string
		Sent      int
		Received  int
		LatencyMS float64
		Error     string
		SampledAt sql.NullString
	}
	var latestRows []latest
	if err := a.metricsDB().Raw(`SELECT p.server_id, p.carrier, p.target, p.sent, p.received, p.latency_ms, p.error, p.sampled_at
FROM network_probe_samples AS p
JOIN (
  SELECT server_id, carrier, MAX(sampled_at) AS sampled_at
  FROM network_probe_samples
  WHERE server_id IN ? AND sampled_at >= ? AND sampled_at <= ?
  GROUP BY server_id, carrier
) AS last_sample
ON p.server_id = last_sample.server_id AND p.carrier = last_sample.carrier AND p.sampled_at = last_sample.sampled_at`, ids, from, to).Scan(&latestRows).Error; err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	for _, row := range latestRows {
		items, ok := result[row.ServerID]
		index, carrierOK := carrierIndexes[row.Carrier]
		if !ok || !carrierOK {
			continue
		}
		item := &items[index]
		item.Target, item.Sent, item.Received, item.Error = row.Target, row.Sent, row.Received, row.Error
		if at, parsed := parseStatusMonitorTime(row.SampledAt.String); parsed {
			item.SampledAt = &at
			item.Fresh = now.Sub(at) <= 3*time.Minute
		}
		if row.Received > 0 {
			latency := row.LatencyMS
			item.LatencyMS = &latency
		}
		if row.Sent > 0 {
			loss := 100 * float64(row.Sent-row.Received) / float64(row.Sent)
			item.LossPercent = &loss
		}
	}
	return result, nil
}
