package provider

import (
	"archive/zip"
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
)

// V2 备份格式：
//
//	manifest.json           备份元数据（源引擎、版本、表/列结构、行数、文件 sha256）
//	data/0001.ndjson        每张表一个流式文件，每行是列顺序对应的 JSON 数组
//	template/, static/      模板与静态文件（沿用旧格式）
//
// 行数据不依赖 MySQL/PostgreSQL 方言，恢复时按目标库当前表结构写回；
// 旧版 database.sql（.zip 或纯 .sql）仍走原 RestoreSQL 路径，且只允许同引擎恢复。
const (
	backupFormatV2       = "anqicms-backup-v2"
	backupFormatVersion  = 2
	backupManifestEntry  = "manifest.json"
	backupDataFileRegexp = `^data/[0-9]+\.ndjson$`
	backupMaxRecordBytes = 64 << 20
	backupBatchRows      = 500
	backupBatchBytes     = 4 << 20
	backupSniffBytes     = 1 << 20
)

var (
	backupDataFileRE         = regexp.MustCompile(backupDataFileRegexp)
	backupMySQLCreateTableRE = regexp.MustCompile("(?i)create\\s+table\\s+(?:if\\s+not\\s+exists\\s+)?`")
	backupPGDumpRE           = regexp.MustCompile(`(?i)create\s+table\s+(?:if\s+not\s+exists\s+)?\"|drop\s+table\s+if\s+exists\s+\"|setval\s*\(|pg_catalog|alter\s+table\s+only`)
	backupMySQLDumpOptionRE  = regexp.MustCompile(`(?i)engine\s*=\s*(?:innodb|myisam)`)
)

// detectLegacySQLEngine 只读取旧备份 SQL 开头片段判断来源引擎。
// 空文件或无法识别时返回空字符串，由调用方保持旧版行为。
func detectLegacySQLEngine(r io.Reader) (dialect.Kind, error) {
	data, err := io.ReadAll(io.LimitReader(r, backupSniffBytes))
	if err != nil {
		return "", err
	}
	s := string(data)
	if s == "" {
		return "", nil
	}
	if backupMySQLCreateTableRE.MatchString(s) || backupMySQLDumpOptionRE.MatchString(s) {
		return dialect.MySQL, nil
	}
	if backupPGDumpRE.MatchString(s) {
		return dialect.Postgres, nil
	}
	return "", nil
}

type backupV2Manifest struct {
	Format     string          `json:"format"`
	Version    int             `json:"version"`
	Engine     string          `json:"engine"`
	AppVersion string          `json:"app_version"`
	CreatedAt  int64           `json:"created_at"`
	Tables     []backupV2Table `json:"tables"`
}

type backupV2Table struct {
	Name    string           `json:"name"`
	Columns []backupV2Column `json:"columns"`
	Rows    int64            `json:"rows"`
	File    string           `json:"file"`
	SHA256  string           `json:"sha256"`
}

type backupV2Column struct {
	Name          string `json:"name"`
	Type          string `json:"type"`
	Kind          string `json:"kind"`
	Nullable      bool   `json:"nullable,omitempty"`
	PrimaryKey    bool   `json:"primary_key,omitempty"`
	AutoIncrement bool   `json:"auto_increment,omitempty"`
	Length        int64  `json:"length,omitempty"`
	Precision     int64  `json:"precision,omitempty"`
	Scale         int64  `json:"scale,omitempty"`
}

func backupEngineName(db *gorm.DB) string {
	return string(dialect.Of(db).Kind())
}

func parseBackupEngine(engine string) (dialect.Kind, error) {
	switch strings.ToLower(strings.TrimSpace(engine)) {
	case string(dialect.MySQL):
		return dialect.MySQL, nil
	case string(dialect.Postgres):
		return dialect.Postgres, nil
	default:
		return "", fmt.Errorf("unsupported backup engine %q", engine)
	}
}

// backupColumnKind 把数据库原始类型归一到备份格式的少量逻辑类型。
// 两侧驱动返回的类型名大小写不同（MySQL: bigint/longtext；pg 的 udt_name: int8/text），
// 这里只按逻辑语义归类，不保存方言 DDL。
func backupColumnKind(typeName string) string {
	t := strings.ToUpper(strings.TrimSpace(typeName))
	switch {
	case strings.Contains(t, "BOOL"):
		return "bool"
	case strings.Contains(t, "INT") || strings.Contains(t, "SERIAL") || t == "YEAR":
		return "int"
	case strings.Contains(t, "DECIMAL") || strings.Contains(t, "NUMERIC") || strings.Contains(t, "MONEY"):
		return "decimal"
	case strings.Contains(t, "FLOAT") || strings.Contains(t, "DOUBLE") || strings.Contains(t, "REAL"):
		return "float"
	case strings.Contains(t, "BYTEA") || strings.Contains(t, "BLOB") || strings.Contains(t, "BINARY"):
		return "bytes"
	case t == "DATE":
		return "date"
	case strings.Contains(t, "TIMESTAMPTZ") || strings.Contains(t, "TIMESTAMP WITH TIME ZONE"):
		return "timestamp"
	case strings.Contains(t, "DATETIME"):
		return "datetime"
	case strings.Contains(t, "TIMESTAMP"):
		return "datetime"
	case t == "TIME" || strings.HasPrefix(t, "TIME(") || strings.HasPrefix(t, "TIME "):
		return "time"
	case strings.Contains(t, "JSON"):
		return "json"
	default:
		return "string"
	}
}

