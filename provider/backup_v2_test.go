package provider

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/library/dialect"
)

func TestDetectLegacySQLEngine(t *testing.T) {
	cases := []struct {
		name string
		sql  string
		want dialect.Kind
	}{
		{"mysql backtick ddl", "CREATE TABLE `tags` (\n  `id` bigint\n) ENGINE=InnoDB;", dialect.MySQL},
		{"mysql if not exists", "create table if not exists `settings` (`key` varchar(191));", dialect.MySQL},
		{"postgres double quote ddl", "CREATE TABLE \"tags\" (\n  \"id\" bigint\n);", dialect.Postgres},
		{"postgres drop/create", "DROP TABLE IF EXISTS \"tags\";\nCREATE TABLE \"tags\" (\"id\" bigint);", dialect.Postgres},
		{"postgres setval", "SELECT pg_catalog.setval('public.tags_id_seq', 1, true);", dialect.Postgres},
		{"empty", "", ""},
		{"unknown", "SELECT 1;", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := detectLegacySQLEngine(strings.NewReader(tc.sql))
			if err != nil {
				t.Fatalf("detectLegacySQLEngine: %v", err)
			}
			if got != tc.want {
				t.Fatalf("engine = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBackupV2ColumnKind(t *testing.T) {
	cases := map[string]string{
		"bigint":                   "int",
		"int(11)":                  "int",
		"int8":                     "int",
		"boolean":                  "bool",
		"tinyint(1)":               "int",
		"double":                   "float",
		"double precision":         "float",
		"float8":                   "float",
		"decimal(12,6)":            "decimal",
		"numeric":                  "decimal",
		"varchar(255)":             "string",
		"longtext":                 "string",
		"bytea":                    "bytes",
		"longblob":                 "bytes",
		"date":                     "date",
		"time":                     "time",
		"datetime(3)":              "datetime",
		"timestamp":                "datetime",
		"timestamptz":              "timestamp",
		"timestamp with time zone": "timestamp",
		"json":                     "json",
		"jsonb":                    "json",
	}
	for typeName, want := range cases {
		if got := backupColumnKind(typeName); got != want {
			t.Errorf("backupColumnKind(%q) = %q, want %q", typeName, got, want)
		}
	}
}

func TestBackupV2ValueRoundTrip(t *testing.T) {
	cases := []struct {
		name      string
		kind      string
		dstKind   string
		source    any
		target    dialect.Kind
		want      any
		wantBytes []byte
		wantTime  string
	}{
		{name: "int", kind: "int", dstKind: "int", source: int64(42), target: dialect.Postgres, want: int64(42)},
		{name: "uint64 max int64", kind: "int", dstKind: "int", source: `9223372036854775807`, target: dialect.Postgres, want: int64(math.MaxInt64)},
		{name: "bool from mysql int", kind: "int", dstKind: "bool", source: int64(1), target: dialect.Postgres, want: true},
		{name: "bool from json number", kind: "int", dstKind: "bool", source: "0", target: dialect.Postgres, want: false},
		{name: "int from pg bool", kind: "bool", dstKind: "int", source: false, target: dialect.MySQL, want: int64(0)},
		{name: "float", kind: "float", dstKind: "float", source: 3.14, target: dialect.Postgres, want: 3.14},
		{name: "decimal exact text", kind: "decimal", dstKind: "decimal", source: "12345.678901", target: dialect.Postgres, want: "12345.678901"},
		{name: "string special", kind: "string", dstKind: "string", source: "O'Brien \\ 路径\nsecond line\tend", target: dialect.MySQL, want: "O'Brien \\ 路径\nsecond line\tend"},
		{name: "bytes base64", kind: "bytes", dstKind: "bytes", source: base64.StdEncoding.EncodeToString([]byte{0, 1, 2, 255}), target: dialect.Postgres, wantBytes: []byte{0, 1, 2, 255}},
		{name: "date to pg", kind: "date", dstKind: "date", source: "2026-12-23", target: dialect.Postgres, wantTime: "2026-12-23T00:00:00Z"},
		{name: "datetime to pg", kind: "datetime", dstKind: "datetime", source: "2026-12-23 12:34:56.123", target: dialect.Postgres, wantTime: "2026-12-23T12:34:56.123Z"},
		{name: "datetime to mysql", kind: "datetime", dstKind: "timestamp", source: "2026-12-23 12:34:56", target: dialect.MySQL, want: "2026-12-23 12:34:56"},
		{name: "pg rfc3339 timestamp to mysql", kind: "timestamp", dstKind: "timestamp", source: "2026-12-23T04:34:56Z", target: dialect.MySQL, want: "2026-12-23 04:34:56"},
		{name: "pg timestamp with fraction to mysql", kind: "timestamp", dstKind: "datetime", source: "2026-12-23T04:34:56.123Z", target: dialect.MySQL, want: "2026-12-23 04:34:56.123"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srcCol := backupV2Column{Name: "c", Kind: tc.kind}
			dstCol := backupV2Column{Name: "c", Kind: tc.dstKind}
			got, err := restoreV2Value(tc.source, srcCol, dstCol, tc.target)
			if err != nil {
				t.Fatalf("restoreV2Value: %v", err)
			}
			if tc.wantTime != "" {
				tm, ok := got.(time.Time)
				if !ok {
					t.Fatalf("got %T, want time.Time", got)
				}
				if tm.UTC().Format(time.RFC3339Nano) != tc.wantTime {
					t.Fatalf("time = %s, want %s", tm.UTC().Format(time.RFC3339Nano), tc.wantTime)
				}
				return
			}
			if tc.wantBytes != nil {
				b, ok := got.([]byte)
				if !ok || string(b) != string(tc.wantBytes) {
					t.Fatalf("got %#v, want bytes %#v", got, tc.wantBytes)
				}
				return
			}
			if got != tc.want {
				t.Fatalf("got %#v (%T), want %#v", got, got, tc.want)
			}
		})
	}
}

func TestBackupV2CanonicalValueJSONSafe(t *testing.T) {
	// 数据库扫描出来的 []byte 文本必须转成 JSON 字符串，而不是被 encoding/json
	// 再 base64 一遍；bytes 列才显式 base64。
	textCol := backupV2Column{Name: "title", Kind: "string"}
	got, err := backupCanonicalValue([]byte("中文 <tag>"), textCol)
	if err != nil {
		t.Fatal(err)
	}
	if got != "中文 <tag>" {
		t.Fatalf("string value = %#v", got)
	}
	bytesCol := backupV2Column{Name: "blob", Kind: "bytes"}
	got, err = backupCanonicalValue([]byte{0, 255}, bytesCol)
	if err != nil {
		t.Fatal(err)
	}
	if got != base64.StdEncoding.EncodeToString([]byte{0, 255}) {
		t.Fatalf("bytes value = %#v", got)
	}
}

func buildTestV2Zip(t *testing.T, manifest backupV2Manifest, data map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "backup.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	if manifest.Format == "" {
		manifest.Format = backupFormatV2
	}
	if manifest.Version == 0 {
		manifest.Version = backupFormatVersion
	}
	if manifest.Engine == "" {
		manifest.Engine = string(dialect.MySQL)
	}
	if manifest.Tables == nil {
		manifest.Tables = []backupV2Table{}
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	w, err := zw.Create(backupManifestEntry)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	for name, content := range data {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadV2ManifestValidation(t *testing.T) {
	base := func() backupV2Manifest {
		return backupV2Manifest{
			Tables: []backupV2Table{{
				Name:    "tags",
				Columns: []backupV2Column{{Name: "id", Kind: "int"}, {Name: "title", Kind: "string"}},
				Rows:    0,
				File:    "data/0001.ndjson",
				SHA256:  strings.Repeat("0", 64),
			}},
		}
	}
	readManifest := func(t *testing.T, m backupV2Manifest) (*backupV2Manifest, error) {
		t.Helper()
		p := buildTestV2Zip(t, m, nil)
		zr, err := zip.OpenReader(p)
		if err != nil {
			t.Fatal(err)
		}
		defer zr.Close()
		f := findZipEntry(zr.File, backupManifestEntry)
		return readV2Manifest(f)
	}

	t.Run("valid", func(t *testing.T) {
		if _, err := readManifest(t, base()); err != nil {
			t.Fatalf("valid manifest rejected: %v", err)
		}
	})
	cases := []struct {
		name   string
		mutate func(*backupV2Manifest)
		want   string
	}{
		{"bad format", func(m *backupV2Manifest) { m.Format = "other" }, "unsupported backup format"},
		{"bad version", func(m *backupV2Manifest) { m.Version = 1 }, "unsupported backup format"},
		{"bad engine", func(m *backupV2Manifest) { m.Engine = "sqlite" }, "unsupported backup engine"},
		{"duplicate table", func(m *backupV2Manifest) { m.Tables = append(m.Tables, m.Tables[0]) }, "duplicate table"},
		{"path traversal", func(m *backupV2Manifest) { m.Tables[0].File = "../evil.ndjson" }, "invalid data file path"},
		{"bad extension", func(m *backupV2Manifest) { m.Tables[0].File = "data/0001.sql" }, "invalid data file path"},
		{"empty columns", func(m *backupV2Manifest) { m.Tables[0].Columns = nil }, "no columns"},
		{"duplicate column", func(m *backupV2Manifest) {
			m.Tables[0].Columns = append(m.Tables[0].Columns, m.Tables[0].Columns[0])
		}, "duplicate column"},
		{"bad sha", func(m *backupV2Manifest) { m.Tables[0].SHA256 = "xyz" }, "invalid sha256"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := base()
			tc.mutate(&m)
			_, err := readManifest(t, m)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestVerifyV2BackupData(t *testing.T) {
	data := "[1,\"hello\"]\n[2,\"world\"]\n"
	sum := sha256.Sum256([]byte(data))
	manifest := backupV2Manifest{
		Tables: []backupV2Table{{
			Name:    "tags",
			Columns: []backupV2Column{{Name: "id", Kind: "int"}, {Name: "title", Kind: "string"}},
			Rows:    2,
			File:    "data/0001.ndjson",
			SHA256:  hex.EncodeToString(sum[:]),
		}},
	}

	check := func(t *testing.T, m backupV2Manifest, files map[string]string) error {
		t.Helper()
		p := buildTestV2Zip(t, m, files)
		zr, err := zip.OpenReader(p)
		if err != nil {
			t.Fatal(err)
		}
		defer zr.Close()
		_, err = verifyV2BackupData(zr, &m)
		return err
	}

	if err := check(t, manifest, map[string]string{"data/0001.ndjson": data}); err != nil {
		t.Fatalf("valid data rejected: %v", err)
	}
	if err := check(t, manifest, map[string]string{}); err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("missing data file err = %v", err)
	}
	tampered := "[1,\"hello\"]\n[2,\"tampered\"]\n"
	if err := check(t, manifest, map[string]string{"data/0001.ndjson": tampered}); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("tampered data err = %v", err)
	}
	wrongRows := manifest
	wrongRows.Tables = append([]backupV2Table(nil), manifest.Tables...)
	wrongRows.Tables[0].Rows = 3
	if err := check(t, wrongRows, map[string]string{"data/0001.ndjson": data}); err == nil || !strings.Contains(err.Error(), "row count") {
		t.Fatalf("row mismatch err = %v", err)
	}
}

func TestBackupV2CreateTableSQL(t *testing.T) {
	manifestTable := backupV2Table{
		Name: "archives",
		Columns: []backupV2Column{
			{Name: "id", Kind: "int", PrimaryKey: true, AutoIncrement: true},
			{Name: "title", Kind: "string", Type: "VARCHAR", Length: 190, Nullable: false},
			{Name: "amount", Kind: "decimal", Precision: 18, Scale: 6, Nullable: false},
		},
	}
	pgSQL := backupCreateTableSQL(dialect.Postgres, manifestTable)
	if strings.Contains(pgSQL, "BIGSERIAL") || !strings.Contains(pgSQL, `"id" BIGINT NOT NULL`) {
		t.Errorf("PG archives DDL should keep manual bigint id, got:\n%s", pgSQL)
	}
	if !strings.Contains(pgSQL, `"title" VARCHAR(190) NOT NULL`) || !strings.Contains(pgSQL, `"amount" NUMERIC(18,6) NOT NULL`) {
		t.Errorf("PG DDL missing string/decimal types:\n%s", pgSQL)
	}
	manifestTable.Name = "tags"
	pgSQL = backupCreateTableSQL(dialect.Postgres, manifestTable)
	if !strings.Contains(pgSQL, "BIGSERIAL") {
		t.Errorf("PG auto-increment PK should be BIGSERIAL:\n%s", pgSQL)
	}
	mySQL := backupCreateTableSQL(dialect.MySQL, manifestTable)
	if !strings.Contains(mySQL, "BIGINT NOT NULL AUTO_INCREMENT") {
		t.Errorf("MySQL auto-increment PK DDL wrong:\n%s", mySQL)
	}
	if strings.Contains(mySQL, `"`) {
		t.Errorf("MySQL DDL must use backticks:\n%s", mySQL)
	}
}
