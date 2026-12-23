package provider

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

func mysqlBackupTestConfigFromEnv(t *testing.T) *config.MysqlConfig {
	t.Helper()
	host := os.Getenv("ANQICMS_MYSQL_TEST_HOST")
	if host == "" {
		t.Skip("ANQICMS_MYSQL_TEST_HOST not set; skipping MySQL/PostgreSQL cross-engine backup test")
	}
	port, _ := strconv.Atoi(os.Getenv("ANQICMS_MYSQL_TEST_PORT"))
	if port == 0 {
		port = 3306
	}
	db := os.Getenv("ANQICMS_MYSQL_TEST_DATABASE")
	if db == "" {
		db = "anqicms_test"
	}
	return &config.MysqlConfig{
		Driver: "mysql", Host: host, Port: port, Database: db,
		User: os.Getenv("ANQICMS_MYSQL_TEST_USER"), Password: os.Getenv("ANQICMS_MYSQL_TEST_PASSWORD"),
	}
}

func resetMySQLTestDB(t *testing.T, db *gorm.DB) {
	t.Helper()
	var tables []string
	if err := db.Raw("SELECT TABLE_NAME FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_TYPE = 'BASE TABLE'").Scan(&tables).Error; err != nil {
		t.Fatalf("list MySQL tables: %v", err)
	}
	_ = db.Exec("SET FOREIGN_KEY_CHECKS = 0").Error
	for _, table := range tables {
		if err := db.Exec("DROP TABLE IF EXISTS " + quoteBackupIdent(dialect.MySQL, table)).Error; err != nil {
			t.Fatalf("drop MySQL table %s: %v", table, err)
		}
	}
	_ = db.Exec("SET FOREIGN_KEY_CHECKS = 1").Error
}

func resetPGTestSchema(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := db.Exec("DROP SCHEMA IF EXISTS public CASCADE").Error; err != nil {
		t.Fatalf("drop PG schema: %v", err)
	}
	if err := db.Exec("CREATE SCHEMA public").Error; err != nil {
		t.Fatalf("create PG schema: %v", err)
	}
}

func newBackupTestWebsite(id uint, db *gorm.DB, cfg *config.MysqlConfig, rootPath, dataPath, publicPath string) *Website {
	if !strings.HasSuffix(rootPath, string(filepath.Separator)) {
		rootPath += string(filepath.Separator)
	}
	if !strings.HasSuffix(dataPath, string(filepath.Separator)) {
		dataPath += string(filepath.Separator)
	}
	if !strings.HasSuffix(publicPath, string(filepath.Separator)) {
		publicPath += string(filepath.Separator)
	}
	return &Website{
		Id:         id,
		DB:         db,
		Mysql:      cfg,
		RootPath:   rootPath,
		DataPath:   dataPath,
		PublicPath: publicPath,
		Cache:      library.InitTransientCache(),
		Template:   &StoreTemplates{Templates: map[string]int64{}},
		System:     &config.SystemConfig{TemplateName: "default", Language: "zh-CN", Timezone: DefaultTimezone},
	}
}

func repoRootForBackupTest(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "template", "default", "data.db")); err != nil {
		t.Fatalf("default template data.db not found under %s: %v", root, err)
	}
	return root
}

func copyFileForTest(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), os.ModePerm); err != nil {
		t.Fatalf("mkdir %s: %v", filepath.Dir(dst), err)
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatalf("open %s: %v", src, err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatalf("create %s: %v", dst, err)
	}
	defer out.Close()
	if _, err := io.Copy(out, in); err != nil {
		t.Fatalf("copy %s -> %s: %v", src, dst, err)
	}
}

