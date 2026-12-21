package dialect

import (
	"testing"

	"gorm.io/driver/postgres"
)

func TestReplaceRandFunction(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"upper rand", "RAND()", "RANDOM()"},
		{"lower rand", "rand()", "RANDOM()"},
		{"mixed with column", "sort desc, Rand()", "sort desc, RANDOM()"},
		{"identifier prefix untouched", "brand()", "brand()"},
		{"identifier suffix untouched", "rand_x", "rand_x"},
		{"column untouched", "rand desc", "rand desc"},
		{"string literal untouched", "'RAND()'", "'RAND()'"},
		{"no rand", "id desc", "id desc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ReplaceRandFunction(tt.in); got != tt.want {
				t.Fatalf("ReplaceRandFunction(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestRandOrderMySQLReturnsVerbatim(t *testing.T) {
	in := "RAND()"
	if got := RandOrder(nil, in); got != in {
		t.Fatalf("RandOrder(nil, %q) = %q, want verbatim", in, got)
	}
	if ReplaceRandFunction(in) == in {
		t.Fatal("reverse control: ReplaceRandFunction must rewrite RAND()")
	}
}

func TestRandOrderPostgresRewritesBackticksAndRand(t *testing.T) {
	db := dryRunDB(t, postgres.New(postgres.Config{
		DSN: "host=127.0.0.1 user=u dbname=testdb sslmode=disable",
	}))
	got := RandOrder(db, "archives.`sort` desc, RAND()")
	want := `archives."sort" desc, RANDOM()`
	if got != want {
		t.Fatalf("RandOrder(pg, ...) = %q, want %q", got, want)
	}
	if RandOrder(nil, "archives.`sort` desc, RAND()") != "archives.`sort` desc, RAND()" {
		t.Fatal("RandOrder must be identity on MySQL (R1)")
	}
}
