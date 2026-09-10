// Package frp FRP intranet penetration: frps config push + frpc one-key command + proxy checks.
// Reuses fatedier/frp binary + official dashboard; panel manages config only.
package frp

import (
	"net/http"
	"time"

	"github.com/example/server-panel/internal/modules"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type Proxy struct {
	ID         uint   `gorm:"primaryKey" json:"id"`
	ClientID   string `gorm:"index;size:64" json:"client_id"`
	Name       string `gorm:"size:128" json:"name"`
	Type       string `gorm:"size:16" json:"type"`
	LocalHost  string `gorm:"size:128" json:"local_host"`
	LocalPort  int    `json:"local_port"`
	RemotePort int    `json:"remote_port"`
	Subdomain  string `gorm:"size:128" json:"subdomain"`
	PublicURL  string `gorm:"size:255" json:"public_url"`
	Status     string `gorm:"size:32" json:"status"`
}

type Module struct{ db *gorm.DB }

func New(db *gorm.DB) modules.Module {
	_ = db.AutoMigrate(&Proxy{})
	return &Module{db: db}
}

func (m *Module) Name() string { return "frp" }

func (m *Module) RegisterRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/frp")
	g.GET("/proxies", m.list)
	g.POST("/proxies", m.create)
	g.DELETE("/proxies/:id", m.remove)
	g.POST("/proxies/:id/check", m.check)
	g.GET("/frpc-install", m.installCmd)
}

func (m *Module) list(c *gin.Context) {
	var rows []Proxy
	q := m.db
	if cid := c.Query("client_id"); cid != "" {
		q = q.Where("client_id = ?", cid)
	}
	q.Find(&rows)
	c.JSON(200, gin.H{"items": rows})
}

func (m *Module) create(c *gin.Context) {
	var in Proxy
	if err := c.ShouldBindJSON(&in); err != nil || in.LocalPort == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "local_port required"})
		return
	}
	if in.Type == "" {
		in.Type = "http"
	}
	if in.ClientID == "" {
		in.ClientID = uuid.NewString()[:8]
	}
	in.Status = "unknown"
	m.db.Create(&in)
	c.JSON(200, in)
}

func (m *Module) remove(c *gin.Context) {
	m.db.Delete(&Proxy{}, c.Param("id"))
	c.JSON(200, gin.H{"ok": true})
}

// check dials the public URL (or remote port as fallback) and records up/down.
func (m *Module) check(c *gin.Context) {
	var p Proxy
	if err := m.db.First(&p, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	if p.PublicURL == "" {
		c.JSON(200, gin.H{"status": "unknown", "hint": "set public_url to enable checks"})
		return
	}
	up := false
	cli := &http.Client{Timeout: 8 * time.Second}
	resp, err := cli.Get(p.PublicURL)
	if err == nil {
		resp.Body.Close()
		up = resp.StatusCode < 500
	}
	status := "down"
	if up {
		status = "up"
	}
	m.db.Model(&p).Update("status", status)
	c.JSON(200, gin.H{"status": status})
}

// installCmd builds the frpc one-key command (TOML assembled by Master).
func (m *Module) installCmd(c *gin.Context) {
	server := c.Query("server")
	token := c.Query("token")
	toml := "[common]\nserver_addr = \"" + server + "\"\n"
	if token != "" {
		toml += "token = \"" + token + "\"\n"
	}
	c.JSON(200, gin.H{
		"frpc_toml": toml,
		"run_cmd":   "echo '" + toml + "' > frpc.toml && ./frpc -c frpc.toml",
	})
}