func backupV2ReadColumns(db *gorm.DB, table string) ([]backupV2Column, error) {
	// 直接查 information_schema 而不是 GORM Migrator.ColumnTypes：PG 的
	// ColumnTypes 会执行 SELECT * FROM "table" LIMIT 1，在恢复流程刚
	// DROP/CREATE 表之后会撞上 pgx 的 prepared statement 缓存错误
	// "cached plan must not change result type"。
	var cols []backupV2Column
	kind := dialect.Of(db).Kind()
	if kind == dialect.Postgres {
		rows, err := db.Raw(`
			SELECT c.column_name, c.data_type, c.is_nullable,
			       COALESCE(c.character_maximum_length, 0),
			       COALESCE(c.numeric_precision, 0), COALESCE(c.numeric_scale, 0),
			       COALESCE(c.is_identity, 'NO'), COALESCE(c.column_default, ''),
			       EXISTS (
			           SELECT 1 FROM information_schema.table_constraints tc
			           JOIN information_schema.key_column_usage kcu
			             ON tc.constraint_name = kcu.constraint_name
			            AND tc.table_schema = kcu.table_schema
			           WHERE tc.constraint_type = 'PRIMARY KEY'
			             AND tc.table_schema = c.table_schema
			             AND tc.table_name = c.table_name
			             AND kcu.column_name = c.column_name
			       )
			FROM information_schema.columns c
			WHERE c.table_schema = current_schema() AND c.table_name = ?
			ORDER BY c.ordinal_position
		`, table).Rows()
		if err != nil {
			return nil, fmt.Errorf("read columns for %s: %w", table, err)
		}
		defer rows.Close()
		for rows.Next() {
			var name, dataType, nullable, identity, defaultValue string
			var length, precision, scale int64
			var pk bool
			if err := rows.Scan(&name, &dataType, &nullable, &length, &precision, &scale, &identity, &defaultValue, &pk); err != nil {
				return nil, fmt.Errorf("scan columns for %s: %w", table, err)
			}
			col := backupV2Column{
				Name:       name,
				Type:       strings.ToUpper(dataType),
				Kind:       backupColumnKind(dataType),
				Nullable:   strings.EqualFold(nullable, "YES"),
				PrimaryKey: pk,
				Length:     length,
			}
			col.AutoIncrement = strings.EqualFold(identity, "YES") || strings.Contains(strings.ToLower(defaultValue), "nextval(")
			if col.Kind == "decimal" {
				col.Precision = precision
				col.Scale = scale
			}
			cols = append(cols, col)
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("iterate columns for %s: %w", table, err)
		}
	} else {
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
		for rows.Next() {
			var name, dataType, nullable, columnKey, extra string
			var length, precision, scale int64
			if err := rows.Scan(&name, &dataType, &nullable, &columnKey, &extra, &length, &precision, &scale); err != nil {
				return nil, fmt.Errorf("scan columns for %s: %w", table, err)
			}
			col := backupV2Column{
				Name:          name,
				Type:          strings.ToUpper(dataType),
				Kind:          backupColumnKind(dataType),
				Nullable:      strings.EqualFold(nullable, "YES"),
				PrimaryKey:    columnKey == "PRI",
				AutoIncrement: strings.Contains(strings.ToLower(extra), "auto_increment"),
				Length:        length,
			}
			if col.Kind == "decimal" {
				col.Precision = precision
				col.Scale = scale
			}
			cols = append(cols, col)
		}
		if err := rows.Err(); err != nil {
			return nil, fmt.Errorf("iterate columns for %s: %w", table, err)
		}
	}
	if len(cols) == 0 {
		return nil, fmt.Errorf("table %q has no columns", table)
	}
	return cols, nil
}

