package provider

// ai_article_plans 唯一索引迁移的回归护栏（3.8.8 升级故障）。
//
// 故障根因：唯一键直接建在 (type, keyword, place_id) 上，keyword 是
// varchar(250) utf8mb4，索引数据长度 1 + 1000 + 4 = 1005 字节，超过
// MyISAM 的 1000 字节与 InnoDB COMPACT 的 767 字节上限，老库升级报 Error 1071。
// 修复：改用完整关键词（小写）的 SHA-256 摘要列 keyword_hash，唯一键建在
// (type, keyword_hash, place_id)（261 字节），保留 utf8mb4、250 字符容量与
// 完整关键词判重语义。下面用临时库 + 真实数据库逐条验证这些契约。

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

const legacyAiArticlePlanColumns = "`id` int(10) unsigned NOT NULL AUTO_INCREMENT, " +
	"`created_time` bigint(20) DEFAULT NULL, " +
	"`updated_time` bigint(20) DEFAULT NULL, " +
	"`type` tinyint(1) NOT NULL DEFAULT 0, " +
	"`req_id` bigint(20) NOT NULL DEFAULT 0, " +
	"`language` varchar(10) NOT NULL DEFAULT '', " +
	"`to_language` varchar(10) NOT NULL DEFAULT '', " +
	"`keyword` varchar(250) NOT NULL DEFAULT '', " +
	"`demand` text DEFAULT NULL, " +
	"`article_id` bigint(20) NOT NULL DEFAULT 0, " +
	"`pay_count` int(10) NOT NULL DEFAULT 0, " +
	"`use_self` tinyint(1) NOT NULL DEFAULT 0, " +
	"`status` tinyint(1) NOT NULL DEFAULT 0, " +
	"PRIMARY KEY (`id`)"

// newAiArticlePlanTestDB 在本地数据库服务上创建一个独立的临时库并返回连接；
// 用例结束自动 DROP。连不上本地库时跳过（与其它数据库用例一致）。
func newAiArticlePlanTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	base := GetDefaultDB()
	if base == nil {
		t.Skip("本地无可用数据库，跳过")
	}
	name := fmt.Sprintf("anqi_aiplan_test_%d", time.Now().UnixNano()%1000000000)
	if err := base.Exec("CREATE DATABASE `" + name + "` DEFAULT CHARACTER SET utf8mb4").Error; err != nil {
		t.Skipf("无法创建临时库（跳过）：%v", err)
	}
	t.Cleanup(func() {
		_ = base.Exec("DROP DATABASE IF EXISTS `" + name + "`").Error
	})
	db, err := InitDB(&config.MysqlConfig{
		Host:     config.Server.Mysql.Host,
		Port:     config.Server.Mysql.Port,
		User:     config.Server.Mysql.User,
		Password: config.Server.Mysql.Password,
		Database: name,
	})
	if err != nil {
		t.Fatalf("连接临时库失败：%v", err)
	}
	return db
}

func createLegacyAiArticlePlanTable(t *testing.T, db *gorm.DB, engine, rowFormat string, withPlaceID bool) {
	t.Helper()
	cols := legacyAiArticlePlanColumns
	if withPlaceID {
		cols += ", `place_id` int(10) unsigned NOT NULL DEFAULT 0"
	}
	ddl := "CREATE TABLE `ai_article_plans` (" + cols + ") ENGINE=" + engine
	if rowFormat != "" {
		ddl += " ROW_FORMAT=" + rowFormat
	}
	ddl += " DEFAULT CHARSET=utf8mb4"
	if err := db.Exec(ddl).Error; err != nil {
		t.Fatalf("建旧表失败：%v", err)
	}
}

func insertLegacyAiArticlePlan(t *testing.T, db *gorm.DB, planType int, keyword string, placeID uint) {
	t.Helper()
	var hasPlaceID int64
	if err := db.Raw(
		"SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'ai_article_plans' AND COLUMN_NAME = 'place_id'").
		Scan(&hasPlaceID).Error; err != nil {
		t.Fatalf("读取列信息失败：%v", err)
	}
	var err error
	if hasPlaceID > 0 {
		err = db.Exec("INSERT INTO `ai_article_plans` (`type`, `keyword`, `place_id`) VALUES (?, ?, ?)",
			planType, keyword, placeID).Error
	} else {
		err = db.Exec("INSERT INTO `ai_article_plans` (`type`, `keyword`) VALUES (?, ?)",
			planType, keyword).Error
	}
	if err != nil {
		t.Fatalf("写入旧数据失败：%v", err)
	}
}

func assertAiArticlePlanFinalSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	cols, exists, err := aiArticlePlanUniqueIndexColumns(db)
	if err != nil {
		t.Fatalf("读取索引信息失败：%v", err)
	}
	if !exists {
		t.Fatal("唯一索引 uk_ai_plan_type_keyword_place 不存在")
	}
	if !aiArticlePlanUniqueIndexMatches(cols) {
		t.Fatalf("最终索引定义不符合预期：%s", formatAiArticlePlanIndexColumns(cols))
	}
	if len(cols) != 3 || cols[0].ColumnName != "type" || cols[1].ColumnName != "keyword_hash" || cols[2].ColumnName != "place_id" {
		t.Fatalf("索引列顺序不对：%s", formatAiArticlePlanIndexColumns(cols))
	}
	for _, c := range cols {
		if c.SubPart.Valid {
			t.Fatalf("最终索引不应是前缀索引：%s", formatAiArticlePlanIndexColumns(cols))
		}
	}
	var col struct {
		Charset   string `gorm:"column:charset"`
		MaxLen    int64  `gorm:"column:max_len"`
		ColumnTyp string `gorm:"column:column_type"`
	}
	if err := db.Raw(
		"SELECT `CHARACTER_SET_NAME` AS `charset`, `CHARACTER_MAXIMUM_LENGTH` AS `max_len`, `COLUMN_TYPE` AS `column_type` " +
			"FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'ai_article_plans' AND COLUMN_NAME = 'keyword'").
		Scan(&col).Error; err != nil {
		t.Fatalf("读取 keyword 列信息失败：%v", err)
	}
	if !strings.EqualFold(col.Charset, "utf8mb4") || col.MaxLen != 250 {
		t.Fatalf("keyword 列必须保持 utf8mb4 / 250 字符，实际：charset=%s max_len=%d type=%s", col.Charset, col.MaxLen, col.ColumnTyp)
	}
	var hashCol struct {
		ColumnType string `gorm:"column:column_type"`
	}
	if err := db.Raw(
		"SELECT `COLUMN_TYPE` AS `column_type` FROM information_schema.COLUMNS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'ai_article_plans' AND COLUMN_NAME = 'keyword_hash'").
		Scan(&hashCol).Error; err != nil {
		t.Fatalf("读取 keyword_hash 列信息失败：%v", err)
	}
	if !strings.HasPrefix(strings.ToLower(hashCol.ColumnType), "char(64)") {
		t.Fatalf("keyword_hash 列类型应为 char(64)，实际 %s", hashCol.ColumnType)
	}
}

func assertAiArticlePlanHashesBackfilled(t *testing.T, db *gorm.DB) {
	t.Helper()
	var rows []model.AiArticlePlan
	if err := db.Unscoped().Order("id asc").Find(&rows).Error; err != nil {
		t.Fatalf("读取写作计划失败：%v", err)
	}
	for _, row := range rows {
		want := model.AiArticlePlanKeywordHash(row.Keyword)
		if row.KeywordHash != want {
			t.Fatalf("id=%d keyword_hash 未按预期回填：got=%q want=%q keyword=%q", row.Id, row.KeywordHash, want, row.Keyword)
		}
	}
}

