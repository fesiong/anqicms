package dialect

import (
	"testing"

	"gorm.io/gorm"
)

// fakeDialector implements only Name(); Of never calls any other method.
type fakeDialector struct {
	gorm.Dialector
	name string
}

func (f fakeDialector) Name() string { return f.name }

func TestOf(t *testing.T) {
	tests := []struct {
		name string
		db   *gorm.DB
		want Kind
	}{
		{name: "nil db", db: nil, want: MySQL},
		{name: "zero db", db: &gorm.DB{}, want: MySQL},
		{name: "mysql", db: &gorm.DB{Config: &gorm.Config{Dialector: fakeDialector{name: "mysql"}}}, want: MySQL},
		{name: "mariadb", db: &gorm.DB{Config: &gorm.Config{Dialector: fakeDialector{name: "mariadb"}}}, want: MySQL},
		{name: "postgres", db: &gorm.DB{Config: &gorm.Config{Dialector: fakeDialector{name: "postgres"}}}, want: Postgres},
		{name: "postgres uppercase", db: &gorm.DB{Config: &gorm.Config{Dialector: fakeDialector{name: "Postgres"}}}, want: Postgres},
		{name: "unknown falls back to mysql", db: &gorm.DB{Config: &gorm.Config{Dialector: fakeDialector{name: "sqlite"}}}, want: MySQL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Of(tt.db)
			if got == nil || got.Kind() != tt.want {
				t.Fatalf("Of(%v).Kind() = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}

func TestQuoteIdentAndTableOptions(t *testing.T) {
	tests := []struct {
		name  string
		d     Dialect
		ident string
		want  string
		opts  string
	}{
		{name: "mysql", d: mysqlDialect{}, ident: "created_time", want: "`created_time`", opts: "DEFAULT CHARSET=utf8mb4"},
		{name: "mysql escapes", d: mysqlDialect{}, ident: "we`ird", want: "`we``ird`", opts: "DEFAULT CHARSET=utf8mb4"},
		{name: "postgres", d: postgresDialect{}, ident: "created_time", want: `"created_time"`, opts: ""},
		{name: "postgres escapes", d: postgresDialect{}, ident: `we"ird`, want: `"we""ird"`, opts: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.d.QuoteIdent(tt.ident); got != tt.want {
				t.Fatalf("QuoteIdent(%q) = %q, want %q", tt.ident, got, tt.want)
			}
			if got := tt.d.TableOptions(); got != tt.opts {
				t.Fatalf("TableOptions() = %q, want %q", got, tt.opts)
			}
		})
	}
}

func TestExpressionHelpers(t *testing.T) {
	tests := []struct {
		name        string
		d           Dialect
		groupConcat string
		ifNull      string
		like        string
	}{
		{
			name:        "mysql",
			d:           mysqlDialect{},
			groupConcat: "GROUP_CONCAT(`flag` SEPARATOR ',')",
			ifNull:      "IFNULL(`product_type`, 1)",
			like:        "name LIKE ?",
		},
		{
			name:        "postgres",
			d:           postgresDialect{},
			groupConcat: `string_agg("flag", ',')`,
			ifNull:      `COALESCE("product_type", 1)`,
			like:        "name ILIKE ?",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.d.GroupConcat(tt.d.QuoteIdent("flag"), ","); got != tt.groupConcat {
				t.Fatalf("GroupConcat = %q, want %q", got, tt.groupConcat)
			}
			if got := tt.d.IfNull(tt.d.QuoteIdent("product_type"), "1"); got != tt.ifNull {
				t.Fatalf("IfNull = %q, want %q", got, tt.ifNull)
			}
			if got := tt.d.Like("name"); got != tt.like {
				t.Fatalf("Like = %q, want %q", got, tt.like)
			}
		})
	}
}

func TestExpressionSeparatorEscaping(t *testing.T) {
	tests := []struct {
		name string
		d    Dialect
		want string
	}{
		{name: "mysql", d: mysqlDialect{}, want: "GROUP_CONCAT(x SEPARATOR 'a''b')"},
		{name: "postgres", d: postgresDialect{}, want: `string_agg(x, 'a''b')`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.d.GroupConcat("x", "a'b"); got != tt.want {
				t.Fatalf("GroupConcat with quote = %q, want %q", got, tt.want)
			}
		})
	}
}
