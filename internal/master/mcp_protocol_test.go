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
	if len(tools) != 15 {
		t.Fatalf("expected 15 tools, got %d", len(tools))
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
	}
	for _, roName := range []string{"list_servers", "check_servers", "check_job", "get_project_overview", "list_dir", "read_file_lines", "search_code", "inspect_service"} {
		if !seenReadOnly[roName] {
			t.Fatalf("expected %s to have readOnlyHint=true", roName)
		}
	}
	if seenReadOnly["execute_command"] || seenReadOnly["write_file"] {
		t.Fatal("mutating tools must not set readOnlyHint=true")
	}

	large := gin.H{"output": strings.Repeat("A", 40<<10)}
	modernRes := mcpToolResult(large, true)
	content := modernRes["content"].([]gin.H)
	if len(content[0]["text"].(string)) > 256 {
		t.Fatalf("expected compact summary in content[0].text for large modern response, got len=%d", len(content[0]["text"].(string)))
	}
	legacyRes := mcpToolResult(large, false)
	legacyContent := legacyRes["content"].([]gin.H)
	if len(legacyContent[0]["text"].(string)) < 40<<10 {
		t.Fatalf("expected full text for legacy client, got len=%d", len(legacyContent[0]["text"].(string)))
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
