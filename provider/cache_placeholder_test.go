package provider

import (
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/library"
)

// 本文件是「站点构造必须给出非 nil Cache」的根因侧护栏。
//
// 背景：Cache 是 library.Cache 接口，nil 接口调 Get/Set 直接 panic。它原本只有末尾
// w.InitCache() 才赋值，于是两类站点在运行期就是 nil：
//
//  1. InitWebsite 里 Initialed=false 的分支（库连不上 / 迁移失败 / 站点停用 / 路径异常）
//     永远走不到 InitCache()；
//  2. CurrentSite 在注册表为空时兜底的 createDefaultWebsite。
//
// 而 provider 里有几十处「只判 w.DB == nil、然后直接 w.Cache.Get(...)」的写法
// （GetCacheModules / GetCacheNavs / GetCacheCategories / ResolveTemplateFromURL …），
// 撞上这两类站点就是 panic。逐点补判空容易漏，所以改在构造处一次性兜住。

// TestWebsiteConstructorsInitCache 断言两个构造点都给了 Cache 非 nil 占位。
func TestWebsiteConstructorsInitCache(t *testing.T) {
	site := createDefaultWebsite(nil)
	if site.Cache == nil {
		t.Fatal("createDefaultWebsite 没给 Cache 占位：兜底站点上任何 GetCacheXxx 都会 panic")
	}
	// 占位必须真能用，不能只是「非 nil 但一调就炸」。
	if err := site.Cache.Set("__placeholder_probe", 1, 60); err != nil {
		t.Fatalf("占位 Cache 写不进去：%v", err)
	}
	var got int
	if err := site.Cache.Get("__placeholder_probe", &got); err != nil || got != 1 {
		t.Fatalf("占位 Cache 读不回写入的值：got=%d err=%v", got, err)
	}

	src, err := os.ReadFile("website.go")
	if err != nil {
		t.Fatalf("读取 website.go 失败: %v", err)
	}
	body := extractFunc(t, string(src), "func InitWebsite(mw *model.Website) {")
	// 先确认锚点落在正确的函数里，否则下面的断言可能恒真。
	if !strings.Contains(body, "websites.Set(&w)") {
		t.Fatal("extractFunc 没截到 InitWebsite 的函数体（断言会失去意义）")
	}
	var code strings.Builder
	for _, line := range strings.Split(body, "\n") {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "//") {
			continue
		}
		code.WriteString(line)
		code.WriteString("\n")
	}
	plain := code.String()
	if !strings.Contains(plain, "Cache:") {
		t.Fatal("InitWebsite 的 Website 字面量没给 Cache 占位：Initialed=false 的站点永远等不到 InitCache()")
	}
	// 只断言存在 "Cache:" 太弱——写成 Cache: nil 也能过。要求它来自占位构造函数。
	if !strings.Contains(plain, "library.InitTransientCache()") {
		t.Fatal("InitWebsite 的 Cache 占位不是 library.InitTransientCache()：占位实例不该带后台 GC goroutine")
	}
}

// TestTransientCacheDoesNotStartGC 锁死「占位缓存不能起后台 GC」。
//
// InitMemoryCache 的 GC 是 `for { ...; Sleep(30s) }`，goroutine 永不退出且持有实例。
// 站点构造与 createDefaultWebsite（后者每次请求都可能跑）用它，就会持续累积空转
// goroutine。先用 InitMemoryCache 做正向对照，证明计数有区分力，再断言占位版不涨。
func TestTransientCacheDoesNotStartGC(t *testing.T) {
	const n = 20
	delta := func(newCache func() library.Cache) int {
		runtime.GC()
		time.Sleep(20 * time.Millisecond)
		before := runtime.NumGoroutine()
		for i := 0; i < n; i++ {
			_ = newCache()
		}
		// 等调度器把可能新建的 goroutine 跑起来再取数。
		time.Sleep(200 * time.Millisecond)
		return runtime.NumGoroutine() - before
	}

	withGC := delta(library.InitMemoryCache)
	if withGC < n/2 {
		t.Fatalf("对照失败：InitMemoryCache 建 %d 个实例只多了 %d 个 goroutine，本测量没有区分力", n, withGC)
	}

	noGC := delta(library.InitTransientCache)
	if noGC >= n/2 {
		t.Fatalf("InitTransientCache 建 %d 个实例多出 %d 个 goroutine：占位缓存把 GC goroutine 带进来了", n, noGC)
	}
}

// TestPlaceholderCacheKeepsCacheCallersAlive 是端到端侧的证据：
// 半初始化站点（DB 已就位、还没 InitCache）调缓存方法不得 panic。
func TestPlaceholderCacheKeepsCacheCallersAlive(t *testing.T) {
	site := &Website{Id: 9, DB: lazyTestDB(t), Cache: library.InitTransientCache()}

	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("占位 Cache 场景下仍有 panic：%v", r)
			}
		}()
		_ = site.GetCacheModules()
		_ = site.GetCacheNavs(1, "header")
		_ = site.GetCacheCategories()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("缓存方法在半初始化站点上没有返回（可能卡在连库上）")
	}
}

// TestNilCacheStillPanics 是上面那个用例的反向对照：证明占位不是摆设。
// 拿掉 Cache 之后，GetCacheNavs 这条「只判 DB 不判 Cache」的老路径立刻 panic。
func TestNilCacheStillPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("Cache 为 nil 时 GetCacheNavs 竟然没 panic，说明占位与断言在空转")
		}
	}()
	site := &Website{Id: 9, DB: lazyTestDB(t)}
	site.GetCacheNavs(1, "header")
}
