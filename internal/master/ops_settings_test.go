package master

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func maintenanceTestApp(t *testing.T) *App {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "panel.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&User{}, &Settings{}, &Backup{}, &AlertEvent{}); err != nil {
		t.Fatal(err)
	}
	a := &App{DB: db, Cfg: Config{DataDir: dir}}
	if err := a.InitMaintenance(""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { maintenanceApps.Delete(a); sqlDB, _ := db.DB(); sqlDB.Close() })
	return a
}

func TestMaintenanceAlertLifecycle(t *testing.T) {
	a := maintenanceTestApp(t)
	a.fireAlert("s1", "cpu", "hot", 95)
	a.fireAlert("s1", "cpu", "hot", 95)
	var n int64
	a.DB.Model(&AlertEvent{}).Count(&n)
	if n != 1 {
		t.Fatalf("duplicate firing rows: %d", n)
	}
	var original AlertEvent
	a.DB.First(&original)
	r := gin.New()
	r.POST("/alerts/:id/ack", a.handleAckAlert)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/alerts/1/ack", nil))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var acked AlertEvent
	a.DB.First(&acked)
	if acked.ResolvedAt != nil || acked.Status != "acked" {
		t.Fatal("ack incorrectly sets recovery date")
	}
	a.fireAlert("s1", "cpu", "hot", 96)
	a.DB.Model(&AlertEvent{}).Count(&n)
	if n != 1 {
		t.Fatal("acknowledged ongoing incident duplicated")
	}
	a.resolveAlert("s1", "cpu")
	var recovered AlertEvent
	a.DB.First(&recovered)
	if recovered.Status != "resolved" || recovered.ResolvedAt == nil || !recovered.CreatedAt.Equal(original.CreatedAt) {
		t.Fatalf("bad recovery: %+v", recovered)
	}
	stamp := *recovered.ResolvedAt
	a.resolveAlert("s1", "cpu")
	a.DB.First(&recovered)
	if !recovered.ResolvedAt.Equal(stamp) {
		t.Fatal("duplicate recovery changed recovery date")
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/alerts/1/ack", nil))
	a.DB.First(&recovered)
	if recovered.Status != "resolved" || !recovered.ResolvedAt.Equal(stamp) {
		t.Fatal("ack overwrote resolved event")
	}
}

func TestMaintenancePostWebhookStatus(t *testing.T) {
	for _, status := range []int{200, 204, 302, 400, 429, 500} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
		got := postWebhook(srv.URL, []byte(`{}`))
		srv.Close()
		if got != (status >= 200 && status < 300) {
			t.Fatalf("status %d success=%v", status, got)
		}
	}
}

