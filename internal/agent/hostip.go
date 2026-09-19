package agent

import (
	"net"

	"github.com/example/server-panel/internal/proto"
)

// FillIPs reports public interface addresses; Master supplies the NAT peer address.
func FillIPs(h *proto.HostInfo) {
	ifs, err := net.Interfaces()
	if err != nil {
		return
	}
	for _, inf := range ifs {
		if inf.Flags&net.FlagUp == 0 || inf.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := inf.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || proto.PublicIP(ip.String()) == "" {
				continue
			}
			if ip.To4() != nil && h.IPv4 == "" {
				h.IPv4 = ip.String()
			} else if ip.To4() == nil && h.IPv6 == "" {
				h.IPv6 = ip.String()
			}
		}
		if h.IPv4 != "" && h.IPv6 != "" {
			return
		}
	}
}
