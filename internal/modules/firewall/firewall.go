// Package firewall 防火墙模块：规则 CRUD（DB 为准）+ 下发 Agent 应用。
// 后端复用思路：对标 1Panel 防火墙（firewalld/ufw 双后端）；
// Agent 侧做 ufw/firewalld/nft 三后端自适应，本模块只管数据与下发。
package firewall

import (
	"fmt"
	"log"
	"net"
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

func (Rule) TableName() string { return "firewall_rules" }

type Module struct{ db *gorm.DB }

func New(db *gorm.DB) modules.Module {
	if err := db.AutoMigrate(&Rule{}); err != nil {
		log.Printf("firewall: automigrate failed: %v", err)
	}
	return &Module{db: db}
}

func (m *Module) Name() string { return "firewall" }

// PushServer 实现 modules.ServerSyncer：Agent 重连后重推规则快照。
func (m *Module) PushServer(serverID string) error { return PushAll(m.db, serverID) }

// DeleteServerData 实现 modules.ServerCleaner：在删除机器的事务内清理规则。
func (m *Module) DeleteServerData(tx *gorm.DB, serverID string) error {
	return tx.Where("server_id = ?", serverID).Delete(&Rule{}).Error
}

func (m *Module) RegisterRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/servers/:id/firewall")
	g.GET("/rules", m.list)
	g.POST("/rules", m.create)
	g.PUT("/rules/:ruleID", m.update)
	g.DELETE("/rules/:ruleID", m.remove)
	g.POST("/reload", m.reload)
}

// Sender 由 Master 注入：把规则快照下发给 Agent（避免模块反向依赖 Master）。
var Sender func(serverID string, rules []Rule) error

func (m *Module) list(c *gin.Context) {
	var rules []Rule
	if err := m.db.Where("server_id = ?", c.Param("id")).Find(&rules).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
		return
	}
	c.JSON(200, gin.H{"items": rules})
}

func (m *Module) create(c *gin.Context) {
	var in Rule
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	// DTO 白名单：ID/ServerID 由服务端生成，客户端指定无效。
	in.ID = 0
	in.ServerID = c.Param("id")
	in.Enabled = true
	if in.Source == "" {
		in.Source = "0.0.0.0/0"
	}
	if err := Validate(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !modules.RequireServerCapability(c, in.ServerID, "firewall.linux.v1") {
		return
	}
	if err := m.db.Create(&in).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	m.push(c.Param("id"))
	c.JSON(200, in)
}

func (m *Module) update(c *gin.Context) {
	var r Rule
	if err := m.db.Where("id = ? AND server_id = ?", c.Param("ruleID"), c.Param("id")).First(&r).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	var in Rule
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	r.Protocol, r.PortStart, r.PortEnd = in.Protocol, in.PortStart, in.PortEnd
	r.Source, r.Action, r.Comment, r.Enabled = in.Source, in.Action, in.Comment, in.Enabled
	if r.Source == "" {
		r.Source = "0.0.0.0/0"
	}
	if len(r.Comment) > 255 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "comment too long"})
		return
	}
	if err := Validate(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !modules.RequireServerCapability(c, r.ServerID, "firewall.linux.v1") {
		return
	}
	if err := m.db.Save(&r).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	m.push(c.Param("id"))
	c.JSON(200, r)
}

func (m *Module) remove(c *gin.Context) {
	if !modules.RequireServerCapability(c, c.Param("id"), "firewall.linux.v1") {
		return
	}
	m.db.Where("id = ? AND server_id = ?", c.Param("ruleID"), c.Param("id")).Delete(&Rule{})
	m.push(c.Param("id"))
	c.JSON(200, gin.H{"ok": true})
}

func (m *Module) reload(c *gin.Context) {
	if !modules.RequireServerCapability(c, c.Param("id"), "firewall.linux.v1") {
		return
	}
	m.push(c.Param("id"))
	c.JSON(200, gin.H{"ok": true})
}

func (m *Module) push(serverID string) {
	if err := PushAll(m.db, serverID); err != nil {
		log.Printf("firewall: push to %s failed: %v", serverID, err)
	}
}

// PushAll sends the current rule snapshot to the Agent.
func PushAll(db *gorm.DB, serverID string) error {
	if Sender == nil || db == nil {
		return nil
	}
	var rules []Rule
	if err := db.Where("server_id = ?", serverID).Find(&rules).Error; err != nil {
		return fmt.Errorf("load firewall rules: %w", err)
	}
	if err := Sender(serverID, rules); err != nil {
		return err
	}
	return nil
}

// checkSource 校验来源：空/any/全放行 或 合法 IP/CIDR。
func checkSource(s string) error {
	switch s {
	case "", "any", "0.0.0.0/0", "::/0":
		return nil
	}
	if ip := net.ParseIP(s); ip != nil {
		return nil
	}
	if _, _, err := net.ParseCIDR(s); err == nil {
		return nil
	}
	return errBadSource
}

// Validate 端口/协议/来源基础校验（高风险操作二次确认由前端负责）。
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
	if err := checkSource(r.Source); err != nil {
		return err
	}
	return nil
}
