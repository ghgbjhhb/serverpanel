// Package realm Realm 端口转发模块：DB 为准 + 下发 Agent 渲染配置。
// 复用：realm 本体（zhboner/realm）不重复造轮子，只做 TOML 生成、
// 配置校验、失败自动回滚（保留上一份有效配置）。
package realm

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/example/server-panel/internal/modules"
	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Rule 表示一条 Realm 端口转发规则。Remark 仅用于面板展示与 TOML 注释，
// 不参与 Realm 解析（渲染前会做安全清洗，避免破坏 TOML 结构）。
type Rule struct {
	ID         uint   `gorm:"primaryKey" json:"id"`
	ServerID   string `gorm:"index;size:36" json:"server_id"`
	Name       string `gorm:"size:128" json:"name"`
	Remark     string `gorm:"size:255" json:"remark"`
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
	g.POST("/batch", m.batch)
	g.GET("/export", m.exportRules)
	g.POST("/import", m.importRules)
	g.GET("/status-script", m.statusScript)
	g.POST("/service-action", m.serviceAction)
	g.POST("/test", m.testDial)
}

// Sender 由 Master 注入下发通道。
var Sender func(serverID string, rules []Rule) error

// Dialer 由 Master 注入受控拨测通道：从目标 Agent 发起 TCP 连通性探测。
// 返回 ErrDialerUnsupported 表示该 Agent 不支持 net_dial.v1。
var Dialer func(serverID, address string) (*proto.NetDialResult, error)

var ErrDialerUnsupported = errors.New("agent does not support net_dial.v1")

func (m *Module) list(c *gin.Context) {
	var rules []Rule
	if err := m.db.Where("server_id = ?", c.Param("id")).Find(&rules).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
		return
	}
	c.JSON(200, gin.H{"items": rules})
}

// listenConflict 检查同一 server 下是否已有相同 listen_addr 的规则（排除 excludeID）。
// 返回冲突规则 ID 与是否冲突。
func (m *Module) listenConflict(serverID, listenAddr string, excludeID uint) (uint, bool) {
	var row Rule
	q := m.db.Where("server_id = ? AND listen_addr = ?", serverID, listenAddr)
	if excludeID != 0 {
		q = q.Where("id <> ?", excludeID)
	}
	if err := q.First(&row).Error; err != nil {
		return 0, false
	}
	return row.ID, true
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
	if _, conflict := m.listenConflict(in.ServerID, in.ListenAddr, 0); conflict {
		c.JSON(http.StatusConflict, gin.H{"error": "listen_addr already in use on this server"})
		return
	}
	if err := m.db.Create(&in).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	if err := m.push(c.Param("id")); err != nil {
		writePushFailure(c, in, err)
		return
	}
	c.JSON(200, in)
}

// writePushFailure 推送失败时在响应中附带 pushed=false / push_error，
// 并尽量保留原有成功响应体的全部字段（状态码不变）。
func writePushFailure(c *gin.Context, body any, err error) {
	if m, ok := body.(gin.H); ok {
		out := gin.H{}
		for k, v := range m {
			out[k] = v
		}
		out["pushed"] = false
		out["push_error"] = err.Error()
		c.JSON(200, out)
		return
	}
	data, marshalErr := json.Marshal(body)
	out := gin.H{"pushed": false, "push_error": err.Error()}
	if marshalErr == nil {
		_ = json.Unmarshal(data, &out)
		out["pushed"] = false
		out["push_error"] = err.Error()
	}
	c.JSON(200, out)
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
	r.Name, r.Remark, r.Protocol, r.ListenAddr, r.RemoteAddr, r.Enabled = in.Name, in.Remark, in.Protocol, in.ListenAddr, in.RemoteAddr, in.Enabled
	if err := ValidateRule(&r); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if !modules.RequireServerCapability(c, r.ServerID, "realm.linux.v1") {
		return
	}
	var ruleID uint
	fmt.Sscan(c.Param("ruleID"), &ruleID)
	if _, conflict := m.listenConflict(r.ServerID, r.ListenAddr, ruleID); conflict {
		c.JSON(http.StatusConflict, gin.H{"error": "listen_addr already in use on this server"})
		return
	}
	if err := m.db.Save(&r).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	if err := m.push(c.Param("id")); err != nil {
		writePushFailure(c, r, err)
		return
	}
	c.JSON(200, r)
}

func (m *Module) remove(c *gin.Context) {
	if !modules.RequireServerCapability(c, c.Param("id"), "realm.linux.v1") {
		return
	}
	m.db.Where("id = ? AND server_id = ?", c.Param("ruleID"), c.Param("id")).Delete(&Rule{})
	if err := m.push(c.Param("id")); err != nil {
		writePushFailure(c, gin.H{"ok": true}, err)
		return
	}
	c.JSON(200, gin.H{"ok": true, "pushed": true})
}

