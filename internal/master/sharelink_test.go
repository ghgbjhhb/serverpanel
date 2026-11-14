package master

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// 建链接→探测→列表→撤销全链路 + 统一 404（错 token/过期/撤销/用完不区分）。
func TestShareLinkLifecycle(t *testing.T) {
	shareLimitBucket = newBucket(1000, time.Minute)
	app := testApp(t)
	adminTK := login(t, app)
	r := app.Router()
	app.DB.Create(&Server{ID: "s1", Name: "web-1"})

	call := func(method, path, tk, body string) (int, string) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
		if tk != "" {
			req.Header.Set("Authorization", "Bearer "+tk)
		}
		r.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}

	// 未登录建链接 → 401。
	if code, _ := call("POST", "/api/v1/servers/s1/share-links", "", `{"ttl_seconds":900}`); code != 401 {
		t.Fatalf("unauth create code=%d", code)
	}
	// TTL 越界 → 400。
	if code, _ := call("POST", "/api/v1/servers/s1/share-links", adminTK, `{"ttl_seconds":999999}`); code != 400 {
		t.Fatalf("bad ttl code=%d", code)
	}
	// 不存在的机器 → 404。
	if code, _ := call("POST", "/api/v1/servers/ghost/share-links", adminTK, `{"ttl_seconds":900}`); code != 404 {
		t.Fatalf("ghost server code=%d", code)
	}

	// 正常创建：明文 URL 只出现在这一次响应里。
	code, body := call("POST", "/api/v1/servers/s1/share-links", adminTK, `{"label":"给AI排障","ttl_seconds":900,"max_uses":2}`)
	if code != 201 {
		t.Fatalf("create code=%d body=%s", code, body)
	}
	var created struct {
		ExecURL   string    `json:"exec_url"`
		InfoURL   string    `json:"info_url"`
		ExpiresAt time.Time `json:"expires_at"`
		MaxUses   int       `json:"max_uses"`
	}
	if err := json.Unmarshal([]byte(body), &created); err != nil || created.ExecURL == "" || created.InfoURL == "" {
		t.Fatalf("bad create body: %s", body)
	}
	raw := created.ExecURL[strings.LastIndex(created.ExecURL, "/s/")+3:]
	raw = raw[:strings.Index(raw, "/exec")]
	if len(raw) != 64 {
		t.Fatalf("token entropy too small: len=%d", len(raw))
	}
	if d := time.Until(created.ExpiresAt); d < 14*time.Minute || d > 16*time.Minute {
		t.Fatalf("ttl skew: %s", d)
	}

	// 库里只存 hash，明文不在库里。
	var stored ShareLink
	if err := app.DB.Where("server_id = ?", "s1").First(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.TokenHash != shareTokenHash(raw) || strings.Contains(stored.TokenHash, raw) {
		t.Fatal("token not hashed at rest")
	}

	// 列表不泄露 token（明文/hash 都不出）。
	if code, body := call("GET", "/api/v1/servers/s1/share-links", adminTK, ""); code != 200 ||
		strings.Contains(body, raw) || strings.Contains(body, stored.TokenHash) {
		t.Fatalf("list leaks token: code=%d body=%s", code, body)
	}

	// 探测有效 → 200。
	if code, body := call("GET", "/api/v1/s/"+raw, "", ""); code != 200 || !strings.Contains(body, "web-1") {
		t.Fatalf("info code=%d body=%s", code, body)
	}
	// 错 token → 404 同一文案。
	if code, body := call("GET", "/api/v1/s/"+strings.Repeat("0", 64), "", ""); code != 404 || !strings.Contains(body, "not found") {
		t.Fatalf("bad token code=%d body=%s", code, body)
	}

	// 撤销后探测 → 404（与错 token 同文案）。
	if code, _ := call("DELETE", "/api/v1/servers/s1/share-links/1", adminTK, ""); code != 200 {
		t.Fatalf("revoke code=%d", code)
	}
	if code, body := call("GET", "/api/v1/s/"+raw, "", ""); code != 404 || !strings.Contains(body, "not found") {
		t.Fatalf("revoked info code=%d body=%s", code, body)
	}
	// 二次撤销 → 404。
	if code, _ := call("DELETE", "/api/v1/servers/s1/share-links/1", adminTK, ""); code != 404 {
		t.Fatalf("re-revoke code=%d", code)
	}
}

