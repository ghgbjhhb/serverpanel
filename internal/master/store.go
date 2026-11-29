package master

import (
	"log"
	"os"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"github.com/glebarez/sqlite"
)

func sqliteDSN(path string) string {
	pragmas := "_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	if strings.Contains(path, "?") {
		return path + "&" + pragmas
	}
	return path + "?" + pragmas
}

// OpenDB 打开 sqlite（纯 Go 驱动，无需 CGO，方便单二进制分发）。
// 复用说明：1Panel 用 sqlite/mysql 双后端；本项目一期只做 sqlite，
// 通过 gorm 方言隔离，后续加 mysql 只需换 driver + DSN。
// 日志级别：SLOW 阈值外默认 Warn；忽略 record not found——
// 告警去重/流量检查点每 15s 必然命中一次 not found，打成日志纯属噪音。
func OpenDB(path string) (*gorm.DB, error) {
	lvl := logger.Warn
	if os.Getenv("DB_LOG") == "info" {
		lvl = logger.Info
	}
	db, err := gorm.Open(sqlite.Open(sqliteDSN(path)), &gorm.Config{
		Logger: logger.New(log.New(os.Stderr, "\r\n", log.LstdFlags), logger.Config{
			SlowThreshold:             200 * time.Millisecond,
			LogLevel:                  lvl,
			IgnoreRecordNotFoundError: true,
			Colorful:                  false,
		}),
	})
	if err != nil {
		return nil, err
	}
	// SQLite 单写者语义：连接池收窄到 1 个连接，避免进程内多连接并发写
	// 触发 SQLITE_BUSY/LOCKED（busy_timeout 只能缓解跨进程竞争）。
	// 取不到底层 *sql.DB 时保持驱动默认，不阻断启动。
	if sqlDB, sqlErr := db.DB(); sqlErr == nil {
		sqlDB.SetMaxOpenConns(1)
		sqlDB.SetMaxIdleConns(1)
	}
	if err := db.AutoMigrate(AllModels()...); err != nil {
		return nil, err
	}
	return db, nil
}

// MetricsModels 高写入/大体积的时序表：独立 metrics.db 只迁这两张表。
func MetricsModels() []any { return []any{&ServerMetric{}, &NetworkProbeSample{}} }

// OpenMetricsDB 打开独立的时序库（与主库分开，避免 400MB 历史数据拖慢配置/资产查询）。
// auto_vacuum(INCREMENTAL) 让 janitor 每轮的 incremental_vacuum 真正回收空页。
func OpenMetricsDB(path string) (*gorm.DB, error) {
	lvl := logger.Warn
	if os.Getenv("DB_LOG") == "info" {
		lvl = logger.Info
	}
	dsn := sqliteDSN(path) + "&_pragma=auto_vacuum(INCREMENTAL)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.New(log.New(os.Stderr, "\r\n", log.LstdFlags), logger.Config{
			SlowThreshold:             200 * time.Millisecond,
			LogLevel:                  lvl,
			IgnoreRecordNotFoundError: true,
			Colorful:                  false,
		}),
	})
	if err != nil {
		return nil, err
	}
	if sqlDB, sqlErr := db.DB(); sqlErr == nil {
		sqlDB.SetMaxOpenConns(1)
		sqlDB.SetMaxIdleConns(1)
	}
	if err := db.AutoMigrate(MetricsModels()...); err != nil {
		return nil, err
	}
	return db, nil
}

// migrateLegacyRules splits the old mixed `rules` table (firewall+realm
// both mapped to it) into firewall_rules / realm_rules.
// 幂等 guard：事务内迁移+删除，崩溃重试不翻倍。
func migrateLegacyRules(db *gorm.DB) {
	if db == nil || !db.Migrator().HasTable("rules") {
		return
	}
	_ = db.Transaction(func(tx *gorm.DB) error {
		if tx.Migrator().HasTable("firewall_rules") {
			if err := tx.Exec(`INSERT INTO firewall_rules (server_id, protocol, port_start, port_end, source, action, comment, enabled)
				SELECT server_id, protocol, port_start, port_end, COALESCE(source,''), COALESCE(action,''), COALESCE(comment,''), enabled
				FROM rules WHERE IFNULL(port_start, 0) >= 1 AND NOT EXISTS (
					SELECT 1 FROM firewall_rules fr WHERE fr.server_id = rules.server_id
					AND fr.protocol = rules.protocol AND fr.port_start = rules.port_start AND fr.port_end = rules.port_end
				)`).Error; err != nil {
				return err
			}
		}
		if tx.Migrator().HasTable("realm_rules") {
			if err := tx.Exec(`INSERT INTO realm_rules (server_id, name, protocol, listen_addr, remote_addr, enabled, status)
				SELECT server_id, COALESCE(name,''), COALESCE(protocol,'tcp'), listen_addr, remote_addr, enabled, COALESCE(status,'')
				FROM rules WHERE IFNULL(listen_addr, '') != '' AND NOT EXISTS (
					SELECT 1 FROM realm_rules rr WHERE rr.server_id = rules.server_id AND rr.listen_addr = rules.listen_addr
				)`).Error; err != nil {
				return err
			}
		}
		return tx.Migrator().DropTable("rules")
	})
}

