package master

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Raw host counters sum all interfaces (including virtual/loopback). Not provider
// billing. Intervals crossing UTC midnight are attributed to the END sample day,
// not prorated or represented as exact daily usage. Decreases discard that
// direction's interval and establish a new baseline; undetectable resets remain
// a limitation of two cumulative counters without a boot/interface identity.
const TrafficBasis = "raw_all_interfaces_not_billing"
const TrafficAttribution = "interval_end_day_UTC"
const trafficCoverageGap = 5 * time.Minute

// trafficBackfillBatch is the page size for restart backfill. Each page is
// consumed in one transaction, so the fsync cost drops by ~500x and the live
// metricsLoop can interleave between pages instead of starving on trafficMu.
const trafficBackfillBatch = 500

var trafficMu sync.Mutex // Serializes transactions in this single-master application.

// Decimal strings avoid SQLite signed-int overflow and JS integer precision loss.
// These tables are independent of server_metrics' seven-day retention.
type TrafficDay struct {
	ServerID          string    `gorm:"primaryKey;size:36" json:"server_id"`
	Day               string    `gorm:"primaryKey;size:10" json:"day"`
	RX                string    `gorm:"type:text;not null" json:"rx_bytes"`
	TX                string    `gorm:"type:text;not null" json:"tx_bytes"`
	Samples           int64     `json:"samples"`
	FirstSample       time.Time `json:"first_sample"`
	LastSample        time.Time `json:"last_sample"`
	ObservedSeconds   float64   `json:"observed_seconds"`
	Resets            int64     `json:"resets"`
	Gaps              int64     `json:"gaps"`
	BoundaryIntervals int64     `json:"boundary_intervals"`
}
type TrafficCheckpoint struct {
	ServerID string `gorm:"primaryKey;size:36"`
	RX       string `gorm:"type:text;not null"`
	TX       string `gorm:"type:text;not null"`
	At       time.Time
}

// InitTraffic backfills metrics not yet covered by each server's persistent
// checkpoint. The former implementation scanned every historical sample and
// opened a transaction for each on *every* Master restart, even when all were
// already accounted for (~650k rows on a production fleet).
//
// GORM/SQLite may store timestamps with differing timezone offsets. Compare
// with julianday() for correctness, but first seek a conservative two-day
// window using the existing (server_id, created_at) index so restarts avoid
// full-table scans. Any server with no checkpoint is backfilled from scratch.
//
// Each page is consumed inside a single transaction (one fsync per 500 rows).
// trafficMu is only held for that page, so metricsLoop can insert live samples
// between pages; those samples are then picked up by the next page's query and
// de-duplicated by the checkpoint comparison in recordTrafficTx.
func (a *App) InitTraffic() error {
	if err := a.DB.AutoMigrate(&TrafficDay{}, &TrafficCheckpoint{}); err != nil {
		return err
	}
	var serverIDs []string
	if err := a.metricsDB().Model(&ServerMetric{}).Distinct("server_id").Pluck("server_id", &serverIDs).Error; err != nil {
		return err
	}
	for _, sid := range serverIDs {
		var checkpoint TrafficCheckpoint
		err := a.DB.Where("server_id = ?", sid).Take(&checkpoint).Error
		hasCheckpoint := err == nil && !checkpoint.At.IsZero()
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var cursor time.Time
		var lastID uint
		for {
			var rows []ServerMetric
			q := a.metricsDB().Where("server_id = ?", sid).Order("created_at ASC, id ASC").Limit(trafficBackfillBatch)
			if hasCheckpoint {
				// Dates are stored in local or UTC offsets. A full 48-hour
				// safety margin never excludes samples newer than checkpoint.
				minDate := checkpoint.At.Add(-48 * time.Hour).UTC().Format("2006-01-02")
				q = q.Where("created_at >= ? AND julianday(created_at) > julianday(?)", minDate, checkpoint.At)
			}
			if !cursor.IsZero() {
				q = q.Where("created_at > ? OR (created_at = ? AND id > ?)", cursor, cursor, lastID)
			}
			if err := q.Find(&rows).Error; err != nil {
				return err
			}
			if len(rows) == 0 {
				break
			}
			if err := a.recordTrafficBatch(rows); err != nil {
				return fmt.Errorf("traffic backfill: %w", err)
			}
			cursor, lastID = rows[len(rows)-1].CreatedAt, rows[len(rows)-1].ID
		}
	}
	return nil
}