// TestAiArticlePlanLegacyMyISAMMigrationPreservesContract 模拟 3.8.6 的
// MyISAM + utf8mb4 旧表：补列、补索引、回填摘要，并逐条验证判重契约。
func TestAiArticlePlanLegacyMyISAMMigrationPreservesContract(t *testing.T) {
	db := newAiArticlePlanTestDB(t)
	createLegacyAiArticlePlanTable(t, db, "MyISAM", "", false)

	prefix190 := strings.Repeat("长", 190)
	kwA := prefix190 + "甲" // 第 191 个字符不同
	kwB := prefix190 + "乙"
	kwEmoji := "测试😀关键词四字节"

	insertLegacyAiArticlePlan(t, db, 1, kwA, 0)
	insertLegacyAiArticlePlan(t, db, 1, kwB, 0) // 旧前缀口径会误判为重复，必须共存
	insertLegacyAiArticlePlan(t, db, 1, kwEmoji, 0)

	if err := ensureAiArticlePlanSchema(db); err != nil {
		t.Fatalf("迁移旧表失败：%v", err)
	}
	assertAiArticlePlanFinalSchema(t, db)
	assertAiArticlePlanHashesBackfilled(t, db)

	// 引擎保持不变（不要求用户先改引擎），数据（含四字节字符）完好。
	var engine, collation string
	if err := db.Raw(
		"SELECT `ENGINE`, `TABLE_COLLATION` FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'ai_article_plans'").
		Row().Scan(&engine, &collation); err != nil {
		t.Fatalf("读取表信息失败：%v", err)
	}
	if engine != "MyISAM" {
		t.Fatalf("迁移不应改变旧表引擎，实际 %s", engine)
	}
	var got model.AiArticlePlan
	if err := db.Where("`keyword` = ?", kwEmoji).Take(&got).Error; err != nil || got.Keyword != kwEmoji {
		t.Fatalf("四字节关键词读取失败：err=%v got=%q", err, got.Keyword)
	}

	// 契约①：同类型、同城市、完全相同的关键词不能重复。
	dup := &model.AiArticlePlan{Type: 1, Keyword: kwA, PlaceId: 0}
	if err := db.Create(dup).Error; err == nil {
		t.Fatal("完全相同的关键词应被唯一索引拒绝")
	} else if !isDuplicateEntryError(err) {
		t.Fatalf("重复插入应报 1062，实际：%v", err)
	}
	// 大小写不同仍按旧 *_ci 语义视为重复（摘要前先转小写）。
	if err := db.Create(&model.AiArticlePlan{Type: 1, Keyword: "ABC", PlaceId: 7}).Error; err != nil {
		t.Fatalf("写入 ABC 失败：%v", err)
	}
	if err := db.Create(&model.AiArticlePlan{Type: 1, Keyword: "abc", PlaceId: 7}).Error; err == nil {
		t.Fatal("大小写不同的同词应被视为重复")
	}

	// 契约②：仅第 191 个字符不同的两条关键词可共存。
	if err := db.Create(&model.AiArticlePlan{Type: 1, Keyword: prefix190 + "丙", PlaceId: 0}).Error; err != nil {
		t.Fatalf("仅第 191 字符不同的关键词应可共存：%v", err)
	}
	// 契约③：同词不同城市（place_id）可共存。
	if err := db.Create(&model.AiArticlePlan{Type: 1, Keyword: kwA, PlaceId: 1}).Error; err != nil {
		t.Fatalf("同词不同分站应可共存：%v", err)
	}
	// 契约④：四字节字符可正常写入/读回。
	kwToy := "玩具🚗汽车"
	if err := db.Create(&model.AiArticlePlan{Type: 2, Keyword: kwToy, PlaceId: 3}).Error; err != nil {
		t.Fatalf("四字节字符写入失败：%v", err)
	}
	var toy model.AiArticlePlan
	if err := db.Where("`keyword` = ?", kwToy).Take(&toy).Error; err != nil || toy.Keyword != kwToy {
		t.Fatalf("四字节字符读回失败：err=%v got=%q", err, toy.Keyword)
	}
}

