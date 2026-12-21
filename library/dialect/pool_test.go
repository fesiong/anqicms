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
