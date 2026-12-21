package dialect

import (
	"strings"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type upsertTestItem struct {
	Id    uint   `gorm:"column:id;primaryKey"`
	Title string `gorm:"column:title"`
	Sort  int    `gorm:"column:sort"`
}

func (upsertTestItem) TableName() string { return "upsert_test_items" }

func dryRunDB(t *testing.T, dialector gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(dialector, &gorm.Config{
		DryRun:               true,
		DisableAutomaticPing: true,
		Logger:               logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("gorm.Open failed: %v", err)
	}
	return db
}

// TestUpsertAllKeepsMySQLByteIdentical 锁定 R1：在 MySQL 下，UpsertAll 与旧的
// OnConflict{UpdateAll: true}（无 Columns）生成的 SQL 必须逐字节一致。
// MySQL 方言构建器忽略 Columns 字段，所以显式冲突键对 MySQL 无影响。
func TestUpsertAllKeepsMySQLByteIdentical(t *testing.T) {
	db := dryRunDB(t, mysql.New(mysql.Config{
		DSN:                       "u:p@tcp(127.0.0.1:3306)/testdb?charset=utf8mb4&parseTime=True",
		SkipInitializeWithVersion: true,
	}))
	item := &upsertTestItem{Id: 7, Title: "a", Sort: 1}
	legacy := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(item)
	})
	wrapped := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return UpsertAll(tx, item, "id")
	})
	if legacy != wrapped {
		t.Fatalf("MySQL SQL drifted:\nlegacy: %s\nnew:    %s", legacy, wrapped)
	}
	if !strings.Contains(wrapped, "ON DUPLICATE KEY UPDATE") {
		t.Fatalf("expected MySQL upsert SQL, got: %s", wrapped)
	}
	// 多列冲突键也不能影响 MySQL 输出。
	wrappedMulti := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return UpsertAll(tx, item, "id", "sort")
	})
	if wrappedMulti != legacy {
		t.Fatalf("MySQL SQL drifted with composite columns:\nlegacy: %s\nnew:    %s", legacy, wrappedMulti)
	}
}

// TestUpsertAllEmitsExplicitConflictTargetOnPostgres 验证 PostgreSQL 下
// UpsertAll 一定带 ON CONFLICT ("col", ...) 冲突目标（规格 S2）。
func TestUpsertAllEmitsExplicitConflictTargetOnPostgres(t *testing.T) {
	db := dryRunDB(t, postgres.New(postgres.Config{
		DSN: "host=127.0.0.1 user=u dbname=testdb sslmode=disable",
	}))
	item := &upsertTestItem{Id: 7, Title: "a", Sort: 1}
	got := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return UpsertAll(tx, item, "id")
	})
	if !strings.Contains(got, `ON CONFLICT ("id") DO UPDATE SET`) {
		t.Fatalf("PostgreSQL upsert missing explicit conflict target: %s", got)
	}
	// 组合冲突键必须按传入顺序带引号输出。
	composite := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return UpsertAll(tx, item, "title", "sort")
	})
	if !strings.Contains(composite, `ON CONFLICT ("title","sort") DO UPDATE SET`) {
		t.Fatalf("PostgreSQL composite upsert missing explicit conflict target: %s", composite)
	}
	// 反向对照：无 Columns 的裸 OnConflict{UpdateAll:true} 不能作为 UpsertAll 的等价物。
	bare := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return tx.Clauses(clause.OnConflict{UpdateAll: true}).Create(item)
	})
	if strings.Contains(bare, `ON CONFLICT ("title","sort")`) {
		t.Fatalf("reverse control invalid: bare OnConflict unexpectedly matched composite target: %s", bare)
	}
}
