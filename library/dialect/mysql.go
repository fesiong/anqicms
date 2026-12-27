package dialect

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"
)

type mysqlDialect struct{}

func (mysqlDialect) Kind() Kind { return MySQL }

func (d mysqlDialect) QuoteIdent(name string) string { return quoteIdent(MySQL, name) }

func (mysqlDialect) TableExists(db *gorm.DB, table string) (bool, error) {
	return existsRows(db,
		"SELECT COUNT(*) AS c FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?",
		table)
}

func (mysqlDialect) ColumnExists(db *gorm.DB, table, column string) (bool, error) {
	return existsRows(db,
		"SELECT COUNT(*) AS c FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?",
		table, column)
}

func (mysqlDialect) ColumnLength(db *gorm.DB, table, column string) (int64, error) {
	var out struct {
		V sql.NullInt64
	}
	err := db.Raw(
		"SELECT COALESCE(CHARACTER_MAXIMUM_LENGTH, 0) AS v FROM information_schema.COLUMNS "+
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?",
		table, column).Scan(&out).Error
	if err != nil {
		return 0, err
	}
	if !out.V.Valid {
		return 0, nil
	}
	return out.V.Int64, nil
}

func (mysqlDialect) ColumnDataType(db *gorm.DB, table, column string) (string, error) {
	return queryString(db,
		"SELECT DATA_TYPE AS v FROM information_schema.COLUMNS "+
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?",
		table, column)
}

func (mysqlDialect) ColumnCharset(db *gorm.DB, table, column string) (string, error) {
	return queryString(db,
		"SELECT CHARACTER_SET_NAME AS v FROM information_schema.COLUMNS "+
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND COLUMN_NAME = ?",
		table, column)
}

func (mysqlDialect) IndexExists(db *gorm.DB, table, index string) (bool, error) {
	return existsRows(db,
		"SELECT COUNT(*) AS c FROM information_schema.STATISTICS "+
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ?",
		table, index)
}

func (mysqlDialect) IndexIsUnique(db *gorm.DB, table, index string) (bool, error) {
	var out struct {
		V sql.NullInt64
	}
	err := db.Raw(
		"SELECT NON_UNIQUE AS v FROM information_schema.STATISTICS "+
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ? "+
			"ORDER BY SEQ_IN_INDEX LIMIT 1",
		table, index).Scan(&out).Error
	if err != nil {
		return false, err
	}
	if !out.V.Valid {
		return false, nil
	}
	return out.V.Int64 == 0, nil
}

func (mysqlDialect) IndexColumns(db *gorm.DB, table, index string) ([]string, error) {
	var rows []struct {
		ColumnName string
	}
	err := db.Raw(
		"SELECT COLUMN_NAME AS column_name FROM information_schema.STATISTICS "+
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ? "+
			"ORDER BY SEQ_IN_INDEX",
		table, index).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row.ColumnName)
	}
	return names, nil
}

func (mysqlDialect) IndexColumnPrefixes(db *gorm.DB, table, index string) (map[string]int64, error) {
	var rows []struct {
		ColumnName string
		SubPart    sql.NullInt64
	}
	err := db.Raw(
		"SELECT COLUMN_NAME AS column_name, SUB_PART AS sub_part FROM information_schema.STATISTICS "+
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ? AND INDEX_NAME = ? "+
			"AND SUB_PART IS NOT NULL",
		table, index).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(rows))
	for _, row := range rows {
		if row.SubPart.Valid {
			out[row.ColumnName] = row.SubPart.Int64
		}
	}
	return out, nil
}

