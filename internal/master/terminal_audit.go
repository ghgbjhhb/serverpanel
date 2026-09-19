package master

import (
	"time"

	"github.com/gin-gonic/gin"
)

// logTerminal records terminal session open/close (spec 7.3).
func (a *App) logTerminal(c *gin.Context, serverID, session, action string) {
	var uid uint
	var uname string
	if v, ok := c.Get("uid"); ok {
		if u, ok := v.(uint); ok {
			uid = u
		}
	}
	if v, ok := c.Get("uname"); ok {
		if n, ok := v.(string); ok {
			uname = n
		}
	}
	a.DB.Create(&AuditLog{
		UserID: uid, ServerID: serverID, Action: action,
		Target: "session " + session + " by " + uname, IP: c.ClientIP(),
		Status: "ok", CreatedAt: time.Now(),
	})
}
