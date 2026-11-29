package master

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// TestTrafficCycleWindowClamping 覆盖重置日在当前日前后与 2 月月底钳位。
func TestTrafficCycleWindowClamping(t *testing.T) {
	day := func(s string) time.Time {
		v, err := time.Parse("2006-01-02T15:04:05Z", s)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	cases := []struct {
		now        string
		reset      int
		start, end string
	}{
		// 重置日在当前日之前/等于当天：本月 -> 下月。
		{"2026-09-20T00:00:00Z", 1, "2026-09-01", "2026-10-01"},
		{"2026-09-20T00:00:00Z", 20, "2026-09-20", "2026-10-20"},
		// 重置日在当前日之后：上月 -> 本月。
		{"2026-09-20T00:00:00Z", 21, "2026-08-21", "2026-09-21"},
		// 非法值回退到 1 号。
		{"2026-09-20T00:00:00Z", 0, "2026-09-01", "2026-10-01"},
		{"2026-09-20T00:00:00Z", 32, "2026-09-01", "2026-10-01"},
		// 平年 2 月 31 -> 28，且月末当天即起点。
		{"2026-02-28T12:00:00Z", 31, "2026-02-28", "2026-03-31"},
		{"2026-02-27T12:00:00Z", 31, "2026-01-31", "2026-02-28"},
		// 闰年 2 月 29 -> 29。
		{"2028-02-29T12:00:00Z", 30, "2028-02-29", "2028-03-30"},
		{"2028-02-28T12:00:00Z", 30, "2028-01-30", "2028-02-29"},
		// 跨年边界。
		{"2027-01-10T12:00:00Z", 15, "2026-12-15", "2027-01-15"},
		{"2026-12-20T12:00:00Z", 31, "2026-11-30", "2026-12-31"},
		{"2026-12-31T12:00:00Z", 31, "2026-12-31", "2027-01-31"},
	}
	for _, tt := range cases {
		start, end := trafficCycleWindow(day(tt.now), tt.reset)
		if start != tt.start || end != tt.end {
			t.Errorf("now=%s reset=%d: got [%s,%s), want [%s,%s)", tt.now, tt.reset, start, end, tt.start, tt.end)
		}
	}
}

// TestTrafficUsedBytesBillingModes 覆盖 rx_tx/tx/max 与校准偏移。
func TestTrafficUsedBytesBillingModes(t *testing.T) {
	const gb = float64(1073741824)
	rx, tx := "1073741824", "2147483648" // 1GB, 2GB
	cases := []struct {
		mode   string
		offset float64
		wantGB float64
	}{
		{"rx_tx", 0, 3},
		{"", 0, 3}, // 缺省/空按双向
		{"unknown", 0, 3},
		{"tx", 0, 2},
		{"max", 0, 2},
		{"rx_tx", 0.5, 3.5},
		{"tx", 1, 3},
		{"max", 0.25, 2.25},
	}
	for _, tt := range cases {
		bytes, usedGB, err := trafficUsedBytes(rx, tx, tt.mode, tt.offset)
		if err != nil {
			t.Fatal(err)
		}
		wantBytes := uint64(tt.wantGB * gb)
		if bytes != wantBytes || math.Abs(usedGB-tt.wantGB) > 1e-9 {
			t.Errorf("mode=%q offset=%v: got %d/%v want %d/%v", tt.mode, tt.offset, bytes, usedGB, wantBytes, tt.wantGB)
		}
	}
	// max 模式在 RX > TX 时取 RX。
	if bytes, usedGB, err := trafficUsedBytes("3221225472", "1073741824", "max", 0); err != nil || bytes != 3221225472 || usedGB != 3 {
		t.Fatalf("max(rx>tx): %d %v %v", bytes, usedGB, err)
	}
	// 负数/非法字符串必须报错，而不是静默按零处理。
	if _, _, err := trafficUsedBytes("-1", "0", "rx_tx", 0); err == nil {
		t.Fatal("negative rx accepted")
	}
	if _, _, err := trafficUsedBytes("1", "bogus", "tx", 0); err == nil {
		t.Fatal("invalid tx accepted")
	}
}

func billingTestApp(t *testing.T) *App {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "billing.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { sqlDB.Close() })
	if err := db.AutoMigrate(&Server{}, &TrafficDay{}, &TrafficCheckpoint{}, &AlertEvent{}, &Settings{}); err != nil {
		t.Fatal(err)
	}
	return &App{DB: db}
}

// TestTrafficBillingPatchServer 覆盖 PATCH 校验、落库与 summary 的计费字段。
func TestTrafficBillingPatchServer(t *testing.T) {
	gin.SetMode(gin.TestMode)
	a := billingTestApp(t)
	if err := a.DB.Create(&Server{ID: "s", Name: "test"}).Error; err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.PATCH("/servers/:id", func(c *gin.Context) {
		a.Hub = NewHub()
		a.handlePatchServer(c)
	})
	r.GET("/traffic/summary", a.handleTrafficSummary)

	body, _ := json.Marshal(map[string]any{
		"traffic_reset_day":     15,
		"traffic_billing_mode":  "tx",
		"traffic_offset_gb":     0.5,
		"traffic_limit_gb":      10,
		"traffic_alert_pct":     80,
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPatch, "/servers/s", bytes.NewReader(body)))
	if w.Code != 200 {
		t.Fatalf("PATCH code %d: %s", w.Code, w.Body.String())
	}
	var s Server
	if err := a.DB.First(&s, "id = ?", "s").Error; err != nil {
		t.Fatal(err)
	}
	if s.TrafficResetDay != 15 || s.TrafficBillingMode != "tx" || s.TrafficOffsetGB != 0.5 {
		t.Fatalf("billing config not saved: %+v", s)
	}

	for _, tc := range []struct {
		key  string
		val  any
		want int
	}{
		{"traffic_reset_day", 0, 400},
		{"traffic_reset_day", 32, 400},
		{"traffic_reset_day", 1.5, 400},
		{"traffic_reset_day", "5", 400},
		{"traffic_billing_mode", "rx", 400},
		{"traffic_billing_mode", 5, 400},
		{"traffic_offset_gb", -1, 400},
		{"traffic_offset_gb", 1e7 + 1, 400},
		{"traffic_offset_gb", "1", 400},
	} {
		bad, _ := json.Marshal(map[string]any{tc.key: tc.val})
		resp := httptest.NewRecorder()
		r.ServeHTTP(resp, httptest.NewRequest(http.MethodPatch, "/servers/s", bytes.NewReader(bad)))
		if resp.Code != tc.want {
			t.Errorf("%s=%v: got %d want %d", tc.key, tc.val, resp.Code, tc.want)
		}
	}
	// 空字符串模式归一化为 rx_tx。
	empty, _ := json.Marshal(map[string]any{"traffic_billing_mode": ""})
	resp := httptest.NewRecorder()
	r.ServeHTTP(resp, httptest.NewRequest(http.MethodPatch, "/servers/s", bytes.NewReader(empty)))
	if resp.Code != 200 {
		t.Fatalf("empty mode rejected: %d %s", resp.Code, resp.Body.String())
	}
	if err := a.DB.First(&s, "id = ?", "s").Error; err != nil || s.TrafficBillingMode != "rx_tx" {
		t.Fatalf("empty mode not normalized: %+v %v", s, err)
	}

	// 写入当日 TrafficDay 后，summary 的周期窗口与 UsedGB 应按 tx + offset 计算。
	now := time.Now().UTC()
	day := &TrafficDay{ServerID: "s", Day: now.Format("2006-01-02"), RX: "2147483648", TX: "1073741824", Samples: 2}
	if err := a.DB.Create(day).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Model(&Server{}).Where("id = ?", "s").Updates(map[string]any{
		"traffic_billing_mode": "tx", "traffic_offset_gb": 0.5,
	}).Error; err != nil {
		t.Fatal(err)
	}
	items, err := a.QueryTrafficSummary()
	if err != nil {
		t.Fatal(err)
	}
	var got TrafficSummary
	for _, it := range items {
		if it.ServerID == "s" {
			got = it
		}
	}
	start, end := trafficCycleWindow(now, 15)
	if got.CycleStart != start || got.CycleEnd != end || got.CycleRX != "2147483648" || got.CycleTX != "1073741824" {
		t.Fatalf("bad cycle: %+v want [%s,%s)", got, start, end)
	}
	if got.UsedGB != 1.5 || got.UsedBytes != "1610612736" {
		t.Fatalf("bad used: %+v", got)
	}
	if got.MonthRX != "2147483648" || got.MonthTX != "1073741824" || got.TrafficBillingMode != "tx" {
		t.Fatalf("legacy/month fields broken: %+v", got)
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/traffic/summary", nil))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"cycle_start"`) || !strings.Contains(w.Body.String(), `"used_gb"`) {
		t.Fatalf("summary JSON missing billing fields: %d %s", w.Code, w.Body.String())
	}
}

// TestCheckTrafficLimitsBillingMode 验证 tx 未超而 rx_tx 超额，并验证周期过滤。
func TestCheckTrafficLimitsBillingMode(t *testing.T) {
	a := billingTestApp(t)
	now := time.Now().UTC()
	day := now.Format("2006-01-02")
	// 1GB RX + 0.8GB TX：rx_tx=1.8GB 超过 1.5GB，tx=0.8GB 不超（限额外也留 0.8GB 给 tx）。
	mk := func(sid, mode string, limitGB float64, day, rx, tx string) {
		t.Helper()
		if err := a.DB.Create(&Server{ID: sid, Name: sid, TrafficLimitGB: limitGB, TrafficAlertPct: 80,
			TrafficResetDay: 1, TrafficBillingMode: mode}).Error; err != nil {
			t.Fatal(err)
		}
		if err := a.DB.Create(&TrafficDay{ServerID: sid, Day: day, RX: rx, TX: tx, Samples: 1}).Error; err != nil {
			t.Fatal(err)
		}
	}
	mk("rxtx", "rx_tx", 1.5, day, "1073741824", "858993459")
	mk("txonly", "tx", 1.5, day, "1073741824", "858993459")
	a.CheckTrafficLimits()

	var events []AlertEvent
	if err := a.DB.Where("kind = ?", "traffic").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	fired := map[string]bool{}
	for _, ev := range events {
		fired[ev.ServerID] = true
		if !strings.Contains(ev.Message, "rx_tx") && !strings.Contains(ev.Message, "仅出站") {
			t.Fatalf("alert missing billing mode: %s", ev.Message)
		}
	}
	if !fired["rxtx"] || fired["txonly"] {
		t.Fatalf("wrong alert set: %+v", fired)
	}

	// 周期外的数据不应触发告警：用一个重置日为 1 号、仅存在两个月前数据的机器验证。
	outside := now.AddDate(0, -2, 0).Format("2006-01-02")
	if err := a.DB.Create(&TrafficDay{ServerID: "outside", Day: outside, RX: "1073741824", TX: "1073741824", Samples: 1}).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Create(&Server{ID: "outside", Name: "outside", TrafficLimitGB: 0.1, TrafficAlertPct: 80,
		TrafficBillingMode: "rx_tx"}).Error; err != nil {
		t.Fatal(err)
	}
	a.CheckTrafficLimits()
	events = nil
	if err := a.DB.Where("server_id = ? AND kind = ?", "outside", "traffic").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	if len(events) != 0 {
		t.Fatalf("outside-cycle data triggered alert: %+v", events)
	}
}
