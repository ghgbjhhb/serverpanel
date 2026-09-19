package realm

import (
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"path/filepath"
	"testing"
)

func TestSyncNeverConfiguredAndDeleted(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "realm.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer sqlDB.Close()
	New(db)
	old := Sender
	defer func() { Sender = old }()
	calls := 0
	var sent []Rule
	Sender = func(_ string, r []Rule) error { calls++; sent = r; return nil }
	PushAll(db, "node")
	if calls != 0 {
		t.Fatal("new unconfigured node received realm config")
	}
	r := Rule{ServerID: "node", Enabled: true}
	if err := db.Create(&r).Error; err != nil {
		t.Fatal(err)
	}
	PushAll(db, "node")
	if calls != 1 || len(sent) != 1 {
		t.Fatal(calls, sent)
	}
	if err := db.Delete(&r).Error; err != nil {
		t.Fatal(err)
	}
	// The managed marker persists even when deleting the last rule while offline.
	PushAll(db, "node")
	if calls != 2 || len(sent) != 0 {
		t.Fatal(calls, sent)
	}
	if RenderTOML(sent) != "endpoints = []\n" {
		t.Fatal(RenderTOML(sent))
	}
	PushAll(db, "fresh-node")
	if calls != 2 {
		t.Fatal("unrelated node received empty config")
	}
}
