//go:build windows

package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
)

// windowsFirewallInspectScript 只读查询 Windows Defender Firewall 配置文件与
// 最多 200 条入站规则（含端口/地址过滤器），输出 JSON 交 parseWindowsFirewallJSON。
// 脚本固定、不含外部插值；-EncodedCommand 传递避免命令行转义问题。
const windowsFirewallInspectScript = `$ErrorActionPreference = 'Stop'
$profiles = @(Get-NetFirewallProfile -ErrorAction Stop | ForEach-Object {
  [pscustomobject]@{
    Name = $_.Name
    Enabled = [bool]$_.Enabled
    DefaultInboundAction = [string]$_.DefaultInboundAction
    DefaultOutboundAction = [string]$_.DefaultOutboundAction
  }
})
$rules = @(Get-NetFirewallRule -Direction Inbound -ErrorAction Stop |
  Select-Object -First 200 |
  ForEach-Object {
    $r = $_
    $ports = @($r | Get-NetFirewallPortFilter -ErrorAction SilentlyContinue | Select-Object -ExpandProperty LocalPort -ErrorAction SilentlyContinue)
    $addrs = @($r | Get-NetFirewallAddressFilter -ErrorAction SilentlyContinue | Select-Object -ExpandProperty RemoteAddress -ErrorAction SilentlyContinue)
    [pscustomobject]@{
      Name = [string]$r.Name
      DisplayName = [string]$r.DisplayName
      Group = [string]$r.Group
      Direction = [string]$r.Direction
      Action = [string]$r.Action
      Enabled = [bool]$r.Enabled
      Protocol = [string]$r.Protocol
      LocalPort = @($ports | Where-Object { $_ -ne 'Any' })
      RemoteAddress = @($addrs | Where-Object { $_ -ne 'Any' })
    }
  })
[pscustomobject]@{ profiles = $profiles; rules = $rules } | ConvertTo-Json -Depth 5 -Compress
`

// inspectWindowsFirewall 采集 Windows 防火墙只读快照。
func inspectWindowsFirewall() proto.FirewallInspectResult {
	result := proto.FirewallInspectResult{
		Engine:     "windows",
		SSHPorts:   []int{3389, 22},
		Rules:      []proto.FirewallLiveRule{},
		ObservedAt: time.Now().UTC().Format(time.RFC3339),
	}
	name, err := windowsSystemExecutable("WindowsPowerShell", "v1.0", "powershell.exe")
	if err != nil {
		result.Error = err.Error()
		return result
	}
	ctx, cancel := context.WithTimeout(context.Background(), fwTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", windowsEncodedCommand(windowsFirewallInspectScript))
	out := &windowsLimitedBuffer{limit: windowsOpsOutputLimit}
	stderr := &windowsLimitedBuffer{limit: 8192}
	cmd.Stdout, cmd.Stderr = out, stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		result.Error = fmt.Sprintf("firewall inspect failed: %v; %s", err, strings.TrimSpace(stderr.String()))
		return result
	}
	parsed := parseWindowsFirewallJSON(out.Bytes())
	parsed.Raw = truncateRaw(string(out.Bytes()))
	return parsed
}

// applyWindowsFirewall 将面板规则同步到 Windows Defender Firewall。
// 先经 guardWindowsCriticalPorts 过滤全局 RDP/SSH deny，避免远程锁死；
// 复用 ChangeWindowsFirewallRule 同步每条规则，最后清理已删除的托管孤儿规则。
func applyWindowsFirewall(rules []proto.FirewallRule) error {
	rules = guardWindowsCriticalPorts(rules)
	ctx, cancel := context.WithTimeout(context.Background(), fwTimeout)
	defer cancel()

	// 同步当前期望规则（ChangeWindowsFirewallRule 负责新增/删除单条）。
	for _, r := range rules {
		if err := ChangeWindowsFirewallRule(ctx, r, true); err != nil {
			return err
		}
	}

	// 清理孤儿：本面板托管、但不在期望规则集中的规则。
	desired := map[string]bool{}
	for _, r := range rules {
		specs, err := windowsFirewallSpecs(r)
		if err != nil {
			return err
		}
		for _, s := range specs {
			desired[s.Name] = true
		}
	}
	names, err := listWindowsManagedRuleNames(ctx)
	if err != nil {
		return err
	}
	for _, name := range names {
		if desired[name] {
			continue
		}
		// 以空规则 + enabled=false 的语义删除同名托管规则。
		if err := removeWindowsManagedRule(ctx, name); err != nil {
			return err
		}
	}
	return nil
}

