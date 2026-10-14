package master

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/shirou/gopsutil/v3/disk"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// MaintenanceConfig is intentionally independent of Settings. Outbound channels are opt-in.
type MaintenanceConfig struct {
	ID                uint    `gorm:"primaryKey" json:"-"`
	AutoBackupEnabled bool    `json:"auto_backup_enabled"`
	BackupTime        string  `json:"backup_time"`
	BackupKeep        int     `json:"backup_keep"`
	LastBackupDay     string  `json:"last_backup_day"`
	WebhookEnabled    bool    `json:"webhook_enabled"`
	WebhookURL        string  `json:"-"`
	TelegramEnabled   bool    `json:"telegram_enabled"`
	TelegramToken     string  `json:"-"`
	TelegramChatID    string  `json:"-"`
	CertWarnDays      int     `json:"cert_warn_days"`
	MasterDiskWarn    float64 `json:"master_disk_warn"`
	// Offsite 异地备份：自动快照成功后用 rclone 推送副本到远端存储。
	// Target 形如 rclone 远端 "b2:panel-backups" 或本机另一块盘 "/mnt/nas/panel"。
	OffsiteEnabled bool       `json:"offsite_enabled"`
	OffsiteTarget  string     `json:"-"`
	LastOffsiteAt  *time.Time `json:"-"`
	LastOffsiteOk  bool       `json:"-"`
}

// Ownership is recorded only after this module successfully creates an automatic snapshot.
type MaintenanceBackup struct {
	BackupID  uint `gorm:"primaryKey"`
	Filename  string
	CreatedAt time.Time
}

type MaintenanceNotification struct {
	ID          uint      `gorm:"primaryKey" json:"id"`
	EventID     uint      `json:"event_id"`
	Channel     string    `json:"channel"`
	EventStatus string    `json:"event_status"`
	Success     bool      `json:"success"`
	CreatedAt   time.Time `json:"created_at"`
}

type maintenanceRuntime struct{ certPath string }

var maintenanceApps sync.Map // *App -> maintenanceRuntime; no changes to shared App required
var maintenanceSettingsMu sync.Mutex

// InitMaintenance migrates only this module. Call once after NewApp, before StartJanitor.
// It neither sends notifications nor creates snapshots.
func (a *App) InitMaintenance(tlsCertPath string) error {
	if err := a.DB.AutoMigrate(&MaintenanceConfig{}, &MaintenanceBackup{}, &MaintenanceNotification{}); err != nil {
		return err
	}
	s := defaultMaintenance()
	if err := a.DB.Where("id = ?", 1).FirstOrCreate(&s).Error; err != nil {
		return err
	}
	maintenanceApps.Store(a, maintenanceRuntime{certPath: tlsCertPath})
	return nil
}

func defaultMaintenance() MaintenanceConfig {
	return MaintenanceConfig{ID: 1, BackupTime: "03:00", BackupKeep: 7, CertWarnDays: 30, MasterDiskWarn: 90}
}
func (a *App) maintenanceConfig() (MaintenanceConfig, error) {
	s := defaultMaintenance()
	if _, ok := maintenanceApps.Load(a); !ok {
		return s, errors.New("maintenance not initialized")
	}
	err := a.DB.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).First(&s, 1).Error
	return s, err
}

// RegisterMaintenanceRoutes must receive the authenticated /api/v1 group.
func (a *App) RegisterMaintenanceRoutes(rg *gin.RouterGroup) {
	rg.GET("/maintenance", a.handleGetMaintenance)
	rg.PUT("/maintenance", a.handlePutMaintenance)
	rg.GET("/maintenance/notifications", func(c *gin.Context) {
		var rows []MaintenanceNotification
		if err := a.DB.Order("id desc").Limit(100).Find(&rows).Error; err != nil {
			c.JSON(500, gin.H{"error": "notification log unavailable"})
			return
		}
		c.JSON(200, gin.H{"items": rows})
	})
}