// MigrateMetricsToDedicatedDB 将旧主库中的指标/探针平滑搬到独立 metrics.db。
// 只在配置了独立库时生效；分批 Go 读 + 幂等写入，避免跨库 ATTACH 的锁/盘问题。
// 迁移成功后删掉主库旧表并 VACUUM 主库回收已删页（线上约 90MB）。
func (a *App) MigrateMetricsToDedicatedDB() error {
	if a == nil || a.MetricsDB == nil || a.MetricsDB == a.DB {
		return nil
	}
	src, dst := a.DB, a.metricsDB()
	if src == nil || dst == nil {
		return nil
	}
	metricKeep := a.Cfg.MetricKeep
	if metricKeep <= 0 {
		metricKeep = 7 * 24 * time.Hour
	}
	now := time.Now()
	metricCutoff := now.Add(-metricKeep)
	probeCutoff := now.Add(-7 * 24 * time.Hour)

	// 只有目标表为空时才拷贝：重启后旧表若尚在（上次 DROP 前崩溃）也不重复写。
	var dstMetricCount int64
	if err := dst.Model(&ServerMetric{}).Count(&dstMetricCount).Error; err != nil {
		return err
	}
	if dstMetricCount == 0 && src.Migrator().HasTable(&ServerMetric{}) {
		var total int64
		src.Model(&ServerMetric{}).Where("created_at >= ?", metricCutoff).Count(&total)
		const batch = 1000
		for offset := int64(0); offset < total; offset += batch {
			var rows []ServerMetric
			// 独立只读变量 + Limit/Offset：不触碰外层任何事务句柄。
			if err := src.Model(&ServerMetric{}).
				Where("created_at >= ?", metricCutoff).
				Order("id ASC").Offset(int(offset)).Limit(batch).Find(&rows).Error; err != nil {
				return err
			}
			if len(rows) == 0 {
				break
			}
			// INSERT OR IGNORE 保幂等（ID 冲突跳过）。
			if err := retrySQLiteWrite(func() error {
				return dst.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&rows, batch).Error
			}); err != nil {
				return err
			}
		}
	}

	var dstProbeCount int64
	if err := dst.Model(&NetworkProbeSample{}).Count(&dstProbeCount).Error; err != nil {
		return err
	}
	if dstProbeCount == 0 && src.Migrator().HasTable(&NetworkProbeSample{}) {
		var total int64
		src.Model(&NetworkProbeSample{}).Where("sampled_at >= ?", probeCutoff).Count(&total)
		const batch = 1000
		for offset := int64(0); offset < total; offset += batch {
			var rows []NetworkProbeSample
			if err := src.Model(&NetworkProbeSample{}).
				Where("sampled_at >= ?", probeCutoff).
				Order("id ASC").Offset(int(offset)).Limit(batch).Find(&rows).Error; err != nil {
				return err
			}
			if len(rows) == 0 {
				break
			}
			if err := retrySQLiteWrite(func() error {
				return dst.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&rows, batch).Error
			}); err != nil {
				return err
			}
		}
	}

	// 迁完（或目标此前已有数据）才删主库旧表：DROP + VACUUM 一次性回收空页。
	if src.Migrator().HasTable(&ServerMetric{}) || src.Migrator().HasTable(&NetworkProbeSample{}) {
		if err := retrySQLiteWrite(func() error {
			return src.Migrator().DropTable(&ServerMetric{}, &NetworkProbeSample{})
		}); err != nil {
			return err
		}
		if err := src.Exec("VACUUM").Error; err != nil {
			return err
		}
	}
	var migratedMetrics, migratedProbes int64
	dst.Model(&ServerMetric{}).Count(&migratedMetrics)
	dst.Model(&NetworkProbeSample{}).Count(&migratedProbes)
	log.Printf("metrics split: migrated %d server_metrics + %d network_probe_samples into dedicated DB; main DB vacuumed", migratedMetrics, migratedProbes)
	return nil
}
