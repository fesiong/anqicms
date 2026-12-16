package controller

import (
	"os"
	"strings"
	"testing"
)

// B12 护栏：/cities 枢纽页互链区块（R-703 / R-704 / 验收 D2）。
//
// 锁三件事：
//  1. PlaceIndex 的互链开关取自 PluginPlace.AreaSitesPage，且只在开启时查询枢纽名单；
//  2. 开关变量与名单在模板存在性检查/渲染之前注入；
//  3. 默认模板 place/index.html 的枢纽区块与 place/detail.html 的互链 grid 换行合法。

// checkPlaceIndexAreaSitesGate 校验 PlaceIndex 的互链开关接线，返回缺失项。
// 独立成纯函数便于在测试里用合成源码做反向对照。
func checkPlaceIndexAreaSitesGate(src string) []string {
	var errs []string
	need := func(needle, why string) int {
		at := strings.Index(src, needle)
		if at < 0 {
			errs = append(errs, why)
		}
		return at
	}
	fieldAt := need("PluginPlace.AreaSitesPage", "PlaceIndex 没有读取 PluginPlace.AreaSitesPage 开关（R-703）")
	viewPageAt := need(`ViewData("areaSitesPage"`, "PlaceIndex 没有向模板注入 areaSitesPage 变量（R-703）")
	viewSitesAt := need(`ViewData("areaSites"`, "PlaceIndex 没有向模板注入 areaSites 名单")
	guardAt := need("if areaSitesPage", "PlaceIndex 的枢纽名单查询没有用 areaSitesPage 开关门控（关闭时不应查库/渲染）")
	hubAt := need("PlaceHubPlaces()", "PlaceIndex 没有调用 PlaceHubPlaces 获取枢纽名单")
	tplAt := need("TemplateExist(", "PlaceIndex 缺少模板存在性检查")
	renderAt := need("renderView(", "PlaceIndex 缺少渲染调用")

	if fieldAt >= 0 && viewPageAt >= 0 && fieldAt > viewPageAt {
		errs = append(errs, "PlaceIndex 必须先读取 AreaSitesPage 开关再注入模板变量")
	}
	if viewPageAt >= 0 && tplAt >= 0 && viewPageAt > tplAt {
		errs = append(errs, "areaSitesPage 变量必须在模板存在性检查之前注入")
	}
	if viewSitesAt >= 0 && renderAt >= 0 && viewSitesAt > renderAt {
		errs = append(errs, "areaSites 名单必须在渲染之前注入")
	}
	if guardAt >= 0 && hubAt >= 0 && hubAt < guardAt {
		errs = append(errs, "PlaceHubPlaces 查询必须在 if areaSitesPage 门控内（关闭时页面仍 200 且不查互链）")
	}
	return errs
}

func TestPlaceIndexAreaSitesGate(t *testing.T) {
	src := readFuncSource(t, "place.go", "PlaceIndex")
	if errs := checkPlaceIndexAreaSitesGate(src); len(errs) > 0 {
		t.Fatalf("PlaceIndex 互链开关接线异常：\n- %s", strings.Join(errs, "\n- "))
	}

	// 反向对照：去掉开关门控的合成源码必须被抓到，证明上面的校验不是空转。
	bad := strings.Replace(src, "if areaSitesPage {", "if true {", 1)
	if bad == src {
		t.Fatal("反向对照锚点失效：源码里找不到 `if areaSitesPage {`，请同步更新断言")
	}
	if errs := checkPlaceIndexAreaSitesGate(bad); len(errs) == 0 {
		t.Fatal("反向对照失效：去掉 areaSitesPage 门控后仍判定合格")
	}
	bad = strings.Replace(src, `ctx.ViewData("areaSitesPage", areaSitesPage)`, "", 1)
	if bad == src {
		t.Fatal("反向对照锚点失效：源码里找不到 areaSitesPage 注入行")
	}
	if errs := checkPlaceIndexAreaSitesGate(bad); len(errs) == 0 {
		t.Fatal("反向对照失效：删掉 areaSitesPage 注入后仍判定合格")
	}
}

