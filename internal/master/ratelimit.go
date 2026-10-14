package master

import (
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"net/http"
)

// normalizeLimitKey 限流 key 归一化：小写/去空格/截断 128。
func normalizeLimitKey(k string) string {
	k = strings.ToLower(strings.TrimSpace(k))
	if len(k) > 128 {
		k = k[:128]
	}
	return k
}

// bucket 通用滑动窗口限流（IP/账号/API 共用实现）。
type bucket struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	hits   map[string][]time.Time
}

func newBucket(limit int, window time.Duration) *bucket {
	return &bucket{limit: limit, window: window, hits: map[string][]time.Time{}}
}

func (b *bucket) allow(key string) bool {
	if b.limit <= 0 {
		return true
	}
	// key 归一化：小写+去空格+截断，防止大小写轮换绕过与超长 key 撑内存。
	key = normalizeLimitKey(key)
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	kept := b.hits[key][:0]
	for _, t := range b.hits[key] {
		if now.Sub(t) < b.window {
			kept = append(kept, t)
		}
	}
	if len(kept) >= b.limit {
		b.hits[key] = kept
		return false
	}
	b.hits[key] = append(kept, now)
	if len(b.hits) > 10000 {
		for k, v := range b.hits {
			if len(v) == 0 || now.Sub(v[len(v)-1]) > b.window {
				delete(b.hits, k)
			}
		}
	}
	return true
}

// limiters App 级限流器：登录按 IP + 按账号，全局 API 按 IP。
// NewApp 装配，未装配时退化为默认阈值。
type limiters struct {
	loginIP   *bucket
	loginUser *bucket
	api       *bucket
}

func newLimiters(cfg Config) *limiters {
	ip, user, api := cfg.LoginIPLimit, cfg.LoginUserLimit, cfg.APILimit
	if ip <= 0 {
		ip = 10
	}
	if user <= 0 {
		user = 20
	}
	if api <= 0 {
		api = 600
	}
	return &limiters{
		loginIP:   newBucket(ip, time.Minute),
		loginUser: newBucket(user, time.Minute),
		api:       newBucket(api, time.Minute),
	}
}

func loginAllow(ip string) bool { return loginIPBucket.allow(ip) }

// legacy single-bucket kept for tests; App path uses a.limiters.
var loginIPBucket = newBucket(10, time.Minute)

// apiLimitMiddleware 全局面板 API 限流（登录除外，避免自锁）。
func (a *App) apiLimitMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if a.limiters == nil || c.FullPath() == "/api/v1/login" {
			c.Next()
			return
		}
		// 长连接 WS/SSE 持有期间一直占用滑窗额度；Agent 掉线重连风暴下会把
		// 同 IP 的普通 API 请求一起 429。这些路径不计入全局 API 限流。
		if strings.EqualFold(c.GetHeader("Upgrade"), "websocket") ||
			strings.HasPrefix(c.FullPath(), "/api/v1/s/") ||
			strings.HasPrefix(c.FullPath(), "/ws/") {
			c.Next()
			return
		}
		if !a.limiters.api.allow(c.ClientIP()) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
			return
		}
		c.Next()
	}
}
