package main

import "fmt"

// comparison is one query's PG-vs-MySQL latency ratio. Ratio > 1 means PG is
// slower; the R-10 exit criterion tolerates up to threshold (default 1.20).
//
// Ratio is computed on round-trip-adjusted p50 (query p50 minus a `SELECT 1`
// p50 measured with the same driver). Otherwise a container/NAT hop or a
// chattier driver dominates the ratio and the gate measures transport, not the
// query plan. RawRatio keeps the unmodified end-to-end number visible.
type comparison struct {
	Name       string  `json:"name"`
	MySQLP50   float64 `json:"mysql_p50_ms"`
	PGP50      float64 `json:"pg_p50_ms"`
	AdjustedMS float64 `json:"mysql_adjusted_ms"`
	PGAdjusted float64 `json:"pg_adjusted_ms"`
	Ratio      float64 `json:"ratio"`
	RawRatio   float64 `json:"raw_ratio"`
	Threshold  float64 `json:"threshold"`
	Passed     bool    `json:"passed"`
}

// compareRuns pairs queries by name and flags anything beyond the threshold.
// A missing counterpart is a harness bug, not a performance result, so it is
// reported as a regression rather than silently skipped.
func compareRuns(mysql, pg engineResult, threshold float64) ([]comparison, []string) {
	pgByName := make(map[string]queryResult, len(pg.Queries))
	for _, q := range pg.Queries {
		pgByName[q.Name] = q
	}
	var out []comparison
	var regressions []string
	for _, m := range mysql.Queries {
		p, ok := pgByName[m.Name]
		if !ok {
			regressions = append(regressions, fmt.Sprintf("%s: missing PostgreSQL result", m.Name))
			continue
		}
		if m.P50MS <= 0 {
			regressions = append(regressions, fmt.Sprintf("%s: invalid MySQL p50 %.4f", m.Name, m.P50MS))
			continue
		}
		adjusted := m.P50MS - mysql.RoundTripP50MS
		pgAdjusted := p.P50MS - pg.RoundTripP50MS
		if adjusted <= 0 {
			regressions = append(regressions, fmt.Sprintf(
				"%s: round-trip %.3fms >= query p50 %.3fms, cannot compare server work",
				m.Name, mysql.RoundTripP50MS, m.P50MS))
			continue
		}
		ratio := pgAdjusted / adjusted
		c := comparison{
			Name: m.Name, MySQLP50: m.P50MS, PGP50: p.P50MS,
			AdjustedMS: adjusted, PGAdjusted: pgAdjusted,
			Ratio: ratio, RawRatio: p.P50MS / m.P50MS,
			Threshold: threshold, Passed: ratio <= threshold,
		}
		out = append(out, c)
		if !c.Passed {
			regressions = append(regressions, fmt.Sprintf(
				"%s: PG adjusted %.3fms vs MySQL %.3fms = %.2fx > %.2fx threshold (raw %.2fx)",
				m.Name, pgAdjusted, adjusted, ratio, threshold, c.RawRatio))
		}
		if p.Rows != m.Rows {
			regressions = append(regressions, fmt.Sprintf(
				"%s: row count mismatch MySQL=%d PG=%d (not comparable)", m.Name, m.Rows, p.Rows))
		}
	}
	if len(out) == 0 {
		regressions = append(regressions, "no comparable queries: harness produced no results")
	}
	return out, regressions
}
