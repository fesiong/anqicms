package provider

import (
	"reflect"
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
		{name: "text alias strips default null", raw: "longtext default null", want: "text"},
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

// TestPgDialectorBoolFieldMapsToBoolean guards the P0/P2 finding where 14 Go
// bool fields carry a MySQL `tinyint(1)` tag (8 model files). GORM derives
// DEFAULT and parameter binding from the Go type, so the column must map to
// PostgreSQL boolean (smallint would reject both DEFAULT false and bool args).
// Non-bool tinyint fields must still map to smallint.
func TestPgDialectorBoolFieldMapsToBoolean(t *testing.T) {
	boolType := reflect.TypeOf(false)
	intType := reflect.TypeOf(uint(0))
	d := pgDialector{}

	for _, tt := range []struct {
		name      string
		value     bool
		fieldType reflect.Type
	}{
		{name: "bool default false", value: false, fieldType: boolType},
		{name: "bool default true", value: true, fieldType: boolType},
	} {
		t.Run(tt.name, func(t *testing.T) {
			field := &schema.Field{
				DataType:              schema.DataType("tinyint(1) not null"),
				FieldType:             tt.fieldType,
				HasDefaultValue:       true,
				DefaultValue:          "0",
				DefaultValueInterface: tt.value,
			}
			got := translatedFieldCopy(field)
			if got.DataType != schema.Bool {
				t.Fatalf("DataType = %q, want %q (native boolean)", got.DataType, schema.Bool)
			}
			if dt := d.DataTypeOf(field); dt != "boolean" {
				t.Fatalf("DataTypeOf = %q, want boolean", dt)
			}
			// Reverse control: must not degrade to numeric smallint.
			if d.DataTypeOf(field) == "smallint" {
				t.Fatal("bool field translated to smallint; PG DDL/DML would break")
			}
			// bool default must survive (valid for a boolean column).
			if got.DefaultValueInterface != tt.value {
				t.Fatalf("DefaultValueInterface = %v, want %v", got.DefaultValueInterface, tt.value)
			}
			// Original field must be untouched (copy semantics).
			if field.DataType != schema.DataType("tinyint(1) not null") {
				t.Fatal("translatedFieldCopy mutated the original field")
			}
		})
	}

	// Negative control: a uint field with tinyint(1) must stay numeric smallint.
	numField := &schema.Field{DataType: schema.DataType("tinyint(1) not null"), FieldType: intType}
	if got := d.DataTypeOf(numField); got != "smallint not null" {
		t.Fatalf("uint tinyint(1) DataTypeOf = %q, want smallint not null", got)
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
