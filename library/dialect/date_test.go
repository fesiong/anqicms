package dialect

import "testing"

func TestTimezoneDateExpr(t *testing.T) {
	mysqlWant := "DATE_FORMAT(TIMESTAMPADD(SECOND, a.`created_time` + (28800), '1970-01-01 00:00:00'), '%Y-%m-%d')"
	if got := TimezoneDateExpr(MySQL, "a.`created_time`", "%Y-%m-%d", 28800); got != mysqlWant {
		t.Fatalf("MySQL TimezoneDateExpr changed (R1 violation):\n got: %s\nwant: %s", got, mysqlWant)
	}
	pgWant := "to_char(to_timestamp((a.\"created_time\") + (-18000)), 'YYYY-MM')"
	if got := TimezoneDateExpr(Postgres, "a.\"created_time\"", "%Y-%m", -18000); got != pgWant {
		t.Fatalf("PostgreSQL TimezoneDateExpr mismatch:\n got: %s\nwant: %s", got, pgWant)
	}
	// Reverse control: the two engines must not silently share one spelling.
	if TimezoneDateExpr(MySQL, "x", "%Y", 0) == TimezoneDateExpr(Postgres, "x", "%Y", 0) {
		t.Fatal("MySQL and PostgreSQL TimezoneDateExpr unexpectedly identical")
	}
}