// recordTrafficBatch consumes one page of samples under a single mutex
// acquisition, retry wrapper and transaction. Rows are ordered by
// (created_at, id) by the caller; out-of-order or duplicate rows are dropped by
// recordTrafficTx exactly as the single-sample path does.
func (a *App) recordTrafficBatch(rows []ServerMetric) error {
	if len(rows) == 0 {
		return nil
	}
	// Validate the whole page before touching the database so a bad row cannot
	// roll back the rows already aggregated in this transaction.
	for i := range rows {
		m := &rows[i]
		if m.ServerID == "" || len(m.ServerID) > 36 || m.CreatedAt.IsZero() ||
			m.CreatedAt.Year() < 1970 || m.CreatedAt.Year() > 9999 {
			return errors.New("invalid traffic sample")
		}
	}
	dayCache := make(map[string]*TrafficDay)
	prevCache := make(map[string]*trafficPrev)
	trafficMu.Lock()
	defer trafficMu.Unlock()
	return retrySQLiteWrite(func() error {
		// A retry after rollback must not reuse partially accumulated state.
		clear(dayCache)
		clear(prevCache)
		return a.DB.Transaction(func(db *gorm.DB) error {
			for i := range rows {
				m := &rows[i]
				entry := prevCache[m.ServerID]
				if entry == nil {
					entry = &trafficPrev{}
					if err := db.Where("server_id = ?", m.ServerID).Take(&entry.cp).Error; err != nil {
						if !errors.Is(err, gorm.ErrRecordNotFound) {
							return err
						}
						entry.cp = TrafficCheckpoint{}
					} else {
						entry.has = true
					}
					prevCache[m.ServerID] = entry
				}
				if err := recordTrafficTx(db, &entry.cp, entry.has, dayCache, m.ServerID, m.NetworkRx, m.NetworkTx, m.CreatedAt); err != nil {
					return err
				}
				// A nil error with no prior checkpoint can only mean the sample was
				// applied (a duplicate requires hasPrev), so the checkpoint now exists.
				entry.has = true
			}
			return nil
		})
	})
}

// trafficPrev is the per-server checkpoint state memoized for one batch.
type trafficPrev struct {
	cp  TrafficCheckpoint
	has bool
}

// RecordTraffic consumes the same received-at sample stored in server_metrics.
// Call from metricsLoop; surface errors, do not silently drop aggregation failures.
// Checkpoint and day updates commit together, so retries/restarts never double count.
func (a *App) RecordTraffic(serverID string, rx, tx uint64, at time.Time) error {
	if serverID == "" || len(serverID) > 36 || at.IsZero() || at.Year() < 1970 || at.Year() > 9999 {
		return errors.New("invalid traffic sample")
	}
	at = at.UTC()
	trafficMu.Lock()
	defer trafficMu.Unlock()
	return retrySQLiteWrite(func() error {
		return a.DB.Transaction(func(db *gorm.DB) error {
			var prev TrafficCheckpoint
			err := db.Where("server_id = ?", serverID).Take(&prev).Error
			hasPrev := err == nil
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			// A single sample needs no day memoization; nil keeps the exact
			// original read-then-write behaviour on every retry attempt.
			return recordTrafficTx(db, &prev, hasPrev, nil, serverID, rx, tx, at)
		})
	})
}

