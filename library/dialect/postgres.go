package dialect

import (
	"database/sql"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

type postgresDialect struct{}

func (postgresDialect) Kind() Kind { return Postgres }

func (d postgresDialect) QuoteIdent(name string) string { return quoteIdent(Postgres, name) }

// pgIndexBaseFrom is shared by the three index metadata queries. Table and
// index names are always bound parameters; only the SQL skeleton is static.
const pgIndexBaseFrom = `FROM pg_catalog.pg_index ix
JOIN pg_catalog.pg_class ic ON ic.oid = ix.indexrelid
JOIN pg_catalog.pg_namespace ns ON ns.oid = ic.relnamespace
WHERE ix.indrelid = pg_catalog.to_regclass(pg_catalog.format('%I.%I', current_schema(), ?::text))
  AND ns.nspname = current_schema()
  AND ic.relname = ?::text`

func (postgresDialect) TableExists(db *gorm.DB, table string) (bool, error) {
	return existsRows(db,
		"SELECT CASE WHEN pg_catalog.to_regclass(pg_catalog.format('%I.%I', current_schema(), ?::text)) IS NOT NULL THEN 1 ELSE 0 END AS c",
		table)
}

func (postgresDialect) ColumnExists(db *gorm.DB, table, column string) (bool, error) {
	return existsRows(db,
		"SELECT COUNT(*) AS c FROM information_schema.columns "+
			"WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?",
		table, column)
}

func (postgresDialect) ColumnLength(db *gorm.DB, table, column string) (int64, error) {
	var out struct {
		V sql.NullInt64
	}
	err := db.Raw(
		"SELECT COALESCE(character_maximum_length, 0) AS v FROM information_schema.columns "+
			"WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?",
		table, column).Scan(&out).Error
	if err != nil {
		return 0, err
	}
	if !out.V.Valid {
		return 0, nil
	}
	return out.V.Int64, nil
}

func (postgresDialect) ColumnDataType(db *gorm.DB, table, column string) (string, error) {
	return queryString(db,
		"SELECT data_type AS v FROM information_schema.columns "+
			"WHERE table_schema = current_schema() AND table_name = ? AND column_name = ?",
		table, column)
}

func (postgresDialect) IndexExists(db *gorm.DB, table, index string) (bool, error) {
	return existsRows(db, "SELECT COUNT(*) AS c "+pgIndexBaseFrom, table, index)
}

func (postgresDialect) IndexIsUnique(db *gorm.DB, table, index string) (bool, error) {
	var out struct {
		V sql.NullInt64
	}
	err := db.Raw("SELECT CASE WHEN ix.indisunique THEN 1 ELSE 0 END AS v "+pgIndexBaseFrom+" LIMIT 1",
		table, index).Scan(&out).Error
	if err != nil {
		return false, err
	}
	if !out.V.Valid {
		return false, nil
	}
	return out.V.Int64 == 1, nil
}

func (postgresDialect) IndexColumns(db *gorm.DB, table, index string) ([]string, error) {
	// unnest WITH ORDINALITY preserves the key order in pg_index.indkey
	// (including DESC/NULLS FIRST options represented by negative attnums).
	query := `SELECT a.attname AS column_name ` +
		`FROM pg_catalog.pg_index ix
JOIN pg_catalog.pg_class ic ON ic.oid = ix.indexrelid
JOIN pg_catalog.pg_namespace ns ON ns.oid = ic.relnamespace
CROSS JOIN LATERAL unnest(ix.indkey::int2[]) WITH ORDINALITY AS k(attnum, ord)
JOIN pg_catalog.pg_attribute a ON a.attrelid = ix.indrelid AND a.attnum = k.attnum
WHERE ix.indrelid = pg_catalog.to_regclass(pg_catalog.format('%I.%I', current_schema(), ?::text))
  AND ns.nspname = current_schema()
  AND ic.relname = ?
ORDER BY k.ord`
	var rows []struct {
		ColumnName string
	}
	if err := db.Raw(query, table, index).Scan(&rows).Error; err != nil {
		return nil, err
	}
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row.ColumnName)
	}
	return names, nil
}

func (postgresDialect) ColumnCharset(db *gorm.DB, table, column string) (string, error) {
	// PostgreSQL databases are always UTF-8; there is no per-column charset.
	return "", nil
}

func (postgresDialect) IndexColumnPrefixes(db *gorm.DB, table, index string) (map[string]int64, error) {
	// PostgreSQL has no prefix indexes (SUB_PART equivalent).
	return map[string]int64{}, nil
}

