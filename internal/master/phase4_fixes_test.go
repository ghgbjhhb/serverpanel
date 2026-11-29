package master

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

// 1. AlertEvent.Sub 必须回显给前端（用于“重试升级”等按子键操作）。
func TestPhase4AlertEventSubJSON(t *testing.T) {
	ev := AlertEvent{ServerID: "s1", Kind: "apply", Sub: "upgrade", Status: "firing"}
	raw, err := json.Marshal(ev)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["sub"] != "upgrade" {
		t.Fatalf("sub missing in AlertEvent JSON: %s", raw)
	}
	// 空 sub 应被 omitempty 省略，兼容旧响应。
	raw, _ = json.Marshal(AlertEvent{ServerID: "s1"})
	if strings.Contains(string(raw), `"sub"`) {
		t.Fatalf("empty sub should be omitted: %s", raw)
	}
}

// 2. 逾期资产续期从 max(today, oldRenewalDate) 起顺延 CycleMonths 个自然月。
func TestPhase4OverdueRenewalBase(t *testing.T) {
	today := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, old string
		want      string
	}{
		{"overdue", "2026-01-01", "2026-11-30"},
		{"future", "2027-01-15", "2027-01-15"},
		{"empty", "", "2026-11-30"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base, err := renewalBase(tc.old, today)
			if err != nil {
				t.Fatal(err)
			}
			if got := base.Format("2006-01-02"); got != tc.want {
				t.Fatalf("renewalBase(%q) = %s, want %s", tc.old, got, tc.want)
			}
		})
	}
	// 端到端：逾期 3 个月周期续期后落在今天 +3 月。
	base, _ := renewalBase("2026-01-01", today)
	if got := addCalendarMonths(base, 3).Format("2006-01-02"); got != "2027-02-28" {
		t.Fatalf("overdue renewal target = %s, want 2027-02-28", got)
	}
}

// 3. handleListAudit 返回 username，且保留 AuditLog 全部原字段。
func TestPhase4AuditListUsername(t *testing.T) {
	app := testApp(t)
	gin.SetMode(gin.TestMode)
	app.DB.Create(&User{Username: "alice", Status: "active"})
	app.DB.Create(&User{Username: "bob", Status: "active"})
	var alice, bob User
	app.DB.First(&alice, "username = ?", "alice")
	app.DB.First(&bob, "username = ?", "bob")
	app.DB.Create(&AuditLog{UserID: alice.ID, ServerID: "s1", Action: "POST /exec", Target: "s1", IP: "1.2.3.4", Status: "ok", Detail: "run"})
	app.DB.Create(&AuditLog{UserID: bob.ID, ServerID: "s2", Action: "GET /servers", Status: "ok"})
	app.DB.Create(&AuditLog{UserID: 999999, Action: "orphan"}) // 已删除用户：username 省略

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/audit-logs?action=POST+%2Fexec", nil)
	app.handleListAudit(c)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 1 {
		t.Fatalf("expected 1 item, got %d: %s", len(out.Items), w.Body.String())
	}
	row := out.Items[0]
	if row["username"] != "alice" {
		t.Fatalf("username=%v, want alice: %s", row["username"], w.Body.String())
	}
	for _, k := range []string{"id", "user_id", "server_id", "action", "target", "ip", "status", "detail", "created_at"} {
		if _, ok := row[k]; !ok {
			t.Fatalf("missing original audit field %q: %s", k, w.Body.String())
		}
	}
}

// 4. 静音窗口内 ≥3 台离线不产生集群雪崩告警/推送。
func TestPhase4AvalancheMuted(t *testing.T) {
	app := testApp(t)
	// 静音窗口：未来 1 小时（更新 ensureSettings 已创建的默认行，避免第二行干扰 First）。
	muteUntil := time.Now().Add(time.Hour)
	if err := app.DB.Model(&Settings{}).Where("id = ?", 1).Update("mute_until", &muteUntil).Error; err != nil {
		t.Fatal(err)
	}
	app.settingsCache.Store(nil)
	for _, id := range []string{"n1", "n2", "n3"} {
		hb := time.Now().Add(-2 * time.Hour)
		app.DB.Create(&Server{ID: id, Status: "online", LastHeartbeat: &hb})
	}
	app.janitorOnce()
	var n int64
	if err := app.DB.Model(&AlertEvent{}).Where("server_id = ? AND kind = ?", "cluster", "avalanche_offline").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("avalanche alert fired during mute window: %d", n)
	}
	// 逐机离线行由雪崩合并分支直接落库（不调用 webhook 推送），静音期抑制的是
	// 集群雪崩告警与推送，逐机行本身不触发通知风暴。
	// 静音过期后应恢复触发。
	past := time.Now().Add(-time.Hour)
	app.DB.Model(&Settings{}).Where("id = ?", 1).Update("mute_until", &past)
	app.settingsCache.Store(nil)
	// 首轮已将服务器置 offline，恢复在线后第二轮才重新检测失联。
	hb := time.Now().Add(-2 * time.Hour)
	app.DB.Model(&Server{}).Where("id IN ?", []string{"n1", "n2", "n3"}).Updates(map[string]any{"status": "online", "last_heartbeat": &hb})
	app.janitorOnce()
	if err := app.DB.Model(&AlertEvent{}).Where("server_id = ? AND kind = ?", "cluster", "avalanche_offline").Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("avalanche alert should fire after mute expires: %d", n)
	}
}

// 5. test-notify 反馈真实成功/失败数，不再对失败通道虚报成功。
func TestPhase4TestNotifyRealReceipt(t *testing.T) {
	a := maintenanceTestApp(t)
	r := gin.New()
	a.RegisterMaintenanceRoutes(r.Group("/maintenance-test"))
	// 配置一个不可达的 webhook（端口 1 必定失败），且只测该通道。
	a.DB.Model(&MaintenanceConfig{}).Where("id = 1").Updates(map[string]any{"webhook_enabled": true, "webhook_url": "http://127.0.0.1:1/unreachable"})

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/maintenance-test/maintenance/test-notify", bytes.NewReader([]byte(`{"channel":"webhook"}`))))
	if w.Code != 200 {
		// 失败通道旧版仍返回 200；新版按真实结果：我们保持 200 但 ok=false / failed=1。
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var out struct {
		OK      bool `json:"ok"`
		Sent    int  `json:"sent"`
		Failed  int  `json:"failed"`
		Results []struct {
			Channel string `json:"channel"`
			OK      bool   `json:"ok"`
			Error   string `json:"error"`
		} `json:"results"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.OK || out.Sent != 0 || out.Failed != 1 {
		t.Fatalf("unexpected receipt: %+v body=%s", out, w.Body.String())
	}
	if len(out.Results) != 1 || out.Results[0].Channel != "webhook" || out.Results[0].OK || out.Results[0].Error == "" {
		t.Fatalf("unexpected results: %+v", out.Results)
	}
}
