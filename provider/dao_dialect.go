package provider

import (
	"fmt"
	"net"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"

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
	// P5 finding: 752 columns write NOT NULL inside the `type:` tag
	// (`type:varchar(1000) not null`). PostgreSQL's ALTER COLUMN ... TYPE
	// <type> USING <col>::<type> requires a pure type there; carrying the
	// clause into the type string produced SQLSTATE 42601 near "not" during
	// startup's standalone AutoMigrate(&model.VideoTask{}) repair path.
	// Move the constraint to field.NotNull (FullDataTypeOf re-adds it) and let
	// stripPostgresTypeClauses return a bare type. MySQL is untouched.
	if pgInlineNotNullRE.MatchString(string(field.DataType)) {
		cloned.NotNull = true
	}
	// P0/P2 finding: 14 fields in 8 model files are Go `bool` with a MySQL
	// `tinyint(1)` tag. GORM derives DEFAULT and binds parameters from the Go
	// type, so translating the column to `smallint` breaks both DDL
	// (`smallint ... DEFAULT false`, SQLSTATE 42804) and DML (pgx sends bool as
	// "t", SQLSTATE 22P02). Map Go bool fields to native PostgreSQL boolean;
	// other tinyint/unsigned fields stay numeric (smallint / bigint).
	if field.FieldType != nil && field.FieldType.Kind() == reflect.Bool {
		cloned.DataType = schema.Bool
	} else {
		switch field.DataType {
		case schema.Bool, schema.Int, schema.Uint, schema.Float, schema.String, schema.Time, schema.Bytes:
			// Native GORM types are already PostgreSQL-compatible.
		default:
			if string(field.DataType) != "" {
				cloned.DataType = schema.DataType(dialect.TranslateMySQLType(string(field.DataType)))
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
	return stripPostgresTypeClauses(d.Dialector.DataTypeOf(translatedFieldCopy(f)))
}

// pgInlineNotNullRE matches a NOT NULL clause embedded in a `type:` tag.
var pgInlineNotNullRE = regexp.MustCompile(`(?i)\bnot\s+null\b`)

// pgDefaultNullRe matches a trailing MySQL "default null" clause that survived
// type translation. PostgreSQL nullable columns default to NULL anyway, and
// leaving the clause in the type string breaks the migrator's
// `ALTER COLUMN ... TYPE <type>` on re-runs (SQLSTATE 42601 near "default").
var pgDefaultNullRe = regexp.MustCompile(`(?i)\s+default\s+null\s*$`)

// pgTrailingNullClauseRe strips the remaining inline column constraints that
// must not appear in a PostgreSQL type/cast expression. Iterating handles
// combined tails such as "varchar(64) not null default null".
var pgTrailingNullClauseRE = regexp.MustCompile(`(?i)\s+(?:not\s+null|null|default\s+null)\s*$`)

// stripPostgresTypeClauses returns a pure PostgreSQL type usable in both
// `ALTER COLUMN ... TYPE ?` and the `USING col::?` cast emitted by the gorm
// postgres migrator. Constraints are expressed by FullDataTypeOf instead.
func stripPostgresTypeClauses(typeStr string) string {
	s := pgDefaultNullRe.ReplaceAllString(typeStr, "")
	for {
		next := pgTrailingNullClauseRE.ReplaceAllString(s, "")
		if next == s {
			return strings.TrimSpace(s)
		}
		s = next
	}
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

// pgCollidingIndexNames holds model index names that are used by more than one
// table. MySQL scopes index names per table, PostgreSQL scopes them per schema:
// gorm's `CREATE INDEX IF NOT EXISTS ? ON ?` therefore silently skips the
// second and later tables (R-10: missing indexes, and a startup repair loop).
// Filled by normalizePGIndexNames before any AutoMigrate.
var (
	pgIndexNamesMu        sync.RWMutex
	pgCollidingIndexNames = map[string]bool{}
)

func pgIndexCollision(name string) bool {
	pgIndexNamesMu.RLock()
	defer pgIndexNamesMu.RUnlock()
	return pgCollidingIndexNames[name]
}

// pgIndexName qualifies a colliding index name with its table so that index
// names are unique within the PostgreSQL schema. Already-qualified names pass
// through, so the rewrite is idempotent across repeated calls.
func pgIndexName(table, name string) string {
	prefix := "idx_" + table + "_"
	if strings.HasPrefix(name, prefix) {
		return name
	}
	return prefix + strings.TrimPrefix(name, "idx_")
}

// pgSchemaTable resolves the table for a value without touching the database.
func pgSchemaTable(db *gorm.DB, value interface{}) string {
	if db == nil {
		return ""
	}
	stmt := &gorm.Statement{DB: db}
	if err := stmt.Parse(value); err != nil {
		return ""
	}
	return stmt.Table
}

// HasIndex keeps the legacy (MySQL-flavoured) name usable by callers that ask
// for e.g. HasIndex(&model.VideoTask{}, "idx_created_time") after the PG-only
// schema rewrite gave that index a table-qualified name.
func (m pgMigrator) HasIndex(value interface{}, name string) bool {
	if m.Migrator.HasIndex(value, name) {
		return true
	}
	if !pgIndexCollision(name) {
		return false
	}
	pm, ok := m.Migrator.(postgres.Migrator)
	if !ok {
		return false
	}
	table := pgSchemaTable(pm.Migrator.Config.DB, value)
	if table == "" {
		return false
	}
	return m.Migrator.HasIndex(value, pgIndexName(table, name))
}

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

// normalizePGModelSchemas applies the PostgreSQL-only schema-cache rewrites.
// It must run before any AutoMigrate on a PG connection (including the
// standalone ensureVideoTaskTable repair path, which executes in a fresh
// process where AutoMigrateDB has not populated the cache).
// Returns the number of index names rewritten (for logging / tests).
func normalizePGModelSchemas(db *gorm.DB) int {
	if db == nil || dialect.Of(db).Kind() != dialect.Postgres {
		return 0
	}
	models := migrationModels()
	// Nullability normalization is shared with MySQL (it only edits the schema
	// cache); index qualification is PG-only.
	normalizeModelFieldNullability(db, models)
	return normalizePGIndexNames(db, models)
}

// normalizePGIndexNames rewrites duplicated index names in the cached gorm
// schema to table-qualified names. PostgreSQL index names are schema-scoped;
// keeping MySQL's per-table names makes `CREATE INDEX IF NOT EXISTS` a no-op
// for every table after the first one sharing the name.
//
// The rewrite hits field.Tag (what schema.ParseIndexes actually reads) and
// TagSettings (what the rest of gorm reads), so HasIndex/CreateIndex/LookIndex
// all agree on the qualified name. Strictly no-op on MySQL.
func normalizePGIndexNames(db *gorm.DB, models []interface{}) int {
	if db == nil || dialect.Of(db).Kind() != dialect.Postgres {
		return 0
	}
	schemas := make([]*schema.Schema, 0, len(models))
	usage := make(map[string]map[string]bool)
	for _, value := range models {
		stmt := &gorm.Statement{DB: db}
		if err := stmt.Parse(value); err != nil || stmt.Schema == nil {
			continue
		}
		schemas = append(schemas, stmt.Schema)
		for _, idx := range stmt.Schema.ParseIndexes() {
			if idx.Name == "" {
				continue
			}
			if usage[idx.Name] == nil {
				usage[idx.Name] = map[string]bool{}
			}
			usage[idx.Name][stmt.Schema.Table] = true
		}
	}
	colliding := make(map[string]bool)
	for name, tables := range usage {
		if len(tables) > 1 {
			colliding[name] = true
		}
	}
	// Union, never replace: after the first rewrite the schemas carry qualified
	// names, so a second call would compute an empty collision set and disable
	// the HasIndex legacy-name fallback.
	pgIndexNamesMu.Lock()
	for name := range colliding {
		pgCollidingIndexNames[name] = true
	}
	pgIndexNamesMu.Unlock()
	if len(colliding) == 0 {
		return 0
	}
	renamed := 0
	for _, s := range schemas {
		for _, f := range s.Fields {
			tag := string(f.Tag)
			rewritten, ok := rewritePGIndexTag(tag, s.Table, colliding)
			if !ok {
				continue
			}
			f.Tag = reflect.StructTag(rewritten)
			f.TagSettings = schema.ParseTagSetting(gormTagBody(rewritten), ";")
			renamed++
		}
	}
	return renamed
}

func gormTagBody(tag string) string {
	const marker = `gorm:"`
	i := strings.Index(tag, marker)
	if i < 0 {
		return ""
	}
	start := i + len(marker)
	end := strings.IndexByte(tag[start:], '"')
	if end < 0 {
		return ""
	}
	return tag[start : start+end]
}

// rewritePGIndexTag replaces the name part of `index:<name>,...` /
// `uniqueIndex:<name>,...` entries for names in colliding. It only touches
// the gorm tag body, never other struct tags.
func rewritePGIndexTag(tag, table string, colliding map[string]bool) (string, bool) {
	const marker = `gorm:"`
	i := strings.Index(tag, marker)
	if i < 0 {
		return tag, false
	}
	start := i + len(marker)
	end := strings.IndexByte(tag[start:], '"')
	if end < 0 {
		return tag, false
	}
	end += start
	parts := strings.Split(tag[start:end], ";")
	changed := false
	for j, part := range parts {
		lower := strings.ToLower(part)
		keyLen := 0
		switch {
		case strings.HasPrefix(lower, "index:"):
			keyLen = len("index:")
		case strings.HasPrefix(lower, "uniqueindex:"):
			keyLen = len("uniqueindex:")
		default:
			continue
		}
		value := part[keyLen:]
		name := value
		rest := ""
		if comma := strings.IndexByte(value, ','); comma >= 0 {
			name = value[:comma]
			rest = value[comma:]
		}
		if !colliding[name] {
			continue
		}
		parts[j] = part[:keyLen] + pgIndexName(table, name) + rest
		changed = true
	}
	if !changed {
		return tag, false
	}
	return tag[:start] + strings.Join(parts, ";") + tag[end:], true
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
