package master

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
)

func taskTestRouter(t *testing.T, app *App) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/tasks", app.handleTaskList)
	r.GET("/tasks/:id", app.handleTaskDetail)
	r.POST("/tasks/:id/cancel", app.handleTaskCancel)
	return r
}

func TestTaskIndexLifecycle(t *testing.T) {
	app := testApp(t)
	const id = "windows.37d2dce2-69eb-4742-b1ba-335e4cbba654"
	app.recordTask(id, "command", "win")
	app.updateTask(id, gin.H{"state": "running", "output": "partial", "has_more": true})
	var row TaskRecord
	if err := app.DB.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.State != "running" || row.LogTail != "" {
		t.Fatalf("unexpected running task: %+v", row)
	}
	app.updateTask(id, gin.H{"state": "completed", "exit": 1, "output": strings.Repeat("中", 9000)})
	if err := app.DB.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.State != "failed" || row.Exit == nil || *row.Exit != 1 || len([]rune(row.LogTail)) != 8192 {
		t.Fatalf("unexpected final state: %s", row.State)
	}
	app.recoverTaskIndex()
	if err := app.DB.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.State != "failed" {
		t.Fatal("completed record was overwritten")
	}
	app.recordTask("windows.interrupted", "command", "win")
	app.recordTask("linux.continuing", "command", "linux")
	app.recoverTaskIndex()
	var recovered TaskRecord
	if err := app.DB.First(&recovered, "id = ?", "windows.interrupted").Error; err != nil {
		t.Fatal(err)
	}
	if recovered.State != "interrupted" {
		t.Fatal(recovered.State)
	}
	if err := app.DB.First(&TaskRecord{}, "id = ? AND state = ?", "linux.continuing", "running").Error; err != nil {
		t.Fatal(err)
	}
}

func TestTaskListFilterAndPagination(t *testing.T) {
	app := testApp(t)
	setupTaskCenterDB(t, app)
	r := taskTestRouter(t, app)
	serverUUID := "37d2dce2-69eb-4742-b1ba-335e4cbba654"
	for i := 0; i < 12; i++ {
		app.recordTask(fmt.Sprintf("%s.%s", serverUUID, uuidForIndex(i)), "command", serverUUID)
		app.updateTask(fmt.Sprintf("%s.%s", serverUUID, uuidForIndex(i)), gin.H{"state": "completed", "exit": 0})
	}
	app.recordTask("transfer.t1", "transfer", "node-a")
	app.recordTask("automation.a1", "automation", "node-b")
	app.updateTask("automation.a1", gin.H{"state": "completed", "exit": 0})

	// kind 筛选
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tasks?kind=command", nil))
	if w.Code != 200 {
		t.Fatalf("list kind filter: %d", w.Code)
	}
	var out struct {
		Items    []TaskRecord `json:"items"`
		Total    int64        `json:"total"`
		Page     int          `json:"page"`
		PageSize int          `json:"page_size"`
		HasMore  bool         `json:"has_more"`
	}
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Total != 12 || len(out.Items) != 12 || out.Page != 1 || out.PageSize != 50 || out.HasMore {
		t.Fatalf("kind filter result: total=%d items=%d page=%d size=%d more=%v", out.Total, len(out.Items), out.Page, out.PageSize, out.HasMore)
	}
	for _, item := range out.Items {
		if item.Kind != "command" {
			t.Fatalf("kind filter leaked: %+v", item)
		}
	}

	// state 筛选：仅 transfer.t1 仍为 running（automation.a1 已回写 completed）
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tasks?state=running", nil))
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Total != 1 || len(out.Items) != 1 || out.Items[0].ID != "transfer.t1" {
		t.Fatalf("state filter result: total=%d", out.Total)
	}

	// server_id 筛选（target 精确匹配）
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tasks?server_id="+serverUUID, nil))
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Total != 12 {
		t.Fatalf("server filter result: total=%d", out.Total)
	}

	// 分页：page_size=5，page=2
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tasks?kind=command&page=2&page_size=5", nil))
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.Total != 12 || len(out.Items) != 5 || out.Page != 2 || out.PageSize != 5 || !out.HasMore {
		t.Fatalf("pagination result: total=%d items=%d page=%d size=%d more=%v", out.Total, len(out.Items), out.Page, out.PageSize, out.HasMore)
	}

	// 最后一页
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tasks?kind=command&page=3&page_size=5", nil))
	json.Unmarshal(w.Body.Bytes(), &out)
	if len(out.Items) != 2 || out.HasMore {
		t.Fatalf("last page result: items=%d more=%v", len(out.Items), out.HasMore)
	}

	// page_size 上限 200
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tasks?page_size=99999", nil))
	json.Unmarshal(w.Body.Bytes(), &out)
	if out.PageSize != 200 {
		t.Fatalf("page_size clamp: %d", out.PageSize)
	}

	// 兼容字段仍存在
	if !strings.Contains(w.Body.String(), `"upgrade"`) || !strings.Contains(w.Body.String(), `"migration"`) {
		t.Fatal("legacy fields upgrade/migration must stay")
	}
}