// recordTrafficTx applies one sample inside an existing transaction. Both
// RecordTraffic and the batched backfill use it, so the day/checkpoint formulas
// exist exactly once. prev may be nil when hasPrev is false.
//
// dayCache memoizes TrafficDay rows for the lifetime of one transaction; the
// caller must clear it if the transaction is rolled back and retried.
func recordTrafficTx(db *gorm.DB, prev *TrafficCheckpoint, hasPrev bool, dayCache map[string]*TrafficDay, serverID string, rx, tx uint64, at time.Time) error {
	at = at.UTC()
	if hasPrev && prev != nil && !at.After(prev.At) {
		return nil // duplicate/out-of-order sample
	}
	dayKey := at.Format("2006-01-02")
	day := TrafficDay{ServerID: serverID, Day: dayKey, RX: "0", TX: "0", FirstSample: at}
	var cached *TrafficDay
	if dayCache != nil {
		cached = dayCache[serverID+"\x00"+dayKey]
	}
	if cached != nil {
		// This transaction already read or created the row and holds the SQLite
		// write lock, so the in-memory copy is authoritative.
		day = *cached
	} else {
		err := db.Where("server_id = ? AND day = ?", serverID, dayKey).Take(&day).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
	}
	day.Samples++
	day.LastSample = at
	if hasPrev && prev != nil {
		prx, err := strconv.ParseUint(prev.RX, 10, 64)
		if err != nil {
			return err
		}
		ptx, err := strconv.ParseUint(prev.TX, 10, 64)
		if err != nil {
			return err
		}
		var drx, dtx uint64
		reset := rx < prx || tx < ptx
		if rx >= prx {
			drx = rx - prx
		}
		if tx >= ptx {
			dtx = tx - ptx
		}
		if reset {
			day.Resets++
		}
		if day.RX, err = trafficAdd(day.RX, strconv.FormatUint(drx, 10)); err != nil {
			return err
		}
		if day.TX, err = trafficAdd(day.TX, strconv.FormatUint(dtx, 10)); err != nil {
			return err
		}
		gap := at.Sub(prev.At)
		boundary := prev.At.UTC().Format("2006-01-02") != day.Day
		if boundary {
			day.BoundaryIntervals++
		}
		if gap > trafficCoverageGap {
			day.Gaps++
		}
		// Conservative coverage: only short, same-day, non-reset intervals.
		// A large cumulative delta is retained, but does not imply continuous sampling.
		if !reset && !boundary && gap <= trafficCoverageGap {
			day.ObservedSeconds += gap.Seconds()
		}
	}
	if err := db.Save(&day).Error; err != nil {
		return err
	}
	if dayCache != nil {
		snapshot := day
		dayCache[serverID+"\x00"+dayKey] = &snapshot
	}
	if prev != nil {
		prev.ServerID = serverID
		prev.RX = strconv.FormatUint(rx, 10)
		prev.TX = strconv.FormatUint(tx, 10)
		prev.At = at
	}
	next := TrafficCheckpoint{ServerID: serverID, RX: strconv.FormatUint(rx, 10), TX: strconv.FormatUint(tx, 10), At: at}
	return db.Save(&next).Error
}

func trafficAdd(a, b string) (string, error) {
	x, ok := new(big.Int).SetString(a, 10)
	if !ok || x.Sign() < 0 {
		return "", errors.New("invalid persisted traffic total")
	}
	y, ok := new(big.Int).SetString(b, 10)
	if !ok || y.Sign() < 0 {
		return "", errors.New("invalid traffic increment")
	}
	return x.Add(x, y).String(), nil
}

// clampDayInMonth clamps a day-of-month (1..31) into the given month, so a
// reset day of 29-31 rolls to the last actual day in shorter months.
func clampDayInMonth(year int, month time.Month, day int) int {
	if day < 1 {
		day = 1
	}
	if day > 31 {
		day = 31
	}
	last := time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
	if day > last {
		return last
	}
	return day
}

