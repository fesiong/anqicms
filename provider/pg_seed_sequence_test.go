package provider

import (
	"fmt"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// TestInitModelDataSyncsPostgresSeedSequences 锁定 InitModelData 末尾的序列同步调用。
// MySQL 的 AUTO_INCREMENT 会随显式 ID 插入自动前移，但 PostgreSQL 的 serial 不会：
// 安装/初始化写入的种子数据（站点 1、管理员 1、模块 1/2、导航分类 1、
// 管理员分组 1、用户分组 2/3）之后，第一次自增插入会撞主键（2027-01-01 实测
// 第二个站点报 websites_pkey 23505、新增管理员报 admins_pkey 23505）。
// 任何删掉调用、去掉 PG 判断或漏掉某张种子表的改动都必须变红。
func TestInitModelDataSyncsPostgresSeedSequences(t *testing.T) {
	src := readFuncSourceByName(t, "dao.go", "InitModelData")
	if problem := seedSequenceSyncProblem(src); problem != "" {
		t.Fatal(problem)
	}
	// 反向对照：删掉同步调用后，同一个校验器必须判红。
	broken := strings.Replace(src, "dialect.SyncSerialSequencesForTables(", "noop(", 1)
	if seedSequenceSyncProblem(broken) == "" {
		t.Fatal("反向对照失败：删掉 SyncSerialSequencesForTables 调用后护栏仍然通过")
	}
	// 反向对照：漏掉一张种子表也必须判红。
	if seedSequenceSyncProblem(strings.Replace(src, `"user_groups"`, `"other"`, 1)) == "" {
		t.Fatal("反向对照失败：缺少 user_groups 后护栏仍然通过")
	}
	if seedSequenceSyncProblem(strings.Replace(src, `"admins"`, `"other"`, 1)) == "" {
		t.Fatal("反向对照失败：缺少 admins 后护栏仍然通过")
	}
}

func seedSequenceSyncProblem(src string) string {
	if !strings.Contains(src, "dialect.Of(w.DB).Kind() == dialect.Postgres") {
		return "InitModelData 必须在 PostgreSQL 分支调用 dialect.SyncSerialSequencesForTables"
	}
	if !strings.Contains(src, "dialect.SyncSerialSequencesForTables(") {
		return "InitModelData 缺少 dialect.SyncSerialSequencesForTables 调用"
	}
	for _, table := range []string{"websites", "admins", "modules", "nav_types", "admin_groups", "user_groups"} {
		if !strings.Contains(src, fmt.Sprintf(`"%s"`, table)) {
			return fmt.Sprintf("InitModelData 的序列同步缺少种子表 %s", table)
		}
	}
	return ""
}

// TestPGSeedSequenceSyncAfterExplicitIDs 在真实 PostgreSQL 上复现并锁定修复：
// 先写入显式 ID 的种子数据（与 install.go + InitModelData 一致），同步前新增
// 第二个站点必须因序列未前移而撞主键（反向对照），同步后网站及其余种子表
// 的自增插入都能拿到不冲突的新 ID。需要 ANQICMS_PG_TEST_HOST（见
// pg_p0_smoke_test.go），未设置时跳过。
func TestPGSeedSequenceSyncAfterExplicitIDs(t *testing.T) {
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

	// install.go:507-517 等价路径：站点 1 显式 ID=1
	site1 := &model.Website{Id: 1, RootPath: "/tmp/a/", Name: "site1", Status: 1, TokenSecret: "x"}
	if err := db.Save(site1).Error; err != nil {
		t.Fatalf("save site1: %v", err)
	}
	// InitModelData 的显式 ID 种子：模块 1/2、导航分类 1、管理员分组 1、用户分组 2/3
	modules := []model.Module{{Id: 1, TableName: "article"}, {Id: 2, TableName: "product"}}
	if err := db.Create(&modules).Error; err != nil {
		t.Fatalf("seed modules: %v", err)
	}
	if err := db.Create(&model.NavType{Id: 1, Title: "Default Navigation"}).Error; err != nil {
		t.Fatalf("seed nav type: %v", err)
	}
	if err := db.Create(&model.AdminGroup{Id: 1, Title: "Super Administrator"}).Error; err != nil {
		t.Fatalf("seed admin group: %v", err)
	}
	userGroups := []model.UserGroup{{Title: "Ordinary"}, {Id: 2, Title: "Intermediate"}, {Id: 3, Title: "Advanced"}}
	if err := db.Create(&userGroups).Error; err != nil {
		t.Fatalf("seed user groups: %v", err)
	}

	// 反向对照：同步前，新增第二个站点必须因序列未前移而撞主键
	pre := &model.Website{RootPath: "/tmp/b/", Name: "site2", Status: 1, TokenSecret: "y"}
	preErr := db.Save(pre).Error
	if preErr == nil {
		t.Fatal("反向对照失败：序列未同步时第二个站点居然写入成功")
	}
	if !dialect.Of(db).IsDuplicateKey(preErr) {
		t.Fatalf("同步前新增站点应报主键冲突，实际：%v", preErr)
	}

	// 与 InitModelData 末尾相同的同步调用
	if err := dialect.SyncSerialSequencesForTables(db,
		"websites", "modules", "nav_types", "admin_groups", "user_groups"); err != nil {
		t.Fatalf("SyncSerialSequencesForTables: %v", err)
	}

	// 同步后新增第二个站点成功且 id=2
	site2 := &model.Website{RootPath: "/tmp/b/", Name: "site2", Status: 1, TokenSecret: "y"}
	if err := db.Save(site2).Error; err != nil {
		t.Fatalf("save site2 after sync: %v", err)
	}
	if site2.Id != 2 {
		t.Fatalf("site2 id=%d want 2", site2.Id)
	}

	// 其余种子表同步后也应能自增插入
	newModule := &model.Module{TableName: "new"}
	if err := db.Create(newModule).Error; err != nil || newModule.Id != 3 {
		t.Fatalf("create module after sync: err=%v id=%d want 3", err, newModule.Id)
	}
	newNav := &model.NavType{Title: "new nav"}
	if err := db.Create(newNav).Error; err != nil || newNav.Id != 2 {
		t.Fatalf("create nav type after sync: err=%v id=%d want 2", err, newNav.Id)
	}
	newAdminGroup := &model.AdminGroup{Title: "new group"}
	if err := db.Create(newAdminGroup).Error; err != nil || newAdminGroup.Id != 2 {
		t.Fatalf("create admin group after sync: err=%v id=%d want 2", err, newAdminGroup.Id)
	}
	newUserGroup := &model.UserGroup{Title: "new user group"}
	if err := db.Create(newUserGroup).Error; err != nil || newUserGroup.Id <= 3 {
		t.Fatalf("create user group after sync: err=%v id=%d want >3", err, newUserGroup.Id)
	}
}

// TestPGInitModelDataLeavesSequencesUsable 走真实 InitModelData（安装/建站时
// InitWebsite 调用的同一个入口）在全新 PostgreSQL schema 上验证：种子数据写完
// 之后，站点 1（显式 ID=1）之外的自增插入都能正常拿到 ID，不需要人工同步。
func TestPGInitModelDataLeavesSequencesUsable(t *testing.T) {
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
	// install.go 先写站点 1（显式 ID），再调 InitWebsite → InitSetting + InitModelData。
	site1 := &model.Website{Id: 1, RootPath: "/tmp/a/", Name: "site1", Status: 1, TokenSecret: "x"}
	if err := db.Save(site1).Error; err != nil {
		t.Fatalf("save site1: %v", err)
	}
	w := &Website{DB: db, Mysql: cfg}
	w.InitSetting()
	w.InitModelData()

	// 种子表里应确实存在显式 ID 行（否则本用例退化为空跑）。
	var seeded int64
	db.Model(&model.Module{}).Where("id IN ?", []uint{1, 2}).Count(&seeded)
	if seeded != 2 {
		t.Fatalf("InitModelData 未写入显式的模块 1/2，count=%d", seeded)
	}

	site2 := &model.Website{RootPath: "/tmp/b/", Name: "site2", Status: 1, TokenSecret: "y"}
	if err := db.Save(site2).Error; err != nil {
		t.Fatalf("add second site after InitModelData: %v", err)
	}
	if site2.Id <= 1 {
		t.Fatalf("site2 id=%d want > 1", site2.Id)
	}
	newModule := &model.Module{TableName: "new"}
	if err := db.Create(newModule).Error; err != nil || newModule.Id <= 2 {
		t.Fatalf("create module after InitModelData: err=%v id=%d want >2", err, newModule.Id)
	}
	newNav := &model.NavType{Title: "new nav"}
	if err := db.Create(newNav).Error; err != nil || newNav.Id <= 1 {
		t.Fatalf("create nav type after InitModelData: err=%v id=%d want >1", err, newNav.Id)
	}
	newAdminGroup := &model.AdminGroup{Title: "new group"}
	if err := db.Create(newAdminGroup).Error; err != nil || newAdminGroup.Id <= 1 {
		t.Fatalf("create admin group after InitModelData: err=%v id=%d want >1", err, newAdminGroup.Id)
	}
	newUserGroup := &model.UserGroup{Title: "new user group"}
	if err := db.Create(newUserGroup).Error; err != nil || newUserGroup.Id <= 3 {
		t.Fatalf("create user group after InitModelData: err=%v id=%d want >3", err, newUserGroup.Id)
	}
	// InitAdmin 写入第一个管理员时也显式设了 Id=1，admins 序列同样需要前移，
	// 否则后台新增管理员会撞 admins_pkey。
	var adminCount int64
	db.Model(&model.Admin{}).Where("id = 1").Count(&adminCount)
	if adminCount != 1 {
		t.Fatalf("InitModelData 未写入显式 ID=1 的管理员，count=%d", adminCount)
	}
	secondAdmin := &model.Admin{UserName: "second", Password: "x", Status: 1}
	if err := db.Create(secondAdmin).Error; err != nil || secondAdmin.Id <= 1 {
		t.Fatalf("create admin after InitModelData: err=%v id=%d want >1", err, secondAdmin.Id)
	}
}

// TestBulkCopyPathsSyncPostgresSequences 锁定两条会按原 ID 批量写入目标库的路径：
// 多语言子站内容同步（SyncMultiLangSiteContent）与外部站点数据迁移
// （TransferWebData）都用 Save 把带 Id 的行写入目标库；PostgreSQL 的 serial
// 序列不会因显式 ID 前移，结束时不同步的话目标站之后新建内容会撞主键。
func TestBulkCopyPathsSyncPostgresSequences(t *testing.T) {
	multi := readFuncSourceByName(t, "multiLang.go", "SyncMultiLangSiteContent")
	multiCall := "dialect.SyncSerialSequences(targetSite.DB)"
	if problem := bulkCopySyncProblem(multi, multiCall, "targetSite.DeleteCache()"); problem != "" {
		t.Fatal(problem)
	}
	if problem := bulkCopySyncProblem(strings.Replace(multi, multiCall, "noop", 1), multiCall, "targetSite.DeleteCache()"); problem == "" {
		t.Fatal("反向对照失败：删掉多语言同步的 SyncSerialSequences 后护栏仍然通过")
	}

	transfer := readFuncSourceByName(t, "transfer.go", "TransferWebData")
	transferCall := "dialect.SyncSerialSequences(t.w.DB)"
	if problem := bulkCopySyncProblem(transfer, transferCall, ""); problem != "" {
		t.Fatal(problem)
	}
	if problem := bulkCopySyncProblem(strings.Replace(transfer, transferCall, "noop", 1), transferCall, ""); problem == "" {
		t.Fatal("反向对照失败：删掉迁移导入的 SyncSerialSequences 后护栏仍然通过")
	}
}

func bulkCopySyncProblem(src, call, before string) string {
	idx := strings.Index(src, call)
	if idx < 0 {
		return "缺少序列同步调用：" + call
	}
	if before != "" {
		if beforeIdx := strings.Index(src, before); beforeIdx >= 0 && idx > beforeIdx {
			return call + " 必须在 " + before + " 之前调用"
		}
	}
	return ""
}

// TestExplicitIDCreatesSyncPostgresSequences 锁定 SaveNav / SaveNavType /
// SaveTag / SavePlace 的「传了不存在的 id 就按该 id 新建」分支：按传入主键
// 新建的行不会让 PostgreSQL 的 serial 序列前移，不补同步的话下一次自增插入
// 会拿到被占用的 ID 报 duplicate key 23505。删掉同步调用或撤掉 explicitID
// 标记都必须变红。
func TestExplicitIDCreatesSyncPostgresSequences(t *testing.T) {
	cases := []struct {
		file string
		fn   string
		call string
	}{
		{"nav.go", "SaveNav", `SyncSequenceAfterExplicitID(w.DB, "navs")`},
		{"nav.go", "SaveNavType", `SyncSequenceAfterExplicitID(w.DB, "nav_types")`},
		{"tag.go", "SaveTag", `SyncSequenceAfterExplicitID(w.DB, "tags")`},
		{"place.go", "SavePlace", `SyncSequenceAfterExplicitID(w.DB, "places")`},
	}
	for _, tc := range cases {
		src := readFuncSourceByName(t, tc.file, tc.fn)
		if problem := explicitIDSequenceSyncProblem(src, tc.call); problem != "" {
			t.Errorf("%s: %s", tc.fn, problem)
			continue
		}
		// 反向对照：删掉同步调用后，同一个校验器必须判红。
		if explicitIDSequenceSyncProblem(strings.Replace(src, tc.call, "noop", 1), tc.call) == "" {
			t.Errorf("%s 反向对照失败：删掉同步调用后护栏仍然通过", tc.fn)
		}
		// 反向对照：去掉显式 ID 标记后必须判红。
		if explicitIDSequenceSyncProblem(strings.ReplaceAll(src, "explicitID = true", "explicitID = false"), tc.call) == "" {
			t.Errorf("%s 反向对照失败：去掉 explicitID 标记后护栏仍然通过", tc.fn)
		}
	}
}

func explicitIDSequenceSyncProblem(src, call string) string {
	if !strings.Contains(src, "explicitID = true") {
		return "未标记显式 ID 新建分支（explicitID = true）"
	}
	if !strings.Contains(src, call) {
		return "缺少显式 ID 新建后的序列同步调用：" + call
	}
	return ""
}

// TestPGExplicitIDCreatesLeaveSequencesUsable 在真实 PostgreSQL 上走 SaveNav /
// SaveNavType / SaveTag 的「按传入 ID 新建」分支，验证新建后下一次自增插入
// 能拿到不冲突的新 ID（同步前会撞 23505，是修复的反向对照）。
func TestPGExplicitIDCreatesLeaveSequencesUsable(t *testing.T) {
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
	w := &Website{
		DB:             db,
		Cache:          library.InitMemoryCache(),
		System:         &config.SystemConfig{BaseUrl: "https://example.com"},
		Content:        &config.ContentConfig{},
		PluginFulltext: &config.PluginFulltextConfig{},
		PluginPlace:    &config.PluginPlaceConfig{},
		PluginStorage:  &config.PluginStorageConfig{},
		PluginSitemap:  &config.PluginSitemapConfig{},
	}

	// 先证明该分支确实按传入 ID 落库（否则后面的序列断言会空转）。
	nav, err := w.SaveNav(&request.NavConfig{Id: 1, Title: "explicit nav"})
	if err != nil || nav.Id != 1 {
		t.Fatalf("SaveNav explicit id: err=%v id=%d want 1", err, nav.Id)
	}
	nextNav := &model.Nav{Title: "auto nav", Status: 1}
	if err := db.Create(nextNav).Error; err != nil || nextNav.Id <= 1 {
		t.Fatalf("自增新建导航失败（序列未前移会报 23505）: err=%v id=%d want >1", err, nextNav.Id)
	}

	navType, err := w.SaveNavType(&request.NavTypeRequest{Id: 1, Title: "explicit type"})
	if err != nil || navType.Id != 1 {
		t.Fatalf("SaveNavType explicit id: err=%v id=%d want 1", err, navType.Id)
	}
	nextNavType := &model.NavType{Title: "auto type"}
	if err := db.Create(nextNavType).Error; err != nil || nextNavType.Id <= 1 {
		t.Fatalf("自增新建导航分组失败（序列未前移会报 23505）: err=%v id=%d want >1", err, nextNavType.Id)
	}

	// 隐藏状态（status=0）只跳过保存后的推送/GetUrl（该分支依赖站点注册表），
	// 不影响「按传入 ID 新建 + 补同步序列」这条被测路径。
	hidden := uint(0)
	tag, err := w.SaveTag(&request.PluginTag{Id: 1, Title: "explicit tag", Status: &hidden})
	if err != nil || tag.Id != 1 {
		t.Fatalf("SaveTag explicit id: err=%v id=%d want 1", err, tag.Id)
	}
	nextTag := &model.Tag{Title: "auto tag", Status: 1}
	if err := db.Create(nextTag).Error; err != nil || nextTag.Id <= 1 {
		t.Fatalf("自增新建标签失败（序列未前移会报 23505）: err=%v id=%d want >1", err, nextTag.Id)
	}

	placeTitle := "explicit place"
	placeToken := "explicit-place"
	hiddenPlace := uint(0)
	// 隐藏状态 + Suppress* 跳过保存后的推送与 sitemap/互链重算（依赖站点注册表与异步任务），
	// 不影响「按传入 ID 新建 + 补同步序列」这条被测路径。
	place, err := w.SavePlace(&request.PlaceRequest{
		Id: 1, Title: &placeTitle, UrlToken: &placeToken, Status: &hiddenPlace,
		SuppressPush: true, SuppressSitemap: true, SuppressSiblings: true,
	})
	if err != nil || place.Id != 1 {
		t.Fatalf("SavePlace explicit id: err=%v id=%d want 1", err, place.Id)
	}
	nextPlace := &model.Place{Title: "auto place", Status: 1}
	if err := db.Create(nextPlace).Error; err != nil || nextPlace.Id <= 1 {
		t.Fatalf("自增新建分站失败（序列未前移会报 23505）: err=%v id=%d want >1", err, nextPlace.Id)
	}
}
