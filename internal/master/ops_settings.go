package master

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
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
	BarkEnabled       bool    `json:"bark_enabled"`
	BarkURL           string  `json:"-"`
	FeishuEnabled     bool    `json:"feishu_enabled"`
	FeishuURL         string  `json:"-"`
	WecomEnabled      bool    `json:"wecom_enabled"`
	WecomURL          string  `json:"-"`
	CertWarnDays      int     `json:"cert_warn_days"`
	MasterDiskWarn    float64 `json:"master_disk_warn"`
	// Offsite 异地备份：自动快照成功后用 rclone 推送副本到远端存储。
	// Target 形如 rclone 远端 "b2:panel-backups" 或本机另一块盘 "/mnt/nas/panel"。
	OffsiteEnabled      bool       `json:"offsite_enabled"`
	OffsiteTarget       string     `json:"-"`
	LastOffsiteAt       *time.Time `json:"-"`
	LastOffsiteOk       bool       `json:"-"`
	LastOffsiteBackupID uint       `json:"-"`
	LastOffsiteTarget   string     `json:"-"`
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

// Offsite transfers must not overlap, but must not hold backupMu for minutes.
var offsiteAttemptMu sync.Mutex

const offsiteRetryInterval = 30 * time.Minute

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
	a.cleanupStaleOffsitePins()
	return nil
}

func defaultMaintenance() MaintenanceConfig {
	return MaintenanceConfig{ID: 1, BackupTime: "03:00", BackupKeep: 3, CertWarnDays: 30, MasterDiskWarn: 90}
}
func (a *App) maintenanceConfig() (MaintenanceConfig, error) {
	s := defaultMaintenance()
	if _, ok := maintenanceApps.Load(a); !ok {
		return s, errors.New("maintenance not initialized")
	}
	err := a.DB.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).First(&s, 1).Error
	return s, err
}

// maintenanceCfgCacheTTL 通知/巡检路径的配置读缓存窗口。极短（2s）：绕过
// handler 直接改库（测试或运维脚本）最多延迟 2s 可见，且写路径立即失效。
const maintenanceCfgCacheTTL = 2 * time.Second

// maintenanceCfgCache 基于 atomic.Pointer 的单条读缓存：命中时零 DB 开销，
// 失效用 Store(nil)，读失败（BUSY/损坏）绝不缓存错误前的旧值。
type maintenanceCfgCache struct {
	mu  sync.Mutex
	ptr atomic.Pointer[MaintenanceConfig]
	at  time.Time
}

var maintenanceCfgCaches sync.Map // *App -> *maintenanceCfgCache

// maintenanceConfigCached 短 TTL 读缓存，仅供对时效不敏感的调用方
// （janitor 健康检查、离站重试）复用。通知路径 webhook() 每次走
// maintenanceConfig() 实时读：测试直接改 DB 后立即触发通知必须立刻生效。
func (a *App) maintenanceConfigCached() (MaintenanceConfig, error) {
	p, _ := maintenanceCfgCaches.LoadOrStore(a, &maintenanceCfgCache{})
	c := p.(*maintenanceCfgCache)
	c.mu.Lock()
	defer c.mu.Unlock()
	if s := c.ptr.Load(); s != nil && time.Since(c.at) < maintenanceCfgCacheTTL {
		return *s, nil
	}
	s, err := a.maintenanceConfig()
	if err != nil {
		return s, err
	}
	c.ptr.Store(&s)
	c.at = time.Now()
	return s, nil
}

// invalidateMaintenanceCfgCache 写路径（PUT /maintenance、自动快照落库、
// 离站结果落库）之后调用，立即清空缓存。
func (a *App) invalidateMaintenanceCfgCache() {
	if p, ok := maintenanceCfgCaches.Load(a); ok {
		p.(*maintenanceCfgCache).ptr.Store(nil)
	}
}

// RegisterMaintenanceRoutes must receive the authenticated /api/v1 group.
func (a *App) RegisterMaintenanceRoutes(rg *gin.RouterGroup) {
	rg.GET("/maintenance", a.handleGetMaintenance)
	rg.PUT("/maintenance", a.handlePutMaintenance)
	rg.POST("/maintenance/test-notify", a.handleTestMaintenanceNotify)
	rg.GET("/maintenance/notifications", func(c *gin.Context) {
		var rows []MaintenanceNotification
		if err := a.DB.Order("id desc").Limit(100).Find(&rows).Error; err != nil {
			c.JSON(500, gin.H{"error": "notification log unavailable"})
			return
		}
		c.JSON(200, gin.H{"items": rows})
	})
}

