package master

import (
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// handleLogin 用户名口令登录，返回 JWT。
func (a *App) handleLogin(c *gin.Context) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	var u User
	if err := a.DB.Where("username = ?", in.Username).First(&u).Error; err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid credentials"})
		return
	}
	if u.Status != "active" || !CheckPassword(u.PasswordHash, in.Password) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid credentials"})
		return
	}
	now := time.Now()
	u.LastLogin = &now
	a.DB.Save(&u)
	tk, _ := SignJWT(a.Cfg.JWTSecret, u.ID, u.Username, a.Cfg.TokenTTL)
	c.JSON(200, gin.H{"token": tk})
}

// handleCreateServer 添加服务器：生成 ServerID + 一次性注册 token + 一键命令。
func (a *App) handleCreateServer(c *gin.Context) {
	var in struct {
		Name string `json:"name"`
	}
	_ = c.ShouldBindJSON(&in)
	id := uuid.NewString()
	raw, hash, err := NewInstallToken()
	if err != nil {
		c.JSON(500, gin.H{"error": "token fail"})
		return
	}
	srv := Server{ID: id, Name: in.Name, Status: "offline"}
	if err := a.DB.Create(&srv).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	a.DB.Create(&AgentToken{ServerID: id, TokenHash: hash, CreatedAt: time.Now()})
	c.JSON(200, gin.H{
		"server":      srv,
		"token":       raw,
		"install_cmd": "curl -fsSL " + publicBase(c) + "/install-agent.sh | bash -s -- --token " + raw + " --server-id " + id + " --master " + publicBase(c),
	})
}

func publicBase(c *gin.Context) string {
	scheme := "https"
	if c.Request.TLS == nil && c.GetHeader("X-Forwarded-Proto") == "" {
		scheme = "http"
	}
	if p := c.GetHeader("X-Forwarded-Proto"); p != "" {
		scheme = p
	}
	return scheme + "://" + c.Request.Host
}

// handleListServers 服务器卡片列表。
func (a *App) handleListServers(c *gin.Context) {
	var list []Server
	a.DB.Order("created_at desc").Find(&list)
	c.JSON(200, gin.H{"items": list})
}

// handleGetServer 服务器详情。
func (a *App) handleGetServer(c *gin.Context) {
	var s Server
	if err := a.DB.Where("id = ?", c.Param("id")).First(&s).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	c.JSON(200, s)
}

// handleQueryMetrics 历史指标（range=1h/6h/24h/7d）。
func (a *App) handleQueryMetrics(c *gin.Context) {
	since := time.Now().Add(-1 * time.Hour)
	switch c.Query("range") {
	case "6h":
		since = time.Now().Add(-6 * time.Hour)
	case "24h":
		since = time.Now().Add(-24 * time.Hour)
	case "7d":
		since = time.Now().Add(-7 * 24 * time.Hour)
	}
	var rows []ServerMetric
	a.DB.Where("server_id = ? AND created_at >= ?", c.Param("id"), since).
		Order("created_at asc").Limit(2000).Find(&rows)
	c.JSON(200, gin.H{"items": rows})
}

// handleResetToken Token 重置：旧 token 立即失效。
func (a *App) handleResetToken(c *gin.Context) {
	now := time.Now()
	a.DB.Model(&AgentToken{}).Where("server_id = ? AND revoked_at IS NULL", c.Param("id")).Update("revoked_at", now)
	raw, hash, _ := NewInstallToken()
	a.DB.Create(&AgentToken{ServerID: c.Param("id"), TokenHash: hash, CreatedAt: now})
	c.JSON(200, gin.H{"token": raw})
}

// handleListAudit 审计日志。
func (a *App) handleListAudit(c *gin.Context) {
	var rows []AuditLog
	a.DB.Order("id desc").Limit(200).Find(&rows)
	c.JSON(200, gin.H{"items": rows})
}

// handleListBackups / handleCreateBackup 数据备份记录（一期记账 + 触发 Agent 快照命令）。
func (a *App) handleListBackups(c *gin.Context) {
	var rows []Backup
	a.DB.Order("id desc").Find(&rows)
	c.JSON(200, gin.H{"items": rows})
}

func (a *App) handleCreateBackup(c *gin.Context) {
	b := Backup{Filename: "backup-" + time.Now().Format("20060102-150405") + ".tar.gz", Version: "v1", CreatedAt: time.Now()}
	a.DB.Create(&b)
	c.JSON(200, b)
}
