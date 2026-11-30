package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/example/server-panel/internal/proto"
)

// FirewallRule 与 Master 防火墙模块同构（JSON 下发）。
// 类型别名使本地规则与 proto.FirewallRule 完全互通。
type FirewallRule = proto.FirewallRule

// fwApplyMu 串行化全部 ApplyFirewall 后端分支，消除并发下发竞争。
var fwApplyMu sync.Mutex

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
func ApplyFirewall(rules []FirewallRule) error {
	fwApplyMu.Lock()
	defer fwApplyMu.Unlock()
	if runtime.GOOS == "windows" {
		return applyWindowsFirewall(rules)
	}
	be := detectFW()
	if be == "" {
		return errNoFW
	}
	// 防锁死守卫：排序、拦截 SSH 全局 deny、必要时补放行。
	rules = guardSSHRules(rules, detectSSHPorts())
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

func isAnySource(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "any", "0.0.0.0/0", "::/0":
		return true
	}
	return false
}

// guardSSHRules 按 Priority 稳定排序，拦截针对任意 SSH 端口的全局 deny，
// 并在存在 deny 规则时确保探测到的 SSH 端口有放行保护（不重复插入）。
// guardSSHRules 按 Priority 稳定排序，过滤掉针对任意 SSH 端口的全局 deny
// （防止锁死）；只要还存在生效的 deny 规则，就确保探测到的 SSH 端口有放行
// 保护（不重复插入）。
func guardSSHRules(rules []proto.FirewallRule, sshPorts []int) []proto.FirewallRule {
	sorted := append([]proto.FirewallRule(nil), rules...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].Priority < sorted[j].Priority
	})

	portSet := map[int]bool{}
	for _, p := range sshPorts {
		if p > 0 && p <= 65535 {
			portSet[p] = true
		}
	}
	if len(portSet) == 0 {
		return sorted
	}

	// 覆盖判断：规则端口范围是否包含某个 SSH 端口（TCP 类、全局 source）。
	coversSSH := func(r proto.FirewallRule) bool {
		if !r.Enabled || !isAnySource(r.Source) {
			return false
		}
		protoHit := false
		for _, p := range protos(r) {
			if p == "tcp" || p == "tcp/udp" {
				protoHit = true
			}
		}
		if !protoHit {
			return false
		}
		lo, hi := r.PortStart, r.PortStart
		if r.PortEnd > r.PortStart {
			hi = r.PortEnd
		}
		for p := range portSet {
			if p >= lo && p <= hi {
				return true
			}
		}
		return false
	}

	// 过滤掉针对 SSH 端口的全局 deny（防锁死）。
	filtered := sorted[:0]
	hasDeny := false
	for _, r := range sorted {
		if r.Enabled && r.Action == "deny" && coversSSH(r) {
			continue // 拦截：丢弃这条危险规则
		}
		if r.Enabled && r.Action == "deny" {
			hasDeny = true
		}
		filtered = append(filtered, r)
	}

	if !hasDeny {
		return filtered
	}

	// 确保 SSH 端口有全局 allow 覆盖，不重复插入。
	need := map[int]bool{}
	for p := range portSet {
		need[p] = true
	}
	for _, r := range filtered {
		if !r.Enabled || r.Action != "allow" || !isAnySource(r.Source) {
			continue
		}
		lo, hi := r.PortStart, r.PortStart
		if r.PortEnd > r.PortStart {
			hi = r.PortEnd
		}
		for p := lo; p <= hi; p++ {
			delete(need, p)
		}
	}

	out := filtered
	for _, p := range sortedInts(need) {
		out = append(out, proto.FirewallRule{
			Protocol: "tcp", PortStart: p, PortEnd: p, Source: "any",
			Action: "allow", Enabled: true, Priority: -1000,
			Comment: "panel ssh guard",
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Priority < out[j].Priority })
	return out
}

func sortedInts(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for v := range m {
		out = append(out, v)
	}
	sort.Ints(out)
	return out
}

