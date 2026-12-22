package provider

import (
	"context"
	"database/sql"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"kandaoni.com/anqicms/library/dialect"
)

// TestPGPoolBudget30SitesStress is the R-5 / §5 "≥30 站点连接池压测" exit
// criterion on a real PostgreSQL. It does not need 30 real websites: each site
// owns an independent *sql.DB pool in this process (that is exactly what
// InitWebsite/InitDB create), so 30 pools saturated at the same time is the
// connection-pressure shape the budget has to survive.
//
// Run against a throwaway PG instance (needs max_connections >= 160) with:
//
//	ANQICMS_PG_TEST_HOST=127.0.0.1 ANQICMS_PG_TEST_PORT=55440 \
//	ANQICMS_PG_TEST_USER=verify ANQICMS_PG_TEST_PASSWORD=verify123 \
//	ANQICMS_PG_TEST_DATABASE=postgres \
//	go test ./provider/ -run TestPGPoolBudget30SitesStress -v -count=1
func TestPGPoolBudget30SitesStress(t *testing.T) {
	cfg := pgSmokeConfigFromEnv(t)
	dsn := postgresDSN(cfg, cfg.Database)

	probe, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	var maxConns, reserved int
	if err := probe.QueryRow("SHOW max_connections").Scan(&maxConns); err != nil {
		_ = probe.Close()
		t.Fatalf("SHOW max_connections: %v", err)
	}
	if err := probe.QueryRow("SHOW superuser_reserved_connections").Scan(&reserved); err != nil {
		_ = probe.Close()
		t.Fatalf("SHOW superuser_reserved_connections: %v", err)
	}
	_ = probe.Close()

	const sites = 30
	hints := dialect.PGPoolBudget(maxConns, reserved, sites, 0)
	allowance := maxConns - reserved
	if hints.MaxOpen <= 0 {
		t.Fatalf("unexpected pool hints: %+v", hints)
	}
	// The 0.8 headroom minus the integer floor keeps the sum below the
	// non-reserved allowance unless the [4,50] lower clamp kicks in (documented:
	// small instances cannot host 30 sites without PgBouncer / a larger max).
	if total := sites * hints.MaxOpen; hints.MaxOpen != 4 && total > allowance {
		t.Fatalf("budget over-subscribes: %d sites x %d = %d > %d", sites, hints.MaxOpen, total, allowance)
	}
	t.Logf("server max=%d reserved=%d allowance=%d; 30 sites x MaxOpen=%d (idle %d) = %d",
		maxConns, reserved, allowance, hints.MaxOpen, hints.MaxIdle, sites*hints.MaxOpen)

	// Phase 1: every site holds its whole pool open at once; no 53300 allowed.
	tooMany := saturateSites(t, dsn, sites, hints.MaxOpen, hints)
	if tooMany > 0 {
		t.Fatalf("budgeted pools produced %d too_many_connections (53300) errors", tooMany)
	}

	// Phase 2 (negative control): ignore the budget and double every site's
	// pool (still well above the server's allowance). The same detector must see
	// 53300, otherwise phase 1 proved nothing (either the detector is dead or
	// the server was never full).
	naiveOpen := hints.MaxOpen * 2
	if sites*naiveOpen <= allowance {
		naiveOpen = allowance/sites + 4
	}
	if got := saturateSites(t, dsn, sites, naiveOpen, hints); got == 0 {
		t.Fatalf("reverse control failed: %d sites x %d unbudgeted connections produced no 53300", sites, naiveOpen)
	} else {
		t.Logf("reverse control OK: %d sites x %d unbudgeted = %d connections, %d x 53300",
			sites, naiveOpen, sites*naiveOpen, got)
	}
}

// saturateSites opens `sites` independent pools of `perSite` connections, holds
// every physical connection simultaneously (barrier), and counts typed 53300
// errors. The barrier is what turns "N pools exist" into real server pressure.
func saturateSites(t *testing.T, dsn string, sites, perSite int, hints dialect.PoolHints) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	pools := make([]*sql.DB, 0, sites)
	defer func() {
		for _, p := range pools {
			_ = p.Close()
		}
	}()
	for i := 0; i < sites; i++ {
		p, err := sql.Open("pgx", dsn)
		if err != nil {
			t.Fatal(err)
		}
		p.SetMaxOpenConns(perSite)
		p.SetMaxIdleConns(perSite)
		p.SetConnMaxLifetime(hints.ConnMaxLifetime)
		p.SetConnMaxIdleTime(hints.ConnMaxIdleTime)
		pools = append(pools, p)
	}

	total := sites * perSite
	ready := make(chan struct{}, total)
	release := make(chan struct{})
	errs := make(chan error, total)
	var wg sync.WaitGroup
	for _, p := range pools {
		for j := 0; j < perSite; j++ {
			wg.Add(1)
			go func(p *sql.DB) {
				defer wg.Done()
				conn, err := p.Conn(ctx)
				if err != nil {
					errs <- err
					ready <- struct{}{}
					return
				}
				defer conn.Close()
				var v int
				if err := conn.QueryRowContext(ctx, "SELECT 1").Scan(&v); err != nil {
					errs <- err
				}
				ready <- struct{}{}
				<-release
			}(p)
		}
	}
	for i := 0; i < total; i++ {
		select {
		case <-ready:
		case <-ctx.Done():
			close(release)
			t.Fatalf("connection saturation timed out after %d/%d", i, total)
		}
	}
	close(release)
	wg.Wait()
	close(errs)

	tooMany := 0
	others := 0
	for err := range errs {
		if dialect.IsTooManyConnections(err) {
			tooMany++
		} else if err != nil {
			others++
			if others <= 3 {
				t.Logf("non-53300 error: %v", err)
			}
		}
	}
	return tooMany
}
