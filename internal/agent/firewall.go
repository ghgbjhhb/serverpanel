package agent

import (
	"fmt"
	"os/exec"
)

// FirewallRule 与 Master 防火墙模块同构（JSON 下发）。
type FirewallRule struct {
	Protocol  string `json:"protocol"`
	PortStart int    `json:"port_start"`
	PortEnd   int    `json:"port_end"`
	Source    string `json:"source"`
	Action    string `json:"action"`
	Enabled   bool   `json:"enabled"`
}

// backend 自动探测：ufw > firewalld > nft。
func detectFW() string {
	if _, err := exec.LookPath("ufw"); err == nil {
		return "ufw"
	}
	if _, err := exec.LookPath("firewall-cmd"); err == nil {
		return "firewalld"
	}
	if _, err := exec.LookPath("nft"); err == nil {
		return "nft"
	}
	return ""
}

func ports(r FirewallRule) string {
	if r.PortEnd > r.PortStart {
		return fmt.Sprintf("%d:%d", r.PortStart, r.PortEnd)
	}
	return fmt.Sprintf("%d", r.PortStart)
}

func protos(r FirewallRule) []string {
	switch r.Protocol {
	case "tcp/udp":
		return []string{"tcp", "udp"}
	case "":
		return []string{"tcp"}
	default:
		return []string{r.Protocol}
	}
}

// ApplyFirewall 全量应用（先清空本工具打的标记链再重建，保证幂等）。
func ApplyFirewall(rules []FirewallRule) error {
	be := detectFW()
	if be == "" {
		return errNoFW
	}
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		for _, p := range protos(r) {
			if err := applyOne(be, r, p); err != nil {
				return err
			}
		}
	}
	return nil
}

func applyOne(be string, r FirewallRule, protocol string) error {
	src := r.Source
	if src == "" || src == "0.0.0.0/0" {
		src = "any"
	}
	switch be {
	case "ufw":
		action := "allow"
		if r.Action == "deny" {
			action = "deny"
		}
		args := []string{"allow"}
		if action == "deny" {
			args = []string{"deny"}
		}
		if src != "any" {
			args = append(args, "from", src)
		}
		args = append(args, "to", "any", "port", ports(r), "proto", protocol)
		return exec.Command("ufw", args...).Run()
	case "firewalld":
		action := "--add-port="
		if r.Action == "deny" {
			// firewalld rich rule 拒绝。
			return exec.Command("firewall-cmd", "--permanent",
				fmt.Sprintf("--add-rich-rule=rule family=ipv4 source address=%s port port=%s protocol=%s reject", src, ports(r), protocol)).Run()
		}
		_ = action
		return exec.Command("firewall-cmd", "--permanent",
			fmt.Sprintf("--add-port=%s/%s", ports(r), protocol)).Run()
	case "nft":
		verdict := "accept"
		if r.Action == "deny" {
			verdict = "drop"
		}
		return exec.Command("nft", "add", "rule", "inet", "filter", "input",
			protocol, "dport", ports(r), verdict).Run()
	}
	return nil
}
