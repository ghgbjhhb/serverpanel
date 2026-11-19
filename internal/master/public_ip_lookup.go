package master

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
)

// publicIPLookup detects the server's IPv4 egress address. The endpoint is fixed
// and receives no panel credentials or user data. Results are cached to avoid a
// network request for every page load.
type publicIPLookup struct {
	mu       sync.Mutex
	client   *http.Client
	url      string
	fallback string
	ip       string
	expires  time.Time
}

var panelPublicIP = &publicIPLookup{
	client:   &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	url:      "https://api.ipify.org",
	fallback: "https://ifconfig.me/ip",
}

func (p *publicIPLookup) lookup(ctx context.Context) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if time.Now().Before(p.expires) {
		return p.ip
	}
	ip := ""
	for _, endpoint := range []string{p.url, p.fallback} {
		if endpoint == "" || ctx.Err() != nil {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			continue
		}
		resp, err := p.client.Do(req)
		if err != nil {
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 128))
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK && readErr == nil {
			candidate := proto.PublicIP(strings.TrimSpace(string(body)))
			if parsed, parseErr := netip.ParseAddr(candidate); parseErr == nil && parsed.Is4() {
				ip = candidate
				break
			}
		}
	}
	// A cancelled browser request must not poison the shared cache.
	if ctx.Err() != nil {
		return ""
	}
	p.ip = ip
	if ip == "" {
		p.expires = time.Now().Add(15 * time.Second)
	} else {
		p.expires = time.Now().Add(5 * time.Minute)
	}
	return ip
}

func publicIPs(interfaceAddrs []string, outbound string) []string {
	seen := make(map[string]bool)
	ips := make([]string, 0, len(interfaceAddrs)+1)
	for _, candidate := range append(append([]string(nil), interfaceAddrs...), outbound) {
		ip := proto.PublicIP(candidate)
		if ip != "" && !seen[ip] {
			seen[ip] = true
			ips = append(ips, ip)
		}
	}
	sort.Strings(ips)
	return ips
}