// parseSSHConfigPorts 从 sshd_config 文本中解析所有 Port 指令（纯函数）。
func parseSSHConfigPorts(content string) []int {
	seen := map[int]bool{}
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.EqualFold(fields[0], "Port") {
			continue
		}
		for _, tok := range fields[1:] {
			for _, part := range strings.Split(tok, ",") {
				part = strings.TrimSpace(part)
				if n, err := strconv.Atoi(part); err == nil && n > 0 && n <= 65535 {
					seen[n] = true
				}
			}
		}
	}
	return sortedInts(seen)
}

// detectSSHPorts 探测本机 SSH 端口：读配置文件 + 补充 ss -tlnp，去重升序，默认 [22]。
func detectSSHPorts() []int {
	seen := map[int]bool{}
	readPorts := func(path string) {
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		for _, p := range parseSSHConfigPorts(string(data)) {
			seen[p] = true
		}
	}
	readPorts("/etc/ssh/sshd_config")
	if matches, err := filepath.Glob("/etc/ssh/sshd_config.d/*.conf"); err == nil {
		for _, path := range matches {
			readPorts(path)
		}
	}
	// ss -tlnp 补充实际监听端口（配置里可能没写）。
	if out, err := exec.Command("ss", "-tlnp").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 4 {
				continue
			}
			addr := fields[3]
			idx := strings.LastIndex(addr, ":")
			if idx < 0 || idx == len(addr)-1 {
				continue
			}
			if n, err := strconv.Atoi(addr[idx+1:]); err == nil && n > 0 && n <= 65535 {
				seen[n] = true
			}
		}
	}
	if len(seen) == 0 {
		return []int{22}
	}
	return sortedInts(seen)
}

// delUFW 删除一条规则在 ufw 中可能存在的全部形态。
func delUFW(r FirewallRule, p string) {
	_ = runFw("ufw", "delete", "allow", ports(r), "proto", p)
	_ = runFw("ufw", "delete", "deny", ports(r), "proto", p)
	if src := ruleSource(r); src != "" {
		_ = runFw("ufw", "delete", "allow", "from", src, "to", "any", "port", ports(r), "proto", p)
		_ = runFw("ufw", "delete", "deny", "from", src, "to", "any", "port", ports(r), "proto", p)
	}
}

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
	if protocol == "icmp" {
		return fmt.Sprintf("rule protocol value=\"icmp\" %s", verdict)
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

// nftCommand 允许测试注入；nil 时执行真实 nft 命令。
var nftCommand = func(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), fwTimeout)
	defer cancel()
	return exec.CommandContext(ctx, "nft", args...).CombinedOutput()
}

// nftTableCommands 生成完整 table inet panel 脚本行。
func nftTableCommands(rules []FirewallRule) []string {
	lines := []string{
		"table inet panel {",
		"  chain input {",
		"    type filter hook input priority -5; policy accept;",
	}
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		for _, p := range protos(r) {
			verdict := "accept"
			if r.Action == "deny" {
				verdict = "drop"
			}
			var srcClause string
			src := r.Source
			if src != "" && src != "0.0.0.0/0" && src != "any" {
				family := "ip"
				if strings.Contains(src, ":") {
					family = "ip6"
				}
				srcClause = family + " saddr " + src + " "
			}
			var commentClause string
			if r.Comment != "" {
				commentClause = " comment \"" + strings.ReplaceAll(r.Comment, "\"", "") + "\""
			}
			switch p {
			case "icmp":
				if srcClause == "" || !strings.Contains(src, ":") {
					lines = append(lines, "    "+srcClause+"ip protocol icmp "+verdict+commentClause)
				}
				if srcClause == "" || strings.Contains(src, ":") {
					lines = append(lines, "    "+srcClause+"meta l4proto ipv6-icmp "+verdict+commentClause)
				}
			default:
				dport := fmt.Sprintf("%d", r.PortStart)
				if r.PortEnd > r.PortStart {
					dport = fmt.Sprintf("%d-%d", r.PortStart, r.PortEnd)
				}
				lines = append(lines, "    "+srcClause+p+" dport "+dport+" "+verdict+commentClause)
			}
		}
	}
	lines = append(lines, "  }", "}")
	return lines
}

