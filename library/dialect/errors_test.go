package dialect

import (
	"errors"
	"fmt"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestErrorClassification(t *testing.T) {
	tests := []struct {
		name        string
		err         error
		wantDupKey  bool
		wantNoDB    bool
		wantDupIdx  bool
		wantNoCol   bool
		wantNoTable bool
		wantLong    bool
	}{
		{name: "nil"},
		{name: "mysql 1049", err: &mysql.MySQLError{Number: MySQLErrNoDatabase, Message: "Unknown database 'x'"}, wantNoDB: true},
		{name: "mysql 1062", err: &mysql.MySQLError{Number: MySQLErrDuplicateKey, Message: "Duplicate entry 'x'"}, wantDupKey: true},
		{name: "mysql 1061", err: &mysql.MySQLError{Number: MySQLErrDuplicateIndexName, Message: "Duplicate key name 'x'"}, wantDupIdx: true},
		{name: "mysql 1054", err: &mysql.MySQLError{Number: MySQLErrUnknownColumn, Message: "Unknown column 'x'"}, wantNoCol: true},
		{
			name: "wrapped pg 23505", err: fmt.Errorf("insert failed: %w", &pgconn.PgError{Code: PgUniqueViolation, Message: "duplicate key"}),
			wantDupKey: true,
		},
		{name: "pg 3D000", err: &pgconn.PgError{Code: PgNoDatabase, Message: "database does not exist"}, wantNoDB: true},
		{name: "pg 42P07", err: &pgconn.PgError{Code: PgDuplicateObject, Message: "relation already exists"}, wantDupIdx: true},
		{name: "pg 42703", err: &pgconn.PgError{Code: PgUndefinedColumn, Message: "column does not exist"}, wantNoCol: true},
		{name: "pg 42P01", err: &pgconn.PgError{Code: PgUndefinedTable, Message: "relation does not exist"}, wantNoTable: true},
		{name: "pg 22001", err: &pgconn.PgError{Code: PgStringDataTooLong, Message: "value too long"}, wantLong: true},
		{name: "pg 23503 foreign key", err: &pgconn.PgError{Code: PgForeignKeyViolation, Message: "foreign key violation"}},
		{name: "string mysql 1062", err: errors.New("Error 1062 (23000): Duplicate entry 'x' for key 'PRIMARY'"), wantDupKey: true},
		{name: "string duplicate entry", err: errors.New("Duplicate entry 'x'"), wantDupKey: true},
		{name: "string mysql 1049", err: errors.New("Error 1049 (42000): Unknown database 'x'"), wantNoDB: true},
		{name: "string mysql 1061", err: errors.New("Error 1061: Duplicate key name"), wantDupIdx: true},
		{name: "string mysql 1054", err: errors.New("Error 1054: Unknown column 'x'"), wantNoCol: true},
		{name: "string pg 23505", err: errors.New("ERROR: duplicate key value (SQLSTATE 23505)"), wantDupKey: true},
		{name: "string pg 42P07", err: errors.New("ERROR: relation already exists (SQLSTATE 42P07)"), wantDupIdx: true},
		{name: "mysql 1063 other", err: &mysql.MySQLError{Number: 1063, Message: "incorrect column specifier"}},
		{name: "unrelated text", err: errors.New("connection refused")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := []struct {
				name string
				got  bool
				want bool
			}{
				{"duplicate key", IsDuplicateKey(tt.err), tt.wantDupKey},
				{"no database", IsNoDatabase(tt.err), tt.wantNoDB},
				{"duplicate index", IsDuplicateIndexName(tt.err), tt.wantDupIdx},
				{"unknown column", IsUnknownColumn(tt.err), tt.wantNoCol},
				{"unknown table", IsUnknownTable(tt.err), tt.wantNoTable},
				{"string too long", IsStringTooLong(tt.err), tt.wantLong},
			}
			for _, g := range got {
				if g.got != g.want {
					t.Errorf("%s = %v, want %v (err=%v)", g.name, g.got, g.want, tt.err)
				}
			}
			for _, d := range []Dialect{mysqlDialect{}, postgresDialect{}} {
				if d.Kind() == MySQL && IsDuplicateKey(tt.err) != d.IsDuplicateKey(tt.err) {
					t.Error("mysql method disagrees with package helper")
				}
				if d.Kind() == Postgres && IsNoDatabase(tt.err) != d.IsNoDatabase(tt.err) {
					t.Error("postgres method disagrees with package helper")
				}
			}
		})
	}
}

