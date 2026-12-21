package dialect

import (
	"database/sql"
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

// max_connections is a process-level setting: cache it after the first
// successful read so per-site pool setup does not hit the server repeatedly.
var (
	pgMaxConnectionsMu    sync.Mutex
	pgMaxConnectionsCache int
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

func (postgresDialect) QueryPoolSettings(sqlDB *sql.DB) (PoolHints, error) {
	hints := defaultPoolHints()
	// PostgreSQL does not have a wait_timeout equivalent; keep idle
	// connections shorter than the server/proxy idle cutoff.
	hints.ConnMaxLifetime = 30 * time.Minute
	hints.ConnMaxIdleTime = 5 * time.Minute
	if n, err := queryPGMaxConnections(sqlDB); err == nil && n > 0 {
		hints.ServerMaxConnections = n
		hints.MaxOpen = int(float64(n) * 0.8)
		if hints.MaxOpen < 20 {
			hints.MaxOpen = 20
		}
		hints.MaxIdle = hints.MaxOpen / 2
		if hints.MaxIdle < 20 {
			hints.MaxIdle = 20
		}
	}
	return hints, nil
}

func (d postgresDialect) CreateDatabase(db *gorm.DB, name string) error {
	// Must run outside a transaction; the caller connects to the maintenance
	// database ("postgres") first.
	return db.Exec("CREATE DATABASE " + d.QuoteIdent(name) + " ENCODING 'UTF8' TEMPLATE template0").Error
}

func (d postgresDialect) DropDatabase(db *gorm.DB, name string) error {
	return db.Exec("DROP DATABASE IF EXISTS " + d.QuoteIdent(name)).Error
}