// trafficCycleWindow returns the half-open UTC billing window [startDay, endDay).
// Day 1..31; non-positive or out-of-range values mean the 1st of the month.
func trafficCycleWindow(now time.Time, resetDay int) (startDay, endDay string) {
	if resetDay <= 0 || resetDay > 31 {
		resetDay = 1
	}
	now = now.UTC()
	y, m := now.Year(), now.Month()
	day := clampDayInMonth(y, m, resetDay)
	if now.Day() >= day {
		start := time.Date(y, m, day, 0, 0, 0, 0, time.UTC)
		next := start.AddDate(0, 1, 0)
		end := time.Date(next.Year(), next.Month(), clampDayInMonth(next.Year(), next.Month(), resetDay), 0, 0, 0, 0, time.UTC)
		return start.Format("2006-01-02"), end.Format("2006-01-02")
	}
	prev := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC).AddDate(0, -1, 0)
	start := time.Date(prev.Year(), prev.Month(), clampDayInMonth(prev.Year(), prev.Month(), resetDay), 0, 0, 0, 0, time.UTC)
	end := time.Date(y, m, day, 0, 0, 0, 0, time.UTC)
	return start.Format("2006-01-02"), end.Format("2006-01-02")
}

// trafficUsedBytes applies the billing mode to RX/TX decimal strings, then adds
// the manual calibration offset. big.Int avoids uint64 overflow; the offset is
// rounded to whole bytes like int64(math.Round(offsetGB * 1073741824)).
func trafficUsedBytes(rxStr, txStr, mode string, offsetGB float64) (uint64, float64, error) {
	rx, ok := new(big.Int).SetString(rxStr, 10)
	if !ok || rx.Sign() < 0 {
		return 0, 0, errors.New("invalid rx total")
	}
	tx, ok := new(big.Int).SetString(txStr, 10)
	if !ok || tx.Sign() < 0 {
		return 0, 0, errors.New("invalid tx total")
	}
	used := new(big.Int)
	switch mode {
	case "tx":
		used.Set(tx)
	case "max":
		if rx.Cmp(tx) >= 0 {
			used.Set(rx)
		} else {
			used.Set(tx)
		}
	default: // "" / "rx_tx" / unknown: bidirectional
		used.Add(rx, tx)
	}
	if offsetGB > 0 {
		offset := int64(math.Round(offsetGB * 1073741824))
		if offset > 0 {
			used.Add(used, big.NewInt(offset))
		}
	}
	// used 是十进制字符串，可能大于 uint64；数值字段截断到 MaxUint64，
	// 保证 UsedGB/UsedBytes 与告警比较始终有效（超限场景仍会触发）。
	maxU64 := new(big.Int).SetUint64(math.MaxUint64)
	if used.Cmp(maxU64) > 0 {
		used = maxU64
	}
	bytes := used.Uint64()
	return bytes, float64(bytes) / 1073741824, nil
}

type TrafficReport struct {
	ServerID        string       `json:"server_id"`
	Month           string       `json:"month"`
	Timezone        string       `json:"timezone"`
	Basis           string       `json:"basis"`
	Attribution     string       `json:"attribution"`
	RX              string       `json:"rx_bytes"`
	TX              string       `json:"tx_bytes"`
	ObservedSeconds float64      `json:"observed_seconds"`
	CoveragePercent float64      `json:"coverage_percent"`
	FirstSample     *time.Time   `json:"first_sample"`
	LastSample      *time.Time   `json:"last_sample"`
	Days            []TrafficDay `json:"days"`
}