// TestErrorClassificationReverse proves that 23505 and 23503 are treated
// differently: a classifier that lumps all PG integrity errors together
// would fail here.
func TestErrorClassificationReverse(t *testing.T) {
	dup := &pgconn.PgError{Code: PgUniqueViolation, Message: "duplicate key value violates unique constraint"}
	fk := &pgconn.PgError{Code: PgForeignKeyViolation, Message: "foreign key violation"}
	if !IsDuplicateKey(dup) || IsDuplicateKey(fk) {
		t.Fatalf("23505 must be a duplicate key and 23503 must not: dup=%v fk=%v", IsDuplicateKey(dup), IsDuplicateKey(fk))
	}
	if IsDuplicateKey(&pgconn.PgError{Code: PgNoDatabase}) {
		t.Fatal("3D000 must not be classified as duplicate key")
	}
	if !IsNoDatabase(&pgconn.PgError{Code: PgNoDatabase}) || IsDuplicateKey(errors.New("random 23503 text")) {
		t.Fatal("3D000 must be no-database; 23503 text must not be duplicate key")
	}
	if IsDuplicateKey(&mysql.MySQLError{Number: MySQLErrDuplicateIndexName}) ||
		!IsDuplicateIndexName(&mysql.MySQLError{Number: MySQLErrDuplicateIndexName}) {
		t.Fatal("mysql 1061 must be duplicate index name only")
	}
}

func TestIsRetryableTxError(t *testing.T) {
	retryable := []error{
		&mysql.MySQLError{Number: 1213, Message: "Deadlock found"},
		&mysql.MySQLError{Number: 1205, Message: "Lock wait timeout"},
		&mysql.MySQLError{Number: 1020, Message: "Record has changed since last read"},
		&pgconn.PgError{Code: PgDeadlock, Message: "deadlock detected"},
		&pgconn.PgError{Code: PgLockNotAvailable, Message: "could not obtain lock"},
		&pgconn.PgError{Code: PgSerializationFailure, Message: "could not serialize access"},
	}
	for _, err := range retryable {
		if !IsRetryableTxError(err) {
			t.Errorf("expected retryable: %v", err)
		}
	}
	notRetryable := []error{
		nil,
		&mysql.MySQLError{Number: 1062, Message: "Duplicate entry"},
		&pgconn.PgError{Code: PgUniqueViolation, Message: "duplicate key"},
		&pgconn.PgError{Code: PgForeignKeyViolation, Message: "foreign key"},
		errors.New("Error 1213 deadlock"),
	}
	for _, err := range notRetryable {
		if IsRetryableTxError(err) {
			t.Errorf("expected non-retryable: %v", err)
		}
	}
}

func TestIsTypedDuplicateKeyRejectsTextMatch(t *testing.T) {
	if IsTypedDuplicateKey(errors.New("Error 1062 (23000): Duplicate entry 'x'")) {
		t.Fatal("text containing 1062 must not be treated as typed duplicate key")
	}
	if !IsTypedDuplicateKey(&mysql.MySQLError{Number: 1062}) {
		t.Fatal("mysql 1062 must be typed duplicate key")
	}
	if !IsTypedDuplicateKey(&pgconn.PgError{Code: PgUniqueViolation}) {
		t.Fatal("pg 23505 must be typed duplicate key")
	}
	if IsTypedDuplicateKey(&pgconn.PgError{Code: PgForeignKeyViolation}) {
		t.Fatal("pg 23503 must not be typed duplicate key")
	}
}

func TestIsTooManyConnectionsIsTypedOnly(t *testing.T) {
	retryable := []error{
		&pgconn.PgError{Code: PgTooManyConnections, Message: "sorry, too many clients already"},
		fmt.Errorf("open: %w", &pgconn.PgError{Code: PgTooManyConnections}),
		&mysql.MySQLError{Number: MySQLErrTooManyConnections, Message: "Too many connections"},
	}
	for _, err := range retryable {
		if !IsTooManyConnections(err) {
			t.Errorf("expected too-many-connections: %v", err)
		}
	}
	notRetryable := []error{
		nil,
		errors.New("Error 53300: sorry, too many clients already"),
		&pgconn.PgError{Code: PgTooManyConnections + "0"},
		&mysql.MySQLError{Number: 1045, Message: "Access denied"},
	}
	for _, err := range notRetryable {
		if IsTooManyConnections(err) {
			t.Errorf("expected not too-many-connections: %v", err)
		}
	}
}
