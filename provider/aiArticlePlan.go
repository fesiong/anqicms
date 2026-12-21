package provider

import (
	"database/sql"
	"fmt"
	"log"
	"strings"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

const (
	aiArticlePlanTable       = "ai_article_plans"
	aiArticlePlanUniqueIndex = "uk_ai_plan_type_keyword_place"
	aiArticlePlanHashColumn  = "keyword_hash"
	aiArticlePlanHashBatch   = 500
)

func (w *Website) GetAiArticlePlanByReqId(reqId int64) (*model.AiArticlePlan, error) {
	var plan model.AiArticlePlan
	q := dialect.Of(w.DB).QuoteIdent
	err := w.DB.Where(q("req_id")+" = ?", reqId).Take(&plan).Error

	if err != nil {
		return nil, err
	}

	return &plan, nil
}

func (w *Website) GetAiArticlePlanById(id uint) (*model.AiArticlePlan, error) {
	var plan model.AiArticlePlan
	q := dialect.Of(w.DB).QuoteIdent
	err := w.DB.Where(q("id")+" = ?", id).Take(&plan).Error

	if err != nil {
		return nil, err
	}

	return &plan, nil
}

// GetAiArticlePlanByKeyword 按 (type, keyword, place_id) 查写作计划（R-801）。
// placeId 省略时按 place_id=0 查（兼容非分站写作计划）。
func (w *Website) GetAiArticlePlanByKeyword(planType int, keyword string, placeId ...uint) (*model.AiArticlePlan, error) {
	var plan model.AiArticlePlan
	pid := uint(0)
	if len(placeId) > 0 {
		pid = placeId[0]
	}
	q := dialect.Of(w.DB).QuoteIdent
	err := w.DB.Where(q("type")+" = ? and "+q("keyword")+" = ? and "+q("place_id")+" = ?", planType, keyword, pid).Take(&plan).Error

	if err != nil {
		return nil, err
	}

	return &plan, nil
}

func (w *Website) SaveAiArticlePlan(resp *AnqiAiResult, useSelf bool, placeId ...uint) (*model.AiArticlePlan, error) {
	if resp.ReqId > 0 {
		plan, err := w.GetAiArticlePlanByReqId(resp.ReqId)
		if err == nil {
			// 已存在
			return plan, nil
		}
	}

	pid := uint(0)
	if len(placeId) > 0 {
		pid = placeId[0]
	}
	plan := &model.AiArticlePlan{
		Type:       resp.Type,
		ReqId:      resp.ReqId,
		Language:   resp.Language,
		ToLanguage: resp.ToLanguage,
		Keyword:    resp.Keyword,
		Demand:     resp.Demand,
		ArticleId:  resp.ArticleId,
		PayCount:   resp.PayCount,
		UseSelf:    useSelf,
		Status:     resp.Status,
		PlaceId:    pid,
	}

	err := w.DB.Save(plan).Error
	if err != nil {
		return nil, err
	}

	return plan, nil
}

// ensureAiArticlePlanPlaceColumn 幂等补建 ai_article_plans 的 place_id、keyword_hash
// 与唯一索引 (type, keyword_hash, place_id)（R-801）。
//
// AutoMigrateDB 只在版本变化时跑，老库必须在这里补列/补索引；从旧版本升级失败的
// 现场也靠它续迁，详见 ensureAiArticlePlanSchema。
func (w *Website) ensureAiArticlePlanPlaceColumn() error {
	return ensureAiArticlePlanSchema(w.DB)
}

// ensureAiArticlePlanSchema 幂等补齐 ai_article_plans 的分站维度与关键词唯一约束。
//
// 唯一键为什么不直接建在 (type, keyword, place_id) 上（3.8.8 升级故障根因）：
// keyword 是 varchar(250) utf8mb4，按字段最大长度校验的索引数据长度是
// 1 + 250*4 + 4 = 1005 字节，超过 MyISAM 的 1000 字节上限和 InnoDB COMPACT 的
// 767 字节上限，老表升级时会直接报 Error 1071。截成 keyword(190) 前缀索引又会把
// 仅第 191 个字符不同的关键词误判为重复。现在改对完整关键词的 SHA-256 摘要
// （keyword_hash char(64)，联合索引 1 + 256 + 4 = 261 字节）建唯一索引，
// utf8mb4、250 字符容量与完整关键词判重语义都不变。
//
// 必须按下面的顺序处理，才能覆盖全部现场并支持中断重试：
//  1. 补 place_id / keyword_hash 列（缺哪列补哪列）；
//  2. 分批回填 keyword_hash（只补空摘要，中断后重跑可续填）；
//  3. 检查同名索引 uk_ai_plan_type_keyword_place 的实际列定义：
//     - 已是 (type, keyword_hash, place_id) 且非前缀索引 → 什么都不做；
//     - 是旧定义（整列 keyword）或手工前缀索引 keyword(190) → 先删掉；
//  4. 索引不存在时按新定义创建。若是历史重复数据（1062）只记 ERROR 不阻断启动
//     （与旧实现“索引创建失败只记日志”的口径一致）；其它错误返回给迁移层。
//
// 全程不使用 DDL 的 IF NOT EXISTS 猜测，所有判定都基于 information_schema 的真实状态，
// 因而重复启动、迁移中断后再跑、以及同名旧前缀索引都能收敛到同一最终结构。
func ensureAiArticlePlanSchema(db *gorm.DB) error {
	if db == nil || !db.Migrator().HasTable(&model.AiArticlePlan{}) {
		return nil
	}
	if !db.Migrator().HasColumn(&model.AiArticlePlan{}, "place_id") {
		if err := addAiArticlePlanColumn(db, "place_id", "int(10) unsigned NOT NULL DEFAULT 0"); err != nil {
			log.Printf("添加 ai_article_plans.place_id 列失败：%v", err)
			return err
		}
		log.Println("ai_article_plans.place_id 列已补齐")
	}
	if !db.Migrator().HasColumn(&model.AiArticlePlan{}, aiArticlePlanHashColumn) {
		if err := addAiArticlePlanColumn(db, aiArticlePlanHashColumn, "char(64) NOT NULL DEFAULT ''"); err != nil {
			log.Printf("添加 ai_article_plans.keyword_hash 列失败：%v", err)
			return err
		}
		log.Println("ai_article_plans.keyword_hash 列已补齐")
	}
	if err := backfillAiArticlePlanKeywordHash(db); err != nil {
		log.Printf("回填 ai_article_plans.keyword_hash 失败：%v", err)
		return err
	}

	indexCols, indexExists, err := aiArticlePlanUniqueIndexColumns(db)
	if err != nil {
		log.Printf("检查 ai_article_plans 唯一索引失败：%v", err)
		return err
	}
	if indexExists && !aiArticlePlanUniqueIndexMatches(indexCols) {
		// 同名旧索引不纠正就会一直被当成“唯一键已存在”，继续保留超限或前缀误判语义。
		// 必须在恢复字符集**之前**删掉：旧索引在 utf8mb3 下未超限，转回 utf8mb4 时
		// 重建索引会再次超过 MyISAM/COMPACT 的上限。
		if err := dropAiArticlePlanUniqueIndex(db); err != nil {
			log.Printf("移除旧版 ai_article_plans 唯一索引失败：%v", err)
			return err
		}
		log.Printf("已移除旧版 ai_article_plans 唯一索引（旧定义：%s），将重建为 (type, keyword_hash, place_id)",
			formatAiArticlePlanIndexColumns(indexCols))
		indexExists = false
	}
	if err := ensureAiArticlePlanUTF8MB4(db); err != nil {
		return err
	}
	if indexExists {
		return nil
	}
	if err := addAiArticlePlanUniqueIndex(db); err != nil {
		if isDuplicateEntryError(err) {
			log.Printf("创建 ai_article_plans 唯一索引失败：存在重复的 (type, keyword, place_id) 历史数据，请清理重复行后重启；本次不阻断启动：%v", err)
			return nil
		}
		log.Printf("创建 ai_article_plans 唯一索引失败：%v", err)
		return err
	}
	log.Println("ai_article_plans 唯一索引已就绪：(type, keyword_hash, place_id)")
	return nil
}

type aiArticlePlanHashRow struct {
	Id      uint   `gorm:"column:id"`
	Keyword string `gorm:"column:keyword"`
}

// backfillAiArticlePlanKeywordHash 按 id 分批回填空的关键词摘要。
// 用 Go 侧同一份 AiArticlePlanKeywordHash，保证回填结果与写入路径（BeforeSave）完全一致。
func backfillAiArticlePlanKeywordHash(db *gorm.DB) error {
	q := dialect.Of(db).QuoteIdent
	lastID := uint(0)
	updated := 0
	for {
		var rows []aiArticlePlanHashRow
		if err := db.Raw(
			"SELECT "+q("id")+", "+q("keyword")+" FROM "+q(aiArticlePlanTable)+" "+
				"WHERE "+q("id")+" > ? AND ("+q(aiArticlePlanHashColumn)+" IS NULL OR "+q(aiArticlePlanHashColumn)+" = '') "+
				"ORDER BY "+q("id")+" ASC LIMIT ?", lastID, aiArticlePlanHashBatch).
			Scan(&rows).Error; err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		var (
			caseSQL strings.Builder
			args    = make([]interface{}, 0, len(rows)*2+len(rows))
		)
		caseSQL.WriteString("UPDATE " + q(aiArticlePlanTable) + " SET " + q(aiArticlePlanHashColumn) + " = CASE " + q("id"))
		for _, row := range rows {
			caseSQL.WriteString(" WHEN ? THEN ?")
			args = append(args, row.Id, model.AiArticlePlanKeywordHash(row.Keyword))
		}
		caseSQL.WriteString(" END WHERE " + q("id") + " IN (")
		for i, row := range rows {
			if i > 0 {
				caseSQL.WriteString(",")
			}
			caseSQL.WriteString("?")
			args = append(args, row.Id)
		}
		caseSQL.WriteString(")")
		if err := db.Exec(caseSQL.String(), args...).Error; err != nil {
			return err
		}
		updated += len(rows)
		lastID = rows[len(rows)-1].Id
		if len(rows) < aiArticlePlanHashBatch {
			break
		}
	}
	if updated > 0 {
		log.Printf("已回填 %d 条 ai_article_plans.keyword_hash", updated)
	}
	return nil
}

// ensureAiArticlePlanUTF8MB4 把被临时改成三字节字符集（utf8mb3/utf8）的表恢复为
// utf8mb4。3.8.8 故障排查时的手工绕行会把表转成三字节 UTF-8 以躲开索引上限，
// 代价是无法保存部分生僻字和 Emoji，而且四字节写入直接报错。摘要索引建好后
// 原有长度限制已不存在，这里自动恢复 utf8mb4，保证“四字节字符可正常读写”。
func ensureAiArticlePlanUTF8MB4(db *gorm.DB) error {
	// PostgreSQL 没有 MySQL 的 utf8mb3/utf8mb4 字符集切换，表始终是 UTF-8。
	if dialect.Of(db).Kind() == dialect.Postgres {
		return nil
	}
	var charset string
	if err := db.Raw(
		dialect.Q(db, "SELECT `CHARACTER_SET_NAME` FROM information_schema.COLUMNS "+
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'ai_article_plans' AND COLUMN_NAME = 'keyword'")).
		Scan(&charset).Error; err != nil {
		return err
	}
	if charset == "" || strings.EqualFold(charset, "utf8mb4") {
		return nil
	}
	if err := db.Exec(dialect.Q(db, "ALTER TABLE `ai_article_plans` CONVERT TO CHARACTER SET utf8mb4")).Error; err != nil {
		log.Printf("恢复 ai_article_plans 字符集 utf8mb4 失败（当前 %s）：%v", charset, err)
		return err
	}
	log.Printf("已将 ai_article_plans 字符集由 %s 恢复为 utf8mb4", charset)
	return nil
}

type aiArticlePlanIndexColumn struct {
	NonUnique  int           `gorm:"column:non_unique"`
	SeqInIndex int           `gorm:"column:seq_in_index"`
	ColumnName string        `gorm:"column:column_name"`
	SubPart    sql.NullInt64 `gorm:"column:sub_part"`
}

func aiArticlePlanUniqueIndexColumns(db *gorm.DB) ([]aiArticlePlanIndexColumn, bool, error) {
	// 保留原有 MySQL information_schema 查询（含 SUB_PART 前缀索引判定）不动，
	// PostgreSQL 走 pg_catalog 元数据查询；PG 没有前缀索引，列齐且唯一即匹配。
	if dialect.Of(db).Kind() == dialect.Postgres {
		return postgresAiArticlePlanUniqueIndexColumns(db)
	}
	var cols []aiArticlePlanIndexColumn
	if err := db.Raw(
		dialect.Q(db, "SELECT `NON_UNIQUE`, `SEQ_IN_INDEX`, `COLUMN_NAME`, `SUB_PART` FROM `information_schema`.`STATISTICS` "+
			"WHERE `TABLE_SCHEMA` = DATABASE() AND `TABLE_NAME` = 'ai_article_plans' AND `INDEX_NAME` = ? "+
			"ORDER BY `SEQ_IN_INDEX` ASC"), aiArticlePlanUniqueIndex).
		Scan(&cols).Error; err != nil {
		return nil, false, err
	}
	return cols, len(cols) > 0, nil
}

// postgresAiArticlePlanUniqueIndexColumns 用方言元数据接口读取同名索引的
// 唯一性与列顺序，结果映射回 aiArticlePlanIndexColumn（PG 无 SUB_PART，恒为 NULL）。
func postgresAiArticlePlanUniqueIndexColumns(db *gorm.DB) ([]aiArticlePlanIndexColumn, bool, error) {
	d := dialect.Of(db)
	exists, err := d.IndexExists(db, aiArticlePlanTable, aiArticlePlanUniqueIndex)
	if err != nil || !exists {
		return nil, false, err
	}
	unique, err := d.IndexIsUnique(db, aiArticlePlanTable, aiArticlePlanUniqueIndex)
	if err != nil {
		return nil, false, err
	}
	names, err := d.IndexColumns(db, aiArticlePlanTable, aiArticlePlanUniqueIndex)
	if err != nil {
		return nil, false, err
	}
	nonUnique := 1
	if unique {
		nonUnique = 0
	}
	cols := make([]aiArticlePlanIndexColumn, 0, len(names))
	for i, name := range names {
		cols = append(cols, aiArticlePlanIndexColumn{
			NonUnique:  nonUnique,
			SeqInIndex: i + 1,
			ColumnName: name,
		})
	}
	return cols, len(cols) > 0, nil
}

// aiArticlePlanUniqueIndexMatches 判定同名索引是否就是目标唯一索引：
// 唯一、恰好三列且顺序为 type / keyword_hash / place_id、三列都不是前缀索引。
func aiArticlePlanUniqueIndexMatches(cols []aiArticlePlanIndexColumn) bool {
	want := []string{"type", "keyword_hash", "place_id"}
	if len(cols) != len(want) {
		return false
	}
	for i, col := range cols {
		if col.NonUnique != 0 {
			return false
		}
		if !strings.EqualFold(col.ColumnName, want[i]) {
			return false
		}
		if col.SubPart.Valid {
			return false
		}
	}
	return true
}

func formatAiArticlePlanIndexColumns(cols []aiArticlePlanIndexColumn) string {
	if len(cols) == 0 {
		return "（无）"
	}
	parts := make([]string, 0, len(cols))
	for _, col := range cols {
		name := col.ColumnName
		if col.SubPart.Valid {
			name = fmt.Sprintf("%s(%d)", name, col.SubPart.Int64)
		}
		parts = append(parts, name)
	}
	if cols[0].NonUnique != 0 {
		return "非唯一 " + strings.Join(parts, ",")
	}
	return strings.Join(parts, ",")
}

func isDuplicateEntryError(err error) bool {
	return dialect.IsDuplicateKey(err)
}

// addAiArticlePlanColumn 补齐列：MySQL 保持历史 ALTER 原文（R1），
// PostgreSQL 走 AddColumnIfMissingMySQL 自动翻译 MySQL 类型串。
func addAiArticlePlanColumn(db *gorm.DB, column, mysqlColDef string) error {
	if dialect.Of(db).Kind() == dialect.Postgres {
		return dialect.AddColumnIfMissingMySQL(db, aiArticlePlanTable, column, mysqlColDef)
	}
	return db.Exec("ALTER TABLE `" + aiArticlePlanTable + "` ADD COLUMN `" + column + "` " + mysqlColDef).Error
}

// dropAiArticlePlanUniqueIndex 删除同名旧索引：MySQL 保持 ALTER ... DROP INDEX 原文，
// PostgreSQL 走方言 DropIndex（DROP INDEX IF EXISTS）。
func dropAiArticlePlanUniqueIndex(db *gorm.DB) error {
	if dialect.Of(db).Kind() == dialect.Postgres {
		return dialect.DropIndex(db, aiArticlePlanTable, aiArticlePlanUniqueIndex)
	}
	return db.Exec(dialect.Q(db, "ALTER TABLE `ai_article_plans` DROP INDEX `"+aiArticlePlanUniqueIndex+"`")).Error
}

// addAiArticlePlanUniqueIndex 建唯一索引：MySQL 保持历史 ALTER ... ADD UNIQUE INDEX 原文，
// PostgreSQL 走方言 AddIndexIfMissing（CREATE UNIQUE INDEX IF NOT EXISTS）。
func addAiArticlePlanUniqueIndex(db *gorm.DB) error {
	if dialect.Of(db).Kind() == dialect.Postgres {
		return dialect.AddIndexIfMissing(db, aiArticlePlanTable, aiArticlePlanUniqueIndex, true, "type", "keyword_hash", "place_id")
	}
	return db.Exec(dialect.Q(db, "ALTER TABLE `ai_article_plans` ADD UNIQUE INDEX `"+aiArticlePlanUniqueIndex+"` (`type`, `keyword_hash`, `place_id`)")).Error
}

// SyncAiArticlePlan 从服务器中拉取进行中的任务
func (w *Website) SyncAiArticlePlan() {
	//if !w.AiGenerateConfig.Open {
	//	return
	//}
	var plans []*model.AiArticlePlan
	q := dialect.Of(w.DB).QuoteIdent
	w.DB.Model(&model.AiArticlePlan{}).Where(q("status")+" = ? and "+q("use_self")+" = ?", config.AiArticleStatusDoing, false).Find(&plans)

	if len(plans) == 0 {
		return
	}

	for _, plan := range plans {
		err := w.AnqiSyncAiPlanResult(plan)
		if err != nil {
			log.Println("plan text", plan.Id, err)
		}
	}
}