func (mysqlDialect) TableColumns(db *gorm.DB, table string) ([]TableColumn, error) {
	rows, err := db.Raw(`
		SELECT COLUMN_NAME, DATA_TYPE, IS_NULLABLE, COLUMN_KEY, EXTRA,
		       COALESCE(CHARACTER_MAXIMUM_LENGTH, 0),
		       COALESCE(NUMERIC_PRECISION, 0), COALESCE(NUMERIC_SCALE, 0)
		FROM information_schema.COLUMNS
		WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = ?
		ORDER BY ORDINAL_POSITION
	`, table).Rows()
	if err != nil {
		return nil, fmt.Errorf("read columns for %s: %w", table, err)
	}
	defer rows.Close()
	var cols []TableColumn
	for rows.Next() {
		var name, dataType, nullable, columnKey, extra string
		var length, precision, scale int64
		if err := rows.Scan(&name, &dataType, &nullable, &columnKey, &extra, &length, &precision, &scale); err != nil {
			return nil, fmt.Errorf("scan columns for %s: %w", table, err)
		}
		cols = append(cols, TableColumn{
			Name:          name,
			DataType:      dataType,
			Nullable:      strings.EqualFold(nullable, "YES"),
			PrimaryKey:    columnKey == "PRI",
			AutoIncrement: strings.Contains(strings.ToLower(extra), "auto_increment"),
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

func (mysqlDialect) DatabaseBytes(db *gorm.DB) (int64, error) {
	var total int64
	err := db.Raw(`SELECT COALESCE(SUM(DATA_LENGTH + INDEX_LENGTH), 0) FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE()`).Scan(&total).Error
	return total, err
}

func (mysqlDialect) TableOptions() string { return "DEFAULT CHARSET=utf8mb4" }

func (mysqlDialect) GroupConcat(expr, sep string) string {
	return "GROUP_CONCAT(" + expr + " SEPARATOR '" + escapeLiteral(sep, '\'') + "')"
}

func (d mysqlDialect) DateFromUnix(column, layout string) string {
	return "DATE_FORMAT(FROM_UNIXTIME(" + d.QuoteIdent(column) + "), '" +
		escapeLiteral(layout, '\'') + "')"
}

func (mysqlDialect) IfNull(expr, fallback string) string {
	return "IFNULL(" + expr + ", " + fallback + ")"
}

func (mysqlDialect) Like(expr string) string { return expr + " LIKE ?" }

func (mysqlDialect) IsDuplicateKey(err error) bool { return IsDuplicateKey(err) }

func (mysqlDialect) IsNoDatabase(err error) bool { return IsNoDatabase(err) }

func (mysqlDialect) IsDuplicateIndexName(err error) bool { return IsDuplicateIndexName(err) }

func (mysqlDialect) IsUnknownColumn(err error) bool { return IsUnknownColumn(err) }

// QueryPoolSettings mirrors the legacy SHOW VARIABLES logic. Errors from the
// two SHOW queries are ignored deliberately: defaults are kept when the
// server variable is unavailable, matching pre-dual-engine behaviour.
func (mysqlDialect) QueryPoolSettings(sqlDB *sql.DB) (PoolHints, error) {
	hints := defaultPoolHints()
	if sqlDB == nil {
		return hints, nil
	}

	var maxConnections int
	if err := sqlDB.QueryRow("SHOW VARIABLES LIKE 'max_connections'").Scan(new(string), &maxConnections); err == nil && maxConnections > 0 {
		hints.ServerMaxConnections = maxConnections
		hints.MaxOpen = int(float64(maxConnections) * 0.8)
		if hints.MaxOpen < 20 {
			hints.MaxOpen = 20
		}
		hints.MaxIdle = hints.MaxOpen / 2
		if hints.MaxIdle < 20 {
			hints.MaxIdle = 20
		}
	}

	var waitTimeout int
	if err := sqlDB.QueryRow("SHOW VARIABLES LIKE 'wait_timeout'").Scan(new(string), &waitTimeout); err == nil && waitTimeout > 10 {
		hints.ConnMaxLifetime = time.Duration(waitTimeout*8/10) * time.Second
	}
	return hints, nil
}

func (d mysqlDialect) CreateDatabase(db *gorm.DB, name string) error {
	return db.Exec("CREATE DATABASE " + d.QuoteIdent(name) + " DEFAULT CHARACTER SET utf8mb4").Error
}

func (d mysqlDialect) DropDatabase(db *gorm.DB, name string) error {
	return db.Exec("DROP DATABASE IF EXISTS " + d.QuoteIdent(name)).Error
}
