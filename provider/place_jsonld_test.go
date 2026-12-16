package provider

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

// B10.1 护栏：分站 JSON-LD（R-611 ~ R-614、R-901）与 max-snippet（R-621）。
//
// 反向对照（逐条实测会变红）：
//  1. 去掉 buildPlaceDetailJsonLd 里的 SubsiteJsonLd 开关判断 → 关闭开关用例变红；
//  2. 去掉手工分站（Level=0 && BizId=0）判断 → 手工分站用例变红；
//  3. 去掉 addressLocality/addressCountry 覆盖 → R-614 字段断言变红；
//  4. 去掉 placeBoundFaqItems 的 place_id 条件 → 绑定/未绑定隔离用例变红；
//  5. 模板去掉 {% if maxSnippet %} 或在 Common 里不注入变量 → 模板接线用例变红。

type placeJsonLdTestEnv struct {
	w     *Website
	place *model.Place
	biz   *model.GeoBusiness
}

func newPlaceJsonLdTestEnv(t *testing.T) *placeJsonLdTestEnv {
	t.Helper()
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入区域种子失败：%v", err)
	}

	code := "tjsonld" + time.Now().Format("150405000")
	name := "JSON-LD 测试业务"
	keyword := "广告投放"
	biz, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
		Name:       &name,
		PinyinCode: &code,
		Keyword:    &keyword,
	})
	if err != nil {
		t.Skipf("创建测试业务线失败（跳过）：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Where("`id` = ?", biz.Id).Delete(&model.GeoBusiness{}).Error
	})

	place := &model.Place{
		Title:       "思明区广告投放",
		UrlToken:    "siming-jsonld-test",
		BizId:       biz.Id,
		RegionId:    350203,
		Level:       3,
		Status:      config.ContentStatusOK,
		PublishedAt: time.Now().Unix(),
	}
	if err := w.DB.Create(place).Error; err != nil {
		t.Fatalf("创建测试分站失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", place.Id).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
	w.DeleteCachePlaces()

	oldPlace := w.PluginPlace
	w.PluginPlace = &config.PluginPlaceConfig{
		Open:          true,
		UrlType:       config.PlaceUrlTypeDirectory,
		SubsiteJsonLd: true,
	}
	t.Cleanup(func() { w.PluginPlace = oldPlace })

	oldJsonLd := w.PluginJsonLd
	w.PluginJsonLd = &config.PluginJsonLdConfig{
		Open:             true,
		OrganizationName: "旧组织名称",
		OrganizationUrl:  "https://old.example.com",
	}
	t.Cleanup(func() { w.PluginJsonLd = oldJsonLd })

	oldGeo := w.PluginGeo
	w.PluginGeo = &config.PluginGeoConfig{
		Open:            true,
		Name:            "测试广告投放有限公司",
		Telephone:       "400-123-4567",
		StreetAddress:   "文三路 100 号",
		AddressLocality: "杭州市",
		AddressRegion:   "浙江省",
		PostalCode:      "310000",
		AddressCountry:  "CN",
	}
	t.Cleanup(func() { w.PluginGeo = oldGeo })

	return &placeJsonLdTestEnv{w: w, place: place, biz: biz}
}

func (env *placeJsonLdTestEnv) webInfo(canonical string) *response.WebInfo {
	return &response.WebInfo{
		PageName:     "placeDetail",
		CanonicalUrl: canonical,
	}
}

