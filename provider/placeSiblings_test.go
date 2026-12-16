package provider

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// B12 护栏：分站互链 siblings（R-701 ~ R-707）与验收 D1。

type placeSiblingsTestEnv struct {
	w         *Website
	bizId     uint
	city      *model.Place
	districts []*model.Place
}

func newPlaceSiblingsTestEnv(t *testing.T, districtCount int) *placeSiblingsTestEnv {
	t.Helper()
	w := newZeroValueTestSite(t)

	oldPlace := w.PluginPlace
	w.PluginPlace = &config.PluginPlaceConfig{Open: true, UrlType: config.PlaceUrlTypeDirectory}
	oldPublic, oldCache := w.PublicPath, w.CachePath
	dir := t.TempDir() + string(filepath.Separator)
	w.PublicPath, w.CachePath = dir, dir
	oldHost := w.Host
	w.Host = "www.example.com"
	oldBase, oldFront := w.System.BaseUrl, w.System.FrontUrl
	w.System.BaseUrl = "https://www.example.com"
	w.System.FrontUrl = ""
	oldHtml := w.PluginHtmlCache
	w.PluginHtmlCache = &config.PluginHtmlCache{Open: true, ListCache: 3600, DetailCache: 3600, IndexCache: 3600}
	oldSitemap := w.PluginSitemap
	w.PluginSitemap = &config.PluginSitemapConfig{Type: "txt", PageSize: 100}
	oldStorage := w.CacheStorage
	w.CacheStorage = nil
	oldTemplateType := w.System.TemplateType
	w.System.TemplateType = config.TemplateTypeAuto
	t.Cleanup(func() {
		w.PluginPlace = oldPlace
		w.PublicPath, w.CachePath = oldPublic, oldCache
		w.Host = oldHost
		w.System.BaseUrl, w.System.FrontUrl = oldBase, oldFront
		w.PluginHtmlCache = oldHtml
		w.PluginSitemap = oldSitemap
		w.CacheStorage = oldStorage
		w.System.TemplateType = oldTemplateType
		w.DeleteCachePlaces()
	})

	now := time.Now().Unix()
	suffix := time.Now().UnixNano()
	bizId := uint(suffix%100000) + 700000
	city := &model.Place{
		Title:       fmt.Sprintf("厦门市广告投放-%d", suffix),
		UrlToken:    fmt.Sprintf("sib-city-%d", suffix),
		BizId:       bizId,
		Level:       1,
		ParentId:    0,
		Status:      config.ContentStatusOK,
		PublishedAt: now,
	}
	if err := w.DB.Create(city).Error; err != nil {
		t.Skipf("测试库无 places 表，跳过：%v", err)
	}
	created := []*model.Place{city}
	districts := make([]*model.Place, 0, districtCount)
	for i := 0; i < districtCount; i++ {
		district := &model.Place{
			Title:       fmt.Sprintf("思明区%d广告投放-%d", i, suffix),
			UrlToken:    fmt.Sprintf("sib-d%d-%d", i, suffix),
			BizId:       bizId,
			Level:       2,
			ParentId:    city.Id,
			Status:      config.ContentStatusOK,
			PublishedAt: now,
		}
		if err := w.DB.Create(district).Error; err != nil {
			for _, row := range created {
				_ = w.DB.Unscoped().Where("`id` = ?", row.Id).Delete(&model.Place{}).Error
			}
			t.Fatalf("创建测试区县分站失败：%v", err)
		}
		created = append(created, district)
		districts = append(districts, district)
	}
	t.Cleanup(func() {
		for _, row := range created {
			_ = w.DB.Unscoped().Where("`id` = ?", row.Id).Delete(&model.Place{}).Error
		}
		w.DeleteCachePlaces()
	})
	w.DeleteCachePlaces()
	return &placeSiblingsTestEnv{w: w, bizId: bizId, city: city, districts: districts}
}

func reloadPlaceForTest(t *testing.T, w *Website, id uint) *model.Place {
	t.Helper()
	var p model.Place
	if err := w.DB.Where("`id` = ?", id).Take(&p).Error; err != nil {
		t.Fatalf("读取分站 %d 失败：%v", id, err)
	}
	return &p
}

