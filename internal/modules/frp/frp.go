package frp

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/example/server-panel/internal/modules"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

type Proxy struct {
	ID         uint   `gorm:"primaryKey" json:"id"`
	ServerID   string `gorm:"index;size:36" json:"server_id"`
	ClientID   string `gorm:"index;size:64" json:"client_id"`
	Name       string `gorm:"size:128" json:"name"`
	Type       string `gorm:"size:16" json:"type"`
	LocalHost  string `gorm:"size:128" json:"local_host"`
	LocalPort  int    `json:"local_port"`
	RemotePort int    `json:"remote_port"`
	Subdomain  string `gorm:"size:128" json:"subdomain"`
	PublicURL  string `gorm:"size:255" json:"public_url"`
	Status     string `gorm:"size:32" json:"status"`
	// CustomDomains 对应 frpc 的 customDomains（http/https 类型必填），逗号分隔多个域名。
	CustomDomains string `gorm:"size:255" json:"custom_domains"`
	// Enabled 为指针以支持"未设置即默认启用"，旧库行 NULL 同样按启用处理。
	Enabled    *bool  `gorm:"default:true" json:"enabled"`
}

type Module struct{ db *gorm.DB }

// displayTokenMask 返回给前端的 frpc TOML 中 token 的占位符，避免泄漏服务端密钥。
const displayTokenMask = "<FRPS_TOKEN>"

func boolPtr(v bool) *bool { return &v }

func New(db *gorm.DB) modules.Module {
	if err := db.AutoMigrate(&Proxy{}); err != nil {
		log.Printf("frp: automigrate failed: %v", err)
	}
	return &Module{db: db}
}

func (m *Module) Name() string { return "frp" }

// PushServer 实现 modules.ServerSyncer：仅在面板配置了 frps 地址时重推。
// 未配置时推出去的只是 127.0.0.1:7000 默认段，没装 frpc 的机器会凭空产生
// "下发失败"红标，故此处与原 Master 同步逻辑保持一致直接跳过。
func (m *Module) PushServer(serverID string) error {
	addr, token := settingsAddr()
	if addr == "" {
		return nil
	}
	return PushAll(m.db, serverID, addr, token)
}

// DeleteServerData 实现 modules.ServerCleaner：在删除机器的事务内清理隧道映射。
func (m *Module) DeleteServerData(tx *gorm.DB, serverID string) error {
	return tx.Where("server_id = ?", serverID).Delete(&Proxy{}).Error
}

func (m *Module) RegisterRoutes(rg *gin.RouterGroup) {
	g := rg.Group("/frp")
	g.GET("/proxies", m.list)
	g.POST("/proxies", m.create)
	g.PUT("/proxies/:id", m.update)
	g.DELETE("/proxies/:id", m.remove)
	g.POST("/proxies/:id/check", m.check)
	g.POST("/push/:serverID", m.pushOne)
	g.GET("/toml", m.toml)
	g.GET("/frpc-install", m.installCmd)
}

// Sender injects Master downlink. toml is full frpc config for one Agent.
var Sender func(serverID, toml string) error

// AddrPort splits settings into host + token for TOML (used by Master sync).
var AddrPort func() (addr, token string)

func (m *Module) list(c *gin.Context) {
	var rows []Proxy
	q := m.db
	if sid := c.Query("server_id"); sid != "" {
		q = q.Where("server_id = ?", sid)
	}
	if err := q.Find(&rows).Error; err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "db fail"})
		return
	}
	c.JSON(200, gin.H{"items": rows})
}

