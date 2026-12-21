package provider

import (
	"strings"
	"testing"

	"gorm.io/gorm/schema"
	"kandaoni.com/anqicms/config"
)

func TestPgDialectorDataTypeOf(t *testing.T) {
	d := pgDialector{}
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "bigint unsigned", raw: "bigint(20) unsigned", want: "bigint"},
		{name: "bigint auto increment", raw: "bigint(20) not null AUTO_INCREMENT", want: "bigint not null"},
		{name: "unsigned int widened", raw: "int(10) unsigned", want: "bigint"},
		{name: "tinyint stays numeric", raw: "tinyint(1)", want: "smallint"},
		{name: "decimal precision", raw: "decimal(12,2)", want: "numeric(12,2)"},
		{name: "varchar", raw: "varchar(190) not null", want: "varchar(190) not null"},
		{name: "text alias", raw: "longtext default null", want: "text default null"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := d.DataTypeOf(&schema.Field{DataType: schema.DataType(tt.raw)})
			if got != tt.want {
				t.Fatalf("DataTypeOf(%q) = %q, want %q", tt.raw, got, tt.want)
			}
			// Reverse control: when the MySQL spelling actually changes, it must
			// never survive verbatim. Types shared by both engines are allowed.
			if tt.raw != tt.want && got == tt.raw {
				t.Fatalf("DataTypeOf(%q) returned the untranslated MySQL string", tt.raw)
			}
		})
	}
}

func TestPgDialectorManualIDIdentity(t *testing.T) {
	d := pgDialector{}
	for _, table := range manualArchiveIDTables {
		field := &schema.Field{
			DBName:        "id",
			DataType:      schema.DataType("bigint(20) not null AUTO_INCREMENT"),
			PrimaryKey:    true,
			AutoIncrement: true,
			Schema:        &schema.Schema{Table: table},
		}
		got := strings.ToUpper(d.DataTypeOf(field))
		for _, forbidden := range []string{"AUTO_INCREMENT", "SERIAL", "IDENTITY"} {
			if strings.Contains(got, forbidden) {
				t.Fatalf("%s.id DataTypeOf = %q, must not contain %s (spec S4/R-4)", table, got, forbidden)
			}
		}
		if got != "BIGINT NOT NULL" {
			t.Fatalf("%s.id DataTypeOf = %q, want %q", table, got, "BIGINT NOT NULL")
		}
	}

	// Unrelated tables must keep ordinary auto-increment behaviour.
	other := &schema.Field{
		DBName:        "id",
		DataType:      schema.DataType("bigint(20) not null AUTO_INCREMENT"),
		PrimaryKey:    true,
		AutoIncrement: true,
		Schema:        &schema.Schema{Table: "orders"},
	}
	if got := d.DataTypeOf(other); !strings.Contains(strings.ToUpper(got), "SERIAL") {
		t.Fatalf("orders.id DataTypeOf = %q, expected serial for auto-increment PK", got)
	}
}

// TestPgDialectorBoolDefaultNormalisation guards the P0 finding where a Go
// bool field carries a numeric MySQL tag (8 models do). GORM parses the
// default as a bool, which PG rejects as `smallint ... DEFAULT false`.
func TestPgDialectorBoolDefaultNormalisation(t *testing.T) {
	for _, tt := range []struct {
		name    string
		value   bool
		wantDef string
		wantIf  int64
	}{
		{name: "false to 0", value: false, wantDef: "0", wantIf: 0},
		{name: "true to 1", value: true, wantDef: "1", wantIf: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			field := &schema.Field{
				DataType:              schema.DataType("tinyint(1) not null"),
				HasDefaultValue:       true,
				DefaultValue:          "0",
				DefaultValueInterface: tt.value,
			}
			got := translatedFieldCopy(field)
			if got.DefaultValue != tt.wantDef {
				t.Fatalf("DefaultValue = %q, want %q", got.DefaultValue, tt.wantDef)
			}
			if v, ok := got.DefaultValueInterface.(int64); !ok || v != tt.wantIf {
				t.Fatalf("DefaultValueInterface = %v (%T), want int64(%d)", got.DefaultValueInterface, got.DefaultValueInterface, tt.wantIf)
			}
			if got.DefaultValueInterface == tt.value {
				t.Fatal("bool default survived translation; PG would reject it")
			}
			// Original field must be untouched (copy semantics).
			if field.DefaultValueInterface != tt.value {
				t.Fatal("translatedFieldCopy mutated the original field")
			}
		})
	}
}

func TestPgDialectorDSN(t *testing.T) {
	cfg := &config.MysqlConfig{
		User:     "u@ser",
		Password: "p:ss",
		Host:     "db.example.com",
		Port:     5432,
		Database: "site one",
		SSLMode:  "require",
	}
	want := "postgres://u%40ser:p%3Ass@db.example.com:5432/site%20one?sslmode=require&connect_timeout=10&TimeZone=UTC"
	if got := postgresDSN(cfg, cfg.Database); got != want {
		t.Fatalf("postgresDSN() = %q, want %q", got, want)
	}

	cfg.Driver = "postgres"
	cfg.Port = 0
	cfg.SSLMode = ""
	got := postgresDSN(cfg, "postgres")
	if !strings.Contains(got, "@db.example.com:5432/postgres?sslmode=prefer&connect_timeout=10&TimeZone=UTC") {
		t.Fatalf("maintenance DSN = %q, want default port 5432 and sslmode=prefer", got)
	}
}