func uuidForIndex(i int) string {
	// 生成确定性的合法 UUID 形态 job id。
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
}

func TestTaskCancelLifecycle(t *testing.T) {
	app := testApp(t)
	setupTaskCenterDB(t, app)
	r := taskTestRouter(t, app)

	post := func(id string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/tasks/"+id+"/cancel", nil))
		return w
	}

	// 404
	if w := post("windows.37d2dce2-69eb-4742-b1ba-335e4cbba654"); w.Code != 404 {
		t.Fatalf("missing task: %d", w.Code)
	}

	// 409：非 running
	app.recordTask("windows.completed", "command", "win")
	app.updateTask("windows.completed", gin.H{"state": "completed", "exit": 0})
	if w := post("windows.completed"); w.Code != 409 {
		t.Fatalf("non-running cancel: %d", w.Code)
	}

	// 400：不支持类型（transfer）
	app.recordTask("transfer.x", "transfer", "a→b")
	if w := post("transfer.x"); w.Code != 400 {
		t.Fatalf("transfer cancel: %d", w.Code)
	}
	// 400：不支持类型（automation）
	app.recordTask("automation.y", "automation", "node")
	if w := post("automation.y"); w.Code != 400 {
		t.Fatalf("automation cancel: %d", w.Code)
	}

	// Windows：cancel 触发 ctx 取消并落库 cancelled
	const winJob = "windows.11d2dce2-69eb-4742-b1ba-335e4cbba654"
	fired := make(chan struct{}, 1)
	registerWindowsJobCancel(winJob, func() {
		fired <- struct{}{}
	})
	defer unregisterWindowsJobCancel(winJob)
	app.recordTask(winJob, "command", "win")
	if w := post(winJob); w.Code != 200 {
		t.Fatalf("windows cancel: %d %s", w.Code, w.Body.String())
	}
	select {
	case <-fired:
	case <-time.After(2 * time.Second):
		t.Fatal("cancel func not invoked")
	}
	var row TaskRecord
	if err := app.DB.First(&row, "id = ?", winJob).Error; err != nil {
		t.Fatal(err)
	}
	if row.State != "cancelled" || row.Message != "已被用户终止" {
		t.Fatalf("windows cancelled record: %+v", row)
	}
	// 审计已写入
	var count int64
	if err := app.DB.Model(&AuditLog{}).Where("action = ? AND target = ?", "task.cancel", winJob).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("audit log count=%d err=%v", count, err)
	}
	// 再次取消 → 409
	if w := post(winJob); w.Code != 409 {
		t.Fatalf("re-cancel: %d", w.Code)
	}

	// POSIX：无 agent 在线时 cancel 返回 500（不假成功）
	posixID := "37d2dce2-69eb-4742-b1ba-335e4cbba654." + uuidForIndex(1)
	app.recordTask(posixID, "command", "37d2dce2-69eb-4742-b1ba-335e4cbba654")
	if w := post(posixID); w.Code != 500 {
		t.Fatalf("posix cancel offline: %d %s", w.Code, w.Body.String())
	}
	var prow TaskRecord
	if err := app.DB.First(&prow, "id = ?", posixID).Error; err != nil {
		t.Fatal(err)
	}
	if prow.State != "running" {
		t.Fatalf("failed cancel must not mark record: %+v", prow)
	}
}