// applyNFT 原子安全更新：写临时文件 -> nft -c -f 校验 -> 备份当前 table ->
// 应用；失败时恢复备份。
func applyNFT(rules []FirewallRule) error {
	script := strings.Join(nftTableCommands(rules), "\n") + "\n"
	tmp, err := os.CreateTemp("", "panel-nft-*.nft")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(script); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if out, err := nftCommand("-c", "-f", tmp.Name()); err != nil {
		return fmt.Errorf("nft check: %s (%w)", strings.TrimSpace(string(out)), err)
	}

	// 备份当前 table inet panel（若有）。
	var backup []byte
	hasBackup := false
	if out, err := nftCommand("list", "table", "inet", "panel"); err == nil && len(out) > 0 {
		backup = out
		hasBackup = true
	}

	if out, err := nftCommand("-f", tmp.Name()); err != nil {
		if hasBackup {
			restore, rerr := os.CreateTemp("", "panel-nft-restore-*.nft")
			if rerr == nil {
				_, _ = restore.Write(backup)
				restore.Close()
				_, _ = nftCommand("delete", "table", "inet", "panel")
				_, _ = nftCommand("-f", restore.Name())
				os.Remove(restore.Name())
			}
		}
		return fmt.Errorf("nft apply: %s (%w)", strings.TrimSpace(string(out)), err)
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
		if protocol == "icmp" {
			// ufw 不直接支持按 ICMP 协议加规则，安全跳过而非报错。
			return nil
		}
		action := "allow"
		if r.Action == "deny" {
			action = "deny"
		}
		args := []string{action}
		if src != "any" {
			args = append(args, "from", src)
		}
		args = append(args, "to", "any", "port", ports(r), "proto", protocol)
		return runFw("ufw", args...)
	case "firewalld":
		if protocol == "icmp" {
			verdict := "accept"
			if r.Action == "deny" {
				verdict = "reject"
			}
			return runFw("firewall-cmd", "--permanent", fmt.Sprintf("--add-rich-rule=rule protocol value=\"icmp\" %s", verdict))
		}
		if src == "any" {
			if r.Action == "deny" {
				return runFw("firewall-cmd", "--permanent",
					fmt.Sprintf("--add-rich-rule=rule family=ipv4 port port=%s protocol=%s reject", fwFirewalldPorts(r), protocol))
			}
			return runFw("firewall-cmd", "--permanent",
				fmt.Sprintf("--add-port=%s/%s", fwFirewalldPorts(r), protocol))
		}
		if r.Action == "deny" {
			return runFw("firewall-cmd", "--permanent",
				fmt.Sprintf("--add-rich-rule=rule family=%s source address=%s port port=%s protocol=%s reject", fwAddressFamily(src), src, fwFirewalldPorts(r), protocol))
		}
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

// ==================== 原生实时巡检 ====================

const panelRuleMark = "panel"

// fwCommand 执行只读巡检命令，返回合并输出。
func fwCommand(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), fwTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	return string(out), err
}

func cmdAvailable(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func truncateRaw(s string) string {
	const max = 16 << 10
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n...[truncated]"
}

func isPanelManaged(s string) bool {
	return strings.Contains(strings.ToLower(s), panelRuleMark)
}

// 巡检解析正则。
var (
	reRichProto  = regexp.MustCompile(`protocol\s+value="?([a-z0-9]+)"?`)
	reRichSource = regexp.MustCompile(`source\s+address=(\S+)`)
	reRichPort   = regexp.MustCompile(`port\s+port=([\d\-]+)`)
	reNftProto   = regexp.MustCompile(`\b(tcp|udp|icmp|icmpv6)\b`)
	reNftPort    = regexp.MustCompile(`dport\s+(\d+(?:-\d+)?)`)
	reNftSaddr   = regexp.MustCompile(`\b(?:ip|ip6)\s+saddr\s+(\S+)`)
	reIptProto   = regexp.MustCompile(`\s-p\s+(\S+)`)
	reIptPort    = regexp.MustCompile(`--dports?\s+(\S+)`)
	reIptSource  = regexp.MustCompile(`\s-s\s+(\S+)`)
	reIptComment = regexp.MustCompile(`--comment\s+"([^"]*)"`)
)

// parseUFWStatus 解析 `ufw status verbose` 输出（纯函数）。
func parseUFWStatus(out string) (engine string, active bool, defaultIn, defaultOut string, rules []proto.FirewallLiveRule) {
	engine = "ufw"
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		lower := strings.ToLower(line)
		switch {
		case strings.HasPrefix(lower, "status:"):
			status := strings.TrimSpace(line[len("status:"):])
			active = strings.EqualFold(status, "active")
		case strings.HasPrefix(lower, "default incoming:"):
			defaultIn = strings.TrimSpace(line[len("default incoming:"):])
		case strings.HasPrefix(lower, "default outgoing:"):
			defaultOut = strings.TrimSpace(line[len("default outgoing:"):])
		case strings.HasPrefix(lower, "default:"):
			// `Default: deny (incoming), allow (outgoing), disabled (routed)`
			rest := strings.TrimSpace(line[len("default:"):])
			parts := strings.Split(rest, ",")
			for _, part := range parts {
				part = strings.TrimSpace(part)
				if strings.Contains(part, "incoming") {
					defaultIn = strings.TrimSpace(strings.SplitN(part, "(", 2)[0])
				} else if strings.Contains(part, "outgoing") {
					defaultOut = strings.TrimSpace(strings.SplitN(part, "(", 2)[0])
				}
			}
		}
	}
	num := 0
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		// UFW 表头为 "To Action From"：action 通常在第二列，也兼容第一列。
		actionIdx := -1
		action := ""
		for i, f := range fields {
			lf := strings.ToLower(f)
			if lf == "allow" || lf == "deny" || lf == "reject" || lf == "limit" {
				actionIdx, action = i, lf
				break
			}
		}
		if actionIdx < 0 {
			continue
		}
		num++
		rule := proto.FirewallLiveRule{Number: num, Action: action, Protocol: "all", Source: "any", Raw: line}
		// 从整行提取端口/协议（形如 22/tcp、8000:8100/udp）。
		for _, f := range fields {
			if strings.Contains(f, "/") {
				parts := strings.SplitN(f, "/", 2)
				rule.Port = parts[0]
				rule.Protocol = parts[1]
				break
			}
		}
		// UFW status 的 From 列紧随 ALLOW/DENY [IN/OUT]。
		from := actionIdx + 1
		if from < len(fields) && strings.EqualFold(fields[from], "out") {
			continue // 面板规则仅匹配入站规则。
		}
		if from < len(fields) && strings.EqualFold(fields[from], "in") {
			from++
		}
		if from < len(fields) && fields[from] != "#" {
			rule.Source = fields[from]
		}
		// 显式 proto 子句。
		for i := 0; i < len(fields)-1; i++ {
			if strings.EqualFold(fields[i], "proto") {
				rule.Protocol = fields[i+1]
			}
			if strings.EqualFold(fields[i], "from") {
				rule.Source = fields[i+1]
			}
		}
		// comment 支持 `# comment "..."` 或 `comment "..."`。
		if idx := strings.Index(line, "#"); idx >= 0 && idx < len(line) {
			comment := strings.TrimSpace(line[idx+1:])
			comment = strings.TrimPrefix(comment, "comment ")
			rule.Comment = strings.Trim(comment, "\"[] ")
		}
		if strings.Contains(strings.ToLower(line), "(v6)") && strings.EqualFold(rule.Source, "Anywhere") {
			rule.Source = "Anywhere (v6)"
		}
		rule.Managed = isPanelManaged(rule.Comment)
		rules = append(rules, rule)
	}
	return
}

