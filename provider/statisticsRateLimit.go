package provider

import (
	"strconv"
	"sync"
	"time"
)

const (
	// StatCollectRateLimit 是单站点单客户端 IP 在固定窗口内允许的采集请求数上限。
	StatCollectRateLimit = 120
	// StatCollectSiteRateLimit 是单站点全部客户端在固定窗口内允许的采集请求总量上限。
	StatCollectSiteRateLimit = 6000
	// StatCollectRateLimitWindow 是采集限速的固定窗口长度。
	StatCollectRateLimitWindow = 60 * time.Second
)

type statRateBucket struct {
	windowStart time.Time
	count       int
}

// statRateLimiter 是按 key 计数的固定窗口内存限流器。
// 纯内存 + 可注入时钟，便于单元测试；生产由 statCollectLimiter 单例复用。
type statRateLimiter struct {
	mu        sync.Mutex
	limit     int
	window    time.Duration
	now       func() time.Time
	buckets   map[string]*statRateBucket
	lastPrune time.Time
}

func newStatRateLimiter(limit int, window time.Duration, now func() time.Time) *statRateLimiter {
	if now == nil {
		now = time.Now
	}
	return &statRateLimiter{
		limit:   limit,
		window:  window,
		now:     now,
		buckets: make(map[string]*statRateBucket),
	}
}

// Allow 判断 key 在当前固定窗口内是否还能放行一次；放行时记账。
// 被拒绝的请求不记账，不会顺延窗口。retryAfter 仅在拒绝时有意义，
// 表示距离窗口重置还需等待的时间。
func (l *statRateLimiter) Allow(key string) (allowed bool, retryAfter time.Duration) {
	if l == nil || l.limit <= 0 || l.window <= 0 {
		return true, 0
	}
	now := l.now()
	windowStart := now.Truncate(l.window)
	nextReset := windowStart.Add(l.window)
	wait := nextReset.Sub(now)
	if wait < time.Second {
		wait = time.Second
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.pruneLocked(now)

	bucket := l.buckets[key]
	if bucket == nil || !bucket.windowStart.Equal(windowStart) {
		bucket = &statRateBucket{windowStart: windowStart}
		l.buckets[key] = bucket
	}
	if bucket.count >= l.limit {
		return false, wait
	}
	bucket.count++
	return true, 0
}

// pruneLocked 惰性清理已过期窗口，每个窗口最多全表扫一次，避免 map 无限增长。
// 调用方需持有 l.mu。
func (l *statRateLimiter) pruneLocked(now time.Time) {
	if !l.lastPrune.IsZero() && now.Sub(l.lastPrune) < l.window {
		return
	}
	l.lastPrune = now
	for key, bucket := range l.buckets {
		if bucket == nil || !bucket.windowStart.Add(l.window).After(now) {
			delete(l.buckets, key)
		}
	}
}

// statCollectLimiters 组合「站点|IP」与「站点级全局」两层固定窗口限速器。
type statCollectLimiters struct {
	ip   *statRateLimiter
	site *statRateLimiter
}

var statCollectLimitersDefault = &statCollectLimiters{
	ip:   newStatRateLimiter(StatCollectRateLimit, StatCollectRateLimitWindow, time.Now),
	site: newStatRateLimiter(StatCollectSiteRateLimit, StatCollectRateLimitWindow, time.Now),
}

// allowStatCollectWithLimiters 依次检查 IP 维度与站点级全局上限，任一超限即拒绝。
// 拆出可注入的 limiters 便于单元测试独立计数，不影响生产单例。
func allowStatCollectWithLimiters(limiters *statCollectLimiters, siteId uint, ip string) (allowed bool, retryAfter time.Duration) {
	if limiters == nil {
		return true, 0
	}
	if limiters.ip != nil {
		ipKey := strconv.FormatUint(uint64(siteId), 10) + "|" + ip
		if ok, retry := limiters.ip.Allow(ipKey); !ok {
			return false, retry
		}
	}
	if limiters.site != nil {
		siteKey := "site:" + strconv.FormatUint(uint64(siteId), 10)
		if ok, retry := limiters.site.Allow(siteKey); !ok {
			return false, retry
		}
	}
	return true, 0
}

// AllowStatCollect 判断某站点某客户端 IP 当前是否允许继续采集。
// 先按「站点 + IP」限速，再检查站点级全局上限；不同站点配额互不影响。
func AllowStatCollect(siteId uint, ip string) (allowed bool, retryAfter time.Duration) {
	return allowStatCollectWithLimiters(statCollectLimitersDefault, siteId, ip)
}
