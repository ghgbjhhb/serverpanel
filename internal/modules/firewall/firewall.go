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
	g.POST("/import", m.importRules)
	g.POST("/batch", m.batch)
	g.GET("/status", m.status)
	g.POST("/system", m.systemAction)
}

// SystemRule 主机实时规则（由 Agent exec 探测后上报给前端展示）。
type SystemRule struct {
	Protocol  string `json:"protocol"`
	PortStart int    `json:"port_start"`
	PortEnd   int    `json:"port_end"`
	Source    string `json:"source"`
	Action    string `json:"action"`
	Comment   string `json:"comment"`
}

// status 返回上次 Agent 下发结果中记录的实时防火墙快照（若有），供前端无脚本权限时展示。
func (m *Module) status(c *gin.Context) {
	var row struct {
		LastApply string `gorm:"column:last_apply"`
	}
	if err := m.db.Table("servers").Select("last_apply").Where("id = ?", c.Param("id")).Scan(&row).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
		return
	}
	c.JSON(200, gin.H{"last_apply": row.LastApply})
}

// systemAction 主机 ufw/firewalld/nftables/iptables 启停/重载便捷操作：
// 只做白名单命令拼接，动作固定、参数不含用户输入，避免命令注入。
func (m *Module) systemAction(c *gin.Context) {
	serverID := c.Param("id")
	if !modules.RequireServerCapability(c, serverID, "firewall.linux.v1") {
		return
	}
	var in struct {
		Backend string `json:"backend"`
		Action  string `json:"action"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	var cmd string
	restart := "systemctl restart " + in.Backend
	reload := "systemctl reload " + in.Backend
	switch in.Backend + "/" + in.Action {
	case "ufw/start":
		cmd = "echo y | ufw enable"
	case "ufw/stop":
		cmd = "ufw disable"
	case "ufw/reload":
		cmd = "ufw reload"
	case "firewalld/start":
		cmd = "systemctl start firewalld"
	case "firewalld/stop":
		cmd = "systemctl stop firewalld"
	case "firewalld/reload":
		cmd = "firewall-cmd --reload"
	case "nftables/start":
		cmd = restart
	case "nftables/stop":
		cmd = "systemctl stop nftables"
	case "nftables/reload":
		cmd = reload
	case "iptables/start":
		cmd = restart
	case "iptables/stop":
		cmd = "systemctl stop iptables"
	case "iptables/reload":
		cmd = reload
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported backend/action"})
		return
	}
	c.JSON(200, gin.H{"script": cmd, "hint": "请在 Agent 命令通道执行，或直接使用页面的执行按钮"})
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

// importRules 批量导入检测到的系统实时规则；按 协议+端口范围+来源+动作 去重，
// 同时排除库内已有规则与本次请求内部重复项，避免重复下发导致 ufw/firewalld 冲突。
func (m *Module) importRules(c *gin.Context) {
	serverID := c.Param("id")
	var in struct {
		Rules []Rule `json:"rules"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.Rules) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "rules required"})
		return
	}
	if !modules.RequireServerCapability(c, serverID, "firewall.linux.v1") {
		return
	}
	var existing []Rule
	if err := m.db.Where("server_id = ?", serverID).Find(&existing).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
		return
	}
	seen := make(map[ruleKey]bool, len(existing)+len(in.Rules))
	for _, r := range existing {
		seen[keyOf(r)] = true
	}
	toCreate := make([]Rule, 0, len(in.Rules))
	skipped := 0
	for _, r := range in.Rules {
		r.ID = 0
		r.ServerID = serverID
		r.Enabled = true
		if r.Source == "" {
			r.Source = "0.0.0.0/0"
		}
		if err := Validate(&r); err != nil {
			skipped++
			continue
		}
		k := keyOf(r)
		if seen[k] {
			skipped++
			continue
		}
		seen[k] = true
		toCreate = append(toCreate, r)
	}
	if len(toCreate) > 0 {
		if err := m.db.Create(&toCreate).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
			return
		}
		m.push(serverID)
	}
	c.JSON(200, gin.H{"imported": len(toCreate), "skipped": skipped, "items": toCreate})
}

type ruleKey struct {
	protocol         string
	portStart, portEnd int
	source, action   string
}

func keyOf(r Rule) ruleKey {
	return ruleKey{r.Protocol, r.PortStart, r.PortEnd, r.Source, r.Action}
}

// batch 批量启用/禁用/删除规则；ID 必须归属当前机器，其他机器的 ID 会被 WHERE 过滤。
func (m *Module) batch(c *gin.Context) {
	serverID := c.Param("id")
	var in struct {
		IDs     []uint `json:"ids"`
		Action  string `json:"action"`
		Enabled *bool  `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.IDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ids required"})
		return
	}
	if !modules.RequireServerCapability(c, serverID, "firewall.linux.v1") {
		return
	}
	q := m.db.Where("server_id = ? AND id IN ?", serverID, in.IDs)
	var rowsAffected int64
	var dbErr error
	switch in.Action {
	case "enable", "disable":
		enabled := in.Action == "enable"
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		r := q.Model(&Rule{}).Update("enabled", enabled)
		rowsAffected, dbErr = r.RowsAffected, r.Error
	case "delete":
		r := q.Delete(&Rule{})
		rowsAffected, dbErr = r.RowsAffected, r.Error
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "action must be enable/disable/delete"})
		return
	}
	if dbErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
		return
	}
	m.push(serverID)
	c.JSON(200, gin.H{"ok": true, "affected": rowsAffected})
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
