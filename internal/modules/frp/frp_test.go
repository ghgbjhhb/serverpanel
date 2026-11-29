package frp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/example/server-panel/internal/modules"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestValidateProxy(t *testing.T) {
	good := &Proxy{Name: "web", Type: "tcp", LocalHost: "127.0.0.1", LocalPort: 80, RemotePort: 8080}
	if err := ValidateProxy(good); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	bad := []Proxy{
		{Type: "tcp", LocalPort: 0},
		{Type: "tcp", LocalPort: 99999},
		{Type: "socks", LocalPort: 80},
		{Type: "tcp", LocalPort: 80, RemotePort: -1},
	}
	for i, b := range bad {
		if err := ValidateProxy(&b); err == nil {
			t.Fatalf("case %d should fail", i)
		}
	}
}

func TestPushAllEmptyStillPushes(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:frp_empty?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Proxy{}); err != nil {
		t.Fatal(err)
	}
	var got string
	sent := false
	Sender = func(serverID, toml string) error { sent = true; got = toml; return nil }
	defer func() { Sender = nil }()
	PushAll(db, "srv-1", "127.0.0.1:7000", "tok")
	if !sent {
		t.Fatal("empty proxies should still push to clear stale tunnels")
	}
	if !strings.Contains(got, "serverAddr") {
		t.Fatalf("empty toml missing server section: %q", got)
	}
}

// newTestRouter 搭建内存库 + gin 路由，并放行能力门控、统计推送次数。
func newTestRouter(t *testing.T) (*gin.Engine, *gorm.DB, *int) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "proxies.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&Proxy{}); err != nil {
		t.Fatal(err)
	}
	mod := &Module{db: db}
	router := gin.New()
	g := router.Group("/api/v1")
	mod.RegisterRoutes(g)
	prevCheck, prevSender := modules.CheckServerCapability, Sender
	t.Cleanup(func() { modules.CheckServerCapability, Sender = prevCheck, prevSender })
	modules.CheckServerCapability = func(id, feature string) (bool, error) { return feature == "frp.linux.v1", nil }
	pushes := new(int)
	Sender = func(string, string) error { *pushes++; return nil }
	return router, db, pushes
}