func (bs *BackupStatus) writeV2BackupData(zipWriter *zip.Writer, tables []string) error {
	manifest := &backupV2Manifest{
		Format:     backupFormatV2,
		Version:    backupFormatVersion,
		Engine:     backupEngineName(bs.w.DB),
		AppVersion: config.Version,
		CreatedAt:  time.Now().Unix(),
	}
	for _, table := range tables {
		if strings.Contains(table, "_logs") {
			continue
		}
		bs.advancePercent()
		bs.setMessage(bs.w.Tr("BackingUp%s", table))

		cols, err := backupV2ReadColumns(bs.w.DB, table)
		if err != nil {
			return err
		}
		fileName := fmt.Sprintf("data/%04d.ndjson", len(manifest.Tables)+1)
		entry, err := zipWriter.Create(fileName)
		if err != nil {
			return err
		}
		bw := bufio.NewWriterSize(entry, 256*1024)
		hash := sha256.New()
		writer := io.MultiWriter(bw, hash)
		enc := json.NewEncoder(writer)
		enc.SetEscapeHTML(false)
		onProgress := func() error {
			if err := bw.Flush(); err != nil {
				return err
			}
			return bs.checkDiskSpace()
		}
		rows, err := bs.dumpV2TableRows(table, cols, enc, onProgress)
		if err != nil {
			return err
		}
		if err := onProgress(); err != nil {
			return err
		}
		manifest.Tables = append(manifest.Tables, backupV2Table{
			Name:    table,
			Columns: cols,
			Rows:    rows,
			File:    fileName,
			SHA256:  hex.EncodeToString(hash.Sum(nil)),
		})
	}

	encoded, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	entry, err := zipWriter.Create(backupManifestEntry)
	if err != nil {
		return err
	}
	_, err = entry.Write(append(encoded, '\n'))
	return err
}

func (bs *BackupStatus) dumpV2TableRows(table string, cols []backupV2Column, enc *json.Encoder, onProgress func() error) (int64, error) {
	db := bs.w.DB
	d := dialect.Of(db)
	quotedCols := make([]string, len(cols))
	for i, c := range cols {
		quotedCols[i] = d.QuoteIdent(c.Name)
	}
	query := "SELECT " + strings.Join(quotedCols, ", ") + " FROM " + d.QuoteIdent(table)
	rows, err := db.Raw(query).Rows()
	if err != nil {
		return 0, fmt.Errorf("select %s: %w", table, err)
	}
	defer rows.Close()

	raw := make([]any, len(cols))
	dest := make([]any, len(cols))
	for i := range raw {
		dest[i] = &raw[i]
	}
	var count int64
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return 0, fmt.Errorf("scan %s: %w", table, err)
		}
		values := make([]any, len(cols))
		for i := range cols {
			v, err := backupCanonicalValue(raw[i], cols[i])
			if err != nil {
				return 0, fmt.Errorf("encode %s.%s: %w", table, cols[i].Name, err)
			}
			values[i] = v
		}
		if err := enc.Encode(values); err != nil {
			return 0, fmt.Errorf("write %s: %w", table, err)
		}
		count++
		if onProgress != nil && count%2000 == 0 {
			if err := onProgress(); err != nil {
				return 0, err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("iterate %s: %w", table, err)
	}
	return count, nil
}

func backupCanonicalValue(v any, col backupV2Column) (any, error) {
	if v == nil {
		return nil, nil
	}
	switch col.Kind {
	case "bytes":
		return base64.StdEncoding.EncodeToString(backupBytesValue(v)), nil
	case "bool":
		return backupBoolValue(v)
	case "int":
		return backupIntValue(v)
	case "float":
		return backupFloatValue(v)
	case "decimal":
		return backupDecimalValue(v)
	case "date", "time", "datetime", "timestamp":
		return backupTimeValue(v, col.Kind)
	case "json":
		switch x := v.(type) {
		case []byte:
			return string(x), nil
		case string:
			return x, nil
		default:
			buf, err := json.Marshal(x)
			return string(buf), err
		}
	default:
		return backupStringValue(v), nil
	}
}

func backupBytesValue(v any) []byte {
	switch x := v.(type) {
	case []byte:
		return x
	case string:
		return []byte(x)
	default:
		return []byte(fmt.Sprint(x))
	}
}

func backupBoolValue(v any) (bool, error) {
	switch x := v.(type) {
	case bool:
		return x, nil
	case int64:
		return x != 0, nil
	case uint64:
		return x != 0, nil
	case float64:
		return x != 0, nil
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i != 0, nil
		}
		f, err := x.Float64()
		if err != nil {
			return false, err
		}
		return f != 0, nil
	case []byte:
		return parseBackupBool(string(x))
	case string:
		return parseBackupBool(x)
	default:
		return false, fmt.Errorf("cannot convert %T to bool", v)
	}
}

func parseBackupBool(s string) (bool, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	switch s {
	case "1", "t", "true", "yes", "y", "on":
		return true, nil
	case "0", "f", "false", "no", "n", "off", "":
		return false, nil
	default:
		return false, fmt.Errorf("invalid bool value %q", s)
	}
}