func backupZipForTest(t *testing.T, w *Website) (string, string) {
	t.Helper()
	bs := &BackupStatus{w: w}
	if err := bs.BackupData(); err != nil {
		t.Fatalf("BackupData: %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(w.DataPath, "backup"))
	if err != nil {
		t.Fatalf("read backup dir: %v", err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".zip") {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		t.Fatal("BackupData produced no .zip file")
	}
	sort.Strings(names)
	name := names[len(names)-1]
	return name, filepath.Join(w.DataPath, "backup", name)
}

func tableRowCount(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var count int64
	d := dialect.Of(db)
	if err := db.Raw("SELECT COUNT(*) FROM " + d.QuoteIdent(table)).Scan(&count).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return count
}

func assertTableCountsEqual(t *testing.T, srcDB, dstDB *gorm.DB, tables []string) {
	t.Helper()
	for _, table := range tables {
		want := tableRowCount(t, srcDB, table)
		got := tableRowCount(t, dstDB, table)
		if got != want {
			t.Errorf("table %s count = %d, want %d", table, got, want)
		}
	}
}

func assertDefaultTemplateCountsFromDataDB(t *testing.T, db *gorm.DB, repoRoot string) {
	t.Helper()
	zr, err := zip.OpenReader(filepath.Join(repoRoot, "template", "default", "data.db"))
	if err != nil {
		t.Fatalf("open default template data.db: %v", err)
	}
	defer zr.Close()
	// data.db 的条目名是 RestoreDesignData 的分支名；取其中关键数组长度作为
	// 初始化是否真正写入的独立预期，避免只做源/目标互相比较。
	entryTable := map[string]string{
		"archives":      "archives",
		"categories":    "categories",
		"attachments":   "attachments",
		"modules":       "modules",
		"navs":          "navs",
		"tags":          "tags",
		"tagData":       "tag_data",
		"userGroups":    "user_groups",
		"places":        "places",
		"geoBusinesses": "geo_businesses",
	}
	for entry, table := range entryTable {
		f := findZipEntry(zr.File, entry)
		if f == nil {
			t.Fatalf("default template data.db missing entry %q", entry)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open data.db/%s: %v", entry, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read data.db/%s: %v", entry, err)
		}
		var rows []json.RawMessage
		if err := json.Unmarshal(data, &rows); err != nil {
			t.Fatalf("parse data.db/%s: %v", entry, err)
		}
		got := tableRowCount(t, db, table)
		if got != int64(len(rows)) {
			t.Errorf("default template table %s count = %d, want %d from data.db/%s", table, got, len(rows), entry)
		}
	}
	// 动态模块表由 modules 里的表定义迁移产生，默认模板应有文章/产品/案例三类数据。
	for _, table := range []string{"article", "product", "case"} {
		if !db.Migrator().HasTable(table) {
			t.Errorf("dynamic module table %s missing", table)
			continue
		}
		if got := tableRowCount(t, db, table); got == 0 {
			t.Errorf("dynamic module table %s is empty after default template init", table)
		}
	}
}

func assertArchiveContentEqual(t *testing.T, srcDB, dstDB *gorm.DB) {
	t.Helper()
	var srcArchive, dstArchive model.Archive
	if err := srcDB.Order("id asc").First(&srcArchive).Error; err != nil {
		t.Fatalf("read source archive: %v", err)
	}
	if err := dstDB.Where("id = ?", srcArchive.Id).First(&dstArchive).Error; err != nil {
		t.Fatalf("read restored archive id=%d: %v", srcArchive.Id, err)
	}
	if dstArchive.Title != srcArchive.Title || dstArchive.UrlToken != srcArchive.UrlToken ||
		dstArchive.CategoryId != srcArchive.CategoryId || dstArchive.ModuleId != srcArchive.ModuleId {
		t.Fatalf("restored archive mismatch: got %+v, want %+v", dstArchive, srcArchive)
	}
	var srcData, dstData model.ArchiveData
	if err := srcDB.Where("id = ?", srcArchive.Id).First(&srcData).Error; err == nil {
		if err := dstDB.Where("id = ?", srcArchive.Id).First(&dstData).Error; err != nil {
			t.Fatalf("read restored archive_data: %v", err)
		}
		if dstData.Content != srcData.Content {
			t.Errorf("restored archive_data content differs (got %d bytes, want %d bytes)", len(dstData.Content), len(srcData.Content))
		}
	}
	var srcSetting, dstSetting model.Setting
	if err := srcDB.Where(dialect.Q(srcDB, "`key` = ?"), SystemSettingKey).First(&srcSetting).Error; err == nil {
		if err := dstDB.Where(dialect.Q(dstDB, "`key` = ?"), SystemSettingKey).First(&dstSetting).Error; err != nil {
			t.Fatalf("read restored system setting: %v", err)
		}
		if dstSetting.Value != srcSetting.Value {
			t.Errorf("restored system setting differs")
		}
	}
}

func assertNewTagIDAdvances(t *testing.T, db *gorm.DB, target string) {
	t.Helper()
	var maxID uint
	if err := db.Model(&model.Tag{}).Select("COALESCE(MAX(id),0)").Scan(&maxID).Error; err != nil {
		t.Fatalf("[%s] query max tag id: %v", target, err)
	}
	tag := &model.Tag{Title: "after cross-engine restore", UrlToken: "after-cross-engine-restore"}
	if err := db.Create(tag).Error; err != nil {
		t.Fatalf("[%s] create tag after restore: %v", target, err)
	}
	if tag.Id <= maxID {
		t.Fatalf("[%s] new tag id = %d, want > restored max id %d (sequence not advanced)", target, tag.Id, maxID)
	}
}

// TestBackupV2BidirectionalDefaultTemplate 用真实 MySQL / PostgreSQL 验证：
// 1. 两端各自用 default 模板 data.db 初始化站点数据；
// 2. MySQL 备份 -> PostgreSQL 恢复，PostgreSQL 备份 -> MySQL 恢复；
// 3. 数据行数、文档内容/正文、系统设置保持一致，序列推进到最大 ID 之后。
//
// 需要同时设置 ANQICMS_MYSQL_TEST_* 与 ANQICMS_PG_TEST_*，且两个库都是可清空的
// 测试库（测试会 DROP 全部表）。
func TestBackupV2BidirectionalDefaultTemplate(t *testing.T) {
	mysqlCfg := mysqlBackupTestConfigFromEnv(t)
	pgCfg := pgSmokeConfigFromEnv(t)
	repoRoot := repoRootForBackupTest(t)

	myDB, err := InitDB(mysqlCfg)
	if err != nil {
		t.Fatalf("InitDB(MySQL): %v", err)
	}
	pgDB, err := InitDB(pgCfg)
	if err != nil {
		t.Fatalf("InitDB(PostgreSQL): %v", err)
	}

	prepareMySQL := func() {
		resetMySQLTestDB(t, myDB)
		if err := AutoMigrateDB(myDB, true); err != nil {
			t.Fatalf("AutoMigrateDB(MySQL): %v", err)
		}
	}
	preparePG := func() {
		resetPGTestSchema(t, pgDB)
		if err := AutoMigrateDB(pgDB, true); err != nil {
			t.Fatalf("AutoMigrateDB(PostgreSQL): %v", err)
		}
	}

	// ---- 方向一：MySQL 初始化默认模板 -> 备份 -> PostgreSQL 恢复 ----
	prepareMySQL()
	myRoot := filepath.Join(t.TempDir(), "mysql-site") + string(filepath.Separator)
	myData := filepath.Join(t.TempDir(), "mysql-data") + string(filepath.Separator)
	mySite := newBackupTestWebsite(92001, myDB, mysqlCfg, myRoot, myData, myRoot+"public/")
	websites.Set(mySite)
	defer websites.Delete(mySite.Id)
	// RestoreDesignData 从 RootPath/template/default/data.db 读取模板数据。
	mySite.RootPath = repoRoot + string(filepath.Separator)
	mySite.PublicPath = filepath.Join(repoRoot, "public") + string(filepath.Separator)
	if err := mySite.RestoreDesignData("default"); err != nil {
		t.Fatalf("MySQL RestoreDesignData(default): %v", err)
	}
	assertDefaultTemplateCountsFromDataDB(t, myDB, repoRoot)

	myZipName, myZipPath := backupZipForTest(t, mySite)
	myManifest := readBackupManifest(t, myZipPath)
	if myManifest.Engine != string(dialect.MySQL) {
		t.Fatalf("MySQL backup manifest engine = %q, want mysql", myManifest.Engine)
	}
	sourceTables := make([]string, 0, len(myManifest.Tables))
	for _, table := range myManifest.Tables {
		sourceTables = append(sourceTables, table.Name)
	}

	preparePG()
	pgRoot := filepath.Join(t.TempDir(), "pg-site") + string(filepath.Separator)
	pgData := filepath.Join(t.TempDir(), "pg-data") + string(filepath.Separator)
	pgTarget := newBackupTestWebsite(92002, pgDB, pgCfg, pgRoot, pgData, pgRoot+"public/")
	pgZipName := "mysql_to_pg.zip"
	copyFileForTest(t, myZipPath, filepath.Join(pgData, "backup", pgZipName))
	bsPG := &BackupStatus{w: pgTarget}
	if err := bsPG.RestoreData(pgZipName); err != nil {
		t.Fatalf("RestoreData(MySQL -> PostgreSQL, %s): %v", myZipName, err)
	}
	if _, err := os.Stat(filepath.Join(pgRoot, "template", "default", "base.html")); err != nil {
		t.Errorf("MySQL -> PostgreSQL restore did not restore template/base.html: %v", err)
	}
	assertTableCountsEqual(t, myDB, pgDB, sourceTables)
	assertArchiveContentEqual(t, myDB, pgDB)
	assertNewTagIDAdvances(t, pgDB, "PostgreSQL")

	// ---- 方向二：PostgreSQL 初始化默认模板 -> 备份 -> MySQL 恢复 ----
	preparePG()
	pgSource := newBackupTestWebsite(92003, pgDB, pgCfg, repoRoot+string(filepath.Separator), filepath.Join(t.TempDir(), "pg-source-data")+string(filepath.Separator), filepath.Join(repoRoot, "public")+string(filepath.Separator))
	websites.Set(pgSource)
	defer websites.Delete(pgSource.Id)
	if err := pgSource.RestoreDesignData("default"); err != nil {
		t.Fatalf("PostgreSQL RestoreDesignData(default): %v", err)
	}
	assertDefaultTemplateCountsFromDataDB(t, pgDB, repoRoot)

	pgZipName, pgZipPath := backupZipForTest(t, pgSource)
	pgManifest := readBackupManifest(t, pgZipPath)
	if pgManifest.Engine != string(dialect.Postgres) {
		t.Fatalf("PostgreSQL backup manifest engine = %q, want postgres", pgManifest.Engine)
	}
	pgSourceTables := make([]string, 0, len(pgManifest.Tables))
	for _, table := range pgManifest.Tables {
		pgSourceTables = append(pgSourceTables, table.Name)
	}

	prepareMySQL()
	myRoot2 := filepath.Join(t.TempDir(), "mysql-target") + string(filepath.Separator)
	myData2 := filepath.Join(t.TempDir(), "mysql-target-data") + string(filepath.Separator)
	myTarget := newBackupTestWebsite(92004, myDB, mysqlCfg, myRoot2, myData2, myRoot2+"public/")
	myZipName2 := "pg_to_mysql.zip"
	copyFileForTest(t, pgZipPath, filepath.Join(myData2, "backup", myZipName2))
	bsMySQL := &BackupStatus{w: myTarget}
	if err := bsMySQL.RestoreData(myZipName2); err != nil {
		t.Fatalf("RestoreData(PostgreSQL -> MySQL, %s): %v", pgZipName, err)
	}
	assertTableCountsEqual(t, pgDB, myDB, pgSourceTables)
	assertArchiveContentEqual(t, pgDB, myDB)
	assertNewTagIDAdvances(t, myDB, "MySQL")
}

// TestLegacyBackupCrossEngineRejectedWithoutSideEffects 验证旧 database.sql / .sql
// 在目标引擎不同时，会在改动模板或数据库之前被拒绝。
func TestLegacyBackupCrossEngineRejectedWithoutSideEffects(t *testing.T) {
	mysqlCfg := mysqlBackupTestConfigFromEnv(t)
	pgCfg := pgSmokeConfigFromEnv(t)

	myDB, err := InitDB(mysqlCfg)
	if err != nil {
		t.Fatalf("InitDB(MySQL): %v", err)
	}
	pgDB, err := InitDB(pgCfg)
	if err != nil {
		t.Fatalf("InitDB(PostgreSQL): %v", err)
	}
	resetPGTestSchema(t, pgDB)
	if err := AutoMigrateDB(pgDB, true); err != nil {
		t.Fatalf("AutoMigrateDB(PostgreSQL): %v", err)
	}
	markerValue := "legacy-cross-engine-marker"
	if err := pgDB.Create(&model.Setting{Key: "legacy_cross_engine_marker", Value: markerValue}).Error; err != nil {
		t.Fatalf("create PG marker: %v", err)
	}
	pgRoot := filepath.Join(t.TempDir(), "pg-legacy-target") + string(filepath.Separator)
	pgData := filepath.Join(t.TempDir(), "pg-legacy-data") + string(filepath.Separator)
	pgTarget := newBackupTestWebsite(92005, pgDB, pgCfg, pgRoot, pgData, pgRoot+"public/")

	// 旧版 MySQL zip：含 database.sql 与 template marker
	mysqlLegacyZip := filepath.Join(pgData, "backup", "legacy-mysql.zip")
	if err := os.MkdirAll(filepath.Dir(mysqlLegacyZip), os.ModePerm); err != nil {
		t.Fatal(err)
	}
	zf, err := os.Create(mysqlLegacyZip)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	w, _ := zw.Create("database.sql")
	_, _ = w.Write([]byte("CREATE TABLE `settings` (`key` varchar(191));\nINSERT INTO `settings` VALUES ('x');\n"))
	w, _ = zw.Create("template/marker.txt")
	_, _ = w.Write([]byte("must-not-be-written"))
	_ = zw.Close()
	_ = zf.Close()

	bs := &BackupStatus{w: pgTarget}
	err = bs.RestoreData("legacy-mysql.zip")
	if err == nil || !strings.Contains(err.Error(), "legacy backup") || !strings.Contains(err.Error(), "mysql") || !strings.Contains(err.Error(), "postgres") {
		t.Fatalf("legacy MySQL zip on PG err = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(pgRoot, "template", "default", "marker.txt")); !os.IsNotExist(statErr) {
		t.Errorf("rejected legacy restore modified template files: stat err=%v", statErr)
	}
	var got model.Setting
	if err := pgDB.Where(dialect.Q(pgDB, "`key` = ?"), "legacy_cross_engine_marker").First(&got).Error; err != nil || got.Value != markerValue {
		t.Errorf("rejected legacy restore changed database rows: value=%q err=%v", got.Value, err)
	}

	// 旧版 PostgreSQL 纯 .sql 在 MySQL 目标上同样拒绝，且不产生副作用。
	resetMySQLTestDB(t, myDB)
	if err := AutoMigrateDB(myDB, true); err != nil {
		t.Fatalf("AutoMigrateDB(MySQL): %v", err)
	}
	if err := myDB.Create(&model.Setting{Key: "legacy_cross_engine_marker", Value: markerValue}).Error; err != nil {
		t.Fatalf("create MySQL marker: %v", err)
	}
	myRoot := filepath.Join(t.TempDir(), "mysql-legacy-target") + string(filepath.Separator)
	myData := filepath.Join(t.TempDir(), "mysql-legacy-data") + string(filepath.Separator)
	myTarget := newBackupTestWebsite(92006, myDB, mysqlCfg, myRoot, myData, myRoot+"public/")
	if err := os.MkdirAll(filepath.Join(myData, "backup"), os.ModePerm); err != nil {
		t.Fatal(err)
	}
	pgLegacySQL := "DROP TABLE IF EXISTS \"settings\";\nCREATE TABLE \"settings\" (\"key\" varchar(191));\n"
	if err := os.WriteFile(filepath.Join(myData, "backup", "legacy-pg.sql"), []byte(pgLegacySQL), 0644); err != nil {
		t.Fatal(err)
	}
	bs2 := &BackupStatus{w: myTarget}
	err = bs2.RestoreData("legacy-pg.sql")
	if err == nil || !strings.Contains(err.Error(), "legacy backup") || !strings.Contains(err.Error(), "postgres") || !strings.Contains(err.Error(), "mysql") {
		t.Fatalf("legacy PG sql on MySQL err = %v", err)
	}
	var gotMy model.Setting
	if err := myDB.Where(dialect.Q(myDB, "`key` = ?"), "legacy_cross_engine_marker").First(&gotMy).Error; err != nil || gotMy.Value != markerValue {
		t.Errorf("rejected legacy PG sql changed MySQL rows: value=%q err=%v", gotMy.Value, err)
	}
}

func buildLegacyBackupZip(t *testing.T, w *Website, zipPath string, templateMarker string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(zipPath), os.ModePerm); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	sqlEntry, err := zw.Create("database.sql")
	if err != nil {
		t.Fatal(err)
	}
	tables, err := w.DB.Migrator().GetTables()
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(tables)
	dumper := (&BackupStatus{w: w}).dumper()
	for _, table := range tables {
		if strings.Contains(table, "_logs") {
			continue
		}
		if err := dumper.DumpSchema(table, sqlEntry); err != nil {
			t.Fatalf("legacy DumpSchema(%s): %v", table, err)
		}
		if err := dumper.DumpRows(table, sqlEntry); err != nil {
			t.Fatalf("legacy DumpRows(%s): %v", table, err)
		}
	}
	if templateMarker != "" {
		w2, err := zw.Create("template/legacy-marker.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w2.Write([]byte(templateMarker)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return zipPath
}

func zipSQLToFile(t *testing.T, zipPath, dst string) {
	t.Helper()
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	f := findZipEntry(zr.File, "database.sql")
	if f == nil {
		t.Fatal("legacy zip missing database.sql")
	}
	rc, err := f.Open()
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), os.ModePerm); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0644); err != nil {
		t.Fatal(err)
	}
}

// TestLegacyBackupSameEngineStillRestores 锁定旧 database.sql（.zip 与纯 .sql）
// 在同引擎上的恢复能力仍然保留。
func TestLegacyBackupSameEngineStillRestores(t *testing.T) {
	mysqlCfg := mysqlBackupTestConfigFromEnv(t)
	pgCfg := pgSmokeConfigFromEnv(t)
	repoRoot := repoRootForBackupTest(t)

	myDB, err := InitDB(mysqlCfg)
	if err != nil {
		t.Fatalf("InitDB(MySQL): %v", err)
	}
	pgDB, err := InitDB(pgCfg)
	if err != nil {
		t.Fatalf("InitDB(PostgreSQL): %v", err)
	}

	run := func(name string, db *gorm.DB, cfg *config.MysqlConfig, prepare func()) {
		t.Run(name, func(t *testing.T) {
			prepare()
			if err := AutoMigrateDB(db, true); err != nil {
				t.Fatalf("AutoMigrateDB(%s): %v", name, err)
			}
			const secret = "legacy same-engine value O'Brien \\ 中文"
			tag := &model.Tag{Title: "legacy same engine", UrlToken: "legacy-same-engine"}
			if err := db.Create(tag).Error; err != nil {
				t.Fatalf("create tag: %v", err)
			}
			if err := db.Create(&model.Setting{Key: "legacy_same_engine", Value: secret}).Error; err != nil {
				t.Fatalf("create setting: %v", err)
			}
			srcRoot := repoRoot + string(filepath.Separator)
			src := newBackupTestWebsite(0, db, cfg, srcRoot, filepath.Join(t.TempDir(), "src-data")+string(filepath.Separator), filepath.Join(repoRoot, "public")+string(filepath.Separator))
			zipPath := filepath.Join(t.TempDir(), "backup", "legacy.zip")
			buildLegacyBackupZip(t, src, zipPath, "legacy-template-ok")

			targetRoot := filepath.Join(t.TempDir(), "target") + string(filepath.Separator)
			targetData := filepath.Join(t.TempDir(), "target-data") + string(filepath.Separator)
			target := newBackupTestWebsite(0, db, cfg, targetRoot, targetData, targetRoot+"public/")
			copyFileForTest(t, zipPath, filepath.Join(targetData, "backup", "legacy.zip"))
			if err := (&BackupStatus{w: target}).RestoreData("legacy.zip"); err != nil {
				t.Fatalf("legacy zip same-engine restore: %v", err)
			}
			var got model.Setting
			if err := db.Where(dialect.Q(db, "`key` = ?"), "legacy_same_engine").First(&got).Error; err != nil || got.Value != secret {
				t.Fatalf("setting after legacy zip restore = %q err=%v", got.Value, err)
			}
			if marker, err := os.ReadFile(filepath.Join(targetRoot, "template", "default", "legacy-marker.txt")); err != nil || string(marker) != "legacy-template-ok" {
				t.Fatalf("legacy template marker = %q err=%v", string(marker), err)
			}

			// 旧 .sql 单文件也必须保持同引擎可恢复。
			sqlPath := filepath.Join(targetData, "backup", "legacy.sql")
			zipSQLToFile(t, zipPath, sqlPath)
			if err := (&BackupStatus{w: target}).RestoreData("legacy.sql"); err != nil {
				t.Fatalf("legacy .sql same-engine restore: %v", err)
			}
			var gotSQL model.Setting
			if err := db.Where(dialect.Q(db, "`key` = ?"), "legacy_same_engine").First(&gotSQL).Error; err != nil || gotSQL.Value != secret {
				t.Fatalf("setting after legacy .sql restore = %q err=%v", gotSQL.Value, err)
			}
		})
	}

	run("mysql", myDB, mysqlCfg, func() {
		resetMySQLTestDB(t, myDB)
	})
	run("postgres", pgDB, pgCfg, func() {
		resetPGTestSchema(t, pgDB)
	})
}

func assertProbeRow(t *testing.T, db *gorm.DB, kind dialect.Kind) {
	t.Helper()
	var flag bool
	var amount, dateVal, timeVal, datetimeVal, meta, metaJSON string
	var ratio float64
	var payload []byte
	var id int64
	var query string
	if kind == dialect.Postgres {
		query = `SELECT id, flag, amount::text, ratio, payload, on_date::text, on_time::text,
		                on_datetime::text, meta, meta_json::text FROM "backup_probe" WHERE id = 7`
	} else {
		query = "SELECT id, flag, CAST(amount AS CHAR), ratio, payload, CAST(on_date AS CHAR), CAST(on_time AS CHAR), CAST(on_datetime AS CHAR), meta, meta_json FROM `backup_probe` WHERE id = 7"
	}
	if err := db.Raw(query).Row().Scan(&id, &flag, &amount, &ratio, &payload, &dateVal, &timeVal, &datetimeVal, &meta, &metaJSON); err != nil {
		t.Fatalf("[%s] read probe row: %v", kind, err)
	}
	if id != 7 || !flag {
		t.Errorf("[%s] id/flag = %d/%v, want 7/true", kind, id, flag)
	}
	if amount != "123456789.123456" {
		t.Errorf("[%s] amount = %q", kind, amount)
	}
	if ratio < 3.249 || ratio > 3.251 {
		t.Errorf("[%s] ratio = %v", kind, ratio)
	}
	wantPayload := []byte{0, 1, 2, 255, 10, 13}
	if string(payload) != string(wantPayload) {
		t.Errorf("[%s] payload = %v, want %v", kind, payload, wantPayload)
	}
	if dateVal != "2026-12-23" {
		t.Errorf("[%s] date = %q", kind, dateVal)
	}
	if !strings.HasPrefix(timeVal, "12:34:56") {
		t.Errorf("[%s] time = %q", kind, timeVal)
	}
	if !strings.HasPrefix(datetimeVal, "2026-12-23 12:34:56.123") {
		t.Errorf("[%s] datetime = %q", kind, datetimeVal)
	}
	const wantMeta = "O'Brien \\ 路径\nsecond line\tend"
	if meta != wantMeta {
		t.Errorf("[%s] meta = %q, want %q", kind, meta, wantMeta)
	}
	var gotJSON map[string]any
	if err := json.Unmarshal([]byte(metaJSON), &gotJSON); err != nil {
		t.Fatalf("[%s] meta_json not valid JSON: %v (%q)", kind, err, metaJSON)
	}
	if gotJSON["a"] != "<&>" || gotJSON["b"].(float64) != 2 {
		t.Errorf("[%s] meta_json = %v", kind, gotJSON)
	}
}

func TestBackupV2CrossEngineColumnConversions(t *testing.T) {
	mysqlCfg := mysqlBackupTestConfigFromEnv(t)
	pgCfg := pgSmokeConfigFromEnv(t)

	myDB, err := InitDB(mysqlCfg)
	if err != nil {
		t.Fatalf("InitDB(MySQL): %v", err)
	}
	pgDB, err := InitDB(pgCfg)
	if err != nil {
		t.Fatalf("InitDB(PostgreSQL): %v", err)
	}

	const myCreate = "CREATE TABLE `backup_probe` (" +
		"`id` BIGINT NOT NULL, `flag` TINYINT(1) NOT NULL DEFAULT 0, " +
		"`amount` DECIMAL(18,6) NOT NULL DEFAULT 0, `ratio` DOUBLE NULL, " +
		"`payload` LONGBLOB NULL, `on_date` DATE NULL, `on_time` TIME NULL, " +
		"`on_datetime` DATETIME(3) NULL, `meta` LONGTEXT NULL, `meta_json` LONGTEXT NULL, " +
		"PRIMARY KEY (`id`)) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4"
	const pgCreate = `CREATE TABLE "backup_probe" (
		"id" BIGINT NOT NULL, "flag" BOOLEAN NOT NULL DEFAULT false,
		"amount" NUMERIC(18,6) NOT NULL DEFAULT 0, "ratio" DOUBLE PRECISION NULL,
		"payload" BYTEA NULL, "on_date" DATE NULL, "on_time" TIME NULL,
		"on_datetime" TIMESTAMP(3) WITHOUT TIME ZONE NULL, "meta" TEXT NULL,
		"meta_json" JSONB NULL, PRIMARY KEY ("id"))`
	const specialMeta = "O'Brien \\ 路径\nsecond line\tend"

	// 方向一：MySQL -> PostgreSQL
	resetMySQLTestDB(t, myDB)
	if err := myDB.Exec(myCreate).Error; err != nil {
		t.Fatalf("create MySQL probe: %v", err)
	}
	if err := myDB.Exec("INSERT INTO `backup_probe` (`id`,`flag`,`amount`,`ratio`,`payload`,`on_date`,`on_time`,`on_datetime`,`meta`,`meta_json`) VALUES (?,?,?,?,?,?,?,?,?,?)",
		int64(7), int64(1), "123456789.123456", 3.25, []byte{0, 1, 2, 255, 10, 13},
		"2026-12-23", "12:34:56.123", "2026-12-23 12:34:56.123", specialMeta, `{"a":"<&>","b":2}`).Error; err != nil {
		t.Fatalf("insert MySQL probe: %v", err)
	}
	resetPGTestSchema(t, pgDB)
	if err := pgDB.Exec(pgCreate).Error; err != nil {
		t.Fatalf("create PG probe: %v", err)
	}
	if err := pgDB.Exec(`INSERT INTO "backup_probe" ("id") VALUES (99)`).Error; err != nil {
		t.Fatalf("seed PG probe row: %v", err)
	}

	mySource := newBackupTestWebsite(0, myDB, mysqlCfg, t.TempDir(), t.TempDir(), t.TempDir())
	_, myZip := backupZipForTest(t, mySource)
	pgTargetRoot := t.TempDir() + string(filepath.Separator)
	pgTargetData := t.TempDir() + string(filepath.Separator)
	pgTarget := newBackupTestWebsite(0, pgDB, pgCfg, pgTargetRoot, pgTargetData, pgTargetRoot+"public/")
	copyFileForTest(t, myZip, filepath.Join(pgTargetData, "backup", "probe-mysql-to-pg.zip"))
	if err := (&BackupStatus{w: pgTarget}).RestoreData("probe-mysql-to-pg.zip"); err != nil {
		t.Fatalf("probe MySQL -> PostgreSQL restore: %v", err)
	}
	assertProbeRow(t, pgDB, dialect.Postgres)
	if n := tableRowCount(t, pgDB, "backup_probe"); n != 1 {
		t.Fatalf("PG probe row count = %d, want 1 (old row should be truncated)", n)
	}

	// 方向二：PostgreSQL -> MySQL
	_, pgZip := backupZipForTest(t, pgTarget)
	resetMySQLTestDB(t, myDB)
	if err := myDB.Exec(myCreate).Error; err != nil {
		t.Fatalf("recreate MySQL probe: %v", err)
	}
	if err := myDB.Exec("INSERT INTO `backup_probe` (`id`) VALUES (99)").Error; err != nil {
		t.Fatalf("seed MySQL probe row: %v", err)
	}
	myTargetRoot := t.TempDir() + string(filepath.Separator)
	myTargetData := t.TempDir() + string(filepath.Separator)
	myTarget := newBackupTestWebsite(0, myDB, mysqlCfg, myTargetRoot, myTargetData, myTargetRoot+"public/")
	copyFileForTest(t, pgZip, filepath.Join(myTargetData, "backup", "probe-pg-to-mysql.zip"))
	if err := (&BackupStatus{w: myTarget}).RestoreData("probe-pg-to-mysql.zip"); err != nil {
		t.Fatalf("probe PostgreSQL -> MySQL restore: %v", err)
	}
	assertProbeRow(t, myDB, dialect.MySQL)
	if n := tableRowCount(t, myDB, "backup_probe"); n != 1 {
		t.Fatalf("MySQL probe row count = %d, want 1 (old row should be truncated)", n)
	}
}
