package dialect

import "testing"

func TestTranslateMySQLType(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "bigint", raw: "bigint(20)", want: "bigint"},
		{name: "bigint unsigned", raw: "bigint(20) unsigned", want: "bigint"},
		{name: "bigint auto increment", raw: "bigint(20) not null AUTO_INCREMENT", want: "bigint not null"},
		{name: "int", raw: "int(10)", want: "integer"},
		{name: "int 11", raw: "int(11)", want: "integer"},
		{name: "int unsigned", raw: "int(10) unsigned", want: "bigint"},
		{name: "int unsigned auto increment", raw: "int(10) unsigned not null AUTO_INCREMENT", want: "bigint not null"},
		{name: "tinyint", raw: "tinyint(1)", want: "smallint"},
		{name: "tinyint unsigned", raw: "tinyint(1) unsigned", want: "smallint"},
		{name: "tinyint 3 unsigned", raw: "tinyint(3) unsigned", want: "smallint"},
		{name: "decimal", raw: "decimal(12,2)", want: "numeric(12,2)"},
		{name: "decimal spaced", raw: "decimal( 12, 2 ) NOT NULL DEFAULT 0.00", want: "numeric(12,2) NOT NULL DEFAULT 0.00"},
		{name: "varchar default", raw: "varchar(255) NOT NULL DEFAULT ''", want: "varchar(255) NOT NULL DEFAULT ''"},
		{name: "char", raw: "char(10)", want: "char(10)"},
		{name: "text", raw: "text", want: "text"},
		{name: "longtext", raw: "longtext", want: "text"},
		{name: "mediumtext", raw: "mediumtext default null", want: "text default null"},
		{name: "text default null", raw: "text default null", want: "text default null"},
		{name: "default 0", raw: "int(11) not null DEFAULT 0", want: "integer not null DEFAULT 0"},
		{name: "comment stripped", raw: "bigint(20) NOT NULL DEFAULT 0 COMMENT 'hello world'", want: "bigint NOT NULL DEFAULT 0"},
		{name: "charset collate comment stripped", raw: "varchar(32) CHARACTER SET utf8mb4 COLLATE utf8mb4_general_ci NOT NULL DEFAULT '' COMMENT 'x'", want: "varchar(32) NOT NULL DEFAULT ''"},
		{name: "case and whitespace", raw: "  BIGINT(20)   UNSIGNED   NOT NULL   AUTO_INCREMENT  ", want: "bigint NOT NULL"},
		{name: "quoted spaces preserved", raw: "text default 'a  b'", want: "text default 'a  b'"},
		{name: "native jsonb", raw: "jsonb", want: "jsonb"},
		{name: "native array", raw: "text[]", want: "text[]"},
		{name: "native timestamp", raw: "timestamp default null", want: "timestamp default null"},
		{name: "native character varying", raw: "character varying(255)", want: "character varying(255)"},
		{name: "native double precision", raw: "double precision", want: "double precision"},
		{name: "mysql double args", raw: "double(10,2)", want: "double precision"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := translateMySQLType(tt.raw); got != tt.want {
				t.Fatalf("translateMySQLType(%q) = %q, want %q", tt.raw, got, tt.want)
			}
			if got := TranslateMySQLType(tt.raw); got != tt.want {
				t.Fatalf("TranslateMySQLType(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

// TestTranslateMySQLTypeReverse proves the cases are discriminating: a broken
// implementation that maps unsigned int to integer (or merges distinct
// shapes) would turn these tests red.
func TestTranslateMySQLTypeReverse(t *testing.T) {
	got := translateMySQLType("int(10) unsigned")
	if got != "bigint" || got == "integer" {
		t.Fatalf("unsigned int must widen to bigint, got %q", got)
	}
	if got := translateMySQLType("tinyint(1) unsigned"); got != "smallint" || got == "boolean" {
		t.Fatalf("tinyint must stay numeric smallint, got %q", got)
	}

	pairs := []struct {
		name string
		a, b string
	}{
		{name: "signed vs unsigned int", a: "int(10)", b: "int(10) unsigned"},
		{name: "int vs bigint", a: "int(10)", b: "bigint(20)"},
		{name: "varchar length", a: "varchar(64)", b: "varchar(255)"},
		{name: "native array vs text", a: "text[]", b: "text"},
	}
	for _, tt := range pairs {
		t.Run(tt.name, func(t *testing.T) {
			gotA, gotB := translateMySQLType(tt.a), translateMySQLType(tt.b)
			if gotA == gotB {
				t.Fatalf("distinct inputs %q and %q both translated to %q", tt.a, tt.b, gotA)
			}
		})
	}
}

func TestPGDateLayout(t *testing.T) {
	tests := []struct {
		name   string
		layout string
		want   string
	}{
		{name: "day", layout: "%Y-%m-%d", want: "YYYY-MM-DD"},
		{name: "month", layout: "%Y-%m", want: "YYYY-MM"},
		{name: "second", layout: "%Y-%m-%d %H:%i:%s", want: "YYYY-MM-DD HH24:MI:SS"},
		{name: "week", layout: "%x-W%v", want: `IYYY-"W"IW`},
		{name: "unknown fallback", layout: "%Y/%m/%d", want: "YYYY/MM/DD"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pgDateLayout(tt.layout); got != tt.want {
				t.Fatalf("pgDateLayout(%q) = %q, want %q", tt.layout, got, tt.want)
			}
		})
	}
}

func TestDateFromUnix(t *testing.T) {
	tests := []struct {
		name   string
		d      Dialect
		column string
		layout string
		want   string
	}{
		{
			name: "mysql day", d: mysqlDialect{}, column: "created_time", layout: "%Y-%m-%d",
			want: "DATE_FORMAT(FROM_UNIXTIME(`created_time`), '%Y-%m-%d')",
		},
		{
			name: "mysql week", d: mysqlDialect{}, column: "created_time", layout: "%x-W%v",
			want: "DATE_FORMAT(FROM_UNIXTIME(`created_time`), '%x-W%v')",
		},
		{
			name: "postgres day", d: postgresDialect{}, column: "created_time", layout: "%Y-%m-%d",
			want: `to_char(to_timestamp("created_time"), 'YYYY-MM-DD')`,
		},
		{
			name: "postgres month", d: postgresDialect{}, column: "created_time", layout: "%Y-%m",
			want: `to_char(to_timestamp("created_time"), 'YYYY-MM')`,
		},
		{
			name: "postgres second", d: postgresDialect{}, column: "created_time", layout: "%Y-%m-%d %H:%i:%s",
			want: `to_char(to_timestamp("created_time"), 'YYYY-MM-DD HH24:MI:SS')`,
		},
		{
			name: "postgres week", d: postgresDialect{}, column: "created_time", layout: "%x-W%v",
			want: `to_char(to_timestamp("created_time"), 'IYYY-"W"IW')`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.d.DateFromUnix(tt.column, tt.layout); got != tt.want {
				t.Fatalf("DateFromUnix(%q, %q) = %q, want %q", tt.column, tt.layout, got, tt.want)
			}
		})
	}
}
