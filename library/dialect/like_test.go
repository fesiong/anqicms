package dialect

import (
	"strings"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestRewriteLikeKeyword(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"simple lower", `"title" like ?`, `"title" ILIKE ?`},
		{"simple upper", "name LIKE ?", "name ILIKE ?"},
		{"not like", "name NOT LIKE ?", "name NOT ILIKE ?"},
		{"multiple", "user_name like ? or content LIKE ?", "user_name ILIKE ? or content ILIKE ?"},
		{"string literal skipped", "content like '%like%'", "content ILIKE '%like%'"},
		{"escaped quote in literal", "content like 'a''like'", "content ILIKE 'a''like'"},
		{"identifier named like untouched", `"like" LIKE ?`, `"like" ILIKE ?`},
		{"word prefix untouched", "likely like ?", "likely ILIKE ?"},
		{"word suffix untouched", "like_count LIKE ?", "like_count ILIKE ?"},
		{"no like operator", `"id" = ?`, `"id" = ?`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RewriteLikeKeyword(tt.in); got != tt.want {
				t.Fatalf("RewriteLikeKeyword(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestLikeMySQLReturnsVerbatim(t *testing.T) {
	in := "`title` like ?"
	if got := Like(nil, in); got != in {
		t.Fatalf("Like(nil, %q) = %q, want verbatim", in, got)
	}
}

func TestLikePostgresRewrites(t *testing.T) {
	db := dryRunDB(t, postgres.New(postgres.Config{
		DSN: "host=127.0.0.1 user=u dbname=testdb sslmode=disable",
	}))
	in := "(`title` like ? OR `link` like ?)"
	want := `("title" ILIKE ? OR "link" ILIKE ?)`
	got := Like(db, in)
	if got != want {
		t.Fatalf("Like(pg, %q) = %q, want %q", in, got, want)
	}
	if got == in {
		t.Fatal("postgres rewrite must change the fragment (reverse control)")
	}
	// The rewritten predicate must also flow through GORM unchanged.
	sql := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		return tx.Table("t").Where(Like(tx, "`title` like ?"), "%x%").Find(&[]struct{}{})
	})
	if !strings.Contains(sql, `"title" ILIKE`) {
		t.Fatalf("GORM SQL did not use ILIKE: %s", sql)
	}
}
