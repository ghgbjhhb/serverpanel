package realm

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/example/server-panel/internal/modules"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestValidateRuleOK(t *testing.T) {
	r := &Rule{Name: "web", Protocol: "tcp", ListenAddr: "0.0.0.0:10000", RemoteAddr: "1.1.1.1:20000"}
	if err := ValidateRule(r); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
}

func TestValidateRuleRejects(t *testing.T) {
	cases := []Rule{
		{Protocol: "http", ListenAddr: "0.0.0.0:1", RemoteAddr: "1.1.1.1:2"},
		{Protocol: "tcp", ListenAddr: `0.0.0.0:1"`, RemoteAddr: "1.1.1.1:2"},
		{Protocol: "tcp", ListenAddr: "0.0.0.0:1\nremote=\"evil\"", RemoteAddr: "1.1.1.1:2"},
		{Protocol: "tcp", ListenAddr: "noport", RemoteAddr: "1.1.1.1:2"},
		{Protocol: "tcp", ListenAddr: "0.0.0.0:0", RemoteAddr: "1.1.1.1:2"},
		{Protocol: "tcp", ListenAddr: "0.0.0.0:99999", RemoteAddr: "1.1.1.1:2"},
		{Protocol: "tcp", ListenAddr: "0.0.0.0:1", RemoteAddr: ""},
	}
	for i, c := range cases {
		if err := ValidateRule(&c); err == nil {
			t.Fatalf("case %d should fail: %+v", i, c)
		}
	}
}

func TestRenderTOMLEscapesQuotes(t *testing.T) {
	toml := RenderTOML([]Rule{{ListenAddr: `0.0.0.0:1`, RemoteAddr: "1.1.1.1:2", Protocol: "tcp"}})
	if !strings.Contains(toml, `listen = "0.0.0.0:1"`) {
		t.Fatalf("bad toml: %s", toml)
	}
	// 注入载荷即使绕过校验也不会破坏 TOML 结构（%q 转义）。
	evil := RenderTOML([]Rule{{ListenAddr: `a"b`, RemoteAddr: "c\nd", Protocol: "tcp"}})
	if strings.Contains(evil, "listen = \"a\"b\"") {
		t.Fatalf("unescaped injection: %s", evil)
	}
}

// ---------- 新增覆盖 ----------

func TestValidateRuleIPv6(t *testing.T) {
	valid := []string{
		"[::]:80",
		"[::1]:8080",
		"[2001:db8::1]:443",
		"example.com:8443",
		"sub.example.com:1",
		"127.0.0.1:65535",
	}
	for _, addr := range valid {
		r := &Rule{Protocol: "tcp", ListenAddr: addr, RemoteAddr: "1.1.1.1:2"}
		if err := ValidateRule(r); err != nil {
			t.Fatalf("addr %q should pass: %v", addr, err)
		}
	}
	invalid := []string{
		" [::1]:80",
		"[::1]:80 ",
		"[::1]:0",
		"[::1]:65536",
		"[::1]:80evil",
		"[::1]",
		"::1:80",
		"[::1]:8\n0",
		"[::1]:8\"0",
		"[::1]:8\t0",
		"[::1]:8\x000",
	}
	for _, addr := range invalid {
		r := &Rule{Protocol: "tcp", ListenAddr: addr, RemoteAddr: "1.1.1.1:2"}
		if err := ValidateRule(r); err == nil {
			t.Fatalf("addr %q should fail", addr)
		}
	}
}

func TestRenderTOMLRemarkComment(t *testing.T) {
	r := Rule{
		Name:       "Web",
		Remark:     "业务站点\n evil = true\r",
		Protocol:   "tcp",
		ListenAddr: "0.0.0.0:1",
		RemoteAddr: "1.1.1.1:2",
	}
	toml := RenderTOML([]Rule{r})
	if !strings.Contains(toml, "# name: Web") {
		t.Fatalf("missing name comment: %s", toml)
	}
	if !strings.Contains(toml, "# remark: ") {
		t.Fatalf("missing remark comment: %s", toml)
	}
	// 换行/控制字符被清洗，注入内容只能留在注释行内，不会成为裸 TOML 语句。
	for _, line := range strings.Split(toml, "\n") {
		if strings.Contains(line, "evil = true") && !strings.HasPrefix(strings.TrimSpace(line), "#") {
			t.Fatalf("injected remark leaked as bare TOML: %s", toml)
		}
	}
	if !strings.Contains(toml, "# remark: 业务站点 evil = true") {
		t.Fatalf("remark not sanitized to single line: %s", toml)
	}
	// realm 解析字段必须仍是合法 TOML 行。
	if !strings.Contains(toml, `listen = "0.0.0.0:1"`) || !strings.Contains(toml, `remote = "1.1.1.1:2"`) {
		t.Fatalf("bad toml: %s", toml)
	}
}