func TestMaintenanceAutoBackupRetention(t *testing.T) {
	a := maintenanceTestApp(t)
	zone, err := time.LoadLocation(DefaultTimezone)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 9, 17, 12, 0, 0, 0, zone)
	if err := a.autoBackupOnce(now); err != nil {
		t.Fatal(err)
	}
	var n int64
	a.DB.Model(&Backup{}).Count(&n)
	if n != 0 {
		t.Fatal("default created a backup")
	}
	manual, err := a.createSnapshotLocked(false)
	if err != nil {
		t.Fatal(err)
	}
	// A pre-existing auto-looking row without ownership must never be pruned.
	legacy := Backup{Filename: "maintenance-auto-legacy.db", Version: autoBackupVersion}
	if err := a.DB.Create(&legacy).Error; err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.backupDir(), legacy.Filename), []byte("legacy"), 0600); err != nil {
		t.Fatal(err)
	}
	a.DB.Model(&MaintenanceConfig{}).Where("id = 1").Updates(map[string]any{"auto_backup_enabled": true, "backup_time": "13:00", "backup_keep": 1})
	if err := a.autoBackupOnce(now); err != nil {
		t.Fatal(err)
	}
	a.DB.Model(&MaintenanceBackup{}).Count(&n)
	if n != 0 {
		t.Fatal("ran before configured time")
	}
	now = now.Add(time.Hour)
	for i := 0; i < 3; i++ {
		if err := a.autoBackupOnce(now.AddDate(0, 0, i)); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.autoBackupOnce(now.AddDate(0, 0, 2)); err != nil {
		t.Fatal(err)
	}
	a.DB.Model(&MaintenanceBackup{}).Count(&n)
	if n != 1 {
		t.Fatalf("retention left %d owned", n)
	}
	a.DB.Model(&Backup{}).Count(&n)
	if n != 3 {
		t.Fatalf("manual/legacy was pruned or duplicate created: %d", n)
	}
	for _, b := range []Backup{manual, legacy} {
		if _, err := os.Stat(filepath.Join(a.backupDir(), b.Filename)); err != nil {
			t.Fatalf("protected backup deleted: %v", err)
		}
	}
	files, err := os.ReadDir(a.backupDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 {
		t.Fatalf("orphan files: %d", len(files))
	}
}

func TestMaintenanceRestoreStagesAndAtomicallyApplies(t *testing.T) {
	a := maintenanceTestApp(t)
	a.DB.Create(&Settings{CPUWarn: 42})
	snapshot, err := a.createSnapshotLocked(false)
	if err != nil {
		t.Fatal(err)
	}
	a.DB.Model(&Settings{}).Where("id > 0").Update("cpu_warn", 99)
	safety, err := a.createSnapshotLocked(false)
	if err != nil {
		t.Fatal(err)
	}
	audit := AuditLog{Action: "POST /backups/:id/restore", Target: snapshot.Filename, Status: "ok", CreatedAt: time.Now()}
	if err := stageRestore(filepath.Join(a.backupDir(), snapshot.Filename), a.Cfg.DataDir, safety, audit); err != nil {
		t.Fatal(err)
	}
	var live Settings
	a.DB.First(&live)
	if live.CPUWarn != 99 {
		t.Fatal("staging changed live database")
	}
	if err := stageRestore(filepath.Join(a.backupDir(), snapshot.Filename), a.Cfg.DataDir, safety, audit); err == nil {
		t.Fatal("second staging should be rejected")
	}
	sqlDB, _ := a.DB.DB()
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ApplyPendingRestore(a.Cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	if err := ApplyPendingRestore(a.Cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	check, err := gorm.Open(sqlite.Open(a.dbPath()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s, _ := check.DB(); s.Close() }()
	var restored Settings
	if err := check.First(&restored).Error; err != nil {
		t.Fatal(err)
	}
	if restored.CPUWarn != 42 {
		t.Fatalf("restore not applied: %v", restored.CPUWarn)
	}
	var recovery Backup
	if err := check.Where("filename = ?", safety.Filename).First(&recovery).Error; err != nil || recovery.Size != safety.Size {
		t.Fatalf("safety backup missing after restore: %+v %v", recovery, err)
	}
	var restoredAudit AuditLog
	if err := check.Where("action = ? AND target = ?", audit.Action, audit.Target).First(&restoredAudit).Error; err != nil || restoredAudit.Status != "ok" {
		t.Fatalf("restore audit missing: %+v %v", restoredAudit, err)
	}
}

func TestMaintenanceCorruptRestoreKeepsDatabaseLive(t *testing.T) {
	a := maintenanceTestApp(t)
	if err := os.MkdirAll(a.backupDir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.backupDir(), "bad.db"), []byte("SQLite format 3\x00broken"), 0600); err != nil {
		t.Fatal(err)
	}
	a.DB.Create(&Backup{Filename: "bad.db"})
	r := gin.New()
	r.POST("/backups/:id/restore", a.handleRestoreBackup)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("POST", "/backups/1/restore", nil))
	if w.Code != 400 {
		t.Fatalf("corrupt accepted: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(a.Cfg.DataDir, pendingRestoreName)); !os.IsNotExist(err) {
		t.Fatal("pending restore created")
	}
	sqlDB, _ := a.DB.DB()
	if err := sqlDB.Ping(); err != nil {
		t.Fatal("live database closed")
	}
}

func TestMaintenanceSettingsSecrets(t *testing.T) {
	a := maintenanceTestApp(t)
	r := gin.New()
	a.RegisterMaintenanceRoutes(r.Group("/maintenance-test"))
	put := func(extra string) string {
		body := `{"backup_time":"04:30","backup_keep":3,"cert_warn_days":14,"master_disk_warn":80` + extra + `}`
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest("PUT", "/maintenance-test/maintenance", strings.NewReader(body)))
		if w.Code != 200 {
			t.Fatalf("save: %d %s", w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	body := put(`,"webhook_url":"https://example.invalid/secret","telegram_token":"secret-token","telegram_chat_id":"private-chat"`)
	for _, secret := range []string{"example.invalid", "secret-token", "private-chat"} {
		if strings.Contains(body, secret) {
			t.Fatal("response leaked secret")
		}
	}
	put(`,"webhook_url":"","telegram_token":"","telegram_chat_id":""`)
	s, _ := a.maintenanceConfig()
	if s.WebhookURL == "" || s.TelegramToken == "" || s.TelegramChatID == "" {
		t.Fatal("blank did not preserve")
	}
	put(`,"clear_webhook":true,"clear_telegram_token":true,"clear_telegram_chat":true`)
	s, _ = a.maintenanceConfig()
	if s.WebhookURL != "" || s.TelegramToken != "" || s.TelegramChatID != "" {
		t.Fatal("clear did not remove")
	}
}

func TestMaintenanceNotificationsOptInAndRecoveryPayload(t *testing.T) {
	a := maintenanceTestApp(t)
	var payload map[string]any
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		json.NewDecoder(r.Body).Decode(&payload)
		w.WriteHeader(204)
	}))
	defer srv.Close()
	a.DB.Model(&MaintenanceConfig{}).Where("id = 1").Update("webhook_url", srv.URL+"/secret-token")
	a.DB.Create(&Settings{WebhookURL: srv.URL})
	stamp := time.Now()
	ev := AlertEvent{ID: 77, ServerID: "master", Kind: "tls_cert", Status: "resolved", CreatedAt: stamp.Add(-time.Hour), ResolvedAt: &stamp}
	a.webhook(ev)
	if hits != 0 {
		t.Fatal("default sent notification (including legacy URL)")
	}
	a.DB.Model(&MaintenanceConfig{}).Where("id = 1").Update("webhook_enabled", true)
	a.webhook(ev)
	if hits != 1 || payload["status"] != "resolved" || payload["ts"] != float64(stamp.Unix()) {
		t.Fatalf("recovery payload: %#v", payload)
	}
	var rows []MaintenanceNotification
	a.DB.Find(&rows)
	raw, _ := json.Marshal(rows)
	if len(rows) != 1 || !rows[0].Success || strings.Contains(string(raw), "secret-token") {
		t.Fatalf("unsafe notification log: %s", raw)
	}
}

func TestMaintenanceReadOnlyHealth(t *testing.T) {
	a := maintenanceTestApp(t)
	s := a.maintenanceStatus("")
	if s.CertState != "not_configured" {
		t.Fatal(s)
	}
	p := filepath.Join(a.Cfg.DataDir, "invalid.pem")
	raw := []byte("not a certificate")
	if err := os.WriteFile(p, raw, 0600); err != nil {
		t.Fatal(err)
	}
	s = a.maintenanceStatus(p)
	if s.CertState != "invalid" {
		t.Fatal(s)
	}
	after, err := os.ReadFile(p)
	if err != nil || string(after) != string(raw) {
		t.Fatal("certificate was modified")
	}
}

// A configured destination must be a complete matching rclone remote, not
// just a similarly named prefix. Never infer readiness from the target field.
func TestRemoteListed(t *testing.T) {
	remotes := "s3-archive:\nb2:\n"
	for _, tc := range []struct {
		target string
		want   bool
	}{
		{"s3-archive:panel", true},
		{"b2:panel/backups", true},
		{"s3:panel", false},
		{"b2extra:path", false},
		{"", false},
		{"/tmp/backup", false},
		{"b2:sub:folder", true},
	} {
		if got := remoteListed(tc.target, remotes); got != tc.want {
			t.Errorf("remoteListed(%q)=%v, want %v", tc.target, got, tc.want)
		}
	}
}

func TestOffsiteReadinessRequired(t *testing.T) {
	for _, tc := range []struct {
		previousEnabled bool
		previousTarget  string
		nextEnabled     bool
		nextTarget      string
		expected        bool
	}{
		{true, "missing:bucket", true, "missing:bucket", false}, // unrelated settings can be saved
		{false, "missing:bucket", true, "missing:bucket", true},
		{true, "missing:bucket", true, "new:bucket", true},
		{true, "missing:bucket", false, "missing:bucket", false},
		{false, "", false, "", false},
	} {
		if got := offsiteReadinessRequired(tc.previousEnabled, tc.previousTarget, tc.nextEnabled, tc.nextTarget); got != tc.expected {
			t.Errorf("offsiteReadinessRequired(%+v)=%v", tc, got)
		}
	}
}
