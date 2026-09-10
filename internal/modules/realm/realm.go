// Package realm Realm 端口转发模块：DB 为准 + 下发 Agent 渲染配置。
// 复用：realm 本体（zhboner/realm）不重复造轮子，只做 TOML 生成、
// 配置校验、失败自动回滚（保留上一份有效配置）。
package realm

import (
	"net/http"

	"github.com/example/server-panel/internal/modules"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type Rule struct {
	ID         uint   `gorm:"primaryKey" json:"id"`
	ServerID   string `gorm:"index;size:36" json:"server_id"`
	Name       string `gorm:"size:128" json:"name"`
	Protocol   string `gorm:"size:16" json:"protocol"`
	ListenAddr string `gorm:"size:128" json:"listen_addr"`
	RemoteAddr string `gorm:"size:128" json:"remote_addr"`
	Enabled    bool   `json:"enabled"`
	Status     string `gorm:"size:32" json:"status"`
}

type Module struct{ db *gorm.DB }

func New(db *gorm.DB) modules.Module {
	_ = db.AutoMigrate(&Rule{})
	return &Module{db: db}
}

func (m *Module) Name() string { return "realm" }

func (m *Module) RegisterRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/servers/:id/realm")
	g.GET("/rules", m.list)
	g.POST("/rules", m.create)
	g.PUT("/rules/:ruleID", m.update)
	g.DELETE("/rules/:ruleID", m.remove)
}

// Sender 由 Master 注入下发通道。
var Sender func(serverID string, rules []Rule) error

func (m *Module) list(c *gin.Context) {
	var rules []Rule
	m.db.Where("server_id = ?", c.Param("id")).Find(&rules)
	c.JSON(200, gin.H{"items": rules})
}

func (m *Module) create(c *gin.Context) {
	var in Rule
	if err := c.ShouldBindJSON(&in); err != nil || in.ListenAddr == "" || in.RemoteAddr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "listen_addr/remote_addr required"})
		return
	}
	in.ServerID = c.Param("id")
	if in.Protocol == "" {
		in.Protocol = "tcp"
	}
	m.db.Create(&in)
	m.push(c.Param("id"))
	c.JSON(200, in)
}

func (m *Module) update(c *gin.Context) {
	var r Rule
	if err := m.db.Where("id = ? AND server_id = ?", c.Param("ruleID"), c.Param("id")).First(&r).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	var in Rule
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	r.Name, r.Protocol, r.ListenAddr, r.RemoteAddr, r.Enabled = in.Name, in.Protocol, in.ListenAddr, in.RemoteAddr, in.Enabled
	m.db.Save(&r)
	m.push(c.Param("id"))
	c.JSON(200, r)
}

func (m *Module) remove(c *gin.Context) {
	m.db.Where("id = ? AND server_id = ?", c.Param("ruleID"), c.Param("id")).Delete(&Rule{})
	m.push(c.Param("id"))
	c.JSON(200, gin.H{"ok": true})
}

func (m *Module) push(serverID string) {
	if Sender == nil {
		return
	}
	var rules []Rule
	m.db.Where("server_id = ? AND enabled = ?", serverID, true).Find(&rules)
	_ = Sender(serverID, rules)
}

// RenderTOML 生成 realm.toml（Agent 侧落盘前会做 realm -c check）。
func RenderTOML(rules []Rule) string {
	out := "[log]\nlevel = \"warn\"\noutput = \"/var/log/realm.log\"\n\n[network]\nno_tcp = false\nuse_udp = true\n\n"
	for _, r := range rules {
		out += "[[endpoints]]\n"
		out += "listen = \"" + r.ListenAddr + "\"\n"
		out += "remote = \"" + r.RemoteAddr + "\"\n"
		out += "extra = { protocol = \"" + r.Protocol + "\" }\n\n"
	}
	return out
}
