// Command schemadump 导出 MySQL 库的表结构快照（JSON），用于 R1 零漂移校验：
// 在改造前后分别跑一次 AutoMigrateDB(force=true) + InitModelData()，对比两份快照。
//
// 设计约束：本工具会被复制进改造前（main）的 checkout 里编译运行，因此不能
// import 任何双引擎改造后才存在的包（例如 library/dialect），只能用 main 里
// 已有的 provider/config API 与标准 SQL。
package main

import (
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
)

type columnRow struct {
	Table     string         `gorm:"column:table_name" json:"table"`
	Column    string         `gorm:"column:column_name" json:"column"`
	Type      string         `gorm:"column:column_type" json:"type"`
	Nullable  string         `gorm:"column:is_nullable" json:"nullable"`
	Default   sql.NullString `gorm:"column:column_default" json:"default"`
	Extra     string         `gorm:"column:extra" json:"extra"`
	Charset   sql.NullString `gorm:"column:charset" json:"charset"`
	Collation sql.NullString `gorm:"column:collation" json:"collation"`
	Comment   string         `gorm:"column:column_comment" json:"comment"`
	Key       string         `gorm:"column:column_key" json:"key"`
	MaxLen    sql.NullInt64  `gorm:"column:max_len" json:"max_len"`
}

type statRow struct {
	Table      string         `gorm:"column:table_name" json:"table"`
	IndexName  string         `gorm:"column:index_name" json:"index"`
	Seq        int            `gorm:"column:seq" json:"seq"`
	NonUnique  int            `gorm:"column:non_unique" json:"non_unique"`
	ColumnName string         `gorm:"column:column_name" json:"column"`
	SubPart    sql.NullInt64  `gorm:"column:sub_part" json:"sub_part"`
	IndexType  string         `gorm:"column:index_type" json:"index_type"`
	Collation  sql.NullString `gorm:"column:collation" json:"collation"`
}

type tableRow struct {
	Name       string         `gorm:"column:table_name" json:"name"`
	Engine     sql.NullString `gorm:"column:engine" json:"engine"`
	RowFormat  sql.NullString `gorm:"column:row_format" json:"row_format"`
	Collation  sql.NullString `gorm:"column:table_collation" json:"collation"`
	CreateOpts sql.NullString `gorm:"column:create_options" json:"create_options"`
	Comment    sql.NullString `gorm:"column:table_comment" json:"comment"`
}

type createRow struct {
	Name string `json:"name"`
	SQL  string `json:"sql"`
}

type schemaDump struct {
	Tables     []tableRow  `json:"tables"`
	Columns    []columnRow `json:"columns"`
	Statistics []statRow   `json:"statistics"`
	Create     []createRow `json:"create_tables"`
}

var safeDBName = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
var autoIncrementRe = regexp.MustCompile(` AUTO_INCREMENT=\d+`)

