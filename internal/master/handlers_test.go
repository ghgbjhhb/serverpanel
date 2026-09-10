package master

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/example/server-panel/internal/modules"
	"github.com/example/server-panel/internal/modules/firewall"
	"github.com/example/server-panel/internal/modules/frp"
	"github.com/example/server-panel/internal/modules/realm"
)

func testApp(t *testing.T) *App {
	t.Helper()
	db, err := OpenDB("file::memory:?cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.JWTSecret = "test-secret"
	modules.Reset()
	modules.Register(firewall.New(db))
	modules.Register(realm.New(db))
	modules.Register(frp.New(db))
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
