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
	"gorm.io/gorm"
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
	// 列表每 10 秒被前端轮询：剥掉 Script（上限 512KiB）再返回，编辑时走
	// 单条详情接口按需取回，避免全量脚本反复传输。
	items := make([]AutomationRule, len(rules))
	for i := range rules {
		items[i] = rules[i]
		items[i].Script = ""
	}
	c.JSON(200, gin.H{"items": items})
}

func (a *App) handleAutomationGet(c *gin.Context) {
	var rule AutomationRule
	if err := a.DB.First(&rule, "id = ?", c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "任务不存在"})
		return
	}
	c.JSON(200, rule)
}

// handleAutomationRunNow 手动立即执行一次：不强制要求启用，也不改写 next_run
//（定时节奏不受手动触发影响）。原子认领避免与定时调度并发重复执行。
func (a *App) handleAutomationRunNow(c *gin.Context) {
	if upgradeBusy() || migrationInProgress(readMigrationStatus(migrationRoot).Phase) {
		c.JSON(409, gin.H{"error": "升级或迁移进行中，请稍后再试"})
		return
	}
	id := c.Param("id")
	var rule AutomationRule
	if err := a.DB.First(&rule, "id = ?", id).Error; err != nil {
		c.JSON(404, gin.H{"error": "任务不存在"})
		return
	}
	if rule.Running {
		c.JSON(409, gin.H{"error": "任务正在执行中"})
		return
	}
	now := time.Now()
	claim := a.DB.Model(&AutomationRule{}).Where("id = ? AND running = ?", id, false).Updates(map[string]any{"running": true, "last_run": now, "last_result": "执行中"})
	if claim.Error != nil {
		c.JSON(500, gin.H{"error": claim.Error.Error()})
		return
	}
	if claim.RowsAffected == 0 {
		c.JSON(409, gin.H{"error": "任务正在执行中"})
		return
	}
	a.auditAutomationWrite(c, "automation.run", rule.Name, len(rule.ServerIDs))
	go a.finishAutomation(rule, true)
	c.JSON(202, gin.H{"ok": true, "running": true})
}

// auditAutomationWrite 补记一条带业务摘要的自动化写操作审计：只含规则名与
// 节点数，绝不写入脚本全文或恢复服务参数。auditMiddleware 仍记录通用请求行，
// 本函数在其之上提供可检索的规范语义动作。
func (a *App) auditAutomationWrite(c *gin.Context, action, name string, nodeCount int) {
	uid, _ := c.Get("uid")
	var userID uint
	if u, ok := uid.(uint); ok {
		userID = u
	}
	status := "ok"
	if c.Writer.Status() >= 400 {
		status = "fail"
	}
	detail := fmt.Sprintf("name=%s nodes=%d", name, nodeCount)
	if err := retrySQLiteWrite(func() error {
		return a.DB.Create(&AuditLog{
			UserID: userID, ServerID: "", Action: action,
			Target: c.Request.URL.Path, IP: c.ClientIP(),
			Status: status, Detail: detail, CreatedAt: time.Now(),
		}).Error
	}); err != nil {
		logHub("automation audit: " + err.Error())
	}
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
		a.auditAutomationWrite(c, "automation.create", rule.Name, len(rule.ServerIDs))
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
		// 404 与 409 语义分离：规则不存在 vs 正在执行中被乐观锁挡下。
		var exists int64
		if err := a.DB.Model(&AutomationRule{}).Where("id = ?", id).Count(&exists).Error; err == nil && exists == 0 {
			c.JSON(404, gin.H{"error": "任务不存在"})
		} else {
			c.JSON(409, gin.H{"error": "任务正在执行，请稍后再编辑"})
		}
		return
	}
	a.auditAutomationWrite(c, "automation.update", rule.Name, len(rule.ServerIDs))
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
	var rule AutomationRule
	if err := a.DB.Select("name", "server_ids").First(&rule, "id = ?", c.Param("id")).Error; err == nil {
		a.auditAutomationWrite(c, "automation.disable", rule.Name, len(rule.ServerIDs))
	}
	c.JSON(200, gin.H{"ok": true})
}

func (a *App) handleAutomationDelete(c *gin.Context) {
	var rule AutomationRule
	_ = a.DB.Select("name", "server_ids").First(&rule, "id = ?", c.Param("id")).Error
	result := a.DB.Where("id = ? AND running = ? AND enabled = ?", c.Param("id"), false, false).Delete(&AutomationRule{})
	if result.Error != nil {
		c.JSON(500, gin.H{"error": result.Error.Error()})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(409, gin.H{"error": "请先停用并等待当前执行结束"})
		return
	}
	a.auditAutomationWrite(c, "automation.delete", rule.Name, len(rule.ServerIDs))
	c.JSON(200, gin.H{"ok": true})
}