// parseFirewalldStatus 解析 `firewall-cmd --list-all` 输出（纯函数）。
func parseFirewalldStatus(out string) (engine string, active bool, rules []proto.FirewallLiveRule) {
	engine = "firewalld"
	active = true
	num := 0
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "--") {
			continue
		}
		// rich rules 的子行：以 "rule " 开头，无冒号分隔。
		if strings.HasPrefix(line, "rule ") {
			num++
			action := "allow"
			lower := strings.ToLower(line)
			if strings.Contains(lower, "reject") || strings.Contains(lower, "drop") {
				action = "deny"
			}
			protocol := "all"
			if m := reRichProto.FindStringSubmatch(lower); len(m) > 1 {
				protocol = m[1]
			}
			source := "any"
			if m := reRichSource.FindStringSubmatch(line); len(m) > 1 {
				source = m[1]
			}
			port := ""
			if m := reRichPort.FindStringSubmatch(line); len(m) > 1 {
				port = strings.ReplaceAll(m[1], "-", ":")
			}
			rules = append(rules, proto.FirewallLiveRule{Number: num, Action: action, Protocol: protocol, Port: port, Source: source, Raw: line, Managed: isPanelManaged(line)})
			continue
		}
		idx := strings.Index(line, ":")
		if idx < 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		value := strings.TrimSpace(line[idx+1:])
		if key == "target" {
			continue
		}
		if strings.EqualFold(key, "rich rules") {
			// 标题行本身没有规则内容，子行在上面处理。
			continue
		}
		if value == "" {
			continue
		}
		switch key {
		case "services", "ports", "protocols":
			for _, item := range strings.Fields(value) {
				num++
				rule := proto.FirewallLiveRule{Number: num, Action: "allow", Protocol: "all", Source: "any", Raw: line, Managed: isPanelManaged(item)}
				if key == "ports" {
					parts := strings.SplitN(item, "/", 2)
					rule.Port = parts[0]
					if len(parts) == 2 {
						rule.Protocol = parts[1]
					}
				} else if key == "protocols" {
					rule.Protocol = item
				}
				rules = append(rules, rule)
			}
		default:
			// 其他字段（如 masquerade、forward-ports）暂不展开为规则。
		}
	}
	return
}

