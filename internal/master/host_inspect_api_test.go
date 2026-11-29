package master

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/example/server-panel/internal/proto"
)

func hostInspectRequest(t *testing.T, app *App, token, serverID, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1/servers/"+serverID+path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	app.Router().ServeHTTP(w, req)
	return w
}

func TestHandlePowerOpRejectsMissingConfirm(t *testing.T) {
	app := testApp(t)
	token := login(t, app)
	if err := app.DB.Create(&Server{ID: "power-no-confirm", AgentVersion: "9.0.0", Status: "online"}).Error; err != nil {
		t.Fatal(err)
	}
	w := hostInspectRequest(t, app, token, "power-no-confirm", "POST", "/power", `{"action":"reboot"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("missing confirm: status=%d body=%s", w.Code, w.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != "confirmation_required" {
		t.Fatalf("missing confirm code: %s", w.Body)
	}
}

func TestHandlePowerOpRejectsInvalidAction(t *testing.T) {
	app := testApp(t)
	token := login(t, app)
	if err := app.DB.Create(&Server{ID: "power-bad-action", AgentVersion: "9.0.0", Status: "online"}).Error; err != nil {
		t.Fatal(err)
	}
	// 即使 confirm=true，非法 action 也必须在下发前拦截。
	w := hostInspectRequest(t, app, token, "power-bad-action", "POST", "/power", `{"action":"rm -rf /","confirm":true}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("invalid action: status=%d body=%s", w.Code, w.Body)
	}
}

func TestHandleHostInspectUnsupportedAgent(t *testing.T) {
	app := testApp(t)
	token := login(t, app)
	// 旧 Agent：声明 capabilities.v1 但不含 host_inspect.v1，
	// SendTrace 返回 errUnsupported，handler 应返回 200 {"supported":false}。
	if err := app.DB.Create(&Server{ID: "inspect-legacy", AgentVersion: "0.8.7", AgentFeatures: `["capabilities.v1"]`, Status: "online"}).Error; err != nil {
		t.Fatal(err)
	}
	app.Hub.agents["inspect-legacy"] = &AgentConn{
		ServerID:         "inspect-legacy",
		features:         map[string]bool{capabilitySet: true},
		awaitingRegister: false,
	}
	w := hostInspectRequest(t, app, token, "inspect-legacy", "GET", "/host-inspect", "")
	if w.Code != http.StatusOK {
		t.Fatalf("legacy agent: status=%d body=%s", w.Code, w.Body)
	}
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["supported"] != false {
		t.Fatalf("legacy agent should report supported:false: %s", w.Body)
	}
	if len(app.Hub.pending) != 0 {
		t.Fatal("rejected trace leaked pending slot")
	}
}

// 确保协议常量在本包测试中被引用，防止协议漂移时测试静默通过。
var _ = proto.CmdHostInspect
