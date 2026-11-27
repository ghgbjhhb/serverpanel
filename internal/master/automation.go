package master

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type AutomationRule struct {
	ID              string     `gorm:"primaryKey;size:36" json:"id"`
	Name            string     `gorm:"size:128" json:"name"`
	Kind            string     `gorm:"size:16" json:"kind"`
	Platform        string     `gorm:"size:16" json:"platform"`
	ServerIDs       []string   `gorm:"serializer:json;type:text" json:"server_ids"`
	Script          string     `gorm:"type:text" json:"script"`
	Service         string     `gorm:"size:128" json:"service"`
	IntervalMinutes int        `json:"interval_minutes"`
	Enabled         bool       `gorm:"index" json:"enabled"`
	Running         bool       `json:"running"`
	NextRun         time.Time  `gorm:"index" json:"next_run"`
	LastRun         *time.Time `json:"last_run"`
	LastResult      string     `gorm:"size:255" json:"last_result"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

type automationRequest struct {
	Name            string   `json:"name"`
	Kind            string   `json:"kind"`
	Platform        string   `json:"platform"`
	ServerIDs       []string `json:"server_ids"`
	Script          string   `json:"script"`
	Service         string   `json:"service"`
	IntervalMinutes int      `json:"interval_minutes"`
	Enabled         bool     `json:"enabled"`
	Confirm         bool     `json:"confirm"`
}

var automationServiceName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.@:-]{0,127}$`)

func validateAutomation(req automationRequest) error {
	if strings.TrimSpace(req.Name) == "" || len([]rune(req.Name)) > 128 || (req.Platform != "linux" && req.Platform != "windows") || len(req.ServerIDs) == 0 || len(req.ServerIDs) > 50 || req.IntervalMinutes < 5 || req.IntervalMinutes > 43200 {
		return fmt.Errorf("请填写名称、平台、1 至 50 台服务器及 5 至 43200 分钟的执行间隔")
	}
	if req.Enabled && !req.Confirm {
		return fmt.Errorf("启用自动执行需要确认")
	}
	switch req.Kind {
	case "command":
		if strings.TrimSpace(req.Script) == "" || len(req.Script) > mcpMaxScript {
			return fmt.Errorf("脚本为空或超出大小限制")
		}
	case "recovery":
		if !automationServiceName.MatchString(req.Service) {
			return fmt.Errorf("服务名称无效")
		}
		name := strings.ToLower(strings.TrimSuffix(req.Service, ".service"))
		if name == "server-panel-master" || name == "server-panel-agent" || name == "serverpanelagent" {
			return fmt.Errorf("不能用自恢复任务重启面板或 Agent 自身")
		}
	default:
		return fmt.Errorf("未知任务类型")
	}
	return nil
}

func (a *App) handleAutomationList(c *gin.Context) {
	var rules []AutomationRule
	if err := a.DB.Order("created_at DESC").Find(&rules).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	c.JSON(200, gin.H{"items": rules})
}