// QueryTraffic returns one bounded UTC calendar month; absent days are unknown,
// not zero-usage days. Coverage is against the full calendar month, even in-progress.
func (a *App) QueryTraffic(serverID, month string) (*TrafficReport, error) {
	start, err := time.Parse("2006-01", month)
	if err != nil || start.Year() < 1970 || start.Year() > 9998 {
		return nil, errors.New("month must be YYYY-MM (1970–9998)")
	}
	end := start.AddDate(0, 1, 0)
	report := &TrafficReport{ServerID: serverID, Month: month, Timezone: "UTC", Basis: TrafficBasis, Attribution: TrafficAttribution, RX: "0", TX: "0", Days: []TrafficDay{}}
	if err := a.DB.Where("server_id = ? AND day >= ? AND day < ?", serverID, start.Format("2006-01-02"), end.Format("2006-01-02")).Order("day ASC").Find(&report.Days).Error; err != nil {
		return nil, err
	}
	for i := range report.Days {
		d := &report.Days[i]
		if report.RX, err = trafficAdd(report.RX, d.RX); err != nil {
			return nil, err
		}
		if report.TX, err = trafficAdd(report.TX, d.TX); err != nil {
			return nil, err
		}
		report.ObservedSeconds += d.ObservedSeconds
		if report.FirstSample == nil || d.FirstSample.Before(*report.FirstSample) {
			t := d.FirstSample
			report.FirstSample = &t
		}
		if report.LastSample == nil || d.LastSample.After(*report.LastSample) {
			t := d.LastSample
			report.LastSample = &t
		}
	}
	report.CoveragePercent = report.ObservedSeconds / end.Sub(start).Seconds() * 100
	return report, nil
}

type TrafficHour struct {
	Hour    string `json:"hour"`
	RX      string `json:"rx_bytes"`
	TX      string `json:"tx_bytes"`
	Samples int64  `json:"samples"`
	Resets  int64  `json:"resets"`
}

type TrafficHourlyReport struct {
	ServerID    string        `json:"server_id"`
	Hours       int           `json:"hours"`
	Timezone    string        `json:"timezone"`
	Basis       string        `json:"basis"`
	Attribution string        `json:"attribution"`
	Buckets     []TrafficHour `json:"buckets"`
	FirstSample *time.Time    `json:"first_sample"`
	LastSample  *time.Time    `json:"last_sample"`
}

// QueryHourly按UTC整小时切分最近N小时的增量，直接读server_metrics原始采样，
// 因此只覆盖指标保留期（默认7天，hours上限168）。跨小时区间归入结束采样所在小时，
// 计数器下降的方向丢弃该区间增量并计一次reset（与日口径一致）。重复或非递增
// 时间戳的样本整条忽略，也不作为后续增量基线（与日口径 checkpoint 一致）。
func (a *App) QueryHourly(serverID string, hours int) (*TrafficHourlyReport, error) {
	if serverID == "" || len(serverID) > 36 {
		return nil, errors.New("invalid server")
	}
	if hours < 1 || hours > 24*7 {
		return nil, errors.New("hours must be 1-168")
	}
	now := time.Now().UTC()
	start := now.Truncate(time.Hour).Add(time.Duration(-(hours - 1)) * time.Hour)
	var rows []ServerMetric
	if err := a.metricsDB().Where("server_id = ? AND created_at >= ?", serverID, start.Add(-trafficCoverageGap*2)).
		Order("created_at ASC, id ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	report := &TrafficHourlyReport{ServerID: serverID, Hours: hours, Timezone: "UTC",
		Basis: TrafficBasis, Attribution: "interval_end_hour_UTC", Buckets: []TrafficHour{}}
	byHour := map[string]*TrafficHour{}
	// 预填满整个窗口：无采样的小时 RX/TX 为零（未知≠零流量，samples=0 可区分），图表 X 轴连续。
	for i := 0; i < hours; i++ {
		h := start.Add(time.Duration(i) * time.Hour).Format("2006-01-02T15")
		b := &TrafficHour{Hour: h, RX: "0", TX: "0"}
		byHour[h] = b
		report.Buckets = append(report.Buckets, *b)
	}
	// 重复或非递增时间戳与日口径一致：忽略该样本，也不把它写为后续增量基线。
	last := -1
	for i := range rows {
		m := &rows[i]
		if last >= 0 && !m.CreatedAt.After(rows[last].CreatedAt) {
			continue
		}
		h := m.CreatedAt.UTC().Truncate(time.Hour).Format("2006-01-02T15")
		b := byHour[h]
		inWindow := !m.CreatedAt.Before(start) && b != nil
		if inWindow {
			b.Samples++
			if report.FirstSample == nil {
				t := m.CreatedAt
				report.FirstSample = &t
			}
			t := m.CreatedAt
			report.LastSample = &t
		}
		if inWindow && last >= 0 {
			prev := &rows[last]
			if !prev.CreatedAt.Before(start.Add(-trafficCoverageGap * 2)) {
				// 增量一律归入结束采样所在小时（跨小时不拆分，与日口径“归入结束日”对齐）。
				// RX/TX 独立计算，下降的方向计 0，另一方向正常增量；任一下降 Resets+1。
				var drx, dtx uint64
				reset := false
				reset = m.NetworkRx < prev.NetworkRx || m.NetworkTx < prev.NetworkTx
				if m.NetworkRx >= prev.NetworkRx {
					drx = m.NetworkRx - prev.NetworkRx
				}
				if m.NetworkTx >= prev.NetworkTx {
					dtx = m.NetworkTx - prev.NetworkTx
				}
				if reset {
					b.Resets++
				}
				var err error
				if b.RX, err = trafficAdd(b.RX, strconv.FormatUint(drx, 10)); err != nil {
					return nil, err
				}
				if b.TX, err = trafficAdd(b.TX, strconv.FormatUint(dtx, 10)); err != nil {
					return nil, err
				}
			}
		}
		last = i
	}
	// byHour 持有指针，累计值已就地写入；按预填顺序回填快照。
	for i := range report.Buckets {
		if v := byHour[report.Buckets[i].Hour]; v != nil {
			report.Buckets[i] = *v
		}
	}
	return report, nil
}

