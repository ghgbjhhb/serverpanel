package master

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/example/server-panel/internal/modules/watchlist"
	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

func TestServiceAlertLifecycle(t *testing.T) {
	app := testApp(t)
	app.DB.Create(&watchlist.Item{ServerID: "s9", Kind: watchlist.KindService, Name: "x-ui"})

	// 首次 down：去抖内不 fire
	app.evalMetricsAlerts("s9", proto.MetricsPayload{ServiceStatus: map[string]string{"x-ui": "inactive"}})
	assertFiring(t, app, "service", "x-ui", 0)
	// 第二次 down：fire
	app.evalMetricsAlerts("s9", proto.MetricsPayload{ServiceStatus: map[string]string{"x-ui": "inactive"}})
	assertFiring(t, app, "service", "x-ui", 1)
	// 单次 active：不 resolve（去抖）
	app.evalMetricsAlerts("s9", proto.MetricsPayload{ServiceStatus: map[string]string{"x-ui": "active"}})
	assertFiring(t, app, "service", "x-ui", 1)
	// 连续 active：resolve
	app.evalMetricsAlerts("s9", proto.MetricsPayload{ServiceStatus: map[string]string{"x-ui": "active"}})
	assertFiring(t, app, "service", "x-ui", 0)
}

func TestServiceAlertSubIsolation(t *testing.T) {
	app := testApp(t)
	app.DB.Create(&watchlist.Item{ServerID: "s9", Kind: watchlist.KindService, Name: "x-ui"})
	app.DB.Create(&watchlist.Item{ServerID: "s9", Kind: watchlist.KindService, Name: "gost"})

	m := proto.MetricsPayload{ServiceStatus: map[string]string{"x-ui": "failed", "gost": "failed"}}
	for i := 0; i < 2; i++ {
		app.evalMetricsAlerts("s9", m)
	}
	assertFiring(t, app, "service", "x-ui", 1)
	assertFiring(t, app, "service", "gost", 1)
	// gost 恢复不影响 x-ui 的 firing
	m.ServiceStatus["gost"] = "active"
	for i := 0; i < 2; i++ {
		app.evalMetricsAlerts("s9", m)
	}
	assertFiring(t, app, "service", "x-ui", 1)
	assertFiring(t, app, "service", "gost", 0)
}

func TestServiceAlertSelfHealOnRemoval(t *testing.T) {
	app := testApp(t)
	app.DB.Create(&watchlist.Item{ServerID: "s9", Kind: watchlist.KindService, Name: "x-ui"})

	m := proto.MetricsPayload{ServiceStatus: map[string]string{"x-ui": "failed"}}
	for i := 0; i < 2; i++ {
		app.evalMetricsAlerts("s9", m)
	}
	assertFiring(t, app, "service", "x-ui", 1)

	// 服务从清单中移除：即使指标上报为空，也自愈为 resolved
	app.DB.Where("server_id = ? AND name = ?", "s9", "x-ui").Delete(&watchlist.Item{})
	app.evalMetricsAlerts("s9", proto.MetricsPayload{})
	assertFiring(t, app, "service", "x-ui", 0)
}

func TestServiceAlertIgnoreUnwatched(t *testing.T) {
	app := testApp(t)
	// 未加入 watchlist 的服务即使反复上报 inactive/failed，也绝不触发告警
	for i := 0; i < 5; i++ {
		app.evalMetricsAlerts("s9", proto.MetricsPayload{
			ServiceStatus: map[string]string{
				"nginx":  "inactive",
				"realm":  "inactive",
				"docker": "inactive",
				"frpc":   "inactive",
			},
		})
	}
	assertFiring(t, app, "service", "nginx", 0)
	assertFiring(t, app, "service", "realm", 0)
	assertFiring(t, app, "service", "docker", 0)
	assertFiring(t, app, "service", "frpc", 0)
}

func TestCleanOrphanAlerts(t *testing.T) {
	app := testApp(t)
	// 模拟数据库中残留的历史无意义服务告警
	app.DB.Create(&AlertEvent{ServerID: "s9", Kind: "service", Sub: "realm", Message: "服务 realm 状态 inactive", Status: "firing"})
	app.DB.Create(&AlertEvent{ServerID: "s9", Kind: "service", Sub: "nginx", Message: "服务 nginx 状态 inactive", Status: "firing"})
	assertFiring(t, app, "service", "realm", 1)
	assertFiring(t, app, "service", "nginx", 1)

	// 清理未在清单中的孤儿告警
	app.cleanOrphanAlerts()
	assertFiring(t, app, "service", "realm", 0)
	assertFiring(t, app, "service", "nginx", 0)
}

func TestAlertBatchEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	app := testApp(t)
	app.DB.Create(&AlertEvent{ServerID: "s9", Kind: "cpu", Message: "CPU 95%", Status: "firing"})
	app.DB.Create(&AlertEvent{ServerID: "s9", Kind: "mem", Message: "Mem 95%", Status: "firing"})

	r := gin.New()
	r.POST("/alerts/ack-all", app.handleAckAllAlerts)
	r.DELETE("/alerts/resolved", app.handleClearResolvedAlerts)

	// 1. 全部忽略
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", "/alerts/ack-all", nil)
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("ack-all code = %d", w.Code)
	}
	assertFiring(t, app, "cpu", "", 0)

	// 2. 清理历史记录
	w2 := httptest.NewRecorder()
	req2, _ := http.NewRequest("DELETE", "/alerts/resolved", nil)
	r.ServeHTTP(w2, req2)
	if w2.Code != 200 {
		t.Fatalf("clear-resolved code = %d", w2.Code)
	}
	var count int64
	app.DB.Model(&AlertEvent{}).Count(&count)
	if count != 0 {
		t.Fatalf("expected 0 events left, got %d", count)
	}
}

func assertFiring(t *testing.T, app *App, kind, sub string, want int64) {
	t.Helper()
	var n int64
	app.DB.Model(&AlertEvent{}).Where("kind = ? AND sub = ? AND status = ?", kind, sub, "firing").Count(&n)
	if n != want {
		t.Fatalf("kind=%s sub=%s firing=%d want %d", kind, sub, n, want)
	}
}
