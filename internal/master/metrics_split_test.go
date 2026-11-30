package master

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/example/server-panel/internal/modules"
	"github.com/example/server-panel/internal/proto"
)

// newSplitTestApp 构造双库 App（文件 DB，便于 VACUUM），不经 NewApp 的 InitTraffic。
func newSplitTestApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	db, err := OpenDB(filepath.Join(dir, "main.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&TrafficDay{}, &TrafficCheckpoint{}); err != nil {
		t.Fatal(err)
	}
	metricsDB, err := OpenMetricsDB(filepath.Join(dir, "metrics.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, _ := metricsDB.DB(); sqlDB != nil {
			_ = sqlDB.Close()
		}
		if sqlDB, _ := db.DB(); sqlDB != nil {
			_ = sqlDB.Close()
		}
	})
	cfg := DefaultConfig()
	cfg.DataDir = dir
	cfg.JWTSecret = "split-test"
	cfg.MetricsQueue = 16
	app := NewAppWithMetrics(cfg, db, metricsDB)
	app.StartMetricsLoop()
	hash, _ := HashPassword("admin123")
	if err := db.Create(&User{Username: "admin", PasswordHash: hash, Status: "active"}).Error; err != nil {
		t.Fatal(err)
	}
	loginIPBucket = newBucket(1000, time.Minute)
	modules.Reset()
	return app
}

