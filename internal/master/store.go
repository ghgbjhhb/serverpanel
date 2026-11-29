package master

import (
	"log"
	"os"
	"strings"
	"time"

	"gorm.io/gorm"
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
