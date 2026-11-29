package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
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

// Firewalld tracks only rich rules added by this agent, never claims pre-existing rules.
type firewalldOwnedRule struct {
	Zone string `json:"zone"`
	Rule string `json:"rule"`
}

var firewalldMu sync.Mutex

func firewalldRule(r FirewallRule, protocol string) string {
	verdict := "accept"
	if r.Action == "deny" {
		verdict = "reject"
	}
	if src := ruleSource(r); src != "" {
		return fmt.Sprintf("rule family=%s source address=%s port port=%s protocol=%s %s", fwAddressFamily(src), src, fwFirewalldPorts(r), protocol, verdict)
	}
	return fmt.Sprintf("rule port port=%s protocol=%s %s", fwFirewalldPorts(r), protocol, verdict)
}

func applyFirewalld(rules []FirewallRule) error {
	firewalldMu.Lock()
	defer firewalldMu.Unlock()
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	path := filepath.Join(filepath.Dir(exe), ".firewalld-agent-rules.json")
	var owned []firewalldOwnedRule
	data, err := os.ReadFile(path)
	if err == nil {
		if err := json.Unmarshal(data, &owned); err != nil {
			return fmt.Errorf("read firewall ownership: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	save := func() error {
		f, err := os.CreateTemp(filepath.Dir(path), ".firewall-state-*")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		err = json.NewEncoder(f).Encode(owned)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		return os.Rename(f.Name(), path)
	}
	run := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), fwTimeout)
		defer cancel()
		output, err := exec.CommandContext(ctx, "firewall-cmd", args...).CombinedOutput()
		return strings.TrimSpace(string(output)), err
	}
	zone, err := run("--get-default-zone")
	if err != nil || zone == "" {
		return fmt.Errorf("get firewalld zone: %s (%v)", zone, err)
	}
	desired := map[firewalldOwnedRule]bool{}
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		for _, p := range protos(r) {
			desired[firewalldOwnedRule{zone, firewalldRule(r, p)}] = true
		}
	}
	// Confirm the state can be saved before changing any permanent rules.
	if err := save(); err != nil {
		return err
	}
	query := func(o firewalldOwnedRule) (bool, error) {
		output, err := run("--permanent", "--zone="+o.Zone, "--query-rich-rule="+o.Rule)
		if err == nil && output == "yes" {
			return true, nil
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 1 && output == "no" {
			return false, nil
		}
		return false, fmt.Errorf("query rich rule: %s (%v)", output, err)
	}
	// Check tracked entries even if still desired, so externally removed rules can be restored.
	for i := len(owned) - 1; i >= 0; i-- {
		o := owned[i]
		exists, err := query(o)
		if err != nil {
			return err
		}
		if exists && desired[o] {
			delete(desired, o)
			continue
		}
		if exists {
			if output, err := run("--permanent", "--zone="+o.Zone, "--remove-rich-rule="+o.Rule); err != nil {
				return fmt.Errorf("remove owned rich rule: %s (%w)", output, err)
			}
		}
		owned = append(owned[:i], owned[i+1:]...)
		if err := save(); err != nil {
			return err
		}
	}
	for o := range desired {
		exists, err := query(o)
		if err != nil {
			return err
		}
		if exists {
			continue
		}
		output, err := run("--permanent", "--zone="+o.Zone, "--add-rich-rule="+o.Rule)
		if err != nil {
			return fmt.Errorf("add rich rule: %s (%w)", output, err)
		}
		if strings.Contains(output, "ALREADY_ENABLED") {
			continue
		}
		owned = append(owned, o)
		if err := save(); err != nil {
			return err
		}
	}
	if output, err := run("--reload"); err != nil {
		return fmt.Errorf("reload firewalld: %s (%w)", output, err)
	}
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
				family := "ip"
				if strings.Contains(src, ":") {
					family = "ip6"
				}
				args = append(args, family, "saddr", src)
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
					fmt.Sprintf("--add-rich-rule=rule family=ipv4 port port=%s protocol=%s reject", fwFirewalldPorts(r), protocol))
			}
			return runFw("firewall-cmd", "--permanent",
				fmt.Sprintf("--add-port=%s/%s", fwFirewalldPorts(r), protocol))
		}
		if r.Action == "deny" {
			// firewalld rich rule 拒绝。
			return runFw("firewall-cmd", "--permanent",
				fmt.Sprintf("--add-rich-rule=rule family=%s source address=%s port port=%s protocol=%s reject", fwAddressFamily(src), src, fwFirewalldPorts(r), protocol))
		}
		// allow 同样走 rich-rule 带 source：与 deny 语义对称，
		// 否则 --add-port 会丢掉来源限制造成超放行。
		return runFw("firewall-cmd", "--permanent",
			fmt.Sprintf("--add-rich-rule=rule family=%s source address=%s port port=%s protocol=%s accept", fwAddressFamily(src), src, fwFirewalldPorts(r), protocol))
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

func fwAddressFamily(src string) string {
	if strings.Contains(src, ":") {
		return "ipv6"
	}
	return "ipv4"
}
func fwFirewalldPorts(r FirewallRule) string { return strings.ReplaceAll(ports(r), ":", "-") }
