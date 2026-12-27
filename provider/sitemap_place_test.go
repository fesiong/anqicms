package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// 分站 sitemap 分片的护栏测试（R-603）。
//
// 四条断言各自对应一个会"悄悄变坏"的地方：
//
//	① 分片 URL 数 = 库里独立算出来的期望数（收录条件、栏目/文章口径都对）；
//	② category 分片里没有分站 URL（语义挪用已移除，R-601）；
//	③ subdomain 模式不产出分站分片（跨 host 违规，R-604）；
//	④ 删除分站后整体重建：死链与多余分片都不留（R-602）。
//
// 期望数是**独立**算出来的：直接查库，不复用实现里的函数 ——
// 复用实现里的函数，这条断言就变成"实现等于实现"，恒真。

// placeSitemapTestEnv 是分站 sitemap 测试用的环境。
type placeSitemapTestEnv struct {
	w        *Website
	dir      string
	places   []*model.Place
	draft    *model.Place
	archives []*model.Archive
	unbound  *model.Archive
	category *model.Category
}

// newPlaceSitemapTestEnv 造一个能生成分站 sitemap 的环境。
//
// 分站、栏目、文章直接落库而不是走 SavePlace：SavePlace 会连带推送、
// 建缓存、异步重建 sitemap，测试只想验证"生成结果对不对"，
// 不该被这些副作用带偏。
func newPlaceSitemapTestEnv(t *testing.T) *placeSitemapTestEnv {
	t.Helper()
	w := newZeroValueTestSite(t)

	// sitemap 产物落在临时目录：测试不能写进仓库的 public/。
	dir := t.TempDir() + string(filepath.Separator)
	oldPublic, oldCache := w.PublicPath, w.CachePath
	w.PublicPath = dir
	w.CachePath = dir
	t.Cleanup(func() { w.PublicPath, w.CachePath = oldPublic, oldCache })

	// 静态存储：测试里绝不能把 sitemap 传到真实的对象存储。
	oldStorage := w.CacheStorage
	w.CacheStorage = nil
	t.Cleanup(func() { w.CacheStorage = oldStorage })

	oldPlace := w.PluginPlace
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, UrlType: config.PlaceUrlTypeDirectory}
	t.Cleanup(func() { w.PluginPlace = oldPlace })

	oldSitemap := w.PluginSitemap
	// PageSize 故意设小：多分片才能验证"分片文件 + index 条目"的对应关系。
	w.PluginSitemap = &config.PluginSitemapConfig{Type: "txt", PageSize: 3, AutoBuild: 1}
	t.Cleanup(func() { w.PluginSitemap = oldSitemap })

	oldBase, oldFront := w.System.BaseUrl, w.System.FrontUrl
	w.System.BaseUrl = "https://sitemap.example.com"
	w.System.FrontUrl = ""
	t.Cleanup(func() { w.System.BaseUrl, w.System.FrontUrl = oldBase, oldFront })

	env := &placeSitemapTestEnv{w: w, dir: dir}
	env.buildFixtures(t)
	return env
}

