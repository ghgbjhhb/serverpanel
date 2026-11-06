package master

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOffsitePinSurvivesAutomaticRotationWithoutBlockingBackups(t *testing.T) {
	a := maintenanceTestApp(t)
	snapshot, err := a.createSnapshotLocked(true)
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(a.backupDir(), snapshot.Filename)
	pin, release, err := a.pinOffsiteSnapshot(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(pin) != snapshot.Filename {
		t.Fatal("rclone must preserve the original snapshot filename")
	}
	srcStat, err := os.Stat(source)
	if err != nil {
		t.Fatal(err)
	}
	pinStat, err := os.Stat(pin)
	if err != nil || !os.SameFile(srcStat, pinStat) {
		t.Fatal("pin must be a hard link to the exact original inode")
	}
	if !backupMu.TryLock() {
		t.Fatal("pin must never hold backupMu during upload")
	}
	err = a.deleteSnapshotLocked(snapshot)
	backupMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatalf("rotation did not delete original snapshot: %v", err)
	}
	pinStat, err = os.Stat(pin)
	if err != nil || pinStat.Size() != snapshot.Size {
		t.Fatalf("in-flight remote upload lost snapshot bytes: %v", err)
	}
	release()
	if _, err := os.Stat(pin); !os.IsNotExist(err) {
		t.Fatalf("pin survived cleanup: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(pin)); !os.IsNotExist(err) {
		t.Fatalf("temporary pinned directory survived cleanup: %v", err)
	}
}

func TestOffsitePinRejectsTruncatedSnapshotAndCleansStalePins(t *testing.T) {
	a := maintenanceTestApp(t)
	snapshot, err := a.createSnapshotLocked(true)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.backupDir(), snapshot.Filename)
	if err := os.Truncate(path, snapshot.Size-1); err != nil {
		t.Fatal(err)
	}
	if pin, release, err := a.pinOffsiteSnapshot(snapshot); err == nil {
		release()
		t.Fatalf("truncated snapshot must not upload: %q", pin)
	}
	entries, err := os.ReadDir(a.backupDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".offsite-pinned-") {
			t.Fatal("failed pin left a staging directory")
		}
	}
	old := filepath.Join(a.backupDir(), ".offsite-pinned-stale")
	recent := filepath.Join(a.backupDir(), ".offsite-pinned-active")
	unrelated := filepath.Join(a.backupDir(), "unrelated-directory")
	for _, dir := range []string{old, recent, unrelated} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "marker"), []byte("keep"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-3 * time.Hour)
	if err := os.Chtimes(old, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(unrelated, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	a.cleanupStaleOffsitePins()
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("stale pin not removed: %v", err)
	}
	for _, dir := range []string{recent, unrelated} {
		if _, err := os.Stat(filepath.Join(dir, "marker")); err != nil {
			t.Fatalf("valid directory %s removed: %v", dir, err)
		}
	}
}
