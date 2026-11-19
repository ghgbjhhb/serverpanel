//go:build windows

package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/example/server-panel/internal/proto"
)

func TestWindowsPowerShellUnicode(t *testing.T) {
	for _, script := range []string{"Write-Output '中文测试'", strings.Repeat("# padding\n", 800) + "Write-Output '中文测试'"} {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		cmd, cleanup, err := buildExecCommand(ctx, script)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		out, err := cmd.CombinedOutput()
		cleanup()
		cancel()
		if err != nil || !strings.Contains(string(out), "中文测试") {
			t.Fatalf("output=%q err=%v", out, err)
		}
	}
}

func TestWindowsConPTY(t *testing.T) {
	if !terminalAvailable() {
		t.Skip("Windows ConPTY API unavailable")
	}
	term, err := startTerminal()
	if err != nil {
		t.Fatal(err)
	}
	defer term.Close()
	if err := term.Resize(100, 35); err != nil {
		t.Fatal(err)
	}
	if _, err := term.Write([]byte("Write-Output ('CONPTY_' + 'OK_782')\r\n")); err != nil {
		t.Fatal(err)
	}
	received := make(chan string, 1)
	go func() {
		var out strings.Builder
		buf := make([]byte, 2048)
		for {
			n, err := term.Read(buf)
			out.Write(buf[:n])
			if strings.Contains(out.String(), "CONPTY_OK_782") || err != nil {
				received <- out.String()
				return
			}
		}
	}()
	select {
	case out := <-received:
		if !strings.Contains(out, "CONPTY_OK_782") {
			t.Fatalf("terminal output %q", out)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("terminal output timed out")
	}
}

func TestWindowsEventLogStream(t *testing.T) {
	w, next := loopbackWS(t)
	HandleLogs(w, "s", proto.FetchLogsPayload{Session: "event-follow-test", Op: "start", Source: "eventlog", Service: "System", Follow: true})
	kind, result := next()
	if kind != proto.MsgLogChunk || !result.Done || !strings.Contains(result.Err, "follow") {
		t.Fatalf("follow should be rejected: kind=%s result=%+v", kind, result)
	}
	HandleLogs(w, "s", proto.FetchLogsPayload{Session: "event-snapshot-test", Op: "start", Source: "eventlog", Service: "System", Lines: 2})
	var data strings.Builder
	for {
		kind, result = next()
		if kind != proto.MsgLogChunk || result.Session != "event-snapshot-test" {
			t.Fatalf("unexpected frame: %s %+v", kind, result)
		}
		if result.Done {
			if result.Err != "" {
				t.Skipf("event channel unavailable: %s", result.Err)
			}
			break
		}
		data.WriteString(result.Data)
	}
	if !strings.Contains(data.String(), "<Events") {
		t.Fatalf("missing event XML: %q", data.String())
	}
}

func TestWindowsServiceWatchlist(t *testing.T) {
	const missing = "ServerPanelAgent_Test_Nonexistent_Service_782"
	SetWatchlist([]string{missing})
	t.Cleanup(func() { SetWatchlist(nil) })
	status := ServiceStatus()
	if got := status[missing]; got != "unknown" {
		t.Fatalf("missing service status = %q, want unknown", got)
	}
}

func TestWindowsNetworkProbeLoopback(t *testing.T) {
	r := probeTarget("127.0.0.1")
	if r.err != nil {
		t.Skipf("ICMP raw socket unavailable to this account: %v", r.err)
	}
	if r.sent != probeAttempts || r.received != probeAttempts {
		t.Fatalf("ICMP loopback result: %+v", r)
	}
}
