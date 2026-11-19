package master

import (
	"net"
	"net/http"
	"sort"

	"github.com/gin-gonic/gin"
)

// interfaceIPs returns distinct, usable addresses in a stable order.
func interfaceIPs(addrs []net.Addr) []string {
	seen := make(map[string]struct{})
	ips := make([]string, 0, len(addrs))
	for _, addr := range addrs {
		var ip net.IP
		switch v := addr.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() {
			continue
		}
		value := ip.String()
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		ips = append(ips, value)
	}
	sort.Strings(ips)
	return ips
}

func (a *App) handleInterfaceIPs(c *gin.Context) {
	interfaces, err := net.Interfaces()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list network interfaces"})
		return
	}
	var addrs []net.Addr
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		interfaceAddrs, err := iface.Addrs()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list interface addresses"})
			return
		}
		addrs = append(addrs, interfaceAddrs...)
	}
	localIPs := interfaceIPs(addrs)
	public := publicIPs(localIPs, panelPublicIP.lookup(c.Request.Context()))
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"ips": localIPs, "public_ips": public})
}