func backupIntValue(v any) (any, error) {
	switch x := v.(type) {
	case int64:
		return x, nil
	case int32:
		return int64(x), nil
	case int16:
		return int64(x), nil
	case int8:
		return int64(x), nil
	case int:
		return int64(x), nil
	case uint64:
		return x, nil
	case uint32:
		return int64(x), nil
	case uint16:
		return int64(x), nil
	case uint8:
		return int64(x), nil
	case uint:
		return uint64(x), nil
	case float64:
		return int64(x), nil
	case bool:
		if x {
			return int64(1), nil
		}
		return int64(0), nil
	case []byte:
		return parseBackupInt(string(x))
	case string:
		return parseBackupInt(x)
	default:
		return nil, fmt.Errorf("cannot convert %T to int", v)
	}
}

func parseBackupInt(s string) (any, error) {
	s = strings.TrimSpace(s)
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return i, nil
	}
	if u, err := strconv.ParseUint(s, 10, 64); err == nil {
		return u, nil
	}
	return nil, fmt.Errorf("invalid integer value %q", s)
}

func backupFloatValue(v any) (any, error) {
	var f float64
	switch x := v.(type) {
	case float64:
		f = x
	case float32:
		f = float64(x)
	case int64:
		f = float64(x)
	case uint64:
		f = float64(x)
	case bool:
		if x {
			f = 1
		}
	case []byte:
		var err error
		f, err = strconv.ParseFloat(strings.TrimSpace(string(x)), 64)
		if err != nil {
			return nil, err
		}
	case string:
		var err error
		f, err = strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("cannot convert %T to float", v)
	}
	if math.IsNaN(f) {
		return "NaN", nil
	}
	if math.IsInf(f, 1) {
		return "Infinity", nil
	}
	if math.IsInf(f, -1) {
		return "-Infinity", nil
	}
	return f, nil
}

func backupDecimalValue(v any) (string, error) {
	switch x := v.(type) {
	case []byte:
		return strings.TrimSpace(string(x)), nil
	case string:
		return strings.TrimSpace(x), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case uint64:
		return strconv.FormatUint(x, 10), nil
	case int:
		return strconv.Itoa(x), nil
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), nil
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32), nil
	case bool:
		if x {
			return "1", nil
		}
		return "0", nil
	default:
		return "", fmt.Errorf("cannot convert %T to decimal", v)
	}
}

func backupTimeValue(v any, kind string) (any, error) {
	t, ok := v.(time.Time)
	if !ok {
		switch x := v.(type) {
		case []byte:
			return strings.TrimSpace(string(x)), nil
		case string:
			return strings.TrimSpace(x), nil
		default:
			return nil, fmt.Errorf("cannot convert %T to time", v)
		}
	}
	switch kind {
	case "date":
		return t.Format("2006-01-02"), nil
	case "time":
		return t.Format("15:04:05.999999999"), nil
	case "timestamp":
		return t.UTC().Format(time.RFC3339Nano), nil
	default:
		return t.Format("2006-01-02 15:04:05.999999999"), nil
	}
}

func backupStringValue(v any) string {
	switch x := v.(type) {
	case []byte:
		return string(x)
	case string:
		return x
	default:
		return fmt.Sprint(x)
	}
}