// 过期链接探测 → 404；次数用尽 → 404；用完前最后一次 SSE（无 Agent）在 done 帧报 offline。
func TestShareLinkExpiryAndUses(t *testing.T) {
	shareLimitBucket = newBucket(1000, time.Minute)
	app := testApp(t)
	adminTK := login(t, app)
	r := app.Router()
	app.DB.Create(&Server{ID: "s1", Name: "web-1", AgentVersion: "0.6.0"})

	post := func(path, tk, body string) (int, string) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", path, bytes.NewReader([]byte(body)))
		if tk != "" {
			req.Header.Set("Authorization", "Bearer "+tk)
		}
		r.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	get := func(path string) (int, string) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w.Code, w.Body.String()
	}
	mkToken := func(ttl, maxUses int) string {
		code, body := post("/api/v1/servers/s1/share-links", adminTK,
			`{"ttl_seconds":`+itoa(ttl)+`,"max_uses":`+itoa(maxUses)+`}`)
		if code != 201 {
			t.Fatalf("create code=%d body=%s", code, body)
		}
		var out struct {
			ExecURL string `json:"exec_url"`
		}
		_ = json.Unmarshal([]byte(body), &out)
		u := out.ExecURL[strings.LastIndex(out.ExecURL, "/s/")+3:]
		return u[:strings.Index(u, "/exec")]
	}

	// 过期：直接把库行改成过去。
	expired := mkToken(900, 0)
	past := time.Now().Add(-time.Minute)
	app.DB.Model(&ShareLink{}).Where("token_hash = ?", shareTokenHash(expired)).Update("expires_at", &past)
	if code, body := get("/api/v1/s/" + expired); code != 404 || !strings.Contains(body, "not found") {
		t.Fatalf("expired info code=%d body=%s", code, body)
	}

	// max_uses=1：第一次 exec（无 Agent → SSE done 报 offline，但次数已扣）。
	once := mkToken(900, 1)
	code, body := post("/api/v1/s/"+once+"/exec", "", `{"command":"echo hi"}`)
	if code != 200 || !strings.Contains(body, "agent offline") {
		t.Fatalf("exec code=%d body=%s", code, body)
	}
	var l ShareLink
	app.DB.Where("token_hash = ?", shareTokenHash(once)).First(&l)
	if l.UsedCount != 1 {
		t.Fatalf("used_count=%d", l.UsedCount)
	}
	// 第二次 → 404（用完与错 token 同文案）。
	if code, body := post("/api/v1/s/"+once+"/exec", "", `{"command":"echo hi"}`); code != 404 {
		t.Fatalf("exhausted exec code=%d body=%s", code, body)
	}
	if code, _ := get("/api/v1/s/" + once); code != 404 {
		t.Fatalf("exhausted info code=%d", code)
	}

	// 空命令 → 400（不扣次数、不执行）。
	inf := mkToken(900, 0)
	if code, body := post("/api/v1/s/"+inf+"/exec", "", `{"command":""}`); code != 400 || !strings.Contains(body, "missing field: command") {
		t.Fatalf("empty command code=%d body=%s", code, body)
	}
	// 非法 JSON → 400 细分。
	if code, body := post("/api/v1/s/"+inf+"/exec", "", `{"command":`); code != 400 || !strings.Contains(body, "invalid json") {
		t.Fatalf("bad json code=%d body=%s", code, body)
	}
	// 超长命令 → 400。
	if code, _ := post("/api/v1/s/"+inf+"/exec", "", `{"command":"`+strings.Repeat("x", 524289)+`"}`); code != 400 {
		t.Fatalf("long command code=%d", code)
	}
	// 超时越界 → 400（4 与 61 都不行，5 与 60 行但无 Agent，走 SSE offline）。
	for _, bad := range []int{4, 601, -3} {
		b, _ := json.Marshal(map[string]any{"command": "echo hi", "timeout_seconds": bad})
		if code, body := post("/api/v1/s/"+inf+"/exec", "", string(b)); code != 400 || !strings.Contains(body, "timeout_seconds") {
			t.Fatalf("timeout %d code=%d body=%s", bad, code, body)
		}
	}
	for _, ok := range []int{5, 60} {
		b, _ := json.Marshal(map[string]any{"command": "echo hi", "timeout_seconds": ok})
		if code, body := post("/api/v1/s/"+inf+"/exec", "", string(b)); code != 200 || !strings.Contains(body, "agent offline") {
			t.Fatalf("timeout %d code=%d body=%s", ok, code, body)
		}
	}
}

