package provider

import (
	"fmt"
	"log"

	"kandaoni.com/anqicms/library/dialect"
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

	d := dialect.Of(w.DB)
	isPG := d.Kind() == dialect.Postgres

	var existed bool
	if isPG {
		var err error
		existed, err = d.IndexExists(w.DB, table, index)
		if err != nil {
			return fmt.Errorf("查询索引 %s 失败：%w", index, err)
		}
	} else {
		var count int64
		if err := w.DB.Raw(
			"SELECT COUNT(*) FROM information_schema.STATISTICS "+
				"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ?",
			table, index).Scan(&count).Error; err != nil {
			return fmt.Errorf("查询索引 %s 失败：%w", index, err)
		}
		existed = count > 0
	}

	if existed {
		if isPG {
			uniq, err := d.IndexIsUnique(w.DB, table, index)
			if err != nil {
				return fmt.Errorf("查询索引 %s 唯一性失败：%w", index, err)
			}
			if uniq {
				return nil
			}
		} else {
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
		}
	}

	// 保留每组 md5 里 id 最小的一行。md5 为 NULL 的行唯一索引允许重复，不用动；
	// 空串之间会互相冲突（NULL 不冲突、'' 冲突），所以必须一起清掉——
	// 早先的 WHERE 多写了 `AND t1.md5 <> ''`，遇到空串重复行时 ALTER 会直接失败。
	//
	// ⚠️ 去重必须赶在 DROP INDEX 之前：旧代码先删掉 md5 上唯一的索引再跑自连接
	// DELETE，md5 无索引时自连接退化成 O(n²) 全表嵌套循环（EXPLAIN: ALL × ALL /
	// Range checked for each record），40w 行实测半小时跑不完。本函数挂在
	// InitModelData 里，站点初始化期间整站被闸门挡住 —— 等于升级窗口打不开站。
	//
	// 用 MIN(id) 派生表替代自连接：GROUP BY md5 + HAVING COUNT(*)>1 一次扫描
	// 找出有重复的组，DELETE 再按 md5 连回原表删掉每组非最小 id 的行。
	// 即使 md5 没有索引（老站点 idx_md5 不存在），派生表物化后自带哈希键，
	// 整体仍是 O(n) 扫描；有普通索引时 GROUP BY 走索引扫描更快。
	// 100k 行无索引实测 0.13s（旧写法 15s 仍未完成）。
	// PostgreSQL 不支持 MySQL 的多表 DELETE，改写为 DELETE ... USING 保持同一形状：
	// MIN(id) 派生表物化后自带哈希键，仍是 O(n) 扫描。
	deleteSQL := "DELETE t1 FROM `" + table + "` t1 INNER JOIN (" +
		"SELECT md5, MIN(id) AS keep_id FROM `" + table + "` " +
		"WHERE md5 IS NOT NULL GROUP BY md5 HAVING COUNT(*) > 1" +
		") t2 ON t1.md5 = t2.md5 AND t1.id > t2.keep_id"
	if isPG {
		quoted := d.QuoteIdent(table)
		deleteSQL = "DELETE FROM " + quoted + " AS t1 USING (" +
			"SELECT md5, MIN(id) AS keep_id FROM " + quoted + " " +
			"WHERE md5 IS NOT NULL GROUP BY md5 HAVING COUNT(*) > 1" +
			") AS t2 WHERE t1.md5 = t2.md5 AND t1.id > t2.keep_id"
	}
	if err := w.DB.Exec(deleteSQL).Error; err != nil {
		return fmt.Errorf("清理 %s 重复 md5 失败：%w", table, err)
	}

	// 去重完成后才删旧的非唯一索引：去重期间留着它让 GROUP BY / JOIN 走索引。
	if existed {
		var err error
		if isPG {
			err = dialect.DropIndex(w.DB, table, index)
		} else {
			err = w.DB.Exec("ALTER TABLE `" + table + "` DROP INDEX `" + index + "`").Error
		}
		if err != nil {
			return fmt.Errorf("删除非唯一索引 %s 失败：%w", index, err)
		}
	}

	var createErr error
	if isPG {
		createErr = dialect.AddIndexIfMissing(w.DB, table, index, true, "md5")
	} else {
		createErr = w.DB.Exec(dialect.Q(w.DB, "ALTER TABLE `"+table+"` ADD UNIQUE INDEX `"+index+"` (`md5`)")).Error
	}
	if createErr != nil {
		return fmt.Errorf("创建唯一索引 %s 失败：%w", index, createErr)
	}
	log.Printf("已为 %s.md5 补建唯一索引 %s", table, index)
	return nil
}
