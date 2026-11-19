package agent

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

var windowsServiceControlSlots = make(chan struct{}, 4)

func runWindowsServiceControl(ctx context.Context, p proto.WindowsServiceControlPayload, control func(string, string) error, restart func(context.Context, string) error) error {
	if !proto.ValidWindowsServiceControl(p) {
		return errors.New("invalid service name or action")
	}
	if p.Action == "restart" {
		return restart(ctx, p.Name)
	}
	return control(p.Name, p.Action)
}

func handleWindowsServiceControl(w *wsConn, serverID, trace string, p proto.WindowsServiceControlPayload) {
	reply := func(result proto.WindowsServiceControlResult) {
		b, _ := json.Marshal(proto.Envelope{Version: "1", Type: proto.MsgWindowsServiceResult, ServerID: serverID, TraceID: trace, Payload: result})
		_ = w.write(websocket.TextMessage, b)
	}
	select {
	case windowsServiceControlSlots <- struct{}{}:
		go func() {
			defer func() { <-windowsServiceControlSlots }()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			if err := runWindowsServiceControl(ctx, p, ControlWindowsService, RestartWindowsService); err != nil {
				reply(proto.WindowsServiceControlResult{Status: "fail", Error: err.Error()})
				return
			}
			reply(proto.WindowsServiceControlResult{Status: "accepted"})
		}()
	default:
		reply(proto.WindowsServiceControlResult{Status: "busy", Error: "too many service control requests"})
	}
}