func (m *Module) create(c *gin.Context) {
	var in Proxy
	if err := c.ShouldBindJSON(&in); err != nil || in.LocalPort == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "local_port required"})
		return
	}
	// server_id 必填：禁止未绑定机器的幽灵隧道绕过能力校验。
	if strings.TrimSpace(in.ServerID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "server_id required"})
		return
	}
	in.ServerID = strings.TrimSpace(in.ServerID)
	// ID/Status 由服务端生成；ServerID 必须已存在（防跨机幽灵隧道）。
	in.ID = 0
	in.Status = "unknown"
	if err := ValidateProxy(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if in.Type == "" {
		in.Type = "tcp"
	}
	if in.LocalHost == "" {
		in.LocalHost = "127.0.0.1"
	}
	if in.Name == "" {
		in.Name = fmt.Sprintf("p-%d", in.LocalPort)
	}
	in.Status = "unknown"
	if !modules.RequireServerCapability(c, in.ServerID, "frp.linux.v1") {
		return
	}
	if err := m.db.Create(&in).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	if in.ServerID != "" {
		if err := m.pushServer(in.ServerID); err != nil {
			log.Printf("frp: push after create to %s failed: %v", in.ServerID, err)
		}
	}
	c.JSON(200, in)
}

func (m *Module) update(c *gin.Context) {
	var p Proxy
	if err := m.db.First(&p, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	var in Proxy
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "bad request"})
		return
	}
	oldSID := p.ServerID
	// client_id/Status 由服务端控制：禁止跨机改 ServerID（保留原有能力校验）。
	p.Name, p.Type = in.Name, in.Type
	p.LocalHost, p.LocalPort, p.RemotePort = in.LocalHost, in.LocalPort, in.RemotePort
	p.Subdomain, p.PublicURL = in.Subdomain, in.PublicURL
	p.CustomDomains = in.CustomDomains
	// Enabled 允许更新；nil（旧客户端/未传）保持原值，视觉上仍视为启用。
	if in.Enabled != nil {
		p.Enabled = in.Enabled
	}
	if err := ValidateProxy(&p); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if p.Type == "" {
		p.Type = "tcp"
	}
	if !modules.RequireServerCapability(c, p.ServerID, "frp.linux.v1") {
		return
	}
	if err := m.db.Save(&p).Error; err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	if oldSID != "" {
		if err := m.pushServer(oldSID); err != nil {
			log.Printf("frp: push after update to %s failed: %v", oldSID, err)
		}
	}
	c.JSON(200, p)
}

