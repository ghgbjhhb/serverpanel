package master

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

func TestWindowsServiceControlAPI(t *testing.T) {
	app := testApp(t)
	token := login(t, app)
	server := Server{ID: "win-service-test", OS: "windows", AgentFeatures: `["capabilities.v1","service_control.windows.v1"]`}
	if err := app.DB.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	router := app.Router()
	post := func(body string, auth bool) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/v1/servers/"+server.ID+"/service-control", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		if auth {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		router.ServeHTTP(w, req)
		return w
	}
	if w := post(`{"name":"Spooler","action":"stop","confirm":true}`, false); w.Code != http.StatusUnauthorized {
		t.Fatalf("missing auth: %d %s", w.Code, w.Body.String())
	}
	for _, body := range []string{
		`{"name":"Spooler","action":"stop"}`,
		`{"name":"Spooler","action":"delete","confirm":true}`,
		`{"name":"bad\\\\name","action":"start","confirm":true}`,
	} {
		if w := post(body, true); w.Code != http.StatusBadRequest {
			t.Fatalf("invalid request %s: %d %s", body, w.Code, w.Body.String())
		}
	}
	// A persisted capability alone does not make an offline node executable.
	if w := post(`{"name":"Spooler","action":"start","confirm":true}`, true); w.Code != http.StatusBadGateway {
		t.Fatalf("offline: %d %s", w.Code, w.Body.String())
	}

	received := make(chan proto.Envelope, 1)
	up := websocket.Upgrader{}
	wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var env proto.Envelope
		if err := conn.ReadJSON(&env); err != nil {
			return
		}
		received <- env
		result, _ := json.Marshal(proto.WindowsServiceControlResult{Status: "accepted"})
		app.Hub.Resolve(env.TraceID, result)
	}))
	defer wsServer.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	app.Hub.agents[server.ID] = &AgentConn{ServerID: server.ID, Conn: conn, osName: "windows", features: map[string]bool{capabilitySet: true, "service_control.windows.v1": true}}
	w := post(`{"name":"Spooler","action":"restart","confirm":true}`, true)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"accepted"`) {
		t.Fatalf("accepted: %d %s", w.Code, w.Body.String())
	}
	select {
	case env := <-received:
		if env.Type != proto.CmdWindowsServiceControl || env.TraceID == "" {
			t.Fatalf("unexpected command: %#v", env)
		}
	case <-time.After(time.Second):
		t.Fatal("agent did not receive command")
	}
	var audit AuditLog
	if err := app.DB.Where("action LIKE ?", "%/service-control").Order("id DESC").First(&audit).Error; err != nil {
		t.Fatal(err)
	}
	if audit.Detail != "windows service restart Spooler" {
		t.Fatalf("audit detail %q", audit.Detail)
	}
}

func TestWindowsServiceControlRequiresExplicitCapability(t *testing.T) {
	for _, ac := range []*AgentConn{
		{osName: "windows", features: map[string]bool{}},
		{osName: "windows", features: map[string]bool{capabilitySet: true}},
		{osName: "linux", features: map[string]bool{capabilitySet: true, "service_control.windows.v1": true}},
	} {
		if err := ac.commandAllowedLocked(proto.CmdWindowsServiceControl); err == nil {
			t.Fatalf("unsafe connection accepted: %#v", ac)
		}
	}
}