// restoreV2Value 把 NDJSON 中的值转换为目标数据库驱动可接受的值。
func restoreV2Value(v any, srcCol, dstCol backupV2Column, target dialect.Kind) (any, error) {
	if v == nil {
		return nil, nil
	}
	var srcBytes []byte
	if srcCol.Kind == "bytes" {
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("binary column %s expects base64 string, got %T", srcCol.Name, v)
		}
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, fmt.Errorf("decode base64 %s: %w", srcCol.Name, err)
		}
		srcBytes = b
	}
	switch dstCol.Kind {
	case "bytes":
		if srcCol.Kind == "bytes" {
			return srcBytes, nil
		}
		switch x := v.(type) {
		case string:
			return []byte(x), nil
		case []byte:
			return x, nil
		default:
			return []byte(fmt.Sprint(x)), nil
		}
	case "bool":
		if srcCol.Kind == "bytes" {
			return parseBackupBool(string(srcBytes))
		}
		return backupBoolValue(v)
	case "int":
		if srcCol.Kind == "bytes" {
			return parseBackupInt(string(srcBytes))
		}
		switch x := v.(type) {
		case json.Number:
			if i, err := x.Int64(); err == nil {
				return i, nil
			}
			if u, err := strconv.ParseUint(x.String(), 10, 64); err == nil && u <= math.MaxInt64 {
				return int64(u), nil
			}
			return x.String(), nil
		default:
			val, err := backupIntValue(v)
			if err != nil {
				return nil, err
			}
			if u, ok := val.(uint64); ok {
				if u <= math.MaxInt64 {
					return int64(u), nil
				}
				return strconv.FormatUint(u, 10), nil
			}
			return val, nil
		}
	case "float":
		if srcCol.Kind == "bytes" {
			v = string(srcBytes)
		}
		switch x := v.(type) {
		case json.Number:
			if x.String() == "NaN" {
				return math.NaN(), nil
			}
			return x.Float64()
		case string:
			switch x {
			case "NaN":
				return math.NaN(), nil
			case "Infinity":
				return math.Inf(1), nil
			case "-Infinity":
				return math.Inf(-1), nil
			}
			return strconv.ParseFloat(strings.TrimSpace(x), 64)
		default:
			return backupFloatValue(v)
		}
	case "decimal":
		if srcCol.Kind == "bytes" {
			v = string(srcBytes)
		}
		dec, err := backupDecimalValue(v)
		if err != nil {
			return nil, err
		}
		// PostgreSQL 的数值参数在扩展协议下不接受裸 string，保留精确字符串
		// 并在 SQL 占位符里包一层 CAST(? AS text)::numeric。
		if target == dialect.Postgres {
			return dec, nil
		}
		return dec, nil
	case "date", "time", "datetime", "timestamp":
		if srcCol.Kind == "bytes" {
			v = string(srcBytes)
		}
		if target != dialect.Postgres {
			// MySQL 驱动可直接把字符串交给 DATETIME/DATE/TIME 列；但从
			// PostgreSQL 备份出来的 timestamp 是 RFC3339（带 T/Z），先归一成
			// MySQL 可识别的无时区格式。
			return normalizeMySQLTemporal(v, dstCol.Kind)
		}
		return restoreV2PGTime(v, dstCol.Kind)
	case "json":
		if srcCol.Kind == "bytes" {
			return string(srcBytes), nil
		}
		return backupStringValue(v), nil
	default:
		if srcCol.Kind == "bytes" {
			return string(srcBytes), nil
		}
		return backupStringValue(v), nil
	}
}

func normalizeMySQLTemporal(v any, kind string) (string, error) {
	s := strings.TrimSpace(backupStringValue(v))
	if s == "" {
		return s, nil
	}
	parse := func(layouts ...string) (time.Time, bool) {
		for _, layout := range layouts {
			if tm, err := time.Parse(layout, s); err == nil {
				return tm, true
			}
		}
		return time.Time{}, false
	}
	switch kind {
	case "date":
		if tm, ok := parse("2006-01-02", time.RFC3339Nano, time.RFC3339); ok {
			return tm.Format("2006-01-02"), nil
		}
	case "time":
		if tm, ok := parse("15:04:05.999999999", "15:04:05"); ok {
			return tm.Format("15:04:05.999999999"), nil
		}
	case "datetime", "timestamp":
		if tm, ok := parse(time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999999Z07:00",
			"2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05"); ok {
			return tm.Format("2006-01-02 15:04:05.999999999"), nil
		}
	}
	return s, nil
}

func restoreV2PGTime(v any, kind string) (any, error) {
	s, ok := v.(string)
	if !ok {
		return v, nil
	}
	s = strings.TrimSpace(s)
	if kind == "time" {
		for _, layout := range []string{"15:04:05.999999999", "15:04:05"} {
			if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
				return t, nil
			}
		}
		return nil, fmt.Errorf("invalid time value %q", s)
	}
	if kind == "timestamp" {
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999999Z07:00"} {
			if t, err := time.Parse(layout, s); err == nil {
				return t, nil
			}
		}
		return nil, fmt.Errorf("invalid timestamp value %q", s)
	}
	layouts := []string{"2006-01-02 15:04:05.999999999", "2006-01-02 15:04:05", "2006-01-02"}
	for _, layout := range layouts {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t, nil
		}
	}
	return nil, fmt.Errorf("invalid datetime value %q", s)
}

func (bs *BackupStatus) restoreV2Zip(zr *zip.ReadCloser) error {
	manifestFile := findZipEntry(zr.File, backupManifestEntry)
	if manifestFile == nil {
		return errors.New("backup manifest.json not found")
	}
	manifest, err := readV2Manifest(manifestFile)
	if err != nil {
		bs.setMessage(err.Error())
		return err
	}
	entries, err := verifyV2BackupData(zr, manifest)
	if err != nil {
		bs.setMessage(err.Error())
		return err
	}
	if err := bs.ensureV2TargetSchema(manifest); err != nil {
		bs.setMessage(err.Error())
		return err
	}
	total := len(manifest.Tables)
	for i, table := range manifest.Tables {
		if total > 0 {
			bs.setPercent(i * 100 / total)
		}
		bs.setMessage(bs.w.Tr("RestoringData%s", table.Name))
		if err := bs.restoreV2Table(table, entries[table.File]); err != nil {
			bs.setMessage(err.Error())
			return err
		}
	}
	if total > 0 {
		bs.setPercent(99)
	}
	if err := dialect.SyncSerialSequences(bs.w.DB); err != nil {
		bs.setMessage(err.Error())
		return err
	}
	if dialect.Of(bs.w.DB).Kind() == dialect.Postgres {
		if err := bs.w.DB.Exec("ANALYZE").Error; err != nil {
			bs.setMessage(err.Error())
			return fmt.Errorf("refresh PostgreSQL statistics after restore failed: %w", err)
		}
	}
	// 数据库恢复成功后再还原模板与静态文件，避免数据失败时提前改动站点文件。
	if err := bs.restoreTemplateAndStaticFromZip(zr); err != nil {
		bs.setMessage(err.Error())
		return err
	}
	bs.setPercent(100)
	return nil
}

