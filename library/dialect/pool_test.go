package dialect

import "testing"

func TestPGPoolBudget(t *testing.T) {
	tests := []struct {
		name                       string
		maxConns, reserved, sites  int
		override                   int
		wantOpen, wantIdle, wantMx int
	}{
		{name: "single site clamps to 50", maxConns: 100, reserved: 3, sites: 1, wantOpen: 50, wantIdle: 25},
		{name: "four sites divide allowance", maxConns: 100, reserved: 3, sites: 4, wantOpen: 19, wantIdle: 9},
		{name: "ten sites", maxConns: 100, reserved: 3, sites: 10, wantOpen: 7, wantIdle: 3},
		{name: "many sites clamp to 4", maxConns: 100, reserved: 3, sites: 30, wantOpen: 4, wantIdle: 2},
		{name: "large instance still clamps to 50", maxConns: 500, reserved: 10, sites: 5, wantOpen: 50, wantIdle: 25},
		{name: "zero sites treated as one", maxConns: 100, reserved: 3, sites: 0, wantOpen: 50, wantIdle: 25},
		{name: "missing max falls back to 100", maxConns: 0, reserved: 0, sites: 1, wantOpen: 50, wantIdle: 25},
		{name: "reserved >= max ignored", maxConns: 20, reserved: 25, sites: 1, wantOpen: 16, wantIdle: 8},
		{name: "override wins", maxConns: 100, reserved: 3, sites: 30, override: 12, wantOpen: 12, wantIdle: 6},
		{name: "override one gets one idle", maxConns: 100, reserved: 3, sites: 30, override: 1, wantOpen: 1, wantIdle: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := PGPoolBudget(tc.maxConns, tc.reserved, tc.sites, tc.override)
			if got.MaxOpen != tc.wantOpen || got.MaxIdle != tc.wantIdle {
				t.Fatalf("PGPoolBudget(%d,%d,%d,%d) = open %d idle %d, want open %d idle %d",
					tc.maxConns, tc.reserved, tc.sites, tc.override, got.MaxOpen, got.MaxIdle, tc.wantOpen, tc.wantIdle)
			}
			if got.ServerMaxConnections <= 0 {
				t.Fatalf("ServerMaxConnections not reported: %+v", got)
			}
		})
	}
	// Reverse control: dividing by site count must actually shrink maxOpen.
	one := PGPoolBudget(100, 3, 1, 0)
	many := PGPoolBudget(100, 3, 12, 0)
	if many.MaxOpen >= one.MaxOpen {
		t.Fatalf("12 sites (%d) must get fewer connections than 1 site (%d)", many.MaxOpen, one.MaxOpen)
	}
}

// TestPGPoolBudgetManySitesAllowance is the pure-arithmetic half of the
// "≥30 站点" exit criterion: summing the per-site budgets must never exceed the
// 80% non-reserved allowance, except for the documented [4,50] lower clamp
// (an instance too small for that many sites needs PgBouncer or a larger
// max_connections — see README). The provider/pg_pool_stress_test.go harness
// proves the same thing against a live PostgreSQL.
func TestPGPoolBudgetManySitesAllowance(t *testing.T) {
	checked := 0
	for _, maxConns := range []int{100, 150, 200, 300, 500, 1000} {
		for _, reserved := range []int{0, 3, 10} {
			for _, sites := range []int{1, 2, 4, 10, 20, 30, 50} {
				hints := PGPoolBudget(maxConns, reserved, sites, 0)
				allowance := maxConns - reserved
				if hints.MaxOpen != 4 && sites*hints.MaxOpen > int(float64(allowance)*0.8) {
					t.Fatalf("PGPoolBudget(%d,%d,%d): %d sites x %d = %d exceeds 80%% of allowance %d",
						maxConns, reserved, sites, sites, hints.MaxOpen, sites*hints.MaxOpen, allowance)
				}
				checked++
			}
		}
	}
	// Reverse control: the "one budget per site" shape really does overrun the
	// server, otherwise the division in PGPoolBudget is untested by this guard.
	naive := PGPoolBudget(100, 3, 1, 0)
	naiveAllowance := float64(100-3) * 0.8
	if float64(30*naive.MaxOpen) <= naiveAllowance {
		t.Fatal("reverse control failed: unbudgeted pools would not overrun a 100-connection server")
	}
	if checked < 100 {
		t.Fatalf("guard is vacuous: only %d combinations checked", checked)
	}
}
