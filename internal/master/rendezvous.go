package master

import (
	"encoding/json"
	"sync"
	"time"
)

// pendingReq a downlink command slot. Completed results are RETAINED
// (not deleted on Resolve) so a poll arriving after completion still
// hits; stale slots are reaped by age.
type pendingReq struct {
	once sync.Once
	done chan struct{}
	res  json.RawMessage
	at   time.Time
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
	h.reap()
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
	h.pendMu.Lock()
	for k, v := range h.pending {
		select {
		case <-v.done:
			if time.Since(v.at) > 10*time.Minute {
				delete(h.pending, k)
			}
		default:
			if time.Since(v.at) > 10*time.Minute {
				delete(h.pending, k)
			}
		}
	}
	h.pendMu.Unlock()
}