// checkPlaceIndexTemplateHub 校验枢纽页模板的互链区块受 areaSitesPage 条件包裹。
func checkPlaceIndexTemplateHub(tpl string) []string {
	var errs []string
	ifAt := strings.Index(tpl, "{% if areaSitesPage %}")
	if ifAt < 0 {
		errs = append(errs, "place/index.html 缺少 {% if areaSitesPage %} 条件包裹（关闭时仍会渲染互链区块）")
	}
	hubAt := strings.Index(tpl, `data-area-sites="hub"`)
	if hubAt < 0 {
		errs = append(errs, "place/index.html 缺少 data-area-sites=\"hub\" 枢纽互链区块")
	}
	forAt := strings.Index(tpl, "{% for item in areaSites %}")
	if forAt < 0 {
		errs = append(errs, "place/index.html 缺少 areaSites 遍历")
	}
	if ifAt >= 0 && hubAt >= 0 && hubAt < ifAt {
		errs = append(errs, "area-sites 区块必须在 {% if areaSitesPage %} 之后")
	}
	if hubAt >= 0 && forAt >= 0 && forAt < hubAt {
		errs = append(errs, "areaSites 遍历必须在 area-sites 区块内")
	}
	if ifAt >= 0 && forAt >= 0 {
		tail := tpl[forAt:]
		if !strings.Contains(tail, "item.Link") || !strings.Contains(tail, "item.Title") {
			errs = append(errs, "place/index.html 的枢纽列表项必须输出 link 与 title")
		}
		if strings.Count(tpl[ifAt:], "{% endif %}") < 2 {
			errs = append(errs, "place/index.html 的 areaSitesPage 条件缺少闭合 {% endif %}")
		}
	}
	return errs
}

// checkPlaceDetailTemplateSiblings 校验分站详情模板接入 placeSiblings 标签并渲染 grid。
func checkPlaceDetailTemplateSiblings(tpl string) []string {
	var errs []string
	startAt := strings.Index(tpl, "{% placeSiblings siblings %}")
	if startAt < 0 {
		errs = append(errs, "place/detail.html 缺少 {% placeSiblings siblings %} 标签（R-704）")
	}
	endAt := strings.Index(tpl, "{% endplaceSiblings %}")
	if endAt < 0 {
		errs = append(errs, "place/detail.html 缺少 {% endplaceSiblings %}")
	}
	if startAt >= 0 && endAt >= 0 && endAt < startAt {
		errs = append(errs, "place/detail.html 的 endplaceSiblings 必须在 placeSiblings 之后")
	}
	if startAt >= 0 && endAt > startAt {
		body := tpl[startAt:endAt]
		if !strings.Contains(body, "{% if siblings %}") {
			errs = append(errs, "place/detail.html 互链 grid 必须用 {% if siblings %} 包裹（无数据输出空，不报错）")
		}
		if !strings.Contains(body, "{% for item in siblings %}") {
			errs = append(errs, "place/detail.html 缺少 siblings 遍历")
		}
		if !strings.Contains(body, `data-area-sites="siblings"`) {
			errs = append(errs, "place/detail.html 缺少 data-area-sites=\"siblings\" 互链 grid 容器")
		}
		if !strings.Contains(body, "item.Link") || !strings.Contains(body, "item.Title") {
			errs = append(errs, "place/detail.html 的互链条目必须输出 link 与 title")
		}
	}
	return errs
}

func TestDefaultPlaceTemplatesWireHubAndSiblings(t *testing.T) {
	indexTpl, err := os.ReadFile("../template/default/place/index.html")
	if err != nil {
		t.Fatalf("读取 place/index.html 失败：%v", err)
	}
	if errs := checkPlaceIndexTemplateHub(string(indexTpl)); len(errs) > 0 {
		t.Fatalf("place/index.html 互链区块异常：\n- %s", strings.Join(errs, "\n- "))
	}
	// 反向对照：删掉 areaSitesPage 条件后必须判定异常。
	badIndex := strings.Replace(string(indexTpl), "{% if areaSitesPage %}", "", 1)
	if badIndex == string(indexTpl) {
		t.Fatal("反向对照锚点失效：index.html 里找不到 {% if areaSitesPage %}")
	}
	if errs := checkPlaceIndexTemplateHub(badIndex); len(errs) == 0 {
		t.Fatal("反向对照失效：去掉 areaSitesPage 条件后 index.html 仍判定合格")
	}

	detailTpl, err := os.ReadFile("../template/default/place/detail.html")
	if err != nil {
		t.Fatalf("读取 place/detail.html 失败：%v", err)
	}
	if errs := checkPlaceDetailTemplateSiblings(string(detailTpl)); len(errs) > 0 {
		t.Fatalf("place/detail.html 互链 grid 异常：\n- %s", strings.Join(errs, "\n- "))
	}
	// 反向对照：去掉 placeSiblings 标签后必须判定异常。
	badDetail := strings.Replace(string(detailTpl), "{% placeSiblings siblings %}", "", 1)
	if badDetail == string(detailTpl) {
		t.Fatal("反向对照锚点失效：detail.html 里找不到 {% placeSiblings siblings %}")
	}
	if errs := checkPlaceDetailTemplateSiblings(badDetail); len(errs) == 0 {
		t.Fatal("反向对照失效：去掉 placeSiblings 标签后 detail.html 仍判定合格")
	}
}
