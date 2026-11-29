package master

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/server-panel/internal/modules"
	"github.com/example/server-panel/internal/modules/firewall"
	"github.com/example/server-panel/internal/modules/frp"
	"github.com/example/server-panel/internal/modules/realm"
	"github.com/example/server-panel/internal/modules/watchlist"
	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

func testApp(t *testing.T) *App {
	t.Helper()
	dsn := "file:mem_" + strings.ReplaceAll(t.Name(), "/", "_") + "?mode=memory&cache=shared"
	db, err := OpenDB(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.DataDir = t.TempDir()
	cfg.JWTSecret = "test-secret"
	// 单测登录走包级全局 IP 限流桶（loginIPBucket）：全量测试时多个
	// testApp 共享同一桶，默认 10 次/分钟会被 429；每用例重置保证隔离。
	loginIPBucket = newBucket(1000, time.Minute)
	modules.Reset()
	modules.Register(firewall.New(db))
	modules.Register(realm.New(db))
	modules.Register(frp.New(db))
	modules.Register(watchlist.New(db))
	app := NewApp(cfg, db)
	hash, _ := HashPassword("admin123")
	db.Create(&User{Username: "admin", PasswordHash: hash, Status: "active"})
	return app
}

func login(t *testing.T, app *App) string {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/login", bytes.NewReader(body))
	app.Router().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("login code=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out.Token == "" {
		t.Fatal("empty token")
	}
	return out.Token
}

func TestLoginAndCreateServer(t *testing.T) {
	app := testApp(t)
	tk := login(t, app)
	r := app.Router()

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/servers", bytes.NewReader([]byte(`{"name":"s1"}`)))
	req.Header.Set("Authorization", "Bearer "+tk)
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("create server code=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Token      string `json:"token"`
		InstallCmd string `json:"install_cmd"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out.Token == "" || out.InstallCmd == "" {
		t.Fatal("missing token/install_cmd")
	}
}

func TestFirewallValidate(t *testing.T) {
	bad := &firewall.Rule{Protocol: "tcp", PortStart: 0, PortEnd: 80, Action: "allow"}
	if err := firewall.Validate(bad); err == nil {
		t.Fatal("expect port error")
	}
	good := &firewall.Rule{Protocol: "tcp", PortStart: 80, PortEnd: 80, Action: "allow", Source: "0.0.0.0/0"}
	if err := firewall.Validate(good); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestRealmRender(t *testing.T) {
	toml := realm.RenderTOML([]realm.Rule{
		{ListenAddr: "0.0.0.0:10000", RemoteAddr: "1.1.1.1:20000", Protocol: "tcp"},
	})
	if toml == "" {
		t.Fatal("empty toml")
	}
	for _, want := range []string{"0.0.0.0:10000", "1.1.1.1:20000", "[[endpoints]]"} {
		if !bytes.Contains([]byte(toml), []byte(want)) {
			t.Fatalf("toml missing %q", want)
		}
	}
}

func TestUnauthorized(t *testing.T) {
	app := testApp(t)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/servers", nil)
	app.Router().ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expect 401 got %d", w.Code)
	}
}

func TestRuleTableNames(t *testing.T) {
	if (firewall.Rule{}).TableName() != "firewall_rules" {
		t.Fatalf("firewall table %s", (firewall.Rule{}).TableName())
	}
	if (realm.Rule{}).TableName() != "realm_rules" {
		t.Fatalf("realm table %s", (realm.Rule{}).TableName())
	}
}

func TestAgentGoneReconnectKeepsOnline(t *testing.T) {
	app := testApp(t)
	sid := "s-1"
	app.DB.Create(&Server{ID: sid, Name: "n", Status: "online"})
	c1, c2 := &websocket.Conn{}, &websocket.Conn{}
	app.Hub.mu.Lock()
	app.Hub.agents[sid] = &AgentConn{ServerID: sid, Conn: c2, lastSeen: time.Now()}
	app.Hub.mu.Unlock()
	app.agentGone(sid, c1)
	var s Server
	app.DB.First(&s, "id = ?", sid)
	if s.Status != "online" {
		t.Fatalf("replaced conn marked offline: %s", s.Status)
	}
	app.agentGone(sid, c2)
	app.DB.First(&s, "id = ?", sid)
	if s.Status != "offline" {
		t.Fatalf("last conn still %s", s.Status)
	}
}

func TestDownsampleMetrics(t *testing.T) {
	rows := make([]ServerMetric, 1000)
	out := downsampleMetrics(rows, 100)
	if len(out) != 100 {
		t.Fatalf("len %d", len(out))
	}
	if len(downsampleMetrics(rows[:10], 100)) != 10 {
		t.Fatal("short slice should pass through")
	}
}

func TestJanitorPrunesMetrics(t *testing.T) {
	app := testApp(t)
	app.Cfg.MetricKeep = time.Hour
	app.DB.Create(&ServerMetric{ServerID: "x", CreatedAt: time.Now().Add(-2 * time.Hour)})
	app.DB.Create(&ServerMetric{ServerID: "x", CreatedAt: time.Now()})
	app.janitorOnce()
	var n int64
	app.DB.Model(&ServerMetric{}).Count(&n)
	if n != 1 {
		t.Fatalf("got %d want 1", n)
	}
}

func TestListServersSlimMetrics(t *testing.T) {
	app := testApp(t)
	tk := login(t, app)
	app.DB.Create(&Server{ID: "abc", Name: "n", Status: "offline"})
	app.Hub.SetLive("abc", []byte(`{"cpu_usage":1.5,"procs":[{"pid":1,"name":"x"}],"services":{"sshd":"active"}}`))
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/servers", nil)
	req.Header.Set("Authorization", "Bearer "+tk)
	app.Router().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("code %d body %s", w.Code, w.Body.String())
	}
	body := w.Body.String()
	if strings.Contains(body, `"procs"`) {
		t.Fatal("list leaked procs")
	}
	if !strings.Contains(body, `"cpu_usage"`) {
		t.Fatal("missing cpu_usage")
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/v1/servers/abc", nil)
	req.Header.Set("Authorization", "Bearer "+tk)
	app.Router().ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), `"procs"`) {
		t.Fatal("detail missing procs")
	}
}

func TestCheckWSOrigin(t *testing.T) {
	r := httptest.NewRequest("GET", "/ws/agent", nil)
	if !checkWSOrigin(r) {
		t.Fatal("empty origin should allow")
	}
	r.Header.Set("Origin", "http://evil.example")
	r.Host = "panel.local"
	if checkWSOrigin(r) {
		t.Fatal("cross origin should deny")
	}
	r.Header.Set("Origin", "http://panel.local")
	if !checkWSOrigin(r) {
		t.Fatal("same host should allow")
	}
}

func TestChangePassword(t *testing.T) {
	app := testApp(t)
	tk := login(t, app)
	body, _ := json.Marshal(map[string]string{"old": "admin123", "new": "newpass12"})
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/password", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tk)
	app.Router().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("code %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/api/v1/login", bytes.NewReader([]byte(`{"username":"admin","password":"newpass12"}`)))
	app.Router().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("relogin %d %s", w.Code, w.Body.String())
	}
}

func TestAlertCPUThreshold(t *testing.T) {
	// 去抖语义（Settings.AlertStreak 默认 2）：连续 2 次超限才 fire，
	// 连续 2 次恢复才 resolve；单次毛刺不应产生告警。
	app := testApp(t)
	app.evalMetricsAlerts("s1", proto.MetricsPayload{CPUUsage: 99, MemTotal: 100, MemUsed: 10})
	var n int64
	app.DB.Model(&AlertEvent{}).Where("kind = ? AND status = ?", "cpu", "firing").Count(&n)
	if n != 0 {
		t.Fatalf("single breach must not fire (debounce), got %d", n)
	}
	app.evalMetricsAlerts("s1", proto.MetricsPayload{CPUUsage: 99, MemTotal: 100, MemUsed: 10})
	app.DB.Model(&AlertEvent{}).Where("kind = ? AND status = ?", "cpu", "firing").Count(&n)
	if n != 1 {
		t.Fatalf("two breaches should fire, got %d", n)
	}
	app.evalMetricsAlerts("s1", proto.MetricsPayload{CPUUsage: 10, MemTotal: 100, MemUsed: 10})
	app.DB.Model(&AlertEvent{}).Where("kind = ? AND status = ?", "cpu", "firing").Count(&n)
	if n != 0+1 {
		t.Fatalf("single recovery must not resolve (debounce), got %d firing", n)
	}
	app.evalMetricsAlerts("s1", proto.MetricsPayload{CPUUsage: 10, MemTotal: 100, MemUsed: 10})
	app.DB.Model(&AlertEvent{}).Where("kind = ? AND status = ?", "cpu", "firing").Count(&n)
	if n != 0 {
		t.Fatalf("two recoveries should resolve, got %d firing", n)
	}
}

func TestFrpRenderTOML(t *testing.T) {
	toml := frp.RenderTOML("10.0.0.1:7000", "tok", []frp.Proxy{
		{Name: "web", Type: "tcp", LocalHost: "127.0.0.1", LocalPort: 80, RemotePort: 8080},
	})
	for _, want := range []string{"10.0.0.1", "7000", "tok", "[[proxies]]", "localPort = 80"} {
		if !bytes.Contains([]byte(toml), []byte(want)) {
			t.Fatalf("missing %q in %s", want, toml)
		}
	}
}

func TestPatchServer(t *testing.T) {
	app := testApp(t)
	tk := login(t, app)
	app.DB.Create(&Server{ID: "p1", Name: "old", Status: "offline"})
	body, _ := json.Marshal(map[string]string{"name": "new", "group": "prod", "note": "x"})
	w := httptest.NewRecorder()
	req := httptest.NewRequest("PATCH", "/api/v1/servers/p1", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tk)
	app.Router().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("code %d %s", w.Code, w.Body.String())
	}
	var s Server
	app.DB.First(&s, "id = ?", "p1")
	if s.Name != "new" || s.Group != "prod" {
		t.Fatalf("got %+v", s)
	}
}
