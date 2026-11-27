package master

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const upgradeMaxPackage = 64 << 20
const upgradeMaxExpanded = 256 << 20

type panelUpgradeStatus struct {
	Phase   string    `json:"phase"`
	Message string    `json:"message"`
	Version string    `json:"version,omitempty"`
	Backup  string    `json:"backup,omitempty"`
	SHA256  string    `json:"sha256,omitempty"`
	Updated time.Time `json:"updated_at"`
}

type panelUpgradeSpec struct {
	ID, Version, HealthURL, Backup, SHA256 string
}

func upgradeRoot() string { return filepath.Join(migrationRoot, ".upgrade") }
func readPanelUpgrade() panelUpgradeStatus {
	var status panelUpgradeStatus
	if b, err := os.ReadFile(filepath.Join(upgradeRoot(), "status.json")); err == nil {
		_ = json.Unmarshal(b, &status)
	}
	return status
}
func upgradeBusy() bool {
	switch readPanelUpgrade().Phase {
	case "preparing", "restarting", "rolling_back", "needs_attention":
		return true
	}
	return false
}
func (s panelUpgradeSpec) status(phase, message string) error {
	return writeMigrationJSON(filepath.Join(upgradeRoot(), "status.json"), panelUpgradeStatus{phase, message, s.Version, s.Backup, s.SHA256, time.Now()})
}

func (a *App) panelUpgradeHealthURL() (string, error) {
	exe, err := os.Executable()
	if runtime.GOOS != "linux" || os.Geteuid() != 0 || err != nil || exe != migrationRoot+"/master" || filepath.Clean(a.Cfg.DataDir) != migrationRoot+"/data" {
		return "", errors.New("仅支持 /opt/server-panel 下的 Linux systemd Master")
	}
	_, port, err := net.SplitHostPort(a.Cfg.ListenAddr)
	if err != nil {
		return "", errors.New("未配置可用的本地 HTTP 健康检查端口")
	}
	return "http://127.0.0.1:" + port, nil
}

func (a *App) handlePanelUpgradeStatus(c *gin.Context) {
	_, err := a.panelUpgradeHealthURL()
	c.JSON(200, gin.H{"supported": err == nil, "current_version": MasterVersion, "status": readPanelUpgrade()})
}

// Extract only the explicitly supported release layout, without symlinks or
// special files. Limit decompressed bytes independently of the upload size.
func extractPanelUpgrade(r io.Reader, dir string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(io.LimitReader(gz, upgradeMaxExpanded+1))
	seen := map[string]bool{}
	var total int64
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(strings.TrimPrefix(h.Name, "./"), "/")
		if name == "" || name == "." {
			if h.Typeflag != tar.TypeDir {
				return errors.New("invalid root entry")
			}
			continue
		}
		if path.Clean(name) != name || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || (name != "master" && name != "dist" && !strings.HasPrefix(name, "dist/")) {
			return fmt.Errorf("unsupported release entry: %s", h.Name)
		}
		if seen[name] {
			return fmt.Errorf("duplicate entry: %s", name)
		}
		seen[name] = true
		dest := filepath.Join(dir, filepath.FromSlash(name))
		switch h.Typeflag {
		case tar.TypeDir:
			if name == "master" {
				return errors.New("master must be a file")
			}
			if err := os.MkdirAll(dest, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if name == "dist" || h.Size < 0 || h.Size > upgradeMaxExpanded-total {
				return errors.New("release exceeds expanded size limit")
			}
			total += h.Size
			if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
				return err
			}
			mode := os.FileMode(0644)
			if name == "master" {
				mode = 0755
			}
			f, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err != nil {
				return err
			}
			_, err = io.CopyN(f, tr, h.Size)
			closeErr := f.Close()
			if err != nil {
				return err
			}
			if closeErr != nil {
				return closeErr
			}
		default:
			return fmt.Errorf("unsupported archive entry type: %s", name)
		}
	}
	if !statDir(filepath.Join(dir, "dist")) {
		return errors.New("release missing dist/index.html")
	}
	return nil
}

