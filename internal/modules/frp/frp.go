// Package frp FRP 内网穿透模块：frps 配置下发 + frpc 一键命令 + 代理状态。
// 复用：fatedier/frp 本体 + 官方 Server Dashboard，不自研穿透协议。
package frp

import (
	"net/http"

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
	m.db.Create(&in)
	c.JSON(200, in)
}

func (m *Module) remove(c *gin.Context) {
	m.db.Delete(&Proxy{}, c.Param("id"))
	c.JSON(200, gin.H{"ok": true})
}

// installCmd 生成 frpc 一键运行命令（TOML 片段由 Master 拼好）。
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
