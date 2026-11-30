package master

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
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
// updateTask 幂等回写任务状态。已终止（cancelled）的任务是终态：
// 滞后的 running 轮询或执行器收尾回写均不得把 cancelled 覆盖回
// running/completed，否则用户看到的"已终止"会凭空复活。
func (a *App) updateTask(id string, result gin.H) {
	state, _ := result["state"].(string)
	if state == "" {
		return
	}
	if state != "cancelled" {
		if current, err := a.taskState(id); err == nil && current == "cancelled" {
			return
		}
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

// taskState 读取当前落库状态，供 updateTask 的终态保护判断。
func (a *App) taskState(id string) (string, error) {
	var row TaskRecord
	if err := a.DB.Select("state").First(&row, "id = ?", id).Error; err != nil {
		return "", err
	}
	return row.State, nil
}

// taskReconcileAt 记录每个 POSIX 任务最近一次向 Agent 发起对账的时间，
// 用于 8 秒去重窗口，避免高频列表轮询打爆 Agent。
var taskReconcileAt sync.Map // taskID string -> time.Time

// isPOSIXTaskID 判断任务 ID 是否为 Agent 侧 POSIX 作业（<serverUUID>.<jobUUID>）。
// windows./transfer./automation. 等带前缀的 ID 均不是。
func isPOSIXTaskID(id string) bool {
	if strings.Contains(id, ".") == false {
		return false
	}
	parts := strings.Split(id, ".")
	if len(parts) != 2 {
		return false
	}
	for _, p := range parts {
		if len(p) != 36 || strings.Count(p, "-") != 4 {
			return false
		}
	}
	return true
}

// reconcileRunningTasks 对当前页里 state == "running" 的 POSIX 任务做限流对账：
// 单次请求最多 5 个、每个任务 8 秒内不重复发起，且整体受 3 秒超时约束。
// 对账结果直接回填 rows，让列表页看到真实远端状态。
func (a *App) reconcileRunningTasks(ctx context.Context, rows []TaskRecord) {
	const maxPerRequest = 5
	const dedupeWindow = 8 * time.Second
	checked := 0
	now := time.Now()
	for i := range rows {
		if checked >= maxPerRequest {
			return
		}
		row := &rows[i]
		if row.State != "running" || (row.Kind != "command" && row.Kind != "deploy_apply") || !isPOSIXTaskID(row.ID) {
			continue
		}
		if last, ok := taskReconcileAt.Load(row.ID); ok {
			if t, ok := last.(time.Time); ok && now.Sub(t) < dedupeWindow {
				continue
			}
		}
		taskReconcileAt.Store(row.ID, now)
		checked++
		checkCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		result := a.checkMCPJob(checkCtx, row.ID, -1, 4<<10)
		cancel()
		if result["ok"] == false {
			continue
		}
		if state, ok := result["state"].(string); ok && state != "" && state != "running" {
			row.State = state
		}
		if exit, ok := result["exit"].(int); ok {
			e := exit
			row.Exit = &e
			if row.State == "completed" && exit != 0 {
				row.State = "failed"
			}
		}
		if output, ok := result["output"].(string); ok && output != "" && result["has_more"] != true {
			if tail := taskLogTail(output); tail != "" {
				row.Message = strings.TrimSpace(tail)
			}
		}
		if row.State == "completed" {
			row.Progress = 100
		}
		row.UpdatedAt = time.Now()
	}
}

func (a *App) handleTaskList(c *gin.Context) {
	query := a.DB.Model(&TaskRecord{})
	if kind := strings.TrimSpace(c.Query("kind")); kind != "" {
		query = query.Where("kind = ?", kind)
	}
	if state := strings.TrimSpace(c.Query("state")); state != "" {
		query = query.Where("state = ?", state)
	}
	if serverID := strings.TrimSpace(c.Query("server_id")); serverID != "" {
		query = query.Where("target = ?", serverID)
	}
	page, _ := strconv.Atoi(c.Query("page"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(c.Query("page_size"))
	if pageSize < 1 {
		pageSize = 50
	}
	if pageSize > 200 {
		pageSize = 200
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	var rows []TaskRecord
	if err := query.Order("updated_at DESC").Limit(pageSize).Offset((page - 1) * pageSize).Find(&rows).Error; err != nil {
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
	// 裸 UUID 的 POSIX 任务在列表里可能仍是陈旧 running 状态：做限流对账。
	a.reconcileRunningTasks(c.Request.Context(), rows)
	c.JSON(200, gin.H{
		"items":     rows,
		"total":     total,
		"page":      page,
		"page_size": pageSize,
		"has_more":  page*pageSize < int(total),
		"upgrade":   readPanelUpgrade(),
		"migration": readMigrationStatus(migrationRoot),
	})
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

// handleTaskCancel 终止一个 running 任务。TaskRecord 只是旁路索引，
// 真正的执行归属各执行器：
//   - windows.<uuid>：Master 进程内 goroutine，通过注册的 CancelFunc 触发
//     runMCPCommandStream 的 ctx.Done() 向 Agent 下发 op:"stop"；
//   - <serverUUID>.<jobUUID>（POSIX）：Agent 侧 systemd-run/setsid 作业，
//     通过 cancelPOSIXMCPJob 下发 systemctl stop / kill；
//   - 其他（transfer./automation.）：无法直接中断，明确拒绝而非假成功。
func (a *App) handleTaskCancel(c *gin.Context) {
	id := c.Param("id")
	var row TaskRecord
	if err := a.DB.First(&row, "id = ?", id).Error; err != nil {
		c.JSON(404, gin.H{"error": "任务不存在"})
		return
	}
	if row.State != "running" {
		c.JSON(409, gin.H{"error": "任务当前状态不可终止"})
		return
	}
	switch {
	case strings.HasPrefix(id, "windows."):
		if !cancelWindowsMCPJob(id) {
			// 已在收尾/不存在注册：不假成功，交由用户稍后查看最终状态。
			c.JSON(409, gin.H{"error": "任务已结束或无法定位本地执行句柄"})
			return
		}
	case isPOSIXTaskID(id):
		ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Second)
		err := a.cancelPOSIXMCPJob(ctx, id)
		cancel()
		if err != nil {
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}
	default:
		c.JSON(400, gin.H{"error": "当前任务类型暂不支持手动终止"})
		return
	}
	if err := retrySQLiteWrite(func() error {
		return a.DB.Model(&TaskRecord{}).Where("id = ? AND state = ?", id, "running").
			Updates(map[string]any{"state": "cancelled", "message": "已被用户终止", "updated_at": time.Now()}).Error
	}); err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	a.auditTaskCancel(c, id, row.Kind)
	c.JSON(200, gin.H{"ok": true, "id": id, "state": "cancelled"})
}

// auditTaskCancel 记录任务终止审计（action: task.cancel）。失败只记日志，
// 不阻断已生效的取消动作。
func (a *App) auditTaskCancel(c *gin.Context, id, kind string) {
	uid, _ := c.Get("uid")
	var userID uint
	if u, ok := uid.(uint); ok {
		userID = u
	}
	detail := "kind=" + kind
	if err := retrySQLiteWrite(func() error {
		return a.DB.Create(&AuditLog{
			UserID: userID, ServerID: "", Action: "task.cancel",
			Target: id, IP: c.ClientIP(),
			Status: "ok", Detail: detail, CreatedAt: time.Now(),
		}).Error
	}); err != nil {
		logHub("task cancel audit: " + err.Error())
	}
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
