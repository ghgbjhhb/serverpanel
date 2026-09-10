package master

import (
	"bytes"
	"os"
	"path/filepath"
	"time"

	"github.com/gin-gonic/gin"
)

// backupDir stores sqlite snapshots.
func (a *App) backupDir() string {
	d := filepath.Join(a.Cfg.DataDir, "backups")
	_ = os.MkdirAll(d, 0755)
	return d
}

func (a *App) dbPath() string { return filepath.Join(a.Cfg.DataDir, "panel.db") }

// handleCreateBackup snapshots panel.db via VACUUM INTO (online-safe).
func (a *App) handleCreateBackup(c *gin.Context) {
	name := "backup-" + time.Now().Format("20060102-150405") + ".db"
	dst := filepath.Join(a.backupDir(), name)
	if err := a.DB.Exec("VACUUM INTO ?", dst).Error; err != nil {
		c.JSON(500, gin.H{"error": "snapshot fail"})
		return
	}
	st, _ := os.Stat(dst)
	b := Backup{Filename: name, Version: "v1", Size: st.Size(), CreatedAt: time.Now()}
	a.DB.Create(&b)
	c.JSON(200, b)
}

// handleDownloadBackup downloads a snapshot.
func (a *App) handleDownloadBackup(c *gin.Context) {
	var b Backup
	if err := a.DB.First(&b, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	c.FileAttachment(safeJoin(a.backupDir(), b.Filename), b.Filename)
}

// handleDeleteBackup removes snapshot row + file.
func (a *App) handleDeleteBackup(c *gin.Context) {
	var b Backup
	if err := a.DB.First(&b, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	_ = os.Remove(safeJoin(a.backupDir(), b.Filename))
	a.DB.Delete(&b)
	c.JSON(200, gin.H{"ok": true})
}

// handleRestoreBackup replaces panel.db with a snapshot and exits;
// systemd restarts the process on the restored DB. Header-validated.
func (a *App) handleRestoreBackup(c *gin.Context) {
	var b Backup
	if err := a.DB.First(&b, c.Param("id")).Error; err != nil {
		c.JSON(404, gin.H{"error": "not found"})
		return
	}
	raw, err := os.ReadFile(safeJoin(a.backupDir(), b.Filename))
	if err != nil || !bytes.HasPrefix(raw, []byte("SQLite format 3\x00")) {
		c.JSON(400, gin.H{"error": "bad snapshot"})
		return
	}
	sqlDB, err := a.DB.DB()
	if err != nil {
		c.JSON(500, gin.H{"error": "db fail"})
		return
	}
	_ = sqlDB.Close()
	if err := os.WriteFile(a.dbPath(), raw, 0644); err != nil {
		c.JSON(500, gin.H{"error": "restore fail"})
		return
	}
	go func() { time.Sleep(time.Second); os.Exit(0) }()
	c.JSON(200, gin.H{"ok": true, "restarting": true})
}

// safeJoin keeps paths inside dir (no traversal).
func safeJoin(dir, name string) string {
	if filepath.Base(name) != name {
		return filepath.Join(dir, "invalid")
	}
	return filepath.Join(dir, name)
}

// handleListBackups lists snapshots.
func (a *App) handleListBackups(c *gin.Context) {
	var rows []Backup
	a.DB.Order("id desc").Find(&rows)
	c.JSON(200, gin.H{"items": rows})
}
