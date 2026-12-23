package provider

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// TestPGBackupRestoreRoundTrip verifies the P4 backup/restore milestone on a
// real PostgreSQL: BackupData writes the engine-neutral v2 format
// (manifest.json + NDJSON data files), tables can be dropped and Truncate
// resets sequences, and RestoreData rebuilds schema, rows,
// booleans/numbers/text with quotes/backslashes/newlines and serial sequences.
//
// Skipped unless ANQICMS_PG_TEST_HOST is set (see pg_p0_smoke_test.go). The
// test resets the public schema of the configured database, so point it at a
// throwaway PostgreSQL database.
func TestPGBackupRestoreRoundTrip(t *testing.T) {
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

	tag1 := &model.Tag{Title: "P4 Backup Tag", UrlToken: "p4-backup-tag"}
	if err := db.Create(tag1).Error; err != nil {
		t.Fatalf("create tag1: %v", err)
	}
	tag2 := &model.Tag{Title: "P4 Backup Tag 2", UrlToken: "p4-backup-tag-2"}
	if err := db.Create(tag2).Error; err != nil {
		t.Fatalf("create tag2: %v", err)
	}
	const specialValue = "O'Brien \\ 路径\nsecond line\tend"
	if err := db.Create(&model.Setting{Key: "p4_backup_setting", Value: specialValue}).Error; err != nil {
		t.Fatalf("create setting: %v", err)
	}
	user := &model.User{
		UserName:      "p4_backup_user",
		Email:         "p4_backup@example.com",
		EmailVerified: true,
		PhoneVerified: true,
		Balance:       987654,
		Status:        1,
	}
	if err := db.Create(user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	tmp := t.TempDir()
	sep := string(filepath.Separator)
	w := &Website{
		DB:         db,
		Mysql:      cfg,
		RootPath:   tmp + sep,
		DataPath:   tmp + sep + "data" + sep,
		PublicPath: tmp + sep + "public" + sep,
	}

	bs := &BackupStatus{w: w}
	if err := bs.BackupData(); err != nil {
		t.Fatalf("BackupData: %v", err)
	}
	entries, err := os.ReadDir(w.DataPath + "backup")
	if err != nil {
		t.Fatalf("read backup dir: %v", err)
	}
	zipName := ""
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".zip") {
			zipName = e.Name()
		}
	}
	if zipName == "" {
		t.Fatal("BackupData did not produce a .zip file")
	}
	zipPath := filepath.Join(w.DataPath, "backup", zipName)
	manifest := readBackupManifest(t, zipPath)
	if manifest.Format != backupFormatV2 || manifest.Version != backupFormatVersion {
		t.Fatalf("manifest format = %q/%d, want %s/%d", manifest.Format, manifest.Version, backupFormatV2, backupFormatVersion)
	}
	if manifest.Engine != string(dialect.Postgres) {
		t.Fatalf("manifest engine = %q, want %q", manifest.Engine, dialect.Postgres)
	}
	backupTableNames := make(map[string]bool, len(manifest.Tables))
	for _, table := range manifest.Tables {
		backupTableNames[table.Name] = true
		if !backupDataFileRE.MatchString(table.File) {
			t.Errorf("table %s has invalid data file %q", table.Name, table.File)
		}
	}
	for _, want := range []string{"tags", "settings", "archives"} {
		if !backupTableNames[want] {
			t.Errorf("manifest missing table %q", want)
		}
	}
	zr := mustOpenZip(t, zipPath)
	defer zr.Close()
	if entry := findZipEntry(zr.File, "database.sql"); entry != nil {
		t.Error("v2 backup must not contain legacy database.sql")
	}
	allData := readBackupEntry(t, zipPath, "manifest.json")
	if !strings.Contains(allData, backupFormatV2) {
		t.Error("manifest.json missing format marker")
	}

	// Truncate must reset the serial sequence (MySQL TRUNCATE semantics).
	if err := (&BackupStatus{w: w}).dumper().Truncate("tags"); err != nil {
		t.Fatalf("Truncate(tags): %v", err)
	}
	var tagCount int64
	db.Model(&model.Tag{}).Count(&tagCount)
	if tagCount != 0 {
		t.Fatalf("tags count after Truncate = %d, want 0", tagCount)
	}

	// Drop the tables we populated so the restore must rebuild them from DDL.
	if err := db.Exec(`DROP TABLE IF EXISTS "tags", "users", "settings" CASCADE`).Error; err != nil {
		t.Fatalf("drop tables: %v", err)
	}

	bs2 := &BackupStatus{w: w}
	if err := bs2.RestoreData(zipName); err != nil {
		t.Fatalf("RestoreData: %v", err)
	}

	var gotSetting model.Setting
	if err := db.Where("key = ?", "p4_backup_setting").First(&gotSetting).Error; err != nil {
		t.Fatalf("read restored setting: %v", err)
	}
	if gotSetting.Value != specialValue {
		t.Fatalf("restored setting = %q, want %q", gotSetting.Value, specialValue)
	}

	var gotTag1, gotTag2 model.Tag
	if err := db.First(&gotTag1, tag1.Id).Error; err != nil {
		t.Fatalf("read restored tag1: %v", err)
	}
	if gotTag1.Title != tag1.Title || gotTag1.UrlToken != tag1.UrlToken {
		t.Fatalf("restored tag1 = %+v", gotTag1)
	}
	if err := db.First(&gotTag2, tag2.Id).Error; err != nil {
		t.Fatalf("read restored tag2: %v", err)
	}
	if gotTag2.Title != tag2.Title {
		t.Fatalf("restored tag2 = %+v", gotTag2)
	}

	var gotUser model.User
	if err := db.First(&gotUser, user.Id).Error; err != nil {
		t.Fatalf("read restored user: %v", err)
	}
	if !gotUser.EmailVerified || !gotUser.PhoneVerified || gotUser.Balance != 987654 {
		t.Fatalf("restored user flags/balance = %+v", gotUser)
	}

	// Serial sequence must be advanced past the restored explicit IDs.
	nextTag := &model.Tag{Title: "after restore", UrlToken: "after-restore"}
	if err := db.Create(nextTag).Error; err != nil {
		t.Fatalf("create tag after restore: %v", err)
	}
	if nextTag.Id <= tag2.Id {
		t.Fatalf("serial not advanced: new tag id=%d, restored max id=%d", nextTag.Id, tag2.Id)
	}

	// Manual-ID table (S4): archives.id must stay a plain bigint without
	// identity/default, and its DDL must not invent a serial.
	var dataType string
	var identity, columnDefault sql.NullString
	row := db.Raw(`SELECT data_type, identity_generation, column_default FROM information_schema.columns WHERE table_schema = current_schema() AND table_name='archives' AND column_name='id'`).Row()
	if err := row.Scan(&dataType, &identity, &columnDefault); err != nil {
		t.Fatalf("query archives.id: %v", err)
	}
	if dataType != "bigint" || identity.Valid || columnDefault.Valid {
		t.Fatalf("archives.id after restore = type %s identity %+v default %+v, want bigint / null / null", dataType, identity, columnDefault)
	}
	var schema strings.Builder
	if err := (&BackupStatus{w: w}).dumper().DumpSchema("archives", &schema); err != nil {
		t.Fatalf("DumpSchema(archives): %v", err)
	}
	if !strings.Contains(schema.String(), `"id" bigint`) || strings.Contains(schema.String(), `"id" bigserial`) {
		t.Errorf("archives DDL should keep plain bigint id, got:\n%s", firstLines(schema.String(), 6))
	}
}

