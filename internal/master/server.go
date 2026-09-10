package master

import (
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/example/server-panel/internal/modules"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// App Master application: db + hub + cfg assembly point.
// Extension: new modules only import + Register, main router untouched.
type App struct {
	Cfg Config
	DB  *gorm.DB
	Hub *Hub
}

func NewApp(cfg Config, db *gorm.DB) *App {
	return &App{Cfg: cfg, DB: db, Hub: NewHub()}
}

// Router assembles the gin engine.
func (a *App) Router() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery(), a.auditMiddleware())
	r.GET("/healthz", func(c *gin.Context) { c.String(200, "ok") })

	// One-key installers + agent binaries (self-hosted, no GitHub needed).
	r.GET("/install-agent.sh", a.serveInstallAgent)
	r.GET("/install-master.sh", a.serveInstallMaster)
	r.Static("/dl", "./downloads")

	api := r.Group("/api/v1")
	api.POST("/login", a.handleLogin)
	authed := api.Group("", a.requireJWT())
	authed.GET("/servers", a.handleListServers)
	authed.POST("/servers", a.handleCreateServer)
	authed.GET("/servers/:id", a.handleGetServer)
	authed.DELETE("/servers/:id", a.handleDeleteServer)
	authed.POST("/servers/:id/restart", a.handleRestartAgent)
	authed.GET("/servers/:id/metrics", a.handleQueryMetrics)
	authed.POST("/servers/:id/token-reset", a.handleResetToken)
	authed.GET("/audit-logs", a.handleListAudit)
	authed.GET("/backups", a.handleListBackups)
	authed.POST("/backups", a.handleCreateBackup)
	authed.POST("/servers/:id/exec", a.handleExecPost)
	authed.GET("/servers/:id/exec/:trace", a.handleExecGet)
	authed.POST("/servers/:id/logs", a.handleLogsPost)
	authed.GET("/backups/:id/download", a.handleDownloadBackup)
	authed.DELETE("/backups/:id", a.handleDeleteBackup)
	authed.POST("/backups/:id/restore", a.handleRestoreBackup)

	// Agent long-conn (token auth) and browser terminal WS.
	r.GET("/ws/agent", a.handleAgentWS)
	authed.GET("/ws/terminal/:serverID", a.handleBrowserTerminal)

	for _, m := range modules.All() {
		m.RegisterRoutes(authed)
	}

	// Single-binary deploy: serve built frontend when web/dist exists.
	if _, err := os.Stat("./web/dist/index.html"); err == nil {
		r.Static("/assets", "./web/dist/assets")
		r.NoRoute(func(c *gin.Context) {
			p := c.Request.URL.Path
			if strings.HasPrefix(p, "/api/") {
				c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
				return
			}
			if strings.HasPrefix(p, "/ws/") {
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			c.File("./web/dist/index.html")
		})
	}
	return r
}

// requireJWT Bearer auth for panel APIs (query token fallback for browser WS).
func (a *App) requireJWT() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.GetHeader("Authorization")
		if h == "" {
			h = "Bearer " + c.Query("token")
		}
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

// auditMiddleware logs all writes + terminal sessions.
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
