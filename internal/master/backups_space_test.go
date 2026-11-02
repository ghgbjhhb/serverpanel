package master

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func TestSnapshotSpaceRequiredIncludesWALAndReserve(t *testing.T) {
	const mib = uint64(1 << 20)
	if got, want := snapshotSpaceRequired(350*mib, 150*mib), 756*mib; got != want {
		t.Fatalf("required %d, want %d", got, want)
	}
	if got := snapshotSpaceRequired(math.MaxUint64, 1); got != math.MaxUint64 {
		t.Fatalf("overflow must fail closed, got %d", got)
	}
	if got := snapshotSpaceRequired(0, 0); got != snapshotFreeReserve {
		t.Fatalf("empty database still needs reserve, got %d", got)
	}
}

func TestSnapshotPreflightFailsWithoutDatabase(t *testing.T) {
	a := &App{Cfg: Config{DataDir: t.TempDir()}}
	if err := a.ensureSnapshotSpace(t.TempDir()); err == nil {
		t.Fatal("missing live DB should prevent snapshot creation")
	}
}

func TestSnapshotPreflightAllowsHealthyTestDatabase(t *testing.T) {
	a := maintenanceTestApp(t)
	if err := a.ensureSnapshotSpace(a.Cfg.DataDir); err != nil {
		t.Fatalf("test DB has enough space: %v", err)
	}
	// A WAL is optional. Its absence should not prevent snapshots.
	if _, err := os.Stat(filepath.Join(a.Cfg.DataDir, "panel.db")); err != nil {
		t.Fatalf("test DB missing: %v", err)
	}
}

func TestNewMaintenanceKeepsThreeLocalSnapshots(t *testing.T) {
	cfg := defaultMaintenance()
	if cfg.BackupKeep != 3 {
		t.Fatalf("new installation should retain 3 snapshots, got %d", cfg.BackupKeep)
	}
}

func TestSnapshotSpaceGuardRefusesNearFullDisk(t *testing.T) {
	const mib = uint64(1 << 20)
	required := snapshotSpaceRequired(350*mib, 150*mib)
	if err := checkSnapshotCapacity(required-1, 350*mib, 150*mib); err == nil {
		t.Fatal("must fail closed before snapshot would exhaust disk")
	}
	if err := checkSnapshotCapacity(required, 350*mib, 150*mib); err != nil {
		t.Fatalf("sufficient capacity should be accepted: %v", err)
	}
}
