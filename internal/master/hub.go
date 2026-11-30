package master

import (
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// subFanout 一路会话流的通用扇出：订阅者带 256 缓冲，满后丢弃最新帧，
// 慢浏览器不会拖死中继；自带锁，与 Hub 的 agents 锁完全解耦。
type subFanout struct {
	mu   sync.RWMutex
	subs map[string]map[chan []byte]struct{}
}

func newSubFanout() subFanout {
	return subFanout{subs: map[string]map[chan []byte]struct{}{}}
}

// subscribe 返回只读订阅通道及取消函数（取消时关闭通道）。
func (f *subFanout) subscribe(session string) (<-chan []byte, func()) {
	ch := make(chan []byte, 256)
	f.mu.Lock()
	if f.subs == nil {
		f.subs = map[string]map[chan []byte]struct{}{}
	}
	m, ok := f.subs[session]
	if !ok {
		m = map[chan []byte]struct{}{}
		f.subs[session] = m
	}
	m[ch] = struct{}{}
	f.mu.Unlock()
	return ch, func() {
		f.mu.Lock()
		if m, ok := f.subs[session]; ok {
			delete(m, ch)
			close(ch)
			if len(m) == 0 {
				delete(f.subs, session)
			}
		}
		f.mu.Unlock()
	}
}

func (f *subFanout) count(session string) int {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return len(f.subs[session])
}

// publish 非阻塞扇出到指定会话的全部订阅者。
func (f *subFanout) publish(session string, data []byte) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	for ch := range f.subs[session] {
		select {
		case ch <- data:
		default:
		}
	}
}

// notifyPrefix 广播给会话 ID 以 prefix 开头的全部订阅者。
func (f *subFanout) notifyPrefix(prefix string, data []byte) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	for sess, m := range f.subs {
		if !strings.HasPrefix(sess, prefix) {
			continue
		}
		for ch := range m {
			select {
			case ch <- data:
			default:
			}
		}
	}
}

// AgentConn one online Agent connection.
type AgentConn struct {
	ServerID         string
	Conn             *websocket.Conn
	mu               sync.Mutex
	lastSeen         time.Time
	features         map[string]bool
	awaitingRegister bool
	osName           string
}

// Hub online Agent registry + downlink delivery + terminal/logs fanout + exec rendezvous.
type Hub struct {
	mu         sync.RWMutex
	agents     map[string]*AgentConn
	termFanout subFanout
	logsFanout subFanout
	execFanout subFanout
	pendMu     sync.Mutex
	pending    map[string]*pendingReq
	lastReap   time.Time
	liveMu     sync.RWMutex
	live       map[string]json.RawMessage
	// cfgMu 保护下发配额（App 装配后写入，并发读）。
	cfgMu           sync.RWMutex
	pendingMax      int
	pendingTTLCache time.Duration
	reapEvery       time.Duration
	reapStop        chan struct{}
	reapOnce        sync.Once
}

func logHub(s string) { log.Printf("hub: %s", s) }

func NewHub() *Hub {
	return &Hub{
		agents:     map[string]*AgentConn{},
		termFanout: newSubFanout(),
		logsFanout: newSubFanout(),
		execFanout: newSubFanout(),
		pending:    map[string]*pendingReq{},
		live:       map[string]json.RawMessage{},
	}
}

func (ac *AgentConn) LastSeen() time.Time {
	ac.mu.Lock()
	defer ac.mu.Unlock()
	return ac.lastSeen
}

// SetLive caches the latest full metrics snapshot in memory.
func (h *Hub) SetLive(serverID string, raw json.RawMessage) {
	cp := make(json.RawMessage, len(raw))
	copy(cp, raw)
	h.liveMu.Lock()
	h.live[serverID] = cp
	h.liveMu.Unlock()
}

func (h *Hub) GetLive(serverID string) (json.RawMessage, bool) {
	h.liveMu.RLock()
	defer h.liveMu.RUnlock()
	v, ok := h.live[serverID]
	if !ok {
		return nil, false
	}
	cp := make(json.RawMessage, len(v))
	copy(cp, v)
	return cp, true
}