func main() {
	host := flag.String("host", envOr("MYSQL_HOST", "127.0.0.1"), "MySQL host")
	port := flag.Int("port", envOrInt("MYSQL_PORT", 3306), "MySQL port")
	user := flag.String("user", envOr("MYSQL_USER", "root"), "MySQL user")
	password := flag.String("password", envOr("MYSQL_PASSWORD", os.Getenv("MYSQL_ROOT_PASSWORD")), "MySQL password")
	database := flag.String("database", "", "target database (disposable; dropped when -fresh)")
	out := flag.String("out", "", "output JSON path (default stdout)")
	fresh := flag.Bool("fresh", true, "drop and recreate the target database before migrating")
	flag.Parse()

	if *database == "" {
		fmt.Fprintln(os.Stderr, "schemadump: -database is required")
		os.Exit(2)
	}
	if !safeDBName.MatchString(*database) {
		fmt.Fprintf(os.Stderr, "schemadump: unsafe database name %q\n", *database)
		os.Exit(2)
	}

	cfg := &config.MysqlConfig{
		Database: *database,
		User:     *user,
		Password: *password,
		Host:     *host,
		Port:     *port,
	}
	db, err := provider.InitDB(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "schemadump: InitDB: %v\n", err)
		os.Exit(1)
	}
	if *fresh {
		if err := db.Exec("DROP DATABASE IF EXISTS `" + *database + "`").Error; err != nil {
			fmt.Fprintf(os.Stderr, "schemadump: drop database: %v\n", err)
			os.Exit(1)
		}
		db, err = provider.InitDB(cfg)
		if err != nil {
			fmt.Fprintf(os.Stderr, "schemadump: InitDB after drop: %v\n", err)
			os.Exit(1)
		}
	}

	if err := provider.AutoMigrateDB(db, true); err != nil {
		fmt.Fprintf(os.Stderr, "schemadump: AutoMigrateDB: %v\n", err)
		os.Exit(1)
	}
	w := &provider.Website{DB: db, Mysql: cfg}
	w.InitSetting()
	w.InitModelData()

	// 重新读取结构（InitModelData 可能补建模块表/索引）。
	var tables []tableRow
	if err := db.Raw(
		"SELECT TABLE_NAME AS table_name, ENGINE AS engine, ROW_FORMAT AS row_format, " +
			"TABLE_COLLATION AS table_collation, CREATE_OPTIONS AS create_options, TABLE_COMMENT AS table_comment " +
			"FROM information_schema.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_TYPE = 'BASE TABLE' " +
			"ORDER BY TABLE_NAME").Scan(&tables).Error; err != nil {
		fmt.Fprintf(os.Stderr, "schemadump: query tables: %v\n", err)
		os.Exit(1)
	}
	var columns []columnRow
	if err := db.Raw(
		"SELECT TABLE_NAME AS table_name, COLUMN_NAME AS column_name, COLUMN_TYPE AS column_type, " +
			"IS_NULLABLE AS is_nullable, COLUMN_DEFAULT AS column_default, EXTRA AS extra, " +
			"CHARACTER_SET_NAME AS charset, COLLATION_NAME AS collation, COLUMN_COMMENT AS column_comment, " +
			"COLUMN_KEY AS column_key, CHARACTER_MAXIMUM_LENGTH AS max_len " +
			"FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = DATABASE() " +
			"ORDER BY TABLE_NAME, ORDINAL_POSITION").Scan(&columns).Error; err != nil {
		fmt.Fprintf(os.Stderr, "schemadump: query columns: %v\n", err)
		os.Exit(1)
	}
	var stats []statRow
	if err := db.Raw(
		"SELECT TABLE_NAME AS table_name, INDEX_NAME AS index_name, SEQ_IN_INDEX AS seq, " +
			"NON_UNIQUE AS non_unique, COLUMN_NAME AS column_name, SUB_PART AS sub_part, " +
			"INDEX_TYPE AS index_type, COLLATION AS collation " +
			"FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = DATABASE() " +
			"ORDER BY TABLE_NAME, INDEX_NAME, SEQ_IN_INDEX").Scan(&stats).Error; err != nil {
		fmt.Fprintf(os.Stderr, "schemadump: query statistics: %v\n", err)
		os.Exit(1)
	}
	creates := make([]createRow, 0, len(tables))
	for _, table := range tables {
		if strings.ContainsAny(table.Name, "`\x00") {
			fmt.Fprintf(os.Stderr, "schemadump: unexpected table name %q\n", table.Name)
			os.Exit(1)
		}
		row := db.Raw("SHOW CREATE TABLE `" + table.Name + "`").Row()
		var name, ddl string
		if err := row.Scan(&name, &ddl); err != nil {
			fmt.Fprintf(os.Stderr, "schemadump: SHOW CREATE TABLE %s: %v\n", table.Name, err)
			os.Exit(1)
		}
		creates = append(creates, createRow{Name: table.Name, SQL: autoIncrementRe.ReplaceAllString(ddl, "")})
	}

	dump := schemaDump{Tables: tables, Columns: columns, Statistics: stats, Create: creates}
	data, err := json.MarshalIndent(dump, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "schemadump: marshal: %v\n", err)
		os.Exit(1)
	}
	data = append(data, '\n')
	if *out == "" {
		_, _ = os.Stdout.Write(data)
		return
	}
	if err := os.WriteFile(*out, data, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "schemadump: write %s: %v\n", *out, err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "schemadump: %d tables / %d columns / %d index columns -> %s\n",
		len(tables), len(columns), len(stats), *out)
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envOrInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}
