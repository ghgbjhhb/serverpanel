package master

import (
 "errors"
 "fmt"
 "math/big"
 "strconv"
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
var trafficMu sync.Mutex // Serializes transactions in this single-master application.

// Decimal strings avoid SQLite signed-int overflow and JS integer precision loss.
// These tables are independent of server_metrics' seven-day retention.
type TrafficDay struct {
 ServerID string `gorm:"primaryKey;size:36" json:"server_id"`
 Day string `gorm:"primaryKey;size:10" json:"day"`
 RX string `gorm:"type:text;not null" json:"rx_bytes"`
 TX string `gorm:"type:text;not null" json:"tx_bytes"`
 Samples int64 `json:"samples"`
 FirstSample time.Time `json:"first_sample"`
 LastSample time.Time `json:"last_sample"`
 ObservedSeconds float64 `json:"observed_seconds"`
 Resets int64 `json:"resets"`
 Gaps int64 `json:"gaps"`
 BoundaryIntervals int64 `json:"boundary_intervals"`
}
type TrafficCheckpoint struct {
 ServerID string `gorm:"primaryKey;size:36"`
 RX string `gorm:"type:text;not null"`
 TX string `gorm:"type:text;not null"`
 At time.Time
}

// InitTraffic must run once, before metricsLoop and retention janitor start.
// Backfills only surviving server_metrics; previously deleted history is unknown.
// Re-running is safe: the persistent per-server checkpoint skips old samples.
func (a *App) InitTraffic() error {
 if err := a.DB.AutoMigrate(&TrafficDay{}, &TrafficCheckpoint{}); err != nil { return err }
 var cursor time.Time
 var id uint
 for {
  var rows []ServerMetric
  q := a.DB.Order("created_at ASC, id ASC").Limit(500)
  if !cursor.IsZero() { q = q.Where("created_at > ? OR (created_at = ? AND id > ?)", cursor, cursor, id) }
  if err := q.Find(&rows).Error; err != nil { return err }
  if len(rows) == 0 { return nil }
  for _, m := range rows {
   if err := a.RecordTraffic(m.ServerID, m.NetworkRx, m.NetworkTx, m.CreatedAt); err != nil { return fmt.Errorf("traffic backfill: %w", err) }
  }
  cursor, id = rows[len(rows)-1].CreatedAt, rows[len(rows)-1].ID
 }
}

// RecordTraffic consumes the same received-at sample stored in server_metrics.
// Call from metricsLoop; surface errors, do not silently drop aggregation failures.
// Checkpoint and day updates commit together, so retries/restarts never double count.
func (a *App) RecordTraffic(serverID string, rx, tx uint64, at time.Time) error {
 if serverID == "" || len(serverID)>36 || at.IsZero() || at.Year()<1970 || at.Year()>9999 { return errors.New("invalid traffic sample") }
 at = at.UTC()
 trafficMu.Lock()
 defer trafficMu.Unlock()
 return a.DB.Transaction(func(db *gorm.DB) error {
  var prev TrafficCheckpoint
  err := db.Where("server_id = ?", serverID).Take(&prev).Error
  hasPrev := err == nil
  if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) { return err }
  if hasPrev && !at.After(prev.At) { return nil } // duplicate/out-of-order sample
  day := TrafficDay{ServerID: serverID, Day: at.Format("2006-01-02"), RX:"0", TX:"0", FirstSample: at}
  err = db.Where("server_id = ? AND day = ?", serverID, day.Day).Take(&day).Error
  if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) { return err }
  day.Samples++
  day.LastSample = at
  if hasPrev {
   prx, err := strconv.ParseUint(prev.RX,10,64); if err != nil { return err }
   ptx, err := strconv.ParseUint(prev.TX,10,64); if err != nil { return err }
   var drx, dtx uint64
   reset := rx<prx || tx<ptx
   if rx>=prx { drx=rx-prx }
   if tx>=ptx { dtx=tx-ptx }
   if reset { day.Resets++ }
   if day.RX, err = trafficAdd(day.RX, strconv.FormatUint(drx,10)); err != nil { return err }
   if day.TX, err = trafficAdd(day.TX, strconv.FormatUint(dtx,10)); err != nil { return err }
   gap := at.Sub(prev.At)
   boundary := prev.At.UTC().Format("2006-01-02") != day.Day
   if boundary { day.BoundaryIntervals++ }
   if gap > trafficCoverageGap { day.Gaps++ }
   // Conservative coverage: only short, same-day, non-reset intervals.
   // A large cumulative delta is retained, but does not imply continuous sampling.
   if !reset && !boundary && gap <= trafficCoverageGap { day.ObservedSeconds += gap.Seconds() }
  }
  if err := db.Save(&day).Error; err != nil { return err }
  next := TrafficCheckpoint{ServerID:serverID, RX:strconv.FormatUint(rx,10), TX:strconv.FormatUint(tx,10), At:at}
  return db.Save(&next).Error
 })
}

