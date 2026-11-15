package master

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func TestMCPVersionAndSessionLifecycle(t *testing.T) {
	mcpLimitBucket = newBucket(1000, time.Minute)
	app := testApp(t)
	const token = "protocol-test-token"
	app.DB.Create(&MCPLink{TokenHash: shareTokenHash(token), ExpiresAt: time.Now().Add(time.Hour)})
	router := app.Router()
	endpoint := "/api/v1/mcp/" + token
	call := func(method, body, session string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, endpoint, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Mcp-Session-Id", session)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		return response
	}

	response := call("POST", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2099-01-01"}}`, "")
	var initialized struct {
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"result"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &initialized); err != nil || response.Code != 200 || initialized.Result.ProtocolVersion != "2025-11-25" {
		t.Fatalf("initialize: status=%d body=%s", response.Code, response.Body)
	}
	session := response.Header().Get("Mcp-Session-Id")
	if session == "" {
		t.Fatal("missing session ID")
	}
	list := `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	if response = call("POST", list, session); response.Code != 200 {
		t.Fatalf("list: %d", response.Code)
	}

	// Simulate Master restart with fresh in-memory state sharing the same DB and JWTSecret:
	// stateless HMAC session must remain valid without forcing re-initialize.
	restarted := NewApp(app.Cfg, app.DB)
	t.Cleanup(restarted.Hub.Close)
	req := httptest.NewRequest("POST", endpoint, bytes.NewBufferString(list))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Mcp-Session-Id", session)
	restartRec := httptest.NewRecorder()
	restarted.Router().ServeHTTP(restartRec, req)
	if restartRec.Code != 200 {
		t.Fatalf("expected HMAC session to survive restart, got %d", restartRec.Code)
	}

	if response = call("POST", list, "unknown-session"); response.Code != 404 {
		t.Fatalf("unknown session: %d", response.Code)
	}
	if response = call("DELETE", "", session); response.Code != 204 {
		t.Fatalf("delete: %d", response.Code)
	}
	if response = call("POST", list, session); response.Code != 404 {
		t.Fatalf("deleted session: %d", response.Code)
	}
}

func TestMCPBearerAuthVersionEchoAndGet405(t *testing.T) {
	mcpLimitBucket = newBucket(1000, time.Minute)
	app := testApp(t)
	const token = "bearer-test-token"
	app.DB.Create(&MCPLink{TokenHash: shareTokenHash(token), ExpiresAt: time.Now().Add(time.Hour)})
	router := app.Router()
	initBody := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`

	// Bearer 直连（URL 不带 token）完成 initialize 并下发会话
	req := httptest.NewRequest("POST", "/api/v1/mcp", bytes.NewBufferString(initBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("bearer initialize: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Mcp-Session-Id") == "" {
		t.Fatal("missing Mcp-Session-Id on bearer initialize")
	}

	req = httptest.NewRequest("POST", "/api/v1/mcp", bytes.NewBufferString(initBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("bearer wrong token: %d", rec.Code)
	}

	// 非 SSE 的 GET 必须 405（Streamable HTTP 规范 MUST）
	req = httptest.NewRequest("GET", "/api/v1/mcp/"+token, nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != 405 {
		t.Fatalf("GET without SSE accept: %d", rec.Code)
	}
	if rec.Header().Get("Allow") == "" {
		t.Fatal("missing Allow header on 405")
	}

	// 版本协商：支持集合内的老版本原样回显
	req = httptest.NewRequest("POST", "/api/v1/mcp/"+token, bytes.NewBufferString(`{"jsonrpc":"2.0","id":2,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"protocolVersion":"2024-11-05"`) {
		t.Fatalf("legacy version echo: %d %s", rec.Code, rec.Body)
	}

	// mcp_url 前缀：配置 MCP_PUBLIC_BASE 时优先（443 反代场景）
	appCfg := &App{Cfg: Config{MCPPublicBase: "https://panel.example.com/panel-mcp"}}
	cr, _ := gin.CreateTestContext(httptest.NewRecorder())
	cr.Request = httptest.NewRequest("GET", "/api/v1/mcp-links", nil)
	if got := appCfg.mcpPublicURLBase(cr); got != "https://panel.example.com/panel-mcp" {
		t.Fatalf("MCPPublicBase override: %s", got)
	}
	fallback := &App{Cfg: Config{}}
	// 生产环境由 publicBaseMiddleware 注入请求级 public_base（见 server.go）。
	cr.Set("public_base", "https://panel.example.com:10443")
	if got := fallback.mcpPublicURLBase(cr); got != "https://panel.example.com:10443/api/v1/mcp" {
		t.Fatalf("mcp url fallback: %s", got)
	}
}

func TestMCPLinkScopeFiltering(t *testing.T) {
	mcpLimitBucket = newBucket(1000, time.Minute)
	app := testApp(t)
	const token = "scope-test-token"
	app.DB.Create(&MCPLink{TokenHash: shareTokenHash(token), Scope: mcpScopeReadOnly, ExpiresAt: time.Now().Add(time.Hour)})
	router := app.Router()
	endpoint := "/api/v1/mcp/" + token

	call := func(body, session string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", endpoint, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Mcp-Session-Id", session)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	rec := call(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`, "")
	session := rec.Header().Get("Mcp-Session-Id")
	if session == "" {
		t.Fatal("missing session")
	}

	rec = call(`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`, session)
	var listed struct {
		Result struct {
			Tools []struct{ Name string `json:"name"` } `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("tools/list decode: %v %s", err, rec.Body)
	}
	names := map[string]bool{}
	for _, tl := range listed.Result.Tools {
		names[tl.Name] = true
	}
	if len(names) != 8 {
		t.Fatalf("readonly scope should expose 8 tools, got %d: %v", len(names), names)
	}
	if names["execute_command"] || names["edit_file_block"] || names["write_file"] {
		t.Fatalf("readonly scope must not expose mutating tools: %v", names)
	}
	if !names["read_file_lines"] || !names["check_job"] {
		t.Fatalf("readonly scope missing read tools: %v", names)
	}

	rec = call(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"edit_file_block","arguments":{"server_id":"x","path":"/etc/a"}}}`, session)
	if !strings.Contains(rec.Body.String(), "tool not available for this link") {
		t.Fatalf("out-of-scope call should be rejected: %s", rec.Body)
	}

	// full 作用域（旧链接 Scope 为空）仍暴露全量
	app.DB.Create(&MCPLink{TokenHash: shareTokenHash("scope-full-token"), ExpiresAt: time.Now().Add(time.Hour)})
	req := httptest.NewRequest("POST", "/api/v1/mcp/scope-full-token", bytes.NewBufferString(`{"jsonrpc":"2.0","id":4,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	count := strings.Count(rec.Body.String(), `"name":`)
	if count != 14 {
		t.Fatalf("full scope should expose 14 tools, got %d", count)
	}
}

func TestMCPLinkCreateScopeAndTTLDefault(t *testing.T) {
	app := testApp(t)
	token := login(t, app)
	do := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/v1/mcp-links", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		app.Router().ServeHTTP(rec, req)
		return rec
	}
	rec := do(`{"label":"dbg","scope":"debug"}`)
	if rec.Code != 201 {
		t.Fatalf("create debug link: %d %s", rec.Code, rec.Body)
	}
	var created struct {
		Scope     string    `json:"scope"`
		ExpiresAt time.Time `json:"expires_at"`
		McpURL    string    `json:"mcp_url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Scope != "debug" {
		t.Fatalf("scope: %s", created.Scope)
	}
	if d := time.Until(created.ExpiresAt); d < 29*24*time.Hour || d > 31*24*time.Hour {
		t.Fatalf("default TTL should be ~30 days, got %v", d)
	}
	if !strings.Contains(created.McpURL, "/api/v1/mcp/") {
		t.Fatalf("mcp_url: %s", created.McpURL)
	}
	if rec = do(`{"label":"bad","scope":"power"}`); rec.Code != 400 {
		t.Fatalf("invalid scope should 400, got %d", rec.Code)
	}
	if rec = do(`{"label":"full"}`); rec.Code != 201 {
		t.Fatalf("default scope create: %d", rec.Code)
	}
}

func TestServerReferencesAndTags(t *testing.T) {
	app := testApp(t)
	app.DB.Create(&Server{ID: "a", Name: "web-hk", IPv4: "192.0.2.1", Group: "prod", Tags: []string{"hk"}})
	app.DB.Create(&Server{ID: "b", Name: "web-us", IPv4: "192.0.2.2", Group: "prod", Tags: []string{"us"}})
	ids, err := app.resolveMCPServerIDs([]string{"tag:hk", "group:prod", "192.0.2.1"})
	if err != nil || len(ids) != 2 || ids[0] != "a" || ids[1] != "b" {
		t.Fatalf("ids=%v error=%v", ids, err)
	}
	token := login(t, app)
	req := httptest.NewRequest("GET", "/api/v1/servers/web-hk", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	app.Router().ServeHTTP(response, req)
	if response.Code != 200 {
		t.Fatalf("name route: %d %s", response.Code, response.Body)
	}
	req = httptest.NewRequest("PATCH", "/api/v1/servers/192.0.2.1", bytes.NewBufferString(`{"tags":["hk","edge"]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	response = httptest.NewRecorder()
	app.Router().ServeHTTP(response, req)
	if response.Code != 200 {
		t.Fatalf("tag update: %d %s", response.Code, response.Body)
	}
	ids, err = app.resolveMCPServerIDs([]string{"tag:edge"})
	if err != nil || len(ids) != 1 || ids[0] != "a" {
		t.Fatalf("updated tags=%v error=%v", ids, err)
	}
}

func TestMCPAnnotationsAndLargeResultAvoidsDoublePayload(t *testing.T) {
	tools := mcpToolDefinitions()
	if len(tools) != 14 {
		t.Fatalf("expected 14 tools, got %d", len(tools))
	}
	seenReadOnly := map[string]bool{}
	for _, tool := range tools {
		name, _ := tool["name"].(string)
		ann, ok := tool["annotations"].(gin.H)
		if !ok {
			t.Fatalf("tool %s missing annotations", name)
		}
		if ro, _ := ann["readOnlyHint"].(bool); ro {
			seenReadOnly[name] = true
		}
		if destr, _ := ann["destructiveHint"].(bool); destr {
			t.Fatalf("tool %s should not set destructiveHint=true so web AI clients allow session-level approval", name)
		}
	}
	for _, roName := range []string{"list_servers", "check_servers", "check_job", "get_project_overview", "list_dir", "read_file_lines", "search_code", "inspect_service"} {
		if !seenReadOnly[roName] {
			t.Fatalf("expected %s to have readOnlyHint=true", roName)
		}
	}
	if seenReadOnly["execute_command"] || seenReadOnly["write_file"] {
		t.Fatal("mutating tools must not set readOnlyHint=true")
	}

	large := gin.H{"output": strings.Repeat("A", 300<<10)}
	largeRes := mcpToolResult(large)
	largeContent := largeRes["content"].([]gin.H)
	if len(largeContent[0]["text"].(string)) > 256 {
		t.Fatalf("expected compact summary in content[0].text for large response, got len=%d", len(largeContent[0]["text"].(string)))
	}
	smallRes := mcpToolResult(gin.H{"output": "ok"})
	smallText := smallRes["content"].([]gin.H)[0]["text"].(string)
	if !strings.Contains(smallText, `"output":"ok"`) {
		t.Fatalf("expected full inline text for small result, got %q", smallText)
	}

	errRes := mcpToolError(json.RawMessage(`7`), "boom")
	result := errRes["result"].(gin.H)
	if result["isError"] != true {
		t.Fatal("tool error result must set isError=true")
	}
	if !strings.Contains(result["content"].([]gin.H)[0]["text"].(string), "boom") {
		t.Fatalf("tool error text should carry the message, got %v", result["content"])
	}
}

func TestMCPEditSyntaxValidationDiffAndExecSummary(t *testing.T) {
	if err := validateEditedFileSyntax("/etc/app/config.json", `{"ok": true}`); err != nil {
		t.Fatalf("valid json rejected: %v", err)
	}
	if err := validateEditedFileSyntax("/etc/app/config.json", `{"ok": }`); err == nil {
		t.Fatal("invalid json should fail syntax check")
	}
	if err := validateEditedFileSyntax("/etc/app/config.yaml", "services:\n  web:\n    image: nginx:latest\n"); err != nil {
		t.Fatalf("valid yaml rejected: %v", err)
	}
	if err := validateEditedFileSyntax("/etc/app/config.yaml", "services:\n  web: [unclosed\n"); err == nil {
		t.Fatal("invalid yaml should fail syntax check")
	}

	orig := "line1\nline2\nold_val = 1\nline4\nline5\n"
	upd := "line1\nline2\nnew_val = 2\nline4\nline5\n"
	diff := buildUnifiedContextDiff("/opt/app/cfg.toml", orig, upd, "old_val = 1", "new_val = 2")
	if !strings.Contains(diff, "-old_val = 1") || !strings.Contains(diff, "+new_val = 2") {
		t.Fatalf("unexpected diff: %q", diff)
	}

	groups := summarizeMCPExecResults([]mcpExecResult{
		{ServerID: "1", Name: "hk-1", Status: "completed", Exit: 0, Output: "active\n"},
		{ServerID: "2", Name: "hk-2", Status: "completed", Exit: 0, Output: "active\r\n"},
		{ServerID: "3", Name: "us-1", Status: "completed", Exit: 3, Output: "inactive\n"},
	})
	if len(groups) != 2 || groups[0].Count != 2 || groups[1].Count != 1 {
		t.Fatalf("unexpected summary groups: %+v", groups)
	}
}

func TestMCPParallelTransferAndResume(t *testing.T) {
	app := testApp(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "artifact.bin")
	dst := filepath.Join(dir, "out", "artifact.bin")

	payload := make([]byte, 5*1024*1024+777)
	for i := range payload {
		payload[i] = byte((i*17 + 3) & 0xff)
	}
	if err := os.WriteFile(src, payload, 0644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	wantHash := hex.EncodeToString(sum[:])

	tid := "11111111-1111-4111-8111-111111111111"
	part := dst + ".mcp-" + tid + ".part"
	meta := part + ".sha256"
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		t.Fatal(err)
	}
	// Pre-populate first 2MB chunk as interrupted state to verify resume
	if err := os.WriteFile(part, payload[:mcpTransferChunk], 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(meta, []byte(formatTransferMeta(wantHash, mcpTransferChunk)), 0600); err != nil {
		t.Fatal(err)
	}

	state := &mcpTransferState{state: "running"}
	res := app.mcpTransfer(context.Background(), "master", src, "master", dst, "0755", tid, state)
	if res["ok"] != true || res["sha256"] != wantHash {
		t.Fatalf("transfer failed: %+v", res)
	}
	got, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("transferred bytes mismatch: err=%v len=%d", err, len(got))
	}
}

func TestMCPSoftWrapAutoAsyncAndMultiBlockEdit(t *testing.T) {
	// 1. Soft-wrap UTF-8 safety on ultra-long single lines
	longChinese := strings.Repeat("服务器管理面板测试", 150) // 1350 runes, 4050 bytes
	wrapped := softWrapLongLines(longChinese, 500)
	lines := strings.Split(wrapped, "\n")
	if len(lines) < 3 {
		t.Fatalf("expected long single line to soft-wrap into >=3 lines, got %d", len(lines))
	}
	if strings.ReplaceAll(wrapped, "\n", "") != longChinese {
		t.Fatal("softWrapLongLines corrupted UTF-8 content")
	}

	// 2. Smart auto-async detection
	if !shouldAutoAsyncCommand("go build -o master ./cmd/master", 0) {
		t.Fatal("expected go build to trigger auto-async")
	}
	if !shouldAutoAsyncCommand("apt-get update && apt-get install -y nginx", 0) {
		t.Fatal("expected apt-get to trigger auto-async")
	}
	if !shouldAutoAsyncCommand("echo ok", 45) {
		t.Fatal("expected timeout >20s to trigger auto-async")
	}
	if shouldAutoAsyncCommand("uname -a", 15) {
		t.Fatal("did not expect fast command uname -a to trigger auto-async")
	}

	// 3. Trailing-whitespace tolerant block replacement
	orig := "func hello() {\n\tfmt.Println(\"hi\")   \n\treturn\n}\n"
	updated, err := applySingleBlockEdit(orig, "func hello() {\n\tfmt.Println(\"hi\")\n\treturn\n}", "func hello() {\n\tfmt.Println(\"hello world\")\n\treturn\n}")
	if err != nil || !strings.Contains(updated, "hello world") {
		t.Fatalf("trailing-whitespace tolerant edit failed: err=%v updated=%q", err, updated)
	}

	// 4. UTF-8 boundary alignment for incremental check_job window
	sample := "前缀-中文日志内容-后缀"
	// Slice starting in the middle of the first Chinese rune (byte 4 instead of 3)
	clean, actualStart, nextOff := alignUTF8Window(sample[4:], 4, false)
	if actualStart != 6 || !strings.HasPrefix(clean, "-中文日志内容-后缀") || nextOff != int64(len(sample)) {
		t.Fatalf("unexpected alignUTF8Window result: clean=%q start=%d next=%d", clean, actualStart, nextOff)
	}
}

func TestMCPLegacySSEDualEndpointAndBatch(t *testing.T) {
	mcpLimitBucket = newBucket(1000, time.Minute)
	app := testApp(t)
	const token = "legacy-sse-token"
	app.DB.Create(&MCPLink{TokenHash: shareTokenHash(token), ExpiresAt: time.Now().Add(time.Hour)})
	router := app.Router()

	// Seed an active SSE stream session directly and verify POST /messages + JSON-RPC batch
	sessionID := app.mcpIssueSession(1)
	msgCh := make(chan []byte, 8)
	app.mcpSSEMu.Lock()
	app.mcpSSEStreams[sessionID] = msgCh
	app.mcpSSEMu.Unlock()

	batchBody := `[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","id":2,"method":"tools/list"}]`
	req := httptest.NewRequest("POST", "/api/v1/mcp/"+token+"/messages?sessionId="+sessionID, bytes.NewBufferString(batchBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != 202 {
		t.Fatalf("expected 202 Accepted from /messages, got %d body=%s", rec.Code, rec.Body)
	}
	select {
	case wire := <-msgCh:
		var batchResp []map[string]any
		if err := json.Unmarshal(wire, &batchResp); err != nil || len(batchResp) != 2 {
			t.Fatalf("expected 2 batch responses over SSE channel, got %s (err=%v)", string(wire), err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for SSE message push")
	}
}

func TestMCPDirectoryTransfer(t *testing.T) {
	app := testApp(t)
	dir := t.TempDir()
	srcDir := filepath.Join(dir, "srcproj")
	dstDir := filepath.Join(dir, "dstproj")
	if err := os.MkdirAll(filepath.Join(srcDir, "sub"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "sub", "hello.txt"), []byte("dir-sync-ok"), 0644); err != nil {
		t.Fatal(err)
	}
	state := &mcpTransferState{state: "running"}
	res := app.mcpTransfer(context.Background(), "master", srcDir, "master", dstDir, "", uuid.NewString(), state)
	if res["ok"] != true || res["directory"] != true {
		t.Fatalf("directory transfer failed: %+v", res)
	}
	got, err := os.ReadFile(filepath.Join(dstDir, "sub", "hello.txt"))
	if err != nil || string(got) != "dir-sync-ok" {
		t.Fatalf("transferred directory file mismatch: err=%v got=%q", err, string(got))
	}
}
