package provider

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

func ns(s string) sql.NullString { return sql.NullString{String: s, Valid: true} }

func TestPGQuoteString(t *testing.T) {
	tests := []struct{ in, want string }{
		{"plain", "'plain'"},
		{"O'Brien", "'O''Brien'"},
		{`C:\Users\a`, `E'C:\\Users\\a'`},
		{"line1\nline2", `E'line1\nline2'`},
		{"tab\there", `E'tab\there'`},
		{"it's\\x", `E'it''s\\x'`},
	}
	for _, tc := range tests {
		if got := pgQuoteString(tc.in); got != tc.want {
			t.Errorf("pgQuoteString(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestPGSerialTypeDetection(t *testing.T) {
	nextval := ns("nextval('tags_id_seq'::regclass)")
	tests := []struct {
		typeName string
		def      sql.NullString
		want     string
		ok       bool
	}{
		{"bigint", nextval, "bigserial", true},
		{"integer", nextval, "serial", true},
		{"smallint", nextval, "smallserial", true},
		{"bigint", ns("0"), "", false},
		{"text", nextval, "", false},
		{"bigint", sql.NullString{}, "", false},
	}
	for _, tc := range tests {
		got, ok := pgSerialType(tc.typeName, tc.def)
		if ok != tc.ok || got != tc.want {
			t.Errorf("pgSerialType(%s, %v) = %q,%v want %q,%v", tc.typeName, tc.def, got, ok, tc.want, tc.ok)
		}
	}
}

// restoreSQLStream must split statements on lines ending in ";\n" (not inside
// multi-line CREATE TABLE / multi-row INSERT), report progress, flush a final
// statement without trailing newline, and stop on handler errors.
func TestRestoreSQLStreamBoundaries(t *testing.T) {
	script := "DROP TABLE IF EXISTS \"t\";\n" +
		"CREATE TABLE \"t\" (\n  \"id\" bigint,\n  \"v\" text\n);\n" +
		"INSERT INTO \"t\" (\"id\",\"v\") VALUES\n(1,'a;b'),\n(2,'c');\n"
	bs := &BackupStatus{w: &Website{}}
	var got []string
	var firsts []string
	err := bs.restoreSQLStream(strings.NewReader(script), int64(len(script)), func(stmt, firstLine string) error {
		got = append(got, strings.TrimSpace(stmt))
		firsts = append(firsts, firstLine)
		return nil
	})
	if err != nil {
		t.Fatalf("restoreSQLStream: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("statements = %d, want 3: %#v", len(got), got)
	}
	if !strings.HasPrefix(firsts[0], "DROP TABLE") || firsts[1] != "CREATE TABLE \"t\" (" || !strings.HasPrefix(firsts[2], "INSERT INTO") {
		t.Fatalf("unexpected first lines: %#v", firsts)
	}
	if bs.Percent != 100 {
		t.Fatalf("Percent = %d, want 100", bs.Percent)
	}

	// Final statement without trailing newline must still be executed.
	bs2 := &BackupStatus{w: &Website{}}
	count := 0
	if err := bs2.restoreSQLStream(strings.NewReader("INSERT INTO x VALUES (1);"), 0, func(stmt, _ string) error {
		count++
		return nil
	}); err != nil || count != 1 {
		t.Fatalf("EOF flush: count=%d err=%v", count, err)
	}

	// Handler errors must abort and propagate (used by PG restore to surface SQL failures).
	sentinel := errors.New("sentinel")
	err = bs2.restoreSQLStream(strings.NewReader("BAD;\nNEXT;\n"), 0, func(stmt, _ string) error {
		if strings.HasPrefix(stmt, "BAD") {
			return sentinel
		}
		t.Fatal("handler must stop after error")
		return nil
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("handler error = %v, want sentinel", err)
	}
}

func TestApplyDefaultMysqlConfigCopiesDriverAndSSLMode(t *testing.T) {
	old := config.Server.Mysql
	defer func() { config.Server.Mysql = old }()
	config.Server.Mysql = config.MysqlConfig{
		User: "u", Password: "p", Host: "db.internal", Port: 5432,
		Driver: "postgres", SSLMode: "disable", Database: "main",
	}

	m := config.MysqlConfig{Database: "sub", UseDefault: true}
	ApplyDefaultMysqlConfig(&m)
	if m.User != "u" || m.Password != "p" || m.Host != "db.internal" || m.Port != 5432 {
		t.Fatalf("credentials not inherited: %+v", m)
	}
	if m.Driver != "postgres" || m.SSLMode != "disable" {
		t.Fatalf("driver/sslmode not inherited: %+v", m)
	}
	if m.Database != "sub" {
		t.Fatalf("sub site database must stay independent, got %q", m.Database)
	}

	// Reverse control: use_default=false must leave the config untouched.
	raw := config.MysqlConfig{Database: "sub2", Driver: "", SSLMode: "", Host: "own"}
	ApplyDefaultMysqlConfig(&raw)
	if raw.User != "" || raw.Host != "own" || raw.Driver != "" {
		t.Fatalf("use_default=false config was modified: %+v", raw)
	}
}
