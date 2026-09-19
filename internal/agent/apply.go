package agent

import (
	"encoding/json"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

func replyApply(w *wsConn, serverID, kind string, err error) {
	st, msg := "ok", ""
	if err != nil {
		st = "fail"
		msg = err.Error()
	}
	b, _ := json.Marshal(proto.Envelope{
		Version: "1", Type: proto.MsgApplyResult, ServerID: serverID,
		Payload: map[string]any{"kind": kind, "status": st, "message": msg, "ts": time.Now().Unix()},
	})
	_ = w.write(websocket.TextMessage, b)
}