// TestAiArticlePlanMigrationReplacesLegacyIndexes 覆盖三种历史索引现场：
// 整列旧唯一索引、手工前缀索引 keyword(190)、迁移中断后的半成品。
func TestAiArticlePlanMigrationReplacesLegacyIndexes(t *testing.T) {
	prefix190 := strings.Repeat("长", 190)

	t.Run("legacy_full_index", func(t *testing.T) {
		db := newAiArticlePlanTestDB(t)
		createLegacyAiArticlePlanTable(t, db, "InnoDB", "DYNAMIC", true)
		if err := db.Exec("ALTER TABLE `ai_article_plans` ADD UNIQUE INDEX `uk_ai_plan_type_keyword_place` (`type`, `keyword`, `place_id`)").Error; err != nil {
			t.Fatalf("创建旧唯一索引失败：%v", err)
		}
		insertLegacyAiArticlePlan(t, db, 1, prefix190+"甲", 0)
		insertLegacyAiArticlePlan(t, db, 1, prefix190+"乙", 0)

		if err := ensureAiArticlePlanSchema(db); err != nil {
			t.Fatalf("迁移失败：%v", err)
		}
		assertAiArticlePlanFinalSchema(t, db)
		assertAiArticlePlanHashesBackfilled(t, db)

		// 旧定义换掉后，完整关键词判重仍然生效。
		if err := db.Create(&model.AiArticlePlan{Type: 1, Keyword: prefix190 + "甲", PlaceId: 0}).Error; err == nil {
			t.Fatal("旧索引换成摘要索引后，相同关键词仍应被拒绝")
		}
	})

	t.Run("legacy_prefix_index", func(t *testing.T) {
		db := newAiArticlePlanTestDB(t)
		createLegacyAiArticlePlanTable(t, db, "InnoDB", "DYNAMIC", true)
		if err := db.Exec("ALTER TABLE `ai_article_plans` ADD UNIQUE INDEX `uk_ai_plan_type_keyword_place` (`type`, `keyword`(190), `place_id`)").Error; err != nil {
			t.Fatalf("创建旧前缀索引失败：%v", err)
		}
		insertLegacyAiArticlePlan(t, db, 1, prefix190+"甲", 0)

		// 负向对照：前缀索引确实会把仅第 191 字符不同的关键词误判为重复。
		err := db.Exec("INSERT INTO `ai_article_plans` (`type`, `keyword`, `place_id`) VALUES (?, ?, ?)",
			1, prefix190+"乙", 0).Error
		if err == nil || !isDuplicateEntryError(err) {
			t.Fatalf("反向对照失效：旧前缀索引应拒绝第 191 字符不同的关键词，实际 err=%v", err)
		}

		if err := ensureAiArticlePlanSchema(db); err != nil {
			t.Fatalf("迁移失败：%v", err)
		}
		assertAiArticlePlanFinalSchema(t, db) // Sub_part 必须为 NULL
		assertAiArticlePlanHashesBackfilled(t, db)

		// 修复后，仅第 191 字符不同的关键词可共存。
		if err := db.Create(&model.AiArticlePlan{Type: 1, Keyword: prefix190 + "乙", PlaceId: 0}).Error; err != nil {
			t.Fatalf("移除前缀索引后，仅第 191 字符不同的关键词应可共存：%v", err)
		}
	})

	t.Run("interrupted_state_and_retry", func(t *testing.T) {
		db := newAiArticlePlanTestDB(t)
		createLegacyAiArticlePlanTable(t, db, "MyISAM", "", true)
		// 模拟迁移中断：place_id / keyword_hash 列已补，但摘要全空、索引未建。
		if err := db.Exec("ALTER TABLE `ai_article_plans` ADD COLUMN `keyword_hash` char(64) NOT NULL DEFAULT ''").Error; err != nil {
			t.Fatalf("模拟中断现场失败：%v", err)
		}
		insertLegacyAiArticlePlan(t, db, 1, "中断词一", 0)
		insertLegacyAiArticlePlan(t, db, 1, "中断词二", 2)

		if err := ensureAiArticlePlanSchema(db); err != nil {
			t.Fatalf("第一次续迁失败：%v", err)
		}
		assertAiArticlePlanFinalSchema(t, db)
		assertAiArticlePlanHashesBackfilled(t, db)

		// 重复启动：schema 已正确时不做任何变更，也不报错。
		if err := ensureAiArticlePlanSchema(db); err != nil {
			t.Fatalf("重复启动执行迁移失败：%v", err)
		}
		assertAiArticlePlanFinalSchema(t, db)

		// 半回填现场：清掉一行摘要后重跑，应只续填缺失行。
		if err := db.Exec("UPDATE `ai_article_plans` SET `keyword_hash` = '' WHERE `keyword` = ?", "中断词一").Error; err != nil {
			t.Fatalf("构造半回填现场失败：%v", err)
		}
		if err := ensureAiArticlePlanSchema(db); err != nil {
			t.Fatalf("半回填重试失败：%v", err)
		}
		assertAiArticlePlanHashesBackfilled(t, db)
	})
}