func (m *Module) remove(c *gin.Context) {
	var p Proxy
	if err := m.db.First(&p, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	if !modules.RequireServerCapability(c, p.ServerID, "frp.linux.v1") {
		return
	}
	m.db.Delete(&p)
	if p.ServerID != "" {
		if err := m.pushServer(p.ServerID); err != nil {
			log.Printf("frp: push after delete to %s failed: %v", p.ServerID, err)
		}
	}
	c.JSON(200, gin.H{"ok": true})
}

func (m *Module) check(c *gin.Context) {
	var p Proxy
	if err := m.db.First(&p, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	if !modules.RequireServerCapability(c, p.ServerID, "frp.linux.v1") {
		return
	}
	if p.PublicURL == "" {
		c.JSON(200, gin.H{"status": "unknown", "hint": "set public_url to enable checks"})
		return
	}
	if err := validatePublicURL(p.PublicURL); err != nil {
		c.JSON(400, gin.H{"error": "unsafe public_url: " + err.Error()})
		return
	}
	up := false
	cli := &http.Client{Timeout: 8 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := cli.Get(p.PublicURL)
	if err == nil {
		resp.Body.Close()
		up = resp.StatusCode < 500
	}
	status := "down"
	hint := ""
	if up {
		status = "up"
		hint = "拨测成功，服务返回 HTTP 状态正常"
	} else {
		hint = "拨测失败：请检查 frpc 是否在线、映射端口与防火墙设置"
	}
	m.db.Model(&p).Update("status", status)
	c.JSON(200, gin.H{"status": status, "hint": hint})
}

func (m *Module) pushOne(c *gin.Context) {
	sid := c.Param("serverID")
	if !modules.RequireServerCapability(c, sid, "frp.linux.v1") {
		return
	}
	if err := m.pushServer(sid); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "push failed: " + err.Error()})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

func (m *Module) toml(c *gin.Context) {
	sid := c.Query("server_id")
	if sid != "" && !modules.RequireServerCapability(c, sid, "frp.linux.v1") {
		return
	}
	addr, token := settingsAddr()
	// 前端预览只展示脱敏占位符，绝不把真实 frps token 回吐给浏览器。
	if token != "" {
		token = displayTokenMask
	}
	c.JSON(200, gin.H{"toml": m.renderFor(sid, addr, token), "server_id": sid})
}

func (m *Module) installCmd(c *gin.Context) {
	addr, token := settingsAddr()
	if q := c.Query("server"); q != "" {
		addr = q
	}
	// 不再允许 ?token= 覆盖真实服务端配置（原行为会把面板 token 暴露在 URL/日志中）。
	if token != "" {
		token = displayTokenMask
	}
	sid := c.Query("server_id")
	if sid != "" && !modules.RequireServerCapability(c, sid, "frp.linux.v1") {
		return
	}
	toml := m.renderFor(sid, addr, token)
	c.JSON(200, gin.H{
		"frpc_toml": toml,
		"run_cmd":   "mkdir -p /etc/frp && cat > /etc/frp/frpc.toml <<'EOF'\n" + toml + "EOF\nsystemctl restart frpc",
	})
}

func (m *Module) pushServer(serverID string) error {
	addr, token := settingsAddr()
	return PushAll(m.db, serverID, addr, token)
}

func settingsAddr() (addr, token string) {
	if AddrPort != nil {
		return AddrPort()
	}
	return "", ""
}

func (m *Module) renderFor(serverID, addr, token string) string {
	var rows []Proxy
	q := m.db
	if serverID != "" {
		q = q.Where("server_id = ?", serverID)
	}
	if err := q.Find(&rows).Error; err != nil {
		log.Printf("frp: load config for %q failed: %v", serverID, err)
	}
	return RenderTOML(addr, token, rows)
}

// PushAll renders frpc.toml for one Agent and sends it.
// 空规则也下发（render 出仅含 server 段的 TOML），与 realm 的 ManagedServer
// 停服语义对齐：清空全部映射时 Agent 不再残留旧隧道。
func PushAll(db *gorm.DB, serverID, addr, token string) error {
	if Sender == nil || db == nil || serverID == "" {
		return nil
	}
	var rows []Proxy
	if err := db.Where("server_id = ?", serverID).Find(&rows).Error; err != nil {
		return fmt.Errorf("load frp proxies: %w", err)
	}
	if err := Sender(serverID, RenderTOML(addr, token, rows)); err != nil {
		log.Printf("frp: push to %s failed: %v", serverID, err)
		return err
	}
	return nil
}

// RenderTOML builds frpc v2 TOML.
func RenderTOML(addr, token string, proxies []Proxy) string {
	host, port := splitAddr(addr)
	var b strings.Builder
	fmt.Fprintf(&b, "serverAddr = %q\nserverPort = %d\n", host, port)
	if token != "" {
		fmt.Fprintf(&b, "auth.method = \"token\"\nauth.token = %q\n", token)
	}
	for _, p := range proxies {
		if p.LocalPort == 0 || (p.Enabled != nil && !*p.Enabled) {
			continue
		}
		name := p.Name
		if name == "" {
			name = fmt.Sprintf("p-%d", p.LocalPort)
		}
		typ := p.Type
		if typ == "" {
			typ = "tcp"
		}
		host := p.LocalHost
		if host == "" {
			host = "127.0.0.1"
		}
		fmt.Fprintf(&b, "\n[[proxies]]\nname = %q\ntype = %q\nlocalIP = %q\nlocalPort = %d\n", name, typ, host, p.LocalPort)
		if p.RemotePort > 0 {
			fmt.Fprintf(&b, "remotePort = %d\n", p.RemotePort)
		}
		if p.CustomDomains != "" {
			fmt.Fprintf(&b, "customDomains = [%s]\n", quotedDomains(p.CustomDomains))
		} else if p.Subdomain != "" {
			fmt.Fprintf(&b, "customDomains = [%q]\n", p.Subdomain)
		}
	}
	return b.String()
}

// quotedDomains 把逗号/空格分隔的域名列表转成 TOML 字符串数组字面量；非法字符丢弃。
func quotedDomains(raw string) string {
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == ';' || r == '\n' })
	quoted := make([]string, 0, len(parts))
	for _, d := range parts {
		if err := validateHostname(d, false); err == nil {
			quoted = append(quoted, strconv.Quote(d))
		}
	}
	return strings.Join(quoted, ", ")
}

