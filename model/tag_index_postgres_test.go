package model

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	"gorm.io/gorm/schema"
)

// PostgreSQL counterpart of TestTagIndexesMySQL: same fixture data, same queries,
// same contract (the two directions of tag→item lookup must be index-covered and
// non-unique so legacy duplicate relations keep working).
//
// Use a disposable PostgreSQL database whose name starts with
// anqicms_tag_index_test (e.g. ANQICMS_TAG_INDEX_TEST_DSN_PG=postgres://.../anqicms_tag_index_test_pg).
func TestTagIndexesPostgres(t *testing.T) {
	dsn := os.Getenv("ANQICMS_TAG_INDEX_TEST_DSN_PG")
	if dsn == "" {
		t.Skip("set ANQICMS_TAG_INDEX_TEST_DSN_PG to an isolated PostgreSQL database")
	}
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(cfg.Database, "anqicms_tag_index_test") {
		t.Fatal("refusing non-test database: name must start with anqicms_tag_index_test")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	exec := func(query string) {
		t.Helper()
		if _, err := conn.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE TEMPORARY TABLE tag_index_articles (id BIGINT PRIMARY KEY, created_time BIGINT NOT NULL)")
	exec("CREATE INDEX ON tag_index_articles(created_time)")
	exec("CREATE TEMPORARY TABLE tag_index_relations (id SERIAL PRIMARY KEY, tag_id INT NOT NULL, item_id BIGINT NOT NULL)")
	exec("CREATE INDEX ON tag_index_relations(tag_id)")
	exec("CREATE INDEX ON tag_index_relations(item_id)")
	for base := 1; base <= 20000; base += 500 {
		var articles, relations []string
		for id := base; id < base+500; id++ {
			articles = append(articles, fmt.Sprintf("(%d,%d)", id, (id*7919)%20000))
			// Tag 1 has 18000 articles; tag 2 has only 20.
			if id <= 18000 {
				relations = append(relations, fmt.Sprintf("(1,%d)", id))
			}
			if id <= 20 {
				relations = append(relations, fmt.Sprintf("(2,%d)", id))
			}
			relations = append(relations, fmt.Sprintf("(%d,%d)", 100+id%1000, id))
		}
		exec("INSERT INTO tag_index_articles VALUES " + strings.Join(articles, ","))
		exec("INSERT INTO tag_index_relations(tag_id,item_id) VALUES " + strings.Join(relations, ","))
	}
	exec("ANALYZE tag_index_articles")
	exec("ANALYZE tag_index_relations")
	queries := []string{
		"SELECT item_id FROM tag_index_relations WHERE tag_id=2 ORDER BY item_id LIMIT 20",
		"SELECT tag_id FROM tag_index_relations WHERE item_id=10 ORDER BY tag_id",
		"SELECT a.id FROM tag_index_articles a JOIN tag_index_relations t ON a.id=t.item_id WHERE t.tag_id=1 ORDER BY a.created_time DESC,a.id DESC LIMIT 20",
		"SELECT a.id FROM tag_index_articles a JOIN tag_index_relations t ON a.id=t.item_id WHERE t.tag_id=1 ORDER BY a.created_time DESC,a.id DESC LIMIT 20 OFFSET 10000",
	}
	read := func(query string) []int64 {
		t.Helper()
		rows, err := conn.QueryContext(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return ids
	}
	plan := func(label, query string) string {
		t.Helper()
		var raw []byte
		if err := conn.QueryRowContext(ctx, "EXPLAIN (FORMAT JSON) "+query).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		explain := string(raw)
		t.Logf("%s: %s", label, explain)
		return explain
	}
	before := make([][]int64, len(queries))
	for i, q := range queries {
		before[i] = read(q)
		plan("before", q)
	}
	// Existing duplicates must not prevent adding the new indexes.
	exec("INSERT INTO tag_index_relations(tag_id,item_id) VALUES(1,20001),(1,20001)")
	s, err := schema.Parse(&TagData{}, &sync.Map{}, schema.NamingStrategy{})
	if err != nil {
		t.Fatal(err)
	}
	for _, index := range s.ParseIndexes() {
		if len(index.Fields) != 2 {
			continue
		}
		var columns []string
		for _, field := range index.Fields {
			columns = append(columns, `"`+field.DBName+`"`)
		}
		class := ""
		if index.Class == "UNIQUE" {
			class = "UNIQUE "
		}
		exec("CREATE " + class + `INDEX "` + index.Name + `" ON tag_index_relations (` + strings.Join(columns, ",") + ")")
	}
	exec("ANALYZE tag_index_relations")
	for i, q := range queries {
		if after := read(q); !reflect.DeepEqual(before[i], after) {
			t.Fatalf("query %d results changed", i)
		}
		p := plan("after", q)
		if i < 2 && !(strings.Contains(p, "Index Scan") || strings.Contains(p, "Bitmap Index Scan") || strings.Contains(p, "Index Only Scan")) {
			t.Errorf("query %d is not covered by an index", i)
		}
	}
	// A unique index would break compatibility with existing duplicate relations.
	exec("INSERT INTO tag_index_relations(tag_id,item_id) VALUES(1,1),(1,1)")
}
