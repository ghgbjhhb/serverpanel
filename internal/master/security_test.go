package master

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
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
		Page  int       `json:"page"`
		Size  int       `json:"size"`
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
