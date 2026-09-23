package master

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestCaptchaConsumeOnce 答案一次即焚：正确一次通过，重放/错码/未知 ID 拒绝。
func TestCaptchaConsumeOnce(t *testing.T) {
	id, answer, uri := drawCaptcha()
	if id == "" || answer == "" || !strings.HasPrefix(uri, "data:image/svg+xml;base64,") {
		t.Fatal("bad captcha")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(uri, "data:image/svg+xml;base64,"))
	if err != nil || !strings.Contains(string(raw), "<svg") {
		t.Fatal("svg broken")
	}
	for _, ch := range answer {
		if !strings.Contains(string(raw), string(ch)) {
			t.Fatalf("char %c missing in svg", ch)
		}
	}
	if !consumeCaptcha(id, strings.ToLower(answer)) {
		t.Fatal("valid rejected")
	}
	if consumeCaptcha(id, answer) {
		t.Fatal("replay accepted")
	}
	id2, answer2, _ := drawCaptcha()
	if consumeCaptcha(id2, answer2+"X") {
		t.Fatal("wrong accepted")
	}
	if consumeCaptcha("no-such-id", "ABCD") {
		t.Fatal("unknown accepted")
	}
}

// TestLoginCaptchaGate 3 次失败后必须带验证码；成功即清零。
func TestLoginCaptchaGate(t *testing.T) {
	app := testApp(t)
	r := app.Router()
	// 全局失败计数器跨用例共享：结束清零，不污染其他登录测试。
	defer clearLoginFail("192.0.2.1", "admin")
	tryLogin := func(user, pw, cid, code string) (int, string) {
		body, _ := json.Marshal(map[string]string{"username": user, "password": pw, "captcha_id": cid, "captcha": code})
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/v1/login", bytes.NewReader(body))
		r.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	newCaptcha := func() (string, string) {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/captcha", nil))
		if w.Code != 200 {
			t.Fatalf("captcha issue %d", w.Code)
		}
		var out struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		// 答案从内存 store 直接取（单测白盒；真实答案只在 SVG 里）。
		captchaStore.mu.Lock()
		defer captchaStore.mu.Unlock()
		return out.ID, captchaStore.m[out.ID].answer
	}
	for i := 0; i < 3; i++ {
		if code, _ := tryLogin("admin", "wrong", "", ""); code != 401 {
			t.Fatalf("fail %d code=%d", i, code)
		}
	}
	// 第 4 次：无验证码直接 429。
	if code, body := tryLogin("admin", "wrong", "", ""); code != 429 || !strings.Contains(body, "captcha_required") {
		t.Fatalf("gate missing: %d %s", code, body)
	}
	// 带错验证码仍 429。
	cid, _ := newCaptcha()
	if code, _ := tryLogin("admin", "wrong", cid, "ZZZZ"); code != 429 {
		t.Fatalf("bad captcha code=%d", code)
	}
	// 带对验证码+错密码 → 401（计数器仍在）。
	cid, ans := newCaptcha()
	if code, _ := tryLogin("admin", "wrong", cid, ans); code != 401 {
		t.Fatalf("authed captcha wrong pw code=%d", code)
	}
	// 带对验证码+对密码 → 200，且计数清零。
	cid, ans = newCaptcha()
	if code, _ := tryLogin("admin", "admin123", cid, ans); code != 200 {
		t.Fatalf("login with captcha code=%d", code)
	}
	// 清零后：单次错密码回到 401（不再要验证码）。
	if code, _ := tryLogin("admin", "wrong", "", ""); code != 401 {
		t.Fatalf("counter not cleared: %d", code)
	}
}

// TestSlidingRefresh 过半衰期请求顺手换新 token；新 token 无缝可用。
func TestSlidingRefresh(t *testing.T) {
	app := testApp(t)
	r := app.Router()
	hash, _ := HashPassword("admin123")
	app.DB.Create(&User{Username: "short", PasswordHash: hash, Status: "active"})
	tk, err := SignJWT("test-secret", 2, "short", 4*time.Second, 0)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2200 * time.Millisecond)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/me", nil)
	req.Header.Set("Authorization", "Bearer "+tk)
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("me code=%d %s", w.Code, w.Body.String())
	}
	fresh := w.Header().Get("X-Refresh-Token")
	if fresh == "" || fresh == tk {
		t.Fatal("no refresh header")
	}
	// 新 token 可用。
	w = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/v1/me", nil)
	req.Header.Set("Authorization", "Bearer "+fresh)
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("fresh token rejected: %d", w.Code)
	}
}
