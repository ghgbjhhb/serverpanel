package master

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func addBandwidthMetric(t *testing.T, a *App, server string, at time.Time, rx, tx uint64) {
	t.Helper()
	if err := a.DB.Create(&ServerMetric{ServerID: server, CreatedAt: at, NetworkRx: rx, NetworkTx: tx}).Error; err != nil {
		t.Fatal(err)
	}
}

func TestBandwidthMinuteAggregationGapsAndCounterResets(t *testing.T) {
	a := trafficTestApp(t)
	now := time.Date(2026, 11, 3, 12, 3, 55, 0, time.UTC)
	base := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	addBandwidthMetric(t, a, "alpha", base.Add(50*time.Second), 0, 0)
	addBandwidthMetric(t, a, "alpha", base.Add(70*time.Second), 1000000, 500000)  // 0.4 / 0.2 Mbps
	addBandwidthMetric(t, a, "alpha", base.Add(90*time.Second), 3000000, 1500000) // .8 / .4 -> weighted .6 / .3
	addBandwidthMetric(t, a, "beta", base.Add(50*time.Second), 0, 0)
	addBandwidthMetric(t, a, "beta", base.Add(70*time.Second), 500000, 0)           // 0.2 / 0
	addBandwidthMetric(t, a, "alpha", base.Add(140*time.Second), 0, 0)              // reset: no spike
	addBandwidthMetric(t, a, "alpha", base.Add(160*time.Second), 500000, 250000)    // .2 / .1
	addBandwidthMetric(t, a, "beta", base.Add(190*time.Second), 99999999, 99999999) // 120s gap: missing
	got, err := a.QueryBandwidth(1, "", now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Minutes != 60 || len(got.Points) != 60 || got.Unit != "Mbps" {
		t.Fatalf("bad metadata %+v", got)
	}
	for _, p := range got.Points {
		switch p.Minute {
		case "2026-11-03T12:01:00Z":
			if p.RXMbps == nil || p.TXMbps == nil || *p.RXMbps != 0.8 || *p.TXMbps != 0.3 || p.Sources != 2 {
				t.Errorf("multi-server minute: %+v", p)
			}
		case "2026-11-03T12:02:00Z":
			if p.RXMbps == nil || *p.RXMbps != 0.2 || p.Sources != 1 {
				t.Errorf("reset should not count: %+v", p)
			}
		case "2026-11-03T12:03:00Z":
			if p.RXMbps != nil || p.TXMbps != nil || p.Sources != 0 {
				t.Errorf("gap must remain missing, not zero: %+v", p)
			}
		}
	}
	single, err := a.QueryBandwidth(1, "alpha", now)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range single.Points {
		if p.Minute == "2026-11-03T12:01:00Z" && (p.RXMbps == nil || *p.RXMbps != 0.6 || p.Sources != 1) {
			t.Fatalf("single-server minute %+v", p)
		}
	}
}

func TestBandwidthEmptyMinutesAndRange(t *testing.T) {
	a := trafficTestApp(t)
	now := time.Date(2026, 11, 3, 12, 3, 0, 0, time.UTC)
	for _, hours := range []int{1, 3, 6} {
		out, err := a.QueryBandwidth(hours, "", now)
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Points) != hours*60 {
			t.Fatalf("range %d produced %d", hours, len(out.Points))
		}
		for _, p := range out.Points {
			if p.RXMbps != nil || p.TXMbps != nil {
				t.Fatal("missing data must be null")
			}
		}
	}
	if _, err := a.QueryBandwidth(24, "", now); err == nil {
		t.Fatal("24h high-cost scan must be rejected")
	}
}

func TestBandwidthHandlerValidatesRangeAndServer(t *testing.T) {
	a := trafficTestApp(t)
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		query  string
		status int
	}{
		{"?hours=24", 400},
		{"?hours=invalid", 400},
		{"?server_id=missing", 404},
		{"?hours=1", 200},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/traffic/bandwidth"+tc.query, nil)
		a.handleTrafficBandwidth(c)
		if w.Code != tc.status {
			t.Errorf("%s: status %d want %d body=%s", tc.query, w.Code, tc.status, w.Body.String())
		}
		if w.Code == 200 && !strings.Contains(w.Body.String(), "\"points\"") {
			t.Fatal("missing points")
		}
	}
}