func (a *App) maintenanceView(s MaintenanceConfig) gin.H {
	rt, _ := maintenanceApps.Load(a)
	path := ""
	if r, ok := rt.(maintenanceRuntime); ok {
		path = r.certPath
	}
	return gin.H{"config": s, "webhook_configured": s.WebhookURL != "", "telegram_token_configured": s.TelegramToken != "", "telegram_chat_configured": s.TelegramChatID != "",
		"offsite_configured": s.OffsiteTarget != "", "offsite_last_at": s.LastOffsiteAt, "offsite_last_ok": s.LastOffsiteOk, "offsite_available": rcloneAvailable(),
		"timezone": time.Now().Location().String(), "status": a.maintenanceStatus(path)}
}
func (a *App) handleGetMaintenance(c *gin.Context) {
	s, err := a.maintenanceConfig()
	if err != nil {
		c.JSON(503, gin.H{"error": "maintenance unavailable"})
		return
	}
	c.JSON(200, a.maintenanceView(s))
}
func (a *App) handlePutMaintenance(c *gin.Context) {
	var in struct {
		MaintenanceConfig
		WebhookURL         string `json:"webhook_url"`
		TelegramToken      string `json:"telegram_token"`
		TelegramChatID     string `json:"telegram_chat_id"`
		OffsiteTarget      string `json:"offsite_target"`
		ClearWebhook       bool   `json:"clear_webhook"`
		ClearTelegramToken bool   `json:"clear_telegram_token"`
		ClearTelegramChat  bool   `json:"clear_telegram_chat"`
		ClearOffsiteTarget bool   `json:"clear_offsite_target"`
	}
	if c.ShouldBindJSON(&in) != nil {
		c.JSON(400, gin.H{"error": "invalid settings"})
		return
	}
	if t, err := time.Parse("15:04", in.BackupTime); err != nil || t.Format("15:04") != in.BackupTime || in.BackupKeep < 1 || in.BackupKeep > 365 || in.CertWarnDays < 1 || in.CertWarnDays > 365 || in.MasterDiskWarn < 1 || in.MasterDiskWarn > 100 {
		c.JSON(400, gin.H{"error": "time must be HH:MM; retention/days 1–365; disk threshold 1–100"})
		return
	}
	maintenanceSettingsMu.Lock()
	defer maintenanceSettingsMu.Unlock()
	s, err := a.maintenanceConfig()
	if err != nil {
		c.JSON(503, gin.H{"error": "maintenance unavailable"})
		return
	}
	s.AutoBackupEnabled, s.BackupTime, s.BackupKeep = in.AutoBackupEnabled, in.BackupTime, in.BackupKeep
	s.WebhookEnabled, s.TelegramEnabled = in.WebhookEnabled, in.TelegramEnabled
	s.CertWarnDays, s.MasterDiskWarn = in.CertWarnDays, in.MasterDiskWarn
	s.OffsiteEnabled = in.OffsiteEnabled
	// Empty means unchanged; clearing is always explicit. No mask is ever returned.
	if in.ClearOffsiteTarget {
		s.OffsiteTarget = ""
	} else if strings.TrimSpace(in.OffsiteTarget) != "" {
		s.OffsiteTarget = strings.TrimSpace(in.OffsiteTarget)
	}
	if s.OffsiteEnabled {
		if err := validateOffsiteTarget(s.OffsiteTarget); err != nil {
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}
		if !rcloneAvailable() {
			c.JSON(400, gin.H{"error": "rclone not installed on master host; install rclone and configure its remote first"})
			return
		}
	}
	if in.ClearWebhook {
		s.WebhookURL = ""
	} else if strings.TrimSpace(in.WebhookURL) != "" {
		s.WebhookURL = strings.TrimSpace(in.WebhookURL)
	}
	if in.ClearTelegramToken {
		s.TelegramToken = ""
	} else if strings.TrimSpace(in.TelegramToken) != "" {
		s.TelegramToken = strings.TrimSpace(in.TelegramToken)
	}
	if in.ClearTelegramChat {
		s.TelegramChatID = ""
	} else if strings.TrimSpace(in.TelegramChatID) != "" {
		s.TelegramChatID = strings.TrimSpace(in.TelegramChatID)
	}
	if s.WebhookURL != "" {
		// 复用严格校验：阻止 http://127.0.0.1 / 169.254.169.254 / RFC1918 内网
		// 探测面（之前的 scheme 校验放行这些；严格校验本应复用 Settings 同款）。
		if err := validateWebhookURL(s.WebhookURL); err != nil {
			c.JSON(400, gin.H{"error": "invalid or internal webhook URL"})
			return
		}
	}
	if strings.ContainsAny(s.TelegramToken, "/?# \r\n") || len(s.TelegramToken) > 256 || len(s.TelegramChatID) > 128 || len(s.WebhookURL) > 2048 {
		c.JSON(400, gin.H{"error": "invalid notification credentials"})
		return
	}
	if (s.WebhookEnabled && s.WebhookURL == "") || (s.TelegramEnabled && (s.TelegramToken == "" || s.TelegramChatID == "")) {
		c.JSON(400, gin.H{"error": "enabled channel requires credentials"})
		return
	}
	// Suppress SQL logging: failed queries must not print credentials.
	if err := a.DB.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).Save(&s).Error; err != nil {
		c.JSON(500, gin.H{"error": "save failed"})
		return
	}
	c.JSON(200, a.maintenanceView(s))
}