// DropLive 删除服务器时清理内存快照，避免已删机器的指标继续展示。
func (h *Hub) DropLive(serverID string) {
	h.liveMu.Lock()
	delete(h.live, serverID)
	h.liveMu.Unlock()
}

// ConfigurePending 设置回执槽上限/保留/回收（App 启动时调用一次）。
func (h *Hub) ConfigurePending(max int, ttl, reapEvery time.Duration) {
	h.cfgMu.Lock()
	if max > 0 {
		h.pendingMax = max
	}
	if ttl > 0 {
		h.pendingTTLCache = ttl
	}
	if reapEvery > 0 {
		h.reapEvery = reapEvery
	}
	h.cfgMu.Unlock()
	h.reapOnce.Do(func() {
		h.reapStop = make(chan struct{})
		go h.reapLoop()
	})
}

func (h *Hub) pendingLimit() (max int, every time.Duration) {
	h.cfgMu.RLock()
	defer h.cfgMu.RUnlock()
	max, every = h.pendingMax, h.reapEvery
	if max <= 0 {
		max = 1024
	}
	if every <= 0 {
		every = time.Minute
	}
	return max, every
}

func (h *Hub) reapLoop() {
	for {
		_, every := h.pendingLimit()
		if every <= 0 {
			every = time.Minute
		}
		t := time.NewTimer(every)
		select {
		case <-h.reapStop:
			t.Stop()
			return
		case <-t.C:
			h.reap()
		}
	}
}