// handleTestMaintenanceNotify 触发一次测试通知，验证通道连通性。
func (a *App) handleTestMaintenanceNotify(c *gin.Context) {
	var in struct {
		Channel string `json:"channel"`
	}
	_ = c.ShouldBindJSON(&in)
	channel := strings.TrimSpace(in.Channel)
	if channel == "" {
		channel = "all"
	}
	cfg, err := a.maintenanceConfig()
	if err != nil {
		c.JSON(503, gin.H{"error": "maintenance unavailable"})
		return
	}
	now := time.Now()
	testEv := AlertEvent{
		ID:        999999,
		ServerID:  "master-test",
		Kind:      "test_channel",
		Message:   "【连通性测试】服务器管理面板通知通道已成功接入并正常工作！",
		Status:    "firing",
		CreatedAt: now,
	}
	body, _ := json.Marshal(map[string]any{
		"event_id": testEv.ID, "server_id": testEv.ServerID, "kind": testEv.Kind, "message": testEv.Message,
		"status": testEv.Status, "created_at": testEv.CreatedAt, "ts": now.Unix(),
	})

	sent := 0
	failed := 0
	type notifyResult struct {
		Channel string `json:"channel"`
		OK      bool   `json:"ok"`
		Error   string `json:"error,omitempty"`
	}
	results := make([]notifyResult, 0, 6)
	// 每条通道独立执行：spawn 一个测试专用 AlertEvent，读取通知日志中
	// event_id=999999 且 channel 匹配的最新一条作为真实投递回执，不再盲目 sent++。
	testEventID := testEv.ID
	notifyOK := func(ch string) bool {
		var row MaintenanceNotification
		err := a.DB.Where("event_id = ? AND channel = ?", testEventID, ch).Order("id desc").First(&row).Error
		return err == nil && row.Success
	}
	run := func(ch string, deliver func()) {
		deliver()
		ok := notifyOK(ch)
		r := notifyResult{Channel: ch, OK: ok}
		if !ok {
			r.Error = "delivery failed; check channel configuration and logs"
			failed++
		} else {
			sent++
		}
		results = append(results, r)
	}

	if (channel == "all" || channel == "webhook") && cfg.WebhookEnabled && cfg.WebhookURL != "" {
		run("webhook", func() { a.sendMaintenanceNotification(testEv, "webhook", cfg.WebhookURL, body, cfg) })
	}
	if (channel == "all" || channel == "telegram") && cfg.TelegramEnabled && cfg.TelegramToken != "" && cfg.TelegramChatID != "" {
		run("telegram", func() {
			text := fmt.Sprintf("[%s] %s / %s\n%s\n%s", testEv.Status, testEv.ServerID, testEv.Kind, testEv.Message, now.Format(time.RFC3339))
			payload, _ := json.Marshal(map[string]any{"chat_id": cfg.TelegramChatID, "text": text})
			a.sendMaintenanceNotification(testEv, "telegram", "https://api.telegram.org/bot"+cfg.TelegramToken+"/sendMessage", payload, cfg)
		})
	}
	if (channel == "all" || channel == "bark") && cfg.BarkEnabled && cfg.BarkURL != "" {
		run("bark", func() {
			barkPayload, _ := json.Marshal(map[string]any{
				"title": "【服务器面板】通道测试",
				"body":  fmt.Sprintf("%s (%s)", testEv.Message, now.Format("15:04:05")),
				"group": "server-panel",
			})
			a.sendMaintenanceNotification(testEv, "bark", cfg.BarkURL, barkPayload, cfg)
		})
	}
	if (channel == "all" || channel == "feishu") && cfg.FeishuEnabled && cfg.FeishuURL != "" {
		run("feishu", func() {
			feishuPayload, _ := json.Marshal(map[string]any{
				"msg_type": "text",
				"content":  map[string]any{"text": fmt.Sprintf("【服务器管理面板·通道测试】\n状态: 正常\n详情: %s\n时间: %s", testEv.Message, now.Format("2006-01-02 15:04:05"))},
			})
			a.sendMaintenanceNotification(testEv, "feishu", cfg.FeishuURL, feishuPayload, cfg)
		})
	}
	if (channel == "all" || channel == "wecom") && cfg.WecomEnabled && cfg.WecomURL != "" {
		run("wecom", func() {
			wecomPayload, _ := json.Marshal(map[string]any{
				"msgtype": "text",
				"text":    map[string]any{"content": fmt.Sprintf("【服务器管理面板·通道测试】\n状态: 正常\n详情: %s\n时间: %s", testEv.Message, now.Format("2006-01-02 15:04:05"))},
			})
			a.sendMaintenanceNotification(testEv, "wecom", cfg.WecomURL, wecomPayload, cfg)
		})
	}
	// SMTP 通道走全局 Settings 配置：与告警邮件同款有效性判定。
	if s := a.loadSettings(); (channel == "all" || channel == "smtp") && s.SmtpHost != "" && s.NotifyMail != "" && s.SmtpPass != "" {
		run("smtp", func() {
			msg := []byte("From: " + s.SmtpFrom + "\r\n" +
				"To: " + s.NotifyMail + "\r\n" +
				"Subject: 面板通知通道测试\r\n" +
				"Content-Type: text/plain; charset=utf-8\r\n\r\n" +
				"这是一封测试邮件，说明 SMTP 告警通道已成功接入。\n")
			ok := sendMail(s, s.NotifyMail, msg) == nil
			if err := retrySQLiteWrite(func() error {
				return a.DB.Create(&MaintenanceNotification{EventID: testEv.ID, Channel: "smtp", EventStatus: testEv.Status, Success: ok, CreatedAt: time.Now()}).Error
			}); err != nil {
				logHub("notification log persist fail: " + err.Error())
			}
		})
	}
	if len(results) == 0 {
		c.JSON(400, gin.H{"error": "未启用任何通知通道或未配置对应地址，请先配置并启用通道", "sent": 0, "failed": 0, "results": []notifyResult{}})
		return
	}
	ok := sent > 0 && failed == 0
	c.JSON(200, gin.H{"ok": ok, "sent": sent, "failed": failed, "results": results,
		"message": fmt.Sprintf("测试通知已投递：成功 %d 条，失败 %d 条，请在接收端检查", sent, failed)})
}

