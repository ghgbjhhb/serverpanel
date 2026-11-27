package master

import (
	"testing"
	"time"
)

func TestAssetRenewalLifecycle(t *testing.T) {
	app := testApp(t)
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
	asset := VPSAsset{ServerID: "node", Provider: " VPS ", Currency: "usd", Price: 12.345, CycleMonths: 3, RenewalDate: "2026-12-02", ReminderDays: 7}
	if err := validateAsset(&asset); err != nil {
		t.Fatal(err)
	}
	if asset.Provider != "VPS" || asset.Currency != "USD" || asset.Price != 12.35 {
		t.Fatalf("unexpected asset: %+v", asset)
	}
	if err := app.DB.Create(&asset).Error; err != nil {
		t.Fatal(err)
	}
	app.CheckAssetRenewals(now)
	app.CheckAssetRenewals(now)
	var events []AlertEvent
	if err := app.DB.Where("server_id = ? AND kind = ?", "node", "renewal").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Status != "firing" || events[0].Value != 5 {
		t.Fatalf("unexpected events: %+v", events)
	}
	if err := app.DB.Model(&asset).Update("renewal_date", "2027-03-02").Error; err != nil {
		t.Fatal(err)
	}
	app.CheckAssetRenewals(now)
	if err := app.DB.First(&events[0], "id = ?", events[0].ID).Error; err != nil {
		t.Fatal(err)
	}
	if events[0].Status != "resolved" {
		t.Fatal("old expiry alert was not resolved")
	}
	asset.RenewalDate = "2026-02-30"
	if validateAsset(&asset) == nil {
		t.Fatal("invalid date accepted")
	}
}

func TestMetricHistoryIncludesLatestAcrossLongRange(t *testing.T) {
	app := testApp(t)
	now := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	rows := make([]ServerMetric, 2401)
	for i := range rows {
		rows[i] = ServerMetric{ServerID: "history", CreatedAt: now.Add(time.Duration(i-2400) * 15 * time.Second), NetworkRx: uint64(i)}
	}
	if err := app.DB.CreateInBatches(&rows, 100).Error; err != nil {
		t.Fatal(err)
	}
	history, err := app.queryMetricHistory("history", now.Add(-24*time.Hour), now)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) < 100 || len(history) > metricsChartPoints {
		t.Fatalf("unexpected points: %d", len(history))
	}
	last := history[len(history)-1]
	if last.NetworkRx != 2400 || !last.CreatedAt.Equal(now) {
		t.Fatalf("latest point missing: %+v", last)
	}
	var count int64
	if err := app.DB.Model(&ServerMetric{}).Where("server_id = ?", "history").Count(&count).Error; err != nil || count != 2401 {
		t.Fatalf("raw samples changed: %d %v", count, err)
	}
}