// 审计掩码：exec 调用后库里不得出现 token 明文；Target 固定掩码；命令原文不入库。
func TestShareExecAuditMasked(t *testing.T) {
	shareLimitBucket = newBucket(1000, time.Minute)
	app := testApp(t)
	adminTK := login(t, app)
	r := app.Router()
	app.DB.Create(&Server{ID: "s1", Name: "web-1", AgentVersion: "0.6.0"})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/servers/s1/share-links", bytes.NewReader([]byte(`{"ttl_seconds":900}`)))
	req.Header.Set("Authorization", "Bearer "+adminTK)
	r.ServeHTTP(w, req)
	var out struct {
		ExecURL string `json:"exec_url"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	u := out.ExecURL[strings.LastIndex(out.ExecURL, "/s/")+3:]
	raw := u[:strings.Index(u, "/exec")]

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/s/"+raw+"/exec", bytes.NewReader([]byte(`{"command":"uname -a"}`))))
	if w.Code != 200 {
		t.Fatalf("exec code=%d", w.Code)
	}
	var logs []AuditLog
	app.DB.Find(&logs)
	if len(logs) == 0 {
		t.Fatal("no audit rows")
	}
	for _, al := range logs {
		blob, _ := json.Marshal(al)
		if strings.Contains(string(blob), raw) {
			t.Fatalf("raw token leaked in audit: %+v", al)
		}
		if strings.Contains(string(blob), "uname -a") {
			t.Fatalf("command text in audit: %+v", al)
		}
	}
	found := false
	for _, al := range logs {
		if al.Action == "POST /s/:token/exec" && al.Target == "/api/v1/s/****/exec" {
			found = true
		}
	}
	if !found {
		t.Fatalf("masked share audit missing: %+v", logs)
	}
}

// 旧 Agent（<0.6.0）不懂 exec_stream：502 明示升级，不扣次数、不审计、不干等 SSE。
func TestShareOldAgentRejected(t *testing.T) {
	shareLimitBucket = newBucket(1000, time.Minute)
	app := testApp(t)
	adminTK := login(t, app)
	r := app.Router()
	app.DB.Create(&Server{ID: "s1", Name: "web-1", AgentVersion: "0.5.0"})

	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v1/servers/s1/share-links", bytes.NewReader([]byte(`{"ttl_seconds":900}`)))
	req.Header.Set("Authorization", "Bearer "+adminTK)
	r.ServeHTTP(w, req)
	if w.Code != 201 {
		t.Fatalf("create code=%d", w.Code)
	}
	var out struct {
		ExecURL string `json:"exec_url"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	u := out.ExecURL[strings.LastIndex(out.ExecURL, "/s/")+3:]
	raw := u[:strings.Index(u, "/exec")]

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/s/"+raw+"/exec", bytes.NewReader([]byte(`{"command":"uname -a"}`))))
	if w.Code != 502 || !strings.Contains(w.Body.String(), "agent too old") {
		t.Fatalf("old agent code=%d body=%s", w.Code, w.Body.String())
	}
	var l ShareLink
	app.DB.Where("token_hash = ?", shareTokenHash(raw)).First(&l)
	if l.UsedCount != 0 {
		t.Fatalf("rejected call consumed a use: %d", l.UsedCount)
	}
	var n int64
	app.DB.Model(&AuditLog{}).Where("action = ?", "POST /s/:token/exec").Count(&n)
	if n != 0 {
		t.Fatal("rejected call audited as exec")
	}
}

// 公开端口独立限流：调小桶后爆请求 → 429。
func TestShareRateLimit(t *testing.T) {
	shareLimitBucket = newBucket(2, time.Minute)
	defer func() { shareLimitBucket = newBucket(30, time.Minute) }()
	app := testApp(t)
	r := app.Router()
	for i := 0; i < 2; i++ {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/s/"+strings.Repeat("a", 64), nil))
		if w.Code != 404 {
			t.Fatalf("warmup %d code=%d", i, w.Code)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/s/"+strings.Repeat("a", 64), nil))
	if w.Code != 429 {
		t.Fatalf("limit code=%d body=%s", w.Code, w.Body.String())
	}
}
