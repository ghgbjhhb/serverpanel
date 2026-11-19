package frp

import (
	"fmt"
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
	q.Find(&rows)
	c.JSON(200, gin.H{"items": rows})
}

func (m *Module) create(c *gin.Context) {
	var in Proxy
	if err := c.ShouldBindJSON(&in); err != nil || in.LocalPort == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "local_port required"})
		return
	}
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
		m.pushServer(in.ServerID)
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
	// 禁止跨机搬迁：ServerID/ClientID/Status 由服务端控制，搬迁走专用接口。
	p.Name, p.Type = in.Name, in.Type
	p.LocalHost, p.LocalPort, p.RemotePort = in.LocalHost, in.LocalPort, in.RemotePort
	p.Subdomain, p.PublicURL = in.Subdomain, in.PublicURL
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
		m.pushServer(oldSID)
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
		m.pushServer(p.ServerID)
	}
	c.JSON(200, gin.H{"ok": true})
}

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
	if up {
		status = "up"
	}
	m.db.Model(&p).Update("status", status)
	c.JSON(200, gin.H{"status": status})
}

func (m *Module) pushOne(c *gin.Context) {
	if !modules.RequireServerCapability(c, c.Param("serverID"), "frp.linux.v1") {
		return
	}
	m.pushServer(c.Param("serverID"))
	c.JSON(200, gin.H{"ok": true})
}

func (m *Module) toml(c *gin.Context) {
	sid := c.Query("server_id")
	addr, token := settingsAddr()
	c.JSON(200, gin.H{"toml": m.renderFor(sid, addr, token), "server_id": sid})
}

func (m *Module) installCmd(c *gin.Context) {
	addr, token := settingsAddr()
	if q := c.Query("server"); q != "" {
		addr = q
	}
	if q := c.Query("token"); q != "" {
		token = q
	}
	sid := c.Query("server_id")
	toml := m.renderFor(sid, addr, token)
	c.JSON(200, gin.H{
		"frpc_toml": toml,
		"run_cmd":   "mkdir -p /etc/frp && cat > /etc/frp/frpc.toml <<'EOF'\n" + toml + "EOF\nsystemctl restart frpc",
	})
}

func (m *Module) pushServer(serverID string) {
	addr, token := settingsAddr()
	PushAll(m.db, serverID, addr, token)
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
	q.Find(&rows)
	return RenderTOML(addr, token, rows)
}

// PushAll renders frpc.toml for one Agent and sends it.
// 空规则也下发（render 出仅含 server 段的 TOML），与 realm 的 ManagedServer
// 停服语义对齐：清空全部映射时 Agent 不再残留旧隧道。
func PushAll(db *gorm.DB, serverID, addr, token string) {
	if Sender == nil || db == nil || serverID == "" {
		return
	}
	var rows []Proxy
	db.Where("server_id = ?", serverID).Find(&rows)
	_ = Sender(serverID, RenderTOML(addr, token, rows))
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
		if p.LocalPort == 0 {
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
		if p.Subdomain != "" {
			fmt.Fprintf(&b, "customDomains = [%q]\n", p.Subdomain)
		}
	}
	return b.String()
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
