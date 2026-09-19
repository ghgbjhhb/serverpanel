package master

import (
	"testing"

	"github.com/example/server-panel/internal/proto"
)

func TestServiceAlertLifecycle(t *testing.T) {
	app := testApp(t)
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
	m := proto.MetricsPayload{ServiceStatus: map[string]string{"x-ui": "failed"}}
	for i := 0; i < 2; i++ {
		app.evalMetricsAlerts("s9", m)
	}
	assertFiring(t, app, "service", "x-ui", 1)
	// 服务从上报中消失（清单移除）：自动 resolved
	app.evalMetricsAlerts("s9", proto.MetricsPayload{ServiceStatus: map[string]string{"gost": "active"}})
	assertFiring(t, app, "service", "x-ui", 0)
}

func assertFiring(t *testing.T, app *App, kind, sub string, want int64) {
	t.Helper()
	var n int64
	app.DB.Model(&AlertEvent{}).Where("kind = ? AND sub = ? AND status = ?", kind, sub, "firing").Count(&n)
	if n != want {
		t.Fatalf("kind=%s sub=%s firing=%d want %d", kind, sub, n, want)
	}
}