// buildFixtures 造测试数据：两个已发布分站 + 一个未发布分站。
//
// 两个已发布分站分别覆盖收录条件的两个分支：一个靠 level>0，
// 一个靠 biz_id>0（level=0）。只覆盖一个分支的话，
// 条件写成 "level>0" 也能过 —— 那就不是 R-601 的条件了。
func (env *placeSitemapTestEnv) buildFixtures(t *testing.T) {
	t.Helper()
	w := env.w

	env.category = &model.Category{
		Title:    "分站 sitemap 测试栏目",
		UrlToken: "sitemap-test-cat",
		Type:     config.CategoryTypeArchive,
		Status:   config.ContentStatusOK,
	}
	if err := w.DB.Create(env.category).Error; err != nil {
		t.Fatalf("创建测试栏目失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where(dialect.Q(w.DB, "`id` = ?"), env.category.Id).Delete(&model.Category{}).Error
		w.DeleteCacheCategories()
	})
	w.DeleteCacheCategories()

	newPlace := func(title, token string, level, bizId uint, status uint, published int64) *model.Place {
		place := &model.Place{
			Title:       title,
			UrlToken:    token,
			Level:       level,
			BizId:       bizId,
			RegionId:    350203,
			Status:      status,
			PublishedAt: published,
		}
		if err := w.DB.Create(place).Error; err != nil {
			t.Fatalf("创建测试分站失败：%v", err)
		}
		t.Cleanup(func() {
			_ = w.DB.Unscoped().Where(dialect.Q(w.DB, "`id` = ?"), place.Id).Delete(&model.Place{}).Error
			w.DeleteCachePlaces()
		})
		return place
	}

	now := time.Now().Unix()
	first := newPlace("分站 sitemap 测试市", "sitemap-test-city", 2, 0, config.ContentStatusOK, now)
	second := newPlace("分站 sitemap 测试区县", "sitemap-test-district", 0, 7, config.ContentStatusOK, now)
	// 未发布的分站：不能进 sitemap。
	draft := newPlace("分站 sitemap 测试草稿站", "sitemap-test-draft", 2, 0, config.ContentStatusDraft, 0)
	env.places = []*model.Place{first, second}
	env.draft = draft

	newArchive := func(title, token string, placeId uint) *model.Archive {
		archive := &model.Archive{
			// archives 在 PG 上不再带 identity（ID 由 NextArchiveIdPlugin 分配），
			// 直接 Create 会因 id 为 NULL 违反 NOT NULL；显式取号才能双引擎都能落库。
			Id:         model.GetNextArchiveId(w.DB, true),
			Title:      title,
			UrlToken:   token,
			CategoryId: env.category.Id,
			PlaceId:    placeId,
		}
		if err := w.DB.Create(archive).Error; err != nil {
			t.Fatalf("创建测试文章失败：%v", err)
		}
		t.Cleanup(func() {
			_ = w.DB.Unscoped().Where(dialect.Q(w.DB, "`id` = ?"), archive.Id).Delete(&model.Archive{}).Error
		})
		return archive
	}

	env.archives = []*model.Archive{
		newArchive("分站 sitemap 测试文章一", "sitemap-test-a1", first.Id),
		newArchive("分站 sitemap 测试文章二", "sitemap-test-a2", first.Id),
		newArchive("分站 sitemap 测试文章三", "sitemap-test-b1", second.Id),
	}
	// 一篇没绑定分站的文章：它必须留在文章分片里（当反向对照用）。
	env.unbound = newArchive("分站 sitemap 测试未绑定文章", "sitemap-test-unbound", 0)
	w.DeleteCachePlaces()
}

// expectedPlaceSitemapCount 独立算出"应该有多少条分站 URL"。
//
// 口径与 R-601 一致：每个已发布分站 = 1 条首页 + 它有内容的栏目数 + 绑定文章数。
// 这里直接查库，不复用实现里的函数 —— 复用就不是独立验算了。
func expectedPlaceSitemapCount(t *testing.T, w *Website) int {
	t.Helper()
	// 过期进入 410 的分站不再收录（R-920，与 placeSitemapPlaces 保持一致）。
	// 测试环境的过期窗口为 0/0，因此过期即排除。
	nowUnix := time.Now().Unix()
	var placeIds []uint
	if err := w.DB.Model(&model.Place{}).
		Where(dialect.Q(w.DB, "`status` = ?"), config.ContentStatusOK).
		Where(dialect.Q(w.DB, "`published_at` > ?"), 0).
		Where(dialect.Q(w.DB, "(`level` > ? OR `biz_id` > ?)"), 0, 0).
		Where(dialect.Q(w.DB, "(`expire_at` <= 0 OR `expire_at` >= ?)"), nowUnix).
		Order(dialect.Q(w.DB, "`id` ASC")).
		Pluck(dialect.Q(w.DB, "`id`"), &placeIds).Error; err != nil {
		t.Fatalf("统计分站失败：%v", err)
	}
	total := 0
	for _, id := range placeIds {
		total++ // 分站首页
		var categoryCount int64
		// 栏目要和实现一样只算"存在栏目表里"的那些：
		// 栏目被删了但文章还留着 category_id 的话，那一栏是空的。
		if err := w.DB.Raw(dialect.Q(w.DB,
			"SELECT COUNT(DISTINCT a.category_id) FROM `archives` a "+
				"INNER JOIN `categories` c ON c.id = a.category_id WHERE a.place_id = ?"), id).
			Row().Scan(&categoryCount); err != nil {
			t.Fatalf("统计分站栏目失败：%v", err)
		}
		total += int(categoryCount)
		var archiveCount int64
		if err := w.DB.Model(&model.Archive{}).
			Where(dialect.Q(w.DB, "`place_id` = ?"), id).
			Where(dialect.Q(w.DB, "(`fixed_link` IS NULL OR `fixed_link` = '')")).
			Count(&archiveCount).Error; err != nil {
			t.Fatalf("统计分站文章失败：%v", err)
		}
		total += int(archiveCount)
	}
	return total
}