// batch 批量启用/禁用/删除规则；ID 必须归属当前机器，其他机器的 ID 会被 WHERE 过滤。
// 事务更新后仅触发一次 push(sid)，失败通过 pushed/push_error 透出。
func (m *Module) batch(c *gin.Context) {
	serverID := c.Param("id")
	var in struct {
		Action string `json:"action"`
		IDs    []uint `json:"ids"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.IDs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ids required"})
		return
	}
	if in.Action != "enable" && in.Action != "disable" && in.Action != "delete" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "action must be enable/disable/delete"})
		return
	}
	if !modules.RequireServerCapability(c, serverID, "realm.linux.v1") {
		return
	}
	var affected int64
	err := m.db.Transaction(func(tx *gorm.DB) error {
		q := tx.Where("server_id = ? AND id IN ?", serverID, in.IDs)
		switch in.Action {
		case "enable", "disable":
			res := q.Model(&Rule{}).Update("enabled", in.Action == "enable")
			affected = res.RowsAffected
			return res.Error
		case "delete":
			res := q.Delete(&Rule{})
			affected = res.RowsAffected
			return res.Error
		}
		return nil
	})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
		return
	}
	resp := gin.H{"ok": true, "affected": affected, "pushed": true}
	if pushErr := m.push(serverID); pushErr != nil {
		writePushFailure(c, resp, pushErr)
		return
	}
	c.JSON(200, resp)
}

// exportRules 导出该机全部规则（含备注）。
func (m *Module) exportRules(c *gin.Context) {
	serverID := c.Param("id")
	if !modules.RequireServerCapability(c, serverID, "realm.linux.v1") {
		return
	}
	var rules []Rule
	if err := m.db.Where("server_id = ?", serverID).Find(&rules).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
		return
	}
	c.JSON(200, gin.H{"rules": rules})
}

// importRules 逐条校验导入规则，跳过校验失败及 listen_addr 冲突项，
// 批量入库后触发一次 push(sid)。
func (m *Module) importRules(c *gin.Context) {
	serverID := c.Param("id")
	var in struct {
		Rules []Rule `json:"rules"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || len(in.Rules) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "rules required"})
		return
	}
	if !modules.RequireServerCapability(c, serverID, "realm.linux.v1") {
		return
	}
	var existing []Rule
	if err := m.db.Where("server_id = ?", serverID).Find(&existing).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
		return
	}
	seen := make(map[string]bool, len(existing)+len(in.Rules))
	for _, r := range existing {
		seen[r.ListenAddr] = true
	}
	toCreate := make([]Rule, 0, len(in.Rules))
	skipped := 0
	for _, r := range in.Rules {
		r.ID = 0
		r.ServerID = serverID
		r.Status = ""
		if r.Protocol == "" {
			r.Protocol = "tcp"
		}
		if err := ValidateRule(&r); err != nil || seen[r.ListenAddr] {
			skipped++
			continue
		}
		seen[r.ListenAddr] = true
		toCreate = append(toCreate, r)
	}
	if len(toCreate) > 0 {
		if err := m.db.Create(&toCreate).Error; err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
			return
		}
	}
	resp := gin.H{"imported": len(toCreate), "skipped": skipped, "pushed": true}
	if pushErr := m.push(serverID); pushErr != nil {
		writePushFailure(c, resp, pushErr)
		return
	}
	c.JSON(200, resp)
}

// statusScript 返回只读状态探测脚本（固定白名单，无用户输入拼接）。
// 每条外部命令均加 timeout 5 防阻塞。
func (m *Module) statusScript(c *gin.Context) {
	if !modules.RequireServerCapability(c, c.Param("id"), "realm.linux.v1") {
		return
	}
	c.JSON(200, gin.H{"script": realmStatusScript})
}

// serviceAction 返回 realm 服务启停脚本（动作白名单，无用户输入拼接）。
func (m *Module) serviceAction(c *gin.Context) {
	if !modules.RequireServerCapability(c, c.Param("id"), "realm.linux.v1") {
		return
	}
	var in struct {
		Action string `json:"action"`
	}
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	var script string
	switch in.Action {
	case "start":
		script = "timeout 5 systemctl start realm"
	case "stop":
		script = "timeout 5 systemctl stop realm"
	case "restart":
		script = "timeout 5 systemctl restart realm"
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "action must be start/stop/restart"})
		return
	}
	c.JSON(200, gin.H{"script": script})
}

// testDial 从目标 Agent 对"该服务器已入库规则的 remote_addr"发起一次性 TCP 拨测。
// 地址绝不取请求体：rule_id 只用于在 DB 中查已存在的规则，杜绝 SSRF。
func (m *Module) testDial(c *gin.Context) {
	serverID := c.Param("id")
	if !modules.RequireServerCapability(c, serverID, "realm.linux.v1") {
		return
	}
	var in struct {
		RuleID uint `json:"rule_id"`
	}
	if err := c.ShouldBindJSON(&in); err != nil || in.RuleID == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "rule_id required"})
		return
	}
	var rule Rule
	if err := m.db.Where("id = ? AND server_id = ?", in.RuleID, serverID).First(&rule).Error; err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "rule not found on this server"})
		return
	}
	if err := checkAddr(rule.RemoteAddr); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "stored remote_addr is invalid"})
		return
	}
	if Dialer == nil {
		c.JSON(http.StatusOK, gin.H{"supported": false, "error": ErrDialerUnsupported.Error()})
		return
	}
	result, err := Dialer(serverID, rule.RemoteAddr)
	if errors.Is(err, ErrDialerUnsupported) {
		c.JSON(http.StatusOK, gin.H{"supported": false, "error": ErrDialerUnsupported.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"supported": true, "address": rule.RemoteAddr, "ok": false, "error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"supported": true,
		"address":   rule.RemoteAddr,
		"ok":        result.OK,
		"latency_ms": result.LatencyMS,
		"error":     result.Error,
	})
}

