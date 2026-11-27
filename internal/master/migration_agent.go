package master

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/example/server-panel/internal/proto"
)

type migrationAgentResult struct {
	State   string    `json:"state"`
	Message string    `json:"message"`
	Updated time.Time `json:"updated_at"`
}

func (a *App) migrationAgentResults() map[string]migrationAgentResult {
	a.migrationAgentMu.Lock()
	defer a.migrationAgentMu.Unlock()
	return readMigrationAgents()
}

func readMigrationAgents() map[string]migrationAgentResult {
	results := map[string]migrationAgentResult{}
	if b, err := os.ReadFile(filepath.Join(migrationRoot, ".migration", "agents.json")); err == nil {
		_ = json.Unmarshal(b, &results)
	}
	return results
}

func migrationAgentScript(base string, windows bool) string {
	if !windows {
		return fmt.Sprintf(`set -e
p=/opt/server-panel-agent/agent.env
test -f "$p"
url=%s
if grep -Fxq "AGENT_MASTER=$url" "$p" && grep -Fxq "MASTER=$url" "$p"; then
  echo unchanged
  exit 0
fi
tmp=$(mktemp "$p.migration.XXXXXX")
chmod --reference="$p" "$tmp"
sed '/^AGENT_MASTER=/d; /^MASTER=/d' "$p" > "$tmp"
printf '\nAGENT_MASTER=%%s\nMASTER=%%s\n' "$url" "$url" >> "$tmp"
mv -f "$tmp" "$p"
systemd-run --unit=panel-agent-rebind --on-active=3s --collect /usr/bin/systemctl restart server-panel-agent.service >/dev/null
echo updated`, shellSingleQuote(base))
	}
	// The scheduled task is independent of the Agent's process/job object.
	task := "Restart-Service -Name 'ServerPanelAgent' -Force; Unregister-ScheduledTask -TaskName 'ServerPanelAgent-Rebind' -Confirm:$false"
	chars := utf16.Encode([]rune(task))
	bytes := make([]byte, len(chars)*2)
	for i, c := range chars {
		binary.LittleEndian.PutUint16(bytes[i*2:], c)
	}
	encoded := base64.StdEncoding.EncodeToString(bytes)
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$p = Join-Path $env:ProgramData 'ServerPanelAgent\config.json'
$cfg = Get-Content -LiteralPath $p -Raw | ConvertFrom-Json
$url = '%s'
if ($cfg.master -eq $url) { Write-Output 'unchanged'; exit 0 }
$cfg.master = $url
$tmp = $p + '.migration.tmp'
[IO.File]::WriteAllText($tmp, ($cfg | ConvertTo-Json -Compress), (New-Object Text.UTF8Encoding($false)))
[IO.File]::Replace($tmp, $p, $null)
$action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument '-NoProfile -NonInteractive -EncodedCommand %s'
$trigger = New-ScheduledTaskTrigger -Once -At (Get-Date).AddSeconds(10)
Register-ScheduledTask -TaskName 'ServerPanelAgent-Rebind' -Action $action -Trigger $trigger -User 'SYSTEM' -RunLevel Highest -Force | Out-Null
Write-Output 'updated'`, base, encoded)
}

// The old DNS name remains an alias of the new Master until offline Agents
// have returned. Rebind on registration, retaining each existing ID/token.
func (a *App) scheduleAgentMigration(serverID, osName string) {
	if a.Cfg.MigrationAgentBase == "" {
		return
	}
	a.migrationAgentMu.Lock()
	results := readMigrationAgents()
	if results[serverID].State == "done" || a.migrationAgentActive[serverID] {
		a.migrationAgentMu.Unlock()
		return
	}
	a.migrationAgentActive[serverID] = true
	a.migrationAgentMu.Unlock()
	go func() {
		result := migrationAgentResult{State: "failed", Updated: time.Now()}
		defer func() {
			a.migrationAgentMu.Lock()
			defer a.migrationAgentMu.Unlock()
			delete(a.migrationAgentActive, serverID)
			results := readMigrationAgents()
			results[serverID] = result
			if err := writeMigrationJSON(filepath.Join(migrationRoot, ".migration", "agents.json"), results); err != nil {
				logHub("migration agent status: " + err.Error())
			}
		}()
		osName = strings.ToLower(osName)
		windows := strings.HasPrefix(osName, "windows")
		if !windows && !strings.HasPrefix(osName, "linux") {
			result.Message = "非标准 Linux / Windows Agent"
			return
		}
		trace, err := a.Hub.SendTrace(serverID, proto.CmdExec, map[string]any{"script": migrationAgentScript(a.Cfg.MigrationAgentBase, windows)})
		if err != nil {
			result.Message = err.Error()
			return
		}
		defer a.Hub.Forget(trace)
		raw, ok := a.Hub.Wait(trace, 40*time.Second)
		if !ok {
			result.Message = "Agent 未返回切换结果"
			return
		}
		var reply struct {
			Status string `json:"status"`
			Output string `json:"output"`
		}
		if err := json.Unmarshal(raw, &reply); err != nil {
			result.Message = "Agent 返回格式错误"
			return
		}
		if reply.Status != "ok" {
			result.Message = "Agent 配置更新失败: " + truncateRunes(strings.TrimSpace(reply.Output), 512)
			return
		}
		if strings.Contains(reply.Output, "unchanged") {
			result.State, result.Message = "done", "已使用新面板地址"
			return
		}
		result.State, result.Message = "restarting", "已保存新地址，等待重连确认"
	}()
}
