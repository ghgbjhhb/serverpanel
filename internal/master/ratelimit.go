package master

import (
	"sync"
	"time"
)

// loginBucket simple per-IP rate limit: 10 attempts/minute.
var loginBucket = struct {
	sync.Mutex
	hits map[string][]time.Time
}{hits: map[string][]time.Time{}}

func loginAllow(ip string) bool {
	now := time.Now()
	loginBucket.Lock()
	defer loginBucket.Unlock()
	hs := loginBucket.hits[ip][:0]
	kept := hs[:0]
	for _, t := range loginBucket.hits[ip] {
		if now.Sub(t) < time.Minute {
			kept = append(kept, t)
		}
	}
	_ = hs
	if len(kept) >= 10 {
		loginBucket.hits[ip] = kept
		return false
	}
	loginBucket.hits[ip] = append(kept, now)
	// opportunistic cleanup
	if len(loginBucket.hits) > 10000 {
		for k, v := range loginBucket.hits {
			if len(v) == 0 || now.Sub(v[len(v)-1]) > time.Minute {
				delete(loginBucket.hits, k)
			}
		}
	}
	return true
}
