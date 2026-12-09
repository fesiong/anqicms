package provider

import (
	"os"
	"testing"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
)

// TestEnsureTranslateTextUniqueIndex 打的是真实 MySQL：md5 必须是唯一索引，
// 否则 AI 引擎下一个页面 90 个 goroutine 会并发插入重复行。
//
// 需要显式给库连接（不会自己去读 config.json，避免测试误连业务库）：
//
//	ANQICMS_TEST_MYSQL='root:root@tcp(127.0.0.1:3306)/anqidev?charset=utf8mb4' \
//	  go test ./provider/ -run TestEnsureTranslateTextUniqueIndex -v
//
// 没配就跳过并说明未验证，不伪装通过。
func TestEnsureTranslateTextUniqueIndex(t *testing.T) {
	dsn := os.Getenv("ANQICMS_TEST_MYSQL")
	if dsn == "" {
		t.Skip("未配置 ANQICMS_TEST_MYSQL，跳过真实库验证（索引 DDL 未实测）")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("连接测试库失败: %v", err)
	}
	if err := db.AutoMigrate(&model.TranslateTextLog{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	w := &Website{DB: db}

	// 构造“老库”形态：md5 只是普通索引、且已有重复行。
	// 只跑 AutoMigrate 的话模型 tag 会直接建出唯一索引，补建分支根本走不到。
	if db.Migrator().HasIndex(&model.TranslateTextLog{}, "idx_md5") {
		if err := db.Exec("ALTER TABLE `translate_text_logs` DROP INDEX `idx_md5`").Error; err != nil {
			t.Fatalf("删除旧索引失败: %v", err)
		}
	}
	if err := db.Exec("ALTER TABLE `translate_text_logs` ADD INDEX `idx_md5` (`md5`)").Error; err != nil {
		t.Fatalf("建普通索引失败: %v", err)
	}

	dupMd5 := library.Md5("guard-duplicate-md5")
	for i := 0; i < 3; i++ {
		row := model.TranslateTextLog{Md5: dupMd5, Language: "zh", ToLanguage: "en", Text: "dup", Translated: "dup"}
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("插入重复行失败: %v", err)
		}
	}
	// 空串重复行只能走原生 SQL：md5 默认值是 NULL，Create 空字段会被省略。
	var existingEmpty int64
	if err := db.Raw("SELECT COUNT(*) FROM `translate_text_logs` WHERE md5 = ''").Scan(&existingEmpty).Error; err != nil {
		t.Fatalf("查询空 md5 失败: %v", err)
	}
	seedEmpty := existingEmpty == 0
	if seedEmpty {
		for i := 0; i < 2; i++ {
			if err := db.Exec(
				"INSERT INTO `translate_text_logs` (`created_time`,`md5`,`language`,`to_language`,`text`,`translated`) VALUES (?,?,?,?,?,?)",
				time.Now().Unix(), "", "zh", "en", "empty", "empty").Error; err != nil {
				t.Fatalf("插入空串 md5 行失败: %v", err)
			}
		}
	} else {
		t.Logf("测试库已有 %d 行空 md5，跳过空串子用例以免破坏现有数据", existingEmpty)
	}
	defer func() {
		db.Exec("DELETE FROM `translate_text_logs` WHERE md5 = ?", dupMd5)
		if seedEmpty {
			db.Exec("DELETE FROM `translate_text_logs` WHERE md5 = ''")
		}
	}()

	// 第一次：普通索引 + 重复行（含空串）必须能被补成唯一索引。
	// 早先的清理 SQL 排除空串，空串重复行会让下面的 ADD UNIQUE INDEX 直接失败。
	if err := w.ensureTranslateTextUniqueIndex(); err != nil {
		t.Fatalf("补建唯一索引失败: %v", err)
	}
	// 第二次：必须幂等，不能重复 ADD INDEX 报 1061。
	if err := w.ensureTranslateTextUniqueIndex(); err != nil {
		t.Fatalf("重复调用必须幂等: %v", err)
	}

	var nonUnique int
	if err := db.Raw(
		"SELECT NON_UNIQUE FROM information_schema.STATISTICS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'translate_text_logs' AND INDEX_NAME = 'idx_md5' LIMIT 1").
		Scan(&nonUnique).Error; err != nil {
		t.Fatalf("查询索引失败: %v", err)
	}
	if nonUnique != 0 {
		t.Fatal("idx_md5 仍是非唯一索引，并发写仍会产生重复行")
	}

	// 去重必须真的落地：重复 md5 每组只保留一行（含空串组）。
	var dupCount int64
	if err := db.Model(&model.TranslateTextLog{}).Where("md5 = ?", dupMd5).Count(&dupCount).Error; err != nil {
		t.Fatalf("统计重复行失败: %v", err)
	}
	if dupCount != 1 {
		t.Fatalf("md5 重复行剩余 %d 条，去重未生效", dupCount)
	}
	if seedEmpty {
		var emptyCount int64
		if err := db.Model(&model.TranslateTextLog{}).Where("md5 = ?", "").Count(&emptyCount).Error; err != nil {
			t.Fatalf("统计空 md5 行失败: %v", err)
		}
		if emptyCount != 1 {
			t.Fatalf("空串 md5 剩余 %d 条，空串重复行没被清理", emptyCount)
		}
	}

	// 行为验证：同 md5 第二次插入必须被唯一约束挡住。
	md5 := library.Md5("guard-unique-index-probe")
	row := model.TranslateTextLog{Md5: md5, Language: "zh", ToLanguage: "en", Text: "a", Translated: "b"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatalf("首次插入失败: %v", err)
	}
	defer db.Where("md5 = ?", md5).Delete(&model.TranslateTextLog{})
	dup := model.TranslateTextLog{Md5: md5, Language: "zh", ToLanguage: "en", Text: "c", Translated: "d"}
	if err := db.Create(&dup).Error; err == nil {
		t.Fatal("重复 md5 必须被唯一索引拒绝，否则并发写仍会插入重复行")
	}
}
