package agent

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

func connectionErrorKind(err error) string {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return "dns"
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "tls"), strings.Contains(message, "x509"), strings.Contains(message, "certificate"):
		return "tls"
	case strings.Contains(message, "connection refused"), strings.Contains(message, "actively refused"):
		return "refused"
	case strings.Contains(message, "network is unreachable"), strings.Contains(message, "no route to host"):
		return "unreachable"
	case errors.Is(err, websocket.ErrBadHandshake):
		return "handshake"
	case errors.Is(err, errConnLost):
		return "disconnected"
	}
	return "other"
}

func (a *Agent) connectionReport(ctx context.Context, conn *websocket.Conn) *proto.ConnectionReport {
	u, err := url.Parse(a.cfg.Master)
	if err != nil {
		return nil
	}
	report := a.lastConnectionFailure
	report.MasterBase = u.Scheme + "://" + u.Host
	report.Peer = conn.RemoteAddr().String()
	dnsCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	report.DNS, _ = net.DefaultResolver.LookupHost(dnsCtx, u.Hostname())
	if len(report.DNS) > 16 {
		report.DNS = report.DNS[:16]
	}
	return &report
}