func TestMetricsSplitWritesAndQueries(t *testing.T) {
	app := newSplitTestApp(t)
	sid := "split-1"
	if err := app.DB.Create(&Server{ID: sid, Name: "split", Status: "online"}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	job := metricsJob{
		serverID: sid,
		raw:      json.RawMessage(`{"cpu_usage":17}`),
		m:        proto.MetricsPayload{CPUUsage: 17, NetTotalRx: 100, NetTotalTx: 200},
		at:       now,
	}
	app.processMetricsJob(job)

	var mainCount, metricsCount int64
	app.DB.Model(&ServerMetric{}).Count(&mainCount)
	app.MetricsDB.Model(&ServerMetric{}).Count(&metricsCount)
	if mainCount != 0 || metricsCount != 1 {
		t.Fatalf("metric routing wrong: main=%d metrics=%d", mainCount, metricsCount)
	}
	var s Server
	if err := app.DB.First(&s, "id = ?", sid).Error; err != nil || s.LastMetrics == "" {
		t.Fatalf("last_metrics snapshot missing: err=%v raw=%q", err, s.LastMetrics)
	}

	// 探针写入独立库。
	probeJob := networkProbeJob{serverID: sid, payload: proto.NetworkProbePayload{
		SampledAt: now.UnixMilli(),
		Results: []proto.NetworkProbeResult{
			{Carrier: "telecom", Target: "1.1.1.1", Sent: 5, Received: 4, LatencyMS: 30},
		},
	}}
	app.processNetworkProbeJob(probeJob)
	app.DB.Model(&NetworkProbeSample{}).Count(&mainCount)
	app.MetricsDB.Model(&NetworkProbeSample{}).Count(&metricsCount)
	if mainCount != 0 || metricsCount != 1 {
		t.Fatalf("probe routing wrong: main=%d metrics=%d", mainCount, metricsCount)
	}

	// 查询 API 必须从时序库读到数据。
	rows, err := app.queryMetricHistory(sid, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil || len(rows) != 1 {
		t.Fatalf("queryMetricHistory: rows=%d err=%v", len(rows), err)
	}
	hourly, err := app.QueryHourly(sid, 1)
	if err != nil || hourly == nil || hourly.LastSample == nil {
		t.Fatalf("QueryHourly: %+v err=%v", hourly, err)
	}
	probes := app.GetLatestProbes()
	if len(probes[sid]) != 1 || probes[sid]["telecom"].LatencyMS != 30 {
		t.Fatalf("GetLatestProbes: %#v", probes)
	}

	// 生产环境迁移后，主库已不存在两张时序表。
	if err := app.MigrateMetricsToDedicatedDB(); err != nil {
		t.Fatal(err)
	}
	if app.DB.Migrator().HasTable(&ServerMetric{}) || app.DB.Migrator().HasTable(&NetworkProbeSample{}) {
		t.Fatal("legacy metrics tables remain in main database")
	}

	// 删除服务器：主事务 + 时序库清理均正常。
	tk := login(t, app)
	r := app.Router()
	w := httptest.NewRecorder()
	req := httptest.NewRequest("DELETE", "/api/v1/servers/"+sid+"?confirm=true", nil)
	req.Header.Set("Authorization", "Bearer "+tk)
	r.ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatalf("delete code=%d body=%s", w.Code, w.Body.String())
	}
	// A queued sample can still be delivered after the deletion response.
	app.processMetricsJob(job)
	app.processNetworkProbeJob(probeJob)
	app.MetricsDB.Model(&ServerMetric{}).Count(&metricsCount)
	if metricsCount != 0 {
		t.Fatalf("metrics remain after delete: %d", metricsCount)
	}
	app.MetricsDB.Model(&NetworkProbeSample{}).Count(&metricsCount)
	if metricsCount != 0 {
		t.Fatalf("probes remain after delete: %d", metricsCount)
	}
}

func TestMigrateMetricsToDedicatedDB(t *testing.T) {
	app := newSplitTestApp(t)
	now := time.Now().UTC()
	recent := now.Add(-2 * 24 * time.Hour)
	old := now.Add(-30 * 24 * time.Hour)

	// 旧主库中写入近 7 天 + 过期数据（模拟历史单库部署）。
	oldMetrics := []ServerMetric{
		{ServerID: "s1", CreatedAt: recent, CPUUsage: 10},
		{ServerID: "s1", CreatedAt: old, CPUUsage: 99},
	}
	oldProbes := []NetworkProbeSample{
		{ServerID: "s1", Carrier: "telecom", SampledAt: recent, Sent: 5, Received: 4},
		{ServerID: "s1", Carrier: "telecom", SampledAt: old, Sent: 5, Received: 5},
	}
	for _, row := range oldMetrics {
		if err := app.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range oldProbes {
		if err := app.DB.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	if err := app.MigrateMetricsToDedicatedDB(); err != nil {
		t.Fatal(err)
	}

	// 近 7 天数据迁入独立库，过期数据被丢弃。
	var metrics []ServerMetric
	if err := app.MetricsDB.Find(&metrics).Error; err != nil || len(metrics) != 1 {
		t.Fatalf("migrated metrics: %d err=%v", len(metrics), err)
	}
	var probes []NetworkProbeSample
	if err := app.MetricsDB.Find(&probes).Error; err != nil || len(probes) != 1 {
		t.Fatalf("migrated probes: %d err=%v", len(probes), err)
	}
	// 主库旧表已删除。
	if app.DB.Migrator().HasTable(&ServerMetric{}) || app.DB.Migrator().HasTable(&NetworkProbeSample{}) {
		t.Fatal("legacy metric tables still present in main DB")
	}
	// 幂等：再次迁移不报错、不重复数据。
	if err := app.MigrateMetricsToDedicatedDB(); err != nil {
		t.Fatal(err)
	}
	if err := app.MetricsDB.Find(&metrics).Error; err != nil || len(metrics) != 1 {
		t.Fatalf("duplicate migration: %d err=%v", len(metrics), err)
	}
}

func TestMetricsFallbackToMainDB(t *testing.T) {
	// 单库模式（老测试语义）：metricsDB() 必须回退到 a.DB。
	app := testApp(t)
	if app.metricsDB() != app.DB {
		t.Fatal("single-DB app must fall back to a.DB")
	}
	if err := app.DB.Create(&ServerMetric{ServerID: "single", CreatedAt: time.Now().UTC()}).Error; err != nil {
		t.Fatal(err)
	}
	rows, err := app.queryMetricHistory("single", time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil || len(rows) != 1 {
		t.Fatalf("single-DB queryMetricHistory: rows=%d err=%v", len(rows), err)
	}
}

func TestMetricsMigrationResumesPartialCopy(t *testing.T) {
	app := newSplitTestApp(t)
	now := time.Now().UTC()
	metrics := []ServerMetric{
		{ID: 101, ServerID: "resume", CPUUsage: 1, CreatedAt: now},
		{ID: 102, ServerID: "resume", CPUUsage: 2, CreatedAt: now},
	}
	probes := []NetworkProbeSample{
		{ID: 101, ServerID: "resume", Carrier: "telecom", SampledAt: now, Sent: 1},
		{ID: 102, ServerID: "resume", Carrier: "mobile", SampledAt: now, Sent: 1},
	}
	for _, pair := range []struct{ source, copied interface{} }{
		{&metrics, &metrics[0]}, {&probes, &probes[0]},
	} {
		if err := app.DB.Create(pair.source).Error; err != nil {
			t.Fatal(err)
		}
		if err := app.MetricsDB.Create(pair.copied).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := app.MigrateMetricsToDedicatedDB(); err != nil {
			t.Fatal(err)
		}
		for _, model := range MetricsModels() {
			var count int64
			if err := app.MetricsDB.Model(model).Where("server_id = ?", "resume").Count(&count).Error; err != nil || count != 2 {
				t.Fatalf("partial copy lost rows: %T count=%d err=%v", model, count, err)
			}
			if app.DB.Migrator().HasTable(model) {
				t.Fatalf("source table remains: %T", model)
			}
		}
	}
}
