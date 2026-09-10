package agent

import (
	"encoding/json"
	"os/exec"
	"runtime"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

// RunExec runs a one-shot script and posts the result (backups, logs, services).
func RunExec(conn *websocket.Conn, serverID, traceID, script string) {
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/C", script)
	} else {
		cmd = exec.Command("bash", "-c", script)
	}
	out, err := cmd.CombinedOutput()
	st := "ok"
	if err != nil {
		st = "fail"
	}
	b, _ := json.Marshal(proto.Envelope{
		Version: "1", Type: proto.MsgExecResult, ServerID: serverID, TraceID: traceID,
		Payload: map[string]any{"status": st, "output": string(out), "ts": time.Now().Unix()},
	})
	_ = wsWrite(conn, websocket.TextMessage, b)
}