func (a *App) maintenanceView(s MaintenanceConfig) gin.H {
	rt, _ := maintenanceApps.Load(a)
	path := ""
	if r, ok := rt.(maintenanceRuntime); ok {
		path = r.certPath
	}
	return gin.H{"config": s, "webhook_configured": s.WebhookURL != "", "telegram_token_configured": s.TelegramToken != "", "telegram_chat_configured": s.TelegramChatID != "",
		"bark_configured": s.BarkURL != "", "feishu_configured": s.FeishuURL != "", "wecom_configured": s.WecomURL != "",
		"offsite_configured": s.OffsiteTarget != "", "offsite_last_at": s.LastOffsiteAt, "offsite_last_ok": s.LastOffsiteOk, "offsite_available": rcloneAvailable(),
		"offsite_remote_ready": offsiteRemoteReady(s.OffsiteTarget),
		"timezone":             time.Now().Location().String(), "status": a.maintenanceStatus(path)}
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
		BarkURL            string `json:"bark_url"`
		FeishuURL          string `json:"feishu_url"`
		WecomURL           string `json:"wecom_url"`
		OffsiteTarget      string `json:"offsite_target"`
		ClearWebhook       bool   `json:"clear_webhook"`
		ClearTelegramToken bool   `json:"clear_telegram_token"`
		ClearTelegramChat  bool   `json:"clear_telegram_chat"`
		ClearBark          bool   `json:"clear_bark"`
		ClearFeishu        bool   `json:"clear_feishu"`
		ClearWecom         bool   `json:"clear_wecom"`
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
	previousOffsiteEnabled, previousOffsiteTarget := s.OffsiteEnabled, s.OffsiteTarget
	s.AutoBackupEnabled, s.BackupTime, s.BackupKeep = in.AutoBackupEnabled, in.BackupTime, in.BackupKeep
	s.WebhookEnabled, s.TelegramEnabled = in.WebhookEnabled, in.TelegramEnabled
	s.BarkEnabled, s.FeishuEnabled, s.WecomEnabled = in.BarkEnabled, in.FeishuEnabled, in.WecomEnabled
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
		// Allow unrelated maintenance settings to be saved when an existing
		// offsite destination becomes unavailable. Revalidate on enabling or
		// changing it, without silently disabling the existing configuration.
		if offsiteReadinessRequired(previousOffsiteEnabled, previousOffsiteTarget, s.OffsiteEnabled, s.OffsiteTarget) && !offsiteRemoteReady(s.OffsiteTarget) {
			c.JSON(400, gin.H{"error": "offsite destination not ready: configure the named rclone remote on the master host first"})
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
	if in.ClearBark {
		s.BarkURL = ""
	} else if strings.TrimSpace(in.BarkURL) != "" {
		s.BarkURL = strings.TrimSpace(in.BarkURL)
	}
	if in.ClearFeishu {
		s.FeishuURL = ""
	} else if strings.TrimSpace(in.FeishuURL) != "" {
		s.FeishuURL = strings.TrimSpace(in.FeishuURL)
	}
	if in.ClearWecom {
		s.WecomURL = ""
	} else if strings.TrimSpace(in.WecomURL) != "" {
		s.WecomURL = strings.TrimSpace(in.WecomURL)
	}
	if s.WebhookURL != "" {
		// 复用严格校验：阻止 http://127.0.0.1 / 169.254.169.254 / RFC1918 内网
		// 探测面（之前的 scheme 校验放行这些；严格校验本应复用 Settings 同款）。
		if err := validateWebhookURL(s.WebhookURL); err != nil {
			c.JSON(400, gin.H{"error": "invalid or internal webhook URL"})
			return
		}
	}
	if s.BarkURL != "" {
		if err := validateWebhookURL(s.BarkURL); err != nil {
			c.JSON(400, gin.H{"error": "invalid bark URL"})
			return
		}
	}
	if s.FeishuURL != "" {
		if err := validateWebhookURL(s.FeishuURL); err != nil {
			c.JSON(400, gin.H{"error": "invalid feishu URL"})
			return
		}
	}
	if s.WecomURL != "" {
		if err := validateWebhookURL(s.WecomURL); err != nil {
			c.JSON(400, gin.H{"error": "invalid wecom URL"})
			return
		}
	}
	if strings.ContainsAny(s.TelegramToken, "/?# \r\n") || len(s.TelegramToken) > 256 || len(s.TelegramChatID) > 128 || len(s.WebhookURL) > 2048 {
		c.JSON(400, gin.H{"error": "invalid notification credentials"})
		return
	}
	if (s.WebhookEnabled && s.WebhookURL == "") || (s.TelegramEnabled && (s.TelegramToken == "" || s.TelegramChatID == "")) ||
		(s.BarkEnabled && s.BarkURL == "") || (s.FeishuEnabled && s.FeishuURL == "") || (s.WecomEnabled && s.WecomURL == "") {
		c.JSON(400, gin.H{"error": "enabled channel requires credentials"})
		return
	}
	// Suppress SQL logging: failed queries must not print credentials.
	if err := retrySQLiteWrite(func() error {
		return a.DB.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).Save(&s).Error
	}); err != nil {
		logHub("maintenance settings save failed: " + err.Error())
		c.JSON(500, gin.H{"error": "save failed"})
		return
	}
	// 写路径立即失效短 TTL 读缓存，后续通知/巡检立刻看到新配置。
	a.invalidateMaintenanceCfgCache()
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

// autoBackupRunning 自动快照防重入标志：janitor 每 10 分钟触发一次异步备份，
// 大库 VACUUM INTO 可能持续数分钟，防止上一轮未完成时再次排队。
var autoBackupRunning atomic.Bool

// CheckMaintenance performs local, read-only health checks and the opt-in daily snapshot.
// No certificate issuance, renewal, private-key reading, or network probing is performed.
// 自动快照异步触发：VACUUM INTO 可能耗时数分钟，不能拖住 janitor 的
// 清理、流量巡检与自动升级；串行化由 backupMu + autoBackupRunning 保证。
func (a *App) CheckMaintenance(tlsCertPath string) {
	// 健康检查路径：短 TTL 缓存足够（写路径立即失效），避免每个巡检周期重复查库。
	cfg, err := a.maintenanceConfigCached()
	if err != nil {
		return
	}
	// Remote uploads can take up to ten minutes. They must not delay the
	// janitor's health checks, pruning, and offline detection. TryLock inside
	// the worker coalesces concurrent 10-minute scheduled attempts safely.
	go func() {
		if err := a.retryLatestOffsite(time.Now(), offsitePush); err != nil {
			logHub("maintenance offsite backup transfer failed")
		}
	}()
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
	// 轻量检查完成后再调度自动备份：失败只记日志，等下一个周期重试。
	if !autoBackupRunning.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer autoBackupRunning.Store(false)
		if err := a.autoBackupOnce(time.Now()); err != nil {
			logHub("maintenance snapshot failed: " + err.Error())
		}
	}()
}

