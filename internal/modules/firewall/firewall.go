// Package firewall 防火墙模块：规则 CRUD（DB 为准）+ 下发 Agent 应用。
// 后端复用思路：对标 1Panel 防火墙（firewalld/ufw 双后端）；
// Agent 侧做 ufw/firewalld/nft 三后端自适应，本模块只管数据与下发。
package firewall

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"

	"github.com/example/server-panel/internal/modules"
	"github.com/example/server-panel/internal/proto"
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
	Priority  int    `gorm:"default:0" json:"priority"`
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

// requireFirewallCap 先检查 Windows 防火墙能力，命中即放行；
// 否则（false 或查询出错）回退到原有的 Linux 能力检查，保持旧单测与旧 Agent 100% 兼容。
func requireFirewallCap(c *gin.Context, serverID string) bool {
	if serverID != "" && modules.CheckServerCapability != nil {
		if allowed, err := modules.CheckServerCapability(serverID, "firewall.windows.v1"); err == nil && allowed {
			return true
		}
	}
	return modules.RequireServerCapability(c, serverID, "firewall.linux.v1")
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
	g.GET("/inspect", m.inspect)
	g.POST("/reorder", m.reorder)
	g.PUT("/policy", m.policy)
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

// applyRecord 与 Master 的 ApplyRecord 字段保持一致；模块只依赖 JSON 结构，
// 避免反向 import master。
type applyRecord struct {
	Status    string `json:"status"`
	Message   string `json:"message"`
	UpdatedAt string `json:"updated_at"`
}

// status 返回上次 Agent 下发结果中记录的实时防火墙快照（若有），供前端无脚本权限时展示。
// 优先读 last_apply_by_kind 的 firewall 键（分模块回执不被其他模块覆盖），
// 旧数据没有该键时回退单列 last_apply，响应字段保持向后兼容。
func (m *Module) status(c *gin.Context) {
	var row struct {
		LastApply           string `gorm:"column:last_apply"`
		LastApplyByKindJSON string `gorm:"column:last_apply_by_kind"`
	}
	if err := m.db.Table("servers").Select("last_apply", "last_apply_by_kind").Where("id = ?", c.Param("id")).Scan(&row).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
		return
	}
	var record *applyRecord
	if row.LastApplyByKindJSON != "" {
		var records map[string]applyRecord
		if json.Unmarshal([]byte(row.LastApplyByKindJSON), &records) == nil {
			if r, ok := records["firewall"]; ok {
				record = &r
			}
		}
	}
	resp := gin.H{"last_apply": row.LastApply}
	if record != nil {
		resp["status"] = record.Status
		resp["message"] = record.Message
		resp["apply_record"] = record
	} else {
		// 兼容旧数据：单列文本形如 "firewall ok: ..."。
		resp["status"] = legacyApplyStatus(row.LastApply)
		resp["message"] = legacyApplyMessage(row.LastApply)
	}
	c.JSON(200, resp)
}

func legacyApplyStatus(raw string) string {
	lower := strings.ToLower(raw)
	for _, st := range []string{"ok", "fail", "error"} {
		if strings.Contains(lower, st) {
			return st
		}
	}
	return ""
}

func legacyApplyMessage(raw string) string {
	if i := strings.Index(raw, ": "); i >= 0 {
		return raw[i+2:]
	}
	return raw
}

// systemAction 主机 ufw/firewalld/nftables/iptables 启停/重载/状态查看便捷操作：
// 只做白名单命令拼接，动作固定、参数不含用户输入，避免命令注入。
func (m *Module) systemAction(c *gin.Context) {
	serverID := c.Param("id")
	if !requireFirewallCap(c, serverID) {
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
	case "ufw/status":
		cmd = "ufw status verbose"
	case "firewalld/start":
		cmd = "systemctl start firewalld"
	case "firewalld/stop":
		cmd = "systemctl stop firewalld"
	case "firewalld/reload":
		cmd = "firewall-cmd --reload"
	case "firewalld/status":
		cmd = "firewall-cmd --state; firewall-cmd --list-all"
	case "nftables/start":
		cmd = restart
	case "nftables/stop":
		cmd = "systemctl stop nftables"
	case "nftables/reload":
		cmd = reload
	case "nftables/status":
		cmd = "nft list ruleset"
	case "iptables/start":
		cmd = restart
	case "iptables/stop":
		cmd = "systemctl stop iptables"
	case "iptables/reload":
		cmd = reload
	case "iptables/status":
		cmd = "iptables -L -n -v --line-numbers; ip6tables -L -n -v --line-numbers"
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported backend/action"})
		return
	}
	c.JSON(200, gin.H{"script": cmd, "hint": "请在 Agent 命令通道执行，或直接使用页面的执行按钮"})
}

