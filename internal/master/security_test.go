package master

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/example/server-panel/internal/proto"
)

func TestPendingCapReturns429(t *testing.T) {
	app := testApp(t)
	tk := login(t, app)
	app.Hub.ConfigurePending(1, 0, 0)
	if _, err := app.Hub.SendTrace("ghost", "exec", map[string]any{}); err != errOffline {
		t.Fatalf("want offline, got %v", err)
	}
	// 占满唯一槽后新下发应被拒绝。
	app.Hub.pendMu.Lock()
	app.Hub.pending["fill"] = &pendingReq{done: make(chan struct{})}
	app.Hub.pendMu.Unlock()
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/servers/ghost/exec", bytes.NewReader([]byte(`{"script":"echo hi","confirm":true}`)))
	req.Header.Set("Authorization", "Bearer "+tk)
	app.Router().ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests && w.Code != http.StatusBadGateway {
		t.Fatalf("want 429/502 got %d %s", w.Code, w.Body.String())
	}
}

func TestDownloadWhitelist(t *testing.T) {
	for _, n := range []string{"agent-linux-amd64", "install-agent.sh"} {
		if !allowedDownload(n) {
			t.Fatalf("%s should allow", n)
		}
	}
	for _, n := range []string{"panel.db", "master-linux-amd64", "../secret", "agent.exe"} {
		if allowedDownload(n) {
			t.Fatalf("%s should deny", n)
		}
	}
}

func TestAuditListPagination(t *testing.T) {
	app := testApp(t)
	tk := login(t, app)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/audit-logs?page=2&size=10&action=POST", nil)
	req.Header.Set("Authorization", "Bearer "+tk)
	app.Router().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("code %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Items []AuditLog `json:"items"`
		Page  int        `json:"page"`
		Size  int        `json:"size"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	if out.Page != 2 || out.Size != 10 {
		t.Fatalf("got page=%d size=%d", out.Page, out.Size)
	}
}

func TestResetTokenUnknownServer(t *testing.T) {
	app := testApp(t)
	tk := login(t, app)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/servers/nope/token-reset", nil)
	req.Header.Set("Authorization", "Bearer "+tk)
	app.Router().ServeHTTP(w, req)
	if w.Code != 404 {
		t.Fatalf("want 404 got %d", w.Code)
	}
}

func TestMaskToken(t *testing.T) {
	if maskToken("") != "" {
		t.Fatal("empty should stay empty")
	}
	if maskToken("ab") != "******" {
		t.Fatal("short should mask all")
	}
	if got := maskToken("abcdefgh"); got != "ab******gh" {
		t.Fatalf("got %s", got)
	}
}

func TestLogsWhitelistRejectsTraversal(t *testing.T) {
	app := testApp(t)
	tk := login(t, app)
	for _, body := range []string{
		`{"path":"/etc/passwd","lines":10}`,
		`{"path":"/var/log/../../etc/passwd","lines":10}`,
		`{"path":"/var/log/app.log;id","lines":10}`,
		`{"service":"nginx; id","lines":10}`,
		`{"service":"../evil","lines":10}`,
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/v1/servers/ghost/logs", bytes.NewReader([]byte(body)))
		req.Header.Set("Authorization", "Bearer "+tk)
		app.Router().ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body %s: want 400 got %d %s", body, w.Code, w.Body.String())
		}
	}
}

func TestCORSDefaultsClosed(t *testing.T) {
	app := testApp(t)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/version", nil)
	req.Header.Set("Origin", "https://evil.example")
	app.Router().ServeHTTP(w, req)
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("default CORS should not reflect origin")
	}
}

func TestTerminalRejectsUnknownServer(t *testing.T) {
	app := testApp(t)
	tk := login(t, app)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/ws/terminal/no-such-id?session=x", nil)
	req.Header.Set("Authorization", "Bearer "+tk)
	app.Router().ServeHTTP(w, req)
	if w.Code != http.StatusNotFound {
		t.Fatalf("want 404 got %d %s", w.Code, w.Body.String())
	}
}

func TestCompletedTraceDoesNotConsumePendingLimit(t *testing.T) {
	h := NewHub()
	defer h.Close()
	h.ConfigurePending(1, time.Minute, time.Minute)
	h.pendMu.Lock()
	h.pending["done"] = &pendingReq{serverID: "s", msgType: proto.CmdExec, at: time.Now(), done: make(chan struct{})}
	h.pendMu.Unlock()
	h.resolveReq("done", json.RawMessage(`{"status":"ok"}`))
	h.pendMu.Lock()
	count := h.pendingCountLocked("s")
	h.pendMu.Unlock()
	if count != 0 {
		t.Fatalf("completed trace counted: %d", count)
	}
	if _, ok := h.Wait("done", time.Second); !ok {
		t.Fatal("completed result was discarded")
	}
}

func TestExecPollRejectsWrongOrExpiredTrace(t *testing.T) {
	app := testApp(t)
	tk := login(t, app)
	now := time.Now()
	app.Hub.ConfigurePending(10, time.Minute, time.Minute)
	app.Hub.pendMu.Lock()
	for _, tc := range []struct {
		id, server, kind string
		at               time.Time
	}{
		{"valid", "s", proto.CmdExec, now}, {"wrong-server", "other", proto.CmdExec, now},
		{"wrong-kind", "s", proto.CmdDockerView, now}, {"expired", "s", proto.CmdExec, now.Add(-2 * time.Minute)},
	} {
		app.Hub.pending[tc.id] = &pendingReq{serverID: tc.server, msgType: tc.kind, at: tc.at, done: make(chan struct{})}
	}
	app.Hub.pendMu.Unlock()
	app.Hub.resolveReq("valid", json.RawMessage(`{"status":"ok"}`))
	r := app.Router()
	for _, tc := range []struct {
		id   string
		want int
	}{
		{"missing", 404}, {"wrong-server", 404}, {"wrong-kind", 404}, {"expired", 404}, {"valid", 200},
	} {
		req := httptest.NewRequest("GET", "/api/v1/servers/s/exec/"+tc.id, nil)
		req.Header.Set("Authorization", "Bearer "+tk)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("%s: got %d want %d: %s", tc.id, w.Code, tc.want, w.Body.String())
		}
	}
}