// hasAutoBackupForDay checks both the metadata ownership and the on-disk
// file, without deleting orphan records that might later be recovered.
// backupMu must be held by the caller.
func (a *App) hasAutoBackupForDay(day string, loc *time.Location) (bool, error) {
	var owned []MaintenanceBackup
	if err := a.DB.Order("created_at desc, backup_id desc").Find(&owned).Error; err != nil {
		return false, err
	}
	for _, o := range owned {
		if o.CreatedAt.In(loc).Format("2006-01-02") != day {
			continue
		}
		var b Backup
		err := a.DB.Where("id = ? AND filename = ? AND version = ?",
			o.BackupID, o.Filename, autoBackupVersion).First(&b).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			continue
		}
		if err != nil {
			return false, err
		}
		path, err := snapshotPath(a.backupDir(), b.Filename)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, err
		}
		st, err := os.Stat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return false, err
		}
		if b.Size > 0 && st.Size() == b.Size {
			return true, nil
		}
	}
	return false, nil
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
	// Schedule in the panel's configured display timezone, independent of the
	// host OS timezone. This avoids shifting midnight backups after moving the
	// Master from an Asia/Shanghai host to a UTC host.
	loc, err := time.LoadLocation(normalizeTimezone(a.loadSettings().Timezone))
	if err != nil {
		backupMu.Unlock()
		maintenanceSettingsMu.Unlock()
		return err
	}
	localNow := now.In(loc)
	day := localNow.Format("2006-01-02")
	if !cfg.AutoBackupEnabled || localNow.Format("15:04") < cfg.BackupTime {
		backupMu.Unlock()
		maintenanceSettingsMu.Unlock()
		return nil
	}
	if cfg.LastBackupDay >= day {
		// Migration may preserve DB rows and last_backup_day but not the
		// snapshot files. A missing or truncated automatic snapshot cannot
		// count as today's successful backup.
		available, checkErr := a.hasAutoBackupForDay(day, loc)
		if checkErr != nil || available {
			backupMu.Unlock()
			maintenanceSettingsMu.Unlock()
			return checkErr
		}
	}
	_, err = a.createSnapshotLocked(true)
	if err != nil {
		backupMu.Unlock()
		maintenanceSettingsMu.Unlock()
		return err
	}
	if err := retrySQLiteWrite(func() error {
		return a.DB.Model(&MaintenanceConfig{}).Where("id = 1").Update("last_backup_day", day).Error
	}); err != nil {
		backupMu.Unlock()
		maintenanceSettingsMu.Unlock()
		return err
	}
	a.invalidateMaintenanceCfgCache()
	if err := a.pruneAutoBackupsLocked(cfg.BackupKeep); err != nil {
		backupMu.Unlock()
		maintenanceSettingsMu.Unlock()
		return err
	}
	backupMu.Unlock()
	maintenanceSettingsMu.Unlock()
	// Offsite runs separately in CheckMaintenance. Local snapshot success must
	// never be reclassified as a snapshot failure due to an external provider.
	// The 10-minute rclone timeout also must not block backup/restore/download.
	return nil
}

