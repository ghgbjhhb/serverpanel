package master

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const migrationRoot = "/opt/server-panel"
const migrationService = "server-panel-master.service"

type migrationRequest struct {
	TargetID string `json:"target_id"`
	Domain   string `json:"domain"`
	CopySSL  bool   `json:"copy_ssl"`
	CertFile string `json:"cert_file"`
	KeyFile  string `json:"key_file"`
	Confirm  bool   `json:"confirm"`
}

type migrationSpec struct {
	ID       string
	Token    string
	TargetIP string
	OldBase  string
	NewBase  string
	Ports    []string
	CopySSL  bool
	CertFile string
	KeyFile  string
	ACME     bool
	Webroot  bool
	Warning  string
}

type migrationStatus struct {
	Phase    string    `json:"phase"`
	Message  string    `json:"message"`
	TargetIP string    `json:"target_ip,omitempty"`
	OldBase  string    `json:"old_base,omitempty"`
	NewBase  string    `json:"new_base,omitempty"`
	Warning  string    `json:"warning,omitempty"`
	Updated  time.Time `json:"updated_at"`
}

func (s migrationSpec) stage() string { return "/opt/server-panel-migration-" + s.ID }
func (s migrationSpec) status(phase, message string) migrationStatus {
	return migrationStatus{phase, message, s.TargetIP, s.OldBase, s.NewBase, s.Warning, time.Now()}
}
func migrationStatusPath(root string) string { return filepath.Join(root, ".migration", "status.json") }

func writeMigrationJSON(path string, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".migration-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(raw); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
func readMigrationStatus(root string) migrationStatus {
	var status migrationStatus
	raw, err := os.ReadFile(migrationStatusPath(root))
	if err == nil {
		_ = json.Unmarshal(raw, &status)
	}
	return status
}
func (s migrationSpec) setStatus(root, phase, message string) {
	if err := writeMigrationJSON(migrationStatusPath(root), s.status(phase, message)); err != nil {
		logHub("migration status: " + err.Error())
	}
}

func migrationOrigin(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || net.ParseIP(u.Hostname()) != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, errors.New("请输入 HTTPS 域名，可附带端口，不含路径")
	}
	host := strings.ToLower(u.Hostname())
	if len(host) > 253 || !strings.Contains(host, ".") {
		return nil, errors.New("请输入完整域名")
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return nil, errors.New("域名格式无效")
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return nil, errors.New("域名格式无效")
			}
		}
	}
	port := u.Port()
	if port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 {
			return nil, errors.New("端口无效")
		}
	}
	u.Host = host
	if port != "" && port != "443" {
		u.Host += ":" + port
	}
	u.Path = ""
	return u, nil
}
func migrationPort(u *url.URL) string {
	if u.Port() != "" {
		return u.Port()
	}
	return "443"
}
func migrationPorts(old, next *url.URL, tlsAddr, extra string) []string {
	ports := []string{migrationPort(next)}
	for _, p := range append([]string{migrationPort(old)}, strings.Split(tlsAddr+","+extra, ",")...) {
		if strings.Contains(p, ":") {
			_, p, _ = net.SplitHostPort(p)
		}
		if p == "" {
			continue
		}
		found := false
		for _, v := range ports {
			if v == p {
				found = true
			}
		}
		if !found {
			ports = append(ports, p)
		}
	}
	return ports
}

func validateMigrationCert(cert, key, oldBase, newBase string) error {
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return fmt.Errorf("SSL 证书或私钥不可用: %w", err)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return err
	}
	if time.Now().Before(leaf.NotBefore) || time.Now().After(leaf.NotAfter) {
		return errors.New("SSL 证书不在有效期内")
	}
	for _, base := range []string{oldBase, newBase} {
		u, _ := url.Parse(base)
		if err := leaf.VerifyHostname(u.Hostname()); err != nil {
			return fmt.Errorf("证书必须覆盖 %s（离线 Agent 仍需使用旧域名）", u.Hostname())
		}
	}
	return nil
}

func (a *App) handleMigrationStatus(c *gin.Context) {
	hostname, _ := os.Hostname()
	c.JSON(200, gin.H{"public_base": a.Cfg.PublicBase, "has_ssl": a.Cfg.TLSCert != "" && a.Cfg.TLSKey != "", "hostname": hostname, "arch": runtime.GOARCH, "status": readMigrationStatus(migrationRoot), "agent_results": a.migrationAgentResults()})
}