func TestBuildPlaceDetailJsonLdLocalBusiness(t *testing.T) {
	env := newPlaceJsonLdTestEnv(t)
	canonical := "https://jsonld.example.com/siming-jsonld-test/"
	list := env.w.buildPlaceDetailJsonLd(map[string]interface{}{"place": env.place}, env.webInfo(canonical))
	if len(list) != 1 {
		t.Fatalf("应只输出 LocalBusiness 一个节点（无绑定 FAQ 文档），实际 %d：%#v", len(list), list)
	}
	node, ok := list[0].(iris.Map)
	if !ok {
		t.Fatalf("节点类型错误：%T", list[0])
	}
	if node["@type"] != "LocalBusiness" {
		t.Fatalf("@type = %v, want LocalBusiness（即使 GEO 实体类型是其它组织也要覆盖）", node["@type"])
	}
	if node["url"] != canonical || node["@id"] != canonical {
		t.Fatalf("url/@id 应为分站 canonical %q，实际 url=%v @id=%v", canonical, node["url"], node["@id"])
	}
	// R-611：复用 GEO 实体（applyGeoOrganizationJsonLd）的名称与地址。
	if node["name"] != "测试广告投放有限公司" {
		t.Fatalf("name = %v, want GEO 实体名称", node["name"])
	}
	if node["areaServed"] != "福建省 厦门市 思明区" {
		t.Fatalf("areaServed = %v, want 叶子区域全名（merger_name）", node["areaServed"])
	}
	if node["knowsAbout"] != "广告投放" {
		t.Fatalf("knowsAbout = %v, want 业务线 keyword", node["knowsAbout"])
	}
	addr, ok := node["address"].(iris.Map)
	if !ok {
		t.Fatalf("address 节点缺失或类型错误：%#v", node["address"])
	}
	if addr["addressLocality"] != "思明区" {
		t.Fatalf("addressLocality = %v, want 叶子区域名 思明区（R-614）", addr["addressLocality"])
	}
	if addr["addressCountry"] != "CN" {
		t.Fatalf("addressCountry = %v, want 区域 CountryCode CN（R-614）", addr["addressCountry"])
	}
	if addr["streetAddress"] != "文三路 100 号" {
		t.Fatalf("streetAddress 被覆盖丢了：%v", addr["streetAddress"])
	}

	// 主站页行为不变：buildOrganizationJsonLd 仍是 GEO 实体的城市，不被分站叶子区域改写。
	mainOrg := env.w.buildOrganizationJsonLd()
	mainAddr, _ := mainOrg["address"].(iris.Map)
	if mainAddr["addressLocality"] != "杭州市" {
		t.Fatalf("主站页 addressLocality 被污染：%v", mainAddr["addressLocality"])
	}
}

func TestBuildPlaceDetailJsonLdHonorsSwitchesAndManualPlace(t *testing.T) {
	env := newPlaceJsonLdTestEnv(t)
	canonical := "https://jsonld.example.com/siming-jsonld-test/"
	view := map[string]interface{}{"place": env.place}
	info := env.webInfo(canonical)

	// R-613：SubsiteJsonLd 关闭 → 不注入任何分站 schema。
	env.w.PluginPlace.SubsiteJsonLd = false
	if got := env.w.buildPlaceDetailJsonLd(view, info); len(got) != 0 {
		t.Fatalf("关闭 SubsiteJsonLd 后不应输出任何节点，实际 %#v", got)
	}
	env.w.PluginPlace.SubsiteJsonLd = true

	// R-901：手工分站（Level=0 && BizId=0）不生效。
	manual := *env.place
	manual.Level = 0
	manual.BizId = 0
	if got := env.w.buildPlaceDetailJsonLd(map[string]interface{}{"place": &manual}, info); len(got) != 0 {
		t.Fatalf("手工分站不应输出分站 JSON-LD，实际 %#v", got)
	}

	// 正向对照：同一份数据在开关开启、批量分站时确实有输出，
	// 否则上面两条"不输出"断言可能因为函数整体坏掉而空转。
	if got := env.w.buildPlaceDetailJsonLd(view, info); len(got) == 0 {
		t.Fatal("批量分站开启开关时应输出 LocalBusiness")
	}
}

