package master

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/shirou/gopsutil/v3/disk"
	"gorm.io/gorm"
)

// All snapshot creation/deletion/staging and automatic retention share this lock.
var backupMu sync.Mutex

const autoBackupVersion = "maintenance-auto-v1"
const pendingRestoreName = ".panel-restore.pending"

// Leave breathing room for ongoing metrics, SQLite WAL growth and service
// operation while a potentially large VACUUM INTO snapshot is being created.
const snapshotFreeReserve uint64 = 256 << 20

// Estimate conservatively: the main SQLite DB plus pending WAL content must
// fit on the backup filesystem, with a fixed minimum service reserve.
func snapshotSpaceRequired(dbBytes, walBytes uint64) uint64 {
	const maxUint = ^uint64(0)
	if dbBytes > maxUint-walBytes-snapshotFreeReserve {
		return maxUint
	}
	return dbBytes + walBytes + snapshotFreeReserve
}

// Equal capacity is sufficient; a single byte less must reject the snapshot.
func checkSnapshotCapacity(freeBytes, dbBytes, walBytes uint64) error {
	required := snapshotSpaceRequired(dbBytes, walBytes)
	if freeBytes < required {
		return fmt.Errorf("insufficient disk for consistent snapshot: available=%d required=%d (includes 256 MiB reserve)", freeBytes, required)
	}
	return nil
}

func (a *App) ensureSnapshotSpace(backupDir string) error {
	primary, err := os.Stat(a.dbPath())
	if err != nil {
		return fmt.Errorf("cannot stat live database: %w", err)
	}
	walBytes := uint64(0)
	if wal, err := os.Stat(a.dbPath() + "-wal"); err == nil {
		walBytes = uint64(wal.Size())
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("cannot stat SQLite WAL: %w", err)
	}
	space, err := disk.Usage(backupDir)
	if err != nil || space == nil {
		return fmt.Errorf("cannot check available backup space: %v", err)
	}
	return checkSnapshotCapacity(space.Free, uint64(primary.Size()), walBytes)
}

func (a *App) backupDir() string { return filepath.Join(a.Cfg.DataDir, "backups") }
func (a *App) dbPath() string    { return filepath.Join(a.Cfg.DataDir, "panel.db") }

// Preserve Windows drive letters without turning them into a URL authority.
// Escape filename query/fragment characters before adding SQLite options.
func sqliteFileURL(path string) url.URL {
	escaped := (&url.URL{Path: filepath.ToSlash(path)}).EscapedPath()
	return url.URL{Scheme: "file", Opaque: escaped}
}

func (a *App) createSnapshotLocked(automatic bool) (Backup, error) {
	b := Backup{Version: "v1", CreatedAt: time.Now()}
	prefix := "backup-"
	if automatic {
		prefix, b.Version = "maintenance-auto-", autoBackupVersion
	}
	b.Filename = prefix + time.Now().Format("20060102-150405") + "-" + uuid.NewString() + ".db"
	if err := os.MkdirAll(a.backupDir(), 0700); err != nil {
		return b, err
	}
	// Fail before VACUUM INTO can exhaust the disk shared with the running
	// control plane. Never sacrifice existing recovery points just to try.
	if err := a.ensureSnapshotSpace(a.backupDir()); err != nil {
		return b, err
	}
	dst := filepath.Join(a.backupDir(), b.Filename)
	if err := a.DB.Exec("VACUUM INTO ?", dst).Error; err != nil {
		_ = os.Remove(dst)
		return b, err
	}
	if err := os.Chmod(dst, 0600); err != nil {
		_ = os.Remove(dst)
		return b, err
	}
	st, err := os.Stat(dst)
	if err != nil {
		_ = os.Remove(dst)
		return b, err
	}
	b.Size = st.Size()
	err = a.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&b).Error; err != nil {
			return err
		}
		if automatic {
			return tx.Create(&MaintenanceBackup{BackupID: b.ID, Filename: b.Filename, CreatedAt: b.CreatedAt}).Error
		}
		return nil
	})
	if err != nil {
		_ = os.Remove(dst)
	}
	return b, err
}
func (a *App) handleCreateBackup(c *gin.Context) {
	// 并发串行化：VACUUM 期间第二个创建直接 429，避免大库自带 DoS。
	if !backupMu.TryLock() {
		c.JSON(429, gin.H{"error": "backup in progress; retry later"})
		return
	}
	defer backupMu.Unlock()
	b, err := a.createSnapshotLocked(false)
	if err != nil {
		c.JSON(500, gin.H{"error": "snapshot failed"})
		return
	}
	c.JSON(200, b)
}