// TrafficSummary 单机汇总：今日、本计费周期、本自然月与历史累计，包含限额与计费配置。
type TrafficSummary struct {
	ServerID           string  `json:"server_id"`
	Day                string  `json:"day"`
	TodayRX            string  `json:"today_rx_bytes"`
	TodayTX            string  `json:"today_tx_bytes"`
	MonthRX            string  `json:"month_rx_bytes"`
	MonthTX            string  `json:"month_tx_bytes"`
	TotalRX            string  `json:"total_rx_bytes"`
	TotalTX            string  `json:"total_tx_bytes"`
	TrafficLimitGB     float64 `json:"traffic_limit_gb"`
	TrafficAlertPct    int     `json:"traffic_alert_pct"`
	CycleStart         string  `json:"cycle_start"`
	CycleEnd           string  `json:"cycle_end"`
	CycleRX            string  `json:"cycle_rx_bytes"`
	CycleTX            string  `json:"cycle_tx_bytes"`
	UsedBytes          string  `json:"used_bytes"`
	UsedGB             float64 `json:"used_gb"`
	TrafficResetDay    int     `json:"traffic_reset_day"`
	TrafficBillingMode string  `json:"traffic_billing_mode"`
	TrafficOffsetGB    float64 `json:"traffic_offset_gb"`
}

