package provider

import (
	"os"
	"strconv"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// pgSmokeConfigFromEnv builds a PG connection from ANQICMS_PG_TEST_* vars.
// The test is skipped unless ANQICMS_PG_TEST_DSN_HOST is set, so it is safe in
// the default MySQL-only test runs.
func pgSmokeConfigFromEnv(t *testing.T) *config.MysqlConfig {
	t.Helper()
	host := os.Getenv("ANQICMS_PG_TEST_HOST")
	if host == "" {
		t.Skip("ANQICMS_PG_TEST_HOST not set; skipping PostgreSQL integration smoke")
	}
	port, _ := strconv.Atoi(os.Getenv("ANQICMS_PG_TEST_PORT"))
	if port == 0 {
		port = 5432
	}
	db := os.Getenv("ANQICMS_PG_TEST_DATABASE")
	if db == "" {
		db = "anqicms_smoke"
	}
	return &config.MysqlConfig{
		Driver: "postgres", SSLMode: "disable",
		Host: host, Port: port, Database: db,
		User: os.Getenv("ANQICMS_PG_TEST_USER"), Password: os.Getenv("ANQICMS_PG_TEST_PASSWORD"),
	}
}

// TestPGP0Smoke validates the P0 exit criteria against a real PostgreSQL:
// wrapped dialector builds tables from MySQL-flavoured model tags, manual-ID
// primary keys have no identity, and basic CRUD works.
// AutoMigrateDB's ensure* backfills are P2 work and still MySQL-only, so this
// test deliberately exercises only the P0 surface (AutoMigrate + CRUD).
// Run with:
//
//	ANQICMS_PG_TEST_HOST=127.0.0.1 ANQICMS_PG_TEST_PORT=55432 \
//	ANQICMS_PG_TEST_USER=verify ANQICMS_PG_TEST_PASSWORD=verify123 \
//	go test ./provider/ -run TestPGP0Smoke -v
func TestPGP0Smoke(t *testing.T) {
	cfg := pgSmokeConfigFromEnv(t)
	db, err := InitDB(cfg)
	if err != nil {
		t.Fatalf("InitDB(PG) failed: %v", err)
	}
	if d := dialect.Of(db).Kind(); d != dialect.Postgres {
		t.Fatalf("dialect=%s want postgres", d)
	}
	models := []interface{}{
		&model.Admin{}, &model.Setting{}, &model.Archive{}, &model.ArchiveDraft{},
		&model.ArchiveProduct{}, &model.Order{}, &model.User{}, &model.AiArticlePlan{},
	}
	if err := db.Set("gorm:table_options", dialect.Of(db).TableOptions()).AutoMigrate(models...); err != nil {
		t.Fatalf("AutoMigrate(PG) failed: %v", err)
	}
	if err := dropManualArchiveIDIdentity(db); err != nil {
		t.Fatalf("dropManualArchiveIDIdentity(PG) failed: %v", err)
	}
	for _, tbl := range models {
		if !db.Migrator().HasTable(tbl) {
			t.Fatalf("table missing: %T", tbl)
		}
	}
	var dataType, identity string
	row := db.Raw(`SELECT data_type, COALESCE(identity_generation,'') FROM information_schema.columns WHERE table_name='archives' AND column_name='id'`).Row()
	if err := row.Scan(&dataType, &identity); err != nil {
		t.Fatalf("query archives.id meta: %v", err)
	}
	t.Logf("archives.id data_type=%s identity_generation=%q", dataType, identity)
	if identity != "" {
		t.Fatalf("archives.id should have no identity, got %q", identity)
	}
	a := &model.Admin{UserName: "pgsmoke", Password: "x"}
	if err := db.Create(a).Error; err != nil {
		t.Fatalf("create admin failed: %v", err)
	}
	if a.Id == 0 {
		t.Fatal("admin id not assigned")
	}
	var got model.Admin
	if err := db.Where("user_name = ?", "pgsmoke").First(&got).Error; err != nil {
		t.Fatalf("read admin failed: %v", err)
	}
	t.Logf("PG CRUD ok, admin id=%d", got.Id)
}