// Inspector 由 Master 注入：经 Agent trace 获取实时防火墙快照。
// 未注入或 Agent 不支持时返回 errInspectorUnsupported。
var Inspector func(serverID string) (*proto.FirewallInspectResult, error)

var errInspectorUnsupported = errors.New("agent does not support firewall.inspect.v1")

// ErrInspectorUnsupported 由 main.go 判断 Inspector 未支持错误，转换为 supported:false。
var ErrInspectorUnsupported = errInspectorUnsupported

// fallbackInspectScript 固定只读白名单探测脚本，覆盖 ufw/firewalld/nft/iptables/sshd 端口。
// 不含用户输入、不修改任何防火墙状态，供旧 Agent 手工执行时参考。
const fallbackInspectScript = `#!/bin/sh
# 只读探测：不修改任何防火墙/系统配置
echo '=== ufw ==='; command -v ufw >/dev/null 2>&1 && ufw status verbose || true
echo '=== firewalld ==='; command -v firewall-cmd >/dev/null 2>&1 && { firewall-cmd --state; firewall-cmd --list-all; } || true
echo '=== nft ==='; command -v nft >/dev/null 2>&1 && nft list ruleset || true
echo '=== iptables ==='; command -v iptables >/dev/null 2>&1 && iptables -L -n -v --line-numbers || true
echo '=== sshd ports ==='; grep -hE '^[[:space:]]*Port[[:space:]]+' /etc/ssh/sshd_config /etc/ssh/sshd_config.d/*.conf 2>/dev/null || echo 22
`

// inspect 优先走 Agent 能力通道；旧 Agent 返回只读兜底脚本。
func (m *Module) inspect(c *gin.Context) {
	serverID := c.Param("id")
	if !requireFirewallCap(c, serverID) {
		return
	}
	if Inspector == nil {
		c.JSON(200, gin.H{"supported": false, "fallback_script": fallbackInspectScript})
		return
	}
	result, err := Inspector(serverID)
	if err != nil || result == nil {
		c.JSON(200, gin.H{"supported": false, "fallback_script": fallbackInspectScript})
		return
	}
	resp := gin.H{"supported": true}
	b, _ := json.Marshal(result)
	_ = json.Unmarshal(b, &resp)
	c.JSON(200, resp)
}

// reorder 按传入顺序重排规则优先级：priority = index * 10。
func (m *Module) reorder(c *gin.Context) {
	serverID := c.Param("id")
	var in struct {
		IDs []uint `json:"ids"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.IDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ids required"})
		return
	}
	if !requireFirewallCap(c, serverID) {
		return
	}
	txErr := m.db.Transaction(func(tx *gorm.DB) error {
		for i, id := range in.IDs {
			if err := tx.Model(&Rule{}).Where("id = ? AND server_id = ?", id, serverID).Update("priority", i*10).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if txErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
		return
	}
	pushErr := m.push(serverID)
	resp := gin.H{"ok": true, "pushed": pushErr == nil, "push_error": ""}
	if pushErr != nil {
		resp["push_error"] = pushErr.Error()
	}
	c.JSON(200, resp)
}

// policy 返回切换默认入站策略的固定白名单安全命令（不直接执行）。
// ufw 切换前先放行 22/tcp，避免运维自锁。
func (m *Module) policy(c *gin.Context) {
	serverID := c.Param("id")
	if !requireFirewallCap(c, serverID) {
		return
	}
	var in struct {
		Backend   string `json:"backend"`
		DefaultIn string `json:"default_in"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	var cmd string
	switch in.Backend + "/" + in.DefaultIn {
	case "ufw/allow":
		cmd = "ufw allow 22/tcp; ufw default allow incoming"
	case "ufw/deny":
		cmd = "ufw allow 22/tcp; ufw default deny incoming"
	case "ufw/reject":
		cmd = "ufw allow 22/tcp; ufw default reject incoming"
	case "firewalld/allow":
		cmd = "firewall-cmd --set-default-zone=trusted"
	case "firewalld/deny":
		cmd = "firewall-cmd --set-default-zone=drop"
	case "firewalld/reject":
		cmd = "firewall-cmd --set-default-zone=block"
	case "nftables/allow", "nftables/deny", "nftables/reject":
		cmd = "# nftables 默认策略需结合现有 table/chain 手工确认，未生成自动命令"
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "unsupported backend/default_in"})
		return
	}
	c.JSON(200, gin.H{"script": cmd, "hint": "请在 Agent 命令通道执行，或直接使用页面的执行按钮"})
}

// Sender 由 Master 注入：把规则快照下发给 Agent（避免模块反向依赖 Master）。
var Sender func(serverID string, rules []Rule) error