// TestAiArticlePlanLegacyInnoDBCompactMigration 复现 InnoDB COMPACT + utf8mb4
// 的 767 字节上限现场：旧索引必然失败，新摘要索引必须成功。
func TestAiArticlePlanLegacyInnoDBCompactMigration(t *testing.T) {
	db := newAiArticlePlanTestDB(t)
	createLegacyAiArticlePlanTable(t, db, "InnoDB", "COMPACT", true)

	// 负向对照：旧定义索引在本机 COMPACT 表上应触发索引超限（1709/1071）。
	oldErr := db.Exec("ALTER TABLE `ai_article_plans` ADD UNIQUE INDEX `uk_ai_plan_type_keyword_place` (`type`, `keyword`, `place_id`)").Error
	if oldErr == nil {
		// 某些新版 InnoDB 对 COMPACT 也放宽了上限：仍要删掉旧索引后验证新迁移。
		t.Log("当前数据库允许 COMPACT 表上的旧长索引，跳过 767 负向对照")
		if err := db.Exec("ALTER TABLE `ai_article_plans` DROP INDEX `uk_ai_plan_type_keyword_place`").Error; err != nil {
			t.Fatalf("清理旧索引失败：%v", err)
		}
	} else if !strings.Contains(oldErr.Error(), "767") && !strings.Contains(oldErr.Error(), "1071") && !strings.Contains(oldErr.Error(), "1709") {
		t.Fatalf("旧索引失败原因不符合预期：%v", oldErr)
	}

	insertLegacyAiArticlePlan(t, db, 1, "紧凑行格式关键词😀", 0)
	if err := ensureAiArticlePlanSchema(db); err != nil {
		t.Fatalf("COMPACT 表迁移失败：%v", err)
	}
	assertAiArticlePlanFinalSchema(t, db)
	assertAiArticlePlanHashesBackfilled(t, db)
	if err := db.Create(&model.AiArticlePlan{Type: 1, Keyword: "紧凑行格式关键词😀", PlaceId: 0}).Error; err == nil {
		t.Fatal("迁移后相同关键词应被唯一索引拒绝")
	}
}

// TestAutoMigrateDBFreshCreatesAiArticlePlanHashIndex 验证新装库走完整
// AutoMigrateDB 也会得到摘要唯一索引（不再依赖 gorm tag 建长索引）。
func TestAutoMigrateDBFreshCreatesAiArticlePlanHashIndex(t *testing.T) {
	db := newAiArticlePlanTestDB(t)
	if err := AutoMigrateDB(db, true); err != nil {
		t.Fatalf("AutoMigrateDB 失败：%v", err)
	}
	assertAiArticlePlanFinalSchema(t, db)
	if err := db.Create(&model.AiArticlePlan{Type: 1, Keyword: "新装关键词", PlaceId: 0}).Error; err != nil {
		t.Fatalf("新装库写入计划失败：%v", err)
	}
	if err := db.Create(&model.AiArticlePlan{Type: 1, Keyword: "新装关键词", PlaceId: 0}).Error; err == nil {
		t.Fatal("新装库相同关键词应被唯一索引拒绝")
	}
}

