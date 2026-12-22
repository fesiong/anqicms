package provider

import (
	"strings"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/schema"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// openSchemaOnlyDB builds a gorm.DB that can parse schemas but never connects.
func openSchemaOnlyDB(t *testing.T, d gorm.Dialector) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(d, &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func indexNames(db *gorm.DB, value interface{}) []string {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(value); err != nil {
		return nil
	}
	var names []string
	for _, idx := range stmt.Schema.ParseIndexes() {
		names = append(names, idx.Name)
	}
	return names
}

// The failure that motivated these guards: startup's standalone
// AutoMigrate(&model.VideoTask{}) emitted
//
//	ALTER TABLE "video_tasks" ALTER COLUMN "error_msg" TYPE varchar(1000) not null
//	USING "error_msg"::varchar(1000) not null
//
// (SQLSTATE 42601), because 752 model columns keep NOT NULL inside `type:`.
func TestPGDialectorDataTypeOfReturnsPureType(t *testing.T) {
	f := &schema.Field{DataType: schema.DataType("varchar(1000) not null")}
	if !translatedFieldCopy(f).NotNull {
		t.Fatal("inline NOT NULL must be moved to field.NotNull")
	}
	// Reverse control: the underlying postgres dialector really does return the
	// raw clause, so stripping below is doing actual work (not a vacuous test).
	raw := (postgres.Dialector{}).DataTypeOf(translatedFieldCopy(f))
	if !strings.Contains(strings.ToLower(raw), "not null") {
		t.Fatalf("reverse control failed: expected an inline clause, got %q", raw)
	}
	if got := (pgDialector{}).DataTypeOf(f); got != "varchar(1000)" {
		t.Fatalf("pgDialector.DataTypeOf must be a pure type, got %q", got)
	}
	for _, tc := range []struct{ in, want string }{
		{"bigint not null", "bigint"},
		{"varchar(64) not null default null", "varchar(64)"},
		{"bigint", "bigint"},
	} {
		if got := stripPostgresTypeClauses(tc.in); got != tc.want {
			t.Errorf("stripPostgresTypeClauses(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPGIndexNameIsTableQualifiedAndIdempotent(t *testing.T) {
	got := pgIndexName("video_tasks", "idx_created_time")
	if got != "idx_video_tasks_created_time" {
		t.Fatalf("unexpected qualified name %q", got)
	}
	if again := pgIndexName("video_tasks", got); again != got {
		t.Fatalf("qualification must be idempotent, got %q", again)
	}
	if len(got) > 63 {
		t.Fatalf("PG identifier too long: %q", got)
	}
}

// PostgreSQL index names are schema-scoped; gorm's
// CREATE INDEX IF NOT EXISTS silently skips the second table sharing a name.
// After normalization no two models may declare the same index name.
func TestNormalizePGIndexNamesMakesSchemaUnique(t *testing.T) {
	db := openSchemaOnlyDB(t, postgres.New(postgres.Config{
		DSN:                  "host=127.0.0.1 user=x dbname=x sslmode=disable",
		PreferSimpleProtocol: true,
	}))
	if dialect.Of(db).Kind() != dialect.Postgres {
		t.Fatal("test DB must be recognized as PostgreSQL")
	}
	// Reverse control: the catalog really contains cross-table duplicates.
	dupes := crossTableIndexDuplicates(db)
	if dupes == 0 {
		t.Fatal("reverse control failed: no cross-table index collisions in the model catalog")
	}

	renamed := normalizePGIndexNames(db, migrationModels())
	if renamed == 0 {
		t.Fatal("normalization rewrote no fields despite collisions")
	}
	if got := crossTableIndexDuplicates(db); got != 0 {
		t.Fatalf("%d cross-table index name collisions remain after normalization", got)
	}
	if !pgIndexCollision("idx_created_time") {
		t.Fatal("legacy index name must stay registered for the HasIndex fallback")
	}
	if got := normalizePGIndexNames(db, migrationModels()); got != 0 {
		t.Fatalf("second normalization must be a no-op, rewrote %d fields", got)
	}
	t.Logf("normalized %d fields from %d colliding index names", renamed, dupes)

	// MySQL must be completely untouched (R1).
	mdb := openSchemaOnlyDB(t, mysql.New(mysql.Config{
		DSN:                       "x:x@tcp(127.0.0.1:3306)/x",
		SkipInitializeWithVersion: true,
	}))
	if dialect.Of(mdb).Kind() != dialect.MySQL {
		t.Fatal("test DB must be recognized as MySQL")
	}
	mysqlBefore := append([]string(nil), indexNames(mdb, &model.VideoTask{})...)
	if n := normalizePGIndexNames(mdb, migrationModels()); n != 0 {
		t.Fatalf("MySQL normalization must be a no-op, rewrote %d fields", n)
	}
	if got := indexNames(mdb, &model.VideoTask{}); strings.Join(got, ",") != strings.Join(mysqlBefore, ",") {
		t.Fatal("MySQL schema must not be rewritten")
	}
}

func mustModelTable(db *gorm.DB, value interface{}) string {
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(value); err != nil {
		return ""
	}
	return stmt.Table
}

// crossTableIndexDuplicates counts index names declared by more than one table.
func crossTableIndexDuplicates(db *gorm.DB) int {
	usage := map[string]map[string]bool{}
	for _, m := range migrationModels() {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(m); err != nil {
			continue
		}
		for _, name := range indexNames(db, m) {
			if usage[name] == nil {
				usage[name] = map[string]bool{}
			}
			usage[name][stmt.Table] = true
		}
	}
	dupes := 0
	for _, tables := range usage {
		if len(tables) > 1 {
			dupes++
		}
	}
	return dupes
}

// The HasIndex fallback must resolve a legacy name to the qualified one for
// the PG migrator wrapper, and never fire on MySQL.
func TestPGMigratorHasIndexLegacyFallback(t *testing.T) {
	db := openSchemaOnlyDB(t, postgres.New(postgres.Config{
		DSN:                  "host=127.0.0.1 user=x dbname=x sslmode=disable",
		PreferSimpleProtocol: true,
	}))
	if n := normalizePGModelSchemas(db); n == 0 {
		t.Fatal("expected PG schema normalization to rewrite fields")
	}
	m := pgDialector{}.Migrator(db).(*pgMigrator)
	table := pgSchemaTable(db, &model.VideoTask{})
	if table != "video_tasks" {
		t.Fatalf("unexpected table %q", table)
	}
	if got := pgIndexName(table, "idx_created_time"); got != "idx_video_tasks_created_time" {
		t.Fatalf("unexpected qualified name %q", got)
	}
	found := false
	for _, name := range indexNames(db, &model.VideoTask{}) {
		if name == pgIndexName(table, "idx_created_time") {
			found = true
		}
	}
	if !found {
		t.Fatal("qualified index name missing from the normalized schema")
	}
	// pgMigrator.HasIndex consults the DB; with no live connection it must fail
	// closed rather than panic (both legacy and qualified lookups).
	if m.HasIndex(&model.VideoTask{}, "idx_created_time") {
		t.Fatal("HasIndex must not report true without a real database")
	}
}