const realmStatusScript = `#!/bin/sh
echo '== realm binary =='
timeout 5 sh -c 'command -v realm || echo "realm not found"'
echo '== realm version =='
timeout 5 realm --version 2>&1 || true
echo '== systemctl is-active =='
timeout 5 systemctl is-active realm 2>&1 || true
echo '== MainPID =='
timeout 5 systemctl show -p MainPID --value realm 2>&1 || true
echo '== listening ports =='
timeout 5 ss -lntup 2>&1 || true
echo '== recent journal (20 lines) =='
timeout 5 journalctl -u realm -n 20 --no-pager 2>&1 || true
`

// push 记录纳管标记并把规则快照推给 Agent；失败返回给调用方以透出到响应。
func (m *Module) push(serverID string) error {
	if err := m.db.FirstOrCreate(&ManagedServer{ServerID: serverID}).Error; err != nil {
		log.Printf("realm: mark managed server %s failed: %v", serverID, err)
		return err
	}
	if err := PushAll(m.db, serverID); err != nil {
		log.Printf("realm: push to %s failed: %v", serverID, err)
		return err
	}
	return nil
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
// Name/Remark 清洗后作为 TOML 注释行输出，不影响 realm 解析。
func RenderTOML(rules []Rule) string {
	if len(rules) == 0 {
		return "endpoints = []\n"
	}
	out := "[log]\nlevel = \"warn\"\noutput = \"/var/log/realm.log\"\n\n[network]\nno_tcp = false\nuse_udp = true\n\n"
	for _, r := range rules {
		out += "[[endpoints]]\n"
		if note := safeComment("name", r.Name); note != "" {
			out += note + "\n"
		}
		if note := safeComment("remark", r.Remark); note != "" {
			out += note + "\n"
		}
		out += fmt.Sprintf("listen = %q\n", r.ListenAddr)
		out += fmt.Sprintf("remote = %q\n", r.RemoteAddr)
		out += fmt.Sprintf("extra = { protocol = %q }\n\n", r.Protocol)
	}
	return out
}

// safeComment 把用户输入的名称/备注清洗成单行 TOML 注释：
// 仅保留可见单字节字符，剔除换行、控制字符、引号和反斜杠，避免破坏 TOML 结构。
func safeComment(label, value string) string {
	var b strings.Builder
	b.WriteString("# ")
	b.WriteString(label)
	b.WriteString(": ")
	for _, r := range value {
		switch {
		case r >= 0x20 && r <= 0x7e && r != '"' && r != '\\':
			b.WriteRune(r)
		case r > 0x7e:
			// 保留 UTF-8 多字节字符（中文备注等），TOML 注释支持 UTF-8。
			b.WriteRune(r)
		}
		// 控制字符（含 \n \r \t）与引号/反斜杠直接丢弃。
	}
	return strings.TrimSpace(b.String())
}

// ValidateRule 校验转发规则：协议白名单 + 监听/目标 host:port 格式 + 名称白名单。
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
	if len(r.Remark) > 255 {
		return fmt.Errorf("remark too long")
	}
	return nil
}

var realmNameRe = regexp.MustCompile(`^[\w.\- ]{0,64}$`)
var realmHostRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)

// checkAddr 校验 host:port 地址：
// 支持 IPv4:port、域名:port、[IPv6]:port（含 [::]:80 / [::1]:8080 / [2001:db8::1]:443）。
// 禁止空白、引号、换行、控制字符，端口严格限定 1-65535。
func checkAddr(addr string) error {
	if addr == "" {
		return fmt.Errorf("empty")
	}
	// 禁止任何空白、引号、反斜杠及控制字符（含首尾空白，不做 TrimSpace）。
	for _, ch := range addr {
		if ch <= 0x20 || ch == '"' || ch == '\'' || ch == '\\' || ch == 0x7f {
			return fmt.Errorf("illegal character")
		}
	}
	h, p, err := net.SplitHostPort(addr)
	if err != nil || h == "" || p == "" {
		return fmt.Errorf("want host:port")
	}
	// 严格端口解析：Atoi 不接受 "80evil" 这类尾巴，也不接受空白。
	port, err := strconv.Atoi(p)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("bad port")
	}
	// net.ParseIP 同时识别 IPv4 与 IPv6（含 :: / ::1）。
	if ip := net.ParseIP(h); ip == nil {
		// 裸 IPv6（无方括号）会被 SplitHostPort 拒绝或产生多段冒号；
		// 走到这里只需处理域名，用域名白名单校验。
		if len(h) > 253 || !realmHostRe.MatchString(h) {
			return fmt.Errorf("bad host")
		}
	}
	return nil
}
