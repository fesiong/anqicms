package provider

import (
	"log/slog"

	"gorm.io/gorm"

	"kandaoni.com/anqicms/library/dialect"
)

// SyncSequenceAfterExplicitID 在「按调用方传入的主键新建记录」成功后调用：
// 把该表在 PostgreSQL 上的 serial 序列推进到 max(id)，让下一次自增插入不再
// 复用已被占用的 ID（否则报 duplicate key ... 23505）。
//
// MySQL 的 AUTO_INCREMENT 会随显式 ID 插入自动前移，非 PG 或 nil DB 直接 no-op。
// 只同步指定的一张表，避免每次都对全部序列逐个 setval。
func SyncSequenceAfterExplicitID(db *gorm.DB, table string) {
	if db == nil || table == "" {
		return
	}
	if err := dialect.SyncSerialSequencesForTables(db, table); err != nil {
		slog.Error("同步 PostgreSQL 自增序列失败", "table", table, "error", err)
	}
}
