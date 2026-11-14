package agent

import (
	"context"
	"encoding/json"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

const execTimeout = 30 * time.Second
const execMaxOut = 512 << 10
const execMaxScript = 512 << 10

// execSem 并发上限：洪泛 exec 不再 fork 炸弹，超限直接回 busy。
var execSem = make(chan struct{}, 4)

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
	cmd, cleanup, err := buildExecCommand(ctx, script)
	if err != nil {
		b, _ := json.Marshal(proto.Envelope{Version: "1", Type: proto.MsgExecResult, ServerID: serverID, TraceID: traceID, Payload: map[string]any{"status": "fail", "output": err.Error(), "ts": time.Now().Unix()}})
		_ = w.write(websocket.TextMessage, b)
		return
	}
	defer cleanup()
	setExecPgid(cmd)
	outW := &outputWindow{}
	cmd.Stdout, cmd.Stderr = outW, outW
	cmd.Env = scrubExecEnv()
	// 超时真正生效：默认 Kill 只杀直接子进程，孙进程（setExecPgid 隔离于新
	// 进程组）不受影响且继续占着管道；改用 Cancel 杀整组。WaitDelay 给
	// 非 *os.File 写端的拷贝 goroutine 一个收尾窗口，之后不再等管道 EOF，
	// 否则 `sleep 3600 &` 这类后台子进程会把 Run() 拖住 1 小时。
	cmd.Cancel = func() error { killExecGroup(cmd); return nil }
	cmd.WaitDelay = 2 * time.Second
	err = cmd.Run()
	out := append(outW.head, outW.tail...)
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