// Attach registers/replaces an Agent connection.
func (h *Hub) Attach(serverID string, c *websocket.Conn) *AgentConn {
	ac := &AgentConn{ServerID: serverID, Conn: c, lastSeen: time.Now(), awaitingRegister: true}
	h.mu.Lock()
	old, dup := h.agents[serverID]
	h.agents[serverID] = ac
	h.mu.Unlock()
	// 锁外关闭旧连接：Close 可能阻塞，不能持 Hub 锁。
	if dup {
		_ = old.Conn.Close()
	}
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

func (h *Hub) write(ac *AgentConn, msgType string, b []byte, posix bool) error {
	ac.mu.Lock()
	defer ac.mu.Unlock()
	if err := ac.commandAllowedLocked(msgType); err != nil {
		return err
	}
	if msgType == proto.CmdFetchLogs {
		if err := ac.logCommandAllowedLocked(b); err != nil {
			return err
		}
	}
	if posix && ac.osName == "windows" {
		return errUnsupported
	}
	// 控制面写超时 5s：慢/半死连接快速失败，避免同 Agent 下发队头阻塞。
	ac.Conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	return ac.Conn.WriteMessage(websocket.TextMessage, b)
}

// Close 释放后台回收协程（单测/热重载反复 NewApp 防泄漏）。
func (h *Hub) Close() {
	if h.reapStop == nil {
		return
	}
	func() {
		defer func() { _ = recover() }()
		close(h.reapStop)
	}()
}

// Send downlink command (fire-and-forget).
func (h *Hub) Send(serverID, msgType string, payload any) error {
	return h.send(serverID, msgType, payload, false)
}

// SendPOSIX refuses Master-generated shell scripts on Windows connections.
func (h *Hub) SendPOSIX(serverID, msgType string, payload any) error {
	return h.send(serverID, msgType, payload, true)
}

func (h *Hub) send(serverID, msgType string, payload any, posix bool) error {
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
	return h.write(ac, msgType, b, posix)
}

// pendingCountLocked 统计某服务器未回执的 trace 数（调用方已持 pendMu）。
func (h *Hub) pendingCountLocked(serverID string) int {
	n := 0
	for _, p := range h.pending {
		if p.serverID != serverID {
			continue
		}
		select {
		case <-p.done:
		default:
			n++
		}
	}
	return n
}

// SendTrace sends a command and registers a pending slot for its回执.
// Returns the trace ID for polling. Slots are capped: full returns 429 upstream.
func (h *Hub) SendTrace(serverID, msgType string, payload map[string]any) (string, error) {
	return h.sendTrace(serverID, msgType, payload, false)
}

func (h *Hub) SendTracePOSIX(serverID, msgType string, payload map[string]any) (string, error) {
	return h.sendTrace(serverID, msgType, payload, true)
}

func (h *Hub) sendTrace(serverID, msgType string, payload map[string]any, posix bool) (string, error) {
	max, _ := h.pendingLimit()
	h.pendMu.Lock()
	// 限额按 serverID 分桶：一台不回执的 Agent 不能挤占全站 trace 预算，
	// 否则它会让所有服务器的 exec/文件/容器接口一起 429。
	if cnt := h.pendingCountLocked(serverID); cnt >= max {
		h.pendMu.Unlock()
		return "", errPendingFull
	}
	trace := uuid.NewString()
	h.pending[trace] = &pendingReq{serverID: serverID, msgType: msgType, done: make(chan struct{}), at: time.Now()}
	h.pendMu.Unlock()
	// 拷贝调用方 map 后再注入 trace_id，避免调用方复用 map 导致 data race。
	cp := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		cp[k] = v
	}
	cp["trace_id"] = trace
	// 先取连接再写：pendMu 与 agents 锁分离，避免写阻塞时占着槽锁。
	h.mu.RLock()
	ac, ok := h.agents[serverID]
	h.mu.RUnlock()
	if !ok {
		h.pendMu.Lock()
		delete(h.pending, trace)
		h.pendMu.Unlock()
		return "", errOffline
	}
	b, err := json.Marshal(proto.Envelope{Version: "1", Type: msgType, ServerID: serverID, TraceID: trace, Payload: cp})
	if err != nil {
		h.pendMu.Lock()
		delete(h.pending, trace)
		h.pendMu.Unlock()
		return "", err
	}
	if err := h.write(ac, msgType, b, posix); err != nil {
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

func (h *Hub) Forget(traceID string) {
	h.pendMu.Lock()
	delete(h.pending, traceID)
	h.pendMu.Unlock()
}

// Wait blocks up to timeout (false = pending, poll again).
func (h *Hub) Wait(traceID string, timeout time.Duration) (json.RawMessage, bool) {
	return h.waitReq(traceID, timeout)
}

// SubscribeTerminal subscribes to terminal output; returns cancel func.
func (h *Hub) SubscribeTerminal(session string) (<-chan []byte, func()) {
	return h.termFanout.subscribe(session)
}

// TerminalSubCount 返回会话当前订阅者数（0 = 最后一人已走，可关 PTY）。
func (h *Hub) TerminalSubCount(session string) int {
	return h.termFanout.count(session)
}

// PublishTerminal fans Agent output out to browser subscribers.
func (h *Hub) PublishTerminal(session string, data []byte) {
	h.termFanout.publish(session, data)
}

// SubscribeLogs 订阅一路日志流（与终端同构的 fanout）。
func (h *Hub) SubscribeLogs(session string) (<-chan []byte, func()) {
	return h.logsFanout.subscribe(session)
}

// PublishLogs fans Agent log chunks out to browser subscribers.
func (h *Hub) PublishLogs(session string, data []byte) {
	h.logsFanout.publish(session, data)
}

// LogSubCount 返回日志会话订阅者数（0 = 可向 Agent 发 stop）。
func (h *Hub) LogSubCount(session string) int {
	return h.logsFanout.count(session)
}

// SubscribeExec 订阅一路流式命令输出（与日志同构的 fanout，供 share 链接 SSE 用）。
func (h *Hub) SubscribeExec(session string) (<-chan []byte, func()) {
	return h.execFanout.subscribe(session)
}

// ExecSubCount 返回流式命令会话订阅者数。
func (h *Hub) ExecSubCount(session string) int {
	return h.execFanout.count(session)
}

// PublishExec fans Agent exec chunks out to SSE subscribers.
func (h *Hub) PublishExec(session string, data []byte) {
	h.execFanout.publish(session, data)
}

// NotifyLogsOffline Agent 掉线时向该机全部日志订阅者广播结束帧，
// 浏览器据此停掉"跟随中"的状态，而不是无限等下一块。
func (h *Hub) NotifyLogsOffline(serverID string) {
	msg, _ := json.Marshal(proto.LogChunkPayload{Done: true, Err: "agent offline"})
	h.logsFanout.notifyPrefix(serverID+"-", msg)
}
