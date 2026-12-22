package main

import "testing"

func TestCompareRunsThreshold(t *testing.T) {
	mysql := engineResult{Engine: "mysql", Queries: []queryResult{
		{Name: "equal", P50MS: 10, Rows: 20},
		{Name: "ten_percent", P50MS: 10, Rows: 20},
		{Name: "twenty_five_percent", P50MS: 10, Rows: 20},
	}}
	pg := engineResult{Engine: "postgres", Queries: []queryResult{
		{Name: "equal", P50MS: 10, Rows: 20},
		{Name: "ten_percent", P50MS: 11, Rows: 20},
		{Name: "twenty_five_percent", P50MS: 12.5, Rows: 20},
	}}
	got, regressions := compareRuns(mysql, pg, 1.20)
	if len(got) != 3 {
		t.Fatalf("got %d comparisons, want 3", len(got))
	}
	if !got[0].Passed || !got[1].Passed {
		t.Fatal("<=20% slower must pass")
	}
	if got[2].Passed {
		t.Fatal("25% regression must fail")
	}
	if len(regressions) != 1 {
		t.Fatalf("want exactly 1 regression, got %v", regressions)
	}
	// Reverse control: with a 2.0 threshold the harness must go green; that
	// proves the regression above came from the threshold logic, not from an
	// unrelated failure.
	if _, loose := compareRuns(mysql, pg, 2.0); len(loose) != 0 {
		t.Fatalf("reverse control failed: loose threshold still flags %v", loose)
	}
	// Reverse control: a row-count mismatch must never be reported as a pass.
	mismatch := engineResult{Engine: "postgres", Queries: []queryResult{
		{Name: "equal", P50MS: 10, Rows: 20},
		{Name: "ten_percent", P50MS: 11, Rows: 20},
		{Name: "twenty_five_percent", P50MS: 12.5, Rows: 19},
	}}
	if _, bad := compareRuns(mysql, mismatch, 2.0); len(bad) != 1 {
		t.Fatalf("row-count mismatch not detected: %v", bad)
	}
	// Missing counterpart is a harness bug, not a silent skip.
	if _, bad := compareRuns(mysql, engineResult{Queries: nil}, 2.0); len(bad) == 0 {
		t.Fatal("missing PostgreSQL results must be reported")
	}
}

// TestCompareRunsDiscountsRoundTrip proves transport overhead does not get
// mistaken for a plan regression (and that a real regression still fails).
func TestCompareRunsDiscountsRoundTrip(t *testing.T) {
	// Same 10ms of server work on both engines, but PG pays 90ms of transport.
	mysql := engineResult{Queries: []queryResult{{Name: "q", P50MS: 10, Rows: 20}}, RoundTripP50MS: 0}
	pg := engineResult{Queries: []queryResult{{Name: "q", P50MS: 100, Rows: 20}}, RoundTripP50MS: 90}
	got, regressions := compareRuns(mysql, pg, 1.20)
	if len(regressions) != 0 || !got[0].Passed {
		t.Fatalf("pure transport overhead must not be a regression: %+v %v", got, regressions)
	}
	if got[0].RawRatio < 9 {
		t.Fatalf("raw ratio must still report the end-to-end cost: %+v", got[0])
	}
	// Reverse control: 13ms of genuine PG server work (30% worse) must fail.
	slow := engineResult{Queries: []queryResult{{Name: "q", P50MS: 103, Rows: 20}}, RoundTripP50MS: 90}
	if _, bad := compareRuns(mysql, slow, 1.20); len(bad) == 0 {
		t.Fatal("a 30% server-work regression must be flagged")
	}
	// Degenerate round trip (> query time) is a harness error, not a pass.
	badMySQL := engineResult{
		Queries: []queryResult{{Name: "q", P50MS: 10, Rows: 20}}, RoundTripP50MS: 20,
	}
	if _, bad := compareRuns(badMySQL, pg, 1.20); len(bad) == 0 {
		t.Fatal("round trip larger than query p50 must be reported")
	}
}
