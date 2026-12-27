package provider

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// sitemap 调度（R-930）的护栏测试。
//
// 四条断言各自对应一个会"悄悄变坏"的地方：
//
//	① 连续标脏只合并成一次重建（延时生成是"合并"，不是"排队"）；
//	② 站点级生成锁真的串行（同一站点不会同时生成两次）；
//	③ 换分片时 index 条目与文件是同一个（文章不会写进没人引用的文件）；
//	④ 草稿转发布后 sitemap 会被重建（文章发布成功但不在 sitemap 里 —— 用户反馈）。
//
// ①②③ 不碰真实库与真实文件；④ 需要本地站点库，没有就跳过。

// waitForSitemap 轮询等待条件成立。
func waitForSitemap(t *testing.T, timeout time.Duration, cond func() bool) bool {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return cond()
}

// resetSitemapScheduler 清掉某个站点的调度状态（测试之间互不串味）。
func resetSitemapScheduler(siteId uint) {
	sitemapSchedulers.Delete(siteId)
}

// TestSitemapDirtyCoalescesIntoSingleRebuild 锁住「延时生成是合并，不是排队」。
//
// 连续标脏 10 次只能触发 1 次重建：
// 排 10 次队意味着一次批量导入（几百篇）会做几百次全量重建，
// 而全量重建要从库里现算全站 —— 那是能压垮数据库的。
func TestSitemapDirtyCoalescesIntoSingleRebuild(t *testing.T) {
	// 延时窗口缩到 1 秒：这里测的是合并语义，不是等真实的一分钟。
	t.Setenv(sitemapRebuildDelayEnv, "1")
	t.Setenv(sitemapRebuildMinIntervalEnv, "0")

	siteId := uint(987654321)
	resetSitemapScheduler(siteId)
	t.Cleanup(func() { resetSitemapScheduler(siteId) })

	w := &Website{Id: siteId}
	state := w.sitemapSchedulerStateOf()
	var rebuilds atomic.Int32
	state.mu.Lock()
	// 换成计数动作：不碰真实文件、不碰真实库，只看调度语义。
	state.action = func(task *Website) error {
		rebuilds.Add(1)
		return nil
	}
	state.mu.Unlock()

	for i := 0; i < 10; i++ {
		w.MarkSitemapDirty()
	}
	if !waitForSitemap(t, 10*time.Second, func() bool { return rebuilds.Load() >= 1 }) {
		t.Fatalf("标脏后没有触发重建（重建次数=%d）", rebuilds.Load())
	}
	// 再等一会儿，确认没有第二次重建。
	time.Sleep(2 * time.Second)
	if got := rebuilds.Load(); got != 1 {
		t.Fatalf("10 次标脏应合并成 1 次重建，实际 %d 次", got)
	}
	if pending := w.sitemapPendingCount(); pending != 0 {
		t.Fatalf("重建后应消费掉排队的变更，实际还剩 %d 条", pending)
	}
}

// TestWithSiteSitemapLockSerializesGeneration 锁住「站点级生成锁真的串行」。
//
// 这是用户反馈的第二件事：「避免在生成的时候又触发并发生成」。
// 全量重建会重写 index 与全部分片，增量追加也会改 index ——
// 两者并发时后写的把先写的覆盖掉，index 里少一条条目，
// 对外就少一个可被抓到的地址。
func TestWithSiteSitemapLockSerializesGeneration(t *testing.T) {
	siteId := uint(987654322)
	var inside atomic.Int32
	var maxInside atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := withSiteSitemapLock(siteId, func() error {
				cur := inside.Add(1)
				for {
					old := maxInside.Load()
					if cur <= old || maxInside.CompareAndSwap(old, cur) {
						break
					}
				}
				time.Sleep(2 * time.Millisecond)
				inside.Add(-1)
				return nil
			})
			if err != nil {
				t.Errorf("加锁执行失败：%v", err)
			}
		}()
	}
	wg.Wait()
	if got := maxInside.Load(); got != 1 {
		t.Fatalf("同一站点的生成必须串行，实际临界区并发 %d", got)
	}
}