func TestBuildPlaceDetailJsonLdFaqFromBoundArchives(t *testing.T) {
	env := newPlaceJsonLdTestEnv(t)
	w := env.w

	table := fmt.Sprintf("tmp_place_faq_jsonld_%d", time.Now().UnixNano())
	if err := w.DB.Exec("CREATE TABLE `" + table + "` (`id` bigint NOT NULL, `faq` longtext, PRIMARY KEY (`id`))").Error; err != nil {
		t.Skipf("创建临时表失败（跳过）：%v", err)
	}
	t.Cleanup(func() { _ = w.DB.Exec("DROP TABLE IF EXISTS `" + table + "`").Error })

	module := &model.Module{
		TableName: table,
		Name:      "分站 FAQ 测试模型",
		UrlToken:  "placefaqtest",
		Status:    config.ContentStatusOK,
		Fields: []config.CustomField{{
			FieldName:  "faq",
			Name:       "常见问题",
			Type:       config.CustomFieldTypeTexts,
			SchemaRole: config.SchemaRoleFaq,
		}},
	}
	if err := w.DB.Create(module).Error; err != nil {
		t.Fatalf("创建测试模型失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", module.Id).Delete(&model.Module{}).Error
		w.DeleteCacheModules()
	})

	newArchive := func(title, token string, placeId uint, faqJSON string) *model.Archive {
		archive := &model.Archive{
			Title:    title,
			UrlToken: token,
			ModuleId: module.Id,
			PlaceId:  placeId,
		}
		if err := w.DB.Create(archive).Error; err != nil {
			t.Fatalf("创建测试文档失败：%v", err)
		}
		if err := w.DB.Exec("INSERT INTO `"+table+"` (`id`, `faq`) VALUES (?, ?)", archive.Id, faqJSON).Error; err != nil {
			t.Fatalf("写入 FAQ 数据失败：%v", err)
		}
		t.Cleanup(func() {
			_ = w.DB.Unscoped().Where("`id` = ?", archive.Id).Delete(&model.Archive{}).Error
			w.DeleteArchiveExtraCache(archive.Id)
		})
		return archive
	}

	newArchive("分站 FAQ 绑定文档", "siming-faq-bound", env.place.Id,
		`[{"key":"能上门吗","value":"可以上门服务"}]`)
	// 未绑定到该分站的文档：它的 FAQ 不能串进分站页。
	newArchive("未绑定 FAQ 文档", "siming-faq-unbound", 0,
		`[{"key":"未绑定的问题","value":"不应出现"}]`)
	w.DeleteCacheModules()

	canonical := "https://jsonld.example.com/siming-jsonld-test/"
	info := env.webInfo(canonical)
	list := w.buildPlaceDetailJsonLd(map[string]interface{}{"place": env.place}, info)
	if len(list) != 2 {
		t.Fatalf("应输出 LocalBusiness + FAQPage 两个节点，实际 %d：%#v", len(list), list)
	}
	var faq iris.Map
	for _, item := range list {
		if node, ok := item.(iris.Map); ok && node["@type"] == "FAQPage" {
			faq = node
		}
	}
	if faq == nil {
		t.Fatalf("缺少 FAQPage 节点：%#v", list)
	}
	if faq["@id"] != canonical+"#faq" {
		t.Fatalf("FAQPage @id = %v, want 分站 canonical + #faq", faq["@id"])
	}
	questions, _ := faq["mainEntity"].([]interface{})
	if len(questions) != 1 {
		t.Fatalf("FAQ 条目数 = %d, want 1（只收绑定到该分站的文档）", len(questions))
	}
	first, _ := questions[0].(iris.Map)
	if first["name"] != "能上门吗" {
		t.Fatalf("FAQ 问题 = %v, want 能上门吗", first["name"])
	}

	// R-613：关闭开关时 FAQPage 也必须一起消失。
	w.PluginPlace.SubsiteJsonLd = false
	if got := w.buildPlaceDetailJsonLd(map[string]interface{}{"place": env.place}, info); len(got) != 0 {
		t.Fatalf("关闭 SubsiteJsonLd 后仍输出了节点（含 FAQPage）：%#v", got)
	}
}

