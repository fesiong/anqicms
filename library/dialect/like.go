package dialect

import (
	"strings"

	"gorm.io/gorm"
)

// Like rewrites a SQL fragment so its LIKE predicates behave identically on
// both engines: MySQL's default collations are case-insensitive, while
// PostgreSQL's LIKE is case-sensitive, so the PostgreSQL branch emits ILIKE.
//
// On MySQL the fragment is returned byte-for-byte unchanged (R1 zero drift).
// On PostgreSQL backtick-quoted identifiers are rewritten to double quotes
// (same as Q) and every LIKE keyword outside quoted literals/identifiers is
// replaced with ILIKE. NOT LIKE becomes NOT ILIKE automatically.
func Like(db *gorm.DB, fragment string) string {
	if Of(db).Kind() != Postgres {
		return fragment
	}
	return RewriteLikeKeyword(RewriteBackticks(fragment))
}

// RewriteLikeKeyword converts LIKE keywords to ILIKE outside single-quoted
// string literals and double-quoted identifiers. A keyword is only replaced
// when it stands as a whole word, so identifiers like "likely" are untouched.
func RewriteLikeKeyword(fragment string) string {
	if !strings.Contains(strings.ToLower(fragment), "like") {
		return fragment
	}
	var b strings.Builder
	b.Grow(len(fragment) + 8)
	for i := 0; i < len(fragment); {
		c := fragment[i]
		switch c {
		case '\'':
			start := i
			i++
			for i < len(fragment) {
				if fragment[i] == '\\' && i+1 < len(fragment) {
					i += 2
					continue
				}
				if fragment[i] == '\'' {
					if i+1 < len(fragment) && fragment[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			b.WriteString(fragment[start:i])
			continue
		case '"':
			start := i
			i++
			for i < len(fragment) {
				if fragment[i] == '"' {
					if i+1 < len(fragment) && fragment[i+1] == '"' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			b.WriteString(fragment[start:i])
			continue
		}
		if (c == 'l' || c == 'L') && i+4 <= len(fragment) && strings.EqualFold(fragment[i:i+4], "like") {
			prevWord := i > 0 && isWordByte(fragment[i-1])
			nextWord := i+4 < len(fragment) && isWordByte(fragment[i+4])
			if !prevWord && !nextWord {
				b.WriteString("ILIKE")
				i += 4
				continue
			}
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

func isWordByte(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}