func (a *App) recoverInterruptedAutomations(now time.Time) error {
	return a.DB.Transaction(func(tx *gorm.DB) error {
		var rules []AutomationRule
		if err := tx.Where("running = ?", true).Find(&rules).Error; err != nil {
			return err
		}
		for _, rule := range rules {
			if err := tx.Model(&AutomationRule{}).Where("id = ?", rule.ID).Updates(map[string]any{
				"running": false, "last_result": "Master 重启，上次结果未确认",
				"next_run": now.Add(time.Duration(rule.IntervalMinutes) * time.Minute),
			}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// Fixed interval scheduling: no backlog replay, no overlapping rule runs.
// Durable claim and next_run are written before any remote command starts.
// The ticker dispatches each claimed rule into its own goroutine so a slow
// rule can never block the next tick (or other due rules).
func (a *App) StartAutomation() {
	if err := a.recoverInterruptedAutomations(time.Now()); err != nil {
		logHub("automation recovery: " + err.Error())
		return
	}
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for now := range ticker.C {
			if upgradeBusy() || migrationInProgress(readMigrationStatus(migrationRoot).Phase) {
				continue
			}
			a.dispatchDueAutomations(now)
		}
	}()
}

// dispatchDueAutomations 认领所有到期规则并逐条异步执行。认领（状态/去重）
// 在调用方同步完成，避免多个 tick 争抢同一规则；每条规则的远程执行独立成
// goroutine，慢任务不会阻塞后续 ticker。
func (a *App) dispatchDueAutomations(now time.Time) {
	var rules []AutomationRule
	if err := a.DB.Where("enabled = ? AND running = ? AND next_run <= ?", true, false, now).Order("next_run ASC").Find(&rules).Error; err != nil {
		return
	}
	for i := range rules {
		if a.claimAutomation(&rules[i], now) {
			rule := rules[i]
			go a.finishAutomation(rule, false)
		}
	}
}

// claimAutomation 原子认领一条到期规则；仅更新状态/时间，不执行任何远程命令。
func (a *App) claimAutomation(rule *AutomationRule, now time.Time) bool {
	next := now.Add(time.Duration(rule.IntervalMinutes) * time.Minute)
	claim := a.DB.Model(&AutomationRule{}).Where("id = ? AND enabled = ? AND running = ? AND next_run = ?", rule.ID, true, false, rule.NextRun).Updates(map[string]any{"running": true, "last_run": now, "next_run": next, "last_result": "执行中"})
	return claim.Error == nil && claim.RowsAffected == 1
}

// runDueAutomation 认领最早的一条到期规则并同步执行完毕；供测试与手动触发
// 使用，保持原有同步语义。
func (a *App) runDueAutomation(now time.Time) {
	var rule AutomationRule
	if err := a.DB.Where("enabled = ? AND running = ? AND next_run <= ?", true, false, now).Order("next_run ASC").First(&rule).Error; err != nil {
		return
	}
	if !a.claimAutomation(&rule, now) {
		return
	}
	a.finishAutomation(rule, false)
}

// finishAutomation 执行一条已认领的规则：单规则内 4 节点并发上限，收口后更新
// running/last_result/next_run。manual 为 true（手动立即执行）时不推进 next_run，
// 定时节奏保持不变。
func (a *App) finishAutomation(rule AutomationRule, manual bool) {
	var wg sync.WaitGroup
	targets := make(chan string)
	results := make(chan string, len(rule.ServerIDs))
	for i := 0; i < min(4, len(rule.ServerIDs)); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for id := range targets {
				results <- a.executeAutomation(rule, id, manual)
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
	summary := fmt.Sprintf("成功 %d · 正常 %d · 失败 %d · 跳过 %d", done, healthy, failed, skipped)
	updates := map[string]any{"running": false, "last_result": summary}
	if !manual {
		updates["next_run"] = finished.Add(time.Duration(rule.IntervalMinutes) * time.Minute)
	}
	if err := a.DB.Model(&AutomationRule{}).Where("id = ?", rule.ID).Updates(updates).Error; err != nil {
		logHub("automation: " + err.Error())
	}
	// 失败告警闭环：有节点失败触发 automation 告警（serverID 用 "master"，
	// fireAlertSub 会忽略空 serverID），全部成功则自动解除。
	if failed > 0 {
		a.fireAlertSub("master", "automation", rule.ID, fmt.Sprintf("自动化任务「%s」执行失败（%s）", rule.Name, summary), float64(failed))
	} else if done > 0 || healthy > 0 {
		a.resolveAlertSub("master", "automation", rule.ID)
	}
}

func (a *App) executeAutomation(rule AutomationRule, id string, manual bool) string {
	// Disable takes effect before any further node starts; the already sent
	// command is allowed to finish. Manual runs ignore this gate on purpose.
	var current AutomationRule
	if !manual {
		if err := a.DB.Select("enabled").First(&current, "id = ?", rule.ID).Error; err != nil || !current.Enabled {
			return "skipped"
		}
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
