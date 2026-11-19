package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// WindowsEventQuery selects a bounded snapshot of one built-in Windows event channel.
// Events are returned newest first as XML; Follow and arbitrary XPath are unsupported.
type WindowsEventQuery struct {
	Channel string
	Lines   int
	Follow  bool
}

// WindowsEventSnapshot is a complete XML document; no rendered message is promised.
type WindowsEventSnapshot struct {
	XML string
}

// WindowsServiceResult reports individual query failures without treating them as inactive.
type WindowsServiceResult struct {
	Status string
	Error  string
}

var ErrWindowsOpsUnsupported = errors.New("Windows operations are unavailable on this platform")

func validateWindowsEventQuery(q WindowsEventQuery) (WindowsEventQuery, error) {
	if q.Follow {
		return q, errors.New("Windows event log follow is not supported")
	}
	switch strings.ToLower(q.Channel) {
	case "application":
		q.Channel = "Application"
	case "system":
		q.Channel = "System"
	case "security":
		q.Channel = "Security"
	default:
		return q, errors.New("channel must be Application, System, or Security")
	}
	if q.Lines <= 0 || q.Lines > 5000 {
		q.Lines = 200
	}
	return q, nil
}

// windowsFWSpec is serialized to the fixed PowerShell script, never interpolated as code.
type windowsFWSpec struct {
	Name     string `json:"name"`
	Protocol string `json:"protocol"`
	Port     string `json:"port"`
	Source   string `json:"source"`
	Action   string `json:"action"`
	Enabled  bool   `json:"enabled"`
}

func windowsFirewallSpecs(r FirewallRule) ([]windowsFWSpec, error) {
	if r.PortStart < 1 || r.PortStart > 65535 || r.PortEnd < r.PortStart || r.PortEnd > 65535 {
		return nil, errors.New("invalid port range")
	}
	var protocols []string
	switch r.Protocol {
	case "tcp", "udp":
		protocols = []string{r.Protocol}
	case "tcp/udp":
		protocols = []string{"tcp", "udp"}
	default:
		return nil, errors.New("protocol must be tcp, udp, or tcp/udp")
	}
	if r.Action != "allow" && r.Action != "deny" {
		return nil, errors.New("action must be allow or deny")
	}
	source := strings.TrimSpace(r.Source)
	switch source {
	case "", "any":
		source = "Any"
	default:
		if addr, err := netip.ParseAddr(source); err == nil {
			source = addr.String()
		} else if prefix, err := netip.ParsePrefix(source); err == nil {
			source = prefix.Masked().String()
		} else {
			return nil, errors.New("source must be an IP, CIDR, or any")
		}
	}
	port := fmt.Sprint(r.PortStart)
	if r.PortEnd != r.PortStart {
		port += fmt.Sprintf("-%d", r.PortEnd)
	}
	result := make([]windowsFWSpec, 0, len(protocols))
	for _, protocol := range protocols {
		spec := windowsFWSpec{Protocol: protocol, Port: port, Source: source, Action: r.Action, Enabled: r.Enabled}
		// Enabled is deliberately excluded: disabling the same rule targets the same identity.
		identity, _ := json.Marshal([]string{protocol, port, source, r.Action})
		sum := sha256.Sum256(identity)
		spec.Name = "server-panel-" + hex.EncodeToString(sum[:])
		result = append(result, spec)
	}
	return result, nil
}