func (a *App) handleAutomationSave(c *gin.Context) {
	var req automationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(400, gin.H{"error": "请求格式错误"})
		return
	}
	if err := validateAutomation(req); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	var targets []Server
	if err := a.DB.Where("id IN ?", req.ServerIDs).Find(&targets).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	if len(targets) != len(req.ServerIDs) {
		c.JSON(400, gin.H{"error": "目标不存在或重复"})
		return
	}
	for _, server := range targets {
		if !strings.HasPrefix(strings.ToLower(server.OS), req.Platform) {
			c.JSON(400, gin.H{"error": "目标系统必须与任务平台一致"})
			return
		}
	}
	if req.Kind == "command" {
		req.Service = ""
	} else {
		req.Script = ""
	}
	now := time.Now()
	next := now.Add(time.Duration(req.IntervalMinutes) * time.Minute)
	id := c.Param("id")
	if id == "" {
		rule := AutomationRule{ID: uuid.NewString(), Name: strings.TrimSpace(req.Name), Kind: req.Kind, Platform: req.Platform, ServerIDs: req.ServerIDs, Script: req.Script, Service: req.Service, IntervalMinutes: req.IntervalMinutes, Enabled: req.Enabled, NextRun: next}
		if err := a.DB.Create(&rule).Error; err != nil {
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}
		c.JSON(201, rule)
		return
	}
	rule := AutomationRule{Name: strings.TrimSpace(req.Name), Kind: req.Kind, Platform: req.Platform, ServerIDs: req.ServerIDs, Script: req.Script, Service: req.Service, IntervalMinutes: req.IntervalMinutes, Enabled: req.Enabled, NextRun: next}
	result := a.DB.Model(&AutomationRule{}).Where("id = ? AND running = ?", id, false).Select("Name", "Kind", "Platform", "ServerIDs", "Script", "Service", "IntervalMinutes", "Enabled", "NextRun", "UpdatedAt").Updates(&rule)
	if result.Error != nil {
		c.JSON(500, gin.H{"error": result.Error.Error()})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(409, gin.H{"error": "任务不存在或正在执行"})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

func (a *App) handleAutomationDisable(c *gin.Context) {
	result := a.DB.Model(&AutomationRule{}).Where("id = ?", c.Param("id")).Update("enabled", false)
	if result.Error != nil {
		c.JSON(500, gin.H{"error": result.Error.Error()})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(404, gin.H{"error": "任务不存在"})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

func (a *App) handleAutomationDelete(c *gin.Context) {
	result := a.DB.Where("id = ? AND running = ? AND enabled = ?", c.Param("id"), false, false).Delete(&AutomationRule{})
	if result.Error != nil {
		c.JSON(500, gin.H{"error": result.Error.Error()})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(409, gin.H{"error": "请先停用并等待当前执行结束"})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

// Fixed interval scheduling: no backlog replay, no overlapping rule runs.
// Durable claim and next_run are written before any remote command starts.
func (a *App) StartAutomation() {
	a.DB.Model(&AutomationRule{}).Where("running = ?", true).Updates(map[string]any{"running": false, "last_result": "Master 重启，上次结果未确认"})
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for now := range ticker.C {
			if upgradeBusy() || migrationInProgress(readMigrationStatus(migrationRoot).Phase) {
				continue
			}
			a.runDueAutomation(now)
		}
	}()
}

func (a *App) runDueAutomation(now time.Time) {
	var rule AutomationRule
	if err := a.DB.Where("enabled = ? AND running = ? AND next_run <= ?", true, false, now).Order("next_run ASC").First(&rule).Error; err != nil {
		return
	}
	next := now.Add(time.Duration(rule.IntervalMinutes) * time.Minute)
	claim := a.DB.Model(&AutomationRule{}).Where("id = ? AND enabled = ? AND running = ? AND next_run = ?", rule.ID, true, false, rule.NextRun).Updates(map[string]any{"running": true, "last_run": now, "next_run": next, "last_result": "执行中"})
	if claim.Error != nil || claim.RowsAffected != 1 {
		return
	}
	var wg sync.WaitGroup
	targets := make(chan string)
	results := make(chan string, len(rule.ServerIDs))
	for i := 0; i < min(4, len(rule.ServerIDs)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range targets {
				results <- a.executeAutomation(rule, id)
			}
		}()
	}
	for _, id := range rule.ServerIDs {
		targets <- id
	}
	close(targets)
	wg.Wait()
	close(results)
	done, failed, skipped, healthy := 0, 0, 0, 0
	for state := range results {
		switch state {
		case "completed":
			done++
		case "healthy":
			healthy++
		case "skipped":
			skipped++
		default:
			failed++
		}
	}
	finished := time.Now()
	next = finished.Add(time.Duration(rule.IntervalMinutes) * time.Minute)
	summary := fmt.Sprintf("成功 %d · 正常 %d · 失败 %d · 跳过 %d", done, healthy, failed, skipped)
	if err := a.DB.Model(&AutomationRule{}).Where("id = ?", rule.ID).Updates(map[string]any{"running": false, "last_result": summary, "next_run": next}).Error; err != nil {
		logHub("automation: " + err.Error())
	}
}

func (a *App) executeAutomation(rule AutomationRule, id string) string {
	// Disable takes effect before any further node starts; the already sent
	// command is allowed to finish.
	var current AutomationRule
	if err := a.DB.Select("enabled").First(&current, "id = ?", rule.ID).Error; err != nil || !current.Enabled {
		return "skipped"
	}
	var server Server
	if err := a.DB.First(&server, "id = ?", id).Error; err != nil {
		return "skipped"
	}
	if _, ok := a.Hub.Get(id); !ok {
		return "skipped"
	}
	if !strings.HasPrefix(strings.ToLower(server.OS), rule.Platform) {
		return "skipped"
	}
	windows := rule.Platform == "windows"
	script := rule.Script
	kind := "automation"
	if rule.Kind == "recovery" {
		kind = "recovery"
		script = automationRecoveryScript(rule.Service, windows)
	}
	jobID := "automation." + uuid.NewString()
	a.recordTask(jobID, kind, id)
	a.DB.Model(&TaskRecord{}).Where("id = ?", jobID).Update("message", rule.Name)
	result := a.runMCPCommandForOS(context.Background(), id, script, 120, windows)
	// The only healthy marker is generated by the fixed recovery script.
	if rule.Kind == "recovery" && result.Exit == 0 && strings.Contains(result.Output, "PANEL_SERVICE_HEALTHY") {
		a.DB.Delete(&TaskRecord{}, "id = ?", jobID)
		return "healthy"
	}
	exit := result.Exit
	if result.Status != "completed" || !result.Completed || result.Err != "" {
		if exit == 0 {
			exit = -1
		}
	}
	a.updateTask(jobID, gin.H{"state": "completed", "exit": exit, "output": result.Output + "\n" + result.Err})
	if exit != 0 {
		return "failed"
	}
	return "completed"
}

func automationRecoveryScript(service string, windows bool) string {
	if windows {
		return "$name = " + psLiteral(service) + `
$s = Get-Service -Name $name -ErrorAction Stop
if ($s.Status -eq 'Running') { Write-Output 'PANEL_SERVICE_HEALTHY'; exit 0 }
if ($s.Status -ne 'Stopped') { throw "Service state does not permit recovery: $($s.Status)" }
Start-Service -Name $name -ErrorAction Stop
$s = Get-Service -Name $name
$s.WaitForStatus('Running', [TimeSpan]::FromSeconds(30))
Write-Output "Recovered: $name"
`
	}
	return "unit=" + shellSingleQuote(service) + `
set -e
test "$(systemctl show -p LoadState --value -- "$unit")" = loaded
state=$(systemctl show -p ActiveState --value -- "$unit")
case "$state" in
 active) echo PANEL_SERVICE_HEALTHY; exit 0;;
 inactive|failed) systemctl restart -- "$unit";;
 *) echo "Service state does not permit recovery: $state"; exit 1;;
esac
systemctl is-active --quiet -- "$unit"
echo "Recovered: $unit"
`
}
