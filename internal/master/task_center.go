package master

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm/clause"
)

// TaskRecord is a durable index of existing execution jobs. The original
// executor remains responsible for running, checking and cancelling jobs.
type TaskRecord struct {
	ID        string    `gorm:"primaryKey;size:96" json:"id"`
	Kind      string    `gorm:"size:32" json:"kind"`
	Target    string    `gorm:"size:255" json:"target"`
	State     string    `gorm:"size:32" json:"state"`
	Progress  int       `json:"progress"`
	Exit      *int      `json:"exit"`
	Message   string    `gorm:"type:text" json:"message"`
	LogTail   string    `gorm:"type:text" json:"-"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `gorm:"index" json:"updated_at"`
}

func (a *App) recordTask(id, kind, target string) {
	now := time.Now()
	row := TaskRecord{ID: id, Kind: kind, Target: truncateRunes(target, 255), State: "running", Progress: -1, CreatedAt: now, UpdatedAt: now}
	if err := retrySQLiteWrite(func() error {
		return a.DB.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoUpdates: clause.AssignmentColumns([]string{"state", "progress", "exit", "message", "log_tail", "updated_at"})}).Create(&row).Error
	}); err != nil {
		logHub("task index: " + err.Error())
	}
}

// Keep a bounded tail, not the command body or full remote output. A failed
// poll is not evidence that a remote process actually failed.
func (a *App) updateTask(id string, result gin.H) {
	state, _ := result["state"].(string)
	if state == "" {
		return
	}
	updates := map[string]any{"state": state, "updated_at": time.Now()}
	if n, ok := result["percent"].(int); ok {
		updates["progress"] = n
	}
	if exit, ok := result["exit"].(int); ok {
		updates["exit"] = exit
		if state == "completed" && exit != 0 {
			updates["state"] = "failed"
		}
	}
	if output, ok := result["output"].(string); ok && output != "" && result["has_more"] != true {
		updates["log_tail"] = taskLogTail(output)
	}
	if res, ok := result["result"].(gin.H); ok {
		if message, ok := res["error"].(string); ok {
			updates["message"] = truncateRunes(message, 512)
		}
		if res["state"] == "scheduled" {
			updates["state"] = "scheduled"
			updates["message"] = "部署已调度，实际替换结果见部署执行任务"
		}
	}
	if updates["state"] == "completed" || updates["state"] == "scheduled" {
		updates["progress"] = 100
	}
	if err := retrySQLiteWrite(func() error {
		query := a.DB.Model(&TaskRecord{}).Where("id = ?", id)
		if state == "running" {
			query = query.Where("state = ?", "running")
		}
		return query.Updates(updates).Error
	}); err != nil {
		logHub("task state: " + err.Error())
	}
}
func taskLogTail(s string) string {
	r := []rune(s)
	if len(r) > 8192 {
		return string(r[len(r)-8192:])
	}
	return s
}

func (a *App) handleTaskList(c *gin.Context) {
	var rows []TaskRecord
	if err := a.DB.Order("updated_at DESC").Limit(100).Find(&rows).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	// Independent workers already write status atomically, including during a
	// Master restart. Surface these directly instead of creating another job.
	for i := range rows {
		if rows[i].State != "running" || (rows[i].Kind != "transfer" && rows[i].Kind != "deploy") {
			continue
		}
		// deploy 任务同样以 "transfer.<uuid>" 写入，但历史记录可能缺前缀；
		// 用 CutPrefix 校验可避免越界切片或切出乱码 transfer_id。
		tid, ok := strings.CutPrefix(rows[i].ID, "transfer.")
		if !ok {
			continue
		}
		result := a.mcpTransferStatus(tid)
		if progress, ok := result["percent"].(int); ok {
			rows[i].Progress = progress
		}
	}
	c.JSON(200, gin.H{"items": rows, "upgrade": readPanelUpgrade(), "migration": readMigrationStatus(migrationRoot)})
}

func (a *App) handleTaskDetail(c *gin.Context) {
	id := c.Param("id")
	var row TaskRecord
	if err := a.DB.First(&row, "id = ?", id).Error; err != nil {
		c.JSON(404, gin.H{"error": "任务不存在"})
		return
	}
	if row.Kind != "automation" && row.Kind != "recovery" && (row.State == "running" || ((row.Kind == "command" || row.Kind == "deploy_apply") && row.LogTail == "" && (row.State == "completed" || row.State == "failed"))) {
		result := a.checkMCPJob(c.Request.Context(), id, -1, 32<<10)
		if result["ok"] == false {
			c.JSON(200, gin.H{"task": row, "log": row.LogTail, "notice": fmt.Sprint(result["error"])})
			return
		}
		if err := a.DB.First(&row, "id = ?", id).Error; err != nil {
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"task": row, "log": row.LogTail})
}

// Master restart orphans every in-process task record. Windows/transfer/automation
// jobs can never resume in a new process, and bare-UUID Linux command/deploy jobs
// are equally unreachable after restart, so mark ALL leftover running records
// interrupted. Only POSIX agent-side jobs with a "linux.<uuid>" ID survive the
// restart and continue to be polled on demand (see handleTaskList/checkMCPJob).
func (a *App) recoverTaskIndex() {
	if err := retrySQLiteWrite(func() error {
		// 裸 UUID（Linux command/deploy）与 windows./transfer./automation.
		// 前缀的残留 running 任务均为主控重启后的孤儿记录，一律标记中断；
		// 仅 "linux.<jobID>" 前缀的 Agent 侧 POSIX 作业在重启后仍可按需
		// 查询真实状态（见 handleTaskList/checkMCPJob），保持原语义。
		return a.DB.Model(&TaskRecord{}).Where("state = ? AND id NOT LIKE ?", "running", "linux.%").Updates(map[string]any{"state": "interrupted", "message": "Master 已重启，原执行结果未确认"}).Error
	}); err != nil {
		logHub("task recover: " + err.Error())
	}
}

func (a *App) pruneTaskIndex(now time.Time) {
	if err := retrySQLiteWrite(func() error {
		return a.DB.Where("updated_at < ?", now.Add(-7*24*time.Hour)).Delete(&TaskRecord{}).Error
	}); err != nil {
		logHub("task prune: " + err.Error())
	}
}

func (a *App) checkMCPJob(ctx context.Context, id string, offset int64, maxBytes int) gin.H {
	result := a.readMCPJob(ctx, id, offset, maxBytes)
	a.updateTask(id, result)
	return result
}
