package provider

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

const (
	userEmailKeyColumn = "email_key"
	userEmailKeyIndex  = "uk_users_email_key"
)

// mapUserEmailUniqueErr 把数据库层 users.email_key 唯一冲突统一映射为「该邮箱已被注册」，
// 不把原始驱动错误透给前台。
func mapUserEmailUniqueErr(w *Website, err error) error {
	if err == nil {
		return nil
	}
	if dialect.IsDuplicateKey(err) {
		if w != nil {
			return errors.New(w.Tr("TheEmailHasBeenRegistered"))
		}
		return errors.New("TheEmailHasBeenRegistered")
	}
	return err
}

// ensureUserEmailKeySchema 幂等补齐 users.email_key 生成列与唯一索引 uk_users_email_key。
//
// email_key 是 STORED 生成列：NULLIF(LOWER(TRIM(email)), ”) —— 空串/纯空白归一为 NULL，
// MySQL 与 PostgreSQL 的唯一索引都允许多个 NULL，因此存量多用户空邮箱不受影响；
// 非空邮箱大小写/首尾空白归一后相同即冲突，由数据库兜底并发注册/并发改绑。
//
// 建索引前先做重复预检：存在历史重复时记录 ERROR 清单（列出重复邮箱与条数）并跳过建索引、
// 不阻断启动；运营清理重复后下次启动或后台「更新数据库表结构」自动补建。
// 必须写在 AutoMigrateDB 的 gorm AutoMigrate 之后（InitModelData 禁止 schema 操作）。
func ensureUserEmailKeySchema(db *gorm.DB) error {
	if db == nil || !db.Migrator().HasTable(&model.User{}) {
		return nil
	}
	d := dialect.Of(db)
	q := d.QuoteIdent

	colExists, err := d.ColumnExists(db, "users", userEmailKeyColumn)
	if err != nil {
		return err
	}
	if !colExists {
		var ddl string
		if d.Kind() == dialect.Postgres {
			ddl = "ALTER TABLE " + q("users") + " ADD COLUMN " + q(userEmailKeyColumn) +
				" varchar(100) GENERATED ALWAYS AS (NULLIF(LOWER(BTRIM(" + q("email") + ")), '')::varchar(100)) STORED"
		} else {
			ddl = "ALTER TABLE " + q("users") + " ADD COLUMN " + q(userEmailKeyColumn) +
				" varchar(100) GENERATED ALWAYS AS (NULLIF(LOWER(TRIM(" + q("email") + ")), '')) STORED"
		}
		if err := db.Exec(ddl).Error; err != nil {
			// 并发启动/中断重试时列可能刚好被建好，二次确认后再决定是否失败
			existsAfter, checkErr := d.ColumnExists(db, "users", userEmailKeyColumn)
			if checkErr != nil || !existsAfter {
				log.Printf("添加 users.%s 生成列失败：%v", userEmailKeyColumn, err)
				return err
			}
		} else {
			log.Println("users.email_key 生成列已补齐")
		}
	}

	idxExists, err := d.IndexExists(db, "users", userEmailKeyIndex)
	if err != nil {
		return err
	}
	if idxExists {
		unique, err := d.IndexIsUnique(db, "users", userEmailKeyIndex)
		if err != nil {
			return err
		}
		if unique {
			return nil
		}
		// 同名非唯一索引无法达到约束目的，删掉后重建
		if err := db.Exec("DROP INDEX " + q(userEmailKeyIndex)).Error; err != nil {
			// PostgreSQL 的 DROP INDEX 需带表名限定也可直接按索引名；失败则让迁移层看到
			return err
		}
	}

	// 重复预检
	type emailDupRow struct {
		K string `gorm:"column:k"`
		C int64  `gorm:"column:c"`
	}
	var dups []emailDupRow
	normExpr := "NULLIF(LOWER(TRIM(" + q("email") + ")), '')"
	if err := db.Raw("SELECT " + normExpr + " AS k, COUNT(*) AS c FROM " + q("users") +
		" WHERE " + normExpr + " IS NOT NULL GROUP BY " + normExpr + " HAVING COUNT(*) > 1").
		Scan(&dups).Error; err != nil {
		return err
	}
	if len(dups) > 0 {
		parts := make([]string, 0, len(dups))
		for _, row := range dups {
			parts = append(parts, fmt.Sprintf("%s(%d)", row.K, row.C))
		}
		log.Printf("[ERROR] users 表存在重复邮箱，跳过创建唯一索引 %s，请清理重复邮箱后重启或执行「更新数据库表结构」：%s",
			userEmailKeyIndex, strings.Join(parts, ", "))
		return nil
	}

	var ddl string
	if d.Kind() == dialect.Postgres {
		ddl = "CREATE UNIQUE INDEX " + q(userEmailKeyIndex) + " ON " + q("users") + " (" + q(userEmailKeyColumn) + ")"
	} else {
		ddl = "ALTER TABLE " + q("users") + " ADD UNIQUE KEY " + q(userEmailKeyIndex) + " (" + q(userEmailKeyColumn) + ")"
	}
	if err := db.Exec(ddl).Error; err != nil {
		if isDuplicateEntryError(err) || d.IsDuplicateKey(err) {
			log.Printf("[ERROR] 创建 %s 唯一索引失败（存在重复邮箱或并发写入），本次不阻断启动：%v", userEmailKeyIndex, err)
			return nil
		}
		log.Printf("创建 %s 唯一索引失败：%v", userEmailKeyIndex, err)
		return err
	}
	log.Printf("users.%s 唯一索引 %s 已就绪", userEmailKeyColumn, userEmailKeyIndex)
	return nil
}
