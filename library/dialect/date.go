package dialect

import (
	"fmt"
	"strings"
)

// TimezoneDateExpr builds the SQL expression that formats a Unix-seconds SQL
// expression into a date string using a fixed UTC offset (seconds east of UTC)
// instead of the database session timezone.
//
// MySQL keeps the historical TIMESTAMPADD + DATE_FORMAT spelling byte-for-byte
// (R1). PostgreSQL uses to_char(to_timestamp(epoch + offset), layout); the PG
// connection pins TimeZone=UTC so the resulting wall-clock time equals the
// offset time.
//
// mysqlLayout is a MySQL DATE_FORMAT layout such as "%Y-%m-%d".
func TimezoneDateExpr(kind Kind, expr, mysqlLayout string, offset int) string {
	if kind == Postgres {
		layout := strings.ReplaceAll(pgDateLayout(mysqlLayout), "'", "''")
		return fmt.Sprintf("to_char(to_timestamp((%s) + (%d)), '%s')", expr, offset, layout)
	}
	return fmt.Sprintf("DATE_FORMAT(TIMESTAMPADD(SECOND, %s + (%d), '1970-01-01 00:00:00'), '%s')",
		expr, offset, mysqlLayout)
}