func mustOpenZip(t *testing.T, zipPath string) *zip.ReadCloser {
	t.Helper()
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open backup zip: %v", err)
	}
	return zr
}

func readBackupManifest(t *testing.T, zipPath string) backupV2Manifest {
	t.Helper()
	raw := readBackupEntry(t, zipPath, backupManifestEntry)
	var m backupV2Manifest
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("parse manifest.json: %v", err)
	}
	return m
}

func readBackupEntry(t *testing.T, zipPath, name string) string {
	t.Helper()
	zr := mustOpenZip(t, zipPath)
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		defer rc.Close()
		data, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		return string(data)
	}
	t.Fatalf("%s not found in backup zip", name)
	return ""
}

func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

// TestPGPoolBudgetApplied verifies that initPostgresDB really applies the
// per-instance budget (max_connections=100, reserved=3 -> clamp 50) and that
// server.pg_max_open_conns overrides it.
func TestPGPoolBudgetApplied(t *testing.T) {
	cfg := pgSmokeConfigFromEnv(t)
	old := config.Server.Server.PGMaxOpenConns
	defer func() { config.Server.Server.PGMaxOpenConns = old }()

	config.Server.Server.PGMaxOpenConns = 0
	db, err := InitDB(cfg)
	if err != nil {
		t.Fatalf("InitDB(PG): %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	if got := sqlDB.Stats().MaxOpenConnections; got != 50 {
		t.Fatalf("default PG maxOpen = %d, want 50 (100-3 budget clamped)", got)
	}

	config.Server.Server.PGMaxOpenConns = 7
	db2, err := InitDB(cfg)
	if err != nil {
		t.Fatalf("InitDB(PG) with override: %v", err)
	}
	sqlDB2, err := db2.DB()
	if err != nil {
		t.Fatalf("db2.DB(): %v", err)
	}
	if got := sqlDB2.Stats().MaxOpenConnections; got != 7 {
		t.Fatalf("override PG maxOpen = %d, want 7", got)
	}
}

func TestInitDBRejectsUnknownDriver(t *testing.T) {
	if _, err := InitDB(&config.MysqlConfig{Driver: "oracle"}); err == nil {
		t.Fatal("InitDB must reject unknown drivers instead of falling back to MySQL")
	}
}
