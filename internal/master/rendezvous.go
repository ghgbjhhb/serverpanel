package master

import (
	"encoding/json"
	"errors"
	"sync"
	"time"
)

var errPendingFull = errors.New("too many pending commands")

// pendingReq a downlink command slot. Completed results are RETAINED
// (not deleted on Resolve) so a poll arriving after completion still
// hits; stale slots are reaped by age.
type pendingReq struct {
	serverID string
	msgType  string
	once     sync.Once
	done     chan struct{}
	res      json.RawMessage
	at       time.Time
}

// resolveReq fulfills a slot; late polls still see the result.
func (h *Hub) resolveReq(traceID string, raw json.RawMessage) {
	h.pendMu.Lock()
	p, ok := h.pending[traceID]
	h.pendMu.Unlock()
	if !ok {
		return
	}
	p.once.Do(func() {
		p.res = raw
		close(p.done)
	})
}

// waitReq blocks up to timeout (false = pending now, poll again;
// unknown trace after expiry also reads false).
func (h *Hub) waitReq(traceID string, timeout time.Duration) (json.RawMessage, bool) {
	// 回收节流：poll 每 3s 一次，若每次全表 reap，高频下发时开销明显。
	// 这里按 reap 间隔节流，过期槽由后台 reapLoop 兜底清理。
	h.reapThrottled()
	h.pendMu.Lock()
	p, ok := h.pending[traceID]
	h.pendMu.Unlock()
	if !ok {
		return nil, false
	}
	select {
	case <-p.done:
		return p.res, true
	case <-time.After(timeout):
		return nil, false
	}
}

func (h *Hub) reap() {
	ttl := h.pendingTTL()
	h.pendMu.Lock()
	for k, v := range h.pending {
		if time.Since(v.at) > ttl {
			delete(h.pending, k)
		}
	}
	h.pendMu.Unlock()
}

// reapThrottled 按后台回收间隔节流：两次主动回收至少间隔 reapEvery，
// 高频 poll 不再每次全表扫描；过期槽由后台 reapLoop 兜底。
// 检查时间、清理、更新时间在同一把 pendMu 内完成，避免并发 TOCTOU 重复扫全表。
func (h *Hub) reapThrottled() {
	_, every := h.pendingLimit()
	if every <= 0 {
		every = time.Minute
	}
	h.pendMu.Lock()
	defer h.pendMu.Unlock()
	if time.Since(h.lastReap) < every {
		return
	}
	ttl := h.pendingTTL()
	for k, v := range h.pending {
		if time.Since(v.at) > ttl {
			delete(h.pending, k)
		}
	}
	h.lastReap = time.Now()
}

// pendingTTL 回执槽保留时长（App 未装配 Hub 时用默认 10 分钟，兼容单测）。
func (h *Hub) pendingTTL() time.Duration {
	h.cfgMu.RLock()
	defer h.cfgMu.RUnlock()
	if h.pendingTTLCache > 0 {
		return h.pendingTTLCache
	}
	return 10 * time.Minute
}
