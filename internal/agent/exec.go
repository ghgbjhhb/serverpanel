package agent

import (
	"encoding/json"
	"os/exec"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

// RunExec 执行一次性脚本并回传结果（备份/服务管理等都走这里）。
func RunExec(conn *websocket.Conn, serverID, traceID, script string) {
	out, err := exec.Command("bash", "-c", script).CombinedOutput()
	st := "ok"
	if err != nil {
		st = "fail"
	}
	b, _ := json.Marshal(proto.Envelope{
		Version: "1", Type: proto.MsgExecResult, ServerID: serverID, TraceID: traceID,
		Payload: map[string]any{"status": st, "output": string(out), "ts": time.Now().Unix()},
	})
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_ = conn.WriteMessage(websocket.TextMessage, b)
}