// ValidateProxy 校验映射：端口范围 + 类型白名单 + 名称长度。
func ValidateProxy(p *Proxy) error {
	if p.LocalPort < 1 || p.LocalPort > 65535 {
		return fmt.Errorf("local_port must be 1-65535")
	}
	if p.RemotePort < 0 || p.RemotePort > 65535 {
		return fmt.Errorf("remote_port must be 0-65535")
	}
	switch p.Type {
	case "", "tcp", "udp", "http", "https", "stcp", "xtcp":
	default:
		return fmt.Errorf("type must be tcp/udp/http/https/stcp/xtcp")
	}
	if len(p.Name) > 128 {
		return fmt.Errorf("name too long")
	}
	if err := validateHostname(p.LocalHost, true); err != nil {
		return fmt.Errorf("local_host: %w", err)
	}
	if err := validateSubdomain(p.Subdomain); err != nil {
		return fmt.Errorf("subdomain: %w", err)
	}
	if p.PublicURL != "" {
		if len(p.PublicURL) > 255 {
			return fmt.Errorf("public_url too long")
		}
		if err := validatePublicURL(p.PublicURL); err != nil {
			return fmt.Errorf("public_url: %w", err)
		}
	}
	if len(p.CustomDomains) > 255 {
		return fmt.Errorf("custom_domains too long")
	}
	if p.CustomDomains != "" {
		for _, d := range strings.FieldsFunc(p.CustomDomains, func(r rune) bool { return r == ',' || r == ' ' || r == ';' || r == '\n' }) {
			if err := validateHostname(d, false); err != nil {
				return fmt.Errorf("custom_domains: %w", err)
			}
		}
	}
	return nil
}

// validatePublicURL 仅允许公网 http/https，禁内网/回环/元数据地址。
func validatePublicURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return fmt.Errorf("bad url")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("scheme must be http/https")
	}
	if u.User != nil {
		return fmt.Errorf("userinfo not allowed")
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsLinkLocalMulticast() || ip.IsLinkLocalUnicast() || ip.IsMulticast() || !ip.IsGlobalUnicast() {
			return fmt.Errorf("private/loopback ip blocked")
		}
		return nil
	}
	h := strings.ToLower(host)
	if h == "localhost" || strings.HasSuffix(h, ".local") || strings.HasSuffix(h, ".internal") {
		return fmt.Errorf("local host blocked")
	}
	return nil
}

var hostnameRe = hostnamePattern()

func hostnamePattern() *regexp.Regexp {
	return regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
}

func validateHostname(s string, allowEmpty bool) error {
	if s == "" {
		if allowEmpty {
			return nil
		}
		return fmt.Errorf("empty host")
	}
	if len(s) > 253 {
		return fmt.Errorf("host too long")
	}
	if ip := net.ParseIP(s); ip != nil {
		return nil
	}
	if !hostnameRe.MatchString(s) {
		return fmt.Errorf("bad hostname")
	}
	return nil
}

func validateSubdomain(s string) error {
	if s == "" {
		return nil
	}
	if len(s) > 63 {
		return fmt.Errorf("too long")
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			continue
		}
		return fmt.Errorf("must match ^[a-z0-9-]{1,63}$")
	}
	return nil
}

func splitAddr(addr string) (string, int) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return "127.0.0.1", 7000
	}
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return addr, 7000
	}
	n, _ := strconv.Atoi(p)
	if n == 0 {
		n = 7000
	}
	return h, n
}