// TestAiArticlePlanMigrationGuard 锁住“不能再用 (type, keyword, place_id) 建索引”
// 这个根因：模型 tag 里一旦重新声明该唯一索引，gorm AutoMigrate 会在旧表上重新
// 发出超限 DDL；AutoMigrateDB 里漏掉显式迁移调用也会回到故障现场。
func TestAiArticlePlanMigrationGuard(t *testing.T) {
	modelSrc := readTestSource(t, "../model/aiArticlePlan.go")
	if strings.Contains(modelSrc, "uniqueIndex:uk_ai_plan_type_keyword_place") {
		t.Fatal("模型 tag 不能再把唯一索引声明在 keyword 长列上（gorm AutoMigrate 会直接建出超限索引）")
	}
	if !strings.Contains(modelSrc, "AiArticlePlanKeywordHash") || !strings.Contains(modelSrc, "BeforeSave") {
		t.Fatal("模型必须保留摘要计算与写入前钩子，否则新写入的 keyword_hash 会为空")
	}

	planSrc := readTestSource(t, "aiArticlePlan.go")
	if !strings.Contains(planSrc, "(`type`, `keyword_hash`, `place_id`)") {
		t.Fatal("迁移必须按 (type, keyword_hash, place_id) 建唯一索引")
	}
	if strings.Contains(planSrc, "(`type`, `keyword`, `place_id`)") {
		t.Fatal("迁移里不能再出现 (type, keyword, place_id) 长索引定义")
	}

	dao := readTestSource(t, "dao.go")
	start := strings.Index(dao, "func AutoMigrateDB(")
	if start < 0 {
		t.Fatal("未找到 AutoMigrateDB")
	}
	body := dao[start:]
	if end := strings.Index(body[len("func"):], "\nfunc "); end >= 0 {
		body = body[:end+len("func")]
	}
	if !strings.Contains(body, "ensureAiArticlePlanSchema(") {
		t.Fatal("AutoMigrateDB 必须在 gorm AutoMigrate 之后显式调用 ensureAiArticlePlanSchema")
	}
	// 反向对照：删掉调用后检测必须不通过。
	if strings.Contains(strings.ReplaceAll(body, "ensureAiArticlePlanSchema(", "removed("), "ensureAiArticlePlanSchema(") {
		t.Fatal("反向对照失效")
	}
}

// TestAiArticlePlanWorkaroundUTF8MB3Healed 模拟故障排查时的手工绕行现场：
// 表被转成三字节 UTF-8（utf8mb3）、unique key 是 keyword(190) 前缀索引。
// 修复版迁移必须删掉旧前缀索引、恢复 utf8mb4 并按摘要列重建唯一索引，
// 四字节字符重新可正常读写。
func TestAiArticlePlanWorkaroundUTF8MB3Healed(t *testing.T) {
	db := newAiArticlePlanTestDB(t)
	ddl := "CREATE TABLE `ai_article_plans` (" + legacyAiArticlePlanColumns +
		", `place_id` int(10) unsigned NOT NULL DEFAULT 0, " +
		"UNIQUE KEY `uk_ai_plan_type_keyword_place` (`type`, `keyword`(190), `place_id`)) " +
		"ENGINE=MyISAM DEFAULT CHARSET=utf8mb3"
	if err := db.Exec(ddl).Error; err != nil {
		t.Skipf("当前数据库不支持 utf8mb3 建表（跳过）：%v", err)
	}
	insertLegacyAiArticlePlan(t, db, 1, strings.Repeat("字", 190)+"甲", 0)

	// 负向对照：utf8mb3 表无法保存四字节字符。
	emojiKeyword := "绕行😀四字节"
	err := db.Exec("INSERT INTO `ai_article_plans` (`type`, `keyword`, `place_id`) VALUES (?, ?, ?)",
		1, emojiKeyword, 1).Error
	if err == nil {
		t.Fatal("反向对照失效：utf8mb3 表本应拒绝四字节字符")
	}

	if err := ensureAiArticlePlanSchema(db); err != nil {
		t.Fatalf("迁移 utf8mb3 绕行现场失败：%v", err)
	}
	assertAiArticlePlanFinalSchema(t, db) // keyword 列必须恢复为 utf8mb4 / 250
	assertAiArticlePlanHashesBackfilled(t, db)

	if err := db.Create(&model.AiArticlePlan{Type: 1, Keyword: emojiKeyword, PlaceId: 1}).Error; err != nil {
		t.Fatalf("恢复 utf8mb4 后四字节关键词应可写入：%v", err)
	}
	var got model.AiArticlePlan
	if err := db.Where("`keyword` = ?", emojiKeyword).Take(&got).Error; err != nil || got.Keyword != emojiKeyword {
		t.Fatalf("恢复 utf8mb4 后四字节关键词应可读回：err=%v got=%q", err, got.Keyword)
	}
}