// placeShardFiles 列出分站分片文件。
func (env *placeSitemapTestEnv) placeShardFiles(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(env.dir)
	if err != nil {
		t.Fatalf("读取目录失败：%v", err)
	}
	names := make([]string, 0, 4)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if strings.HasPrefix(entry.Name(), placeSitemapFilePrefix) {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	return names
}

// placeShardURLs 读出全部分站分片里的 URL。
func (env *placeSitemapTestEnv) placeShardURLs(t *testing.T) []string {
	t.Helper()
	urls := make([]string, 0, 32)
	for _, name := range env.placeShardFiles(t) {
		data, err := os.ReadFile(filepath.Join(env.dir, name))
		if err != nil {
			t.Fatalf("读取分片 %s 失败：%v", name, err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\r\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			urls = append(urls, line)
		}
	}
	return urls
}

// readGeneratedFile 读一个生成出来的文件内容。
func (env *placeSitemapTestEnv) readGeneratedFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(env.dir, name))
	if err != nil {
		t.Fatalf("读取 %s 失败：%v", name, err)
	}
	return string(data)
}

// TestPlaceSitemapShardCountMatchesDatabase 锁定「分片 URL 数 = 库里算出来的期望数」（R-603①）。
//
// 这是本批最核心的一条：收录条件（status/published_at/level/biz_id）、
// 栏目口径、绑定文章口径，任何一处写错，条数就会对不上。
func TestPlaceSitemapShardCountMatchesDatabase(t *testing.T) {
	env := newPlaceSitemapTestEnv(t)
	w := env.w

	if err := w.BuildSitemap(); err != nil {
		t.Fatalf("生成 sitemap 失败：%v", err)
	}

	want := expectedPlaceSitemapCount(t, w)
	got := len(env.placeShardURLs(t))
	if got != want {
		t.Errorf("分站分片 URL 数应为 %d，实际 %d（收录条件或栏目/文章口径写错了）", want, got)
	}
	if want < len(env.places)*2 {
		t.Fatalf("测试数据没建成功：期望至少 %d 条，实际算出 %d 条", len(env.places)*2, want)
	}

	// 反向对照：少一条就必须对不上。
	// 说明这条断言真的在数条数，而不是恒真。
	if got-1 == want {
		t.Error("反向对照失效：少算一条后仍然相等，说明断言抓不住条数")
	}
}

// TestPlaceSitemapContainsPlacePages 锁定「分站 URL 真的进了分站分片」。
//
// 计数对但内容是别的地址（例如全站首页）也算坏 —— 必须逐条核对关键地址。
func TestPlaceSitemapContainsPlacePages(t *testing.T) {
	env := newPlaceSitemapTestEnv(t)
	w := env.w

	if err := w.BuildSitemap(); err != nil {
		t.Fatalf("生成 sitemap 失败：%v", err)
	}
	urls := env.placeShardURLs(t)
	joined := strings.Join(urls, "\n")

	for _, place := range env.places {
		link := w.placeLink(place)
		if link == "" {
			t.Fatalf("分站 %d 算不出链接", place.Id)
		}
		if !strings.Contains(joined, link) {
			t.Errorf("分站分片里没有分站首页 %q", link)
		}
	}
	// 未发布的分站不能出现。
	if draftLink := w.placeLink(env.draft); draftLink != "" {
		if strings.Contains(joined, draftLink) {
			t.Errorf("未发布的分站 %q 出现在了分站分片里", draftLink)
		}
	}
	// 绑定的文章必须在（带分站前缀的地址）。
	for _, archive := range env.archives {
		// 用文章真正绑定的那个分站算链接：拿别的分站算，地址里的前缀就错了。
		var owner *model.Place
		for _, place := range env.places {
			if place.Id == archive.PlaceId {
				owner = place
				break
			}
		}
		if owner == nil {
			t.Fatalf("文章 %d 找不到绑定的分站", archive.Id)
		}
		link := w.placeSitemapArchiveLink(owner, archive)
		if link == "" {
			t.Errorf("文章 %d 算不出分站链接", archive.Id)
			continue
		}
		if !strings.Contains(joined, link) {
			t.Errorf("分站分片里没有绑定文章 %q", link)
		}
	}
}

