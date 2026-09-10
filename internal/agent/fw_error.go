package agent

import "errors"

var errNoFW = errors.New("no supported firewall backend (ufw/firewalld/nft)")
