package agent

import (
	"context"
	"fmt"
	"os/exec"
	"time"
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

// fwTimeout 每条防火墙命令超时：ufw 锁等待可能很久，30s 熔断避免挂死 Agent。
const fwTimeout = 30 * time.Second

// runFw 带超时的系统命令执行：ctx 由本次调用创建并释放，无泄漏。
func runFw(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), fwTimeout)
	defer cancel()
	return exec.CommandContext(ctx, name, args...).Run()
}

// ApplyFirewall 全量应用。nft 用独立 table inet panel，可幂等重建。
// ufw/firewalld 无期望态查询能力：先做"删除同端口旧规则"再添加，
// 保证删除规则/改 deny 后旧 allow 不会残留。
// 注意：disabled 规则也必须走删除分支——全量下发的语义是期望态，
// 只跳过添加而不删除会让"面板里禁用"形同虚设。
func ApplyFirewall(rules []FirewallRule) error {
	be := detectFW()
	if be == "" {
		return errNoFW
	}
	switch be {
	case "nft":
		return applyNFT(rules)
	case "ufw":
		return applyUFW(rules)
	case "firewalld":
		return applyFirewalld(rules)
	}
	return errNoFW
}

// delUFW 删除一条规则在 ufw 中可能存在的全部形态：
// 无来源的 allow/deny，以及带来源的 allow/deny（历史版本按 from 落过规则）。
func delUFW(r FirewallRule, p string) {
	_ = runFw("ufw", "delete", "allow", ports(r), "proto", p)
	_ = runFw("ufw", "delete", "deny", ports(r), "proto", p)
	if src := ruleSource(r); src != "" {
		_ = runFw("ufw", "delete", "allow", "from", src, "to", "any", "port", ports(r), "proto", p)
		_ = runFw("ufw", "delete", "deny", "from", src, "to", "any", "port", ports(r), "proto", p)
	}
}

// ruleSource 返回规则来源（any 形态返回空，无 from 子句）。
func ruleSource(r FirewallRule) string {
	if r.Source == "" || r.Source == "0.0.0.0/0" || r.Source == "any" {
		return ""
	}
	return r.Source
}

// applyUFW 幂等：disabled 只删除（撤下旧规则），enabled 先删后加。
func applyUFW(rules []FirewallRule) error {
	for _, r := range rules {
		for _, p := range protos(r) {
			delUFW(r, p)
			if !r.Enabled {
				continue
			}
			if err := applyOne("ufw", r, p); err != nil {
				return err
			}
		}
	}
	return nil
}

// delFirewalld 摘除一条规则在 firewalld 中的三种形态：
// --add-port、无来源 rich-rule、带当前来源的 rich-rule（allow/reject 都试）。
func delFirewalld(r FirewallRule, p string) {
	_ = runFw("firewall-cmd", "--permanent", fmt.Sprintf("--remove-port=%s/%s", ports(r), p))
	for _, verdict := range []string{"accept", "reject"} {
		_ = runFw("firewall-cmd", "--permanent",
			fmt.Sprintf("--remove-rich-rule=rule family=ipv4 port port=%s protocol=%s %s", ports(r), p, verdict))
		if src := ruleSource(r); src != "" {
			_ = runFw("firewall-cmd", "--permanent",
				fmt.Sprintf("--remove-rich-rule=rule family=ipv4 source address=%s port port=%s protocol=%s %s", src, ports(r), p, verdict))
		}
	}
}

// applyFirewalld 幂等：disabled 只删除，enabled 先删后加，最后统一 reload。
func applyFirewalld(rules []FirewallRule) error {
	for _, r := range rules {
		for _, p := range protos(r) {
			delFirewalld(r, p)
			if !r.Enabled {
				continue
			}
			if err := applyOne("firewalld", r, p); err != nil {
				return err
			}
		}
	}
	_ = runFw("firewall-cmd", "--reload")
	return nil
}

func applyNFT(rules []FirewallRule) error {
	_ = runFw("nft", "delete", "table", "inet", "panel")
	if err := runFw("nft", "add", "table", "inet", "panel"); err != nil {
		return err
	}
	if err := runFw("nft", "add", "chain", "inet", "panel", "input",
		"{", "type", "filter", "hook", "input", "priority", "-5", ";", "policy", "accept", ";", "}"); err != nil {
		return err
	}
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		for _, p := range protos(r) {
			args := []string{"add", "rule", "inet", "panel", "input"}
			src := r.Source
			if src != "" && src != "0.0.0.0/0" && src != "any" {
				args = append(args, "ip", "saddr", src)
			}
			dport := fmt.Sprintf("%d", r.PortStart)
			if r.PortEnd > r.PortStart {
				dport = fmt.Sprintf("%d-%d", r.PortStart, r.PortEnd)
			}
			verdict := "accept"
			if r.Action == "deny" {
				verdict = "drop"
			}
			args = append(args, p, "dport", dport, verdict)
			if err := runFw("nft", args...); err != nil {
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
		return runFw("ufw", args...)
	case "firewalld":
		// src=="any" 时省略 source 子句：rich-rule 的 source address 不接受 "any"，
		// 传 "any" 会被 firewall-cmd 拒绝。allow-all 退化为 --add-port，
		// deny-all 用无 source 的 rich-rule。
		if src == "any" {
			if r.Action == "deny" {
				return runFw("firewall-cmd", "--permanent",
					fmt.Sprintf("--add-rich-rule=rule family=ipv4 port port=%s protocol=%s reject", ports(r), protocol))
			}
			return runFw("firewall-cmd", "--permanent",
				fmt.Sprintf("--add-port=%s/%s", ports(r), protocol))
		}
		if r.Action == "deny" {
			// firewalld rich rule 拒绝。
			return runFw("firewall-cmd", "--permanent",
				fmt.Sprintf("--add-rich-rule=rule family=ipv4 source address=%s port port=%s protocol=%s reject", src, ports(r), protocol))
		}
		// allow 同样走 rich-rule 带 source：与 deny 语义对称，
		// 否则 --add-port 会丢掉来源限制造成超放行。
		return runFw("firewall-cmd", "--permanent",
			fmt.Sprintf("--add-rich-rule=rule family=ipv4 source address=%s port port=%s protocol=%s accept", src, ports(r), protocol))
	case "nft":
		verdict := "accept"
		if r.Action == "deny" {
			verdict = "drop"
		}
		return runFw("nft", "add", "rule", "inet", "filter", "input",
			protocol, "dport", ports(r), verdict)
	}
	return nil
}
