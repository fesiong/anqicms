package dialect

import (
	"errors"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

// PostgreSQL SQLSTATE values used by error classification.
const (
	PgUniqueViolation      = "23505"
	PgNoDatabase           = "3D000"
	PgDuplicateObject      = "42P07"
	PgUndefinedColumn      = "42703"
	PgUndefinedTable       = "42P01"
	PgStringDataTooLong    = "22001"
	PgForeignKeyViolation  = "23503" // deliberately NOT classified as a duplicate key
	PgDeadlock             = "40P01"
	PgLockNotAvailable     = "55P03"
	PgSerializationFailure = "40001"
	PgTooManyConnections   = "53300"
)

// MySQL server error numbers used by error classification.
const (
	MySQLErrNoDatabase         uint16 = 1049
	MySQLErrDuplicateKey       uint16 = 1062
	MySQLErrDuplicateIndexName uint16 = 1061
	MySQLErrUnknownColumn      uint16 = 1054
	MySQLErrTooManyConnections uint16 = 1040
)

type errorClass uint16

const (
	classDuplicateKey errorClass = 1 << iota
	classNoDatabase
	classDuplicateIndexName
	classUnknownColumn
	classUnknownTable
	classStringTooLong
)

// classifyError recognizes both typed driver errors (via errors.As, so wrapped
// errors work) and plain error strings used by older call sites.
func classifyError(err error) errorClass {
	if err == nil {
		return 0
	}
	var class errorClass

	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		switch mysqlErr.Number {
		case MySQLErrNoDatabase:
			class |= classNoDatabase
		case MySQLErrDuplicateKey:
			class |= classDuplicateKey
		case MySQLErrDuplicateIndexName:
			class |= classDuplicateIndexName
		case MySQLErrUnknownColumn:
			class |= classUnknownColumn
		}
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch strings.ToUpper(pgErr.Code) {
		case PgUniqueViolation:
			class |= classDuplicateKey
		case PgNoDatabase:
			class |= classNoDatabase
		case PgDuplicateObject:
			class |= classDuplicateIndexName
		case PgUndefinedColumn:
			class |= classUnknownColumn
		case PgUndefinedTable:
			class |= classUnknownTable
		case PgStringDataTooLong:
			class |= classStringTooLong
		}
	}

	msg := strings.ToLower(err.Error())
	// MySQL 1061 says "Duplicate key name"; it must not be mistaken for 1062.
	withoutIndexName := strings.ReplaceAll(msg, "duplicate key name", "")
	if strings.Contains(withoutIndexName, "duplicate entry") || strings.Contains(withoutIndexName, "duplicate key") ||
		strings.Contains(msg, "1062") || strings.Contains(msg, PgUniqueViolation) {
		class |= classDuplicateKey
	}
	if strings.Contains(msg, "1049") || strings.Contains(msg, "unknown database") ||
		strings.Contains(msg, strings.ToLower(PgNoDatabase)) {
		class |= classNoDatabase
	}
	if strings.Contains(msg, "1061") || strings.Contains(msg, strings.ToLower(PgDuplicateObject)) ||
		strings.Contains(msg, "already exists") {
		class |= classDuplicateIndexName
	}
	if strings.Contains(msg, "1054") || strings.Contains(msg, "unknown column") ||
		strings.Contains(msg, strings.ToLower(PgUndefinedColumn)) ||
		(strings.Contains(msg, "column ") && strings.Contains(msg, "does not exist")) {
		class |= classUnknownColumn
	}
	if strings.Contains(msg, strings.ToLower(PgUndefinedTable)) || strings.Contains(msg, "no such table") {
		class |= classUnknownTable
	}
	if strings.Contains(msg, strings.ToLower(PgStringDataTooLong)) || strings.Contains(msg, "data too long") ||
		strings.Contains(msg, "value too long") {
		class |= classStringTooLong
	}

	return class
}

// IsDuplicateKey reports MySQL 1062 / PostgreSQL 23505 (or their textual
// equivalents). A foreign-key violation (23503) is NOT a duplicate key.
func IsDuplicateKey(err error) bool { return classifyError(err)&classDuplicateKey != 0 }

// IsTypedDuplicateKey is the strict variant of IsDuplicateKey: it only
// inspects typed driver errors (MySQL 1062 / PostgreSQL 23505) and never falls
// back to matching digits or words in the message text. Call sites that must
// not swallow unrelated errors (for example lease claiming) should use this.
func IsTypedDuplicateKey(err error) bool {
	if err == nil {
		return false
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == MySQLErrDuplicateKey
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return strings.EqualFold(pgErr.Code, PgUniqueViolation)
	}
	return false
}

// IsNoDatabase reports MySQL 1049 / PostgreSQL 3D000.
func IsNoDatabase(err error) bool { return classifyError(err)&classNoDatabase != 0 }

// IsDuplicateIndexName reports MySQL 1061 / PostgreSQL 42P07.
func IsDuplicateIndexName(err error) bool { return classifyError(err)&classDuplicateIndexName != 0 }

// IsUnknownColumn reports MySQL 1054 / PostgreSQL 42703.
func IsUnknownColumn(err error) bool { return classifyError(err)&classUnknownColumn != 0 }

// IsUnknownTable reports PostgreSQL 42P01.
func IsUnknownTable(err error) bool { return classifyError(err)&classUnknownTable != 0 }

// IsStringTooLong reports PostgreSQL 22001 (or MySQL "Data too long").
func IsStringTooLong(err error) bool { return classifyError(err)&classStringTooLong != 0 }

// IsRetryableTxError reports transient concurrency errors where rerunning the
// whole transaction can succeed: MySQL 1213/1205/1020 and PostgreSQL
// 40P01/55P03/40001. Business errors (including duplicate keys) are never
// retryable.
func IsRetryableTxError(err error) bool {
	if err == nil {
		return false
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		switch mysqlErr.Number {
		case 1213, 1205, 1020:
			return true
		}
		return false
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch strings.ToUpper(pgErr.Code) {
		case PgDeadlock, PgLockNotAvailable, PgSerializationFailure:
			return true
		}
	}
	return false
}

// IsTooManyConnections reports the server-level connection limit rejection:
// MySQL 1040 (ER_CON_COUNT_ERROR) / PostgreSQL 53300 (too_many_connections).
// Like IsTypedDuplicateKey it only trusts typed driver errors; callers use it
// to retry connection setup during startup instead of matching message digits.
func IsTooManyConnections(err error) bool {
	if err == nil {
		return false
	}
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == MySQLErrTooManyConnections
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return strings.EqualFold(pgErr.Code, PgTooManyConnections)
	}
	return false
}
