package agent

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
)

const (
	probeInterval = 20 * time.Second
	probeAttempts = 3
	probeTimeout  = 1200 * time.Millisecond
)

type probeTargetSet struct {
	targets []proto.CarrierProbeTarget
}

var probeSequence atomic.Uint32

func (a *Agent) networkProbeLoop(w *wsConn, dead <-chan struct{}) {
	ticker := time.NewTicker(probeInterval)
	defer ticker.Stop()
	for {
		state := a.probeTargets.Load()
		targets := proto.DefaultCarrierProbeTargets()
		if state != nil && len(state.targets) > 0 {
			targets = state.targets
		}
		payload := probeCarrierTargets(targets)
		body, err := json.Marshal(proto.Envelope{
			Version: "1", Type: proto.MsgNetworkProbe, ServerID: a.cfg.ServerID, Payload: payload,
		})
		if err == nil {
			if err := w.write(websocket.TextMessage, body); err != nil {
				_ = w.c.Close()
				return
			}
		}
		select {
		case <-dead:
			return
		case <-ticker.C:
		}
	}
}

func (a *Agent) applyProbeTargets(targets []proto.CarrierProbeTarget) error {
	if len(targets) == 0 || len(targets) > 36 {
		return errors.New("expected 1-36 ICMP targets")
	}
	clean := make([]proto.CarrierProbeTarget, 0, len(targets))
	seen := make(map[string]bool, len(targets))
	for _, target := range targets {
		target.Carrier = strings.ToLower(strings.TrimSpace(target.Carrier))
		target.Address = strings.TrimSpace(target.Address)
		ip := net.ParseIP(target.Address)
		if target.Carrier != "telecom" && target.Carrier != "unicom" && target.Carrier != "mobile" {
			return errors.New("unknown carrier")
		}
		if ip == nil || ip.To4() == nil {
			return fmt.Errorf("invalid IPv4 target for %s", target.Carrier)
		}
		key := target.Carrier + "/" + ip.String()
		if !seen[key] {
			seen[key] = true
			clean = append(clean, proto.CarrierProbeTarget{Carrier: target.Carrier, Address: ip.String()})
		}
	}
	if len(clean) == 0 {
		return errors.New("no valid ICMP targets")
	}
	a.probeTargets.Store(&probeTargetSet{targets: clean})
	return nil
}

type carrierTotals struct {
	sent       int
	received   int
	latencySum float64
	errors     []string
}

type targetTotals struct {
	sent       int
	received   int
	latencySum float64
	err        error
}

func probeCarrierTargets(targets []proto.CarrierProbeTarget) proto.NetworkProbePayload {
	addresses := map[string][]string{"telecom": {}, "unicom": {}, "mobile": {}}
	for _, target := range targets {
		if _, ok := addresses[target.Carrier]; !ok {
			continue
		}
		ip := net.ParseIP(target.Address)
		if ip == nil || ip.To4() == nil {
			continue
		}
		address := ip.To4().String()
		found := false
		for _, old := range addresses[target.Carrier] {
			if old == address {
				found = true
				break
			}
		}
		if !found {
			addresses[target.Carrier] = append(addresses[target.Carrier], address)
		}
	}

	carriers := []string{"telecom", "unicom", "mobile"}
	results := make([]proto.NetworkProbeResult, len(carriers))
	done := make(chan proto.NetworkProbeResult, len(carriers))
	for _, carrier := range carriers {
		go func(carrier string) {
			addressesForCarrier := addresses[carrier]
			result := proto.NetworkProbeResult{Carrier: carrier, Target: strings.Join(addressesForCarrier, ",")}
			wgDone := make(chan targetTotals, len(addressesForCarrier))
			for _, address := range addressesForCarrier {
				go func(target string) { wgDone <- probeTarget(target) }(address)
			}
			totals := carrierTotals{}
			for range addressesForCarrier {
				part := <-wgDone
				totals.sent += part.sent
				totals.received += part.received
				totals.latencySum += part.latencySum
				if part.err != nil {
					totals.errors = append(totals.errors, part.err.Error())
				}
			}
			result.Sent, result.Received = totals.sent, totals.received
			if totals.received > 0 {
				result.LatencyMS = totals.latencySum / float64(totals.received)
			}
			if len(totals.errors) > 0 {
				result.Error = strings.Join(totals.errors, "; ")
				if len(result.Error) > 240 {
					result.Error = result.Error[:240]
				}
			}
			done <- result
		}(carrier)
	}
	for range carriers {
		result := <-done
		for i, carrier := range carriers {
			if result.Carrier == carrier {
				results[i] = result
				break
			}
		}
	}
	return proto.NetworkProbePayload{SampledAt: time.Now().UnixMilli(), Results: results}
}

func probeTarget(address string) targetTotals {
	endpoint := &net.IPAddr{IP: net.ParseIP(address).To4()}
	conn, err := icmp.ListenPacket("ip4:icmp", "0.0.0.0")
	if err != nil {
		return targetTotals{err: fmt.Errorf("%s: %w", address, err)}
	}
	defer conn.Close()

	var total targetTotals
	id := os.Getpid() & 0xffff
	for attempt := 0; attempt < probeAttempts; attempt++ {
		seq := int(probeSequence.Add(1) % 65535)
		message := icmp.Message{
			Type: ipv4.ICMPTypeEcho,
			Code: 0,
			Body: &icmp.Echo{ID: id, Seq: seq, Data: []byte("server-panel-network-probe")},
		}
		packet, err := message.Marshal(nil)
		if err != nil {
			total.err = err
			continue
		}
		started := time.Now()
		if err := conn.SetDeadline(started.Add(probeTimeout)); err != nil {
			total.err = err
			break
		}
		if _, err := conn.WriteTo(packet, endpoint); err != nil {
			total.err = err
			break
		}
		total.sent++
		latency, err := waitForEcho(conn, endpoint, id, seq, started)
		if err != nil {
			var netErr net.Error
			if !errors.As(err, &netErr) || !netErr.Timeout() {
				total.err = err
			}
			continue
		}
		total.received++
		total.latencySum += float64(latency) / float64(time.Millisecond)
	}
	return total
}

func waitForEcho(conn *icmp.PacketConn, endpoint *net.IPAddr, id, seq int, started time.Time) (time.Duration, error) {
	buffer := make([]byte, 1500)
	for {
		n, peer, err := conn.ReadFrom(buffer)
		if err != nil {
			return 0, err
		}
		peerIP, ok := peer.(*net.IPAddr)
		if !ok || !peerIP.IP.Equal(endpoint.IP) {
			continue
		}
		message, err := icmp.ParseMessage(ipv4.ICMPTypeEchoReply.Protocol(), buffer[:n])
		if err != nil || message.Type != ipv4.ICMPTypeEchoReply {
			continue
		}
		echo, ok := message.Body.(*icmp.Echo)
		if ok && echo.ID == id && echo.Seq == seq {
			return time.Since(started), nil
		}
	}
}