// TestAppendSitemapShardKeepsIndexAndFileInSync 锁住「换分片时 index 与文件同号」。
//
// 过去的实现是「index 指向 N、内容写进 N+1」：
// 新分片没人引用，那篇文章就落在磁盘上一个没人读的文件里 ——
// 等于没进 sitemap（用户 2026-12-27 反馈）。
//
// 断言写成"index 里最后一个分片条目对应的文件必须含有新文章"：
// 只要 index 与文件对不上（不管是哪个方向错位），这条断言就会红。
func TestAppendSitemapShardKeepsIndexAndFileInSync(t *testing.T) {
	dir := t.TempDir() + string(os.PathSeparator)
	baseUrl := "https://sitemap.example.com"
	w := &Website{
		Id:         987654323,
		PublicPath: dir,
		CachePath:  dir,
		System:     &config.SystemConfig{BaseUrl: baseUrl},
		// PageSize=1：分片立刻就是满的，逼出"换分片"这条分支。
		PluginSitemap: &config.PluginSitemapConfig{Type: "txt", PageSize: 1},
	}

	indexPath := filepath.Join(dir, "sitemap.txt")
	indexBody := baseUrl + "/sitemap-category.txt\r\n" + baseUrl + "/sitemap-archive-1.txt"
	if err := os.WriteFile(indexPath, []byte(indexBody), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sitemap-archive-1.txt"), []byte(baseUrl+"/old-article.html"), 0600); err != nil {
		t.Fatal(err)
	}

	added, err := w.appendSitemapShard("archive", baseUrl+"/new-article.html", "2026-12-27", nil)
	if err != nil {
		t.Fatalf("追加分片失败：%v", err)
	}
	if !added {
		t.Fatal("新文章应被追加进去")
	}

	index := NewSitemapIndexGenerator(w, "txt", indexPath, baseUrl, true)
	shards := make([]string, 0, 4)
	for _, item := range index.Sitemaps {
		if strings.Contains(item.Loc, "sitemap-archive-") {
			shards = append(shards, item.Loc)
		}
	}
	if len(shards) != 2 {
		t.Fatalf("index 应有 2 个文章分片，实际 %d 个：%v", len(shards), shards)
	}
	last := shards[len(shards)-1]
	data, err := os.ReadFile(filepath.Join(dir, filepath.Base(last)))
	if err != nil {
		t.Fatalf("index 指向的分片读不出来（%s）：%v", last, err)
	}
	if !strings.Contains(string(data), "new-article.html") {
		t.Fatalf("index 指向的最后一个分片 %s 里没有新文章：%q", last, data)
	}
}

