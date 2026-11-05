package master

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestMigrationMissingAutomaticSnapshotsTriggerRecovery(t *testing.T) {
	a := maintenanceTestApp(t)
	zone, err := time.LoadLocation(DefaultTimezone)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(zone)
	day := now.Format("2006-01-02")
	missing := Backup{Filename: "maintenance-auto-migration-missing.db", Version: autoBackupVersion, Size: 12345, CreatedAt: now}
	if err := a.DB.Create(&missing).Error; err != nil {
		t.Fatal(err)
	}
	owned := MaintenanceBackup{BackupID: missing.ID, Filename: missing.Filename, CreatedAt: now}
	if err := a.DB.Create(&owned).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.DB.Model(&MaintenanceConfig{}).Where("id = 1").Updates(map[string]any{
		"auto_backup_enabled": true, "backup_time": "00:00", "last_backup_day": day, "backup_keep": 3,
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.autoBackupOnce(now); err != nil {
		t.Fatal(err)
	}
	var backups []Backup
	if err := a.DB.Order("id desc").Find(&backups).Error; err != nil {
		t.Fatal(err)
	}
	if len(backups) != 2 {
		t.Fatalf("missing migration snapshot must trigger one new backup, got %d", len(backups))
	}
	path := filepath.Join(a.backupDir(), backups[0].Filename)
	if stat, err := os.Stat(path); err != nil || stat.Size() != backups[0].Size {
		t.Fatalf("replacement not valid: %v", err)
	}
	if err := a.autoBackupOnce(now); err != nil {
		t.Fatal(err)
	}
	var count int64
	a.DB.Model(&Backup{}).Count(&count)
	if count != 2 {
		t.Fatalf("same-day auto snapshot duplicated: %d", count)
	}
	if err := os.Truncate(path, 100); err != nil {
		t.Fatal(err)
	}
	if err := a.autoBackupOnce(now); err != nil {
		t.Fatal(err)
	}
	a.DB.Model(&Backup{}).Count(&count)
	if count != 3 {
		t.Fatalf("truncated snapshot incorrectly counted as healthy: %d", count)
	}
}

func TestAutomaticBackupScheduleUsesPanelTimezoneNotHost(t *testing.T) {
	a := maintenanceTestApp(t)
	zone, err := time.LoadLocation(DefaultTimezone)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(zone)
	// Use a synthetic server clock with an earlier local hour.
	before := time.Date(now.Year(), now.Month(), now.Day(), 0, 10, 0, 0, zone)
	if err := a.DB.Model(&MaintenanceConfig{}).Where("id = 1").Updates(map[string]any{
		"auto_backup_enabled": true, "backup_time": "00:30", "last_backup_day": before.AddDate(0, 0, -1).Format("2006-01-02"),
	}).Error; err != nil {
		t.Fatal(err)
	}
	if err := a.autoBackupOnce(before); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := a.DB.Model(&Backup{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("backup ran before panel's local scheduled time: %d", count)
	}
	after := before.Add(time.Hour)
	if err := a.autoBackupOnce(after.UTC()); err != nil {
		t.Fatal(err)
	}
	a.DB.Model(&Backup{}).Count(&count)
	if count != 1 {
		t.Fatalf("backup did not run when panel's scheduled local time passed: %d", count)
	}
	var cfg MaintenanceConfig
	a.DB.First(&cfg, 1)
	if cfg.LastBackupDay != after.Format("2006-01-02") {
		t.Fatalf("wrong local backup day: %s", cfg.LastBackupDay)
	}
}

func TestListBackupsFlagsMissingAndTruncatedFiles(t *testing.T) {
	a := maintenanceTestApp(t)
	good, err := a.createSnapshotLocked(false)
	if err != nil {
		t.Fatal(err)
	}
	missing := Backup{Filename: "missing-after-migration.db", Version: "v1", Size: 123}
	if err := a.DB.Create(&missing).Error; err != nil {
		t.Fatal(err)
	}
	bad := Backup{Filename: "truncated-after-migration.db", Version: "v1", Size: 123}
	if err := a.DB.Create(&bad).Error; err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(a.backupDir(), bad.Filename), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/backups", a.handleListBackups)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", "/backups", nil))
	if rec.Code != 200 {
		t.Fatalf("list HTTP %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("backup list should not be cached")
	}
	var body struct {
		Items []struct {
			ID        uint
			Available bool
		}
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Items) != 3 {
		t.Fatalf("wrong backup count %d", len(body.Items))
	}
	for _, item := range body.Items {
		want := item.ID == good.ID
		if item.Available != want {
			t.Fatalf("wrong availability for %d: got %v want %v", item.ID, item.Available, want)
		}
	}
}
