package provider

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// TestGeoMonitorModelsRegisteredForMigration 锁住 GEO 可见度 P0 的 5 个新模型
// 必须出现在 AutoMigrateDB 的 models 清单里：漏注册会导致老站升级后缺表，
// 而本特性按规格不允许新增任何 ensure* 幂等建表兜底。
func TestGeoMonitorModelsRegisteredForMigration(t *testing.T) {
	models := autoMigrateModels(t)
	// 反向对照：连一直都在的 Admin 都解析不到，说明提取逻辑坏了。
	if !models["Admin"] {
		t.Fatal("反向对照失败：Admin 未在解析结果中，清单提取逻辑失效")
	}
	required := []string{
		"GeoQuestion", "GeoAnswerSample", "GeoCitation",
		"GeoSourceAsset", "GeoSourceQuestion", "GeoActionItem",
	}
	for _, name := range required {
		if !models[name] {
			t.Errorf("%s 未加入 AutoMigrateDB 的 models 清单 —— 新装/升级站点会缺表", name)
		}
	}

	// 本特性不新增 ensure* 旁路建表：检查 dao.go 的 AutoMigrateDB 函数体没有偷偷加调用。
	dao := readTestSource(t, "dao.go")
	start := strings.Index(dao, "func AutoMigrateDB(")
	if start < 0 {
		t.Fatal("未找到 AutoMigrateDB")
	}
	body := dao[start:]
	if end := strings.Index(body[len("func"):], "\nfunc "); end >= 0 {
		body = body[:end+len("func")]
	}
	for _, forbidden := range []string{"ensureGeoMonitor", "ensureGeoQuestion", "ensureGeoAnswerSample", "ensureGeoSource"} {
		if strings.Contains(body, forbidden) {
			t.Errorf("AutoMigrateDB 不应调用旁路建表函数 %s（本特性统一走 GORM AutoMigrate）", forbidden)
		}
	}
}

func newGeoMonitorTempDB(t *testing.T) *gorm.DB {
	t.Helper()
	base := GetDefaultDB()
	if base == nil {
		t.Skip("本地无可用数据库，跳过")
	}
	name := fmt.Sprintf("anqi_geomon_test_%d", time.Now().UnixNano()%1000000000)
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

// TestGeoMonitorAutoMigrateCreatesTablesAndIndexes 在全新临时库上走真实 AutoMigrateDB，
// 验证新表与关键唯一索引存在、重复迁移幂等、external_key_hash 允许重复 NULL。
func TestGeoMonitorAutoMigrateCreatesTablesAndIndexes(t *testing.T) {
	db := newGeoMonitorTempDB(t)
	if err := AutoMigrateDB(db, true); err != nil {
		t.Fatalf("AutoMigrateDB 失败：%v", err)
	}
	for _, table := range []string{
		"geo_questions", "geo_answer_samples", "geo_citations",
		"geo_source_assets", "geo_source_questions", "geo_action_items",
	} {
		if !db.Migrator().HasTable(table) {
			t.Errorf("AutoMigrateDB 后缺少表 %s", table)
		}
	}
	// 反向对照：不存在的表必须判定为 false，避免 HasTable 恒真。
	if db.Migrator().HasTable("geo_questions_not_exists") {
		t.Fatal("反向对照失败：不存在的表被判为存在")
	}
	indexes := []struct {
		table string
		name  string
	}{
		{"geo_questions", "uk_geo_question_scope"},
		{"geo_answer_samples", "uk_geo_sample_external"},
		{"geo_citations", "uk_geo_citation_sample_url"},
		{"geo_source_assets", "uk_geo_source_url"},
		{"geo_source_questions", "uk_geo_source_question"},
		{"geo_action_items", "idx_geo_action_status_due"},
		{"geo_action_items", "idx_geo_action_owner"},
		{"geo_action_items", "idx_geo_action_audit_check"},
		{"geo_action_items", "idx_geo_action_question"},
		{"geo_action_items", "idx_geo_action_source"},
	}
	for _, idx := range indexes {
		if !db.Migrator().HasIndex(idx.table, idx.name) {
			t.Errorf("表 %s 缺少关键索引 %s", idx.table, idx.name)
		}
	}
	if db.Migrator().HasIndex("geo_questions", "uk_geo_not_exists") {
		t.Fatal("反向对照失败：不存在的索引被判为存在")
	}

	// 重复迁移必须幂等。
	if err := AutoMigrateDB(db, true); err != nil {
		t.Fatalf("重复 AutoMigrateDB 失败：%v", err)
	}

	// external_key_hash 为 NULL 的多行应允许共存（MySQL 唯一索引语义）。
	a := &model.GeoAnswerSample{QuestionId: 1, QuestionText: "q", Platform: "doubao", AnswerText: "a"}
	b := &model.GeoAnswerSample{QuestionId: 1, QuestionText: "q", Platform: "doubao", AnswerText: "b"}
	if err := db.Create(a).Error; err != nil {
		t.Fatalf("写入第一条样本失败：%v", err)
	}
	if err := db.Create(b).Error; err != nil {
		t.Fatalf("NULL external_key_hash 的第二条样本被拒绝：%v", err)
	}
	hash := strings.Repeat("a", 64)
	if err := db.Create(&model.GeoAnswerSample{QuestionId: 1, QuestionText: "q", Platform: "doubao", AnswerText: "c", ExternalKeyHash: &hash}).Error; err != nil {
		t.Fatalf("写入带 external_key_hash 的样本失败：%v", err)
	}
	if err := db.Create(&model.GeoAnswerSample{QuestionId: 1, QuestionText: "q", Platform: "doubao", AnswerText: "d", ExternalKeyHash: &hash}).Error; err == nil {
		t.Fatal("重复 external_key_hash 应被唯一索引拒绝")
	}
}
