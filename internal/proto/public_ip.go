package proto

import "net/netip"

// PublicIP rejects private, link-local and special-use addresses.
func PublicIP(raw string) string {
	ip, err := netip.ParseAddr(raw)
	if err != nil {
		return ""
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return ""
	}
	for _, cidr := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32"} {
		if netip.MustParsePrefix(cidr).Contains(ip) {
			return ""
		}
	}
	return ip.String()
}

// HostPublicIPs prefers the direct connection peer for NAT hosts. Forwarded
// headers are deliberately excluded because the sender can supply them.
func HostPublicIPs(v4, v6, peer string) (string, string) {
	v4, v6 = PublicIP(v4), PublicIP(v6)
	if p := PublicIP(peer); p != "" {
		ip, _ := netip.ParseAddr(p)
		if ip.Is4() {
			v4 = p
		} else {
			v6 = p
		}
	}
	if ip, err := netip.ParseAddr(v4); err == nil && !ip.Is4() {
		v4 = ""
	}
	if ip, err := netip.ParseAddr(v6); err == nil && ip.Is4() {
		v6 = ""
	}
	return v4, v6
}
