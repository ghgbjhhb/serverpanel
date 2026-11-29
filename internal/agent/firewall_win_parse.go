package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
)

// windowsManagedGroup 是本面板在 Windows Defender Firewall 中使用的规则组名。
const windowsManagedGroup = "Server Panel Managed"

// winFirewallProfile 对应 PowerShell 脚本输出的单个防火墙配置文件。
type winFirewallProfile struct {
	Name                  string `json:"Name"`
	Enabled               bool   `json:"Enabled"`
	DefaultInboundAction  string `json:"DefaultInboundAction"`
	DefaultOutboundAction string `json:"DefaultOutboundAction"`
}

// winFirewallRule 对应 PowerShell 脚本输出的一条防火墙规则。
type winFirewallRule struct {
	Name          string      `json:"Name"`
	DisplayName   string      `json:"DisplayName"`
	Group         string      `json:"Group"`
	Direction     string      `json:"Direction"`
	Action        string      `json:"Action"`
	Enabled       bool        `json:"Enabled"`
	Protocol      string      `json:"Protocol"`
	LocalPort     interface{} `json:"LocalPort"`
	RemoteAddress interface{} `json:"RemoteAddress"`
}

// winFirewallDocument 是 PowerShell 脚本输出的 JSON 文档。
type winFirewallDocument struct {
	Profiles json.RawMessage `json:"profiles"`
	Rules    json.RawMessage `json:"rules"`
}

// parseWindowJSONArrayOrObject 兼容 JSON 顶层为数组或单个对象的两种形态。
// PowerShell 在只有一项时 ConvertTo-Json 常输出单对象而非数组。
func parseWindowJSONArrayOrObject(raw json.RawMessage) []json.RawMessage {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	if trimmed[0] == '[' {
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err == nil {
			return items
		}
	}
	return []json.RawMessage{raw}
}

// joinJSONStrings 把单个字符串或字符串数组拼成逗号分隔文本；PowerShell 的
// LocalPort/RemoteAddress 在单值时输出字符串，多值时输出数组。
func joinJSONStrings(v interface{}) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []interface{}:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ",")
	}
	return fmt.Sprint(v)
}

// normalizeWinFirewallAction 把 Windows 的 Block/Allow/NotConfigured 归一化。
func normalizeWinFirewallAction(action string) string {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "allow", "allowed":
		return "allow"
	case "block", "deny", "blocked":
		return "deny"
	default:
		return "unknown"
	}
}

// parseWindowsFirewallJSON 解析 PowerShell 只读巡检输出的 JSON 快照（纯函数）。
// Engine 固定为 windows，Active 取决于任一 Profile 启用；SSH/RDP 端口固定为
// [3389, 22]，保证 Windows 面板展示与防锁死守卫口径一致。
func parseWindowsFirewallJSON(raw []byte) proto.FirewallInspectResult {
	result := proto.FirewallInspectResult{
		Engine:     "windows",
		SSHPorts:   []int{3389, 22},
		Rules:      []proto.FirewallLiveRule{},
		ObservedAt: time.Now().UTC().Format(time.RFC3339),
	}
	var doc winFirewallDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		result.Error = fmt.Sprintf("parse firewall JSON: %v", err)
		return result
	}
	// Active 为任一 Profile 启用即为 true。
	for _, item := range parseWindowJSONArrayOrObject(doc.Profiles) {
		var p winFirewallProfile
		if err := json.Unmarshal(item, &p); err != nil {
			continue
		}
		if p.Enabled {
			result.Active = true
		}
		if result.DefaultIn == "" || result.DefaultIn == "unknown" {
			result.DefaultIn = normalizeWinFirewallAction(p.DefaultInboundAction)
		}
		if result.DefaultOut == "" || result.DefaultOut == "unknown" {
			result.DefaultOut = normalizeWinFirewallAction(p.DefaultOutboundAction)
		}
	}
	if result.DefaultIn == "" {
		result.DefaultIn = "unknown"
	}
	if result.DefaultOut == "" {
		result.DefaultOut = "unknown"
	}
	for i, item := range parseWindowJSONArrayOrObject(doc.Rules) {
		var r winFirewallRule
		if err := json.Unmarshal(item, &r); err != nil {
			continue
		}
		src := joinJSONStrings(r.RemoteAddress)
		if src == "" {
			src = "any"
		}
		comment := r.DisplayName
		if r.Name != "" && r.Name != r.DisplayName {
			comment = strings.TrimSpace(r.Name + " " + r.DisplayName)
		}
		result.Rules = append(result.Rules, proto.FirewallLiveRule{
			Number:   i + 1,
			Action:   normalizeWinFirewallAction(r.Action),
			Protocol: strings.ToLower(strings.TrimSpace(r.Protocol)),
			Port:     joinJSONStrings(r.LocalPort),
			Source:   src,
			Comment:  comment,
			Managed:  r.Group == windowsManagedGroup,
			Raw:      strings.TrimSpace(string(item)),
		})
	}
	return result
}

// windowsCriticalPorts 是禁止全局 deny 的远程管理端口（RDP 与 SSH）。
var windowsCriticalPorts = []int{3389, 22}

// portRangeHitsCritical 判断 [lo, hi] 是否包含关键端口。
func portRangeHitsCritical(lo, hi int) bool {
	for _, critical := range windowsCriticalPorts {
		if lo <= critical && critical <= hi {
			return true
		}
	}
	return false
}

// guardWindowsCriticalPorts 过滤掉针对 RDP 3389 / SSH 22 的全局 deny 规则，
// 防止远程 Windows 机器因面板下发规则而锁死。source 为空/any/0.0.0.0/0/::/0
// 均视为全局范围；端口来自规则的 PortStart/PortEnd 区间。
func guardWindowsCriticalPorts(rules []proto.FirewallRule) []proto.FirewallRule {
	out := make([]proto.FirewallRule, 0, len(rules))
	for _, r := range rules {
		if r.Enabled && strings.EqualFold(strings.TrimSpace(r.Action), "deny") && isAnySource(r.Source) {
			protoLower := strings.ToLower(strings.TrimSpace(r.Protocol))
			if protoLower == "" || protoLower == "tcp" || protoLower == "tcp/udp" {
				lo, hi := r.PortStart, r.PortStart
				if r.PortEnd > r.PortStart {
					hi = r.PortEnd
				}
				if portRangeHitsCritical(lo, hi) {
					continue // 拦截：丢弃这条危险规则
				}
			}
		}
		out = append(out, r)
	}
	return out
}
