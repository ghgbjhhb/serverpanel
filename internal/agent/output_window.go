package agent

import "sync"

const execHeadBytes = 128 << 10
const execTailBytes = execMaxOut - execHeadBytes

type outputWindow struct {
	mu    sync.Mutex
	head  []byte
	tail  []byte
	total int
}

func (w *outputWindow) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	w.total += n
	take := min(len(p), execHeadBytes-len(w.head))
	w.head = append(w.head, p[:take]...)
	p = p[take:]
	if len(p) >= execTailBytes {
		w.tail = append(w.tail[:0], p[len(p)-execTailBytes:]...)
		return n, nil
	}
	if drop := len(w.tail) + len(p) - execTailBytes; drop > 0 {
		copy(w.tail, w.tail[drop:])
		w.tail = w.tail[:len(w.tail)-drop]
	}
	w.tail = append(w.tail, p...)
	return n, nil
}
