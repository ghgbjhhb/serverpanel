package master

import (
	"encoding/json"
	"log"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// AgentConn one online Agent connection.
type AgentConn struct {
	ServerID string
	Conn     *websocket.Conn
	mu       sync.Mutex
	lastSeen time.Time
}

// Hub online Agent registry + downlink delivery + terminal fanout + exec rendezvous.
type Hub struct {
	mu       sync.RWMutex
	agents   map[string]*AgentConn
	termSubs map[string]map[chan []byte]struct{}
	pendMu   sync.Mutex
	pending  map[string]*pendingReq
}

func logHub(s string) { log.Printf("hub: %s", s) }

func NewHub() *Hub {
	return &Hub{
		agents:   map[string]*AgentConn{},
		termSubs: map[string]map[chan []byte]struct{}{},
		pending:  map[string]*pendingReq{},
	}
}

// Attach registers/replaces an Agent connection.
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

// Detach removes on disconnect.
func (h *Hub) Detach(serverID string, c *websocket.Conn) {
	h.mu.Lock()
	if cur, ok := h.agents[serverID]; ok && cur.Conn == c {
		delete(h.agents, serverID)
	}
	h.mu.Unlock()
}

// Get fetches an online connection.
func (h *Hub) Get(serverID string) (*AgentConn, bool) {
	h.mu.RLock()
	ac, ok := h.agents[serverID]
	h.mu.RUnlock()
	return ac, ok
}

// Touch updates heartbeat time.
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

func (h *Hub) write(ac *AgentConn, b []byte) error {
	ac.mu.Lock()
	defer ac.mu.Unlock()
	ac.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return ac.Conn.WriteMessage(websocket.TextMessage, b)
}

// Send downlink command (fire-and-forget).
func (h *Hub) Send(serverID, msgType string, payload any) error {
	h.mu.RLock()
	ac, ok := h.agents[serverID]
	h.mu.RUnlock()
	if !ok {
		return errOffline
	}
	b, err := json.Marshal(proto.Envelope{Version: "1", Type: msgType, ServerID: serverID, Payload: payload})
	if err != nil {
		return err
	}
	return h.write(ac, b)
}

// SendTrace sends a command and registers a pending slot for its回执.
// Returns the trace ID for polling.
func (h *Hub) SendTrace(serverID, msgType string, payload map[string]any) (string, error) {
	trace := uuid.NewString()
	payload["trace_id"] = trace
	h.mu.RLock()
	ac, ok := h.agents[serverID]
	h.mu.RUnlock()
	if !ok {
		return "", errOffline
	}
	b, err := json.Marshal(proto.Envelope{Version: "1", Type: msgType, ServerID: serverID, TraceID: trace, Payload: payload})
	if err != nil {
		return "", err
	}
	h.pendMu.Lock()
	h.pending[trace] = &pendingReq{done: make(chan struct{}), at: time.Now()}
	h.pendMu.Unlock()
	if err := h.write(ac, b); err != nil {
		h.pendMu.Lock()
		delete(h.pending, trace)
		h.pendMu.Unlock()
		return "", err
	}
	return trace, nil
}

// Resolve fulfills a pending command; late polls still see the result.
func (h *Hub) Resolve(traceID string, raw json.RawMessage) {
	logHub("resolve " + traceID)
	h.resolveReq(traceID, raw)
}

// Wait blocks up to timeout (false = pending, poll again).
func (h *Hub) Wait(traceID string, timeout time.Duration) (json.RawMessage, bool) {
	return h.waitReq(traceID, timeout)
}

// SubscribeTerminal subscribes to terminal output; returns cancel func.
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

// PublishTerminal fans Agent output out to browser subscribers.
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
