package master

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gorilla/websocket"
)

// reapplyPost 发起一次带认证与确认的重推请求。
func reapplyPost(t *testing.T, r http.Handler, token, id, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/servers/"+id+"/reapply", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	r.ServeHTTP(w, req)
	return w
}

func TestReapplyServerConfigOffline(t *testing.T) {
	app := testApp(t)
	token := login(t, app)
	server := Server{ID: "reapply-offline"}
	if err := app.DB.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	r := app.Router()
	// 未确认、不存在、离线三种失败路径。
	if w := reapplyPost(t, r, token, server.ID, `{}`); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "confirmation_required") {
		t.Fatalf("unconfirmed: %d %s", w.Code, w.Body.String())
	}
	if w := reapplyPost(t, r, token, "ghost", `{"confirm":true}`); w.Code != http.StatusNotFound {
		t.Fatalf("missing server: %d %s", w.Code, w.Body.String())
	}
	w := reapplyPost(t, r, token, server.ID, `{"confirm":true}`)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "server is offline") {
		t.Fatalf("offline server: %d %s", w.Code, w.Body.String())
	}
}

func TestReapplyServerConfigOnlineResults(t *testing.T) {
	app := testApp(t)
	token := login(t, app)
	server := Server{ID: "reapply-online"}
	if err := app.DB.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	// 真实 WebSocket 连接，让 Hub.Send 能下发 network_probes。
	received := make(chan proto.Envelope, 16)
	up := websocket.Upgrader{}
	wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		for {
			var env proto.Envelope
			if err := conn.ReadJSON(&env); err != nil {
				return
			}
			received <- env
		}
	}))
	defer wsServer.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	app.Hub.agents[server.ID] = &AgentConn{ServerID: server.ID, Conn: conn, lastSeen: time.Now()}

	r := app.Router()
	w := reapplyPost(t, r, token, server.ID, `{"confirm":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("reapply: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		OK      bool               `json:"ok"`
		Results []ModulePushResult `json:"results"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK {
		t.Fatalf("expected all pushes successful: %s", w.Body.String())
	}
	names := map[string]bool{}
	for _, res := range out.Results {
		names[res.Module] = true
		if !res.OK || res.Error != "" {
			t.Fatalf("unexpected failed result: %+v", res)
		}
	}
	// firewall / realm / frp / watchlist 四个模块 + network_probes。
	for _, want := range []string{"firewall", "realm", "frp", "watchlist", "network_probes"} {
		if !names[want] {
			t.Fatalf("missing %s result: %s", want, w.Body.String())
		}
	}
	select {
	case env := <-received:
		if env.Type != proto.CmdApplyNetworkProbes {
			t.Fatalf("unexpected first command: %s", env.Type)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("network probes command not received")
	}
	// 审计日志记录 reapply 动作（auditDetail 写入 detail 列）。
	var logs []AuditLog
	if err := app.DB.Where("server_id = ? AND detail = ?", server.ID, "reapply config").Find(&logs).Error; err != nil || len(logs) == 0 {
		t.Fatalf("audit log missing: %v logs=%d", err, len(logs))
	}
}

func TestReapplyServerConfigPartialFailure(t *testing.T) {
	app := testApp(t)
	server := Server{ID: "reapply-fail"}
	if err := app.DB.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	// 离线节点不能走 HTTP handler；直接验证 pushAgentConfigReport 对每个模块
	// 独立记录错误，以便前端看到失败项。
	results := app.pushAgentConfigReport(server.ID)
	if len(results) == 0 {
		t.Fatal("no push results")
	}
	allOK := true
	for _, res := range results {
		if !res.OK && res.Error != "" {
			allOK = false
		}
	}
	if allOK {
		t.Fatalf("offline pushes should report failures: %+v", results)
	}
}

func TestLastApplyByKindIndependent(t *testing.T) {
	app := testApp(t)
	id := "apply-kinds"
	if err := app.DB.Create(&Server{ID: id}).Error; err != nil {
		t.Fatal(err)
	}
	// 按 agent_ws.go 的处理逻辑，模拟 firewall、realm 两条回执先后到达。
	records := map[string]ApplyRecord{}
	apply := func(kind, status, message string) {
		records[kind] = ApplyRecord{Status: status, Message: message, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
		encoded, err := json.Marshal(records)
		if err != nil {
			t.Fatal(err)
		}
		if err := app.DB.Model(&Server{}).Where("id = ?", id).Updates(map[string]any{
			"last_apply": kind + " " + status, "last_apply_by_kind": string(encoded),
		}).Error; err != nil {
			t.Fatal(err)
		}
	}
	apply("firewall", "fail", "permission denied")
	apply("realm", "ok", "applied")
	var row Server
	if err := app.DB.Where("id = ?", id).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	var got map[string]ApplyRecord
	if err := json.Unmarshal([]byte(row.LastApplyByKindJSON), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["firewall"].Status != "fail" || got["realm"].Status != "ok" {
		t.Fatalf("per-kind records overwritten: %+v", got)
	}
	if got["firewall"].Message != "permission denied" || got["realm"].Message != "applied" {
		t.Fatalf("per-kind messages lost: %+v", got)
	}
	// fillLive 回填字段后，API 输出应包含两个模块的独立回执。
	row.LastApplyByKind = nil
	app.fillLive(&row, true)
	if len(row.LastApplyByKind) != 2 {
		t.Fatalf("fillLive lost per-kind records: %+v", row.LastApplyByKind)
	}
}