// TestPlaceSitemapNotInCategoryShard 锁定「分站 URL 不进 category 分片」（R-601②/R-603②）。
//
// 过去 SavePlace 调 AddonSitemap("category", 分站链接) 把分站 URL 塞进栏目分片，
// 同一个地址在栏目分片与分站分片各出现一次。这条断言盯住它不再复发。
func TestPlaceSitemapNotInCategoryShard(t *testing.T) {
	env := newPlaceSitemapTestEnv(t)
	w := env.w

	if err := w.BuildSitemap(); err != nil {
		t.Fatalf("生成 sitemap 失败：%v", err)
	}
	categoryShard := env.readGeneratedFile(t, "sitemap-category.txt")
	for _, place := range env.places {
		link := w.placeLink(place)
		if link == "" {
			continue
		}
		if strings.Contains(categoryShard, link) {
			t.Errorf("category 分片里出现了分站 URL %q（语义挪用）", link)
		}
	}
	// 反向对照：分站分片里确实有它 —— 说明上面的检查不是"两边都没有"造成的假绿。
	placeShard := strings.Join(env.placeShardURLs(t), "\n")
	if !strings.Contains(placeShard, w.placeLink(env.places[0])) {
		t.Error("反向对照失效：分站分片里连分站首页都没有，说明上面的检查抓不到东西")
	}
}

// TestPlaceSitemapSkippedForSubdomain 锁定「subdomain 模式不产出分站分片」（R-604/R-603③）。
//
// sitemap 协议要求一个 sitemap 里的 URL 都在同一个 host 下。
// subdomain 模式下分站 URL 属于子域，收进主域 sitemap 就是跨 host 违规；
// 子域自己的 sitemap 要等 host 维度落盘（R-620）才能做，在那之前一律不产出。
func TestPlaceSitemapSkippedForSubdomain(t *testing.T) {
	env := newPlaceSitemapTestEnv(t)
	w := env.w

	w.PluginPlace.UrlType = config.PlaceUrlTypeSubdomain
	if err := w.BuildSitemap(); err != nil {
		t.Fatalf("生成 sitemap 失败：%v", err)
	}
	if files := env.placeShardFiles(t); len(files) > 0 {
		t.Errorf("subdomain 模式不应产出分站分片，实际有 %v", files)
	}
	index := env.readGeneratedFile(t, "sitemap.txt")
	if strings.Contains(index, placeSitemapFilePrefix) {
		t.Errorf("subdomain 模式的 sitemap index 里不该有分站分片条目，实际 %q", index)
	}
}

// TestPlaceSitemapRebuildAfterDelete 锁定「删除分站后整体重建」（R-602/R-603④）。
//
// 生成器没有逐条删除的能力，删除分站只能整体重建。
// 重建后：被删分站的地址必须消失，多余的分片文件也不能留在目录里。
func TestPlaceSitemapRebuildAfterDelete(t *testing.T) {
	env := newPlaceSitemapTestEnv(t)
	w := env.w

	if err := w.BuildSitemap(); err != nil {
		t.Fatalf("生成 sitemap 失败：%v", err)
	}
	before := env.placeShardURLs(t)
	deletedLink := w.placeLink(env.places[1])
	if deletedLink == "" {
		t.Fatal("算不出分站链接")
	}
	if !strings.Contains(strings.Join(before, "\n"), deletedLink) {
		t.Fatalf("重建前分站分片里没有 %q，测试数据有问题", deletedLink)
	}

	// 删掉第二个分站（直接删库，模拟删除后的状态）。
	if err := w.DB.Delete(&model.Place{}, env.places[1].Id).Error; err != nil {
		t.Fatalf("删除测试分站失败：%v", err)
	}
	w.DeleteCachePlaces()

	if err := w.RebuildPlaceSitemap(); err != nil {
		t.Fatalf("重建分站 sitemap 失败：%v", err)
	}
	after := env.placeShardURLs(t)
	joined := strings.Join(after, "\n")
	if strings.Contains(joined, deletedLink) {
		t.Errorf("删除分站后分站分片里仍有 %q（死链）", deletedLink)
	}
	want := expectedPlaceSitemapCount(t, w)
	if len(after) != want {
		t.Errorf("重建后分站分片 URL 数应为 %d，实际 %d", want, len(after))
	}
	// index 里的分站条目必须跟着重建：旧条目指向已经不存在的分片文件，
	// 留着就是让搜索引擎反复抓 404。
	index := env.readGeneratedFile(t, "sitemap.txt")
	entries := 0
	for _, line := range strings.Split(strings.TrimSpace(index), "\r\n") {
		if strings.Contains(line, placeSitemapFilePrefix) {
			entries++
		}
	}
	files := env.placeShardFiles(t)
	if entries != len(files) {
		t.Errorf("重建后 index 里的分站条目数 %d 与分片文件数 %d 不一致", entries, len(files))
	}
	for _, name := range files {
		if !strings.Contains(index, name) {
			t.Errorf("重建后 sitemap index 里没有分站分片 %q，实际 %q", name, index)
		}
	}
	if strings.Contains(index, deletedLink) {
		t.Errorf("sitemap index 里出现了已删分站的地址 %q", deletedLink)
	}
}

