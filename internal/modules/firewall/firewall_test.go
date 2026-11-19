package firewall

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/example/server-panel/internal/modules"
	"github.com/example/server-panel/internal/modules/frp"
	"github.com/example/server-panel/internal/modules/realm"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestConfigurationCapabilityBeforeSave(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "rules.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	mfw, mrealm, mfrp := New(db), realm.New(db), frp.New(db)
	oldFirewall, oldRealm, oldFRP := Sender, realm.Sender, frp.Sender
	t.Cleanup(func() { Sender, realm.Sender, frp.Sender = oldFirewall, oldRealm, oldFRP })
	pushes := 0
	Sender = func(string, []Rule) error { pushes++; return errors.New("agent offline") }
	realm.Sender = func(string, []realm.Rule) error { pushes++; return errors.New("agent offline") }
	frp.Sender = func(string, string) error { pushes++; return errors.New("agent offline") }
	router := gin.New()
	group := router.Group("/api/v1")
	mfw.RegisterRoutes(group)
	mrealm.RegisterRoutes(group)
	mfrp.RegisterRoutes(group)
	prev := modules.CheckServerCapability
	t.Cleanup(func() { modules.CheckServerCapability = prev })
	modules.CheckServerCapability = func(id, feature string) (bool, error) {
		if id == "error" {
			return false, errors.New("db unavailable")
		}
		return id != "windows", nil
	}
	fw := Rule{ServerID: "windows", Protocol: "tcp", PortStart: 80, PortEnd: 80, Action: "allow", Source: "0.0.0.0/0", Enabled: true}
	rr := realm.Rule{ServerID: "windows", Protocol: "tcp", ListenAddr: "127.0.0.1:80", RemoteAddr: "127.0.0.1:8080", Enabled: true}
	proxy := frp.Proxy{ServerID: "windows", Name: "before", Type: "tcp", LocalPort: 80}
	for _, record := range []any{&fw, &rr, &proxy} {
		if err := db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct{ method, path, body, feature string }{
		{"POST", "/api/v1/servers/windows/firewall/rules", `{"protocol":"tcp","port_start":80,"port_end":80,"action":"allow"}`, "firewall.linux.v1"},
		{"PUT", fmt.Sprintf("/api/v1/servers/windows/firewall/rules/%d", fw.ID), `{"protocol":"udp","port_start":81,"port_end":81,"action":"deny"}`, "firewall.linux.v1"},
		{"DELETE", fmt.Sprintf("/api/v1/servers/windows/firewall/rules/%d", fw.ID), "", "firewall.linux.v1"},
		{"POST", "/api/v1/servers/windows/firewall/reload", "", "firewall.linux.v1"},
		{"POST", "/api/v1/servers/windows/realm/rules", `{"listen_addr":"127.0.0.1:80","remote_addr":"127.0.0.1:8080"}`, "realm.linux.v1"},
		{"PUT", fmt.Sprintf("/api/v1/servers/windows/realm/rules/%d", rr.ID), `{"protocol":"udp","listen_addr":"127.0.0.1:81","remote_addr":"127.0.0.1:8081"}`, "realm.linux.v1"},
		{"DELETE", fmt.Sprintf("/api/v1/servers/windows/realm/rules/%d", rr.ID), "", "realm.linux.v1"},
		{"POST", "/api/v1/frp/proxies", `{"server_id":"windows","local_port":80}`, "frp.linux.v1"},
		{"PUT", fmt.Sprintf("/api/v1/frp/proxies/%d", proxy.ID), `{"name":"after","local_port":81}`, "frp.linux.v1"},
		{"DELETE", fmt.Sprintf("/api/v1/frp/proxies/%d", proxy.ID), "", "frp.linux.v1"},
		{"POST", "/api/v1/frp/push/windows", "", "frp.linux.v1"},
	}
	for _, tc := range cases {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			seenID, seenFeature := "", ""
			modules.CheckServerCapability = func(id, feature string) (bool, error) { seenID, seenFeature = id, feature; return false, nil }
			w := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(w, req)
			var body map[string]any
			_ = json.Unmarshal(w.Body.Bytes(), &body)
			if w.Code != http.StatusBadRequest || body["code"] != "unsupported" || seenID != "windows" || seenFeature != tc.feature {
				t.Fatalf("status=%d body=%s check=%s/%s", w.Code, w.Body, seenID, seenFeature)
			}
		})
	}
	if pushes != 0 {
		t.Fatalf("denied requests sent %d snapshots", pushes)
	}
	var fwCount, realmCount, frpCount int64
	db.Model(&Rule{}).Count(&fwCount)
	db.Model(&realm.Rule{}).Count(&realmCount)
	db.Model(&frp.Proxy{}).Count(&frpCount)
	if fwCount != 1 || realmCount != 1 || frpCount != 1 {
		t.Fatalf("denied requests changed row counts: %d %d %d", fwCount, realmCount, frpCount)
	}
	var fwAfter Rule
	var rrAfter realm.Rule
	var proxyAfter frp.Proxy
	db.First(&fwAfter, fw.ID)
	db.First(&rrAfter, rr.ID)
	db.First(&proxyAfter, proxy.ID)
	if fwAfter.Protocol != "tcp" || rrAfter.Protocol != "tcp" || proxyAfter.Name != "before" {
		t.Fatal("denied update changed stored configuration")
	}

	modules.CheckServerCapability = func(id, feature string) (bool, error) {
		if id == "error" {
			return false, errors.New("db unavailable")
		}
		return true, nil
	}
	for _, tc := range []struct{ path, body string }{
		{"/api/v1/servers/linux/firewall/rules", `{"protocol":"tcp","port_start":80,"port_end":80,"action":"allow"}`},
		{"/api/v1/servers/linux/realm/rules", `{"listen_addr":"127.0.0.1:80","remote_addr":"127.0.0.1:8080"}`},
		{"/api/v1/frp/proxies", `{"server_id":"linux","local_port":80}`},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", tc.path, bytes.NewBufferString(tc.body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("offline Linux: %s: %d %s", tc.path, w.Code, w.Body)
		}
	}
	if pushes != 3 {
		t.Fatalf("offline Linux should attempt three pushes, got %d", pushes)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/servers/error/firewall/rules", bytes.NewBufferString(`{"protocol":"tcp","port_start":80,"port_end":80,"action":"allow"}`))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("capability lookup error: %d %s", w.Code, w.Body)
	}
}

func TestValidateSource(t *testing.T) {
	for _, s := range []string{"", "any", "0.0.0.0/0", "::/0", "1.2.3.4", "10.0.0.0/8", "2001:db8::/32"} {
		r := &Rule{Protocol: "tcp", PortStart: 80, PortEnd: 80, Action: "allow", Source: s}
		if err := Validate(r); err != nil {
			t.Fatalf("source %q should pass: %v", s, err)
		}
	}
	for _, s := range []string{"evil; rm -rf /", "1.2.3.999", "10.0.0.0/99", "abc"} {
		r := &Rule{Protocol: "tcp", PortStart: 80, PortEnd: 80, Action: "allow", Source: s}
		if err := Validate(r); err == nil {
			t.Fatalf("source %q should fail", s)
		}
	}
}