func (postgresDialect) TableColumns(db *gorm.DB, table string) ([]TableColumn, error) {
	rows, err := db.Raw(`
		SELECT c.column_name, c.data_type, c.is_nullable,
		       COALESCE(c.character_maximum_length, 0),
		       COALESCE(c.numeric_precision, 0), COALESCE(c.numeric_scale, 0),
		       COALESCE(c.is_identity, 'NO'), COALESCE(c.column_default, ''),
		       EXISTS (
		           SELECT 1 FROM information_schema.table_constraints tc
		           JOIN information_schema.key_column_usage kcu
		             ON tc.constraint_name = kcu.constraint_name
		            AND tc.table_schema = kcu.table_schema
		           WHERE tc.constraint_type = 'PRIMARY KEY'
		             AND tc.table_schema = c.table_schema
		             AND tc.table_name = c.table_name
		             AND kcu.column_name = c.column_name
		       )
		FROM information_schema.columns c
		WHERE c.table_schema = current_schema() AND c.table_name = ?
		ORDER BY c.ordinal_position
	`, table).Rows()
	if err != nil {
		return nil, fmt.Errorf("read columns for %s: %w", table, err)
	}
	defer rows.Close()
	var cols []TableColumn
	for rows.Next() {
		var name, dataType, nullable, identity, defaultValue string
		var length, precision, scale int64
		var pk bool
		if err := rows.Scan(&name, &dataType, &nullable, &length, &precision, &scale, &identity, &defaultValue, &pk); err != nil {
			return nil, fmt.Errorf("scan columns for %s: %w", table, err)
		}
		cols = append(cols, TableColumn{
			Name:          name,
			DataType:      dataType,
			Nullable:      strings.EqualFold(nullable, "YES"),
			PrimaryKey:    pk,
			AutoIncrement: strings.EqualFold(identity, "YES") || strings.Contains(strings.ToLower(defaultValue), "nextval("),
			Length:        length,
			Precision:     precision,
			Scale:         scale,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate columns for %s: %w", table, err)
	}
	return cols, nil
}

func (postgresDialect) DatabaseBytes(db *gorm.DB) (int64, error) {
	var total int64
	err := db.Raw(`SELECT COALESCE(SUM(pg_total_relation_size(c.oid)), 0) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname = current_schema() AND c.relkind IN ('r','p','m')`).Scan(&total).Error
	return total, err
}

func (postgresDialect) TableOptions() string { return "" }

func (postgresDialect) GroupConcat(expr, sep string) string {
	return "string_agg(" + expr + ", '" + escapeLiteral(sep, '\'') + "')"
}

func (d postgresDialect) DateFromUnix(column, layout string) string {
	return "to_char(to_timestamp(" + d.QuoteIdent(column) + "), '" +
		escapeLiteral(pgDateLayout(layout), '\'') + "')"
}

func (postgresDialect) IfNull(expr, fallback string) string {
	return "COALESCE(" + expr + ", " + fallback + ")"
}

func (postgresDialect) Like(expr string) string { return expr + " ILIKE ?" }

func (postgresDialect) IsDuplicateKey(err error) bool { return IsDuplicateKey(err) }

func (postgresDialect) IsNoDatabase(err error) bool { return IsNoDatabase(err) }

func (postgresDialect) IsDuplicateIndexName(err error) bool { return IsDuplicateIndexName(err) }

func (postgresDialect) IsUnknownColumn(err error) bool { return IsUnknownColumn(err) }

// max_connections / superuser_reserved_connections are instance-level settings:
// cache them after the first successful read so per-site pool setup does not
// hit the server repeatedly (spec §3.8).
var (
	pgMaxConnectionsMu    sync.Mutex
	pgMaxConnectionsCache int
	pgReservedConnsMu     sync.Mutex
	pgReservedConnsCache  int
	pgReservedConnsRead   bool
)

func queryPGMaxConnections(sqlDB *sql.DB) (int, error) {
	pgMaxConnectionsMu.Lock()
	defer pgMaxConnectionsMu.Unlock()
	if pgMaxConnectionsCache > 0 {
		return pgMaxConnectionsCache, nil
	}
	if sqlDB == nil {
		return 0, nil
	}
	var n int
	if err := sqlDB.QueryRow("SHOW max_connections").Scan(&n); err != nil {
		return 0, err
	}
	if n > 0 {
		pgMaxConnectionsCache = n
	}
	return n, nil
}

func queryPGReservedConnections(sqlDB *sql.DB) (int, error) {
	pgReservedConnsMu.Lock()
	defer pgReservedConnsMu.Unlock()
	if pgReservedConnsRead {
		return pgReservedConnsCache, nil
	}
	if sqlDB == nil {
		return 0, nil
	}
	var n int
	if err := sqlDB.QueryRow("SHOW superuser_reserved_connections").Scan(&n); err != nil {
		return 0, err
	}
	pgReservedConnsCache = n
	pgReservedConnsRead = true
	return n, nil
}

// PGPoolBudget computes the per-site connection-pool size for PostgreSQL.
//
// PostgreSQL's max_connections is instance-wide (default 100), so dividing it
// out per site is mandatory for multi-site installs: each site used to grab
// max_connections*0.8 on its own and a handful of sites exhausted the server.
//
//   - override > 0: explicit `server.pg_max_open_conns`, used verbatim.
//   - otherwise floor((maxConnections - reserved) * 0.8 / expectedSites),
//     clamped to [4, 50]; MaxIdle = MaxOpen/2.
//
// A missing maxConnections (0, e.g. the SHOW query was refused) falls back to
// the PostgreSQL default of 100 rather than 1000 (MySQL's legacy default).
func PGPoolBudget(maxConnections, reserved, expectedSites, override int) PoolHints {
	hints := defaultPoolHints()
	// PostgreSQL has no wait_timeout equivalent; keep idle connections shorter
	// than the server/proxy idle cutoff.
	hints.ConnMaxLifetime = 30 * time.Minute
	hints.ConnMaxIdleTime = 5 * time.Minute
	if maxConnections <= 0 {
		maxConnections = 100
	}
	if reserved < 0 {
		reserved = 0
	}
	if reserved >= maxConnections {
		reserved = 0
	}
	hints.ServerMaxConnections = maxConnections
	hints.ServerReservedConnections = reserved

	if override > 0 {
		hints.MaxOpen = override
		hints.MaxIdle = override / 2
		if hints.MaxIdle < 1 {
			hints.MaxIdle = 1
		}
		return hints
	}
	if expectedSites < 1 {
		expectedSites = 1
	}
	budget := int(math.Floor(float64(maxConnections-reserved) * 0.8 / float64(expectedSites)))
	if budget < 4 {
		budget = 4
	}
	if budget > 50 {
		budget = 50
	}
	hints.MaxOpen = budget
	hints.MaxIdle = budget / 2
	if hints.MaxIdle < 1 {
		hints.MaxIdle = 1
	}
	return hints
}

func (postgresDialect) QueryPoolSettings(sqlDB *sql.DB) (PoolHints, error) {
	maxConns := 100
	if n, err := queryPGMaxConnections(sqlDB); err == nil && n > 0 {
		maxConns = n
	}
	reserved := 0
	if n, err := queryPGReservedConnections(sqlDB); err == nil && n >= 0 {
		reserved = n
	} else if maxConns > 0 {
		// PostgreSQL default when the setting cannot be read.
		reserved = 3
	}
	// Single-site budget here; provider recomputes with the actual site count
	// and `server.pg_max_open_conns` override via PGPoolBudget.
	return PGPoolBudget(maxConns, reserved, 1, 0), nil
}

func (d postgresDialect) CreateDatabase(db *gorm.DB, name string) error {
	// Must run outside a transaction; the caller connects to the maintenance
	// database ("postgres") first.
	return db.Exec("CREATE DATABASE " + d.QuoteIdent(name) + " ENCODING 'UTF8' TEMPLATE template0").Error
}

func (d postgresDialect) DropDatabase(db *gorm.DB, name string) error {
	return db.Exec("DROP DATABASE IF EXISTS " + d.QuoteIdent(name)).Error
}

// postgresSyncSerialSequences resets every serial/identity sequence owned by a
// table in the current schema so the next generated ID is greater than any
// explicitly restored ID. Explicit-ID tables (e.g. archives.id is a plain
// bigint) have no owned sequence and are deliberately skipped.
//
// tables restricts the scan to the named tables; empty means every table.
func postgresSyncSerialSequences(db *gorm.DB, tables []string) error {
	var rows []struct {
		Schema string
		Table  string
		Column string
		Seq    string
	}
	query := `SELECT n.nspname AS schema, c.relname AS "table", a.attname AS column,
       pg_catalog.pg_get_serial_sequence(pg_catalog.format('%I.%I', n.nspname, c.relname), a.attname) AS seq
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_attribute a ON a.attrelid = c.oid
WHERE n.nspname = current_schema()
  AND c.relkind IN ('r', 'p')
  AND a.attnum > 0
  AND NOT a.attisdropped
  AND pg_catalog.pg_get_serial_sequence(pg_catalog.format('%I.%I', n.nspname, c.relname), a.attname) IS NOT NULL`
	args := []interface{}{}
	if len(tables) > 0 {
		query += "\n  AND c.relname IN ?"
		args = append(args, tables)
	}
	query += "\nORDER BY n.nspname, c.relname, a.attnum"
	err := db.Raw(query, args...).Scan(&rows).Error
	if err != nil {
		return err
	}
	d := postgresDialect{}
	for _, row := range rows {
		table := d.QuoteIdent(row.Schema) + "." + d.QuoteIdent(row.Table)
		column := d.QuoteIdent(row.Column)
		stmt := fmt.Sprintf(
			"SELECT pg_catalog.setval($1::regclass, COALESCE((SELECT MAX(%s) FROM %s), 0) + 1, false)",
			column, table,
		)
		if err := db.Exec(stmt, row.Seq).Error; err != nil {
			return err
		}
	}
	return nil
}
