package frp

import (
	"strings"
	"testing"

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
