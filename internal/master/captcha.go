package master

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// 登录验证码：同一账号+IP 15 分钟内失败 ≥3 次后，后续登录必须附带有效验证码。
// 纯标准库 SVG（无新依赖）：4 位去混淆字符 + 旋转 + 干扰线点，防不住专业 OCR，
// 但配合 IP/账号限流足以挡批量脚本；答案内存存放、5 分钟过期、一次即焚。

const (
	captchaLen      = 4
	captchaTTL      = 5 * time.Minute
	captchaFailNeed = 3
	captchaFailWin  = 15 * time.Minute
)

var captchaChars = []rune("ABCDEFGHJKMNPQRSTUVWXYZ23456789")

type captchaEntry struct {
	answer string
	exp    time.Time
}

var captchaStore = struct {
	mu sync.Mutex
	m  map[string]captchaEntry
}{m: map[string]captchaEntry{}}

// loginFailStore 登录失败计数：key=归一化 IP+账号，成功即清零。
var loginFailStore = struct {
	mu sync.Mutex
	m  map[string][]time.Time
}{m: map[string][]time.Time{}}

func randInt(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		return 0
	}
	return int(v.Int64())
}

func newCaptchaID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return fmt.Sprintf("%x", b)
}

// drawCaptcha 生成 4 位答案 + SVG data URI。
func drawCaptcha() (id, answer, uri string) {
	var sb strings.Builder
	for i := 0; i < captchaLen; i++ {
		sb.WriteRune(captchaChars[randInt(len(captchaChars))])
	}
	answer = sb.String()
	var svg strings.Builder
	svg.WriteString(`<svg xmlns="http://www.w3.org/2000/svg" width="120" height="40">`)
	svg.WriteString(`<rect width="120" height="40" fill="#f0f2f5"/>`)
	for i := 0; i < 8; i++ {
		fmt.Fprintf(&svg, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="#b6c2d2" stroke-width="1"/>`,
			randInt(120), randInt(40), randInt(120), randInt(40))
	}
	for i := 0; i < 20; i++ {
		fmt.Fprintf(&svg, `<circle cx="%d" cy="%d" r="1" fill="#9fb0c3"/>`, randInt(120), randInt(40))
	}
	for i, ch := range answer {
		x := 12 + i*26 + randInt(6)
		y := 26 + randInt(8)
		rot := randInt(50) - 25
		size := 20 + randInt(6)
		fmt.Fprintf(&svg, `<text x="%d" y="%d" font-size="%d" font-family="monospace" font-weight="bold" fill="#1f3a5f" transform="rotate(%d %d %d)">%c</text>`,
			x, y, size, rot, x, y, ch)
	}
	svg.WriteString(`</svg>`)
	uri = "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg.String()))
	id = newCaptchaID()
	captchaStore.mu.Lock()
	defer captchaStore.mu.Unlock()
	now := time.Now()
	for k, v := range captchaStore.m {
		if now.After(v.exp) {
			delete(captchaStore.m, k)
		}
	}
	captchaStore.m[id] = captchaEntry{answer: answer, exp: now.Add(captchaTTL)}
	return id, answer, uri
}

// consumeCaptcha 校验并一次焚毁（大小写不敏感）。
func consumeCaptcha(id, code string) bool {
	if id == "" || code == "" {
		return false
	}
	captchaStore.mu.Lock()
	defer captchaStore.mu.Unlock()
	e, ok := captchaStore.m[id]
	if !ok {
		return false
	}
	delete(captchaStore.m, id)
	if time.Now().After(e.exp) {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(code), e.answer)
}

func loginFailKey(ip, user string) string {
	return normalizeLimitKey(ip) + "\x00" + normalizeLimitKey(user)
}

func recordLoginFail(ip, user string) {
	k := loginFailKey(ip, user)
	now := time.Now()
	loginFailStore.mu.Lock()
	defer loginFailStore.mu.Unlock()
	kept := []time.Time{}
	for _, t := range loginFailStore.m[k] {
		if now.Sub(t) < captchaFailWin {
			kept = append(kept, t)
		}
	}
	loginFailStore.m[k] = append(kept, now)
}

func loginFailCount(ip, user string) int {
	k := loginFailKey(ip, user)
	now := time.Now()
	loginFailStore.mu.Lock()
	defer loginFailStore.mu.Unlock()
	kept := []time.Time{}
	for _, t := range loginFailStore.m[k] {
		if now.Sub(t) < captchaFailWin {
			kept = append(kept, t)
		}
	}
	loginFailStore.m[k] = kept
	return len(kept)
}

func clearLoginFail(ip, user string) {
	loginFailStore.mu.Lock()
	defer loginFailStore.mu.Unlock()
	delete(loginFailStore.m, loginFailKey(ip, user))
}

// captchaIssueBucket 验证码接口自带限流（30 次/分/IP），防刷接口耗内存。
var captchaIssueBucket = newBucket(30, time.Minute)

func (a *App) handleCaptcha(c *gin.Context) {
	if !captchaIssueBucket.allow(c.ClientIP()) {
		c.JSON(http.StatusTooManyRequests, gin.H{"error": "too many requests"})
		return
	}
	id, _, uri := drawCaptcha()
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"id": id, "svg": uri})
}