func findZipEntry(files []*zip.File, name string) *zip.File {
	for _, f := range files {
		if f.Name == name {
			return f
		}
	}
	return nil
}

func readV2Manifest(f *zip.File) (*backupV2Manifest, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	data, err := io.ReadAll(io.LimitReader(rc, 32<<20))
	if err != nil {
		return nil, err
	}
	var manifest backupV2Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("parse manifest.json: %w", err)
	}
	if manifest.Format != backupFormatV2 || manifest.Version != backupFormatVersion {
		return nil, fmt.Errorf("unsupported backup format %q version %d", manifest.Format, manifest.Version)
	}
	if _, err := parseBackupEngine(manifest.Engine); err != nil {
		return nil, err
	}
	seenTables := make(map[string]bool, len(manifest.Tables))
	seenFiles := make(map[string]bool, len(manifest.Tables))
	for i := range manifest.Tables {
		t := &manifest.Tables[i]
		if t.Name == "" {
			return nil, errors.New("manifest contains empty table name")
		}
		if seenTables[t.Name] {
			return nil, fmt.Errorf("manifest contains duplicate table %q", t.Name)
		}
		seenTables[t.Name] = true
		if !backupDataFileRE.MatchString(t.File) {
			return nil, fmt.Errorf("invalid data file path %q for table %s", t.File, t.Name)
		}
		if seenFiles[t.File] {
			return nil, fmt.Errorf("duplicate data file %q", t.File)
		}
		seenFiles[t.File] = true
		if len(t.Columns) == 0 {
			return nil, fmt.Errorf("table %s has no columns in manifest", t.Name)
		}
		seenCols := make(map[string]bool, len(t.Columns))
		for _, c := range t.Columns {
			if c.Name == "" {
				return nil, fmt.Errorf("table %s has empty column name", t.Name)
			}
			if seenCols[c.Name] {
				return nil, fmt.Errorf("table %s has duplicate column %q", t.Name, c.Name)
			}
			seenCols[c.Name] = true
		}
		if t.SHA256 == "" {
			return nil, fmt.Errorf("table %s has empty sha256", t.Name)
		}
		if len(t.SHA256) != sha256.Size*2 {
			return nil, fmt.Errorf("table %s has invalid sha256", t.Name)
		}
	}
	return &manifest, nil
}

// verifyV2BackupData 在修改任何数据之前校验所有数据文件存在、行数与 sha256。
// 只扫描字节，不解析 JSON，因此不会在恢复前额外占用一份数据内存。
func verifyV2BackupData(zr *zip.ReadCloser, manifest *backupV2Manifest) (map[string]*zip.File, error) {
	byName := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		if _, exists := byName[f.Name]; exists {
			if backupDataFileRE.MatchString(f.Name) {
				return nil, fmt.Errorf("zip contains duplicate data file %q", f.Name)
			}
			continue
		}
		byName[f.Name] = f
	}
	out := make(map[string]*zip.File, len(manifest.Tables))
	for _, t := range manifest.Tables {
		f, ok := byName[t.File]
		if !ok {
			return nil, fmt.Errorf("backup data file missing: %s", t.File)
		}
		out[t.File] = f
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("open backup data file %s: %w", t.File, err)
		}
		hash := sha256.New()
		buf := make([]byte, 256*1024)
		var rows int64
		for {
			n, rerr := rc.Read(buf)
			if n > 0 {
				hash.Write(buf[:n])
				rows += int64(bytes.Count(buf[:n], []byte{'\n'}))
			}
			if rerr == io.EOF {
				break
			}
			if rerr != nil {
				rc.Close()
				return nil, fmt.Errorf("read backup data file %s: %w", t.File, rerr)
			}
		}
		_ = rc.Close()
		if rows != t.Rows {
			return nil, fmt.Errorf("table %s row count mismatch: manifest=%d file=%d", t.Name, t.Rows, rows)
		}
		if got := hex.EncodeToString(hash.Sum(nil)); !strings.EqualFold(got, t.SHA256) {
			return nil, fmt.Errorf("table %s checksum mismatch", t.Name)
		}
	}
	return out, nil
}

