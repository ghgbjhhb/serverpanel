// Package firewall 防火墙模块：规则 CRUD（DB 为准）+ 下发 Agent 应用。
// 后端复用思路：对标 1Panel 防火墙（firewalld/ufw 双后端）；
// Agent 侧做 ufw/firewalld/nft 三后端自适应，本模块只管数据与下发。
package firewall

import (
	"net/http"

	"github.com/example/server-panel/internal/modules"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type Rule struct {
	ID        uint   `gorm:"primaryKey" json:"id"`
	ServerID  string `gorm:"index;size:36" json:"server_id"`
	Protocol  string `gorm:"size:16" json:"protocol"`
	PortStart int    `json:"port_start"`
	PortEnd   int    `json:"port_end"`
	Source    string `gorm:"size:64" json:"source"`
	Action    string `gorm:"size:16" json:"action"`
	Comment   string `gorm:"size:255" json:"comment"`
	Enabled   bool   `json:"enabled"`
}

type Module struct{ db *gorm.DB }

func New(db *gorm.DB) modules.Module {
	_ = db.AutoMigrate(&Rule{})
	return &Module{db: db}
}

func (m *Module) Name() string { return "firewall" }

func (m *Module) RegisterRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/servers/:id/firewall")
	g.GET("/rules", m.list)
	g.POST("/rules", m.create)
	g.DELETE("/rules/:ruleID", m.remove)
}

// Sender 由 Master 注入：把规则快照下发给 Agent（避免模块反向依赖 Master）。
var Sender func(serverID string, rules []Rule) error

func (m *Module) list(c *gin.Context) {
	var rules []Rule
	m.db.Where("server_id = ?", c.Param("id")).Find(&rules)
	c.JSON(200, gin.H{"items": rules})
}

func (m *Module) create(c *gin.Context) {
	var in Rule
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	in.ServerID = c.Param("id")
	if in.Source == "" {
		in.Source = "0.0.0.0/0"
	}
	if err := Validate(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := m.db.Create(&in).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	m.push(c.Param("id"))
	c.JSON(200, in)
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
	m.db.Where("server_id = ?", serverID).Find(&rules)
	_ = Sender(serverID, rules)
}

// Validate 端口/协议基础校验（高风险操作二次确认由前端负责）。
func Validate(r *Rule) error {
	if r.PortStart < 1 || r.PortStart > 65535 || r.PortEnd < 1 || r.PortEnd > 65535 {
		return errBadPort
	}
	if r.PortEnd < r.PortStart {
		return errBadRange
	}
	switch r.Protocol {
	case "tcp", "udp", "tcp/udp":
	default:
		return errBadProto
	}
	switch r.Action {
	case "allow", "deny":
	default:
		return errBadAction
	}
	return nil
}
