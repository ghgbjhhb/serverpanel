// Package realm Realm 端口转发模块：DB 为准 + 下发 Agent 渲染配置。
// 复用：realm 本体（zhboner/realm）不重复造轮子，只做 TOML 生成、
// 配置校验、失败自动回滚（保留上一份有效配置）。
package realm

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"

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

func (Rule) TableName() string { return "realm_rules" }

type ManagedServer struct {
	ServerID string `gorm:"primaryKey;size:36"`
}

func (ManagedServer) TableName() string { return "realm_managed_servers" }

type Module struct{ db *gorm.DB }

func New(db *gorm.DB) modules.Module {
	if err := db.AutoMigrate(&Rule{}, &ManagedServer{}); err != nil {
		log.Printf("realm: automigrate failed: %v", err)
	}
	return &Module{db: db}
}

func (m *Module) Name() string { return "realm" }

// PushServer 实现 modules.ServerSyncer：Agent 重连后重推规则快照。
func (m *Module) PushServer(serverID string) error { return PushAll(m.db, serverID) }

// DeleteServerData 实现 modules.ServerCleaner：在删除机器的事务内清理规则与纳管标记。
func (m *Module) DeleteServerData(tx *gorm.DB, serverID string) error {
	if err := tx.Where("server_id = ?", serverID).Delete(&Rule{}).Error; err != nil {
		return err
	}
	return tx.Where("server_id = ?", serverID).Delete(&ManagedServer{}).Error
}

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
	if err := m.db.Where("server_id = ?", c.Param("id")).Find(&rules).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
		return
	}
	c.JSON(200, gin.H{"items": rules})
}

func (m *Module) create(c *gin.Context) {
	var in Rule
	if err := c.ShouldBindJSON(&in); err != nil || in.ListenAddr == "" || in.RemoteAddr == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "listen_addr/remote_addr required"})
		return
	}
	// ID/ServerID/Status 由服务端生成，客户端指定无效。
	in.ID = 0
	in.ServerID = c.Param("id")
	in.Status = ""
	if in.Protocol == "" {
		in.Protocol = "tcp"
	}
	if err := ValidateRule(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !modules.RequireServerCapability(c, in.ServerID, "realm.linux.v1") {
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
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	var in Rule
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	r.Name, r.Protocol, r.ListenAddr, r.RemoteAddr, r.Enabled = in.Name, in.Protocol, in.ListenAddr, in.RemoteAddr, in.Enabled
	if err := ValidateRule(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !modules.RequireServerCapability(c, r.ServerID, "realm.linux.v1") {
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
	if !modules.RequireServerCapability(c, c.Param("id"), "realm.linux.v1") {
		return
	}
	m.db.Where("id = ? AND server_id = ?", c.Param("ruleID"), c.Param("id")).Delete(&Rule{})
	m.push(c.Param("id"))
	c.JSON(200, gin.H{"ok": true})
}

func (m *Module) push(serverID string) {
	if err := m.db.FirstOrCreate(&ManagedServer{ServerID: serverID}).Error; err != nil {
		log.Printf("realm: mark managed server %s failed: %v", serverID, err)
		return
	}
	if err := PushAll(m.db, serverID); err != nil {
		log.Printf("realm: push to %s failed: %v", serverID, err)
	}
}

// PushAll sends enabled realm rules to the Agent.
func PushAll(db *gorm.DB, serverID string) error {
	if Sender == nil || db == nil {
		return nil
	}
	var rules []Rule
	if err := db.Where("server_id = ?", serverID).Find(&rules).Error; err != nil {
		return fmt.Errorf("load realm rules: %w", err)
	}
	if len(rules) == 0 {
		var n int64
		if err := db.Model(&ManagedServer{}).Where("server_id = ?", serverID).Count(&n).Error; err != nil {
			return fmt.Errorf("count managed server: %w", err)
		}
		if n == 0 {
			return nil
		}
	} else {
		if err := db.FirstOrCreate(&ManagedServer{ServerID: serverID}).Error; err != nil {
			return fmt.Errorf("mark managed server: %w", err)
		}
	}
	enabled := make([]Rule, 0, len(rules))
	for _, r := range rules {
		if r.Enabled {
			enabled = append(enabled, r)
		}
	}
	if err := Sender(serverID, enabled); err != nil {
		log.Printf("realm: push to %s failed: %v", serverID, err)
		return err
	}
	return nil
}

// RenderTOML 生成 realm.toml（Agent 侧落盘前会做 realm -c check）。
// 地址统一走 %q 转义，非法地址在入库时已被 ValidateRule 拦截。
func RenderTOML(rules []Rule) string {
	if len(rules) == 0 {
		return "endpoints = []\n"
	}
	out := "[log]\nlevel = \"warn\"\noutput = \"/var/log/realm.log\"\n\n[network]\nno_tcp = false\nuse_udp = true\n\n"
	for _, r := range rules {
		out += "[[endpoints]]\n"
		out += fmt.Sprintf("listen = %q\n", r.ListenAddr)
		out += fmt.Sprintf("remote = %q\n", r.RemoteAddr)
		out += fmt.Sprintf("extra = { protocol = %q }\n\n", r.Protocol)
	}
	return out
}

// ValidateRule 校验转发规则：协议白名单 + 监听/目标 host:port 格式。
func ValidateRule(r *Rule) error {
	switch r.Protocol {
	case "", "tcp", "udp":
		if r.Protocol == "" {
			r.Protocol = "tcp"
		}
	default:
		return fmt.Errorf("protocol must be tcp/udp")
	}
	if err := checkAddr(r.ListenAddr); err != nil {
		return fmt.Errorf("bad listen_addr: %w", err)
	}
	if err := checkAddr(r.RemoteAddr); err != nil {
		return fmt.Errorf("bad remote_addr: %w", err)
	}
	if len(r.Name) > 64 || !realmNameRe.MatchString(r.Name) {
		return fmt.Errorf("bad name (^[\\w.\\- ]{0,64}$)")
	}
	return nil
}

var realmNameRe = regexp.MustCompile(`^[\w.\- ]{0,64}$`)
var realmHostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

func checkAddr(addr string) error {
	addr = strings.TrimSpace(addr)
	if addr == "" || strings.ContainsAny(addr, "\"\n\r") {
		return fmt.Errorf("empty or quoted")
	}
	h, p, err := net.SplitHostPort(addr)
	if err != nil || h == "" || p == "" {
		return fmt.Errorf("want host:port")
	}
	// 严格端口解析：Sscanf 会接受 "80evil" 类尾巴，必须用 Atoi。
	port, err := strconv.Atoi(strings.TrimSpace(p))
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("bad port")
	}
	if ip := net.ParseIP(h); ip == nil {
		if len(h) > 253 || !realmHostRe.MatchString(h) {
			return fmt.Errorf("bad host")
		}
	}
	return nil
}
