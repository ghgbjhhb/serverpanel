package master

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// 浏览器 WS 一次性 ticket：浏览器 WebSocket API 塞不了 Authorization 头，
// 历史方案把长效 JWT 放 URL query（进浏览器历史/反代日志）。改为握手前凭 JWT
// 换一张 60 秒、单次、绑定机器+用途的 ticket，query 里只出现一次性值。
// Agent 长连接（/ws/agent）仍用 X-Agent-Token 头 + 长效凭证（服务密钥语义）。

const wsTicketTTL = 60 * time.Second

type wsTicket struct {
	UID          uint
	Uname        string
	TokenVersion uint
	ServerID     string
	Purpose      string
	Exp          time.Time
}

var wsTicketStore = struct {
	mu sync.Mutex
	m  map[string]wsTicket
}{m: map[string]wsTicket{}}

// issueWSTicket 签发：调用方须已鉴权（uid/uname/version 来自 JWT 中间件）。
func issueWSTicket(uid uint, uname string, ver uint, serverID, purpose string) (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	raw := hex.EncodeToString(b[:])
	wsTicketStore.mu.Lock()
	defer wsTicketStore.mu.Unlock()
	now := time.Now()
	for k, v := range wsTicketStore.m {
		if now.After(v.Exp) {
			delete(wsTicketStore.m, k)
		}
	}
	wsTicketStore.m[raw] = wsTicket{UID: uid, Uname: uname, TokenVersion: ver, ServerID: serverID, Purpose: purpose, Exp: now.Add(wsTicketTTL)}
	return raw, nil
}

// handleWSTicket 签发浏览器 WS 一次性 ticket（挂 authed 组：JWT + must_change 门同样生效）。
func (a *App) handleWSTicket(c *gin.Context) {
	var in struct {
		ServerID string `json:"server_id"`
		Purpose  string `json:"purpose"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.ServerID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "server_id and purpose required"})
		return
	}
	if in.Purpose != "terminal" && in.Purpose != "logs" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "purpose must be terminal or logs"})
		return
	}
	var s Server
	if err := a.DB.Where("id = ?", in.ServerID).First(&s).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "server not found"})
		return
	}
	uid, _ := c.Get("uid")
	uname, _ := c.Get("uname")
	ver, _ := c.Get("token_version")
	tk, err := issueWSTicket(uid.(uint), uname.(string), ver.(uint), in.ServerID, in.Purpose)
	if err != nil {
		c.JSON(500, gin.H{"error": "ticket generation failed"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"ticket": tk, "expires_in": int(wsTicketTTL / time.Second)})
}

// consumeWSTicket 消费：一次性，过期/错机器/错用途一律失败。
func consumeWSTicket(raw, serverID, purpose string) (wsTicket, bool) {
	if raw == "" {
		return wsTicket{}, false
	}
	wsTicketStore.mu.Lock()
	defer wsTicketStore.mu.Unlock()
	t, ok := wsTicketStore.m[raw]
	if !ok {
		return wsTicket{}, false
	}
	delete(wsTicketStore.m, raw)
	if time.Now().After(t.Exp) || t.ServerID != serverID || t.Purpose != purpose {
		return wsTicket{}, false
	}
	return t, true
}
