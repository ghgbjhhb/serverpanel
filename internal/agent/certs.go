package agent

import (
	"crypto/tls"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// 站点证书到期探测（proto 0.4.0）：清单由 Master 下发（CmdApplyCerts），
// 结果随 metrics 上报（CertExpiry: domain -> 剩余天数，-1 = 探测失败）。
// 探测是标准 TLS 拨号 + 证书解析，只读公网 443，不接受任何命令参数。

const (
	certProbeTTL    = 5 * time.Minute
	certDialTimeout = 5 * time.Second
	certMaxDomains  = 32
)

var (
	certsMu       sync.Mutex
	certDomains   []string
	certCache     map[string]int
	certCacheAt   time.Time
	certProbing   atomic.Bool
)

// SetCertDomains 规范化并替换探测清单；空清单清空探测（不再上报）。
func SetCertDomains(domains []string) {
	seen := map[string]bool{}
	out := make([]string, 0, len(domains))
	for _, d := range domains {
		d = strings.ToLower(strings.TrimSpace(d))
		d = strings.TrimSuffix(d, ".")
		if d == "" || len(d) > 253 || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
		if len(out) >= certMaxDomains {
			break
		}
	}
	sort.Strings(out)
	certsMu.Lock()
	certDomains, certCache, certCacheAt = out, nil, time.Time{}
	certsMu.Unlock()
	if len(out) > 0 {
		go probeCerts()
	}
}

// CertExpirySnapshot 返回缓存副本；过期则异步刷新（先返回旧值，不阻塞采集）。
func CertExpirySnapshot() map[string]int {
	certsMu.Lock()
	domains, cache, at := certDomains, certCache, certCacheAt
	stale := len(domains) > 0 && (cache == nil || time.Since(at) > certProbeTTL)
	certsMu.Unlock()
	if stale && certProbing.CompareAndSwap(false, true) {
		go probeCerts()
	}
	if len(domains) == 0 {
		return nil
	}
	out := make(map[string]int, len(cache))
	for d, days := range cache {
		out[d] = days
	}
	return out
}

func probeCerts() {
	defer certProbing.Store(false)
	certsMu.Lock()
	domains := append([]string(nil), certDomains...)
	certsMu.Unlock()
	if len(domains) == 0 {
		return
	}
	// 单域名超时 5s、整体 60s 封顶：坏域名不拖死整个上报周期。
	deadline := time.Now().Add(60 * time.Second)
	result := make(map[string]int, len(domains))
	for i, d := range domains {
		if time.Now().After(deadline) {
			for _, rest := range domains[i:] {
				if _, done := result[rest]; !done {
					result[rest] = -1
				}
			}
			break
		}
		result[d] = probeCertDays(d)
	}
	certsMu.Lock()
	certCache, certCacheAt = result, time.Now()
	certsMu.Unlock()
}

// probeCertDays 返回证书剩余整天数；任何失败返回 -1。
func probeCertDays(domain string) int {
	if h, _, err := net.SplitHostPort(domain); err == nil && h != "" {
		return -1 // 不接受 host:port 形式
	}
	conn, err := net.DialTimeout("tcp", domain+":443", certDialTimeout)
	if err != nil {
		return -1
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(certDialTimeout)); err != nil {
		return -1
	}
	tlsConn := tls.Client(conn, &tls.Config{ServerName: domain, InsecureSkipVerify: false})
	if err := tlsConn.Handshake(); err != nil {
		return -1
	}
	certs := tlsConn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return -1
	}
	days := int(time.Until(certs[0].NotAfter).Hours() / 24)
	if days < 0 {
		return -1
	}
	return days
}
