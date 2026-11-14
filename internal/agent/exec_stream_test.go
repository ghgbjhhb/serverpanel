package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

// loopbackWS 起一个本地 WS 对端，返回 Agent 侧可写的 wsConn + Master 侧读帧函数。
func loopbackWS(t *testing.T) (*wsConn, func() (string, proto.ExecChunkPayload)) {
	t.Helper()
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	frames := make(chan []byte, 64)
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
	next := func() (string, proto.ExecChunkPayload) {
		t.Helper()
		select {
		case msg := <-frames:
			var env struct {
				Type    string               `json:"type"`
				Payload proto.ExecChunkPayload `json:"payload"`
			}
			if err := json.Unmarshal(msg, &env); err != nil {
				t.Fatalf("bad frame: %v", err)
			}
			return env.Type, env.Payload
		case <-time.After(15 * time.Second):
			t.Fatal("timeout waiting exec frame")
			return "", proto.ExecChunkPayload{}
		}
	}
	return newWS(c), next
}

// TestExecStreamEcho 真跑一条命令：分块回 data，最后一块 done + exit 0。
func TestExecStreamEcho(t *testing.T) {
	w, next := loopbackWS(t)
	sess := "share-test01"
	HandleExecStream(w, "s1", proto.ExecStreamPayload{Session: sess, Op: "start", Script: "echo hello-stream"})
	var got strings.Builder
	for {
		typ, p := next()
		if typ != proto.MsgExecChunk || p.Session != sess {
			t.Fatalf("unexpected frame %q %+v", typ, p)
		}
		if p.Done {
			if p.Exit != 0 {
				t.Fatalf("exit=%d err=%q", p.Exit, p.Err)
			}
			break
		}
		got.WriteString(p.Data)
	}
	if !strings.Contains(got.String(), "hello-stream") {
		t.Fatalf("output missing marker: %q", got.String())
	}
}

// TestExecStreamFail 非零退出：done 帧带退出码（bash/cmd 均支持 exit N）。
func TestExecStreamFail(t *testing.T) {
	w, next := loopbackWS(t)
	sess := "share-test02"
	HandleExecStream(w, "s1", proto.ExecStreamPayload{Session: sess, Op: "start", Script: "exit 3"})
	for {
		_, p := next()
		if p.Done {
			if p.Exit != 3 {
				t.Fatalf("exit=%d want 3 (err=%q)", p.Exit, p.Err)
			}
			return
		}
	}
}

// TestExecStreamInvalid 空脚本直接回 done+err，不起进程、不泄漏会话。
func TestExecStreamInvalid(t *testing.T) {
	w, next := loopbackWS(t)
	HandleExecStream(w, "s1", proto.ExecStreamPayload{Session: "share-test03", Op: "start", Script: ""})
	typ, p := next()
	if typ != proto.MsgExecChunk || !p.Done || p.Err == "" {
		t.Fatalf("want done+err frame, got %q %+v", typ, p)
	}
	execStreamsMu.Lock()
	n := len(execStreams)
	execStreamsMu.Unlock()
	if n != 0 {
		t.Fatalf("stream leaked: %d", n)
	}
}

// TestExecStreamStop stop 未知/非法会话必须安全无 panic。
func TestExecStreamStopSafe(t *testing.T) {
	HandleExecStream(nil, "s1", proto.ExecStreamPayload{Session: "no-such", Op: "stop"})
	HandleExecStream(nil, "s1", proto.ExecStreamPayload{Session: "../x", Op: "stop"})
	HandleExecStream(nil, "s1", proto.ExecStreamPayload{Session: "", Op: "start", Script: "echo x"})
}

func TestBuildExecStreamCmd(t *testing.T) {
	cmd, cleanup, err := buildExecCommand(context.Background(), "echo hi")
	if err != nil { t.Fatal(err) }
	defer cleanup()
	joined := strings.Join(append([]string{cmd.Path}, cmd.Args...), " ")
	if runtime.GOOS == "windows" {
		if !strings.Contains(joined, "cmd") {
			t.Fatalf("windows cmd missing: %s", joined)
		}
	} else if !strings.Contains(joined, "bash") {
		t.Fatalf("bash missing: %s", joined)
	}
}

// TestExecStreamOrder stdout/stderr 必须按进程真实写入顺序到达（单管道合流）。
func TestExecStreamOrder(t *testing.T) {
	w, next := loopbackWS(t)
	script := "echo out1; echo err1 >&2; echo out2"
	if runtime.GOOS == "windows" {
		script = "echo out1& echo err1 1>&2& echo out2"
	}
	sess := "share-order01"
	HandleExecStream(w, "s1", proto.ExecStreamPayload{Session: sess, Op: "start", Script: script})
	var got strings.Builder
	lastSeq := 0
	for {
		_, p := next()
		if p.Session != sess {
			t.Fatalf("wrong session %+v", p)
		}
		if p.Done {
			break
		}
		if p.Seq <= lastSeq {
			t.Fatalf("seq not monotonic: %d after %d", p.Seq, lastSeq)
		}
		lastSeq = p.Seq
		got.WriteString(p.Data)
	}
	s := got.String()
	i1, ie, i2 := strings.Index(s, "out1"), strings.Index(s, "err1"), strings.Index(s, "out2")
	if i1 < 0 || ie < 0 || i2 < 0 || !(i1 < ie && ie < i2) {
		t.Fatalf("order broken: %q", s)
	}
}