// windowsManagedInspectScript 列出托管规则的 Name 与端口/协议/地址描述，
// 用于孤儿清理时重建规则标识。
const windowsManagedInspectScript = `$ErrorActionPreference = 'Stop'
$rules = @(Get-NetFirewallRule -Group 'Server Panel Managed' -ErrorAction SilentlyContinue | ForEach-Object {
  [pscustomobject]@{ Name = [string]$_.Name; Description = [string]$_.Description }
})
$rules | ConvertTo-Json -Depth 3 -Compress
`

type windowsManagedRule struct {
	Name        string `json:"Name"`
	Description string `json:"Description"`
}

// listWindowsManagedRuleNames 读取当前全部面板托管规则名（只读）。
func listWindowsManagedRuleNames(ctx context.Context) ([]string, error) {
	name, err := windowsSystemExecutable("WindowsPowerShell", "v1.0", "powershell.exe")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, fwTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", windowsEncodedCommand(windowsManagedInspectScript))
	out := &windowsLimitedBuffer{limit: windowsOpsOutputLimit}
	stderr := &windowsLimitedBuffer{limit: 8192}
	cmd.Stdout, cmd.Stderr = out, stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, fmt.Errorf("list managed firewall rules: %w; %s", err, strings.TrimSpace(stderr.String()))
	}
	raw := strings.TrimSpace(string(out.Bytes()))
	if raw == "" {
		return nil, nil
	}
	// ConvertTo-Json 单对象兼容。
	if strings.HasPrefix(raw, "{") {
		raw = "[" + raw + "]"
	}
	var items []windowsManagedRule
	if err := json.Unmarshal([]byte(raw), &items); err != nil {
		return nil, fmt.Errorf("parse managed firewall rules: %w", err)
	}
	names := make([]string, 0, len(items))
	for _, item := range items {
		names = append(names, item.Name)
	}
	return names, nil
}

// windowsRemoveScript 通过标准输入接收要删除的托管规则名数组。
const windowsRemoveScript = `$ErrorActionPreference = 'Stop'
$names = @(ConvertFrom-Json ([Console]::In.ReadToEnd()))
foreach ($n in $names) {
  $matches = @(Get-NetFirewallRule -PolicyStore PersistentStore -ErrorAction Stop | Where-Object { $_.Name -ceq $n })
  if ($matches.Count -eq 1 -and $matches[0].Group -ceq 'Server Panel Managed') {
    $matches[0] | Remove-NetFirewallRule -ErrorAction Stop
  }
}
`

// removeWindowsManagedRule 删除单条面板托管规则（仅删 Group 匹配的规则）。
func removeWindowsManagedRule(ctx context.Context, name string) error {
	input, err := json.Marshal([]string{name})
	if err != nil {
		return err
	}
	exe, err := windowsSystemExecutable("WindowsPowerShell", "v1.0", "powershell.exe")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, fwTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", windowsEncodedCommand(windowsRemoveScript))
	cmd.Stdin = bytes.NewReader(input)
	stderr := &windowsLimitedBuffer{limit: 8192}
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return fmt.Errorf("remove managed firewall rule %s: %w; %s", name, err, strings.TrimSpace(stderr.String()))
	}
	return nil
}
