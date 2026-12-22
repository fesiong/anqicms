package provider

import (
	"strings"
	"testing"

	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// TestRestoreDesignDataSyncsPostgresSequences 锁定演示数据恢复后的序列同步：
// 模板包里的行都带显式 ID，PostgreSQL 的 serial/identity 序列不会自动前移，
// 不同步的话安装完默认模板后第一次新建分类/文档就会撞主键。
func TestRestoreDesignDataSyncsPostgresSequences(t *testing.T) {
	src := readFuncSourceByName(t, "design.go", "RestoreDesignData")
	syncIdx := strings.Index(src, "dialect.SyncSerialSequences(w2.DB)")
	if syncIdx < 0 {
		t.Fatal("RestoreDesignData 必须在恢复完模板数据后调用 dialect.SyncSerialSequences")
	}
	cleanIdx := strings.Index(src, "w2.Cache.CleanAll()")
	if cleanIdx < 0 || syncIdx > cleanIdx {
		t.Fatal("SyncSerialSequences 必须在清理缓存之前调用，确保恢复后的数据未被旧缓存覆盖")
	}
}

// TestPGSyncSerialSequencesAdvancesPastRestoredIDs 在真实 PostgreSQL 上验证：
// 显式 ID 写入后同步序列，后续自增插入能拿到不冲突的新 ID。
// 需要 ANQICMS_PG_TEST_HOST（见 pg_p0_smoke_test.go），未设置时跳过。
func TestPGSyncSerialSequencesAdvancesPastRestoredIDs(t *testing.T) {
	cfg := pgSmokeConfigFromEnv(t)
	db, err := InitDB(cfg)
	if err != nil {
		t.Fatalf("InitDB(PG): %v", err)
	}
	if err := db.Exec("DROP SCHEMA IF EXISTS public CASCADE").Error; err != nil {
		t.Fatalf("drop schema: %v", err)
	}
	if err := db.Exec("CREATE SCHEMA public").Error; err != nil {
		t.Fatalf("create schema: %v", err)
	}
	if err := AutoMigrateDB(db, true); err != nil {
		t.Fatalf("AutoMigrateDB(PG): %v", err)
	}

	// 模拟模板 data.db 的显式 ID 写入。
	explicitTags := []model.Tag{
		{Id: 1, Title: "同步测试一", UrlToken: "seq-test-1"},
		{Id: 5, Title: "同步测试五", UrlToken: "seq-test-5"},
	}
	if err := dialect.UpsertAll(db, &explicitTags, "id").Error; err != nil {
		t.Fatalf("upsert explicit ids: %v", err)
	}
	if err := dialect.SyncSerialSequences(db); err != nil {
		t.Fatalf("SyncSerialSequences: %v", err)
	}
	created := &model.Tag{Title: "同步后新建", UrlToken: "seq-test-new"}
	if err := db.Create(created).Error; err != nil {
		t.Fatalf("create tag after sync: %v", err)
	}
	if created.Id <= 5 {
		t.Fatalf("new tag id = %d, want > 5 (sequence not advanced)", created.Id)
	}
}
