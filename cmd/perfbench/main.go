// Command perfbench is the R-10 / §5 reproducible performance baseline for the
// MySQL + PostgreSQL dual-engine work. It migrates both engines with the real
// AutoMigrateDB, seeds the *same* archive rows, runs the same set of key queries
// (with dialect-aware quoting and LIKE/ILIKE), captures EXPLAIN plans, and
// compares median latencies against a configurable 20% regression threshold.
//
// It is intentionally a command (not a test) so it can be pointed at a
// dedicated benchmark environment via environment variables; the CI workflow
// calls scripts/verify_perf_baseline.sh with the MySQL 8.0 + PG16 services.
//
// Environment:
//
//	PERFBENCH_MYSQL_HOST/PORT/USER/PASSWORD/DATABASE   (default 127.0.0.1:3306)
//	PERFBENCH_PG_HOST/PORT/USER/PASSWORD/DATABASE/SSLMODE (default :5432, disable)
//	PERFBENCH_SEED_ROWS       default 5000
//	PERFBENCH_ITERATIONS      default 30
//	PERFBENCH_THRESHOLD       default 1.20
//	PERFBENCH_ENFORCE         default 1 (0 = report only, for noisy local runs)
//	PERFBENCH_OUT             path to write the JSON report (default stdout only)
//
// Both databases must be throwaway: the archives table is cleared and reseeded.
package main

import (
	stdsql "database/sql"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/provider"
)

type queryResult struct {
	Name       string  `json:"name"`
	SQL        string  `json:"sql"`
	Iterations int     `json:"iterations"`
	P50MS      float64 `json:"p50_ms"`
	P95MS      float64 `json:"p95_ms"`
	Rows       int64   `json:"rows"`
	Plan       string  `json:"plan,omitempty"`
}

type engineResult struct {
	Engine         string        `json:"engine"`
	SeedRows       int           `json:"seed_rows"`
	RoundTripP50MS float64       `json:"roundtrip_p50_ms"`
	Queries        []queryResult `json:"queries"`
}

type report struct {
	GeneratedAt string       `json:"generated_at"`
	Threshold   float64      `json:"threshold"`
	Enforce     bool         `json:"enforce"`
	SeedRows    int          `json:"seed_rows"`
	Iterations  int          `json:"iterations"`
	MySQL       engineResult `json:"mysql"`
	Postgres    engineResult `json:"postgres"`
	Comparisons []comparison `json:"comparisons"`
	Regressions []string     `json:"regressions,omitempty"`
}

type querySpec struct {
	Name string
	SQL  func(db *gorm.DB, d dialect.Dialect) (string, []any)
}

// q rewrites backtick identifiers for PostgreSQL and leaves MySQL untouched,
// so the two engines execute structurally identical SQL.
func q(db *gorm.DB, d dialect.Dialect, frag string, vars ...any) (string, []any) {
	return dialect.Q(db, frag), vars
}

var querySpecs = []querySpec{
	{Name: "list_first_screen", SQL: func(db *gorm.DB, d dialect.Dialect) (string, []any) {
		return q(db, d, "SELECT `id`,`title`,`created_time` FROM `archives` "+
			"WHERE `module_id` = ? AND `category_id` = ? ORDER BY `created_time` DESC LIMIT 20", 1, 7)
	}},
	{Name: "category_count", SQL: func(db *gorm.DB, d dialect.Dialect) (string, []any) {
		return q(db, d, "SELECT COUNT(*) FROM `archives` WHERE `module_id` = ? AND `category_id` = ?", 1, 7)
	}},
	{Name: "detail_by_id", SQL: func(db *gorm.DB, d dialect.Dialect) (string, []any) {
		return q(db, d, "SELECT `id`,`title`,`description` FROM `archives` WHERE `id` = ?", 4321)
	}},
	{Name: "title_search", SQL: func(db *gorm.DB, d dialect.Dialect) (string, []any) {
		return q(db, d, "SELECT `id` FROM `archives` WHERE "+d.Like("`title`")+" LIMIT 20", "%keyword7%")
	}},
	{Name: "admin_list_offset", SQL: func(db *gorm.DB, d dialect.Dialect) (string, []any) {
		return q(db, d, "SELECT `id`,`title` FROM `archives` ORDER BY `created_time` DESC LIMIT 20 OFFSET ?", 200)
	}},
	{Name: "views_top", SQL: func(db *gorm.DB, d dialect.Dialect) (string, []any) {
		return q(db, d, "SELECT `id`,`title` FROM `archives` ORDER BY `views` DESC LIMIT 20")
	}},
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) int {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		panic(fmt.Sprintf("%s must be a positive int, got %q", key, v))
	}
	return n
}

