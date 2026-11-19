package master

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func TestAgentRegistrationStoresTrustedProxyIP(t *testing.T) {
	app := testApp(t)
	app.Cfg.TrustedProxies = []string{"127.0.0.1", "::1"}
	app.Cfg.AutoUpgrade = false
	server := Server{ID: "node-proxy-ip", Name: "node"}
	if err := app.DB.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	rawToken, hash, err := NewInstallToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := app.DB.Create(&AgentToken{ServerID: server.ID, TokenHash: hash}).Error; err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(app.Router())
	defer httpServer.Close()
	headers := http.Header{"X-Agent-Token": []string{rawToken}, "X-Forwarded-For": []string{"9.9.9.9, 8.8.8.8"}}
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(httpServer.URL, "http")+"/ws/agent?server_id="+server.ID, headers)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.WriteJSON(proto.Envelope{Version: "1", Type: proto.MsgRegister, ServerID: server.ID, Payload: proto.RegisterPayload{HostInfo: proto.HostInfo{OS: "linux"}, AgentVer: proto.AgentVersion}}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var saved Server
		if err := app.DB.First(&saved, "id = ?", server.ID).Error; err == nil && saved.IPv4 == "8.8.8.8" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("registration did not persist the trusted proxy client IP")
}

func TestAgentConnectionIPRespectsTrustedProxies(t *testing.T) {
	cases := []struct {
		name, remote, forwarded, real, want string
		trusted                             []string
	}{
		{"trusted nginx", "127.0.0.1:4321", "8.8.8.8", "", "8.8.8.8", []string{"127.0.0.1"}},
		{"forwarded chain uses nearest untrusted", "127.0.0.1:4321", "9.9.9.9, 8.8.8.8", "", "8.8.8.8", []string{"127.0.0.1"}},
		{"trusted real ip fallback", "127.0.0.1:4321", "", "8.8.8.8", "8.8.8.8", []string{"127.0.0.1"}},
		{"untrusted peer cannot spoof", "1.1.1.1:4321", "8.8.8.8", "8.8.8.8", "1.1.1.1", []string{"127.0.0.1"}},
		{"no proxy configuration ignores headers", "127.0.0.1:4321", "8.8.8.8", "", "127.0.0.1", nil},
		{"trusted IPv6 proxy", "[::1]:4321", "2606:4700:4700::1111", "", "2606:4700:4700::1111", []string{"::1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			engine := gin.New()
			if len(tc.trusted) > 0 {
				if err := engine.SetTrustedProxies(tc.trusted); err != nil {
					t.Fatal(err)
				}
			}
			engine.GET("/", func(c *gin.Context) { c.String(http.StatusOK, agentConnectionIP(c, tc.trusted)) })
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.RemoteAddr = tc.remote
			if tc.forwarded != "" {
				req.Header.Set("X-Forwarded-For", tc.forwarded)
			}
			if tc.real != "" {
				req.Header.Set("X-Real-IP", tc.real)
			}
			resp := httptest.NewRecorder()
			engine.ServeHTTP(resp, req)
			if got := resp.Body.String(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