type MaintenanceStatus struct {
	CertPath    string     `json:"cert_path"`
	CertState   string     `json:"cert_state"`
	CertExpires *time.Time `json:"cert_expires"`
	CertDays    int        `json:"cert_days"`
	DiskPath    string     `json:"disk_path"`
	DiskPercent *float64   `json:"disk_percent"`
}

func (a *App) maintenanceStatus(path string) MaintenanceStatus {
	s := MaintenanceStatus{CertPath: path, CertState: "not_configured", DiskPath: a.Cfg.DataDir}
	if u, err := disk.Usage(a.Cfg.DataDir); err == nil {
		s.DiskPercent = &u.UsedPercent
	}
	if path == "" {
		return s
	}
	s.CertState = "unreadable"
	raw, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	s.CertState = "invalid"
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		return s
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return s
	}
	s.CertExpires = &cert.NotAfter
	s.CertDays = int(time.Until(cert.NotAfter).Hours() / 24)
	s.CertState = "valid"
	if time.Now().Before(cert.NotBefore) {
		s.CertState = "not_yet_valid"
	} else if time.Now().After(cert.NotAfter) {
		s.CertState = "expired"
	}
	return s
}

// CheckMaintenance performs local, read-only health checks and the opt-in daily snapshot.
// No certificate issuance, renewal, private-key reading, or network probing is performed.
func (a *App) CheckMaintenance(tlsCertPath string) {
	cfg, err := a.maintenanceConfig()
	if err != nil {
		return
	}
	if err := a.autoBackupOnce(time.Now()); err != nil {
		logHub("maintenance snapshot failed")
	}
	s := a.maintenanceStatus(tlsCertPath)
	if s.DiskPercent != nil {
		a.threshold("master_disk", "master", *s.DiskPercent, cfg.MasterDiskWarn, "Master 数据磁盘 %.0f%% ≥ %.0f%%", 1)
	}
	if tlsCertPath != "" {
		if s.CertState != "valid" || s.CertDays <= cfg.CertWarnDays {
			a.fireAlert("master", "tls_cert", "Master TLS 证书即将过期、无效或无法读取", float64(s.CertDays))
		} else {
			a.resolveAlert("master", "tls_cert")
		}
	}
}

