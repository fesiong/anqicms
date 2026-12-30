package manageController

import (
	"strings"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// archiveListModuleSQL 用 DryRun 生成列表查询 SQL，用于断言模型筛选条件。
func archiveListModuleSQL(t *testing.T, moduleId uint, status string) string {
	t.Helper()
	db, err := gorm.Open(mysql.New(mysql.Config{
		DSN:                       "unused:unused@tcp(127.0.0.1:1)/unused",
		SkipInitializeWithVersion: true,
	}), &gorm.Config{
		DisableAutomaticPing: true,
		DryRun:               true,
		Logger:               logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	return db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		tx = tx.Table("archive_drafts as archives")
		tx = archiveListModuleScope(tx, moduleId, status)
		return tx.Select("id").Where("`status` = ?", config.ContentStatusDelete).Find(&[]*model.ArchiveDraft{})
	})
}

// 回收站只有一个入口且前端不传 module_id；此前未指定模型时无条件排除产品模型
// （id=2），导致删除的产品留在 archive_drafts(status=99) 却在回收站里看不到。
// 这里锁住三条：普通列表仍排除产品、回收站不再排除、显式指定模型仍生效。
func TestArchiveRecycleListIncludesAllModules(t *testing.T) {
	normal := archiveListModuleSQL(t, 0, "ok")
	if !strings.Contains(normal, "`module_id` != 2") {
		t.Errorf("普通文档列表未指定模型时应排除产品模型，实际 SQL：%s", normal)
	}

	recycle := archiveListModuleSQL(t, 0, "delete")
	if strings.Contains(recycle, "module_id") {
		t.Errorf("回收站列表不应再排除产品模型（否则删掉的产品永远看不到），实际 SQL：%s", recycle)
	}

	explicit := archiveListModuleSQL(t, 2, "delete")
	if !strings.Contains(explicit, "`module_id` = 2") {
		t.Errorf("显式传 module_id 时应按该模型过滤，实际 SQL：%s", explicit)
	}

	// 反向对照：普通列表与回收站列表的 SQL 必须真的不同，避免两条断言同时空转。
	if normal == recycle {
		t.Fatal("普通列表与回收站列表的模型筛选应不同")
	}
}