func (a *App) handleMigrationStart(c *gin.Context) {
	var req migrationRequest
	if err := c.ShouldBindJSON(&req); err != nil || !req.Confirm {
		c.JSON(400, gin.H{"error": "请选择目标并确认迁移"})
		return
	}
	a.migrationMu.Lock()
	defer a.migrationMu.Unlock()
	if upgradeBusy() {
		c.JSON(409, gin.H{"error": "已有面板升级任务"})
		return
	}
	status := readMigrationStatus(migrationRoot)
	switch status.Phase {
	case "preparing", "waiting_dns", "transferring", "activating", "needs_attention":
		c.JSON(409, gin.H{"error": "已有迁移任务，请先检查当前迁移状态"})
		return
	}
	if runtime.GOOS != "linux" || os.Geteuid() != 0 || filepath.Clean(a.Cfg.DataDir) != migrationRoot+"/data" {
		c.JSON(400, gin.H{"error": "一键迁移支持 /opt/server-panel 下的 Linux systemd Master 部署"})
		return
	}
	exe, err := os.Executable()
	if err != nil || exe != migrationRoot+"/master" {
		c.JSON(400, gin.H{"error": "当前 Master 不是标准安装路径"})
		return
	}
	old, err := migrationOrigin(a.Cfg.PublicBase)
	if err != nil {
		c.JSON(400, gin.H{"error": "请先配置当前面板的 HTTPS PUBLIC_BASE"})
		return
	}
	next, err := migrationOrigin(req.Domain)
	if err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if u, err := url.Parse(a.Cfg.MCPPublicBase); err != nil || (u.Path != "" && strings.TrimRight(u.Path, "/") != "/api/v1/mcp" && strings.TrimRight(u.Path, "/") != "/panel-mcp") {
		c.JSON(400, gin.H{"error": "自定义 MCP 访问路径需要先改为 /panel-mcp 或 /api/v1/mcp"})
		return
	}
	var target Server
	if err := a.DB.First(&target, "id = ?", req.TargetID).Error; err != nil {
		c.JSON(404, gin.H{"error": "目标服务器不存在"})
		return
	}
	_, online := a.Hub.Get(target.ID)
	hostname, _ := os.Hostname()
	targetArch := strings.ReplaceAll(strings.ReplaceAll(target.Arch, "x86_64", "amd64"), "aarch64", "arm64")
	if !online || !strings.HasPrefix(strings.ToLower(target.OS), "linux") || targetArch != runtime.GOARCH || target.Hostname == hostname {
		c.JSON(400, gin.H{"error": "目标须为在线、同架构的另一台 Linux 服务器"})
		return
	}
	ip := proto.PublicIP(target.IPv4)
	if net.ParseIP(ip).To4() == nil {
		c.JSON(400, gin.H{"error": "目标服务器需要可访问的公网 IPv4"})
		return
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		c.JSON(500, gin.H{"error": "无法生成迁移凭证"})
		return
	}
	spec := migrationSpec{ID: uuid.NewString(), Token: hex.EncodeToString(secret), TargetIP: ip,
		OldBase: old.String(), NewBase: next.String(), Ports: migrationPorts(old, next, a.Cfg.TLSAddr, a.Cfg.TLSExtraAddr),
		CopySSL: req.CopySSL, CertFile: req.CertFile, KeyFile: req.KeyFile}
	for _, port := range spec.Ports {
		if port == "18081" || port == "80" {
			c.JSON(400, gin.H{"error": "面板 TLS 端口不能使用 80 或 18081"})
			return
		}
	}
	if req.CopySSL {
		if err := validateMigrationCert(a.Cfg.TLSCert, a.Cfg.TLSKey, spec.OldBase, spec.NewBase); err != nil {
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}
		spec.CertFile, spec.KeyFile = migrationRoot+"/tls/fullchain.pem", migrationRoot+"/tls/privkey.pem"
	} else if !filepath.IsAbs(req.CertFile) || !filepath.IsAbs(req.KeyFile) {
		c.JSON(400, gin.H{"error": "不迁移证书时，请填写目标机已有证书及私钥的绝对路径"})
		return
	}
	if _, err := os.Stat(filepath.Join(a.Cfg.DataDir, pendingRestoreName)); !os.IsNotExist(err) {
		c.JSON(409, gin.H{"error": "存在待恢复数据库，不能迁移"})
		return
	}
	if err := writeMigrationJSON(migrationStatusPath(migrationRoot), spec.status("preparing", "检查目标并传输面板程序")); err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	go func() {
		if err := a.prepareMigration(target.ID, spec); err != nil {
			spec.setStatus(migrationRoot, "failed", err.Error())
		}
	}()
	c.JSON(202, spec.status("preparing", "检查目标并传输面板程序"))
}