// newRealmTestEnv 构造带内存 SQLite、gin 路由和 Sender 桩的测试环境。
func newRealmTestEnv(t *testing.T) (*gin.Engine, *gorm.DB, *int) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "realm.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	m := New(db).(*Module)
	router := gin.New()
	group := router.Group("/api/v1")
	m.RegisterRoutes(group)

	oldSender := Sender
	oldCap := modules.CheckServerCapability
	t.Cleanup(func() { Sender, modules.CheckServerCapability = oldSender, oldCap })
	pushes := 0
	Sender = func(string, []Rule) error { pushes++; return nil }
	modules.CheckServerCapability = func(string, string) (bool, error) { return true, nil }
	return router, db, &pushes
}

func doRequest(t *testing.T, router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(w, req)
	return w
}

func decodeBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("bad json: %s (%v)", w.Body, err)
	}
	return body
}

func TestCreateListenAddrConflict(t *testing.T) {
	router, db, pushes := newRealmTestEnv(t)
	r := Rule{ServerID: "node", Protocol: "tcp", ListenAddr: "[::1]:8080", RemoteAddr: "1.1.1.1:2", Enabled: true}
	if err := db.Create(&r).Error; err != nil {
		t.Fatal(err)
	}
	w := doRequest(t, router, "POST", "/api/v1/servers/node/realm/rules",
		`{"name":"new","listen_addr":"[::1]:8080","remote_addr":"2.2.2.2:3"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	body := decodeBody(t, w)
	if body["error"] != "listen_addr already in use on this server" {
		t.Fatalf("unexpected error: %s", w.Body)
	}
	if *pushes != 0 {
		t.Fatalf("conflict triggered push: %d", *pushes)
	}
	// 不同机器不受影响。
	w = doRequest(t, router, "POST", "/api/v1/servers/other/realm/rules",
		`{"listen_addr":"[::1]:8080","remote_addr":"2.2.2.2:3"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("other server should succeed: %d %s", w.Code, w.Body)
	}
}

func TestUpdateListenAddrConflict(t *testing.T) {
	router, db, _ := newRealmTestEnv(t)
	r1 := Rule{ServerID: "node", Protocol: "tcp", ListenAddr: "[::1]:8080", RemoteAddr: "1.1.1.1:2", Enabled: true}
	r2 := Rule{ServerID: "node", Protocol: "tcp", ListenAddr: "0.0.0.0:9090", RemoteAddr: "1.1.1.1:3", Enabled: true}
	if err := db.Create(&r1).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&r2).Error; err != nil {
		t.Fatal(err)
	}
	w := doRequest(t, router, "PUT", "/api/v1/servers/node/realm/rules/"+itoa(r2.ID),
		`{"protocol":"tcp","listen_addr":"[::1]:8080","remote_addr":"1.1.1.1:3"}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	// 更新自身地址不应冲突。
	w = doRequest(t, router, "PUT", "/api/v1/servers/node/realm/rules/"+itoa(r2.ID),
		`{"protocol":"tcp","listen_addr":"0.0.0.0:9091","remote_addr":"1.1.1.1:3"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("self update should succeed: %d %s", w.Code, w.Body)
	}
}

func itoa(n uint) string { return strconv.FormatUint(uint64(n), 10) }

func TestBatch(t *testing.T) {
	router, db, pushes := newRealmTestEnv(t)
	for i := 0; i < 3; i++ {
		r := Rule{ServerID: "node", Protocol: "tcp", ListenAddr: "0.0.0.0:" + itoa(uint(9000+i)), RemoteAddr: "1.1.1.1:2"}
		if err := db.Create(&r).Error; err != nil {
			t.Fatal(err)
		}
	}
	var all []Rule
	db.Where("server_id = ?", "node").Find(&all)
	ids := []uint{all[0].ID, all[1].ID, all[2].ID}
	body, _ := json.Marshal(map[string]any{"action": "disable", "ids": ids})
	w := doRequest(t, router, "POST", "/api/v1/servers/node/realm/batch", string(body))
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	resp := decodeBody(t, w)
	if resp["ok"] != true || resp["affected"] != float64(3) || resp["pushed"] != true {
		t.Fatalf("unexpected response: %s", w.Body)
	}
	if *pushes != 1 {
		t.Fatalf("expected one push, got %d", *pushes)
	}
	var enabled int64
	db.Model(&Rule{}).Where("server_id = ? AND enabled = ?", "node", true).Count(&enabled)
	if enabled != 0 {
		t.Fatalf("expected all disabled, got %d", enabled)
	}
	// 非法动作返回 400。
	w = doRequest(t, router, "POST", "/api/v1/servers/node/realm/batch", `{"action":"bogus","ids":[1]}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad action status=%d body=%s", w.Code, w.Body)
	}
}

func TestExportImport(t *testing.T) {
	router, db, pushes := newRealmTestEnv(t)
	db.Create(&Rule{ServerID: "node", Name: "orig", Remark: "备注", Protocol: "tcp", ListenAddr: "[::1]:8080", RemoteAddr: "1.1.1.1:2", Enabled: true})

	// export
	w := doRequest(t, router, "GET", "/api/v1/servers/node/realm/export", "")
	if w.Code != http.StatusOK {
		t.Fatalf("export status=%d body=%s", w.Code, w.Body)
	}
	var exported struct {
		Rules []Rule `json:"rules"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &exported); err != nil {
		t.Fatal(err)
	}
	if len(exported.Rules) != 1 || exported.Rules[0].ListenAddr != "[::1]:8080" || exported.Rules[0].Remark != "备注" {
		t.Fatalf("bad export: %s", w.Body)
	}

	// import：一条合法、一条 listen_addr 冲突、一条非法地址。
	importBody := `{"rules":[
		{"name":"n1","listen_addr":"[2001:db8::1]:443","remote_addr":"2.2.2.2:4"},
		{"name":"dup","listen_addr":"[::1]:8080","remote_addr":"2.2.2.2:5"},
		{"name":"bad","listen_addr":"bogus","remote_addr":"2.2.2.2:6"}
	]}`
	*pushes = 0
	w = doRequest(t, router, "POST", "/api/v1/servers/node/realm/import", importBody)
	if w.Code != http.StatusOK {
		t.Fatalf("import status=%d body=%s", w.Code, w.Body)
	}
	resp := decodeBody(t, w)
	if resp["imported"] != float64(1) || resp["skipped"] != float64(2) || resp["pushed"] != true {
		t.Fatalf("unexpected import response: %s", w.Body)
	}
	if *pushes != 1 {
		t.Fatalf("expected one push, got %d", *pushes)
	}
	var count int64
	db.Model(&Rule{}).Where("server_id = ?", "node").Count(&count)
	if count != 2 {
		t.Fatalf("expected 2 rules after import, got %d", count)
	}
}

func TestStatusScriptAndServiceAction(t *testing.T) {
	router, _, _ := newRealmTestEnv(t)
	w := doRequest(t, router, "GET", "/api/v1/servers/node/realm/status-script", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status-script: %d %s", w.Code, w.Body)
	}
	script := decodeBody(t, w)["script"].(string)
	for _, want := range []string{
		"command -v realm", "realm --version", "systemctl is-active realm",
		"MainPID", "ss -lntup", "journalctl -u realm -n 20",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("script missing %q: %s", want, script)
		}
	}
	if strings.Count(script, "timeout 5") < 6 {
		t.Fatalf("expected timeout guards on each command: %s", script)
	}

	for _, action := range []string{"start", "stop", "restart"} {
		w = doRequest(t, router, "POST", "/api/v1/servers/node/realm/service-action", `{"action":"`+action+`"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("service-action %s: %d %s", action, w.Code, w.Body)
		}
		out := decodeBody(t, w)["script"].(string)
		if !strings.Contains(out, "systemctl "+action+" realm") {
			t.Fatalf("bad script for %s: %s", action, out)
		}
	}
	w = doRequest(t, router, "POST", "/api/v1/servers/node/realm/service-action", `{"action":"rm -rf /"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("bad action should fail: %d %s", w.Code, w.Body)
	}
}

func TestPushFailureFields(t *testing.T) {
	router, _, pushes := newRealmTestEnv(t)
	Sender = func(string, []Rule) error { (*pushes)++; return errors.New("agent offline") }
	w := doRequest(t, router, "POST", "/api/v1/servers/node/realm/rules",
		`{"listen_addr":"[::1]:80","remote_addr":"1.1.1.1:2"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body)
	}
	resp := decodeBody(t, w)
	if resp["pushed"] != false || resp["push_error"] != "agent offline" {
		t.Fatalf("missing push failure fields: %s", w.Body)
	}
	// 批量操作同样透出 pushed/push_error。
	w = doRequest(t, router, "POST", "/api/v1/servers/node/realm/batch", `{"action":"enable","ids":[1]}`)
	resp = decodeBody(t, w)
	if resp["pushed"] != false || resp["push_error"] != "agent offline" {
		t.Fatalf("batch missing push failure fields: %s", w.Body)
	}
}
