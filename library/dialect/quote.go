package dialect

import (
	"strings"

	"gorm.io/gorm"
)

// Q rewrites a SQL fragment written with MySQL backtick-quoted identifiers
// into the identifier quoting style of db's dialect.
//
// On MySQL the fragment is returned byte-for-byte unchanged so the generated
// SQL stays identical to the historical statements (R1 zero drift). On
// PostgreSQL every backtick-quoted identifier becomes a double-quoted
// identifier, while single-quoted string literals are copied untouched.
//
// It is the mechanical-migration helper used by the P3 backtick sweep: call
// sites keep their SQL readable in the MySQL spelling and the dialect decides
// the actual quoting. New code should prefer structured GORM APIs or
// d.QuoteIdent for simple identifiers.
func Q(db *gorm.DB, fragment string) string {
	if Of(db).Kind() != Postgres {
		return fragment
	}
	return RewriteBackticks(fragment)
}

// RewriteBackticks converts MySQL backtick-quoted identifiers to
// PostgreSQL double-quoted identifiers. It is exported for table-driven tests
// and for callers that already know the target dialect is PostgreSQL.
//
// Rules:
//   - single-quoted string literals ('...') are copied verbatim, including
//     doubled ” and backslash escapes;
//   - an embedded double quote inside an identifier is doubled ("a""b");
//   - an unterminated backtick is copied as-is (never drops characters).
func RewriteBackticks(fragment string) string {
	if !strings.ContainsRune(fragment, '`') {
		return fragment
	}
	var b strings.Builder
	b.Grow(len(fragment) + 8)
	inString := false
	for i := 0; i < len(fragment); i++ {
		c := fragment[i]
		if inString {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(fragment) {
				i++
				b.WriteByte(fragment[i])
				continue
			}
			if c == '\'' {
				if i+1 < len(fragment) && fragment[i+1] == '\'' {
					i++
					b.WriteByte(fragment[i])
					continue
				}
				inString = false
			}
			continue
		}
		switch c {
		case '\'':
			inString = true
			b.WriteByte(c)
		case '`':
			// Find the closing backtick; a doubled backtick is an escaped one.
			var ident strings.Builder
			j := i + 1
			closed := false
			for j < len(fragment) {
				if fragment[j] == '`' {
					if j+1 < len(fragment) && fragment[j+1] == '`' {
						ident.WriteByte('`')
						j += 2
						continue
					}
					closed = true
					j++
					break
				}
				ident.WriteByte(fragment[j])
				j++
			}
			if !closed {
				b.WriteByte(c)
				continue
			}
			b.WriteByte('"')
			b.WriteString(strings.ReplaceAll(ident.String(), `"`, `""`))
			b.WriteByte('"')
			i = j - 1
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// QIdent is a nil-safe shorthand for Of(db).QuoteIdent(name). It exists so
// call sites that only have a *gorm.DB can quote a bare identifier without
// repeating the dialect lookup.
func QIdent(db *gorm.DB, name string) string {
	return Of(db).QuoteIdent(name)
}