// QueryTrafficSummary 聚合 traffic_days 表：今日、自然月（兼容旧调用方）、
// 按每台机器重置日划分的计费周期，以及按各自计费口径/校准偏移计算的当期用量。
func (a *App) QueryTrafficSummary() ([]TrafficSummary, error) {
	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	month := now.Format("2006-01")
	var rows []TrafficDay
	if err := a.DB.Find(&rows).Error; err != nil {
		return nil, err
	}
	var servers []Server
	_ = a.DB.Select("id, traffic_limit_gb, traffic_alert_pct, traffic_reset_day, traffic_billing_mode, traffic_offset_gb").Find(&servers).Error
	limitMap := make(map[string]Server)
	for _, s := range servers {
		limitMap[s.ID] = s
	}

	newSummary := func(sid string) *TrafficSummary {
		lim := limitMap[sid]
		alertPct := lim.TrafficAlertPct
		if alertPct <= 0 {
			alertPct = 80
		}
		resetDay := lim.TrafficResetDay
		if resetDay <= 0 || resetDay > 31 {
			resetDay = 1
		}
		mode := lim.TrafficBillingMode
		if mode == "" {
			mode = "rx_tx"
		}
		cycleStart, cycleEnd := trafficCycleWindow(now, resetDay)
		return &TrafficSummary{
			ServerID: sid, Day: today,
			TodayRX: "0", TodayTX: "0", MonthRX: "0", MonthTX: "0", TotalRX: "0", TotalTX: "0",
			CycleStart: cycleStart, CycleEnd: cycleEnd, CycleRX: "0", CycleTX: "0", UsedBytes: "0",
			TrafficLimitGB: lim.TrafficLimitGB, TrafficAlertPct: alertPct,
			TrafficResetDay: resetDay, TrafficBillingMode: mode, TrafficOffsetGB: lim.TrafficOffsetGB,
		}
	}

	byID := map[string]*TrafficSummary{}
	out := []TrafficSummary{}
	for i := range rows {
		d := &rows[i]
		s := byID[d.ServerID]
		if s == nil {
			s = newSummary(d.ServerID)
			byID[d.ServerID] = s
		}
		var err error
		if d.Day == today {
			if s.TodayRX, err = trafficAdd(s.TodayRX, d.RX); err != nil {
				return nil, err
			}
			if s.TodayTX, err = trafficAdd(s.TodayTX, d.TX); err != nil {
				return nil, err
			}
		}
		if strings.HasPrefix(d.Day, month) {
			if s.MonthRX, err = trafficAdd(s.MonthRX, d.RX); err != nil {
				return nil, err
			}
			if s.MonthTX, err = trafficAdd(s.MonthTX, d.TX); err != nil {
				return nil, err
			}
		}
		if d.Day >= s.CycleStart && d.Day < s.CycleEnd {
			if s.CycleRX, err = trafficAdd(s.CycleRX, d.RX); err != nil {
				return nil, err
			}
			if s.CycleTX, err = trafficAdd(s.CycleTX, d.TX); err != nil {
				return nil, err
			}
		}
		if s.TotalRX, err = trafficAdd(s.TotalRX, d.RX); err != nil {
			return nil, err
		}
		if s.TotalTX, err = trafficAdd(s.TotalTX, d.TX); err != nil {
			return nil, err
		}
	}
	for sid := range limitMap {
		if byID[sid] == nil {
			byID[sid] = newSummary(sid)
		}
	}
	for _, s := range byID {
		used, usedGB, err := trafficUsedBytes(s.CycleRX, s.CycleTX, s.TrafficBillingMode, s.TrafficOffsetGB)
		if err != nil {
			return nil, err
		}
		s.UsedBytes = strconv.FormatUint(used, 10)
		s.UsedGB = usedGB
		out = append(out, *s)
	}
	return out, nil
}