func envFloat(key string, fallback float64) float64 {
	v := os.Getenv(key)
	if v == "" {
		return fallback
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f <= 0 {
		panic(fmt.Sprintf("%s must be a positive number, got %q", key, v))
	}
	return f
}

func mysqlConfig() *config.MysqlConfig {
	return &config.MysqlConfig{
		Driver:   "mysql",
		Host:     env("PERFBENCH_MYSQL_HOST", "127.0.0.1"),
		Port:     envInt("PERFBENCH_MYSQL_PORT", 3306),
		User:     env("PERFBENCH_MYSQL_USER", "root"),
		Password: os.Getenv("PERFBENCH_MYSQL_PASSWORD"),
		Database: env("PERFBENCH_MYSQL_DATABASE", "anqicms_perf_mysql"),
	}
}

func pgConfig() *config.MysqlConfig {
	return &config.MysqlConfig{
		Driver:   "postgres",
		SSLMode:  env("PERFBENCH_PG_SSLMODE", "disable"),
		Host:     env("PERFBENCH_PG_HOST", "127.0.0.1"),
		Port:     envInt("PERFBENCH_PG_PORT", 5432),
		User:     env("PERFBENCH_PG_USER", "postgres"),
		Password: os.Getenv("PERFBENCH_PG_PASSWORD"),
		Database: env("PERFBENCH_PG_DATABASE", "anqicms_perf_pg"),
	}
}

func seedArchives(db *gorm.DB, d dialect.Dialect, rows int) error {
	if err := db.Exec("DELETE FROM " + d.QuoteIdent("archives")).Error; err != nil {
		return fmt.Errorf("clear archives: %w", err)
	}
	cols := []string{"id", "title", "category_id", "module_id", "created_time",
		"updated_time", "url_token", "views", "sort"}
	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = d.QuoteIdent(c)
	}
	prefix := "INSERT INTO " + d.QuoteIdent("archives") + " (" + strings.Join(quoted, ",") + ") VALUES "
	const batch = 200
	const baseTime = 1700000000
	for start := 1; start <= rows; start += batch {
		end := start + batch - 1
		if end > rows {
			end = rows
		}
		var sb strings.Builder
		sb.WriteString(prefix)
		args := make([]any, 0, (end-start+1)*len(cols))
		for i := start; i <= end; i++ {
			if i > start {
				sb.WriteString(",")
			}
			sb.WriteString("(?,?,?,?,?,?,?,?,?)")
			args = append(args,
				i,
				fmt.Sprintf("性能测试文档 %d keyword%d", i, i%50),
				i%20+1,
				1,
				baseTime+i,
				baseTime+i,
				fmt.Sprintf("perf-%d", i),
				i%1000,
				i%97,
			)
		}
		if err := db.Exec(sb.String(), args...).Error; err != nil {
			return fmt.Errorf("seed archives %d..%d: %w", start, end, err)
		}
	}
	// Freshly seeded tables have no statistics; without this the PG planner
	// estimated 148 rows for a 5000-row table and picked a Sort over an index
	// scan, making the baseline measure stale stats instead of the schema.
	analyze := "ANALYZE TABLE " + d.QuoteIdent("archives")
	if d.Kind() == dialect.Postgres {
		analyze = "ANALYZE " + d.QuoteIdent("archives")
	}
	if err := db.Exec(analyze).Error; err != nil {
		return fmt.Errorf("analyze archives: %w", err)
	}
	return nil
}

