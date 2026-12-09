package provider

import (
	"fmt"
	"log"
)

// ensureTranslateTextUniqueIndex 把 translate_text_logs.md5 补成唯一索引。
//
// 为什么必须是唯一：
//   - 翻译缓存按 md5 查「这段文本是否翻过」，并发时（AI 引擎一个页面 90 个
//     goroutine）会同时 FirstOrCreate 同一段文本；没有唯一约束时 MySQL 不会
//     报错，而是插入多行重复记录，表随访问量膨胀。
//   - 有了唯一约束，并发插入的一方会拿到 1062，被 FirstOrCreate 的调用方忽略，
//     那一行本来就已存在，语义正确。
//
// 为什么不能只靠 AutoMigrateDB：它只在 last_run_version != config.Version 时跑，
// 已经升级过 3.8.x 的站点不会再迁移一次，索引永远建不上。
//
// 幂等：已是唯一索引直接返回；同名普通索引先删再建；建之前清掉重复行，
// 否则 ALTER 会因 Duplicate entry 失败。失败只记日志不让站点起不来。
func (w *Website) ensureTranslateTextUniqueIndex() error {
	const table = "translate_text_logs"
	const index = "idx_md5"
	if w.DB == nil || !w.DB.Migrator().HasTable(table) {
		return nil
	}
	if !w.DB.Migrator().HasColumn(table, "md5") {
		return nil
	}

	var existed int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.STATISTICS "+
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ?",
		table, index).Scan(&existed).Error; err != nil {
		return fmt.Errorf("查询索引 %s 失败：%w", index, err)
	}

	if existed > 0 {
		var nonUnique int
		if err := w.DB.Raw(
			"SELECT NON_UNIQUE FROM information_schema.STATISTICS "+
				"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ? LIMIT 1",
			table, index).Scan(&nonUnique).Error; err != nil {
			return fmt.Errorf("查询索引 %s 唯一性失败：%w", index, err)
		}
		if nonUnique == 0 {
			return nil
		}
		if err := w.DB.Exec("ALTER TABLE `" + table + "` DROP INDEX `" + index + "`").Error; err != nil {
			return fmt.Errorf("删除非唯一索引 %s 失败：%w", index, err)
		}
	}

	// 保留每组 md5 里 id 最小的一行。md5 为 NULL 的行唯一索引允许重复，不用动；
	// 空串之间会互相冲突（NULL 不冲突、'' 冲突），所以必须一起清掉——
	// 早先的 WHERE 多写了 `AND t1.md5 <> ''`，遇到空串重复行时 ALTER 会直接失败。
	if err := w.DB.Exec(
		"DELETE t1 FROM `" + table + "` t1 INNER JOIN `" + table + "` t2 " +
			"ON t1.md5 = t2.md5 AND t1.id > t2.id WHERE t1.md5 IS NOT NULL").Error; err != nil {
		return fmt.Errorf("清理 %s 重复 md5 失败：%w", table, err)
	}

	if err := w.DB.Exec("ALTER TABLE `" + table + "` ADD UNIQUE INDEX `" + index + "` (`md5`)").Error; err != nil {
		return fmt.Errorf("创建唯一索引 %s 失败：%w", index, err)
	}
	log.Printf("已为 %s.md5 补建唯一索引 %s", table, index)
	return nil
}
