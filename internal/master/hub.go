package master

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

// AgentConn 一台在线 Agent 的长连接。
type AgentConn struct {
	ServerID string
	Conn     *websocket.Conn
	mu       sync.Mutex
	lastSeen time.Time
}

// Hub 在线 Agent 注册表 + 下行命令投递 + 终端订阅者扇出。
type Hub struct {
	mu       sync.RWMutex
	agents   map[string]*AgentConn
	termSubs map[string]map[chan []byte]struct{} // sessionID -> subscribers
}

func NewHub() *Hub {
	return &Hub{
		agents:   map[string]*AgentConn{},
		termSubs: map[string]map[chan []byte]struct{}{},
	}
}

// Attach 注册/替换 Agent 连接。
func (h *Hub) Attach(serverID string, c *websocket.Conn) *AgentConn {
	ac := &AgentConn{ServerID: serverID, Conn: c, lastSeen: time.Now()}
	h.mu.Lock()
	if old, ok := h.agents[serverID]; ok {
		old.Conn.Close()
	}
	h.agents[serverID] = ac
	h.mu.Unlock()
	return ac
}

// Detach 断开时摘除。
func (h *Hub) Detach(serverID string, c *websocket.Conn) {
	h.mu.Lock()
	if cur, ok := h.agents[serverID]; ok && cur.Conn == c {
		delete(h.agents, serverID)
	}
	h.mu.Unlock()
}

// Get 取在线连接。
func (h *Hub) Get(serverID string) (*AgentConn, bool) {
	h.mu.RLock()
	ac, ok := h.agents[serverID]
	h.mu.RUnlock()
	return ac, ok
}

// Touch 更新心跳时间。
func (h *Hub) Touch(serverID string) {
	h.mu.RLock()
	ac, ok := h.agents[serverID]
	h.mu.RUnlock()
	if ok {
		ac.mu.Lock()
		ac.lastSeen = time.Now()
		ac.mu.Unlock()
	}
}

// Send 下行命令（带 TraceID 便于关联回执）。
func (h *Hub) Send(serverID, msgType string, payload any) error {
	h.mu.RLock()
	ac, ok := h.agents[serverID]
	h.mu.RUnlock()
	if !ok {
		return errOffline
	}
	env := proto.Envelope{Version: "1", Type: msgType, ServerID: serverID, Payload: payload}
	b, err := json.Marshal(env)
	if err != nil {
		return err
	}
	ac.mu.Lock()
	defer ac.mu.Unlock()
	ac.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return ac.Conn.WriteMessage(websocket.TextMessage, b)
}

// SubscribeTerminal 订阅终端会话输出；返回取消函数。
func (h *Hub) SubscribeTerminal(session string) (<-chan []byte, func()) {
	ch := make(chan []byte, 64)
	h.mu.Lock()
	m, ok := h.termSubs[session]
	if !ok {
		m = map[chan []byte]struct{}{}
		h.termSubs[session] = m
	}
	m[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		if m, ok := h.termSubs[session]; ok {
			delete(m, ch)
			close(ch)
			if len(m) == 0 {
				delete(h.termSubs, session)
			}
		}
		h.mu.Unlock()
	}
}

// PublishTerminal Agent 回传终端输出时扇出给浏览器订阅者。
func (h *Hub) PublishTerminal(session string, data []byte) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.termSubs[session] {
		select {
		case ch <- data:
		default:
		}
	}
}