// executeOne runs the query and drains the result set; the timing therefore
// covers the server-side plan plus fetching rows, measured identically for both
// engines (no result-column scanning, which would bias toward driver details).
func executeOne(db *gorm.DB, sql string, vars []any) (int64, error) {
	rows, err := db.Raw(sql, vars...).Rows()
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var n int64
	for rows.Next() {
		n++
	}
	if err := rows.Err(); err != nil {
		return n, err
	}
	return n, rows.Close()
}

func explain(db *gorm.DB, d dialect.Dialect, sql string, vars []any) string {
	prefix := "EXPLAIN "
	if d.Kind() == dialect.Postgres {
		prefix = "EXPLAIN (ANALYZE, BUFFERS, FORMAT TEXT) "
	}
	rows, err := db.Raw(prefix+sql, vars...).Rows()
	if err != nil {
		return "explain unavailable: " + err.Error()
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return "explain columns failed: " + err.Error()
	}
	// MySQL EXPLAIN returns 10 columns; PG FORMAT TEXT returns one. Scanning
	// every column as a nullable string works for both without hardcoding.
	vals := make([]stdsql.NullString, len(cols))
	ptrs := make([]any, len(cols))
	for i := range vals {
		ptrs[i] = &vals[i]
	}
	var lines []string
	for rows.Next() {
		if err := rows.Scan(ptrs...); err != nil {
			return "explain scan failed: " + err.Error()
		}
		var parts []string
		for i, v := range vals {
			if v.Valid {
				parts = append(parts, cols[i]+"="+v.String)
			}
		}
		lines = append(lines, strings.Join(parts, " | "))
	}
	return strings.Join(lines, "\n")
}

// measureRoundTrip measures the fixed per-query cost of the driver + transport
// so the threshold can compare server work instead of network hops.
func measureRoundTrip(db *gorm.DB, iterations int) (float64, error) {
	const sqlStr = "SELECT 1"
	for i := 0; i < 5; i++ {
		if _, err := executeOne(db, sqlStr, nil); err != nil {
			return 0, err
		}
	}
	samples := make([]float64, 0, iterations)
	for i := 0; i < iterations; i++ {
		start := time.Now()
		if _, err := executeOne(db, sqlStr, nil); err != nil {
			return 0, err
		}
		samples = append(samples, float64(time.Since(start).Nanoseconds())/1e6)
	}
	sort.Float64s(samples)
	return percentile(samples, 0.50), nil
}

func percentile(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(float64(len(sorted)-1) * p)
	return sorted[idx]
}

func runEngine(db *gorm.DB, d dialect.Dialect, rows, iterations int) (engineResult, error) {
	if err := provider.AutoMigrateDB(db, true); err != nil {
		return engineResult{}, fmt.Errorf("AutoMigrateDB: %w", err)
	}
	if err := seedArchives(db, d, rows); err != nil {
		return engineResult{}, err
	}
	roundTrip, err := measureRoundTrip(db, iterations)
	if err != nil {
		return engineResult{}, fmt.Errorf("round-trip baseline: %w", err)
	}
	out := engineResult{Engine: string(d.Kind()), SeedRows: rows, RoundTripP50MS: roundTrip}
	for _, spec := range querySpecs {
		sql, vars := spec.SQL(db, d)
		for i := 0; i < 5; i++ {
			if _, err := executeOne(db, sql, vars); err != nil {
				return out, fmt.Errorf("%s warmup: %w", spec.Name, err)
			}
		}
		samples := make([]float64, 0, iterations)
		var rowCount int64
		for i := 0; i < iterations; i++ {
			start := time.Now()
			n, err := executeOne(db, sql, vars)
			elapsed := float64(time.Since(start).Nanoseconds()) / 1e6
			if err != nil {
				return out, fmt.Errorf("%s iteration %d: %w", spec.Name, i, err)
			}
			rowCount = n
			samples = append(samples, elapsed)
		}
		sort.Float64s(samples)
		out.Queries = append(out.Queries, queryResult{
			Name: spec.Name, SQL: sql, Iterations: iterations,
			P50MS: percentile(samples, 0.50), P95MS: percentile(samples, 0.95),
			Rows: rowCount, Plan: explain(db, d, sql, vars),
		})
	}
	return out, nil
}

