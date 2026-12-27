package provider

import (
	"fmt"
	"strconv"
	"sync"
	"time"
)

// 无 Cookie 口径的服务端会话推导。
//
// 未取得同意（consent_state != granted）时不采信客户端声明的 visitor/session，
// 服务端按 visitor_hash 维护进程内 last-seen：
//   - key = siteId|visitor_hash，窗口 30 分钟（1800s）；
//   - 窗口内同一访客复用同一个 session_id；首次见或超过窗口生成新的随机 hex session_id；
//   - 事件时间乱序（仍落在窗口内）时复用，并把 lastAt 保持在最大 event_at。
//
// 多实例部署无法共享进程内存时，退化为时间桶
// statCookieFreeBucketSession（floor(event_at/1800)），报表需标注「会话按 30 分钟时间桶切分」。
const (
	// StatCookieFreeSessionWindowSeconds 是无 Cookie 会话的 last-seen 窗口（秒）。
	StatCookieFreeSessionWindowSeconds int64 = 1800
	// statCookieFreeSessionMaxEntries 是单进程会话表条目上限，超过时惰性裁剪避免内存无限增长。
	statCookieFreeSessionMaxEntries = 20000
)

type statCookieFreeSessionEntry struct {
	siteId    uint
	sessionID string
	lastAt    int64
}

// statCookieFreeSessionStore 是进程内无 Cookie 会话 last-seen 缓存。
// 时钟与窗口可注入，便于单元测试；生产使用全局单例 statCookieFreeSessions。
type statCookieFreeSessionStore struct {
	mu        sync.Mutex
	window    int64
	maxSize   int
	now       func() time.Time
	lastPrune int64
	entries   map[string]*statCookieFreeSessionEntry
}

func newStatCookieFreeSessionStore(window int64, now func() time.Time) *statCookieFreeSessionStore {
	if window <= 0 {
		window = StatCookieFreeSessionWindowSeconds
	}
	if now == nil {
		now = time.Now
	}
	return &statCookieFreeSessionStore{
		window:  window,
		maxSize: statCookieFreeSessionMaxEntries,
		now:     now,
		entries: make(map[string]*statCookieFreeSessionEntry),
	}
}

// statCookieFreeSessions 生产环境全局单例。
var statCookieFreeSessions = newStatCookieFreeSessionStore(StatCookieFreeSessionWindowSeconds, time.Now)

func statCookieFreeSessionKey(siteId uint, visitorHash string) string {
	return strconv.FormatUint(uint64(siteId), 10) + "|" + visitorHash
}

func statNewCookieFreeSessionID() string {
	if id := statRandomHex(16); id != "" {
		return id
	}
	// 极端降级：crypto/rand 与 math/rand 都异常时仍然给出唯一性足够的标识。
	return fmt.Sprintf("%x", time.Now().UnixNano())
}

// Resolve 返回某站点某匿名访客在 eventAt 时刻所属的会话 id。
// visitorHash 为空时返回空串，由调用方决定回退。
func (s *statCookieFreeSessionStore) Resolve(siteId uint, visitorHash string, eventAt int64) string {
	if s == nil || visitorHash == "" {
		return ""
	}
	nowUnix := s.now().Unix()
	key := statCookieFreeSessionKey(siteId, visitorHash)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(nowUnix)

	entry := s.entries[key]
	if entry != nil {
		diff := eventAt - entry.lastAt
		if diff < 0 {
			diff = -diff
		}
		if diff <= s.window {
			if eventAt > entry.lastAt {
				entry.lastAt = eventAt
			}
			return entry.sessionID
		}
		// 超过窗口：生成新会话。乱序到达的更旧事件不覆盖当前会话的 lastAt，
		// 避免一条很晚到的旧事件把活跃会话窗口重置/延长。
		newID := statNewCookieFreeSessionID()
		if eventAt >= entry.lastAt {
			entry.sessionID = newID
			entry.lastAt = eventAt
		}
		return newID
	}

	newID := statNewCookieFreeSessionID()
	s.entries[key] = &statCookieFreeSessionEntry{siteId: siteId, sessionID: newID, lastAt: eventAt}
	s.trimLocked(nowUnix)
	return newID
}

// pruneLocked 惰性清理过期条目，每个窗口最多全表扫一次。
// 调用方需持有 s.mu。
func (s *statCookieFreeSessionStore) pruneLocked(nowUnix int64) {
	if s.lastPrune != 0 && nowUnix-s.lastPrune < s.window {
		return
	}
	s.lastPrune = nowUnix
	for key, entry := range s.entries {
		if entry == nil || nowUnix-entry.lastAt > s.window {
			delete(s.entries, key)
		}
	}
}

// trimLocked 在条目数超过上限时裁剪：先清过期，再按 map 迭代顺序随机淘汰，
// 直到回落到上限的 3/4 以下，避免单个站点访客激增把内存打满。
// 调用方需持有 s.mu。
func (s *statCookieFreeSessionStore) trimLocked(nowUnix int64) {
	if s.maxSize <= 0 || len(s.entries) <= s.maxSize {
		return
	}
	for key, entry := range s.entries {
		if entry == nil || nowUnix-entry.lastAt > s.window {
			delete(s.entries, key)
		}
	}
	target := s.maxSize * 3 / 4
	for key := range s.entries {
		if len(s.entries) <= target {
			break
		}
		delete(s.entries, key)
	}
}

// clear 清空会话表，仅供测试重置全局单例状态。
func (s *statCookieFreeSessionStore) clear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.entries = make(map[string]*statCookieFreeSessionEntry)
	s.lastPrune = 0
	s.mu.Unlock()
}

// statCookieFreeBucketSession 是无 Cookie 会话的「多实例退化口径」：
// 进程内 last-seen 缓存无法在多实例间共享时，同一访客按 floor(event_at/1800)
// 的 30 分钟时间桶切分会话（同一桶同会话，跨桶切新会话）。
// 该口径会把跨桶的连续访问多计为多个会话，仅作降级并在报表标注。
func statCookieFreeBucketSession(visitorHash string, eventAt int64) string {
	if visitorHash == "" {
		return ""
	}
	bucket := eventAt / StatCookieFreeSessionWindowSeconds
	return statMD5(fmt.Sprintf("%s|%d", visitorHash, bucket))
}
