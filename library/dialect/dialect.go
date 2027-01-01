// Package dialect contains the low-level MySQL/PostgreSQL abstraction used by
// the dual-engine migration. It intentionally has no dependency on provider,
// model or controller packages so those packages can import it without cycles.
package dialect

import (
	"database/sql"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Kind identifies the SQL engine behind a *gorm.DB.
type Kind string

const (
	MySQL    Kind = "mysql"
	Postgres Kind = "postgres"
)

// TableColumn is the engine-neutral column metadata used by the logical backup
// format (cross-engine restore needs a dialect-independent description).
type TableColumn struct {
	Name          string
	DataType      string
	Nullable      bool
	PrimaryKey    bool
	AutoIncrement bool
	Length        int64
	Precision     int64
	Scale         int64
}

// PoolHints is the desired connection-pool configuration for an engine.
// Callers are responsible for applying the hints to *sql.DB.
type PoolHints struct {
	MaxOpen              int
	MaxIdle              int
	ConnMaxLifetime      time.Duration
	ConnMaxIdleTime      time.Duration
	ServerMaxConnections int // raw server value, informational
	// ServerReservedConnections is PostgreSQL superuser_reserved_connections
	// (0 when unknown / not applicable). The pool budget subtracts it.
	ServerReservedConnections int
}

// Dialect is the engine-specific surface used by the rest of the codebase.
// Identifier arguments (table/column/index) are always bare names; quoting is
// the responsibility of the implementation.
type Dialect interface {
	Kind() Kind
	QuoteIdent(name string) string

	// Metadata queries. Table/column/index names are passed as bound values.
	TableExists(db *gorm.DB, table string) (bool, error)
	ColumnExists(db *gorm.DB, table, column string) (bool, error)
	ColumnLength(db *gorm.DB, table, column string) (int64, error)
	ColumnDataType(db *gorm.DB, table, column string) (string, error)
	// ColumnCharset returns the MySQL character set of a column ("" on
	// PostgreSQL, which has no per-column charset switching).
	ColumnCharset(db *gorm.DB, table, column string) (string, error)
	IndexExists(db *gorm.DB, table, index string) (bool, error)
	IndexIsUnique(db *gorm.DB, table, index string) (bool, error)
	IndexColumns(db *gorm.DB, table, index string) ([]string, error)
	// IndexColumnPrefixes returns column -> prefix length for MySQL prefix
	// indexes (SUB_PART). PostgreSQL has no prefix indexes, so the map is empty.
	IndexColumnPrefixes(db *gorm.DB, table, index string) (map[string]int64, error)
	// TableColumns returns the current schema's column metadata for table in
	// ordinal order (used by the logical backup format).
	TableColumns(db *gorm.DB, table string) ([]TableColumn, error)
	// DatabaseBytes returns the approximate on-disk size of the current
	// database (MySQL) / schema (PostgreSQL) in bytes.
	DatabaseBytes(db *gorm.DB) (int64, error)

	TableOptions() string

	// SQL expression fragments. GroupConcat/IfNull take expressions that the
	// caller has already quoted; DateFromUnix takes a bare column name.
	GroupConcat(expr, sep string) string
	DateFromUnix(column, layout string) string
	IfNull(expr, fallback string) string
	// Like returns a complete predicate fragment with one bound parameter,
	// e.g. "name LIKE ?" / "name ILIKE ?".
	Like(expr string) string

	IsDuplicateKey(err error) bool
	IsNoDatabase(err error) bool
	IsDuplicateIndexName(err error) bool
	IsUnknownColumn(err error) bool

	QueryPoolSettings(sqlDB *sql.DB) (PoolHints, error)
	CreateDatabase(db *gorm.DB, name string) error
	DropDatabase(db *gorm.DB, name string) error
}

// Of resolves the dialect from db.Dialector.Name(). Unknown or nil dialectors
// fall back to MySQL: the legacy codebase is MySQL-only, so treating an
// unrecognised dialector as MySQL preserves the pre-dual-engine behaviour
// instead of silently changing SQL generation.
func Of(db *gorm.DB) Dialect {
	if db != nil && db.Config != nil && db.Dialector != nil {
		switch strings.ToLower(db.Dialector.Name()) {
		case "postgres", "postgresql", "pgx":
			return postgresDialect{}
		}
	}
	return mysqlDialect{}
}

// quoteIdent quotes a bare identifier using the engine's quote character.
func quoteIdent(kind Kind, name string) string {
	if kind == Postgres {
		return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
	}
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// escapeLiteral escapes a string used inside a single-quoted SQL literal.
// MySQL additionally treats backslashes as escapes; PostgreSQL does not.
func escapeLiteral(s string, quote byte) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == quote {
			b.WriteByte(quote)
			b.WriteByte(quote)
			continue
		}
		if quote == '\'' && c == '\\' {
			b.WriteString(`\\`)
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

func defaultPoolHints() PoolHints {
	return PoolHints{
		MaxOpen:         1000,
		MaxIdle:         500,
		ConnMaxLifetime: 5 * time.Minute,
		ConnMaxIdleTime: 30 * time.Second,
	}
}

// countRows runs a query that must return a single "c" column.
func countRows(db *gorm.DB, query string, args ...interface{}) (int64, error) {
	var out struct {
		C int64
	}
	if err := db.Raw(query, args...).Scan(&out).Error; err != nil {
		return 0, err
	}
	return out.C, nil
}

func existsRows(db *gorm.DB, query string, args ...interface{}) (bool, error) {
	n, err := countRows(db, query, args...)
	return n > 0, err
}

// queryString returns the "v" column of a single-row query. A missing row is
// reported as sql.ErrNoRows so callers can distinguish it from an empty value.
func queryString(db *gorm.DB, query string, args ...interface{}) (string, error) {
	var out struct {
		V sql.NullString
	}
	if err := db.Raw(query, args...).Scan(&out).Error; err != nil {
		return "", err
	}
	if !out.V.Valid {
		return "", sql.ErrNoRows
	}
	return out.V.String, nil
}

// SyncSerialSequences advances every owned serial/identity sequence in the
// current schema to MAX(column)+1. PostgreSQL sequences do not move when a
// restore inserts explicit IDs, so any later auto-generated ID would collide
// with restored rows. MySQL updates AUTO_INCREMENT implicitly, making this a
// no-op there.
func SyncSerialSequences(db *gorm.DB) error {
	if db == nil {
		return nil
	}
	if Of(db).Kind() != Postgres {
		return nil
	}
	return postgresSyncSerialSequences(db, nil)
}

// SyncSerialSequencesForTables is SyncSerialSequences restricted to the given
// tables. It exists for seed code paths that write explicit IDs into a few
// tables on every normal startup (websites/modules/nav_types/...): syncing all
// 130+ sequences each time is unnecessary when only those tables can lag.
// Unknown tables are ignored; tables without an owned sequence are skipped.
func SyncSerialSequencesForTables(db *gorm.DB, tables ...string) error {
	if db == nil {
		return nil
	}
	if Of(db).Kind() != Postgres {
		return nil
	}
	if len(tables) == 0 {
		return postgresSyncSerialSequences(db, nil)
	}
	return postgresSyncSerialSequences(db, tables)
}

// UpsertAll performs an INSERT ... ON CONFLICT DO UPDATE SET all columns.
// conflictColumns must be explicit for PostgreSQL (it cannot infer an
// arbitrary conflict target when UpdateAll is used).
func UpsertAll(db *gorm.DB, value interface{}, conflictColumns ...string) *gorm.DB {
	columns := make([]clause.Column, 0, len(conflictColumns))
	for _, name := range conflictColumns {
		columns = append(columns, clause.Column{Name: name})
	}
	return db.Clauses(clause.OnConflict{Columns: columns, UpdateAll: true}).Create(value)
}

// AddColumnIfMissing adds a column using a caller-supplied (already translated)
// column definition, e.g. "bigint NOT NULL DEFAULT 0".
func AddColumnIfMissing(db *gorm.DB, table, column, colDef string) error {
	d := Of(db)
	exists, err := d.ColumnExists(db, table, column)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	return db.Exec("ALTER TABLE " + d.QuoteIdent(table) + " ADD COLUMN " + d.QuoteIdent(column) + " " + colDef).Error
}

// CreateTableIfMissing executes createSQL only when the table is absent.
func CreateTableIfMissing(db *gorm.DB, table, createSQL string) error {
	exists, err := Of(db).TableExists(db, table)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	return db.Exec(createSQL).Error
}

// EnsureIndex creates an index using caller-supplied DDL when it is absent.
// The DDL must use the correct dialect quoting (the helper does not rewrite it).
func EnsureIndex(db *gorm.DB, table, index, ddl string) error {
	exists, err := Of(db).IndexExists(db, table, index)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	return db.Exec(ddl).Error
}

// DropIndex drops an index. MySQL requires "ON table", PostgreSQL does not.
func DropIndex(db *gorm.DB, table, index string) error {
	d := Of(db)
	if d.Kind() == Postgres {
		return db.Exec("DROP INDEX IF EXISTS " + d.QuoteIdent(index)).Error
	}
	return db.Exec("DROP INDEX " + d.QuoteIdent(index) + " ON " + d.QuoteIdent(table)).Error
}