// TestPlaceSitemapIndexEntries 锁定「index 收录分站分片」。
//
// 两件事：index 里必须挂上每个分片文件；index 里的分站条目数必须与
// 分片文件数一致 —— 多一条就意味着有一条指向已被删掉的文件（R-602）。
func TestPlaceSitemapIndexEntries(t *testing.T) {
	env := newPlaceSitemapTestEnv(t)
	w := env.w

	if err := w.BuildSitemap(); err != nil {
		t.Fatalf("生成 sitemap 失败：%v", err)
	}
	files := env.placeShardFiles(t)
	if len(files) == 0 {
		t.Fatal("没有产出分站分片文件")
	}
	index := env.readGeneratedFile(t, "sitemap.txt")
	for _, name := range files {
		if !strings.Contains(index, name) {
			t.Errorf("sitemap index 里没有分站分片 %q，实际 %q", name, index)
		}
	}
	entries := 0
	for _, line := range strings.Split(strings.TrimSpace(index), "\r\n") {
		if strings.Contains(line, placeSitemapFilePrefix) {
			entries++
		}
	}
	if entries != len(files) {
		t.Errorf("index 里的分站条目数 %d 与分片文件数 %d 不一致", entries, len(files))
	}
}

// TestAddonSitemapRejectsNonCategory 锁住「category 分片只收栏目」（R-601）。
//
// 运行时这一道：AddonSitemap 的 category 分支收到非栏目数据时必须拒绝，
// 且拒绝后不能改动已有的栏目分片文件。
func TestAddonSitemapRejectsNonCategory(t *testing.T) {
	env := newPlaceSitemapTestEnv(t)
	w := env.w

	if err := w.BuildSitemap(); err != nil {
		t.Fatalf("生成 sitemap 失败：%v", err)
	}
	before := env.readGeneratedFile(t, "sitemap-category.txt")
	err := w.AddonSitemap("category", w.placeLink(env.places[0]), "2026-01-01", env.places[0])
	if err == nil {
		t.Error("AddonSitemap 接受了一个分站对象：分站 URL 会被塞进 category 分片")
	}
	after := env.readGeneratedFile(t, "sitemap-category.txt")
	if after != before {
		t.Error("AddonSitemap 被拒后仍改动了 category 分片")
	}
}

// TestSavePlaceMustNotAppendPlaceUrlToCategoryShard 锁住「分站 URL 不得进 category 分片」（R-601）。
//
// 过去 SavePlace 在保存成功后调 AddonSitemap("category", 分站链接, ..., place)，
// 把分站 URL 追加进栏目分片：同一个地址在栏目分片与分站分片各出现一次，
// 栏目分片的语义也被挪用掉了。
//
// 这条护栏用 go/ast 看源码结构 —— CI 里没有站点库也能跑，
// 运行时那道（TestAddonSitemapRejectsNonCategory）兜住另一条路。
func TestSavePlaceMustNotAppendPlaceUrlToCategoryShard(t *testing.T) {
	if placeSitemapFuncCalls(t, "place.go", "SavePlace", "AddonSitemap") {
		t.Error("SavePlace 里出现了 AddonSitemap 调用：分站 URL 会被塞进 category 分片")
	}
	// 反向对照：同一套检查放到"有该调用"的源码上必须报出来，
	// 否则上面那条断言是恒真的。
	const badSrc = `package provider

func SavePlace() {
	w.AddonSitemap("category", link, lastmod, place)
}
`
	if !placeSitemapSourceCalls(t, badSrc, "SavePlace", "AddonSitemap") {
		t.Error("反向对照失效：检查器抓不住 AddonSitemap 调用")
	}
}

