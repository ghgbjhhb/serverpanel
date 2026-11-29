package agent

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

func TestParseSSListening(t *testing.T) {
	out := `Netid  State   Recv-Q Send-Q Local Address:Port   Peer Address:Port Process
LISTEN 0       128          0.0.0.0:22            0.0.0.0:*     users:(("sshd",pid=1234,fd=3))
LISTEN 0       128             [::]:80               [::]:*     users:(("nginx",pid=5678,fd=6))
LISTEN 0       128          127.0.0.1:5432          0.0.0.0:*
ESTAB  0       0          192.168.1.2:4567       1.2.3.4:80
LISTEN 0       128          bad-address           0.0.0.0:*`
	got := parseSSListening(out)
	if len(got) != 3 {
		t.Fatalf("expected 3 listening entries, got %d: %+v", len(got), got)
	}
	// 我期望第一个是 tcp/22,第二个 tcp6/80,第三个 tcp/5432(无进程)。
	if got[0].Port != 22 || got[0].Protocol != "tcp" || got[0].PID != 1234 || got[0].Process != "sshd" {
		t.Errorf("entry 0 mismatch: %+v", got[0])
	}
	if got[1].Port != 80 || got[1].Protocol != "tcp6" || got[1].Process != "nginx" {
		t.Errorf("entry 1 mismatch: %+v", got[1])
	}
	if got[2].Port != 5432 || got[2].PID != 0 || got[2].Process != "" {
		t.Errorf("entry 2 mismatch: %+v", got[2])
	}
	if len(parseSSListening("")) != 0 {
		t.Fatal("empty output should yield no entries")
	}
}

// TestBuildSortedDirEntriesSymlink 验证软链接被正确标记并读出 LinkTarget。
func TestBuildSortedDirEntriesSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target.txt")
	if err := os.WriteFile(target, []byte("hi"), 0644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.txt")
	if err := os.Symlink("target.txt", link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	// 指向目录的软链接也应保持 IsSymlink=true。
	subDir := filepath.Join(dir, "sub")
	if err := os.Mkdir(subDir, 0755); err != nil {
		t.Fatal(err)
	}
	dirLink := filepath.Join(dir, "linkdir")
	if err := os.Symlink("sub", dirLink); err != nil {
		t.Fatal(err)
	}

	items, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := buildSortedDirEntriesIn(items, dir, true)
	found := map[string]proto.FileEntry{}
	for _, e := range entries {
		found[e.Name] = e
	}
	if e := found["link.txt"]; !e.IsSymlink || e.LinkTarget != "target.txt" {
		t.Errorf("file symlink mismatch: %+v", e)
	}
	if e := found["linkdir"]; !e.IsSymlink || e.LinkTarget != "sub" {
		t.Errorf("dir symlink mismatch: %+v", e)
	}
	if e := found["target.txt"]; e.IsSymlink {
		t.Errorf("regular file wrongly marked as symlink: %+v", e)
	}
}

func TestInspectHostReturnsKernelAndNICs(t *testing.T) {
	res := InspectHost()
	if res.Kernel == "" {
		t.Error("expected non-empty Kernel")
	}
	if res.Hostname == "" || res.OS == "" || res.Platform == "" {
		t.Errorf("expected static host fields populated: %+v", res)
	}
	if res.ObservedAt == "" {
		t.Error("expected ObservedAt timestamp")
	}
	// 本机至少应有一张非 loopback 网卡（Windows/Linux 通用）。
	if len(res.NICs) == 0 {
		t.Error("expected at least one non-loopback NIC")
	}
	for _, nic := range res.NICs {
		if len(nic.Addrs) == 0 {
			t.Errorf("NIC %q has no addresses", nic.Name)
		}
	}
	// 端口列表按端口升序去重。
	for i := 1; i < len(res.Ports); i++ {
		if res.Ports[i-1].Port > res.Ports[i].Port {
			t.Fatalf("ports not sorted: %+v", res.Ports)
		}
	}
}

// TestHandleNetDialSuccess 对本地 net.Listen 拨测成功并经 WS 回执。
func TestHandleNetDialSuccess(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr := ln.Addr().String()

	w, next := netDialLoopbackWS(t)
	go HandleNetDial(w, "srv-1", "trace-dial-ok", proto.NetDialPayload{
		Network: "tcp", Address: addr, TimeoutMS: 2000,
	})
	typ, payload := next()
	if typ != proto.MsgNetDialResult {
		t.Fatalf("unexpected message type: %s", typ)
	}
	if !payload.OK {
		t.Fatalf("dial to local listener failed: %+v", payload)
	}
	if payload.LatencyMS < 0 {
		t.Errorf("negative latency: %+v", payload)
	}
}

// TestHandleNetDialRejectsInvalid 验证非法协议/地址/端口被拦截。
func TestHandleNetDialRejectsInvalid(t *testing.T) {
	cases := []proto.NetDialPayload{
		{Network: "udp", Address: "127.0.0.1:80"},
		{Network: "tcp", Address: "not-a-host-port"},
		{Network: "tcp", Address: "127.0.0.1:0"},
		{Network: "tcp", Address: "127.0.0.1:70000"},
	}
	for _, tc := range cases {
		got := doNetDial(tc)
		if got.OK {
			t.Errorf("expected rejection for %+v, got %+v", tc, got)
		}
		if got.Error == "" {
			t.Errorf("expected error text for %+v", tc)
		}
	}
}

func TestHandleNetDialTimeoutClamp(t *testing.T) {
	// 超时钳位通过成功用例间接验证：即使传入超大超时也不 panic。
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := doNetDial(proto.NetDialPayload{Network: "tcp", Address: ln.Addr().String(), TimeoutMS: 999999})
	if !got.OK {
		t.Fatalf("clamped-timeout dial failed: %+v", got)
	}
}

// netDialLoopbackWS 起本地 WS 对端，返回 Agent 侧 wsConn + Master 侧读帧函数。
func netDialLoopbackWS(t *testing.T) (*wsConn, func() (string, proto.NetDialResult)) {
	t.Helper()
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	frames := make(chan []byte, 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			_, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			frames <- msg
		}
	}))
	t.Cleanup(srv.Close)
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	c, _, err := dialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	next := func() (string, proto.NetDialResult) {
		t.Helper()
		select {
		case msg := <-frames:
			var env struct {
				Type string `json:"type"`
				Payload proto.NetDialResult `json:"payload"`
			}
			if err := json.Unmarshal(msg, &env); err != nil {
				t.Fatalf("bad frame: %v", err)
			}
			return env.Type, env.Payload
		case <-time.After(5 * time.Second):
			t.Fatal("timeout waiting net dial frame")
			return "", proto.NetDialResult{}
		}
	}
	return newWS(c), next
}
