package master

import (
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/glebarez/sqlite"
)

// OpenDB 打开 sqlite（纯 Go 驱动，无需 CGO，方便单二进制分发）。
// 复用说明：1Panel 用 sqlite/mysql 双后端；本项目一期只做 sqlite，
// 通过 gorm 方言隔离，后续加 mysql 只需换 driver + DSN。
func OpenDB(path string) (*gorm.DB, error) {
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, err
	}
	if err := db.AutoMigrate(AllModels()...); err != nil {
		return nil, err
	}
	return db, nil
}