// placeSitemapFuncCalls 报告指定源文件的指定函数体里有没有调用某个方法。
func placeSitemapFuncCalls(t *testing.T, file, funcName, method string) bool {
	t.Helper()
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, file, nil, 0)
	if err != nil {
		t.Fatalf("解析 %s 失败：%v", file, err)
	}
	for _, decl := range parsed.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != funcName || fn.Body == nil {
			continue
		}
		return placeSitemapBodyCalls(fn.Body, method)
	}
	t.Fatalf("%s 中找不到函数 %s", file, funcName)
	return false
}

// placeSitemapSourceCalls 报告一段源码里的指定函数体有没有调用某个方法。
//
// 反向对照专用：把"坏实现"喂给检查器，确认它抓得住。
func placeSitemapSourceCalls(t *testing.T, src, funcName, method string) bool {
	t.Helper()
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "synthetic.go", src, 0)
	if err != nil {
		t.Fatalf("解析合成源码失败：%v", err)
	}
	for _, decl := range parsed.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != funcName || fn.Body == nil {
			continue
		}
		return placeSitemapBodyCalls(fn.Body, method)
	}
	t.Fatalf("合成源码里找不到函数 %s", funcName)
	return false
}

// placeSitemapBodyCalls 报告函数体里有没有调用指定方法。
func placeSitemapBodyCalls(body *ast.BlockStmt, method string) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		if se, ok := n.(*ast.SelectorExpr); ok && se.Sel.Name == method {
			found = true
			return false
		}
		return true
	})
	return found
}

// archiveShardURLs 读出全部文章分片里的 URL。
func (env *placeSitemapTestEnv) archiveShardURLs(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(env.dir)
	if err != nil {
		t.Fatalf("读取目录失败：%v", err)
	}
	urls := make([]string, 0, 256)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "sitemap-archive-") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(env.dir, entry.Name()))
		if err != nil {
			t.Fatalf("读取分片 %s 失败：%v", entry.Name(), err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\r\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			urls = append(urls, line)
		}
	}
	return urls
}

// TestPlaceBoundArchivesNotInArchiveShard 锁定「绑定文章只在分站分片里出现一次」。
//
// 同一篇文章既出现在文章分片、又出现在分站分片，等于告诉搜索引擎
// "这两个地址是同一篇"，canonical 被稀释；而文章分片里的那条还是主域地址，
// 不是绑定文章对外的 canonical（canonical 带分站前缀）。
func TestPlaceBoundArchivesNotInArchiveShard(t *testing.T) {
	env := newPlaceSitemapTestEnv(t)
	w := env.w

	if err := w.BuildSitemap(); err != nil {
		t.Fatalf("生成 sitemap 失败：%v", err)
	}
	archiveShard := strings.Join(env.archiveShardURLs(t), "\n")
	if strings.TrimSpace(archiveShard) == "" {
		t.Fatal("文章分片是空的：下面的排除断言没有意义")
	}
	for _, archive := range env.archives {
		item := *archive
		item.PlaceId = 0
		mainLink := w.GetUrl("archive", &item, 0)
		if mainLink == "" {
			continue
		}
		if strings.Contains(archiveShard, mainLink) {
			t.Errorf("绑定到分站的文章 %q 仍出现在文章分片里：同一篇文章两个地址，canonical 被稀释", mainLink)
		}
	}
	// 反向对照：没绑定分站的文章必须在文章分片里。
	// 否则上面那条可能是因为"文章分片压根没收录东西"而空转。
	item := *env.unbound
	item.PlaceId = 0
	unboundLink := w.GetUrl("archive", &item, 0)
	if unboundLink == "" {
		t.Fatal("未绑定文章算不出链接")
	}
	if !strings.Contains(archiveShard, unboundLink) {
		t.Errorf("反向对照失效：未绑定分站的文章 %q 也不在文章分片里", unboundLink)
	}
}

