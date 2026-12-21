package provider

import (
	"fmt"
	"net"
	"net/url"
	"strconv"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/migrator"
	"gorm.io/gorm/schema"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
)

// pgDialector is the thin PostgreSQL dialector wrapper described in
// docs/postgresql-dual-engine-plan.md §3.4. Model `type:` tags are still
// MySQL-flavoured; translation happens only at the migration boundary so the
// MySQL path (and every model file) stays byte-for-byte unchanged.
type pgDialector struct {
	postgres.Dialector
}

var _ gorm.Dialector = pgDialector{}

// Name is inherited from postgres.Dialector, but declared explicitly so the
// dialect.Of(db) lookup can never be broken by an embedding change.
func (d pgDialector) Name() string { return "postgres" }

// manualArchiveIDTables are the two tables whose IDs are assigned by
// NextArchiveIdPlugin / ArchiveDraft.BeforeCreate instead of by the database.
// They must be created without identity or serial defaults (spec S4 / R-4).
var manualArchiveIDTables = []string{"archives", "archive_drafts"}

// translatedFieldCopy returns a copy of field safe for the PostgreSQL
// migrator: explicit MySQL type strings are translated, and auto-increment is
// suppressed for the manual-ID tables. Built-in GORM DataType values are left
// alone: rewriting schema.String/schema.Int into a custom type string would
// bypass GORM's size-based type selection.
func translatedFieldCopy(field *schema.Field) *schema.Field {
	if field == nil {
		return nil
	}
	cloned := *field
	switch field.DataType {
	case schema.Bool, schema.Int, schema.Uint, schema.Float, schema.String, schema.Time, schema.Bytes:
		// Native GORM types are already PostgreSQL-compatible.
	default:
		if string(field.DataType) != "" {
			cloned.DataType = schema.DataType(dialect.TranslateMySQLType(string(field.DataType)))
		}
	}
	// P0 finding: 8 model files declare `UseSelf bool` with a `tinyint(1)`
	// MySQL tag. GORM derives DEFAULT from the Go field type, so the stock
	// migrator emits `smallint ... DEFAULT false` (SQLSTATE 42804 in PG).
	// Keep the numeric column semantics (0/1) and normalise the default to a
	// smallint literal so DDL is valid on PostgreSQL. On MySQL this copy is
	// never used, so there is no regression risk (R1).
	// The field is a Go bool but carries a numeric MySQL tag, so GORM parses
	// DataType as the raw "tinyint(1)..." string (not schema.Bool). Detect the
	// bool default by its Go value regardless of the DataType representation.
	if field.HasDefaultValue {
		if b, ok := field.DefaultValueInterface.(bool); ok {
			if b {
				cloned.DefaultValueInterface = int64(1)
				cloned.DefaultValue = "1"
			} else {
				cloned.DefaultValueInterface = int64(0)
				cloned.DefaultValue = "0"
			}
		}
	}
	if isManualArchiveIDField(field) {
		cloned.AutoIncrement = false
	}
	return &cloned
}

func isManualArchiveIDField(field *schema.Field) bool {
	if field == nil || !field.PrimaryKey {
		return false
	}
	table := ""
	if field.Schema != nil {
		table = field.Schema.Table
	}
	if table == "" && field.OwnerSchema != nil {
		table = field.OwnerSchema.Table
	}
	for _, name := range manualArchiveIDTables {
		if table == name {
			return true
		}
	}
	return false
}

func (d pgDialector) DataTypeOf(f *schema.Field) string {
	return d.Dialector.DataTypeOf(translatedFieldCopy(f))
}

// Migrator keeps the PostgreSQL migrator's engine-specific behaviour
// (indexes, sequences, column types) but injects pgDialector into its Config.
// That matters because migrator.Migrator's internal AlterColumn /
// MigrateColumn paths call their own DataTypeOf/FullDataTypeOf rather than
// going through db.Migrator(); using the stock postgres.Dialector there would
// leak raw MySQL type strings back into generated DDL (risk R-1).
func (d pgDialector) Migrator(db *gorm.DB) gorm.Migrator {
	return &pgMigrator{
		Migrator: postgres.Migrator{
			Migrator: migrator.Migrator{
				Config: migrator.Config{
					DB:                          db,
					Dialector:                   d,
					CreateIndexAfterCreateTable: true,
				},
			},
		},
		dialector: d,
	}
}