// bigOutputScript 回吐约 600KB 的命令：linux 用 coreutils，
// windows 用 cmd 自带 for（避开 cmd 引用转义坑和外部依赖），都没有就 ""。
func bigOutputScript() string {
	if runtime.GOOS == "windows" {
		return "for /L %i in (1,1,80) do @echo " + strings.Repeat("A", 8100)
	}
	if _, err := exec.LookPath("yes"); err != nil {
		return ""
	}
	if _, err := exec.LookPath("head"); err != nil {
		return ""
	}
	return "yes A | head -c 600000"
}

// TestExecStreamTruncate 600KB 输出必须秒级截断回 done{truncated,bytes=limit}，绝不能拖到超时。
func TestExecStreamTruncate(t *testing.T) {
	script := bigOutputScript()
	if script == "" {
		t.Skip("no big-output generator")
	}
	w, next := loopbackWS(t)
	sess := "share-trunc01"
	start := time.Now()
	HandleExecStream(w, "s1", proto.ExecStreamPayload{Session: sess, Op: "start", Script: script})
	var total int
	var got strings.Builder
	var done proto.ExecChunkPayload
	for {
		_, p := next()
		if p.Done {
			done = p
			break
		}
		total += len(p.Data)
		got.WriteString(p.Data)
	}
	if el := time.Since(start); el > 20*time.Second {
		t.Fatalf("truncate too slow: %s", el)
	}
	if !done.Truncated || done.Bytes < execMaxOut || total < execMaxOut {
		t.Fatalf("bad truncate frame: %+v total=%d", done, total)
	}
	if !strings.Contains(got.String(), "[TRUNCATED:") {
		t.Fatalf("missing truncation marker in output")
	}
	if done.Limit != execMaxOut {
		t.Fatalf("limit not echoed: %+v", done)
	}
	if strings.Contains(done.Err, "timeout") {
		t.Fatalf("truncate misreported as timeout: %+v", done)
	}
}

// TestExecStreamTimeoutPartial 超时杀掉后，已产生输出必须带回 + timeout 信息 + SIGKILL。
func TestExecStreamTimeoutPartial(t *testing.T) {
	w, next := loopbackWS(t)
	script := "echo BEFORE; sleep 30"
	if runtime.GOOS == "windows" {
		// ping 的 stderr 默认继承管道：子进程活着就占住写端，EOF 拖到 ping 结束；
		// 2>nul 断掉继承，kill 后立刻 EOF。
		script = "echo BEFORE& ping -n 11 127.0.0.1 >nul 2>nul"
	}
	sess := "share-timeout01"
	start := time.Now()
	HandleExecStream(w, "s1", proto.ExecStreamPayload{Session: sess, Op: "start", Script: script, Timeout: 5})
	var got strings.Builder
	var done proto.ExecChunkPayload
	for {
		_, p := next()
		if p.Done {
			done = p
			break
		}
		got.WriteString(p.Data)
	}
	t.Logf("timeout done frame: %+v", done)
	if el := time.Since(start); el > 20*time.Second {
		t.Fatalf("timeout kill too slow: %s", el)
	}
	if !strings.Contains(got.String(), "BEFORE") {
		t.Fatalf("partial output lost: %q", got.String())
	}
	if done.Exit != -1 || !strings.Contains(done.Err, "timeout") {
		t.Fatalf("bad timeout frame: %+v", done)
	}
	if done.DurationMs <= 0 {
		t.Fatalf("duration missing: %+v", done)
	}
	if runtime.GOOS != "windows" && done.Signal != "SIGKILL" {
		t.Fatalf("signal missing: %+v", done)
	}
}

func TestClampStreamTimeout(t *testing.T) {
	if got := clampStreamTimeout(0); got != 30*time.Second {
		t.Fatalf("default=%s", got)
	}
	if got := clampStreamTimeout(10); got != 10*time.Second {
		t.Fatalf("10=%s", got)
	}
	if got := clampStreamTimeout(1); got != 5*time.Second {
		t.Fatalf("min=%s", got)
	}
	if got := clampStreamTimeout(999); got != 600*time.Second {
		t.Fatalf("max=%s", got)
	}
}

// TestScrubExecEnv Agent 凭证类变量必须剔除，工具链 PATH 保留。
func TestScrubExecEnv(t *testing.T) {
	t.Setenv("SHARETEST_AGENT_TOKEN", "secret-token")
	t.Setenv("SHARETEST_DB_SECRET", "secret-db")
	t.Setenv("SHARETEST_MY_PASSWORD", "secret-pw")
	t.Setenv("SHARETEST_NORMAL_VAR", "keepme")
	env := scrubExecEnv()
	joined := "\n" + strings.Join(env, "\n") + "\n"
	for _, bad := range []string{"SHARETEST_AGENT_TOKEN", "SHARETEST_DB_SECRET", "SHARETEST_MY_PASSWORD"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("secret leaked: %s", bad)
		}
	}
	if !strings.Contains(joined, "SHARETEST_NORMAL_VAR=keepme") {
		t.Fatal("normal var dropped")
	}
	hasPath, hasHome := false, false
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") && len(kv) > 5 {
			hasPath = true
		}
		if kv == "HOME=/root" {
			hasHome = true
		}
	}
	if !hasPath || !hasHome {
		t.Fatal("PATH/HOME missing")
	}
}
