package master

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// fileOpTestHarness 建立一条假 Agent WebSocket：收到命令后立刻回 ok，
// 并把 payload 原样送进 channel 供断言。
type fileOpTestHarness struct {
	app      *App
	router   *gin.Engine
	token    string
	serverID string
	received chan proto.FileOpPayload
}

func newFileOpTestHarness(t *testing.T) *fileOpTestHarness {
	t.Helper()
	app := testApp(t)
	token := login(t, app)
	router := app.Router()
	serverID := "fileop-test-server"
	if err := app.DB.Create(&Server{ID: serverID, AgentVersion: "0.8.7", Status: "online"}).Error; err != nil {
		t.Fatal(err)
	}

	received := make(chan proto.FileOpPayload, 32)
	up := websocket.Upgrader{}
	wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			var env struct {
				Type    string              `json:"type"`
				TraceID string              `json:"trace_id"`
				Payload proto.FileOpPayload `json:"payload"`
			}
			if err := conn.ReadJSON(&env); err != nil {
				return
			}
			received <- env.Payload
			reply, _ := json.Marshal(proto.FileOpResultPayload{Status: "ok"})
			app.Hub.Resolve(env.TraceID, reply)
		}
	}))
	t.Cleanup(wsServer.Close)
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	app.Hub.agents[serverID] = &AgentConn{
		ServerID: serverID, Conn: conn,
		features:         map[string]bool{capabilitySet: true, "file_ops.v1": true},
		awaitingRegister: false,
	}
	return &fileOpTestHarness{app: app, router: router, token: token, serverID: serverID, received: received}
}

func (h *fileOpTestHarness) do(t *testing.T, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/api/v1/servers/"+h.serverID+path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+h.token)
	h.router.ServeHTTP(w, req)
	return w
}

func (h *fileOpTestHarness) expectPayload(t *testing.T) proto.FileOpPayload {
	t.Helper()
	select {
	case p := <-h.received:
		return p
	case <-time.After(2 * time.Second):
		t.Fatal("agent did not receive file op")
		return proto.FileOpPayload{}
	}
}

func TestFileOpChunkReadValidation(t *testing.T) {
	h := newFileOpTestHarness(t)
	cases := []struct {
		name  string
		query string
	}{
		{"negative offset", "?path=/tmp/a&offset=-1"},
		{"bad offset", "?path=/tmp/a&offset=abc"},
		{"zero length", "?path=/tmp/a&length=0"},
		{"over 4MiB", "?path=/tmp/a&length=4194305"},
		{"missing path", "?offset=0&length=10"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := h.do(t, http.MethodGet, "/files/chunk"+tc.query, "")
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
			}
		})
	}
	// 合法请求：offset/length 完整透传。
	w := h.do(t, http.MethodGet, "/files/chunk?path=/tmp/a&offset=4096&length=2048", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	p := h.expectPayload(t)
	if p.Op != "read_chunk" || p.Path != "/tmp/a" || p.Offset != 4096 || p.Length != 2048 {
		t.Fatalf("payload mismatch: %+v", p)
	}
	// 默认 length = 1 MiB。
	w = h.do(t, http.MethodGet, "/files/chunk?path=/tmp/a", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	p = h.expectPayload(t)
	if p.Length != 1<<20 {
		t.Fatalf("default length mismatch: %+v", p)
	}
}

func TestFileOpChunkWriteValidation(t *testing.T) {
	h := newFileOpTestHarness(t)
	content := base64.StdEncoding.EncodeToString([]byte("ok"))
	cases := []struct {
		name string
		body string
	}{
		{"negative offset", `{"path":"/tmp/a","offset":-1,"content_b64":"` + content + `"}`},
		{"invalid base64", `{"path":"/tmp/a","offset":0,"content_b64":"!!!"}`},
		{"empty path", `{"path":"","offset":0,"content_b64":"` + content + `"}`},
		{"invalid mode", `{"path":"/tmp/a","offset":0,"content_b64":"` + content + `","mode":"0999"}`},
		{"over 4MiB", `{"path":"/tmp/a","offset":0,"content_b64":"` + base64.StdEncoding.EncodeToString(make([]byte, 4<<20+1)) + `"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := h.do(t, http.MethodPut, "/files/chunk", tc.body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
			}
		})
	}
	// 合法请求：offset/mode/content 完整透传。
	w := h.do(t, http.MethodPut, "/files/chunk", `{"path":"/tmp/a","offset":8192,"content_b64":"`+content+`","mode":"0644"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	p := h.expectPayload(t)
	if p.Op != "write_at" || p.Path != "/tmp/a" || p.Offset != 8192 || p.ContentB64 != content || p.Mode != 0644 {
		t.Fatalf("payload mismatch: %+v", p)
	}
}

func TestFileOpChmodModeValidation(t *testing.T) {
	h := newFileOpTestHarness(t)
	for _, mode := range []string{`"0999"`, `"12"`, `"12345"`, `"7777"`, `999`, `"abc"`, `"0755 "`} {
		w := h.do(t, http.MethodPost, "/files/chmod", `{"path":"/tmp/a","mode":`+mode+`}`)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("mode %s: expected 400, got %d: %s", mode, w.Code, w.Body.String())
		}
	}
	for _, tc := range []struct {
		mode string
		want uint32
	}{
		{`"0644"`, 0644},
		{`"755"`, 0755},
		{`"0777"`, 0777},
	} {
		w := h.do(t, http.MethodPost, "/files/chmod", `{"path":"/tmp/a","mode":`+tc.mode+`}`)
		if w.Code != http.StatusOK {
			t.Fatalf("mode %s: expected 200, got %d: %s", tc.mode, w.Code, w.Body.String())
		}
		p := h.expectPayload(t)
		if p.Op != "chmod" || p.Mode != tc.want || p.Path != "/tmp/a" {
			t.Fatalf("mode %s payload mismatch: %+v", tc.mode, p)
		}
	}
}

func TestFileOpNativeRoutesPayload(t *testing.T) {
	h := newFileOpTestHarness(t)
	cases := []struct {
		method string
		route  string
		body   string
		op     string
		path   string
		path2  string
	}{
		{http.MethodPost, "/files/stat", `{"path":"/tmp/s"}`, "stat", "/tmp/s", ""},
		{http.MethodPost, "/files/hash", `{"path":"/tmp/h"}`, "hash", "/tmp/h", ""},
		{http.MethodPost, "/files/replace", `{"src":"/tmp/tmp","dst":"/tmp/final"}`, "replace", "/tmp/tmp", "/tmp/final"},
	}
	for _, tc := range cases {
		t.Run(tc.op, func(t *testing.T) {
			w := h.do(t, tc.method, tc.route, tc.body)
			if w.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
			}
			p := h.expectPayload(t)
			if p.Op != tc.op || p.Path != tc.path || p.Path2 != tc.path2 {
				t.Fatalf("payload mismatch: %+v", p)
			}
		})
	}
	// replace 参数校验。
	for _, body := range []string{`{"src":"","dst":"/tmp/final"}`, `{"src":"/tmp/tmp","dst":""}`, `{}`} {
		if w := h.do(t, http.MethodPost, "/files/replace", body); w.Code != http.StatusBadRequest {
			t.Fatalf("replace %s: expected 400, got %d", body, w.Code)
		}
	}
}
