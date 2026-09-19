package agent

import (
	"context"
	"encoding/json"
	"os/exec"
	"runtime"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

const execTimeout = 30 * time.Second
const execMaxOut = 256 << 10
const execMaxScript = 64 << 10

// execSem 并发上限：洪泛 exec 不再 fork 炸弹，超限直接回 busy。
var execSem = make(chan struct{}, 4)

// boundedWriter 流式限长采集：超限即记 overflow，供上层 kill。
type boundedWriter struct {
	buf      []byte
	limit    int
	overflow bool
}

func (w *boundedWriter) Write(p []byte) (int, error) {
	if len(w.buf) >= w.limit {
		w.overflow = true
		return len(p), nil
	}
	remain := w.limit - len(w.buf)
	if len(p) > remain {
		w.buf = append(w.buf, p[:remain]...)
		w.overflow = true
		return len(p), nil
	}
	w.buf = append(w.buf, p...)
	return len(p), nil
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
	cmd.Stdout, cmd.Stderr = outW, errW
	err := cmd.Run()
	// 超限输出直接 kill 进程组，避免 GB 输出 OOM。
	if outW.overflow || errW.overflow {
		killExecGroup(cmd)
	}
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
