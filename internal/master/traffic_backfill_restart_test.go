package master

import (
	"testing"
	"time"
)

func TestTrafficRestartBackfillOnlyProcessesNewerMetrics(t *testing.T) {
	a := trafficTestApp(t)
	at := time.Date(2026, 10, 31, 0, 0, 0, 0, time.UTC)
	for i, rx := range []uint64{100, 150} {
		if err := a.DB.Create(&ServerMetric{
			ServerID: "active", CreatedAt: at.Add(time.Duration(i) * time.Minute),
			NetworkRx: rx, NetworkTx: rx,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := a.InitTraffic(); err != nil {
		t.Fatal(err)
	}
	var cp TrafficCheckpoint
	if err := a.DB.First(&cp, "server_id = ?", "active").Error; err != nil {
		t.Fatal(err)
	}
	if !cp.At.Equal(at.Add(time.Minute)) {
		t.Fatalf("initial checkpoint incorrect: %v", cp.At)
	}

	// A late-arriving old sample should not be processed; its counters are
	// deliberately different so accidental replay would corrupt the total.
	local := time.FixedZone("SG", 8*60*60)
	for _, sample := range []ServerMetric{
		{ServerID: "active", CreatedAt: at.Add(30 * time.Second).In(local), NetworkRx: 999, NetworkTx: 999},
		{ServerID: "active", CreatedAt: at.Add(2 * time.Minute).In(local), NetworkRx: 180, NetworkTx: 190},
	} {
		if err := a.DB.Create(&sample).Error; err != nil {
			t.Fatal(err)
		}
	}
	// A new server with no checkpoint needs all of its older history.
	for i, rx := range []uint64{10, 30} {
		if err := a.DB.Create(&ServerMetric{
			ServerID: "new", CreatedAt: at.Add(time.Duration(i) * time.Minute),
			NetworkRx: rx, NetworkTx: rx,
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := a.InitTraffic(); err != nil {
		t.Fatal(err)
	}
	var day TrafficDay
	if err := a.DB.First(&day, "server_id = ? AND day = ?", "active", "2026-10-31").Error; err != nil {
		t.Fatal(err)
	}
	if day.RX != "80" || day.TX != "90" || day.Samples != 3 {
		t.Fatalf("restarted backfill replayed older metrics: %+v", day)
	}
	day = TrafficDay{} // Avoid GORM's existing primary key value narrowing the query.
	if err := a.DB.First(&day, "server_id = ? AND day = ?", "new", "2026-10-31").Error; err != nil {
		t.Fatal(err)
	}
	if day.RX != "20" || day.Samples != 2 {
		t.Fatalf("new server was not backfilled: %+v", day)
	}
	if err := a.InitTraffic(); err != nil {
		t.Fatal(err)
	}
	day = TrafficDay{}
	if err := a.DB.First(&day, "server_id = ? AND day = ?", "active", "2026-10-31").Error; err != nil {
		t.Fatal(err)
	}
	if day.Samples != 3 {
		t.Fatalf("repeat restart counted twice: %+v", day)
	}
}
