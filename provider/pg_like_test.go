package provider

import (
	"testing"

	"kandaoni.com/anqicms/library/dialect"
)

// TestPGLIKEIsCaseInsensitive validates S5 against a real PostgreSQL:
// dialect.Like must turn LIKE into ILIKE so behaviour matches MySQL's default
// case-insensitive collation. The bare LIKE query is a reverse control: it
// proves the assertion would fail without dialect.Like.
func TestPGLIKEIsCaseInsensitive(t *testing.T) {
	cfg := pgSmokeConfigFromEnv(t)
	db, err := InitDB(cfg)
	if err != nil {
		t.Fatalf("InitDB(PG) failed: %v", err)
	}
	if err := db.Exec(`DROP TABLE IF EXISTS like_ci_probe`).Error; err != nil {
		t.Fatalf("drop probe table failed: %v", err)
	}
	if err := db.Exec(`CREATE TABLE like_ci_probe (id int primary key, name text)`).Error; err != nil {
		t.Fatalf("create probe table failed: %v", err)
	}
	defer db.Exec(`DROP TABLE IF EXISTS like_ci_probe`)
	if err := db.Exec(`INSERT INTO like_ci_probe (id, name) VALUES (1, 'AnQiCMS'), (2, 'other')`).Error; err != nil {
		t.Fatalf("seed probe table failed: %v", err)
	}

	var n int64
	if err := db.Table("like_ci_probe").Where(dialect.Like(db, "name like ?"), "%anqicms%").Count(&n).Error; err != nil {
		t.Fatalf("dialect.Like query failed: %v", err)
	}
	if n != 1 {
		t.Fatalf("dialect.Like matched %d rows, want 1 (case-insensitive search)", n)
	}

	// Reverse control: plain LIKE on PostgreSQL is case-sensitive and matches 0.
	var bare int64
	if err := db.Table("like_ci_probe").Where("name LIKE ?", "%anqicms%").Count(&bare).Error; err != nil {
		t.Fatalf("bare LIKE query failed: %v", err)
	}
	if bare != 0 {
		t.Fatalf("reverse control invalid: bare LIKE matched %d rows", bare)
	}
}

// TestPGExplainRowEstimate validates getExplainCountParams on real PostgreSQL.
// PostgreSQL's text EXPLAIN has no MySQL-style rows column; the dialect branch
// must read EXPLAIN (FORMAT JSON) Plan Rows instead of failing with a parse error.
func TestPGExplainRowEstimate(t *testing.T) {
	cfg := pgSmokeConfigFromEnv(t)
	db, err := InitDB(cfg)
	if err != nil {
		t.Fatalf("InitDB(PG) failed: %v", err)
	}
	if err := db.Exec(`DROP TABLE IF EXISTS pg_explain_probe`).Error; err != nil {
		t.Fatalf("drop probe table failed: %v", err)
	}
	if err := db.Exec(`CREATE TABLE pg_explain_probe (id int primary key, name text)`).Error; err != nil {
		t.Fatalf("create probe table failed: %v", err)
	}
	defer db.Exec(`DROP TABLE IF EXISTS pg_explain_probe`)
	if err := db.Exec(`INSERT INTO pg_explain_probe (id, name) VALUES (1, 'a'), (2, 'b'), (3, 'c')`).Error; err != nil {
		t.Fatalf("seed probe table failed: %v", err)
	}
	w := &Website{DB: db}
	n, err := w.getExplainCountParams("SELECT id FROM pg_explain_probe WHERE id > ?", 0)
	if err != nil {
		t.Fatalf("getExplainCountParams(PG) failed: %v", err)
	}
	if n <= 0 {
		t.Fatalf("getExplainCountParams(PG) = %d, want positive estimate", n)
	}
}