func trafficAdd(a,b string) (string,error) {
 x, ok := new(big.Int).SetString(a,10); if !ok || x.Sign()<0 { return "",errors.New("invalid persisted traffic total") }
 y, ok := new(big.Int).SetString(b,10); if !ok || y.Sign()<0 { return "",errors.New("invalid traffic increment") }
 return x.Add(x,y).String(),nil
}

type TrafficReport struct {
 ServerID string `json:"server_id"`
 Month string `json:"month"`
 Timezone string `json:"timezone"`
 Basis string `json:"basis"`
 Attribution string `json:"attribution"`
 RX string `json:"rx_bytes"`
 TX string `json:"tx_bytes"`
 ObservedSeconds float64 `json:"observed_seconds"`
 CoveragePercent float64 `json:"coverage_percent"`
 FirstSample *time.Time `json:"first_sample"`
 LastSample *time.Time `json:"last_sample"`
 Days []TrafficDay `json:"days"`
}

// QueryTraffic returns one bounded UTC calendar month; absent days are unknown,
// not zero-usage days. Coverage is against the full calendar month, even in-progress.
func (a *App) QueryTraffic(serverID, month string) (*TrafficReport,error) {
 start, err := time.Parse("2006-01",month)
 if err != nil || start.Year()<1970 || start.Year()>9998 { return nil,errors.New("month must be YYYY-MM (1970–9998)") }
 end:=start.AddDate(0,1,0)
 report:=&TrafficReport{ServerID:serverID,Month:month,Timezone:"UTC",Basis:TrafficBasis,Attribution:TrafficAttribution,RX:"0",TX:"0",Days:[]TrafficDay{}}
 if err:=a.DB.Where("server_id = ? AND day >= ? AND day < ?",serverID,start.Format("2006-01-02"),end.Format("2006-01-02")).Order("day ASC").Find(&report.Days).Error; err!=nil { return nil,err }
 for i:=range report.Days {
  d:=&report.Days[i]
  if report.RX,err=trafficAdd(report.RX,d.RX); err!=nil { return nil,err }
  if report.TX,err=trafficAdd(report.TX,d.TX); err!=nil { return nil,err }
  report.ObservedSeconds+=d.ObservedSeconds
  if report.FirstSample==nil || d.FirstSample.Before(*report.FirstSample) { t:=d.FirstSample; report.FirstSample=&t }
  if report.LastSample==nil || d.LastSample.After(*report.LastSample) { t:=d.LastSample; report.LastSample=&t }
 }
 report.CoveragePercent=report.ObservedSeconds/end.Sub(start).Seconds()*100
 return report,nil
}

// Mount ONLY on the existing requireJWT() protected group:
// authed.GET("/servers/:id/traffic", a.handleTraffic)
func (a *App) handleTraffic(c *gin.Context) {
 month:=c.DefaultQuery("month",time.Now().UTC().Format("2006-01"))
 if _,err:=time.Parse("2006-01",month); err!=nil { c.JSON(400,gin.H{"error":"month must be YYYY-MM"}); return }
 if month < "1970-01" || month > "9998-12" { c.JSON(400,gin.H{"error":"month out of range"}); return }
 var server Server
 if err:=a.DB.Where("id = ?",c.Param("id")).Take(&server).Error; err!=nil {
  if errors.Is(err,gorm.ErrRecordNotFound) { c.JSON(404,gin.H{"error":"server not found"}) } else { c.JSON(500,gin.H{"error":"traffic database unavailable"}) }
  return
 }
 report,err:=a.QueryTraffic(server.ID,month)
 if err!=nil { c.JSON(500,gin.H{"error":"traffic report unavailable"}); return }
 c.JSON(200,report)
}