func TestPlaceJsonLdDispatchWired(t *testing.T) {
	src, err := os.ReadFile("jsonLd.go")
	if err != nil {
		t.Fatalf("读取 jsonLd.go 失败：%v", err)
	}
	text := string(src)
	if !strings.Contains(text, `case "placeDetail":`) || !strings.Contains(text, "w.buildPlaceDetailJsonLd(viewData, webInfo)") {
		t.Fatal("GetJsonLd 的分发 switch 未接入 placeDetail/buildPlaceDetailJsonLd，R-611 无入口")
	}
}

func TestSettingDefaultsForPlaceJsonLdAndMaxSnippet(t *testing.T) {
	w := &Website{}
	w.LoadIndexSetting("")
	if w.Index == nil || !w.Index.MaxSnippet {
		t.Fatal("Index.MaxSnippet 默认值应为 true（R-430）")
	}
	w.LoadIndexSetting(`{"seo_title":"存量站点"}`)
	if !w.Index.MaxSnippet {
		t.Fatal("存量站点缺少 max_snippet 键时应保持 true")
	}
	w.LoadIndexSetting(`{"max_snippet":false}`)
	if w.Index.MaxSnippet {
		t.Fatal("显式保存 max_snippet=false 应关闭")
	}

	w.LoadPlaceSetting("")
	if w.PluginPlace == nil || !w.PluginPlace.SubsiteJsonLd {
		t.Fatal("PluginPlace.SubsiteJsonLd 默认值应为 true（R-430）")
	}
	w.LoadPlaceSetting(`{"open":true}`)
	if !w.PluginPlace.SubsiteJsonLd {
		t.Fatal("存量站点缺少 subsite_json_ld 键时应保持 true")
	}
	w.LoadPlaceSetting(`{"subsite_json_ld":false}`)
	if w.PluginPlace.SubsiteJsonLd {
		t.Fatal("显式保存 subsite_json_ld=false 应关闭")
	}
}

func TestMaxSnippetTemplateWiring(t *testing.T) {
	meta := `<meta name="robots" content="index,follow,max-snippet:-1,max-image-preview:large">`
	for _, file := range []string{"../template/default/base.html", "../template/shop/base.html"} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("读取 %s 失败：%v", file, err)
		}
		src := string(data)
		if strings.Count(src, meta) != 1 {
			t.Fatalf("%s 中 max-snippet robots meta 应恰好出现 1 次", file)
		}
		ifAt := strings.Index(src, "{% if maxSnippet %}")
		metaAt := strings.Index(src, meta)
		endIfAt := strings.Index(src[metaAt:], "{% endif %}")
		if ifAt < 0 || metaAt < 0 || endIfAt < 0 || !(ifAt < metaAt) {
			t.Fatalf("%s 的 robots meta 必须包在 {%s if maxSnippet %s} 条件里（当前 if=%d meta=%d endif=%d）", file, "%", "%", ifAt, metaAt, endIfAt)
		}
	}

	common, err := os.ReadFile("../controller/common.go")
	if err != nil {
		t.Fatalf("读取 controller/common.go 失败：%v", err)
	}
	if !strings.Contains(string(common), `ViewData("maxSnippet"`) || !strings.Contains(string(common), "currentSite.Index.MaxSnippet") {
		t.Fatal("Common 中间件未注入 maxSnippet 模板变量（R-621）")
	}

	systemTag, err := os.ReadFile("../tags/system.go")
	if err != nil {
		t.Fatalf("读取 tags/system.go 失败：%v", err)
	}
	if !strings.Contains(string(systemTag), `fieldName == "MaxSnippet"`) {
		t.Fatal("system 标签未暴露 MaxSnippet 字段（R-621 变量出口）")
	}
}