// dataTypeMigrator is the subset of migrator.Migrator that produces column
// types. It is not part of gorm.Migrator, hence the interface assertion.
type dataTypeMigrator interface {
	DataTypeOf(*schema.Field) string
	FullDataTypeOf(*schema.Field) clause.Expr
}

// pgMigrator overrides the two type-producing entry points. The underlying
// migrator is still the PostgreSQL one, so all other DDL stays native.
type pgMigrator struct {
	gorm.Migrator
	dialector pgDialector
}

var _ gorm.Migrator = (*pgMigrator)(nil)

func (m pgMigrator) DataTypeOf(field *schema.Field) string {
	cloned := translatedFieldCopy(field)
	if tm, ok := m.Migrator.(dataTypeMigrator); ok {
		return tm.DataTypeOf(cloned)
	}
	return m.dialector.DataTypeOf(cloned)
}

func (m pgMigrator) FullDataTypeOf(field *schema.Field) clause.Expr {
	cloned := translatedFieldCopy(field)
	if tm, ok := m.Migrator.(dataTypeMigrator); ok {
		return tm.FullDataTypeOf(cloned)
	}
	// Defensive fallback; our own Migrator() always returns a dataTypeMigrator.
	return clause.Expr{SQL: m.dialector.DataTypeOf(cloned)}
}

// postgresDSN builds the URL-form DSN from §3.2. Credentials and the database
// name are URL-encoded; the query order is fixed so error messages and logs
// are stable. An empty database means "connect without selecting a database".
func postgresDSN(cfg *config.MysqlConfig, database string) string {
	port := cfg.Port
	if port <= 0 {
		port = cfg.DefaultPort()
	}
	sslMode := cfg.SSLMode
	if sslMode == "" {
		sslMode = "prefer"
	}
	userInfo := ""
	if cfg.User != "" || cfg.Password != "" {
		userInfo = url.UserPassword(cfg.User, cfg.Password).String() + "@"
	}
	// P0 finding: the plan's "TimeZone=Local" is a MySQL-ism. PostgreSQL
	// rejects "Local" with SQLSTATE 22023. anqicms stores instants as Unix
	// timestamps, so a fixed UTC session zone is correct and portable.
	return "postgres://" + userInfo + net.JoinHostPort(cfg.Host, strconv.Itoa(port)) +
		"/" + url.PathEscape(database) +
		"?sslmode=" + url.QueryEscape(sslMode) + "&connect_timeout=10&TimeZone=UTC"
}

// dropManualArchiveIDIdentity is the runnable S4/R-4 fallback: even if a
// database was created by an older build (or GORM emits identity via another
// path), strip identity/default from the two manual-ID primary keys after
// AutoMigrate. It is a strict no-op on MySQL.
func dropManualArchiveIDIdentity(db *gorm.DB) error {
	d := dialect.Of(db)
	if d.Kind() != dialect.Postgres {
		return nil
	}
	for _, table := range manualArchiveIDTables {
		alter := "ALTER TABLE " + d.QuoteIdent(table) + " ALTER COLUMN " + d.QuoteIdent("id")
		// PG 12+ supports DROP IDENTITY IF EXISTS. Older builds may have used
		// bigserial, so DROP DEFAULT is applied as well; both are idempotent.
		if err := db.Exec(alter + " DROP IDENTITY IF EXISTS").Error; err != nil {
			return fmt.Errorf("drop identity on %s.id: %w", table, err)
		}
		if err := db.Exec(alter + " DROP DEFAULT").Error; err != nil {
			return fmt.Errorf("drop default on %s.id: %w", table, err)
		}
	}
	return nil
}
