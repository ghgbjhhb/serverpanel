package agent

import (
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// wsConn serializes writes on one WS connection.
// gorilla/websocket allows one concurrent reader + one writer.
type wsConn struct {
	c  *websocket.Conn
	mu sync.Mutex
}

func newWS(c *websocket.Conn) *wsConn { return &wsConn{c: c} }

func (w *wsConn) write(mt int, b []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	_ = w.c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return w.c.WriteMessage(mt, b)
}