func (bs *BackupStatus) ensureV2TargetSchema(manifest *backupV2Manifest) error {
	db := bs.w.DB
	d := dialect.Of(db)
	for _, table := range manifest.Tables {
		if !db.Migrator().HasTable(table.Name) {
			if err := db.Exec(backupCreateTableSQL(d.Kind(), table)).Error; err != nil {
				return fmt.Errorf("create target table %s: %w", table.Name, err)
			}
			continue
		}
		cols, err := backupV2ReadColumns(db, table.Name)
		if err != nil {
			return fmt.Errorf("inspect target table %s: %w", table.Name, err)
		}
		existing := make(map[string]bool, len(cols))
		for _, c := range cols {
			existing[strings.ToLower(c.Name)] = true
		}
		for _, c := range table.Columns {
			if existing[strings.ToLower(c.Name)] {
				continue
			}
			ddl := "ALTER TABLE " + d.QuoteIdent(table.Name) + " ADD COLUMN " + d.QuoteIdent(c.Name) + " " + backupColumnTypeSQL(d.Kind(), c, true)
			if err := db.Exec(ddl).Error; err != nil {
				return fmt.Errorf("add target column %s.%s: %w", table.Name, c.Name, err)
			}
		}
	}
	return nil
}

func backupCreateTableSQL(kind dialect.Kind, table backupV2Table) string {
	q := func(name string) string { return quoteBackupIdent(kind, name) }
	cols := table.Columns
	if kind == dialect.Postgres && table.Name == "archives" {
		// archives.id 在 PostgreSQL 是手工分配 ID，不能建成 BIGSERIAL
		// （与 dropManualArchiveIDIdentity / PG 迁移模型保持一致）。
		cols = append([]backupV2Column(nil), cols...)
		for i := range cols {
			if cols[i].Name == "id" {
				cols[i].AutoIncrement = false
			}
		}
	}
	defs := make([]string, 0, len(cols)+1)
	var pks []string
	for _, c := range cols {
		def := q(c.Name) + " " + backupColumnTypeSQL(kind, c, false)
		if c.PrimaryKey {
			pks = append(pks, q(c.Name))
		}
		defs = append(defs, def)
	}
	if len(pks) > 0 {
		defs = append(defs, "PRIMARY KEY ("+strings.Join(pks, ", ")+")")
	}
	return "CREATE TABLE " + q(table.Name) + " (\n  " + strings.Join(defs, ",\n  ") + "\n)"
}