// parseNftRuleset 解析 `nft list ruleset` 输出（纯函数）。
func parseNftRuleset(out string) (engine string, rules []proto.FirewallLiveRule) {
	engine = "nftables"
	num := 0
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "table ") ||
			strings.HasPrefix(line, "chain ") || strings.HasPrefix(line, "set ") ||
			strings.HasPrefix(line, "type ") {
			continue
		}
		lower := strings.ToLower(line)
		action := ""
		switch {
		case strings.Contains(lower, " drop"):
			action = "deny"
		case strings.Contains(lower, " reject"):
			action = "reject"
		case strings.Contains(lower, " accept"):
			action = "allow"
		}
		if action == "" {
			continue
		}
		num++
		rule := proto.FirewallLiveRule{Number: num, Action: action, Protocol: "all", Source: "any", Raw: line, Managed: isPanelManaged(line)}
		if m := reNftProto.FindStringSubmatch(lower); len(m) > 1 {
			rule.Protocol = m[1]
		} else if strings.Contains(lower, "ip6 nexthdr icmpv6") || strings.Contains(lower, "meta l4proto ipv6-icmp") || strings.Contains(lower, "ip protocol icmp") {
			rule.Protocol = "icmp"
		}
		if m := reNftPort.FindStringSubmatch(lower); len(m) > 1 {
			rule.Port = strings.ReplaceAll(m[1], "-", ":")
		}
		if m := reNftSaddr.FindStringSubmatch(line); len(m) > 1 {
			rule.Source = m[1]
		}
		if idx := strings.Index(line, "comment \""); idx >= 0 {
			rest := line[idx+len("comment \""):]
			if end := strings.Index(rest, "\""); end >= 0 {
				rule.Comment = rest[:end]
				rule.Managed = isPanelManaged(rule.Comment)
			}
		}
		rules = append(rules, rule)
	}
	return
}

