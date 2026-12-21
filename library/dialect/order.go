package dialect

import (
	"strings"

	"gorm.io/gorm"
)

// RandOrder rewrites a validated ORDER BY fragment for the target engine.
// MySQL spells random ordering as RAND(), PostgreSQL calls it RANDOM();
// MySQL order strings may also carry backtick-quoted columns from ParseOrderBy,
// which must become double-quoted identifiers on PostgreSQL. On MySQL the
// fragment is returned byte-for-byte unchanged (R1).
func RandOrder(db *gorm.DB, order string) string {
	if Of(db).Kind() != Postgres {
		return order
	}
	return ReplaceRandFunction(RewriteBackticks(order))
}

// ReplaceRandFunction converts RAND() calls to RANDOM() outside single-quoted
// string literals. Only whole-word "rand()" matches (spaces inside the parens
// are tolerated), so identifiers like "brand()" are left alone.
func ReplaceRandFunction(order string) string {
	lower := strings.ToLower(order)
	if !strings.Contains(lower, "rand") {
		return order
	}
	var b strings.Builder
	b.Grow(len(order) + 4)
	for i := 0; i < len(order); {
		c := order[i]
		if c == '\'' {
			start := i
			i++
			for i < len(order) {
				if order[i] == '\'' {
					if i+1 < len(order) && order[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			b.WriteString(order[start:i])
			continue
		}
		if (c == 'r' || c == 'R') && i+6 <= len(order) && strings.EqualFold(order[i:i+4], "rand") {
			prevWord := i > 0 && isWordByte(order[i-1])
			// skip optional spaces between rand and ()
			j := i + 4
			for j < len(order) && order[j] == ' ' {
				j++
			}
			if !prevWord && j+1 < len(order) && order[j] == '(' && order[j+1] == ')' {
				nextWord := j+2 < len(order) && isWordByte(order[j+2])
				if !nextWord {
					b.WriteString("RANDOM()")
					i = j + 2
					continue
				}
			}
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}