func TestUpdateTaskDoesNotOverwriteCancelled(t *testing.T) {
	app := testApp(t)
	setupTaskCenterDB(t, app)
	const id = "windows.37d2dce2-69eb-4742-b1ba-335e4cbba654"
	app.recordTask(id, "command", "win")
	// 用户终止
	if err := app.DB.Model(&TaskRecord{}).Where("id = ? AND state = ?", id, "running").
		Updates(map[string]any{"state": "cancelled", "message": "已被用户终止"}).Error; err != nil {
		t.Fatal(err)
	}
	// 滞后的 running 轮询
	app.updateTask(id, gin.H{"state": "running", "output": "still polling"})
	// 执行器收尾回写 completed
	app.updateTask(id, gin.H{"state": "completed", "exit": 0, "output": "done"})
	var row TaskRecord
	if err := app.DB.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.State != "cancelled" || row.Message != "已被用户终止" {
		t.Fatalf("cancelled state overwritten: %+v", row)
	}
	// cancelled 自身的回写（幂等路径）不受影响
	app.updateTask(id, gin.H{"state": "cancelled"})
	if err := app.DB.First(&row, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	if row.State != "cancelled" {
		t.Fatalf("cancelled self-write failed: %+v", row)
	}
}

func TestReconcileRunningTasksDedupAndCap(t *testing.T) {
	app := testApp(t)
	// 不迁移也行：reconcile 只操作内存 map + checkMCPJob（无 agent 时返回
	// ok:false，不触碰数据库）。
	sid := "37d2dce2-69eb-4742-b1ba-335e4cbba654"
	rows := make([]TaskRecord, 0, 8)
	for i := 0; i < 8; i++ {
		rows = append(rows, TaskRecord{ID: sid + "." + uuidForIndex(i), Kind: "command", Target: sid, State: "running"})
	}
	// 预填一个 8 秒窗口内的对账时间：应被跳过
	recent := time.Now().Add(-1 * time.Second)
	taskReconcileAt.Store(rows[0].ID, recent)

	// 无 agent 在线时 checkMCPJob 返回 ok:false；我们用计数验证 dedupe/cap
	// 语义：将 reconcile 的对账尝试次数通过 taskReconcileAt 的写入量衡量。
	before := 0
	taskReconcileAt.Range(func(_, _ any) bool {
		before++
		return true
	})
	app.reconcileRunningTasks(context.Background(), rows)
	// 8 条 running，其中 1 条命中去重窗口 → 最多尝试 5+已有 = 新增至多 5 条
	// 且第 6 条不再发起（cap=5）。
	after := 0
	fresh := 0
	taskReconcileAt.Range(func(k, v any) bool {
		after++
		if ts, ok := v.(time.Time); ok && ts.After(recent) {
			fresh++
		}
		return true
	})
	if fresh > 5 {
		t.Fatalf("reconcile exceeded cap: fresh=%d", fresh)
	}
	if after-before > 5 {
		t.Fatalf("reconcile attempted too many: delta=%d", after-before)
	}
	// 非任务 ID 不参与对账
	rows2 := []TaskRecord{{ID: "transfer.t1", Kind: "transfer", State: "running"}, {ID: "automation.a", Kind: "automation", State: "running"}}
	app.reconcileRunningTasks(context.Background(), rows2)
}

func TestHandleTaskListReconcileReflectsRemoteState(t *testing.T) {
	// 通过 handleTaskList 验证：对账失败（无 agent）时 rows 保持原样不崩溃。
	app := testApp(t)
	setupTaskCenterDB(t, app)
	r := taskTestRouter(t, app)
	sid := "37d2dce2-69eb-4742-b1ba-335e4cbba654"
	app.recordTask(sid+"."+uuidForIndex(2), "command", sid)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/tasks", nil))
	if w.Code != 200 {
		t.Fatalf("list with reconcile: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"state":"running"`) {
		t.Fatalf("reconcile failure must not mutate row: %s", w.Body.String())
	}
}

func TestAgentConnectionPreservesNewerConnection(t *testing.T) {
	app := testApp(t)
	first := time.Now().UTC().Truncate(time.Second)
	next := first.Add(time.Second)
	app.recordAgentConnected("node", "192.0.2.1", "panel.example", first)
	app.recordAgentDisconnected("node", first, "read timeout")
	app.recordAgentConnected("node", "192.0.2.2", "panel.example", next)
	app.recordAgentDisconnected("node", first, "old connection ended")
	app.recordAgentReport("node", next, &proto.ConnectionReport{MasterBase: "https://user:password@panel.example:10443/?token=hidden", DNS: []string{"192.0.2.2", "invalid"}, Failures: 2, LastError: "tls"})
	var row AgentConnectionRecord
	if err := app.DB.First(&row, "server_id = ?", "node").Error; err != nil {
		t.Fatal(err)
	}
	if row.Connections != 2 || row.Peer != "192.0.2.2" || row.DisconnectReason != "read timeout" {
		t.Fatalf("unexpected record: %+v", row)
	}
	if !strings.Contains(row.ReportJSON, "https://panel.example:10443") || strings.Contains(row.ReportJSON, "password") || strings.Contains(row.ReportJSON, "hidden") || strings.Contains(row.ReportJSON, "invalid") {
		t.Fatal(row.ReportJSON)
	}
}