func validateUpgradeBinary(filename string) error {
	f, err := elf.Open(filename)
	if err != nil {
		return fmt.Errorf("invalid Linux ELF: %w", err)
	}
	defer f.Close()
	machine := map[string]elf.Machine{"amd64": elf.EM_X86_64, "arm64": elf.EM_AARCH64}[runtime.GOARCH]
	if machine == 0 || f.Machine != machine || (f.Type != elf.ET_EXEC && f.Type != elf.ET_DYN) {
		return errors.New("release executable architecture does not match Master")
	}
	return nil
}

func panelHealth(base, version string) error {
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(base + "/readyz")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var ready struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&ready) != nil || !ready.OK || ready.Version != version {
		return fmt.Errorf("health or version check failed (expected %s)", version)
	}
	return nil
}

func (a *App) handlePanelUpgrade(c *gin.Context) {
	a.migrationMu.Lock()
	defer a.migrationMu.Unlock()
	if upgradeBusy() || migrationInProgress(readMigrationStatus(migrationRoot).Phase) {
		c.JSON(409, gin.H{"error": "已有面板升级或迁移任务"})
		return
	}
	base, err := a.panelUpgradeHealthURL()
	if err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	version := strings.TrimSpace(c.GetHeader("X-Panel-Version"))
	if len(version) > 32 || !versionOlderThan(MasterVersion, version) || !validUpgradeVersion(version) {
		c.JSON(400, gin.H{"error": "请输入高于当前版本的 x.y.z 版本号"})
		return
	}
	expected := strings.ToLower(c.GetHeader("X-Archive-SHA256"))
	if hash, err := hex.DecodeString(expected); err != nil || len(hash) != 32 {
		c.JSON(400, gin.H{"error": "需要发布包 SHA256"})
		return
	}
	if err := panelHealth(base, MasterVersion); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if err := migrationCommand(c.Request.Context(), "systemctl", "is-active", "--quiet", migrationService); err != nil {
		c.JSON(400, gin.H{"error": "Master systemd 服务未运行"})
		return
	}
	if _, err := os.Stat(filepath.Join(a.Cfg.DataDir, pendingRestoreName)); !os.IsNotExist(err) {
		c.JSON(409, gin.H{"error": "存在待恢复数据库"})
		return
	}
	id := uuid.NewString()
	dir := filepath.Join(upgradeRoot(), id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	accepted := false
	defer func() {
		if !accepted {
			_ = os.RemoveAll(dir)
		}
	}()
	archive, err := os.OpenFile(filepath.Join(dir, "release.tar.gz"), os.O_CREATE|os.O_RDWR|os.O_EXCL, 0600)
	if err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	defer archive.Close()
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(archive, h), http.MaxBytesReader(c.Writer, c.Request.Body, upgradeMaxPackage))
	if err != nil || hex.EncodeToString(h.Sum(nil)) != expected {
		c.JSON(400, gin.H{"error": "发布包超过 64 MiB 或 SHA256 校验失败"})
		return
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	if err := extractPanelUpgrade(archive, dir); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	if err := validateUpgradeBinary(filepath.Join(dir, "master")); err != nil {
		c.JSON(400, gin.H{"error": err.Error()})
		return
	}
	spec := panelUpgradeSpec{ID: id, Version: version, HealthURL: base, SHA256: expected}
	if err := spec.status("preparing", "正在创建数据库快照并准备升级"); err != nil {
		c.JSON(500, gin.H{"error": err.Error()})
		return
	}
	accepted = true
	go a.preparePanelUpgrade(spec, dir)
	c.JSON(202, readPanelUpgrade())
}

func validUpgradeVersion(v string) bool {
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if len(p) == 0 || len(p) > 6 {
			return false
		}
		for _, r := range p {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

func migrationInProgress(phase string) bool {
	switch phase {
	case "preparing", "waiting_dns", "transferring", "activating", "needs_attention":
		return true
	}
	return false
}

func (a *App) preparePanelUpgrade(spec panelUpgradeSpec, dir string) {
	err := func() error {
		backupMu.Lock()
		defer backupMu.Unlock()
		if _, err := os.Stat(filepath.Join(a.Cfg.DataDir, pendingRestoreName)); !os.IsNotExist(err) {
			return errors.New("存在待恢复数据库")
		}
		backup, err := a.createSnapshotLocked(false)
		if err != nil {
			return err
		}
		spec.Backup = backup.Filename
		if err := validateSnapshot(filepath.Join(a.backupDir(), backup.Filename)); err != nil {
			return err
		}
		if err := writeMigrationJSON(filepath.Join(dir, "spec.json"), spec); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return migrationCommand(ctx, "systemd-run", "--unit=panel-upgrade-"+spec.ID, "--collect", migrationRoot+"/master", "panel-upgrade", filepath.Join(dir, "spec.json"))
	}()
	if err != nil {
		_ = spec.status("failed", err.Error())
	}
}

// RunPanelUpgrade executes outside the Master service cgroup, so its rollback
// remains available while the main process is being replaced.
func RunPanelUpgrade(specFile string) error {
	raw, err := os.ReadFile(specFile)
	if err != nil {
		return err
	}
	var spec panelUpgradeSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return err
	}
	dir := filepath.Dir(specFile)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := spec.status("restarting", "正在替换 Master 与前端"); err != nil {
		return err
	}
	oldMaster := filepath.Join(dir, "master.before")
	oldDist := filepath.Join(dir, "dist.before")
	liveMaster := migrationRoot + "/master"
	liveDist := migrationRoot + "/web/dist"
	masterChanged, distMoved, distChanged := false, false, false
	oldVersion := MasterVersion
	upgradeErr := func() error {
		if err := migrationCommand(ctx, "cp", "-p", liveMaster, oldMaster); err != nil {
			return err
		}
		if err := os.Rename(liveDist, oldDist); err != nil {
			return err
		}
		distMoved = true
		if err := os.Rename(filepath.Join(dir, "dist"), liveDist); err != nil {
			return err
		}
		distChanged = true
		if err := os.Rename(filepath.Join(dir, "master"), liveMaster); err != nil {
			return err
		}
		masterChanged = true
		if err := migrationCommand(ctx, "systemctl", "restart", migrationService); err != nil {
			return err
		}
		for i := 0; i < 30; i++ {
			if err := panelHealth(spec.HealthURL, spec.Version); err == nil {
				return nil
			}
			time.Sleep(time.Second)
		}
		return errors.New("新版本未通过健康检查")
	}()
	if upgradeErr == nil {
		return spec.status("completed", "升级完成，原程序与数据库快照已保留")
	}
	_ = spec.status("rolling_back", upgradeErr.Error())
	rollbackErr := func() error {
		if masterChanged {
			if err := os.Rename(oldMaster, liveMaster); err != nil {
				return err
			}
		}
		if distChanged {
			if err := os.Rename(liveDist, filepath.Join(dir, "dist.failed")); err != nil {
				return err
			}
		}
		if distMoved {
			if err := os.Rename(oldDist, liveDist); err != nil {
				return err
			}
		}
		if err := migrationCommand(ctx, "systemctl", "restart", migrationService); err != nil {
			return err
		}
		for i := 0; i < 30; i++ {
			if err := panelHealth(spec.HealthURL, oldVersion); err == nil {
				return nil
			}
			time.Sleep(time.Second)
		}
		return errors.New("旧版本未通过健康检查")
	}()
	if rollbackErr != nil {
		_ = spec.status("needs_attention", upgradeErr.Error()+"；回滚："+rollbackErr.Error())
		return rollbackErr
	}
	return spec.status("rolled_back", "升级失败，已恢复原程序及前端；数据库快照仍保留："+upgradeErr.Error())
}
