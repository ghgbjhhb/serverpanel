package master

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/example/server-panel/internal/proto"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type retryableSQLiteTestError struct{ code int }

func (e retryableSQLiteTestError) Error() string { return "sqlite error" }
func (e retryableSQLiteTestError) Code() int     { return e.code }

func TestSQLiteWriteRetryOnlyOnLockContention(t *testing.T) {
	for _, code := range []int{5, 6, 261, 262} {
		if !isSQLiteWriteContention(fmt.Errorf("wrapped: %w", retryableSQLiteTestError{code: code})) {
			t.Fatalf("SQLite contention code %d should retry", code)
		}
	}
	for _, code := range []int{10, 11, 13, 19, 26} {
		if isSQLiteWriteContention(retryableSQLiteTestError{code: code}) {
			t.Fatalf("unsafe retry for SQLite error code %d", code)
		}
	}
	if isSQLiteWriteContention(errors.New("database is locked")) {
		t.Fatal("untyped lookalike error must not be classified as SQLite")
	}
	n := 0
	err := retrySQLiteWrite(func() error {
		n++
		if n < 3 {
			return retryableSQLiteTestError{code: 5}
		}
		return nil
	})
	if err != nil || n != 3 {
		t.Fatalf("retry did not recover: attempts=%d err=%v", n, err)
	}
	n = 0
	err = retrySQLiteWrite(func() error {
		n++
		return retryableSQLiteTestError{code: 19}
	})
	if err == nil || n != 1 {
		t.Fatalf("constraint error must not retry: attempts=%d err=%v", n, err)
	}
	n = 0
	err = retrySQLiteWrite(func() error {
		n++
		return retryableSQLiteTestError{code: 6}
	})
	if err == nil || n != 3 {
		t.Fatalf("persistent lock must stop after bounded retries: attempts=%d err=%v", n, err)
	}
}

func TestMetricWriteFailureDoesNotAdvanceTrafficCheckpoint(t *testing.T) {
	a := testApp(t)
	serverID := "metric-write-failure"
	if err := a.DB.Create(&Server{ID: serverID, Name: "fail-test", Status: "online"}).Error; err != nil {
		t.Fatal(err)
	}
	trigger := `CREATE TRIGGER fail_metric_insert BEFORE INSERT ON server_metrics
	BEGIN SELECT RAISE(ABORT, 'test rejected insert'); END;`
	if err := a.DB.Exec(trigger).Error; err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC)
	first := metricsJob{
		serverID: serverID,
		raw:      json.RawMessage(`{"cpu_usage":17}`),
		m:        proto.MetricsPayload{CPUUsage: 17, NetTotalRx: 100, NetTotalTx: 200},
		at:       at,
	}
	a.processMetricsJob(first)
	var num int64
	if err := a.DB.Model(&TrafficCheckpoint{}).Where("server_id = ?", serverID).Count(&num).Error; err != nil {
		t.Fatal(err)
	}
	if num != 0 {
		t.Fatalf("traffic checkpoint advanced despite failed metric write: %d", num)
	}
	if err := a.DB.Model(&ServerMetric{}).Where("server_id = ?", serverID).Count(&num).Error; err != nil {
		t.Fatal(err)
	}
	if num != 0 {
		t.Fatalf("failed metric was unexpectedly stored: %d", num)
	}
	if err := a.DB.Exec("DROP TRIGGER fail_metric_insert").Error; err != nil {
		t.Fatal(err)
	}
	first.at = at.Add(time.Minute)
	first.m.NetTotalRx, first.m.NetTotalTx = 160, 280
	a.processMetricsJob(first)
	var cp TrafficCheckpoint
	if err := a.DB.Where("server_id = ?", serverID).First(&cp).Error; err != nil {
		t.Fatal(err)
	}
	if cp.RX != "160" || cp.TX != "280" || !cp.At.Equal(first.at) {
		t.Fatalf("first valid checkpoint incorrect: %+v", cp)
	}
	if err := a.DB.Model(&ServerMetric{}).Where("server_id = ?", serverID).Count(&num).Error; err != nil {
		t.Fatal(err)
	}
	if num != 1 {
		t.Fatalf("expected exactly one persisted metric sample, got %d", num)
	}
}

// Test the actual pure-Go SQLite driver's error wrapping, not only a fake
// Code() implementation, using two independent connections to a scratch DB.
func TestSQLiteBusyErrorFromDriverIsRecognized(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "busy.db") +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(2)"
	a, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	b, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	for _, db := range []*gorm.DB{a, b} {
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		sqlDB.SetMaxOpenConns(1)
		defer sqlDB.Close()
	}
	if err := a.Exec("CREATE TABLE contention_test (n INTEGER)").Error; err != nil {
		t.Fatal(err)
	}
	raw, _ := a.DB()
	conn, err := raw.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	defer conn.ExecContext(context.Background(), "ROLLBACK")
	err = b.Exec("INSERT INTO contention_test (n) VALUES (1)").Error
	if err == nil || !isSQLiteWriteContention(err) {
		t.Fatalf("real SQLITE_BUSY must be recognized, got: %T %v", err, err)
	}
}