// parseIptablesSave 解析 `iptables-save`/`ip6tables-save` 输出（纯函数）。
func parseIptablesSave(out string) (engine string, rules []proto.FirewallLiveRule) {
	engine = "iptables"
	num := 0
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ":") ||
			strings.HasPrefix(line, "*") || line == "COMMIT" {
			continue
		}
		num++
		lower := strings.ToLower(line)
		action := "allow"
		if strings.Contains(lower, " -j drop") || strings.HasSuffix(lower, " -j drop") {
			action = "deny"
		} else if strings.Contains(lower, " -j reject") || strings.HasSuffix(lower, " -j reject") {
			action = "reject"
		}
		rule := proto.FirewallLiveRule{Number: num, Action: action, Protocol: "all", Source: "any", Raw: line, Managed: isPanelManaged(line)}
		if m := reIptProto.FindStringSubmatch(lower); len(m) > 1 {
			rule.Protocol = m[1]
		}
		if m := reIptPort.FindStringSubmatch(lower); len(m) > 1 {
			rule.Port = m[1]
		}
		if m := reIptSource.FindStringSubmatch(line); len(m) > 1 {
			rule.Source = m[1]
		}
		if m := reIptComment.FindStringSubmatch(line); len(m) > 1 {
			rule.Comment = m[1]
			rule.Managed = isPanelManaged(rule.Comment)
		}
		rules = append(rules, rule)
	}
	return
}

// InspectFirewall 按激活优先级探测引擎并采集本机防火墙实时快照（只读）。
func InspectFirewall() proto.FirewallInspectResult {
	if runtime.GOOS == "windows" {
		return inspectWindowsFirewall()
	}
	result := proto.FirewallInspectResult{
		ObservedAt: time.Now().UTC().Format(time.RFC3339),
		SSHPorts:   detectSSHPorts(),
		Rules:      []proto.FirewallLiveRule{},
	}

	// 1) ufw active
	if cmdAvailable("ufw") {
		out, err := fwCommand("ufw", "status", "verbose")
		if err == nil {
			engine, active, din, dout, rules := parseUFWStatus(out)
			result.Engine, result.Active, result.DefaultIn, result.DefaultOut, result.Rules = engine, active, din, dout, rules
			result.Raw = truncateRaw(out)
			if active {
				return result
			}
		}
	}

	// 2) firewalld active
	if cmdAvailable("firewall-cmd") {
		if state, err := fwCommand("firewall-cmd", "--state"); err == nil && strings.EqualFold(strings.TrimSpace(state), "active") {
			out, err := fwCommand("firewall-cmd", "--list-all")
			if err == nil {
				engine, active, rules := parseFirewalldStatus(out)
				result.Engine, result.Active, result.Rules = engine, active, rules
				result.Raw = truncateRaw(out)
				return result
			}
		}
	}

	// 3) nftables
	if cmdAvailable("nft") {
		out, err := fwCommand("nft", "list", "ruleset")
		if err == nil && strings.Contains(out, "table ") {
			engine, rules := parseNftRuleset(out)
			result.Engine, result.Active, result.Rules = engine, len(rules) > 0, rules
			result.Raw = truncateRaw(out)
			return result
		}
	}

	// 4) iptables
	for _, bin := range []string{"iptables-save", "ip6tables-save"} {
		if !cmdAvailable(bin) {
			continue
		}
		out, err := fwCommand(bin)
		if err == nil && strings.Contains(out, "-A ") {
			engine, rules := parseIptablesSave(out)
			result.Engine, result.Active, result.Rules = engine, len(rules) > 0, rules
			result.Raw = truncateRaw(out)
			return result
		}
	}

	// 5) 已安装未激活 / none
	switch {
	case cmdAvailable("ufw"):
		result.Engine = "ufw"
	case cmdAvailable("firewall-cmd"):
		result.Engine = "firewalld"
	case cmdAvailable("nft"):
		result.Engine = "nftables"
	case cmdAvailable("iptables"):
		result.Engine = "iptables"
	default:
		result.Engine = "none"
	}
	result.Active = false
	return result
}
