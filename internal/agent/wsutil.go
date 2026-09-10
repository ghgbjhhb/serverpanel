package agent

import (
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// writeMu serializes all writes on the single WS conn.
// gorilla/websocket allows one concurrent reader + one writer;
// Agent has tickers, exec results and PTY output racing otherwise,
// which corrupts frames and silently drops results.
var writeMu sync.Mutex

func wsWrite(conn *websocket.Conn, mt int, b []byte) error {
	writeMu.Lock()
	defer writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return conn.WriteMessage(mt, b)
}