// cleanup drops the one-time databases created for this run. PostgreSQL cannot
// drop the database it is connected to, so it reconnects to the maintenance DB.
func cleanup(cfg *config.MysqlConfig, db *gorm.DB) {
	if cfg.Driver != "postgres" {
		// MySQL permits dropping the currently selected database.
		if err := dialect.Of(db).DropDatabase(db, cfg.Database); err != nil {
			fmt.Fprintf(os.Stderr, "perfbench: cleanup drop %s: %v\n", cfg.Database, err)
		}
	}
	if sqlDB, err := db.DB(); err == nil {
		_ = sqlDB.Close()
	}
	if cfg.Driver != "postgres" {
		return
	}
	maintenance := *cfg
	maintenance.Database = "postgres"
	target, err := provider.InitDB(&maintenance)
	if err != nil {
		fmt.Fprintf(os.Stderr, "perfbench: cleanup connection: %v\n", err)
		return
	}
	defer func() {
		if sqlDB, err := target.DB(); err == nil {
			_ = sqlDB.Close()
		}
	}()
	if err := dialect.Of(target).DropDatabase(target, cfg.Database); err != nil {
		fmt.Fprintf(os.Stderr, "perfbench: cleanup drop %s: %v\n", cfg.Database, err)
	}
}

func main() {
	rows := envInt("PERFBENCH_SEED_ROWS", 5000)
	iterations := envInt("PERFBENCH_ITERATIONS", 30)
	threshold := envFloat("PERFBENCH_THRESHOLD", 1.20)
	enforce := env("PERFBENCH_ENFORCE", "1") != "0"

	mcfg, pcfg := mysqlConfig(), pgConfig()
	mysqlDB, err := provider.InitDB(mcfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "perfbench: mysql InitDB: %v\n", err)
		os.Exit(2)
	}
	pgDB, err := provider.InitDB(pcfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "perfbench: postgres InitDB: %v\n", err)
		os.Exit(2)
	}
	mysqlResult, err := runEngine(mysqlDB, dialect.Of(mysqlDB), rows, iterations)
	if err != nil {
		fmt.Fprintf(os.Stderr, "perfbench: MySQL run: %v\n", err)
		os.Exit(2)
	}
	pgResult, err := runEngine(pgDB, dialect.Of(pgDB), rows, iterations)
	if err != nil {
		fmt.Fprintf(os.Stderr, "perfbench: PostgreSQL run: %v\n", err)
		os.Exit(2)
	}
	comparisons, regressions := compareRuns(mysqlResult, pgResult, threshold)
	r := report{
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Threshold:   threshold, Enforce: enforce,
		SeedRows: rows, Iterations: iterations,
		MySQL: mysqlResult, Postgres: pgResult,
		Comparisons: comparisons, Regressions: regressions,
	}
	encoded, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		panic(err)
	}
	if out := os.Getenv("PERFBENCH_OUT"); out != "" {
		if err := os.WriteFile(out, encoded, 0o644); err != nil {
			fmt.Fprintf(os.Stderr, "perfbench: write report: %v\n", err)
			os.Exit(2)
		}
	}
	for _, c := range comparisons {
		fmt.Printf("%-22s mysql %8.3fms  pg %8.3fms  adjusted %5.2fx (raw %5.2fx)  %s\n",
			c.Name, c.MySQLP50, c.PGP50, c.Ratio, c.RawRatio,
			map[bool]string{true: "OK", false: "REGRESSION"}[c.Passed])
	}
	fmt.Printf("perfbench: %d rows x %d iterations, threshold %.2fx, round-trip mysql %.3fms / pg %.3fms, regressions %d\n",
		rows, iterations, threshold, mysqlResult.RoundTripP50MS, pgResult.RoundTripP50MS, len(regressions))
	for _, msg := range regressions {
		fmt.Fprintln(os.Stderr, "  - "+msg)
	}
	if env("PERFBENCH_CLEANUP", "0") == "1" {
		cleanup(mcfg, mysqlDB)
		cleanup(pcfg, pgDB)
		fmt.Println("perfbench: one-time databases dropped")
	}
	if len(regressions) > 0 && enforce {
		os.Exit(1)
	}
}