func (m *Module) list(c *gin.Context) {
	var rules []Rule
	if err := m.db.Where("server_id = ?", c.Param("id")).Order("priority asc, id asc").Find(&rules).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
		return
	}
	c.JSON(200, gin.H{"items": rules})
}

// pushResponse 在 200 JSON 响应中透传下发状态（保留调用方原有字段）。
func pushResponse(h gin.H, pushErr error) gin.H {
	h["pushed"] = pushErr == nil
	h["push_error"] = ""
	if pushErr != nil {
		h["push_error"] = pushErr.Error()
	}
	return h
}

type ruleWithPush struct {
	Rule
	Pushed    bool   `json:"pushed"`
	PushError string `json:"push_error"`
}

func rulePushResponse(r Rule, pushErr error) ruleWithPush {
	resp := ruleWithPush{Rule: r, Pushed: pushErr == nil}
	if pushErr != nil {
		resp.PushError = pushErr.Error()
	}
	return resp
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
	if !requireFirewallCap(c, in.ServerID) {
		return
	}
	if err := m.db.Create(&in).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	c.JSON(200, rulePushResponse(in, m.push(c.Param("id"))))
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
	r.Priority = in.Priority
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
	if !requireFirewallCap(c, r.ServerID) {
		return
	}
	if err := m.db.Save(&r).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	c.JSON(200, rulePushResponse(r, m.push(c.Param("id"))))
}

func (m *Module) remove(c *gin.Context) {
	if !requireFirewallCap(c, c.Param("id")) {
		return
	}
	m.db.Where("id = ? AND server_id = ?", c.Param("ruleID"), c.Param("id")).Delete(&Rule{})
	c.JSON(200, pushResponse(gin.H{"ok": true}, m.push(c.Param("id"))))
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
	if !requireFirewallCap(c, serverID) {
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
	var pushErr error
	if len(toCreate) > 0 {
		if err := m.db.Create(&toCreate).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
			return
		}
		pushErr = m.push(serverID)
	}
	c.JSON(200, pushResponse(gin.H{"imported": len(toCreate), "skipped": skipped, "items": toCreate}, pushErr))
}

type ruleKey struct {
	protocol           string
	portStart, portEnd int
	source, action     string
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
	if !requireFirewallCap(c, serverID) {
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
	c.JSON(200, pushResponse(gin.H{"ok": true, "affected": rowsAffected}, m.push(serverID)))
}

func (m *Module) reload(c *gin.Context) {
	if !requireFirewallCap(c, c.Param("id")) {
		return
	}
	c.JSON(200, pushResponse(gin.H{"ok": true}, m.push(c.Param("id"))))
}

func (m *Module) push(serverID string) error {
	err := PushAll(m.db, serverID)
	if err != nil {
		log.Printf("firewall: push to %s failed: %v", serverID, err)
	}
	return err
}

// PushAll sends the current rule snapshot to the Agent.
// 下发时使用 proto.FirewallRule 携带 Priority/Comment，保持与 Agent 的协议一致。
func PushAll(db *gorm.DB, serverID string) error {
	if Sender == nil || db == nil {
		return nil
	}
	var rules []Rule
	if err := db.Where("server_id = ?", serverID).Order("priority asc, id asc").Find(&rules).Error; err != nil {
		return fmt.Errorf("load firewall rules: %w", err)
	}
	// Sender 保留 []Rule 签名兼容既有调用方；Rule 新增的 Priority/Comment 字段
	// 会被 JSON 序列化下发。若需要显式 proto.FirewallRule 结构，可用 ToProtoRules。
	if err := Sender(serverID, rules); err != nil {
		return err
	}
	return nil
}

// ToProtoRules 将数据库规则转换为协议下发结构（携带 Priority/Comment）。
func ToProtoRules(rules []Rule) []proto.FirewallRule {
	out := make([]proto.FirewallRule, 0, len(rules))
	for _, r := range rules {
		out = append(out, proto.FirewallRule{
			Protocol: r.Protocol, PortStart: r.PortStart, PortEnd: r.PortEnd,
			Source: r.Source, Action: r.Action, Enabled: r.Enabled,
			Priority: r.Priority, Comment: r.Comment,
		})
	}
	return out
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
// icmp 协议不携带端口，自动归一化为 0/0。
func Validate(r *Rule) error {
	if r.Protocol == "icmp" {
		r.PortStart, r.PortEnd = 0, 0
	} else {
		if r.PortStart < 1 || r.PortStart > 65535 || r.PortEnd < 1 || r.PortEnd > 65535 {
			return errBadPort
		}
		if r.PortEnd < r.PortStart {
			return errBadRange
		}
	}
	switch r.Protocol {
	case "tcp", "udp", "tcp/udp", "icmp":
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
