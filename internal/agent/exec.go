package agent

import (
	"context"
	"encoding/json"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

const execTimeout = 30 * time.Second
const execMaxOut = 256 << 10
const execMaxScript = 64 << 10

// execSem 并发上限：洪泛 exec 不再 fork 炸弹，超限直接回 busy。
var execSem = make(chan struct{}, 4)

// boundedWriter 流式限长采集：超限即记 overflow 并立即回调（kill 生产者），
// 上层据此停流；limit 之外的字节只计弃，不堆入内存。
type boundedWriter struct {
	buf      []byte
	limit    int
	overflow bool
	onOverflow func()
	overflowOnce sync.Once
}

func (w *boundedWriter) Write(p []byte) (int, error) {
	if len(w.buf) >= w.limit {
		w.setOverflow()
		return len(p), nil
	}
	remain := w.limit - len(w.buf)
	if len(p) > remain {
		w.buf = append(w.buf, p[:remain]...)
		w.setOverflow()
		return len(p), nil
	}
	w.buf = append(w.buf, p...)
	return len(p), nil
}

func (w *boundedWriter) setOverflow() {
	w.overflow = true
	w.overflowOnce.Do(func() {
		if w.onOverflow != nil {
			w.onOverflow()
		}
	})
}

// RunExec runs a one-shot script and posts the result (backups, logs, services).
func RunExec(w *wsConn, serverID, traceID, script string) {
	if len(script) == 0 || len(script) > execMaxScript {
		b, _ := json.Marshal(proto.Envelope{
			Version: "1", Type: proto.MsgExecResult, ServerID: serverID, TraceID: traceID,
			Payload: map[string]any{"status": "fail", "output": "script length invalid", "ts": time.Now().Unix()},
		})
		_ = w.write(websocket.TextMessage, b)
		return
	}
	select {
	case execSem <- struct{}{}:
		defer func() { <-execSem }()
	default:
		b, _ := json.Marshal(proto.Envelope{
			Version: "1", Type: proto.MsgExecResult, ServerID: serverID, TraceID: traceID,
			Payload: map[string]any{"status": "busy", "output": "too many concurrent exec", "ts": time.Now().Unix()},
		})
		_ = w.write(websocket.TextMessage, b)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), execTimeout)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/C", script)
	} else {
		cmd = exec.CommandContext(ctx, "bash", "-c", script)
		setExecPgid(cmd)
	}
	outW, errW := &boundedWriter{limit: execMaxOut}, &boundedWriter{limit: execMaxOut}
	// 超限输出立即杀整组：生产者（yes/大日志）持续写时，Run() 一直被拷贝
	// goroutine 拖住而不退出，必须在写端首次溢出时主动杀。
	outW.onOverflow = func() { killExecGroup(cmd) }
	errW.onOverflow = func() { killExecGroup(cmd) }
	cmd.Stdout, cmd.Stderr = outW, errW
	cmd.Env = scrubExecEnv()
	// 超时真正生效：默认 Kill 只杀直接子进程，孙进程（setExecPgid 隔离于新
	// 进程组）不受影响且继续占着管道；改用 Cancel 杀整组。WaitDelay 给
	// 非 *os.File 写端的拷贝 goroutine 一个收尾窗口，之后不再等管道 EOF，
	// 否则 `sleep 3600 &` 这类后台子进程会把 Run() 拖住 1 小时。
	cmd.Cancel = func() error { killExecGroup(cmd); return nil }
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	out := append(outW.buf, errW.buf...)
	if len(out) > execMaxOut {
		out = out[:execMaxOut]
	}
	st := "ok"
	if err != nil {
		st = "fail"
		if ctx.Err() != nil {
			out = append(out, []byte("\n(timeout 30s)")...)
		}
	}
	b, _ := json.Marshal(proto.Envelope{
		Version: "1", Type: proto.MsgExecResult, ServerID: serverID, TraceID: traceID,
		Payload: map[string]any{"status": st, "output": string(out), "ts": time.Now().Unix()},
	})
	_ = w.write(websocket.TextMessage, b)
}