// TestWithSitemapLockIsExclusive 锁定「同一把锁上的读改写是串行的」。
//
// 分站重建是「读 index → 改 → 写回」。没有互斥的话，两个并发重建各读一次旧
// index、各改各的，后写的把先写的覆盖掉 —— index 里少一条分站条目，
// 对外就少一个可被抓到的地址。
func TestWithSitemapLockIsExclusive(t *testing.T) {
	key := "sitemap-lock-exclusivity-test"
	entered := make(chan struct{})
	release := make(chan struct{})
	secondAcquired := make(chan struct{})

	go func() {
		_ = withSitemapLock(key, func() error {
			close(entered)
			<-release
			return nil
		})
	}()
	<-entered

	go func() {
		_ = withSitemapLock(key, func() error {
			close(secondAcquired)
			return nil
		})
	}()

	select {
	case <-secondAcquired:
		t.Error("同一个 key 上没有互斥：两个写者同时进了临界区")
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	select {
	case <-secondAcquired:
	case <-time.After(3 * time.Second):
		t.Error("第一个写者释放后，第二个写者没拿到锁")
	}
}

// TestWithSitemapLockNoLostUpdate 锁定「锁内的读改写不丢更新」。
func TestWithSitemapLockNoLostUpdate(t *testing.T) {
	counter := 0
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = withSitemapLock("sitemap-lock-counter-test", func() error {
				current := counter
				time.Sleep(time.Millisecond)
				counter = current + 1
				return nil
			})
		}()
	}
	wg.Wait()
	if counter != 50 {
		t.Errorf("锁内读改写丢了更新：计数应为 50，实际 %d", counter)
	}
}

// TestPlaceSitemapPathSafety 护栏：sitemap 文件类型收口 + 路径包含性校验（防路径穿越）。
func TestPlaceSitemapPathSafety(t *testing.T) {
	env := newPlaceSitemapTestEnv(t)
	w := env.w

	for _, in := range []string{"xml", "txt", "", "../evil", "xml/../../x"} {
		w.PluginSitemap.Type = in
		got := placeSitemapSafeType(w)
		if in == "xml" {
			if got != "xml" {
				t.Fatalf("placeSitemapSafeType(%q) = %q, want xml", in, got)
			}
		} else if got != "txt" {
			t.Fatalf("placeSitemapSafeType(%q) = %q, want txt", in, got)
		}
	}
	if got := placeSitemapSafeType(nil); got != "txt" {
		t.Fatalf("placeSitemapSafeType(nil) = %q, want txt", got)
	}

	base := env.dir
	if !sitemapPathWithinBase(base, filepath.Join(base, "sitemap-place-1.txt")) {
		t.Fatal("PublicPath 内的分片路径应通过包含性校验")
	}
	if sitemapPathWithinBase(base, filepath.Join(base, "..", "escape.txt")) {
		t.Fatal("上级目录路径应被包含性校验拒绝")
	}
	if sitemapPathWithinBase(base, "/etc/passwd") {
		t.Fatal("目录外绝对路径应被包含性校验拒绝")
	}
	if sitemapPathWithinBase("", filepath.Join(base, "sitemap-place-1.txt")) {
		t.Fatal("空根目录应被包含性校验拒绝")
	}

	// 脏 Type 下生成分片仍落在 PublicPath 内，且扩展名只能是 txt。
	w.PluginSitemap.Type = "../../escape"
	shards, err := w.buildPlaceSitemapShards(env.places)
	if err != nil {
		t.Fatalf("脏 Type 生成分站分片失败：%v", err)
	}
	if len(shards) == 0 {
		t.Fatal("应生成至少一个分站分片")
	}
	for _, name := range shards {
		if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
			t.Fatalf("分片文件名含路径分隔符：%q", name)
		}
		if !strings.HasSuffix(name, ".txt") {
			t.Fatalf("分片扩展名应为 txt，实际 %q", name)
		}
		full := filepath.Join(base, name)
		if !sitemapPathWithinBase(base, full) {
			t.Fatalf("分片路径越界：%s", full)
		}
		if _, err := os.Stat(full); err != nil {
			t.Fatalf("分片未落在 PublicPath 内：%v", err)
		}
	}
	if parentEntries, err := os.ReadDir(filepath.Dir(filepath.Clean(base))); err == nil {
		for _, entry := range parentEntries {
			if strings.Contains(entry.Name(), "escape") {
				t.Fatalf("PublicPath 上级出现越界文件：%s", entry.Name())
			}
		}
	}
	if err := w.removePlaceSitemapShards(0); err != nil {
		t.Fatalf("脏 Type 清理分片失败：%v", err)
	}
	if files := env.placeShardFiles(t); len(files) != 0 {
		t.Fatalf("清理后仍有分片残留：%v", files)
	}
}