// offsiteRetryDue ties success to both snapshot identity and destination.
// A successful upload to an old remote must not suppress a changed target.
func offsiteRetryDue(cfg MaintenanceConfig, backupID uint, now time.Time) bool {
	if !cfg.OffsiteEnabled || cfg.OffsiteTarget == "" || backupID == 0 {
		return false
	}
	if cfg.LastOffsiteBackupID != backupID || cfg.LastOffsiteTarget != cfg.OffsiteTarget {
		return true
	}
	if cfg.LastOffsiteOk {
		return false
	}
	return cfg.LastOffsiteAt == nil || now.Sub(*cfg.LastOffsiteAt) >= offsiteRetryInterval
}

// retryLatestOffsite retries the newest owned automatic snapshot every 30
// minutes after a failure. It never creates another local backup and never
// retries manual backups. The upload callback permits isolated tests without
// actually contacting remote object storage.
func (a *App) retryLatestOffsite(now time.Time, upload func(string, string) bool) error {
	if !offsiteAttemptMu.TryLock() {
		return nil
	}
	defer offsiteAttemptMu.Unlock()
	cfg, err := a.maintenanceConfig()
	if err != nil {
		return err
	}
	if !cfg.OffsiteEnabled || cfg.OffsiteTarget == "" {
		return nil
	}
	var owned MaintenanceBackup
	if err := a.DB.Order("created_at desc, backup_id desc").Take(&owned).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		return err
	}
	var snapshot Backup
	if err := a.DB.Where("id = ? AND filename = ? AND version = ?",
		owned.BackupID, owned.Filename, autoBackupVersion).Take(&snapshot).Error; err != nil {
		return err
	}
	if !offsiteRetryDue(cfg, snapshot.ID, now) {
		return nil
	}
	// Pin the inode under a private temporary path. Rotation can delete the
	// original filename while the remote upload is in progress; a hard link
	// preserves the bytes without copying hundreds of MB or holding backupMu
	// through ten minutes of network I/O. The basename stays identical so
	// rclone still stores the expected original snapshot filename remotely.
	src, release, err := a.pinOffsiteSnapshot(snapshot)
	if err != nil {
		return fmt.Errorf("offsite snapshot unavailable: %w", err)
	}
	defer release()
	ok := upload(src, cfg.OffsiteTarget)
	attemptedAt := now
	if err := retrySQLiteWrite(func() error {
		return a.DB.Model(&MaintenanceConfig{}).Where("id = 1").Updates(map[string]any{
			"last_offsite_at": attemptedAt, "last_offsite_ok": ok,
			"last_offsite_backup_id": snapshot.ID, "last_offsite_target": cfg.OffsiteTarget,
		}).Error
	}); err != nil {
		return fmt.Errorf("persist offsite result: %w", err)
	}
	a.invalidateMaintenanceCfgCache()
	if !ok {
		return errors.New("offsite backup transfer failed")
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

func offsiteReadinessRequired(previousEnabled bool, previousTarget string, nextEnabled bool, nextTarget string) bool {
	return nextEnabled && (!previousEnabled || previousTarget != nextTarget)
}

// remoteListed matches the complete rclone remote name only. It rejects
// prefix matches (e.g. "s3" must not accidentally resolve "s3-backup").
func remoteListed(target, remotes string) bool {
	remote, _, ok := strings.Cut(target, ":")
	if !ok || remote == "" || strings.Contains(remote, "/") {
		return false
	}
	for _, name := range strings.Split(remotes, "\n") {
		if strings.TrimSpace(name) == remote+":" {
			return true
		}
	}
	return false
}

// offsiteRemoteReady is a *configuration* check, not a successful transfer.
// Never expose rclone config output, remote credentials or error text in API.
func offsiteRemoteReady(target string) bool {
	if target == "" || !rcloneAvailable() {
		return false
	}
	if filepath.IsAbs(target) {
		// A local path can be an external mount, but do not claim a missing
		// directory is a ready backup destination.
		st, err := os.Stat(target)
		return err == nil && st.IsDir()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "rclone", "listremotes").Output()
	return err == nil && remoteListed(target, string(output))
}

// offsitePush rclone copy 单文件到远端；10 分钟熔断，不重试（等下一次自动快照）。
// 返回布尔而非 error：调用方只记录成败，不把远端细节带回 API。
func offsitePush(path, target string) bool {
	if !offsiteRemoteReady(target) {
		logHub("offsite push skipped: missing or unavailable rclone remote configuration")
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := exec.CommandContext(ctx, "rclone", "copy", path, target).Run(); err != nil {
		// rclone may write sensitive remote paths or account details to
		// stderr. Discard them rather than logging the combined output.
		logHub("offsite push failed: rclone copy returned an error; check rclone on the Master host")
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
