package dialect

import (
	"regexp"
	"strings"
)

var (
	commentClauseRE = regexp.MustCompile(`(?is)\s+COMMENT\s+(?:'(?:\\.|''|[^'\\])*'|"(?:\\.|""|[^"\\])*")`)
	charsetClauseRE = regexp.MustCompile(`(?is)\s+(?:CHARACTER\s+SET|CHARSET)\s+[a-z0-9_]+`)
	collateClauseRE = regexp.MustCompile(`(?is)\s+COLLATE\s+[a-z0-9_]+`)
	unsignedRE      = regexp.MustCompile(`(?i)\bunsigned\b`)
	autoIncrementRE = regexp.MustCompile(`(?i)\bauto_increment\b`)
	zerofillRE      = regexp.MustCompile(`(?i)\bzerofill\b`)
	typeHeadRE      = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)\s*(\(([^)]*)\))?`)
)

// TranslateMySQLType is the exported form of translateMySQLType, for callers
// outside this package (e.g. the wrapped PostgreSQL dialector).
func TranslateMySQLType(raw string) string { return translateMySQLType(raw) }

// translateMySQLType converts a MySQL type string found in model tags / DDL
// into a PostgreSQL-compatible type string. It is a pure function: no DB, no
// global state. Unknown and already-PostgreSQL-native types pass through.
func translateMySQLType(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = commentClauseRE.ReplaceAllString(s, "")
	s = charsetClauseRE.ReplaceAllString(s, "")
	s = collateClauseRE.ReplaceAllString(s, "")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}

	m := typeHeadRE.FindStringSubmatch(s)
	if m == nil {
		return normalizeSpaceOutsideQuotes(s)
	}
	base, args, rest := m[1], m[3], s[len(m[0]):]

	// Array types such as text[] are already PostgreSQL-native; do not let
	// the "text" prefix be rewritten into something else.
	if strings.HasPrefix(strings.TrimSpace(rest), "[") {
		return normalizeSpaceOutsideQuotes(s)
	}

	canonical, mapped := mapMySQLBase(strings.ToLower(base), args, unsignedRE.MatchString(rest))
	if !mapped {
		canonical = base
		if args != "" {
			canonical += "(" + compactArgs(args) + ")"
		}
	}

	rest = unsignedRE.ReplaceAllString(rest, " ")
	rest = autoIncrementRE.ReplaceAllString(rest, " ")
	rest = zerofillRE.ReplaceAllString(rest, " ")
	rest = normalizeSpaceOutsideQuotes(rest)
	if rest == "" {
		return canonical
	}
	return canonical + " " + rest
}

func mapMySQLBase(lower, args string, unsigned bool) (string, bool) {
	switch lower {
	case "bigint":
		return "bigint", true
	case "int", "integer", "mediumint":
		// unsigned int exceeds int4 range (4.29e9 > 2.1e9).
		if unsigned {
			return "bigint", true
		}
		return "integer", true
	case "tinyint", "smallint":
		// tinyint(1) is numeric in this codebase (Go int/uint), never boolean.
		return "smallint", true
	case "decimal", "numeric", "dec", "fixed":
		if args != "" {
			return "numeric(" + compactArgs(args) + ")", true
		}
		return "numeric", true
	case "varchar", "char", "nvarchar", "nchar":
		name := lower
		switch name {
		case "nvarchar":
			name = "varchar"
		case "nchar":
			name = "char"
		}
		if args != "" {
			return name + "(" + compactArgs(args) + ")", true
		}
		return name, true
	case "text", "tinytext", "mediumtext", "longtext":
		return "text", true
	case "double":
		// "double precision" is already PostgreSQL-native and must pass
		// through; only MySQL's double(p,s) needs normalisation.
		if args != "" {
			return "double precision", true
		}
		return "", false
	default:
		return "", false
	}
}

func compactArgs(args string) string {
	parts := strings.Split(args, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, ",")
}

// normalizeSpaceOutsideQuotes collapses whitespace runs but keeps quoted
// default values byte-for-byte (e.g. DEFAULT 'a  b').
func normalizeSpaceOutsideQuotes(s string) string {
	var b strings.Builder
	inSingle, inDouble, pendingSpace := false, false, false
	flush := func() {
		if pendingSpace && b.Len() > 0 {
			b.WriteByte(' ')
		}
		pendingSpace = false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inSingle || inDouble {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
				continue
			}
			if c == '\'' && inSingle {
				if i+1 < len(s) && s[i+1] == '\'' {
					i++
					b.WriteByte(s[i])
					continue
				}
				inSingle = false
			}
			if c == '"' && inDouble {
				if i+1 < len(s) && s[i+1] == '"' {
					i++
					b.WriteByte(s[i])
					continue
				}
				inDouble = false
			}
			continue
		}
		switch c {
		case '\'':
			flush()
			inSingle = true
			b.WriteByte(c)
		case '"':
			flush()
			inDouble = true
			b.WriteByte(c)
		case ' ', '\t', '\n', '\r':
			pendingSpace = true
		default:
			flush()
			b.WriteByte(c)
		}
	}
	return strings.TrimSpace(b.String())
}

// MySQL DATE_FORMAT layouts mapped to PostgreSQL to_char layouts.
var pgDateLayouts = map[string]string{
	"%Y-%m-%d":          "YYYY-MM-DD",
	"%Y-%m":             "YYYY-MM",
	"%Y-%m-%d %H:%i:%s": "YYYY-MM-DD HH24:MI:SS",
	"%x-W%v":            `IYYY-"W"IW`,
}

// PGDateLayout converts a MySQL DATE_FORMAT layout into a PostgreSQL
// to_char layout. It is the exported form of pgDateLayout for dialect-aware
// SQL helpers living outside this package.
func PGDateLayout(layout string) string { return pgDateLayout(layout) }

// pgDateLayout converts a MySQL DATE_FORMAT layout into a to_char layout.
// Known layouts use the exact table; remaining ones get a token-by-token
// best-effort translation.
func pgDateLayout(layout string) string {
	if converted, ok := pgDateLayouts[layout]; ok {
		return converted
	}
	return strings.NewReplacer(
		"%Y", "YYYY", "%y", "YY", "%x", "IYYY",
		"%m", "MM", "%d", "DD", "%v", "IW",
		"%H", "HH24", "%h", "HH12", "%i", "MI", "%s", "SS",
		"%%", "%",
	).Replace(layout)
}
