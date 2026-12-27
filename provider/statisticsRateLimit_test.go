package provider

import (
	"testing"
	"time"
)

func TestStatRateLimiterFixedWindow(t *testing.T) {
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	now := base
	l := newStatRateLimiter(3, time.Minute, func() time.Time { return now })

	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow("k"); !ok {
			t.Fatalf("窗口内第 %d 次应放行", i+1)
		}
	}
	if ok, retry := l.Allow("k"); ok {
		t.Fatal("窗口内第 4 次（超限）应被拒绝")
	} else if retry <= 0 || retry > time.Minute {
		t.Fatalf("retryAfter 应在 (0, window] 内，实得 %v", retry)
	}
	// 被拒绝的请求不记账：同一窗口内继续请求仍被拒绝。
	if ok, _ := l.Allow("k"); ok {
		t.Fatal("拒绝后同一窗口内仍应拒绝")
	}

	// 窗口推进后重置。
	now = base.Add(time.Minute)
	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow("k"); !ok {
			t.Fatalf("新窗口第 %d 次应放行", i+1)
		}
	}
	if ok, _ := l.Allow("k"); ok {
		t.Fatal("新窗口第 4 次应被拒绝")
	}
}

func TestStatRateLimiterKeysAreIndependent(t *testing.T) {
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	now := base
	l := newStatRateLimiter(2, time.Minute, func() time.Time { return now })

	l.Allow("1|203.0.113.1")
	l.Allow("1|203.0.113.1")
	if ok, _ := l.Allow("1|203.0.113.1"); ok {
		t.Fatal("key A 第 3 次应被拒绝")
	}
	if ok, _ := l.Allow("1|203.0.113.2"); !ok {
		t.Fatal("同站点不同 IP 的 key 不应受影响")
	}
	if ok, _ := l.Allow("2|203.0.113.1"); !ok {
		t.Fatal("不同站点同 IP 的 key 不应受影响")
	}
}

func TestStatRateLimiterRetryAfter(t *testing.T) {
	base := time.Date(2026, 12, 26, 10, 0, 15, 0, time.UTC)
	now := base
	l := newStatRateLimiter(1, time.Minute, func() time.Time { return now })

	l.Allow("k")
	ok, retry := l.Allow("k")
	if ok {
		t.Fatal("超限应拒绝")
	}
	if retry != 45*time.Second {
		t.Fatalf("retryAfter=%v want 45s", retry)
	}
	now = base.Add(20 * time.Second)
	_, retry = l.Allow("k")
	if retry != 25*time.Second {
		t.Fatalf("retryAfter=%v want 25s", retry)
	}
}

func TestStatRateLimiterLazyCleanup(t *testing.T) {
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	now := base
	l := newStatRateLimiter(5, time.Minute, func() time.Time { return now })

	for _, key := range []string{"a", "b", "c", "d", "e"} {
		l.Allow(key)
	}
	l.mu.Lock()
	n := len(l.buckets)
	l.mu.Unlock()
	if n != 5 {
		t.Fatalf("同一窗口内不应误删活跃 key: %d", n)
	}

	now = base.Add(2 * time.Minute)
	if ok, _ := l.Allow("fresh"); !ok {
		t.Fatal("新窗口请求应放行")
	}
	l.mu.Lock()
	n = len(l.buckets)
	_, staleExists := l.buckets["a"]
	l.mu.Unlock()
	if n != 1 || staleExists {
		t.Fatalf("过期窗口应被惰性清理，剩余 %d 个 bucket（旧 key 仍存在=%v）", n, staleExists)
	}
}

// 站点级全局上限：即使每个 IP 都远未触发单 IP 限速，同一站点总量超限也必须拒绝；
// 同时验证窗口重置恢复与反向对照（上限提高后放行、其他站点不受影响）。
func TestStatCollectSiteRateLimit(t *testing.T) {
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	now := base
	clock := func() time.Time { return now }

	limiters := &statCollectLimiters{
		ip:   newStatRateLimiter(100, time.Minute, clock),
		site: newStatRateLimiter(3, time.Minute, clock),
	}
	// 未超站点上限时不同 IP 均应放行。
	for i := 1; i <= 3; i++ {
		ip := "203.0.113." + string(rune('0'+i))
		if ok, _ := allowStatCollectWithLimiters(limiters, 1, ip); !ok {
			t.Fatalf("站点上限内第 %d 个 IP 应放行", i)
		}
	}
	// 第 4 个不同 IP（单 IP 仅 1 次）被站点级全局上限拒绝。
	ok, retry := allowStatCollectWithLimiters(limiters, 1, "203.0.113.4")
	if ok {
		t.Fatal("超过站点级全局上限应拒绝")
	}
	if retry <= 0 || retry > time.Minute {
		t.Fatalf("站点级拒绝 retryAfter 应在 (0, window] 内，实得 %v", retry)
	}
	// 拒绝后不计账，同窗口继续拒绝。
	if ok, _ := allowStatCollectWithLimiters(limiters, 1, "203.0.113.5"); ok {
		t.Fatal("同窗口内站点级仍应拒绝")
	}
	// 其他站点不受影响。
	if ok, _ := allowStatCollectWithLimiters(limiters, 2, "203.0.113.4"); !ok {
		t.Fatal("不同站点的站点级配额应互不影响")
	}

	// 窗口重置后恢复放行。
	now = base.Add(time.Minute)
	if ok, _ := allowStatCollectWithLimiters(limiters, 1, "203.0.113.4"); !ok {
		t.Fatal("窗口重置后应恢复放行")
	}

	// 反向对照：站点级上限提高后，第 4 个不同 IP 必须放行（证明拒绝来自站点级而非 IP 级）。
	relaxed := &statCollectLimiters{
		ip:   newStatRateLimiter(100, time.Minute, clock),
		site: newStatRateLimiter(10, time.Minute, clock),
	}
	for i := 1; i <= 4; i++ {
		ip := "198.51.100." + string(rune('0'+i))
		if ok, _ := allowStatCollectWithLimiters(relaxed, 1, ip); !ok {
			t.Fatalf("反向对照失败：提高站点上限后第 %d 个 IP 仍被拒绝", i)
		}
	}
}

// 两层限速叠加：站点级充足时，单 IP 超过 IP 维度上限仍应被拒绝。
func TestStatCollectIPRateLimitStillApplies(t *testing.T) {
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	now := base
	clock := func() time.Time { return now }
	limiters := &statCollectLimiters{
		ip:   newStatRateLimiter(2, time.Minute, clock),
		site: newStatRateLimiter(100, time.Minute, clock),
	}
	for i := 0; i < 2; i++ {
		if ok, _ := allowStatCollectWithLimiters(limiters, 1, "203.0.113.9"); !ok {
			t.Fatalf("IP 上限内第 %d 次应放行", i+1)
		}
	}
	if ok, retry := allowStatCollectWithLimiters(limiters, 1, "203.0.113.9"); ok || retry <= 0 {
		t.Fatalf("单 IP 超限应拒绝并返回 retryAfter: ok=%v retry=%v", ok, retry)
	}
	// 同站点其他 IP 仍放行。
	if ok, _ := allowStatCollectWithLimiters(limiters, 1, "203.0.113.10"); !ok {
		t.Fatal("同站点不同 IP 不应被其他 IP 的配额影响")
	}
}