func parseSiblingsJSONForTest(t *testing.T, p *model.Place) []uint {
	t.Helper()
	raw := strings.TrimSpace(p.SiblingsJSON)
	if raw == "" {
		t.Fatalf("分站 %d 的 siblings_json 为空（未落库）", p.Id)
	}
	if !strings.HasPrefix(raw, "[") || strings.Contains(raw, "\"") {
		t.Fatalf("siblings_json 只能是 id 数组（R-702），实际 %s", raw)
	}
	var ids []uint
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		t.Fatalf("siblings_json 不是合法 JSON 数组：%s (%v)", raw, err)
	}
	return ids
}

func equalUintSlices(a, b []uint) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestPlaceSiblingsRecalcWritesIDsAndGrid 锁定 D1：
// 同市 5 个区县分站互链 grid 各含其余 4 条 + 市级 1 条；顺序按 id ASC 稳定；
// 新增兄弟后已有分站名单更新、版本推进且缓存被失效。
func TestPlaceSiblingsRecalcWritesIDsAndGrid(t *testing.T) {
	env := newPlaceSiblingsTestEnv(t, 5)
	w := env.w
	if err := w.RecalcPlaceSiblingsByCity(env.bizId, env.city.Id); err != nil {
		t.Fatalf("重算互链失败：%v", err)
	}
	allIDs := make([]uint, 0, 6)
	allIDs = append(allIDs, env.city.Id)
	for _, d := range env.districts {
		allIDs = append(allIDs, d.Id)
	}
	// 期望顺序是 id ASC（市级分站 id 最小，排在首位）。
	ascAll := append([]uint(nil), allIDs...)
	for i := 0; i < len(ascAll); i++ {
		for j := i + 1; j < len(ascAll); j++ {
			if ascAll[j] < ascAll[i] {
				ascAll[i], ascAll[j] = ascAll[j], ascAll[i]
			}
		}
	}
	for _, d := range env.districts {
		want := make([]uint, 0, 5)
		for _, id := range ascAll {
			if id != d.Id {
				want = append(want, id)
			}
		}
		reloaded := reloadPlaceForTest(t, w, d.Id)
		got := parseSiblingsJSONForTest(t, reloaded)
		if !equalUintSlices(got, want) {
			t.Fatalf("分站 %d 互链名单 = %v, want %v（其余 4 条 + 市级 1 条，id ASC）", d.Id, got, want)
		}
		grid := w.PlaceSiblingPlaces(reloaded)
		if len(grid) != 5 {
			t.Fatalf("分站 %d 互链 grid 条数 = %d, want 5", d.Id, len(grid))
		}
		for i, item := range grid {
			if i > 0 && grid[i-1].Id >= item.Id {
				t.Fatalf("互链 grid 顺序不是 id ASC：%d 在 %d 之后", item.Id, grid[i-1].Id)
			}
			if item.Title == "" {
				t.Errorf("互链 grid 条目缺少标题：%+v", item)
			}
		}
	}

	// 记录首次重算后的版本，并为每个区县分站落一份页面缓存（带 .etag 元数据）。
	versions := make(map[uint]int64, len(env.districts))
	cacheFiles := make(map[uint]string, len(env.districts))
	for _, d := range env.districts {
		reloaded := reloadPlaceForTest(t, w, d.Id)
		versions[d.Id] = reloaded.ContentVersion
		link := w.GetUrl("place", reloaded, 0)
		reqPath := strings.TrimPrefix(link, w.System.BaseUrl)
		if err := w.CachePlaceHtmlData(reqPath, "", false, []byte("<html>before</html>"), w.Host, reloaded); err != nil {
			t.Fatalf("写分站 %d 缓存失败：%v", d.Id, err)
		}
		cacheFile := w.placeCacheFilePathForLink(link, false)
		if _, err := os.Stat(cacheFile); err != nil {
			t.Fatalf("分站 %d 缓存文件未落盘：%v", d.Id, err)
		}
		if !w.placeCacheFileFresh(cacheFile, reloaded) {
			t.Fatalf("分站 %d 缓存元数据应判为新鲜", d.Id)
		}
		cacheFiles[d.Id] = cacheFile
	}

	// 新增一个兄弟站（同 biz_id 同上级分站）：已有分站的名单必须更新、缓存失效。
	suffix := time.Now().UnixNano()
	newSibling := &model.Place{
		Title:       fmt.Sprintf("湖里区广告投放-%d", suffix),
		UrlToken:    fmt.Sprintf("sib-new-%d", suffix),
		BizId:       env.bizId,
		Level:       2,
		ParentId:    env.city.Id,
		Status:      config.ContentStatusOK,
		PublishedAt: time.Now().Unix(),
	}
	if err := w.DB.Create(newSibling).Error; err != nil {
		t.Fatalf("创建新增兄弟站失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", newSibling.Id).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
	w.DeleteCachePlaces()

	if err := w.RecalcPlaceSiblingsByCity(env.bizId, env.city.Id); err != nil {
		t.Fatalf("新增兄弟后重算互链失败：%v", err)
	}
	for _, d := range env.districts {
		reloaded := reloadPlaceForTest(t, w, d.Id)
		ids := parseSiblingsJSONForTest(t, reloaded)
		found := false
		for _, id := range ids {
			if id == newSibling.Id {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("新增兄弟 %d 后，分站 %d 的互链名单未包含它：%v", newSibling.Id, d.Id, ids)
		}
		if got, want := reloaded.ContentVersion, versions[d.Id]+1; got != want {
			t.Errorf("分站 %d 内容版本 = %d, want %d（R-625 ④ 兄弟站互链变化要推进版本）", d.Id, got, want)
		}
		if _, err := os.Stat(cacheFiles[d.Id]); !os.IsNotExist(err) {
			t.Errorf("分站 %d 的旧 HTML 缓存未被失效：stat err=%v", d.Id, err)
		}
		grid := w.PlaceSiblingPlaces(reloaded)
		titles := make([]string, 0, len(grid))
		for _, item := range grid {
			titles = append(titles, item.Title)
		}
		if !strings.Contains(strings.Join(titles, "|"), newSibling.Title) {
			t.Errorf("分站 %d 的互链 grid 未包含新增兄弟标题 %q：%v", d.Id, newSibling.Title, titles)
		}
	}

	// 第二次重算顺序仍然稳定（id ASC）。
	before := parseSiblingsJSONForTest(t, reloadPlaceForTest(t, w, env.districts[0].Id))
	if err := w.RecalcPlaceSiblingsByCity(env.bizId, env.city.Id); err != nil {
		t.Fatalf("再次重算互链失败：%v", err)
	}
	after := parseSiblingsJSONForTest(t, reloadPlaceForTest(t, w, env.districts[0].Id))
	if !equalUintSlices(before, after) {
		t.Fatalf("重复重算后互链名单顺序不稳定：%v -> %v", before, after)
	}
}

// TestPlaceSiblingsManualAndHubFilters 锁定 R-706 与 R-703 名单口径：
// 手工分站不参与 siblings 计算、不读 SiblingsJSON、不进枢纽互链；
// 枢纽页只列启用且已发布的批量分站，按 id ASC。
func TestPlaceSiblingsManualAndHubFilters(t *testing.T) {
	env := newPlaceSiblingsTestEnv(t, 2)
	w := env.w
	suffix := time.Now().UnixNano()
	now := time.Now().Unix()

	manual := &model.Place{
		Title:       fmt.Sprintf("手工分站-%d", suffix),
		UrlToken:    fmt.Sprintf("sib-manual-%d", suffix),
		Level:       0,
		BizId:       0,
		Status:      config.ContentStatusOK,
		PublishedAt: now,
	}
	unpublished := &model.Place{
		Title:       fmt.Sprintf("未发布分站-%d", suffix),
		UrlToken:    fmt.Sprintf("sib-unpub-%d", suffix),
		BizId:       env.bizId,
		Level:       2,
		ParentId:    env.city.Id,
		Status:      config.ContentStatusOK,
		PublishedAt: 0,
	}
	disabled := &model.Place{
		Title:       fmt.Sprintf("停用分站-%d", suffix),
		UrlToken:    fmt.Sprintf("sib-disabled-%d", suffix),
		BizId:       env.bizId,
		Level:       2,
		ParentId:    env.city.Id,
		Status:      config.ContentStatusDraft,
		PublishedAt: now,
	}
	extras := []*model.Place{manual, unpublished, disabled}
	for _, p := range extras {
		if err := w.DB.Create(p).Error; err != nil {
			t.Fatalf("创建测试分站失败：%v", err)
		}
	}
	t.Cleanup(func() {
		for _, p := range extras {
			_ = w.DB.Unscoped().Where("`id` = ?", p.Id).Delete(&model.Place{}).Error
		}
		w.DeleteCachePlaces()
	})
	w.DeleteCachePlaces()

	// R-706：手工分站不参与计算，也不读 SiblingsJSON。
	if err := w.RecalcPlaceSiblings(manual); err != nil {
		t.Fatalf("手工分站重算应安全跳过：%v", err)
	}
	manualReloaded := reloadPlaceForTest(t, w, manual.Id)
	if strings.TrimSpace(manualReloaded.SiblingsJSON) != "" {
		t.Errorf("手工分站不应被写入 siblings_json，实际 %q", manualReloaded.SiblingsJSON)
	}
	manualReloaded.SiblingsJSON = fmt.Sprintf("[%d]", env.city.Id)
	if got := w.PlaceSiblingPlaces(manualReloaded); len(got) != 0 {
		t.Errorf("手工分站不应读 SiblingsJSON 得到互链，实际 %d 条", len(got))
	}

	// 启用兄弟重算后，互链名单里不得混入手工/停用分站（R-706/R-701）。
	if err := w.RecalcPlaceSiblingsByCity(env.bizId, env.city.Id); err != nil {
		t.Fatalf("重算互链失败：%v", err)
	}
	ids := parseSiblingsJSONForTest(t, reloadPlaceForTest(t, w, env.districts[0].Id))
	for _, forbidden := range []uint{manual.Id, disabled.Id} {
		for _, id := range ids {
			if id == forbidden {
				t.Fatalf("互链名单不应包含手工/停用分站 %d：%v", forbidden, ids)
			}
		}
	}

	// 枢纽页互链名单：启用 + 已发布 + 批量分站，按 id ASC。
	hub := w.PlaceHubPlaces()
	hubIDs := make([]uint, 0, len(hub))
	for i, item := range hub {
		hubIDs = append(hubIDs, item.Id)
		if i > 0 && hub[i-1].Id >= item.Id {
			t.Fatalf("枢纽页名单顺序不是 id ASC：%d 在 %d 之后", item.Id, hub[i-1].Id)
		}
		if item.Link == "" {
			t.Errorf("枢纽页分站 %d 缺少链接", item.Id)
		}
	}
	for _, forbidden := range []uint{manual.Id, unpublished.Id, disabled.Id} {
		for _, id := range hubIDs {
			if id == forbidden {
				t.Errorf("枢纽页不应包含手工/未发布/停用分站 %d：%v", forbidden, hubIDs)
			}
		}
	}
	// 正向对照：城市 + 两个区县必须都在名单里。
	for _, want := range []uint{env.city.Id, env.districts[0].Id, env.districts[1].Id} {
		found := false
		for _, id := range hubIDs {
			if id == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("枢纽页缺少已发布批量分站 %d：%v", want, hubIDs)
		}
	}
}

// TestPlaceSiblingsLimit130 锁定 R-701 上限 130（超限截断，且保持 id ASC）。
func TestPlaceSiblingsLimit130(t *testing.T) {
	env := newPlaceSiblingsTestEnv(t, 0)
	w := env.w
	suffix := time.Now().UnixNano()
	now := time.Now().Unix()
	const extra = 140
	rows := make([]*model.Place, 0, extra)
	for i := 0; i < extra; i++ {
		rows = append(rows, &model.Place{
			Title:       fmt.Sprintf("上限测试站%d-%d", i, suffix),
			UrlToken:    fmt.Sprintf("sib-limit-%d-%d", i, suffix),
			BizId:       env.bizId,
			Level:       2,
			ParentId:    env.city.Id,
			Status:      config.ContentStatusOK,
			PublishedAt: now,
		})
	}
	if err := w.DB.Create(&rows).Error; err != nil {
		t.Fatalf("批量创建测试分站失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`biz_id` = ? AND `url_token` LIKE ?", env.bizId, "sib-limit-%").Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
	w.DeleteCachePlaces()

	siblings := w.PlaceSiblings(rows[0])
	if len(siblings) != placeSiblingsMax {
		t.Fatalf("互链名单上限 = %d, want %d（实际 %d）", len(siblings), placeSiblingsMax, len(siblings))
	}
	for i := 1; i < len(siblings); i++ {
		if siblings[i-1].Id >= siblings[i].Id {
			t.Fatalf("超过上限截断后顺序不是 id ASC：%d 在 %d 之后", siblings[i].Id, siblings[i-1].Id)
		}
	}

	// 解析侧同样限制上限（脏数据里塞了超过 130 个 id）。
	ids := make([]uint, 0, 200)
	for i := 1; i <= 200; i++ {
		ids = append(ids, uint(i))
	}
	raw, _ := json.Marshal(ids)
	parsed, ok := parsePlaceSiblingIDs(string(raw))
	if !ok {
		t.Fatal("合法 id 数组应解析成功")
	}
	if len(parsed) != placeSiblingsMax {
		t.Fatalf("解析后互链 id 数 = %d, want %d", len(parsed), placeSiblingsMax)
	}
	// 反向对照：非数组 JSON 必须判非法（不能把对象当名单）。
	if _, ok := parsePlaceSiblingIDs(`{"id":1}`); ok {
		t.Fatal("非数组 siblings_json 应判为非法")
	}
}

// TestLoadPlaceSettingAreaSitesPageDefaultsFalse 锁定 R-703/R-430：
// /cities 枢纽页互链开关默认关闭；显式 true 才开；显式 false 可关。
func TestLoadPlaceSettingAreaSitesPageDefaultsFalse(t *testing.T) {
	w := &Website{}
	w.LoadPlaceSetting("")
	if w.PluginPlace == nil || w.PluginPlace.AreaSitesPage {
		t.Fatal("AreaSitesPage 默认值应为 false（R-430）")
	}
	w.LoadPlaceSetting(`{"open":true}`)
	if w.PluginPlace.AreaSitesPage {
		t.Fatal("存量站点缺少 area_sites_page 键时应保持 false")
	}
	w.LoadPlaceSetting(`{"area_sites_page":true}`)
	if !w.PluginPlace.AreaSitesPage {
		t.Fatal("显式保存 area_sites_page=true 应开启")
	}
	w.LoadPlaceSetting(`{"area_sites_page":false}`)
	if w.PluginPlace.AreaSitesPage {
		t.Fatal("显式保存 area_sites_page=false 应关闭")
	}
}

// TestPlaceHubPlacesHidesChildrenOfDisabledParent 锁定 R-206：
// 上级分站停用后，其下级分站不得出现在 /cities 枢纽互链名单里。
func TestPlaceHubPlacesHidesChildrenOfDisabledParent(t *testing.T) {
	env := newPlaceSiblingsTestEnv(t, 2)
	w := env.w
	if err := w.DB.Model(&model.Place{}).
		Where("`id` = ?", env.city.Id).
		UpdateColumn("status", config.ContentStatusDraft).Error; err != nil {
		t.Fatalf("停用上级分站失败：%v", err)
	}
	w.DeleteCachePlaces()

	hub := w.PlaceHubPlaces()
	for _, item := range hub {
		if item == nil {
			continue
		}
		for _, hidden := range []uint{env.city.Id, env.districts[0].Id, env.districts[1].Id} {
			if item.Id == hidden {
				t.Fatalf("上级分站停用后，枢纽页仍出现分站 %d（R-206）", hidden)
			}
		}
	}
}

// TestPlaceSiblingPlacesUsesStoredIDs 锁定 R-702：互链名单优先读落库的
// siblings_json（只存 id 数组），而不是每次实时重算；空串/脏数据才回落实时计算。
func TestPlaceSiblingPlacesUsesStoredIDs(t *testing.T) {
	env := newPlaceSiblingsTestEnv(t, 2)
	w := env.w
	if err := w.RecalcPlaceSiblingsByCity(env.bizId, env.city.Id); err != nil {
		t.Fatalf("重算互链失败：%v", err)
	}
	target := env.districts[0]
	other := env.districts[1]

	// 把落库名单改成只含市级分站：渲染期必须按落库 id 拼装，而不是实时重算。
	if err := w.DB.Model(&model.Place{}).
		Where("`id` = ?", target.Id).
		UpdateColumn("siblings_json", fmt.Sprintf("[%d]", env.city.Id)).Error; err != nil {
		t.Fatalf("写入测试 siblings_json 失败：%v", err)
	}
	w.DeleteCachePlaces()
	reloaded := reloadPlaceForTest(t, w, target.Id)
	got := w.PlaceSiblingPlaces(reloaded)
	if len(got) != 1 || got[0].Id != env.city.Id {
		ids := make([]uint, 0, len(got))
		for _, item := range got {
			ids = append(ids, item.Id)
		}
		t.Fatalf("渲染名单应严格按落库 siblings_json 拼装，得到 %v, want [%d]", ids, env.city.Id)
	}

	// 空串（尚未重算过）：回落实时计算，名单应含其余兄弟 + 市级分站。
	reloaded.SiblingsJSON = ""
	fallback := w.PlaceSiblingPlaces(reloaded)
	if len(fallback) != 2 {
		t.Fatalf("空 siblings_json 应回落实时计算得 2 条（含 %d），实际 %d", other.Id, len(fallback))
	}
	// 脏数据（非数组）：不让页面报错，同样回落实时计算。
	reloaded.SiblingsJSON = `{"id":1}`
	if got := w.PlaceSiblingPlaces(reloaded); len(got) != 2 {
		t.Fatalf("脏 siblings_json 应回落实时计算得 2 条，实际 %d", len(got))
	}
}

// TestPlaceSiblingsTriggerAndCacheJobWiring 是源码接线护栏：
// SavePlace/DeletePlace 调度去抖重算、批量流程尾部重算、BuildHtmlCache 挂 place job。
func TestPlaceSiblingsTriggerAndCacheJobWiring(t *testing.T) {
	checks := []struct {
		file string
		fn   string
		need []string
	}{
		{"place.go", "SavePlace", []string{
			"!req.SuppressSiblings",
			"schedulePlaceSiblingsRecalc(place.BizId, place.ParentId",
			"schedulePlaceSiblingsRecalc(oldBizId, oldParentId",
		}},
		{"place.go", "DeletePlace", []string{"schedulePlaceSiblingsRecalc(place.BizId, place.ParentId"}},
		{"placeBatch.go", "executeBatchPlaces", []string{"recalcPlaceSiblingsForBatch("}},
		{"placeBatch.go", "BatchDeletePlaces", []string{"recalcPlaceSiblingsForBatch("}},
		{"htmlCache.go", "BuildHtmlCache", []string{"w.BuildPlaceCache(ctx)"}},
		{"placeSiblings.go", "recalcPlaceSiblingsCity", []string{"BumpPlaceContentVersion("}},
	}
	for _, c := range checks {
		src := readFuncSourceByName(t, c.file, c.fn)
		for _, needle := range c.need {
			if !strings.Contains(src, needle) {
				t.Errorf("%s 缺少 %q（接线缺失会让 R-701/R-625 ④/D3 静默失效）", c.fn, needle)
			}
		}
	}

	// 反向对照：用同一个字符串检查逻辑，缺锚点的合成源码必须被抓到。
	checkMissing := func(src string, need []string) []string {
		var missing []string
		for _, n := range need {
			if !strings.Contains(src, n) {
				missing = append(missing, n)
			}
		}
		return missing
	}
	if got := checkMissing(`func executeBatchPlaces() {}`, []string{"recalcPlaceSiblingsForBatch("}); len(got) != 1 {
		t.Fatalf("反向对照失效：缺锚点的源码应报告 1 处缺失，实际 %v", got)
	}
}