func (a *App) autoBackupOnce(now time.Time) error {
	backupMu.Lock()
	maintenanceSettingsMu.Lock()
	cfg, err := a.maintenanceConfig()
	if err != nil {
		backupMu.Unlock()
		maintenanceSettingsMu.Unlock()
		return err
	}
	day := now.Format("2006-01-02")
	if !cfg.AutoBackupEnabled || cfg.LastBackupDay >= day || now.Format("15:04") < cfg.BackupTime {
		backupMu.Unlock()
		maintenanceSettingsMu.Unlock()
		return nil
	}
	snap, err := a.createSnapshotLocked(true)
	if err != nil {
		backupMu.Unlock()
		maintenanceSettingsMu.Unlock()
		return err
	}
	if err := a.DB.Model(&MaintenanceConfig{}).Where("id = 1").Update("last_backup_day", day).Error; err != nil {
		backupMu.Unlock()
		maintenanceSettingsMu.Unlock()
		return err
	}
	if err := a.pruneAutoBackupsLocked(cfg.BackupKeep); err != nil {
		backupMu.Unlock()
		maintenanceSettingsMu.Unlock()
		return err
	}
	offsiteTarget := cfg.OffsiteTarget
	offsiteEnabled := cfg.OffsiteEnabled && offsiteTarget != ""
	snapFile := snap.Filename
	backupMu.Unlock()
	maintenanceSettingsMu.Unlock()
	// rclone 外推可能长达 10 分钟，绝不能占着 backupMu——否则全站备份
	// 下载/删除/恢复接口都在 Lock() 上等。快照已落定后才做，与本地链分离。
	if offsiteEnabled {
		p := filepath.Join(a.backupDir(), snapFile)
		ok := offsitePush(p, offsiteTarget)
		now := time.Now()
		if err := a.DB.Model(&MaintenanceConfig{}).Where("id = 1").Updates(map[string]any{"last_offsite_at": now, "last_offsite_ok": ok}).Error; err != nil {
			logHub("offsite status persist failed: " + err.Error())
		}
		if !ok {
			return errors.New("offsite push failed: " + snapFile)
		}
	}
	return nil
}

// offsiteTargetRe rclone 远端/本地路径字符集：remote:bucket/path 或 /abs/dir。
var offsiteTargetRe = regexp.MustCompile(`^[A-Za-z0-9/][A-Za-z0-9._/:-]{0,200}$`)

// validateOffsiteTarget 目标白名单：字符集收紧、禁 .. 穿越、长度上限。
// 实际执行走 exec 参数数组不经 shell，这里再兜一道底。
func validateOffsiteTarget(target string) error {
	if target == "" {
		return errors.New("offsite target required (e.g. b2:panel-backups or /mnt/nas/panel)")
	}
	if strings.Contains(target, "..") || !offsiteTargetRe.MatchString(target) {
		return errors.New("offsite target: want rclone remote:path or absolute dir, charset [A-Za-z0-9._/:-]")
	}
	return nil
}

// rcloneAvailable Master 主机上是否装了 rclone（开启离站推送的前置条件）。
func rcloneAvailable() bool {
	_, err := exec.LookPath("rclone")
	return err == nil
}

// offsitePush rclone copy 单文件到远端；10 分钟熔断，不重试（等下一次自动快照）。
// 返回布尔而非 error：调用方只记录成败，不把远端细节带回 API。
func offsitePush(path, target string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "rclone", "copy", path, target).CombinedOutput()
	if err != nil {
		logHub("offsite push failed: " + err.Error() + " (" + strings.TrimSpace(string(out)) + ")")
		return false
	}
	return true
}

func (a *App) pruneAutoBackupsLocked(keep int) error {
	if keep < 1 {
		return errors.New("invalid retention")
	}
	var owned []MaintenanceBackup
	if err := a.DB.Order("created_at desc, backup_id desc").Find(&owned).Error; err != nil {
		return err
	}
	for i, o := range owned {
		if i < keep {
			continue
		}
		var b Backup
		if err := a.DB.Where("id = ? AND filename = ? AND version = ?", o.BackupID, o.Filename, autoBackupVersion).First(&b).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				continue
			}
			return err
		}
		if !strings.HasPrefix(b.Filename, "maintenance-auto-") {
			continue
		}
		if err := a.deleteSnapshotLocked(b); err != nil {
			return err
		}
	}
	return nil
}
