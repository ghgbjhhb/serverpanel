package master

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestOffsiteRetryDueBoundToDestinationAndBackup(t *testing.T) {
	at := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	cfg := MaintenanceConfig{
		OffsiteEnabled: true, OffsiteTarget: "archive:panel",
		LastOffsiteBackupID: 7, LastOffsiteTarget: "archive:panel",
		LastOffsiteAt: &at,
	}
	if offsiteRetryDue(cfg, 7, at.Add(10*time.Minute)) {
		t.Fatal("must not retry failed upload every 10-minute janitor pass")
	}
	if !offsiteRetryDue(cfg, 7, at.Add(30*time.Minute)) {
		t.Fatal("failed upload should become retryable after 30 minutes")
	}
	cfg.LastOffsiteOk = true
	if offsiteRetryDue(cfg, 7, at.Add(24*time.Hour)) {
		t.Fatal("successful upload must not be repeated")
	}
	cfg.OffsiteTarget = "new-remote:panel"
	if !offsiteRetryDue(cfg, 7, at.Add(time.Minute)) {
		t.Fatal("changing destination must invalidate former success")
	}
	cfg.OffsiteTarget = "archive:panel"
	if !offsiteRetryDue(cfg, 8, at.Add(time.Minute)) {
		t.Fatal("new daily snapshot must be uploaded even after previous success")
	}
	cfg.OffsiteEnabled = false
	if offsiteRetryDue(cfg, 8, at.Add(24*time.Hour)) {
		t.Fatal("opt-out must always disable offsite attempts")
	}
}

func TestOffsiteRetriesLatestAutomaticSnapshotWithoutBlockingBackups(t *testing.T) {
	a := maintenanceTestApp(t)
	at := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	var copies int
	push := func(filename, remote string) bool {
		copies++
		st, err := os.Stat(filename)
		if err != nil || st.Size() < 100 {
			t.Fatalf("missing verified snapshot for transfer: %v", err)
		}
		// The long network copy must NEVER lock download/restore operations.
		if !backupMu.TryLock() {
			t.Fatal("offsite transfer held the global backup lock")
		}
		backupMu.Unlock()
		if remote != "remote:bucket" && remote != "another:bucket" {
			t.Fatalf("unexpected destination %q", remote)
		}
		return copies != 1
	}
	if err := a.DB.Model(&MaintenanceConfig{}).Where("id = 1").Updates(map[string]any{
		"offsite_enabled": true, "offsite_target": "remote:bucket",
	}).Error; err != nil {
		t.Fatal(err)
	}
	// Manual backups are never implicitly uploaded.
	if _, err := a.createSnapshotLocked(false); err != nil {
		t.Fatal(err)
	}
	if err := a.retryLatestOffsite(at, push); err != nil {
		t.Fatal(err)
	}
	if copies != 0 {
		t.Fatal("attempted to upload manual backup")
	}

	first, err := a.createSnapshotLocked(true)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.retryLatestOffsite(at, push); err == nil {
		t.Fatal("first transfer should fail")
	}
	if copies != 1 {
		t.Fatalf("wanted first transfer, got %d", copies)
	}
	var cfg MaintenanceConfig
	if err := a.DB.First(&cfg, 1).Error; err != nil {
		t.Fatal(err)
	}
	if cfg.LastOffsiteOk || cfg.LastOffsiteBackupID != first.ID || cfg.LastOffsiteTarget != "remote:bucket" {
		t.Fatalf("failed attempt was not persisted correctly: %+v", cfg)
	}
	if err := a.retryLatestOffsite(at.Add(10*time.Minute), push); err != nil {
		t.Fatal(err)
	}
	if copies != 1 {
		t.Fatal("retry bypassed backoff")
	}
	if err := a.retryLatestOffsite(at.Add(31*time.Minute), push); err != nil {
		t.Fatal(err)
	}
	if copies != 2 {
		t.Fatal("failed transfer was not retried")
	}
	if err := a.retryLatestOffsite(at.Add(24*time.Hour), push); err != nil {
		t.Fatal(err)
	}
	if copies != 2 {
		t.Fatal("successful transfer repeated")
	}

	if err := a.DB.Model(&MaintenanceConfig{}).Where("id = 1").
		Update("offsite_target", "another:bucket").Error; err != nil {
		t.Fatal(err)
	}
	if err := a.retryLatestOffsite(at.Add(24*time.Hour), push); err != nil {
		t.Fatal(err)
	}
	if copies != 3 {
		t.Fatal("changed destination not synchronized")
	}
	next, err := a.createSnapshotLocked(true)
	if err != nil {
		t.Fatal(err)
	}
	if next.ID == first.ID {
		t.Fatal("new snapshot reused previous ID")
	}
	if err := a.retryLatestOffsite(at.Add(24*time.Hour), push); err != nil {
		t.Fatal(err)
	}
	if copies != 4 {
		t.Fatal("new snapshot was not synchronized")
	}
}

func TestOffsiteTransferStateIsNotExposedToAPI(t *testing.T) {
	a := maintenanceTestApp(t)
	cfg := defaultMaintenance()
	cfg.OffsiteEnabled = true
	cfg.OffsiteTarget = "private-remote:private-bucket"
	cfg.LastOffsiteTarget = cfg.OffsiteTarget
	cfg.LastOffsiteBackupID = 42
	raw, err := json.Marshal(a.maintenanceView(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "private-remote") || strings.Contains(string(raw), "private-bucket") {
		t.Fatal("remote storage target leaked into maintenance API response")
	}
}