// CheckTrafficLimits 巡检已配置限额的服务器在各自计费周期内的用量，超额触发告警与通道通知。
func (a *App) CheckTrafficLimits() {
	var servers []Server
	if err := a.DB.Where("traffic_limit_gb > 0").Find(&servers).Error; err != nil || len(servers) == 0 {
		return
	}
	now := time.Now().UTC()
	for _, s := range servers {
		invalid := false
		start, end := trafficCycleWindow(now, s.TrafficResetDay)
		var days []TrafficDay
		if err := a.DB.Where("server_id = ? AND day >= ? AND day < ?", s.ID, start, end).Find(&days).Error; err != nil {
			continue
		}
		// 用大整数汇总后交给 trafficUsedBytes；非法数据跳过该机器，避免静默低估。
		rx, tx := new(big.Int), new(big.Int)
		for i := range days {
			drx, okRX := new(big.Int).SetString(days[i].RX, 10)
			dtx, okTX := new(big.Int).SetString(days[i].TX, 10)
			if !okRX || !okTX || drx.Sign() < 0 || dtx.Sign() < 0 {
				invalid = true
				break
			}
			rx.Add(rx, drx)
			tx.Add(tx, dtx)
		}
		if invalid {
			continue
		}
		mode := s.TrafficBillingMode
		if mode == "" {
			mode = "rx_tx"
		}
		_, totalGB, err := trafficUsedBytes(rx.String(), tx.String(), mode, s.TrafficOffsetGB)
		if err != nil {
			continue
		}
		modeText := map[string]string{"tx": "仅出站(tx)", "max": "单向较大值(max)"}[mode]
		if modeText == "" {
			modeText = "双向(rx_tx)"
		}
		detail := fmt.Sprintf("计费周期 %s ~ %s，口径 %s", start, end, modeText)

		pct := s.TrafficAlertPct
		if pct <= 0 {
			pct = 80
		}
		alertGB := s.TrafficLimitGB * float64(pct) / 100.0

		if totalGB >= s.TrafficLimitGB {
			a.fireAlert(s.ID, "traffic", fmt.Sprintf("月流量超出限额: %.2fGB ≥ %.2fGB (已超 100%%)；%s", totalGB, s.TrafficLimitGB, detail), totalGB)
		} else if totalGB >= alertGB {
			usedPct := int(totalGB / s.TrafficLimitGB * 100)
			a.fireAlert(s.ID, "traffic", fmt.Sprintf("月流量达到预警线: %.2fGB ≥ %.2fGB (已用 %d%%)；%s", totalGB, alertGB, usedPct, detail), totalGB)
		} else {
			a.resolveAlert(s.ID, "traffic")
		}
	}
}

// Mount ONLY on the existing requireJWT() protected group:
// authed.GET("/traffic/summary", a.handleTrafficSummary)
func (a *App) handleTrafficSummary(c *gin.Context) {
	items, err := a.QueryTrafficSummary()
	if err != nil {
		c.JSON(500, gin.H{"error": "traffic summary unavailable"})
		return
	}
	if items == nil {
		items = []TrafficSummary{}
	}
	c.JSON(200, gin.H{"day": time.Now().UTC().Format("2006-01-02"), "timezone": "UTC", "items": items})
}

// Mount ONLY on the existing requireJWT() protected group:
// authed.GET("/servers/:id/traffic/hourly", a.handleTrafficHourly)
func (a *App) handleTrafficHourly(c *gin.Context) {
	hours := 24
	if q := c.Query("hours"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 1 || n > 24*7 {
			c.JSON(400, gin.H{"error": "hours must be 1-168"})
			return
		}
		hours = n
	}
	var server Server
	if err := a.DB.Where("id = ?", c.Param("id")).Take(&server).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(404, gin.H{"error": "server not found"})
		} else {
			c.JSON(500, gin.H{"error": "traffic database unavailable"})
		}
		return
	}
	report, err := a.QueryHourly(server.ID, hours)
	if err != nil {
		c.JSON(500, gin.H{"error": "traffic report unavailable"})
		return
	}
	c.JSON(200, report)
}
func (a *App) handleTraffic(c *gin.Context) {
	month := c.DefaultQuery("month", time.Now().UTC().Format("2006-01"))
	if _, err := time.Parse("2006-01", month); err != nil {
		c.JSON(400, gin.H{"error": "month must be YYYY-MM"})
		return
	}
	if month < "1970-01" || month > "9998-12" {
		c.JSON(400, gin.H{"error": "month out of range"})
		return
	}
	var server Server
	if err := a.DB.Where("id = ?", c.Param("id")).Take(&server).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(404, gin.H{"error": "server not found"})
		} else {
			c.JSON(500, gin.H{"error": "traffic database unavailable"})
		}
		return
	}
	report, err := a.QueryTraffic(server.ID, month)
	if err != nil {
		c.JSON(500, gin.H{"error": "traffic report unavailable"})
		return
	}
	c.JSON(200, report)
}
