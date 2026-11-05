package master

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestDownloadSnapshotKeepsOpenFileAfterDeletion(t *testing.T) {
	a := maintenanceTestApp(t)
	backup, err := a.createSnapshotLocked(false)
	if err != nil {
		t.Fatal(err)
	}
	backupMu.Lock()
	f, info, err := openSnapshotForDownload(a.backupDir(), backup.Filename)
	backupMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	// Rotation happens while an existing HTTP download is still reading.
	backupMu.Lock()
	deleteErr := a.deleteSnapshotLocked(backup)
	backupMu.Unlock()
	// Windows can deny unlinking an open file. This is also safe: the
	// deletion is rejected until the client closes the download handle.
	if deleteErr == nil {
		if _, err := os.Stat(filepath.Join(a.backupDir(), backup.Filename)); !os.IsNotExist(err) {
			t.Fatalf("rotation should delete pathname, got %v", err)
		}
	}
	buf, err := io.ReadAll(f)
	if err != nil {
		t.Fatalf("open download became unreadable after rotation: %v", err)
	}
	if int64(len(buf)) != info.Size() || len(buf) < 100 {
		t.Fatalf("truncated pinned snapshot: read %d, expected %d", len(buf), info.Size())
	}
	if deleteErr != nil {
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		backupMu.Lock()
		retryErr := a.deleteSnapshotLocked(backup)
		backupMu.Unlock()
		if retryErr != nil {
			t.Fatalf("snapshot remains undeletable after close: %v", retryErr)
		}
	}
}

func TestDownloadSnapshotAuditFailureDoesNotLeakDatabase(t *testing.T) {
	a := maintenanceTestApp(t)
	backup, err := a.createSnapshotLocked(false)
	if err != nil {
		t.Fatal(err)
	}
	// maintenanceTestApp intentionally doesn't migrate AuditLog.
	r := gin.New()
	r.GET("/backups/:id/download", a.handleDownloadBackup)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/backups/1/download", nil)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("audit failure should block credentials backup: %d body=%q", w.Code, w.Body.String())
	}
	if w.Header().Get("Content-Disposition") != "" {
		t.Fatal("blocked response must not offer snapshot attachment")
	}
	// With the audit table available, the endpoint must work and log usage.
	if err := a.DB.AutoMigrate(&AuditLog{}); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK || int64(w.Body.Len()) != backup.Size {
		t.Fatalf("audited backup transfer failed: code=%d size=%d want=%d", w.Code, w.Body.Len(), backup.Size)
	}
	if w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("sensitive backup response must be non-cacheable")
	}
	var count int64
	if err := a.DB.Model(&AuditLog{}).Where("action = ?", "GET /backups/:id/download").Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("missing download audit: count=%d err=%v", count, err)
	}
}
