package dialect

import (
	"strings"
	"testing"
)

func TestRewriteBackticks(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "simple equality",
			in:   "`id` = ?",
			want: `"id" = ?`,
		},
		{
			name: "multiple identifiers",
			in:   "`created_time` >= ? and `created_time` < ?",
			want: `"created_time" >= ? and "created_time" < ?`,
		},
		{
			name: "qualified with alias",
			in:   "archives.`id` IN (?)",
			want: `archives."id" IN (?)`,
		},
		{
			name: "function and alias",
			in:   "SUM(`amount`) as total",
			want: `SUM("amount") as total`,
		},
		{
			name: "table alias",
			in:   "`archives` as archives",
			want: `"archives" as archives`,
		},
		{
			name: "string literal untouched",
			in:   "`title` like '%`key`%'",
			want: "\"title\" like '%`key`%'",
		},
		{
			name: "escaped quote in string untouched",
			in:   "`title` = 'it''s `ok`' and `id` = ?",
			want: "\"title\" = 'it''s `ok`' and \"id\" = ?",
		},
		{
			name: "no backticks unchanged",
			in:   "id = ? AND status = 1",
			want: "id = ? AND status = 1",
		},
		{
			name: "embedded double quote doubled",
			in:   "`we\"ird` = 1",
			want: `"we""ird" = 1`,
		},
		{
			name: "unterminated backtick preserved",
			in:   "`id = 1",
			want: "`id = 1",
		},
		{
			name: "join with backticks",
			in:   "left join `archive_data` as d on archives.id=d.id",
			want: `left join "archive_data" as d on archives.id=d.id`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := RewriteBackticks(tt.in); got != tt.want {
				t.Fatalf("RewriteBackticks(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}

	// Negative control: the rewrite must actually change backtick input, and
	// must never leave a backtick-quoted identifier behind in the output.
	for _, in := range []string{"`id` = ?", "SUM(`amount`)", "a.`b` = `c`"} {
		got := RewriteBackticks(in)
		if got == in {
			t.Fatalf("reverse control: RewriteBackticks(%q) did not change the input", in)
		}
		if strings.Contains(got, "`") {
			t.Fatalf("reverse control: RewriteBackticks(%q) = %q still contains a backtick", in, got)
		}
	}
}

// TestQMySQLReturnsVerbatim is the R1 guard: on MySQL the helper must be the
// identity function so the generated SQL is byte-for-byte unchanged.
func TestQMySQLReturnsVerbatim(t *testing.T) {
	in := "`id` = ? AND `status` = 1"
	if got := Q(nil, in); got != in {
		t.Fatalf("Q(nil, %q) = %q, want verbatim (mysql default)", in, got)
	}
	// Reverse control: the PG rewrite is not the identity on the same input.
	if RewriteBackticks(in) == in {
		t.Fatal("reverse control: RewriteBackticks did not rewrite a backtick fragment")
	}
}
