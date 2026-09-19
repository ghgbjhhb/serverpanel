package master

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestTokensMetadataRotationRevoke(t *testing.T) {
	a, r, _, session := securityApp(t)
	s := Server{ID: "security-node", Name: "node"}
	if err := a.DB.Create(&s).Error; err != nil {
		t.Fatal(err)
	}
	raw, hash, _ := NewInstallToken()
	original := AgentToken{ServerID: s.ID, TokenHash: hash}
	if err := a.DB.Create(&original).Error; err != nil {
		t.Fatal(err)
	}
	attached := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, req, nil)
		if err != nil {
			return
		}
		a.Hub.Attach(s.ID, conn)
		attached <- conn
	}))
	defer srv.Close()
	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	serverConn := <-attached
	defer serverConn.Close()
	path := "/api/v1/servers/" + s.ID + "/tokens"
	metadata := securityRequest(t, r, "GET", path, session, nil, 200)
	text := fmt.Sprint(metadata)
	if strings.Contains(text, raw) || strings.Contains(text, hash) || strings.Contains(text, "token_hash") {
		t.Fatal("list leaked credentials")
	}
	securityRequest(t, r, "POST", path+"/rotate", session, nil, 400)
	rotated := securityRequest(t, r, "POST", path+"/rotate", session, map[string]bool{"confirm": true}, 200)
	if _, ok := a.Hub.Get(s.ID); !ok {
		t.Fatal("rotation disconnected node")
	}
	var old AgentToken
	a.DB.First(&old, original.ID)
	if old.RevokedAt == nil {
		t.Fatal("old token not revoked")
	}
	var fresh AgentToken
	a.DB.First(&fresh, uint(rotated["id"].(float64)))
	if !CheckToken(rotated["token"].(string), fresh.TokenHash) || CheckToken(raw, fresh.TokenHash) {
		t.Fatal("rotation credential invalid")
	}
	if !strings.Contains(rotated["install_cmd"].(string), rotated["token"].(string)) {
		t.Fatal("missing install credential")
	}
	// An explicit revoke of an old rotated credential must still close its live socket.
	securityRequest(t, r, "POST", fmt.Sprintf("%s/%d/revoke", path, original.ID), session, map[string]bool{"confirm": true}, 200)
	if _, ok := a.Hub.Get(s.ID); ok {
		t.Fatal("revocation left Hub attached")
	}
	_ = client.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := client.ReadMessage(); err == nil {
		t.Fatal("revocation did not close websocket")
	}
}

func TestTokensScopedAndConfirmed(t *testing.T) {
	a, r, _, session := securityApp(t)
	a.DB.Create(&Server{ID: "a"})
	a.DB.Create(&Server{ID: "b"})
	_, hash, _ := NewInstallToken()
	row := AgentToken{ServerID: "a", TokenHash: hash}
	a.DB.Create(&row)
	securityRequest(t, r, "POST", fmt.Sprintf("/api/v1/servers/b/tokens/%d/revoke", row.ID), session, map[string]bool{"confirm": true}, 404)
	securityRequest(t, r, "POST", fmt.Sprintf("/api/v1/servers/a/tokens/%d/revoke", row.ID), session, map[string]bool{"confirm": false}, 400)
	a.DB.First(&row, row.ID)
	if row.RevokedAt != nil {
		t.Fatal("unconfirmed revoke modified token")
	}
	securityRequest(t, r, "POST", "/api/v1/servers/missing/tokens/rotate", session, nil, 404)
}