func (a *App) findBackup(c *gin.Context) (Backup, bool) {
	var b Backup
	id, err := strconv.ParseUint(c.Param("id"), 10, 64)
	if err != nil || id == 0 {
		c.JSON(400, gin.H{"error": "invalid backup id"})
		return b, false
	}
	if err := a.DB.First(&b, id).Error; err != nil {
		c.JSON(404, gin.H{"error": "backup not found"})
		return b, false
	}
	return b, true
}

// snapshotPath rejects traversal and symlinks, including old/tampered metadata.
func snapshotPath(dir, name string) (string, error) {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name || filepath.IsAbs(name) {
		return "", errors.New("invalid snapshot path")
	}
	p := filepath.Join(dir, name)
	st, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("snapshot is not a regular file")
	}
	return p, nil
}

// The caller must hold backupMu while opening the snapshot. Keeping the file
// descriptor open allows deletion/rotation after unlock without a TOCTOU 404
// or a truncated download (Unix keeps the unlinked inode alive until close).
func openSnapshotForDownload(dir, filename string) (*os.File, os.FileInfo, error) {
	path, err := snapshotPath(dir, filename)
	if err != nil {
		return nil, nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		f.Close()
		return nil, nil, errors.New("snapshot no longer a regular file")
	}
	return f, st, nil
}