// TestAppendSitemapShardSkipsDuplicates 锁住「同一条 URL 不会被追加两次」。
//
// 重复追加会在 sitemap 里留下两条一样的记录 ——
// 等于告诉搜索引擎"这个地址出现了两次"。
func TestAppendSitemapShardSkipsDuplicates(t *testing.T) {
	dir := t.TempDir() + string(os.PathSeparator)
	baseUrl := "https://sitemap.example.com"
	w := &Website{
		Id:            987654324,
		PublicPath:    dir,
		CachePath:     dir,
		System:        &config.SystemConfig{BaseUrl: baseUrl},
		PluginSitemap: &config.PluginSitemapConfig{Type: "txt", PageSize: 100},
	}
	indexPath := filepath.Join(dir, "sitemap.txt")
	if err := os.WriteFile(indexPath, []byte(baseUrl+"/sitemap-archive-1.txt"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sitemap-archive-1.txt"), []byte(baseUrl+"/a.html"), 0600); err != nil {
		t.Fatal(err)
	}

	added, err := w.appendSitemapShard("archive", baseUrl+"/a.html", "2026-12-27", nil)
	if err != nil {
		t.Fatalf("追加失败：%v", err)
	}
	if added {
		t.Error("已存在的 URL 被重复追加")
	}
	data, err := os.ReadFile(filepath.Join(dir, "sitemap-archive-1.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(data), "a.html") != 1 {
		t.Errorf("分片里出现了重复 URL：%q", data)
	}
}

// TestDraftToPublishMarksSitemapDirty 锁住「草稿转发布也要重建 sitemap」。
//
// 这是用户反馈的那个场景：文章先存草稿再发布时，
// 保存逻辑把它当成已有内容（newPost=false），
// 而过去只在 newPost=true 时才增量追加 sitemap ——
// 于是文章发布成功了，旧 sitemap 里却没有它（手动重建一次才出现）。
//
// 需要本地站点库；没有就跳过。
func TestDraftToPublishMarksSitemapDirty(t *testing.T) {
	// 关掉延时生成：测试里不该真的去重建 sitemap（会写站点 public 目录）。
	t.Setenv(sitemapRebuildDelayEnv, "0")

	w := newZeroValueTestSite(t)
	var category model.Category
	// 用 dialect.Q 拼条件：反引号是 MySQL 写法，PostgreSQL 上要转成双引号，
	// 写死反引号会让这条用例在 PG 库上直接跳过（等于没测）。
	//
	// 栏目必须是「文档类栏目」（type=1）：其它类型的栏目保存文章时会被拦下
	// （PleaseSelectAColumn），拦在保存阶段就测不到发布阶段了。
	if err := w.DB.Where(dialect.Q(w.DB, "`type` = ?"), config.CategoryTypeArchive).
		Where(dialect.Q(w.DB, "`module_id` > 0")).Order("id asc").Take(&category).Error; err != nil {
		t.Skipf("测试库没有可用栏目，跳过：%v", err)
	}
	// 栏目缓存要跟上：保存文章时校验走的是缓存里的栏目。
	w.DeleteCacheCategories()

	title := fmt.Sprintf("sitemap 草稿转发布护栏-%d", time.Now().UnixNano())
	created, err := w.SaveArchive(&request.Archive{
		Title:       title,
		CategoryId:  category.Id,
		CategoryIds: library.Ptr([]uint{category.Id}),
		Content:     "正文",
		Draft:       true,
	})
	if err != nil {
		t.Fatalf("新建草稿失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Delete(&model.ArchiveDraft{}, created.Id).Error
		_ = w.DB.Unscoped().Delete(&model.Archive{}, created.Id).Error
		_ = w.DB.Unscoped().Where(dialect.Q(w.DB, "`id` = ?"), created.Id).Delete(&model.ArchiveData{}).Error
	})

	// 复位脏计数，只看"发布这一步"标没标。
	resetSitemapPending(w)

	// 发布：不再带 Draft → 草稿转入正式表，走 SuccessReleaseArchive(newPost=false)。
	if _, err := w.SaveArchive(&request.Archive{
		Id:      created.Id,
		Title:   title,
		Content: "正文",
	}); err != nil {
		t.Fatalf("发布失败：%v", err)
	}

	var published model.Archive
	if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), created.Id).Take(&published).Error; err != nil {
		t.Fatalf("文章没有进正式表：%v", err)
	}
	if w.sitemapPendingCount() == 0 {
		t.Fatal("草稿转发布后没有标记 sitemap 需要重建：文章发布成功了但不会进 sitemap")
	}
}

// TestSuccessReleaseArchiveMarksSitemapDirty 是上一条的行为级护栏 + 反向对照。
//
// 运行时那条（TestDraftToPublishMarksSitemapDirty）要真实库；
// 这条用 go/ast 静态断言，任何环境都能跑。
//
// 反向对照：把"没标脏"的实现喂给检查器，确认它抓得住 ——
// 否则上面那条断言可能空转（检查器坏了也照样绿）。
func TestSuccessReleaseArchiveMarksSitemapDirty(t *testing.T) {
	if !placeSitemapFuncCalls(t, "archive.go", "SuccessReleaseArchive", "MarkSitemapDirty") {
		t.Error("SuccessReleaseArchive 没有标记 sitemap 需要重建：草稿转发布的文章会发布成功但不在 sitemap 里")
	}
	bad := `package provider

import "kandaoni.com/anqicms/model"

func (w *Website) SuccessReleaseArchive(archive *model.Archive, newPost bool) error {
	_ = archive
	_ = newPost
	return nil
}
`
	if placeSitemapSourceCalls(t, bad, "SuccessReleaseArchive", "MarkSitemapDirty") {
		t.Error("反向对照失效：检查器抓不住没标脏的实现")
	}
}

// resetSitemapPending 清掉某站点排队的变更计数。
func resetSitemapPending(w *Website) {
	if w == nil || w.Id == 0 {
		return
	}
	state := w.sitemapSchedulerStateOf()
	if state == nil {
		return
	}
	state.mu.Lock()
	state.pending = 0
	state.mu.Unlock()
}