func doJSON(t *testing.T, router *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

func TestRemotePortConflict(t *testing.T) {
	router, db, _ := newTestRouter(t)
	base := `{"server_id":"srv-1","name":"a","type":"tcp","local_port":80,"remote_port":9000}`
	w, out := doJSON(t, router, "POST", "/api/v1/frp/proxies", base)
	if w.Code != http.StatusOK {
		t.Fatalf("create first: %d %s", w.Code, w.Body)
	}
	// 同机同类型同端口 -> 409
	w, out = doJSON(t, router, "POST", "/api/v1/frp/proxies", `{"server_id":"srv-1","name":"b","type":"tcp","local_port":81,"remote_port":9000}`)
	if w.Code != http.StatusConflict || out["error"] != "remote_port already in use on this server" {
		t.Fatalf("conflict: %d %s", w.Code, w.Body)
	}
	// 不同机器 -> 允许
	w, _ = doJSON(t, router, "POST", "/api/v1/frp/proxies", `{"server_id":"srv-2","name":"c","type":"tcp","local_port":82,"remote_port":9000}`)
	if w.Code != http.StatusOK {
		t.Fatalf("other server: %d %s", w.Code, w.Body)
	}
	// 不同 type -> 允许
	w, _ = doJSON(t, router, "POST", "/api/v1/frp/proxies", `{"server_id":"srv-1","name":"d","type":"udp","local_port":83,"remote_port":9000}`)
	if w.Code != http.StatusOK {
		t.Fatalf("other type: %d %s", w.Code, w.Body)
	}
	// 禁用的规则不占用端口
	w, _ = doJSON(t, router, "POST", "/api/v1/frp/proxies", `{"server_id":"srv-1","name":"e","type":"tcp","local_port":84,"remote_port":9000,"enabled":false}`)
	if w.Code != http.StatusOK {
		t.Fatalf("disabled rule: %d %s", w.Code, w.Body)
	}
	// 更新为冲突端口 -> 409；更新排除自身 -> 允许
	var self Proxy
	db.Where("server_id = ? AND name = ?", "srv-1", "a").First(&self)
	w, _ = doJSON(t, router, "PUT", "/api/v1/frp/proxies/"+itoa(self.ID), `{"server_id":"srv-1","name":"a","type":"tcp","local_port":80,"remote_port":9000}`)
	if w.Code != http.StatusOK {
		t.Fatalf("self update: %d %s", w.Code, w.Body)
	}
	var other Proxy
	db.Where("server_id = ? AND name = ?", "srv-1", "d").First(&other)
	w, _ = doJSON(t, router, "PUT", "/api/v1/frp/proxies/"+itoa(other.ID), `{"server_id":"srv-1","name":"d","type":"tcp","local_port":83,"remote_port":9000}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("update conflict: %d %s", w.Code, w.Body)
	}
	// remote_port = 0 不检查冲突
	w, _ = doJSON(t, router, "POST", "/api/v1/frp/proxies", `{"server_id":"srv-1","name":"f","type":"tcp","local_port":85,"remote_port":0}`)
	if w.Code != http.StatusOK {
		t.Fatalf("zero remote port: %d %s", w.Code, w.Body)
	}
}

func itoa(v uint) string { return strconv.FormatUint(uint64(v), 10) }

func TestBatch(t *testing.T) {
	router, db, pushes := newTestRouter(t)
	for _, p := range []Proxy{
		{ServerID: "srv-1", Name: "a", Type: "tcp", LocalPort: 80, Enabled: boolPtr(true)},
		{ServerID: "srv-1", Name: "b", Type: "tcp", LocalPort: 81, Enabled: boolPtr(true)},
		{ServerID: "srv-1", Name: "c", Type: "tcp", LocalPort: 82, Enabled: boolPtr(true)},
		{ServerID: "srv-2", Name: "x", Type: "tcp", LocalPort: 90, Enabled: boolPtr(true)},
	} {
		if err := db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
	}
	var a, b, c, x Proxy
	db.Where("name = ?", "a").First(&a)
	db.Where("name = ?", "b").First(&b)
	db.Where("name = ?", "c").First(&c)
	db.Where("name = ?", "x").First(&x)
	ids := []uint{a.ID, b.ID, x.ID}
	body, _ := json.Marshal(map[string]any{"server_id": "srv-1", "action": "disable", "ids": ids})
	w, out := doJSON(t, router, "POST", "/api/v1/frp/proxies/batch", string(body))
	if w.Code != http.StatusOK || out["ok"] != true || out["affected"] != float64(2) || out["pushed"] != true {
		t.Fatalf("disable: %d %s", w.Code, w.Body)
	}
	if *pushes != 1 {
		t.Fatalf("expected exactly one push, got %d", *pushes)
	}
	var got Proxy
	db.First(&got, a.ID)
	if proxyEnabled(&got) {
		t.Fatal("a should be disabled")
	}
	got = Proxy{}
	db.First(&got, x.ID)
	if !proxyEnabled(&got) {
		t.Fatal("cross-server id must not be touched")
	}
	body, _ = json.Marshal(map[string]any{"server_id": "srv-1", "action": "enable", "ids": []uint{a.ID}})
	w, out = doJSON(t, router, "POST", "/api/v1/frp/proxies/batch", string(body))
	if w.Code != http.StatusOK || out["affected"] != float64(1) {
		t.Fatalf("enable: %d %s", w.Code, w.Body)
	}
	body, _ = json.Marshal(map[string]any{"server_id": "srv-1", "action": "delete", "ids": []uint{b.ID, c.ID}})
	w, out = doJSON(t, router, "POST", "/api/v1/frp/proxies/batch", string(body))
	if w.Code != http.StatusOK || out["affected"] != float64(2) {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	var count int64
	db.Model(&Proxy{}).Where("server_id = ?", "srv-1").Count(&count)
	if count != 1 {
		t.Fatalf("expected 1 remaining srv-1 proxy, got %d", count)
	}
	// 非法 action -> 400
	body, _ = json.Marshal(map[string]any{"server_id": "srv-1", "action": "drop", "ids": []uint{a.ID}})
	w, _ = doJSON(t, router, "POST", "/api/v1/frp/proxies/batch", string(body))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid action: %d %s", w.Code, w.Body)
	}
	// 能力门控：拒绝时不触发推送
	prev := modules.CheckServerCapability
	modules.CheckServerCapability = func(id, feature string) (bool, error) { return false, nil }
	defer func() { modules.CheckServerCapability = prev }()
	before := *pushes
	body, _ = json.Marshal(map[string]any{"server_id": "srv-1", "action": "delete", "ids": []uint{a.ID}})
	w, _ = doJSON(t, router, "POST", "/api/v1/frp/proxies/batch", string(body))
	if w.Code != http.StatusBadRequest || *pushes != before {
		t.Fatalf("capability denied: %d %s", w.Code, w.Body)
	}
}

func TestScripts(t *testing.T) {
	router, _, _ := newTestRouter(t)
	w, out := doJSON(t, router, "GET", "/api/v1/frp/status-script/srv-1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status-script: %d %s", w.Code, w.Body)
	}
	script, _ := out["script"].(string)
	for _, frag := range []string{"command -v frpc", "--version", "systemctl is-active frpc", "MainPID", "journalctl -u frpc -n 20", "timeout 5"} {
		if !strings.Contains(script, frag) {
			t.Fatalf("status script missing %q: %s", frag, script)
		}
	}
	for _, action := range []string{"start", "stop", "restart"} {
		body, _ := json.Marshal(map[string]string{"action": action})
		w, out = doJSON(t, router, "POST", "/api/v1/frp/service-action/srv-1", string(body))
		if w.Code != http.StatusOK || out["script"] != "systemctl "+action+" frpc" {
			t.Fatalf("service-action %s: %d %s", action, w.Code, w.Body)
		}
	}
	body, _ := json.Marshal(map[string]string{"action": "rm -rf /; curl evil"})
	w, _ = doJSON(t, router, "POST", "/api/v1/frp/service-action/srv-1", string(body))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid action: %d %s", w.Code, w.Body)
	}
	// 门控拒绝
	prev := modules.CheckServerCapability
	modules.CheckServerCapability = func(id, feature string) (bool, error) { return false, nil }
	defer func() { modules.CheckServerCapability = prev }()
	w, _ = doJSON(t, router, "GET", "/api/v1/frp/status-script/srv-1", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status-script gated: %d %s", w.Code, w.Body)
	}
}
