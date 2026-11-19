package master

import (
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// RegisterTokenRoutes attaches Agent credential management to the JWT-protected group.
// Existing /servers/:id/token-reset delegates to the same explicit rotation flow.
func (a *App) RegisterTokenRoutes(authed *gin.RouterGroup) {
	authed.GET("/servers/:id/tokens", a.handleListTokens)
	authed.POST("/servers/:id/tokens/:tokenID/revoke", a.handleRevokeToken)
	authed.POST("/servers/:id/tokens/rotate", a.handleRotateToken)
}

func (a *App) tokenServer(c *gin.Context) (*Server, bool) {
	var s Server
	if err := a.DB.First(&s, "id = ?", c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "server not found"})
		return nil, false
	}
	return &s, true
}

func (a *App) handleListTokens(c *gin.Context) {
	s, ok := a.tokenServer(c)
	if !ok {
		return
	}
	rows := []AgentToken{}
	// Explicit projection: never load a credential hash for list responses.
	if err := a.DB.Select("id", "server_id", "created_at", "expires_at", "revoked_at").Where("server_id = ?", s.ID).Order("id desc").Find(&rows).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"items": rows})
}

func tokenConfirmed(c *gin.Context) bool {
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || !in.Confirm {
		c.JSON(400, gin.H{"error": "explicit confirmation required", "code": "confirmation_required"})
		return false
	}
	return true
}

func (a *App) handleRevokeToken(c *gin.Context) {
	if !tokenConfirmed(c) {
		return
	}
	s, ok := a.tokenServer(c)
	if !ok {
		return
	}
	id, err := strconv.ParseUint(c.Param("tokenID"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(400, gin.H{"error": "invalid token id"})
		return
	}
	var t AgentToken
	if err := a.DB.First(&t, "id = ? AND server_id = ?", id, s.ID).Error; err != nil {
		c.JSON(404, gin.H{"error": "token not found"})
		return
	}
	result := a.DB.Model(&AgentToken{}).Where("id = ? AND server_id = ? AND revoked_at IS NULL", t.ID, s.ID).Update("revoked_at", time.Now())
	if result.Error != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	// Hub does not track the credential ID. Conservatively close the node's current
	// connection, including when explicitly revoking an already-rotated credential.
	// Detach alone would leave a live socket; Close is required as well.
	if a.Hub != nil {
		if ac, ok := a.Hub.Get(s.ID); ok {
			a.Hub.Detach(s.ID, ac.Conn)
			if ac.Conn != nil {
				_ = ac.Conn.Close()
			}
		}
	}
	c.JSON(200, gin.H{"ok": true, "disconnected": true, "note": "node connection closed; other valid credentials may reconnect"})
}

func shellQuote(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }

func (a *App) handleRotateToken(c *gin.Context) {
	s, ok := a.tokenServer(c)
	if !ok {
		return
	}
	if !tokenConfirmed(c) {
		return
	}
	raw, hash, err := NewInstallToken()
	if err != nil {
		c.JSON(500, gin.H{"error": "token generation failed"})
		return
	}
	now := time.Now()
	exp := now.Add(365 * 24 * time.Hour)
	fresh := AgentToken{ServerID: s.ID, TokenHash: hash, ExpiresAt: &exp, CreatedAt: now}
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&AgentToken{}).Where("server_id = ? AND revoked_at IS NULL", s.ID).Update("revoked_at", now).Error; err != nil {
			return err
		}
		return tx.Create(&fresh).Error
	})
	if err != nil {
		c.JSON(500, gin.H{"error": "rotation failed; no credentials changed"})
		return
	}
	// Do NOT close the online node: it must remain reachable during redeployment.
	// Revoked credentials fail subsequent handshakes; no automatic distribution.
	base := strings.TrimRight(publicBase(c), "/")
	cmd := "curl -fsSL " + shellQuote(base+"/install-agent.sh") + " | bash -s -- --token " + shellQuote(raw) + " --server-id " + shellQuote(s.ID) + " --master " + shellQuote(base)
	c.Header("Cache-Control", "no-store")
	c.JSON(200, gin.H{"ok": true, "id": fresh.ID, "token": raw, "install_cmd": cmd, "install_cmd_windows": windowsInstallCommand(base, raw, s.ID), "expires_at": exp, "redeploy_required": true, "connection_preserved": true, "note": "old credentials revoked; current connection preserved only until disconnect. Redeploy with this command before restarting the agent; normal upgrade does not distribute the new token."})
}
