package master

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/example/server-panel/internal/modules/firewall"
	"github.com/example/server-panel/internal/modules/frp"
	"github.com/example/server-panel/internal/modules/realm"
	"github.com/example/server-panel/internal/modules/watchlist"
)

// TestDeleteServerCleansRelated 删除需显式确认，并清理该机全部关联数据；
// 审计日志保留，被删机器的在线快照与连接同时摘除。
func TestDeleteServerCleansRelated(t *testing.T) {
	app := testApp(t)
	tk := login(t, app)
	r := app.Router()
	sid := "del-1"
	app.DB.Create(&Server{ID: sid, Name: "gone", Status: "offline"})
	app.DB.Create(&AgentToken{ServerID: sid, TokenHash: "h"})
	app.DB.Create(&ServerMetric{ServerID: sid, CPUUsage: 1})
	app.DB.Create(&TrafficDay{ServerID: sid, Day: "2026-09-22", RX: "1", TX: "2"})
	app.DB.Create(&TrafficCheckpoint{ServerID: sid, RX: "1", TX: "2"})
	app.DB.Create(&firewall.Rule{ServerID: sid, Protocol: "tcp", PortStart: 80, PortEnd: 80, Action: "allow"})
	app.DB.Create(&realm.Rule{ServerID: sid, ListenAddr: "0.0.0.0:10000", RemoteAddr: "1.1.1.1:20000"})
	app.DB.Create(&realm.ManagedServer{ServerID: sid})
	app.DB.Create(&frp.Proxy{ServerID: sid, LocalPort: 80})
	app.DB.Create(&watchlist.Item{ServerID: sid, Kind: watchlist.KindService, Name: "nginx"})
	app.DB.Create(&AlertEvent{ServerID: sid, Kind: "cpu", Status: "firing"})
	app.DB.Create(&AlertStreak{Key: sid + "|cpu", N: 2})
	app.alertStreaks.set(sid+"|cpu", 2)
	app.Hub.SetLive(sid, []byte(`{"cpu_usage":1}`))

	// 未确认拒绝删除。
	w := httptest.NewRecorder()
	req := httptest.NewRequest("DELETE", "/api/v1/servers/"+sid, nil)
	req.Header.Set("Authorization", "Bearer "+tk)
	r.ServeHTTP(w, req)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "confirmation_required") {
		t.Fatalf("expect 400 confirmation_required, got %d %s", w.Code, w.Body.String())
	}

	// 确认后删除成功。
	w = httptest.NewRecorder()
	req = httptest.NewRequest("DELETE", "/api/v1/servers/"+sid+"?confirm=true", nil)
	req.Header.Set("Authorization", "Bearer "+tk)
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("delete code=%d body=%s", w.Code, w.Body.String())
	}
	var n int64
	app.DB.Model(&Server{}).Where("id = ?", sid).Count(&n)
	if n != 0 {
		t.Fatal("server row remains")
	}
	for _, m := range []any{&AgentToken{}, &ServerMetric{}, &TrafficDay{}, &TrafficCheckpoint{},
		&firewall.Rule{}, &realm.Rule{}, &realm.ManagedServer{}, &frp.Proxy{}, &watchlist.Item{}, &AlertEvent{}} {
		app.DB.Model(m).Where("server_id = ?", sid).Count(&n)
		if n != 0 {
			t.Fatalf("related rows remain for %T", m)
		}
	}
	app.DB.Model(&AlertStreak{}).Where("key = ?", sid+"|cpu").Count(&n)
	if n != 0 {
		t.Fatal("streak row remains")
	}
	if _, ok := app.Hub.GetLive(sid); ok {
		t.Fatal("live snapshot remains")
	}
	if got := app.alertStreaks.load()[sid+"|cpu"]; got != 0 {
		t.Fatalf("memory streak remains: %d", got)
	}
}
