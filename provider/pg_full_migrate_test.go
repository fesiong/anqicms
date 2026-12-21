package provider

import (
	"testing"

	"kandaoni.com/anqicms/model"
)

// TestPGFullMigrate verifies the P2 milestone against a real PostgreSQL:
// the full AutoMigrateDB models list creates every table through the wrapped
// dialector, InitModelData completes, the module fields JSON round-trips, the
// manual archive id has no identity, and a second AutoMigrateDB is a clean
// idempotent re-run. The database should be empty on first run.
//
// Skipped unless ANQICMS_PG_TEST_HOST is set (see pg_p0_smoke_test.go):
//
//	ANQICMS_PG_TEST_HOST=127.0.0.1 ANQICMS_PG_TEST_PORT=55434 \
//	ANQICMS_PG_TEST_USER=verify ANQICMS_PG_TEST_PASSWORD=verify123 \
//	ANQICMS_PG_TEST_DATABASE=anqicms_full \
//	  go test ./provider/ -run TestPGFullMigrate -v
func TestPGFullMigrate(t *testing.T) {
	cfg := pgSmokeConfigFromEnv(t)
	db, err := InitDB(cfg)
	if err != nil {
		t.Fatalf("InitDB(PG): %v", err)
	}
	if err := AutoMigrateDB(db, true); err != nil {
		t.Fatalf("AutoMigrateDB(PG): %v", err)
	}
	w := &Website{DB: db, Mysql: cfg}
	w.InitSetting()
	w.InitModelData()

	// modules.fields is a driver.Valuer JSON column: it must round-trip.
	var mod model.Module
	if err := db.Where("table_name = ?", "article").First(&mod).Error; err != nil {
		t.Fatalf("read default module: %v", err)
	}
	if len(mod.Fields) == 0 {
		t.Fatal("modules.fields did not round-trip as JSON")
	}
	// archives.id must stay a plain bigint (S4: explicit IDs, no identity).
	var dataType, identity string
	row := db.Raw(`SELECT data_type, COALESCE(identity_generation,'') FROM information_schema.columns WHERE table_name='archives' AND column_name='id'`).Row()
	if err := row.Scan(&dataType, &identity); err != nil {
		t.Fatalf("query archives.id: %v", err)
	}
	if dataType != "bigint" || identity != "" {
		t.Fatalf("archives.id = %s / %q, want bigint / no identity", dataType, identity)
	}
	// Go bool + tinyint(1) fields map to native boolean (DML bool binding).
	if got, err := db.Migrator().ColumnTypes(&model.User{}); err == nil {
		for _, c := range got {
			if c.Name() == "phone_verified" && c.DatabaseTypeName() != "bool" && c.DatabaseTypeName() != "boolean" {
				t.Fatalf("users.phone_verified type = %s, want boolean", c.DatabaseTypeName())
			}
		}
	}
	// Idempotent re-run: no drift, no ALTER errors.
	if err := AutoMigrateDB(db, true); err != nil {
		t.Fatalf("second AutoMigrateDB(PG) not idempotent: %v", err)
	}
}
