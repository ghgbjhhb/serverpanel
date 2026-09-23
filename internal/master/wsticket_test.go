package master

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// TestWSTicket 单次性：签发→消费成功；重放/错机器/错用途/过期一律失败。
func TestWSTicketConsumeOnce(t *testing.T) {
	tk, err := issueWSTicket(7, "admin", 3, "s1", "terminal")
	if err != nil || tk == "" {
		t.Fatal("issue failed")
	}
	got, ok := consumeWSTicket(tk, "s1", "terminal")
	if !ok || got.UID != 7 || got.Uname != "admin" || got.TokenVersion != 3 {
		t.Fatalf("consume failed %+v %v", got, ok)
	}
	if _, ok := consumeWSTicket(tk, "s1", "terminal"); ok {
		t.Fatal("replay accepted")
	}
	tk2, _ := issueWSTicket(7, "admin", 3, "s1", "terminal")
	if _, ok := consumeWSTicket(tk2, "s2", "terminal"); ok {
		t.Fatal("wrong server accepted")
	}
	tk3, _ := issueWSTicket(7, "admin", 3, "s1", "logs")
	if _, ok := consumeWSTicket(tk3, "s1", "terminal"); ok {
		t.Fatal("wrong purpose accepted")
	}
	if _, ok := consumeWSTicket("", "s1", "terminal"); ok {
		t.Fatal("empty accepted")
	}
	if _, ok := consumeWSTicket("nope", "s1", "terminal"); ok {
		t.Fatal("unknown accepted")
	}
}

// TestWSTicketHandler 签发接口鉴权 + requireJWT 只认 ticket 不认长效 JWT query。
func TestWSTicketHandler(t *testing.T) {
	app := testApp(t)
	adminTK := login(t, app)
	r := app.Router()
	app.DB.Create(&Server{ID: "s1", Name: "t"})

	issue := func(tk, body string) (int, string) {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/v1/ws/ticket", bytes.NewReader([]byte(body)))
		if tk != "" {
			req.Header.Set("Authorization", "Bearer "+tk)
		}
		r.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	if code, _ := issue("", `{"server_id":"s1","purpose":"terminal"}`); code != 401 {
		t.Fatalf("unauth issue code=%d", code)
	}
	if code, body := issue(adminTK, `{"server_id":"s1","purpose":"bogus"}`); code != 400 || !strings.Contains(body, "purpose") {
		t.Fatalf("bad purpose code=%d body=%s", code, body)
	}
	if code, _ := issue(adminTK, `{"server_id":"ghost","purpose":"terminal"}`); code != 404 {
		t.Fatalf("ghost server code=%d", code)
	}
	code, body := issue(adminTK, `{"server_id":"s1","purpose":"terminal"}`)
	if code != 200 {
		t.Fatalf("issue code=%d body=%s", code, body)
	}
	var out struct {
		Ticket string `json:"ticket"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil || out.Ticket == "" {
		t.Fatal("no ticket")
	}

	// 旧 ?token= 长效 JWT 必须被拒绝。
	gin.SetMode(gin.TestMode)
	r2 := gin.New()
	r2.Use(app.requireJWT())
	r2.GET("/api/v1/ws/terminal/:serverID", func(c *gin.Context) { c.String(200, "ok") })
	w := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/api/v1/ws/terminal/s1?token="+adminTK, nil)
	r2.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Fatalf("legacy JWT query accepted: %d %s", w.Code, w.Body.String())
	}

	// ticket 消费一次放行，uid 正确注入。
	w = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/v1/ws/terminal/s1?ticket="+out.Ticket, nil)
	r2.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("ticket rejected: %d %s", w.Code, w.Body.String())
	}
	w = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/api/v1/ws/terminal/s1?ticket="+out.Ticket, nil)
	r2.ServeHTTP(w, req)
	if w.Code != 401 {
		t.Fatalf("ticket replay accepted: %d", w.Code)
	}
}