func quoteBackupIdent(kind dialect.Kind, name string) string {
	if kind == dialect.Postgres {
		return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
	}
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

func backupColumnTypeSQL(kind dialect.Kind, c backupV2Column, forAdd bool) string {
	var typ string
	switch c.Kind {
	case "int":
		if c.PrimaryKey && c.AutoIncrement && !forAdd {
			if kind == dialect.Postgres {
				typ = "BIGSERIAL"
			} else {
				typ = "BIGINT NOT NULL AUTO_INCREMENT"
			}
		} else {
			typ = "BIGINT"
		}
	case "bool":
		if kind == dialect.Postgres {
			typ = "BOOLEAN"
		} else {
			typ = "TINYINT(1)"
		}
	case "float":
		if kind == dialect.Postgres {
			typ = "DOUBLE PRECISION"
		} else {
			typ = "DOUBLE"
		}
	case "decimal":
		precision, scale := c.Precision, c.Scale
		if precision <= 0 {
			precision, scale = 20, 6
		}
		if kind == dialect.Postgres {
			typ = fmt.Sprintf("NUMERIC(%d,%d)", precision, scale)
		} else {
			typ = fmt.Sprintf("DECIMAL(%d,%d)", precision, scale)
		}
	case "bytes":
		if kind == dialect.Postgres {
			typ = "BYTEA"
		} else {
			typ = "LONGBLOB"
		}
	case "date":
		typ = "DATE"
	case "time":
		typ = "TIME"
	case "datetime":
		if kind == dialect.Postgres {
			typ = "TIMESTAMP(3) WITHOUT TIME ZONE"
		} else {
			typ = "DATETIME(3)"
		}
	case "timestamp":
		if kind == dialect.Postgres {
			typ = "TIMESTAMPTZ"
		} else {
			typ = "DATETIME(3)"
		}
	case "json":
		if kind == dialect.Postgres {
			typ = "JSONB"
		} else {
			typ = "LONGTEXT"
		}
	default:
		if c.Length > 0 && c.Length <= 1000 {
			typ = fmt.Sprintf("VARCHAR(%d)", c.Length)
		} else if kind == dialect.Postgres {
			typ = "TEXT"
		} else {
			typ = "LONGTEXT"
		}
	}
	if !forAdd {
		if c.PrimaryKey && c.AutoIncrement && c.Kind == "int" {
			// auto increment/serial 列自身已带 NOT NULL 语义
			return typ
		}
		if !c.Nullable {
			typ += " NOT NULL"
		}
	}
	return typ
}

func (bs *BackupStatus) restoreV2Table(table backupV2Table, dataFile *zip.File) error {
	db := bs.w.DB
	d := dialect.Of(db)
	kind := d.Kind()
	cols, err := backupV2ReadColumns(db, table.Name)
	if err != nil {
		return fmt.Errorf("inspect target table %s: %w", table.Name, err)
	}
	targetCols := make(map[string]backupV2Column, len(cols))
	for _, c := range cols {
		targetCols[strings.ToLower(c.Name)] = c
	}
	targetKinds := make([]backupV2Column, len(table.Columns))
	quotedCols := make([]string, len(table.Columns))
	placeholders := make([]string, len(table.Columns))
	for i, c := range table.Columns {
		tc, ok := targetCols[strings.ToLower(c.Name)]
		if !ok {
			return fmt.Errorf("target table %s missing column %s", table.Name, c.Name)
		}
		targetKinds[i] = tc
		quotedCols[i] = d.QuoteIdent(c.Name)
		ph := "?"
		if kind == dialect.Postgres {
			switch tc.Kind {
			case "decimal":
				ph = "CAST(? AS text)::numeric"
			case "json":
				ph = "CAST(? AS text)::jsonb"
			}
		}
		placeholders[i] = ph
	}
	rowPlaceholder := "(" + strings.Join(placeholders, ",") + ")"
	insertPrefix := "INSERT INTO " + d.QuoteIdent(table.Name) + " (" + strings.Join(quotedCols, ",") + ") VALUES "

	if err := bs.dumper().Truncate(table.Name); err != nil {
		return fmt.Errorf("truncate target table %s: %w", table.Name, err)
	}
	rc, err := dataFile.Open()
	if err != nil {
		return fmt.Errorf("open %s: %w", table.File, err)
	}
	defer rc.Close()

	scanner := bufio.NewScanner(rc)
	scanner.Buffer(make([]byte, 64*1024), backupMaxRecordBytes)

	var (
		rows       int64
		batchRows  int
		batchBytes int
		args       []any
	)
	// 单条多行 INSERT 的占位符总数不能超过驱动上限（MySQL/PostgreSQL 均约
	// 65535），宽表时按列数收缩批量行数。
	batchRowLimit := backupBatchRows
	if n := 30000 / len(table.Columns); n < batchRowLimit {
		batchRowLimit = n
	}
	if batchRowLimit < 1 {
		batchRowLimit = 1
	}
	flush := func() error {
		if batchRows == 0 {
			return nil
		}
		var q strings.Builder
		q.WriteString(insertPrefix)
		for i := 0; i < batchRows; i++ {
			if i > 0 {
				q.WriteByte(',')
			}
			q.WriteString(rowPlaceholder)
		}
		if err := db.Exec(q.String(), args...).Error; err != nil {
			return fmt.Errorf("insert %s (rows %d-%d): %w", table.Name, rows-int64(batchRows)+1, rows, err)
		}
		batchRows = 0
		batchBytes = 0
		args = args[:0]
		return nil
	}

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			return fmt.Errorf("table %s contains empty record", table.Name)
		}
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.UseNumber()
		var values []any
		if err := dec.Decode(&values); err != nil {
			return fmt.Errorf("table %s row %d: invalid JSON: %w", table.Name, rows+1, err)
		}
		var trailing any
		if err := dec.Decode(&trailing); err != io.EOF {
			return fmt.Errorf("table %s row %d: trailing content after JSON array", table.Name, rows+1)
		}
		if len(values) != len(table.Columns) {
			return fmt.Errorf("table %s row %d: column count mismatch: got %d want %d", table.Name, rows+1, len(values), len(table.Columns))
		}
		for i, v := range values {
			converted, cerr := restoreV2Value(v, table.Columns[i], targetKinds[i], kind)
			if cerr != nil {
				return fmt.Errorf("table %s row %d column %s: %w", table.Name, rows+1, table.Columns[i].Name, cerr)
			}
			args = append(args, converted)
		}
		rows++
		batchRows++
		batchBytes += len(line)
		if batchRows >= batchRowLimit || batchBytes >= backupBatchBytes {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read %s: %w", table.File, err)
	}
	if err := flush(); err != nil {
		return err
	}
	if rows != table.Rows {
		return fmt.Errorf("table %s row count mismatch during restore: got %d want %d", table.Name, rows, table.Rows)
	}
	return nil
}
