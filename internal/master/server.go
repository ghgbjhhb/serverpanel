package master

import (
	"net/http"
	"strings"
	"time"

	"github.com/example/server-panel/internal/modules"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// App Master 应用：db + hub + cfg 装配处。
// 扩展点：新模块只需 import（触发 init 注册）后自动挂路由。
type App struct {
	Cfg Config
	DB  *gorm.DB
	Hub *Hub
}

func NewApp(cfg Config, db *gorm.DB) *App {
	return &App{Cfg: cfg, DB: db, Hub: NewHub()}
}

// Router 组装 gin engine。
func (a *App) Router() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery(), a.auditMiddleware())
	r.GET("/healthz", func(c *gin.Context) { c.String(200, "ok") })

	api := r.Group("/api/v1")
	api.POST("/login", a.handleLogin)
	authed := api.Group("", a.requireJWT())
	authed.GET("/servers", a.handleListServers)
	authed.POST("/servers", a.handleCreateServer)
	authed.GET("/servers/:id", a.handleGetServer)
	authed.GET("/servers/:id/metrics", a.handleQueryMetrics)
	authed.POST("/servers/:id/token-reset", a.handleResetToken)
	authed.GET("/audit-logs", a.handleListAudit)
	authed.GET("/backups", a.handleListBackups)
	authed.POST("/backups", a.handleCreateBackup)

	// Agent 长连接（token 鉴权）与浏览器终端 WS。
	r.GET("/ws/agent", a.handleAgentWS)
	authed.GET("/ws/terminal/:serverID", a.handleBrowserTerminal)

	for _, m := range modules.All() {
		m.RegisterRoutes(authed)
	}
	return r
}

// requireJWT 后台 API 的 Bearer 鉴权。
func (a *App) requireJWT() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.GetHeader("Authorization")
		raw := strings.TrimPrefix(h, "Bearer ")
		if h == "" || raw == h {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "missing token"})
			return
		}
		cl, err := ParseJWT(a.Cfg.JWTSecret, raw)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "bad token"})
			return
		}
		c.Set("uid", cl.UID)
		c.Set("uname", cl.Name)
		c.Next()
	}
}

// auditMiddleware 记录所有写操作 + 终端会话起止，满足“所有操作有日志”。
func (a *App) auditMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if c.Request.Method == "GET" {
			return
		}
		uid, _ := c.Get("uid")
		var userID uint
		if u, ok := uid.(uint); ok {
			userID = u
		}
		status := "ok"
		if c.Writer.Status() >= 400 {
			status = "fail"
		}
		a.DB.Create(&AuditLog{
			UserID: userID, ServerID: c.Param("id"),
			Action: c.Request.Method + " " + c.FullPath(),
			Target: c.Request.URL.Path, IP: c.ClientIP(),
			Status: status, CreatedAt: time.Now(),
		})
	}
}
