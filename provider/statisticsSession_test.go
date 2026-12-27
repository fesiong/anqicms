package provider

import (
	"testing"
	"time"
)

func TestStatCookieFreeSessionStoreReuseAndRotate(t *testing.T) {
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	now := base
	store := newStatCookieFreeSessionStore(StatCookieFreeSessionWindowSeconds, func() time.Time { return now })
	const visitor = "visitor-hash-a"

	s1 := store.Resolve(7, visitor, base.Unix())
	if s1 == "" || len(s1) != 32 {
		t.Fatalf("首次见应生成 32 hex session_id，实得 %q", s1)
	}
	// 30 分钟内复用。
	if s2 := store.Resolve(7, visitor, base.Add(10*time.Minute).Unix()); s2 != s1 {
		t.Fatalf("窗口内应复用会话: %q vs %q", s1, s2)
	}
	// 距上次活跃（base+10min）超过 30 分钟后生成新会话。
	if s3 := store.Resolve(7, visitor, base.Add(40*time.Minute+time.Second).Unix()); s3 == "" || s3 == s1 {
		t.Fatalf("超过窗口应生成新会话: %q vs %q", s1, s3)
	}
}

func TestStatCookieFreeSessionStoreOutOfOrder(t *testing.T) {
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	now := base
	store := newStatCookieFreeSessionStore(StatCookieFreeSessionWindowSeconds, func() time.Time { return now })
	const visitor = "visitor-hash-ooo"

	s1 := store.Resolve(7, visitor, base.Unix())
	// 先到 t+25min，lastAt 推进到 t+25。
	s2 := store.Resolve(7, visitor, base.Add(25*time.Minute).Unix())
	if s2 != s1 {
		t.Fatalf("窗口内复用失败: %q vs %q", s1, s2)
	}
	// 乱序到达 t+5min（距离 lastAt t+25 仅 20min，仍在窗口内）：复用且 lastAt 保持最大值。
	s3 := store.Resolve(7, visitor, base.Add(5*time.Minute).Unix())
	if s3 != s1 {
		t.Fatalf("乱序事件窗口内应复用会话: %q vs %q", s1, s3)
	}
	// 若 lastAt 被乱序事件回退到 t+5，则 t+50 会距 lastAt 45min 而切新会话；
	// 保持 lastAt=t+25 时 t+50 距 lastAt 25min 仍在窗口内，应复用。
	now = base.Add(50 * time.Minute)
	s4 := store.Resolve(7, visitor, base.Add(50*time.Minute).Unix())
	if s4 != s1 {
		t.Fatalf("lastAt 应保持最大 event_at（t+25），t+50 仍在窗口内: %q vs %q", s1, s4)
	}
	// 远超窗口的更旧乱序事件应得到新会话，且不覆盖当前活跃会话。
	now = base.Add(60 * time.Minute)
	stale := store.Resolve(7, visitor, base.Add(-5*time.Hour).Unix())
	if stale == "" || stale == s1 {
		t.Fatalf("超过窗口的旧事件应得到新会话: %q", stale)
	}
	if active := store.Resolve(7, visitor, base.Add(55*time.Minute).Unix()); active != s1 {
		t.Fatalf("旧乱序事件不应覆盖活跃会话: %q vs %q", active, s1)
	}
}

func TestStatCookieFreeSessionStoreIsolation(t *testing.T) {
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	now := base
	store := newStatCookieFreeSessionStore(StatCookieFreeSessionWindowSeconds, func() time.Time { return now })

	a := store.Resolve(7, "visitor-a", base.Unix())
	b := store.Resolve(7, "visitor-b", base.Unix())
	c := store.Resolve(8, "visitor-a", base.Unix())
	if a == "" || b == "" || c == "" {
		t.Fatalf("session 不应为空: %q %q %q", a, b, c)
	}
	if a == b {
		t.Fatalf("不同访客不应共用会话: %q", a)
	}
	if a == c {
		t.Fatalf("不同站点不应共用会话: %q", a)
	}
}

// 反向对照：把窗口改短（10 分钟）后，20 分钟后的同一访客必须被切分为新会话，
// 证明窗口参数真正参与判定而不是恒定复用。
func TestStatCookieFreeSessionStoreWindowControlsSplit(t *testing.T) {
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	now := base
	clock := func() time.Time { return now }

	long := newStatCookieFreeSessionStore(StatCookieFreeSessionWindowSeconds, clock)
	short := newStatCookieFreeSessionStore(600, clock)

	longFirst := long.Resolve(7, "v", base.Unix())
	shortFirst := short.Resolve(7, "v", base.Unix())
	if long.Resolve(7, "v", base.Add(20*time.Minute).Unix()) != longFirst {
		t.Fatal("30 分钟窗口下 20 分钟后应复用会话")
	}
	if short.Resolve(7, "v", base.Add(20*time.Minute).Unix()) == shortFirst {
		t.Fatal("反向对照失败：窗口改短后 20 分钟仍复用会话")
	}
}

func TestStatCookieFreeSessionStoreLazyCleanupAndTrim(t *testing.T) {
	base := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	now := base
	store := newStatCookieFreeSessionStore(StatCookieFreeSessionWindowSeconds, func() time.Time { return now })

	store.Resolve(7, "old", base.Unix())
	now = base.Add(2 * time.Minute)
	store.Resolve(7, "active", now.Unix())
	now = base.Add(31 * time.Minute)
	store.Resolve(7, "fresh", now.Unix())

	store.mu.Lock()
	_, oldExists := store.entries[statCookieFreeSessionKey(7, "old")]
	_, activeExists := store.entries[statCookieFreeSessionKey(7, "active")]
	n := len(store.entries)
	store.mu.Unlock()
	if oldExists {
		t.Fatal("过期条目应被惰性清理")
	}
	if !activeExists {
		t.Fatal("窗口内的活跃条目不应被清理")
	}
	if n == 0 {
		t.Fatal("活跃条目不应被清理")
	}

	// 超过上限时裁剪，避免内存无限增长。
	now = now.Add(time.Minute)
	store.maxSize = 3
	for i := 0; i < 10; i++ {
		store.Resolve(7, "flood-"+time.Duration(i).String(), (now.Add(time.Duration(i) * time.Second)).Unix())
	}
	store.mu.Lock()
	after := len(store.entries)
	store.mu.Unlock()
	if after > store.maxSize {
		t.Fatalf("条目数超过上限未裁剪: %d > %d", after, store.maxSize)
	}
}

func TestStatCookieFreeBucketSession(t *testing.T) {
	const visitor = "visitor-hash-bucket"
	a1 := statCookieFreeBucketSession(visitor, 1800)
	a2 := statCookieFreeBucketSession(visitor, 3599)
	if a1 == "" || a1 != a2 {
		t.Fatalf("同一 30 分钟时间桶应得同一会话: %q vs %q", a1, a2)
	}
	b := statCookieFreeBucketSession(visitor, 3600)
	if b == a1 {
		t.Fatalf("跨时间桶应得不同会话: %q", b)
	}
	if other := statCookieFreeBucketSession("other-visitor", 1800); other == a1 {
		t.Fatalf("不同访客应得不同会话: %q", other)
	}
	if statCookieFreeBucketSession("", 1800) != "" {
		t.Fatal("空 visitorHash 应返回空会话")
	}
}
