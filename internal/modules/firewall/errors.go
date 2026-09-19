package firewall

import "errors"

var (
	errBadPort   = errors.New("port must be 1-65535")
	errBadRange  = errors.New("port_end < port_start")
	errBadProto  = errors.New("protocol must be tcp/udp/tcp+udp")
	errBadAction = errors.New("action must be allow/deny")
	errBadSource = errors.New("source must be CIDR/IP/any/0.0.0.0/0")
)