func (a *App) handleDownloadBackup(c *gin.Context) {
	// Resolve and open the snapshot under lock; release it before streaming.
	// On Linux the FD stays valid if another request deletes the old backup.
	backupMu.Lock()
	b, ok := a.findBackup(c)
	var f *os.File
	var st os.FileInfo
	var err error
	if ok {
		f, st, err = openSnapshotForDownload(a.backupDir(), b.Filename)
	}
	backupMu.Unlock()
	if !ok {
		return
	}
	if err != nil {
		c.JSON(404, gin.H{"error": "snapshot file unavailable"})
		return
	}
	defer f.Close()
	// The backup contains all panel credentials. Refuse to send it unless
	// its successful download has been recorded in the audit table.
	uid, _ := c.Get("uid")
	var uidU uint
	if u, ok := uid.(uint); ok {
		uidU = u
	}
	if err := a.DB.Create(&AuditLog{UserID: uidU, ServerID: "",
		Action: "GET /backups/:id/download", Target: b.Filename,
		IP: c.ClientIP(), Status: "ok", Detail: "download snapshot",
		CreatedAt: time.Now()}).Error; err != nil {
		c.JSON(503, gin.H{"error": "cannot audit snapshot download"})
		return
	}
	c.Header("Cache-Control", "private, no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("Content-Disposition", "attachment; filename="+strconv.Quote(b.Filename))
	c.DataFromReader(200, st.Size(), "application/octet-stream", f, nil)
}
func (a *App) deleteSnapshotLocked(b Backup) error {
	p, err := snapshotPath(a.backupDir(), b.Filename)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil {
		if err = os.Remove(p); err != nil {
			return err
		}
	}
	return a.DB.Transaction(func(tx *gorm.DB) error {
		if _, ok := maintenanceApps.Load(a); ok {
			if err := tx.Delete(&MaintenanceBackup{}, "backup_id = ?", b.ID).Error; err != nil {
				return err
			}
		}
		return tx.Delete(&b).Error
	})
}
func (a *App) handleDeleteBackup(c *gin.Context) {
	backupMu.Lock()
	defer backupMu.Unlock()
	b, ok := a.findBackup(c)
	if !ok {
		return
	}
	if err := a.deleteSnapshotLocked(b); err != nil {
		c.JSON(500, gin.H{"error": "delete failed; metadata retained for retry"})
		return
	}
	c.JSON(200, gin.H{"ok": true})
}

// validateSnapshot checks the entire SQLite file and panel schema, not just a header.
func validateSnapshot(path string) error {
	u := sqliteFileURL(path)
	db, err := sql.Open("sqlite", u.String()+"?mode=ro&immutable=1")
	if err != nil {
		return err
	}
	defer db.Close()
	var result string
	if err := db.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil {
		return fmt.Errorf("snapshot integrity check: %w", err)
	}
	if result != "ok" {
		return errors.New("snapshot integrity check failed")
	}
	for _, q := range []string{"SELECT id, username, password_hash FROM users LIMIT 0", "SELECT id FROM settings LIMIT 0", "SELECT id, filename FROM backups LIMIT 0"} {
		rows, err := db.Query(q)
		if err != nil {
			return errors.New("snapshot panel schema missing")
		}
		rows.Close()
	}
	return nil
}

func stageRestore(src, dataDir string) error {
	pending := filepath.Join(dataDir, pendingRestoreName)
	if _, err := os.Lstat(pending); err == nil {
		return errors.New("restore already pending")
	} else if !os.IsNotExist(err) {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(dataDir, ".restore-stage-*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	defer os.Remove(tmp)
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := validateSnapshot(tmp); err != nil {
		return err
	}
	return atomicReplaceFile(tmp, pending)
}

// ApplyPendingRestore MUST run before OpenDB and before any worker/server starts.
// On failure startup must stop. The old DB is never overwritten by a partial copy.
func ApplyPendingRestore(dataDir string) error {
	pending := filepath.Join(dataDir, pendingRestoreName)
	if _, err := os.Lstat(pending); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := snapshotPath(dataDir, pendingRestoreName); err != nil {
		return err
	}
	if err := validateSnapshot(pending); err != nil {
		return err
	}
	target := filepath.Join(dataDir, "panel.db")
	// Flush previous WAL before removing sidecars; no live process may own this DB.
	if _, err := os.Stat(target); err == nil {
		u := sqliteFileURL(target)
		db, err := sql.Open("sqlite", u.String()+"?mode=rw")
		if err != nil {
			return err
		}
		var busy, logPages, checkpointed int
		err = db.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logPages, &checkpointed)
		closeErr := db.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		if busy != 0 {
			return errors.New("database busy; cannot restore")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := os.Remove(target + suffix); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove stale database sidecar: %w", err)
		}
	}
	return atomicReplaceFile(pending, target)
}

// Restore is staged while DB stays live. Actual replacement happens before next OpenDB.
func (a *App) handleRestoreBackup(c *gin.Context) {
	var in struct {
		Confirm bool `json:"confirm"`
	}
	if c.Request.ContentLength > 0 {
		_ = c.ShouldBindJSON(&in)
	}
	if !in.Confirm && c.Query("confirm") != "true" {
		c.JSON(400, gin.H{"error": "explicit confirmation required", "code": "confirmation_required"})
		return
	}
	if _, ok := maintenanceApps.Load(a); !ok {
		c.JSON(503, gin.H{"error": "safe restore startup integration is not initialized"})
		return
	}
	backupMu.Lock()
	defer backupMu.Unlock()
	b, ok := a.findBackup(c)
	if !ok {
		return
	}
	src, err := snapshotPath(a.backupDir(), b.Filename)
	if err != nil {
		c.JSON(400, gin.H{"error": "snapshot file unavailable"})
		return
	}
	if err := validateSnapshot(src); err != nil {
		c.JSON(400, gin.H{"error": "invalid or corrupt panel snapshot"})
		return
	}
	if _, err := os.Lstat(filepath.Join(a.Cfg.DataDir, pendingRestoreName)); !os.IsNotExist(err) {
		c.JSON(409, gin.H{"error": "a restore is already pending or staging unavailable"})
		return
	}
	safety, err := a.createSnapshotLocked(false)
	if err != nil {
		c.JSON(500, gin.H{"error": "pre-restore safety snapshot failed"})
		return
	}
	if err := stageRestore(src, a.Cfg.DataDir); err != nil {
		c.JSON(500, gin.H{"error": "restore staging failed; current database unchanged"})
		return
	}
	c.JSON(200, gin.H{"ok": true, "restarting": true, "safety_backup": safety.Filename})
	go func() { time.Sleep(time.Second); os.Exit(0) }()
}

// safeJoin retained for existing callers; file operations use snapshotPath instead.
func safeJoin(dir, name string) string {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name {
		return filepath.Join(dir, "invalid")
	}
	return filepath.Join(dir, name)
}

type backupListItem struct {
	Backup
	Available bool `json:"available"`
}

func (a *App) handleListBackups(c *gin.Context) {
	var rows []Backup
	if err := a.DB.Order("id desc").Find(&rows).Error; err != nil {
		c.JSON(500, gin.H{"error": "list snapshots failed"})
		return
	}
	items := make([]backupListItem, 0, len(rows))
	for _, b := range rows {
		available := false
		if path, err := snapshotPath(a.backupDir(), b.Filename); err == nil {
			if st, err := os.Stat(path); err == nil {
				available = b.Size > 0 && st.Size() == b.Size
			}
		}
		items = append(items, backupListItem{Backup: b, Available: available})
	}
	c.Header("Cache-Control", "private, no-store")
	c.JSON(200, gin.H{"items": items})
}