func migrationCommand(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func migrationSize(dir string) (int64, error) {
	var size int64
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() {
			st, err := entry.Info()
			if err != nil {
				return err
			}
			size += st.Size()
		}
		return nil
	})
	return size, err
}

func (a *App) prepareMigration(targetID string, spec migrationSpec) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
	defer cancel()
	if err := migrationCommand(ctx, "systemctl", "is-active", "--quiet", migrationService); err != nil {
		return errors.New("当前 Master 不是活动的 systemd 服务")
	}
	size, err := migrationSize(a.Cfg.DataDir)
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp("", "panel-migration-bundle-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, rel := range []string{"master", "web/dist", "downloads", "release", "THIRD_PARTY_NOTICES.md"} {
		src := filepath.Join(migrationRoot, rel)
		if _, err := os.Stat(src); os.IsNotExist(err) {
			if rel == "master" || rel == "web/dist" {
				return fmt.Errorf("缺少 %s", rel)
			}
			continue
		}
		dst := filepath.Join(stage, rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			return err
		}
		if err := migrationCommand(ctx, "cp", "-a", src, dst); err != nil {
			return err
		}
	}
	if spec.CopySSL {
		if err := os.MkdirAll(filepath.Join(stage, "tls"), 0700); err != nil {
			return err
		}
		for _, pair := range [][2]string{{a.Cfg.TLSCert, "fullchain.pem"}, {a.Cfg.TLSKey, "privkey.pem"}} {
			if err := migrationCommand(ctx, "install", "-m", "600", pair[0], filepath.Join(stage, "tls", pair[1])); err != nil {
				return err
			}
		}
		if err := prepareMigrationACME(ctx, stage, a.Cfg.TLSCert, a.Cfg.TLSKey, &spec); err != nil {
			return err
		}
	}
	env, err := os.ReadFile(filepath.Join(migrationRoot, ".env"))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	extras := []string{}
	for _, p := range spec.Ports[1:] {
		extras = append(extras, ":"+p)
	}
	oldMCPPath := "/api/v1/mcp"
	if u, err := url.Parse(a.Cfg.MCPPublicBase); err == nil && u.Path != "" {
		oldMCPPath = strings.TrimRight(u.Path, "/")
	}
	settings := map[string]string{
		"JWT_SECRET": a.Cfg.JWTSecret, "PUBLIC_BASE": spec.NewBase, "MCP_PUBLIC_BASE": spec.NewBase + oldMCPPath,
		"TRUSTED_PROXIES": "", "LISTEN": "127.0.0.1:18081", "DATA_DIR": migrationRoot + "/data",
		"TLS_ADDR": ":" + spec.Ports[0], "TLS_EXTRA_ADDR": strings.Join(extras, ","),
		"TLS_CERT": spec.CertFile, "TLS_KEY": spec.KeyFile, "MIGRATION_AGENT_BASE": spec.NewBase,
		"AUTO_UPGRADE": strconv.FormatBool(a.Cfg.AutoUpgrade),
	}
	if spec.Webroot {
		settings["ACME_WEBROOT"] = migrationRoot + "/acme-webroot"
	} else {
		settings["ACME_WEBROOT"] = ""
	}
	for key, val := range settings {
		env = append(env, []byte("\n"+key+"="+strconv.Quote(val))...)
	}
	if err := os.WriteFile(filepath.Join(stage, ".env"), append(env, '\n'), 0600); err != nil {
		return err
	}
	if err := writeMigrationJSON(filepath.Join(stage, ".migration", "spec.json"), spec); err != nil {
		return err
	}
	archive := stage + ".tar.gz"
	defer os.Remove(archive)
	if err := migrationCommand(ctx, "tar", "-czf", archive, "-C", stage, "."); err != nil {
		return err
	}
	if err := os.Chmod(archive, 0600); err != nil {
		return err
	}
	info, err := os.Stat(archive)
	if err != nil {
		return err
	}
	// Final data is streamed after stopping the old service, so both compressed
	// archive and extracted data must fit at the target.
	need := size*2 + info.Size()*3 + 256<<20
	ports := append([]string{}, spec.Ports...)
	if spec.Webroot {
		ports = append(ports, "80")
	}
	ports = append(ports, "18081")
	preflight := fmt.Sprintf("set -e; test $(id -u) = 0; test ! -e /opt/server-panel; test ! -e /etc/systemd/system/server-panel-master.service; command -v systemd-run tar ss >/dev/null; test $(df -PB1 /opt | awk 'END{print $4}') -ge %d; ", need)
	for _, p := range ports {
		preflight += "test -z \"$(ss -H -ltn 'sport = :" + p + "')\" || { echo '端口 " + p + " 已占用'; exit 1; }; "
	}
	if !spec.CopySSL {
		preflight += "test -r " + shellSingleQuote(spec.CertFile) + "; test -r " + shellSingleQuote(spec.KeyFile) + "; "
	}
	preflight += "install -d -m 700 " + shellSingleQuote(spec.stage())
	res := a.runMCPCommand(ctx, targetID, preflight, 30)
	if res.Exit != 0 {
		return fmt.Errorf("目标机检查失败（已有面板、端口占用、空间或证书）: %s %s", res.Output, res.Err)
	}
	remote := spec.stage() + "/bundle.tar.gz"
	transferID := uuid.NewString()
	state := &mcpTransferState{state: "running"}
	result := a.mcpTransfer(ctx, "master", archive, targetID, remote, "0600", transferID, state)
	if result["ok"] != true {
		return fmt.Errorf("传输面板程序失败: %v", result["error"])
	}
	q := shellSingleQuote(spec.stage())
	command := "set -e; umask 077; tar -xzf " + shellSingleQuote(remote) + " -C " + q + "; rm -f " + shellSingleQuote(remote) + "; "
	// Only open the required panel ports, never flush or replace firewall rules.
	command += "if command -v ufw >/dev/null && ufw status | grep -q '^Status: active'; then "
	for _, p := range ports {
		if p != "18081" {
			command += "ufw allow " + p + "/tcp >/dev/null; "
		}
	}
	command += "fi; "
	command += "systemd-run --unit=panel-migration-receive-" + spec.ID + " --collect " + q + "/master migration-receive " + q + "/.migration/spec.json"
	res = a.runMCPCommand(ctx, targetID, command, 60)
	if res.Exit != 0 {
		return fmt.Errorf("启动目标迁移服务失败: %s %s", res.Output, res.Err)
	}
	client := migrationClient(spec)
	ready := false
	for i := 0; i < 15; i++ {
		probeCtx, stop := context.WithTimeout(ctx, 5*time.Second)
		err := migrationHTTP(probeCtx, client, spec, "GET", "/migration/ready", nil)
		stop()
		if err == nil {
			ready = true
			break
		}
		time.Sleep(time.Second)
	}
	if ready {
		for _, port := range spec.Ports {
			probe := spec
			old, _ := url.Parse(spec.OldBase)
			probe.NewBase = "https://" + net.JoinHostPort(old.Hostname(), port)
			probeCtx, stop := context.WithTimeout(ctx, 8*time.Second)
			err := migrationHTTP(probeCtx, migrationClient(probe), probe, "GET", "/migration/ready", nil)
			stop()
			if err != nil {
				ready = false
				break
			}
		}
	}
	if !ready {
		_ = a.runMCPCommand(ctx, targetID, "systemctl stop panel-migration-receive-"+spec.ID+".service", 15)
		return errors.New("目标 HTTPS 验证失败，请检查域名证书、端口和公网防火墙；旧面板未停止")
	}
	spec.setStatus(migrationRoot, "waiting_dns", "目标已准备好，请将显示的域名 DNS 指向目标 IP")
	specFile := filepath.Join(migrationRoot, ".migration", "send.json")
	if err := writeMigrationJSON(specFile, spec); err != nil {
		_ = migrationHTTP(ctx, client, spec, "POST", "/migration/cancel", nil)
		return err
	}
	if err := migrationCommand(ctx, "systemd-run", "--unit=panel-migration-send-"+spec.ID, "--collect", migrationRoot+"/master", "migration-send", specFile); err != nil {
		_ = migrationHTTP(ctx, client, spec, "POST", "/migration/cancel", nil)
		return err
	}
	return nil
}
