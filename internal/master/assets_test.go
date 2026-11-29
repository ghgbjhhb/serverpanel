package master

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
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

func TestHandleAssetRenewOverdueStartsFromToday(t *testing.T) {
	app := testApp(t)
	gin.SetMode(gin.TestMode)
	// 原到期日早已逾期：续期应从今天 UTC 日期起顺延，而不是从过去的日子顺延。
	asset := VPSAsset{ServerID: "overdue-node", Provider: "VPS", Currency: "USD", Price: 10, CycleMonths: 3, RenewalDate: "2026-01-01", ReminderDays: 7}
	if err := validateAsset(&asset); err != nil {
		t.Fatal(err)
	}
	if err := app.DB.Create(&asset).Error; err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/assets/overdue-node/renew", bytes.NewReader([]byte(`{"months":3}`)))
	c.Params = gin.Params{{Key: "id", Value: "overdue-node"}}
	app.handleAssetRenew(c)
	if w.Code != 200 {
		t.Fatalf("renew status=%d body=%s", w.Code, w.Body.String())
	}
	var out VPSAsset
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	want := addCalendarMonths(today, 3).Format("2006-01-02")
	if out.RenewalDate != want {
		t.Fatalf("overdue renewal date=%q want %q", out.RenewalDate, want)
	}
}

func TestAddCalendarMonthsClampsMonthEnd(t *testing.T) {
	for _, tc := range []struct{ from, want string }{
		{"2026-01-31", "2026-02-28"},
		{"2024-01-31", "2024-02-29"},
	} {
		base, err := time.Parse("2006-01-02", tc.from)
		if err != nil {
			t.Fatal(err)
		}
		if got := addCalendarMonths(base, 1).Format("2006-01-02"); got != tc.want {
			t.Errorf("%s + 1 month = %s, want %s", tc.from, got, tc.want)
		}
	}
}

func TestHandleAssetRenewDefaultsToCycleAndResolvesAlert(t *testing.T) {
	app := testApp(t)
	gin.SetMode(gin.TestMode)
	// 到期日落在提醒窗口内，先触发一条 renewal 告警。
	asset := VPSAsset{ServerID: "renew-node", Provider: "VPS", Currency: "USD", Price: 10, CycleMonths: 3, RenewalDate: "2026-12-02", ReminderDays: 7}
	if err := validateAsset(&asset); err != nil {
		t.Fatal(err)
	}
	if err := app.DB.Create(&asset).Error; err != nil {
		t.Fatal(err)
	}
	app.CheckAssetRenewals(time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC))
	var events []AlertEvent
	if err := app.DB.Where("server_id = ? AND kind = ?", "renew-node", "renewal").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Status != "firing" {
		t.Fatalf("expected a firing renewal alert, got %+v", events)
	}

	renew := func(body []byte, status int) VPSAsset {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/assets/renew-node/renew", bytes.NewReader(body))
		c.Params = gin.Params{{Key: "id", Value: "renew-node"}}
		app.handleAssetRenew(c)
		if w.Code != status {
			t.Fatalf("renew status=%d want %d body=%s", w.Code, status, w.Body.String())
		}
		var out VPSAsset
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// 不传 body：默认按 CycleMonths=3 顺延。
	out := renew(nil, 200)
	if out.RenewalDate != "2027-03-02" {
		t.Fatalf("unexpected renewal date: %q", out.RenewalDate)
	}
	if out.UpdatedAt.IsZero() {
		t.Fatal("updated_at was not set")
	}
	var stored VPSAsset
	if err := app.DB.First(&stored, "server_id = ?", "renew-node").Error; err != nil {
		t.Fatal(err)
	}
	if stored.RenewalDate != "2027-03-02" || stored.UpdatedAt.IsZero() {
		t.Fatalf("asset was not persisted: %+v", stored)
	}
	var after AlertEvent
	if err := app.DB.First(&after, "id = ?", events[0].ID).Error; err != nil {
		t.Fatal(err)
	}
	if after.Status != "resolved" {
		t.Fatal("old renewal alert was not resolved after renewing")
	}

	// 显式指定月数：同样按日历月末钳位。
	out = renew([]byte(`{"months":1}`), 200)
	if out.RenewalDate != "2027-04-02" {
		t.Fatalf("explicit months ignored: %q", out.RenewalDate)
	}
	// 非法月数必须拒绝，且不能改动数据。
	renew([]byte(`{"months":2}`), 400)
	if err := app.DB.First(&stored, "server_id = ?", "renew-node").Error; err != nil {
		t.Fatal(err)
	}
	if stored.RenewalDate != "2027-04-02" {
		t.Fatalf("invalid request changed the asset: %+v", stored)
	}

	// 不存在的资产返回 404。
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/v1/assets/missing/renew", nil)
	c.Params = gin.Params{{Key: "id", Value: "missing"}}
	app.handleAssetRenew(c)
	if w.Code != 404 {
		t.Fatalf("missing asset status=%d body=%s", w.Code, w.Body.String())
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
