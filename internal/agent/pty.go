package agent

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/creack/pty"
	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

// sessions 终端会话表：sessionID -> PTY master。
var (
	sessMu   sync.Mutex
	sessions = map[string]*os.File{}
)

// HandleTerminal 处理 Master 下发的终端操作（open/input/resize/close）。
// 复用：gotty/ttyd 同款 PTY 方案，前端 xterm.js 只管渲染。
func HandleTerminal(conn *websocket.Conn, serverID, session, op, data string, cols, rows int) {
	switch op {
	case "open":
		OpenSession(conn, serverID, session)
	case "input":
		sessMu.Lock()
		f := sessions[session]
		sessMu.Unlock()
		if f != nil {
			_, _ = f.Write([]byte(data))
		}
	case "resize":
		sessMu.Lock()
		f := sessions[session]
		sessMu.Unlock()
		if f != nil && cols > 0 && rows > 0 {
			_ = pty.Setsize(f, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
		}
	case "close":
		CloseSession(session)
	}
}

// OpenSession 创建 PTY + shell，把输出回传 Master。
func OpenSession(conn *websocket.Conn, serverID, session string) {
	sessMu.Lock()
	if _, ok := sessions[session]; ok {
		sessMu.Unlock()
		return
	}
	sessMu.Unlock()

	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/bash"
	}
	c := exec.Command(shell)
	f, err := pty.Start(c)
	if err != nil {
		return
	}
	sessMu.Lock()
	sessions[session] = f
	sessMu.Unlock()

	go func() {
		defer CloseSession(session)
		buf := make([]byte, 4096)
		for {
			n, err := f.Read(buf)
			if err != nil {
				if err != io.EOF {
					return
				}
				return
			}
			b, _ := json.Marshal(proto.Envelope{
				Version: "1", Type: proto.MsgTerminal, ServerID: serverID,
				Payload: map[string]any{"session": session, "data": string(buf[:n])},
			})
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, b); err != nil {
				return
			}
		}
	}()
}

// CloseSession 关闭会话（double close 安全）。
func CloseSession(session string) {
	sessMu.Lock()
	f := sessions[session]
	delete(sessions, session)
	sessMu.Unlock()
	if f != nil {
		_ = f.Close()
	}
}
