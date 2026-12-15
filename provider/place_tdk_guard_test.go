package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

// placeTdkVarLiterals 是分站 TDK 的变量占位符（R-401）。
var placeTdkVarLiterals = []string{
	"{country}", "{province}", "{city}", "{district}", "{region}",
	"{districts}", "{business}", "{keyword}", "{phone}", "{company}",
	"{address}", "{updated}",
}

// findPlaceVarLiterals 返回文件里含有分站变量占位符的字符串常量。
//
// 只看字符串常量，不看注释 —— 注释里写"{district}"是说明，
// 字符串常量里出现才是真的在拼模板。
func findPlaceVarLiterals(t *testing.T, file string) []string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, file, nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析 %s 失败：%v", file, err)
	}
	var hits []string
	ast.Inspect(f, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		value, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		for _, ph := range placeTdkVarLiterals {
			if strings.Contains(value, ph) {
				hits = append(hits, ph+" @ "+file)
				break
			}
		}
		return true
	})
	return hits
}

// TestPlaceTdkParsingLivesInOneFile 锁定「分站 TDK 的变量替换只有一处」。
//
// 同一套变量如果散落在多处（控制器一份、缓存一份、标签一份），
// 改了一处另两处不跟着改，就会出现"直出页标题正常、缓存页标题带占位符"
// 这类只在命中缓存时显形的问题。
//
// 允许出现变量字面量的地方只有两个：
//   - provider/placeTdk.go：解析本体；
//   - provider/geoBusiness.go：业务线的默认模板文案（是模板，不是解析）。
func TestPlaceTdkParsingLivesInOneFile(t *testing.T) {
	parserHits := findPlaceVarLiterals(t, "placeTdk.go")
	if len(parserHits) == 0 {
		t.Fatal("provider/placeTdk.go 里一个分站变量都没有：解析函数被掏空了")
	}
	for _, ph := range placeTdkVarLiterals {
		found := false
		for _, hit := range parserHits {
			if strings.HasPrefix(hit, ph+" @") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("provider/placeTdk.go 没有处理变量 %s", ph)
		}
	}

	allowed := map[string]bool{
		"provider/placeTdk.go":    true,
		"provider/geoBusiness.go": true,
	}
	roots := []string{".."}
	scanned := 0
	for _, root := range roots {
		err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil {
				return nil
			}
			if info.IsDir() {
				name := info.Name()
				if name == "node_modules" || name == "vendor" || name == ".git" ||
					name == "anqicms-admin" || name == "graphify-out" || name == "release" ||
					name == "doc" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			// 测试的工作目录是 provider/，统一成仓库相对路径再比白名单。
			rel := strings.TrimPrefix(path, "../")
			if allowed[rel] {
				return nil
			}
			scanned++
			for _, hit := range findPlaceVarLiterals(t, path) {
				t.Errorf("%s 出现了分站 TDK 变量 %s：变量替换必须收敛到 provider/placeTdk.go", rel, hit)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("扫描源码失败：%v", err)
		}
	}
	if scanned < 50 {
		t.Errorf("只扫描了 %d 个源文件，扫描范围可能失效", scanned)
	}
}

// TestPlaceTdkNeverUsesWallClock 锁定「{updated} 不许用当前时间」（R-402）。
//
// 用了 time.Now()，每次渲染都显示"刚刚更新"，而内容其实没变 ——
// AI 侧据此判断内容新鲜度会一直判错，ETag/内容指纹也跟着失真。
func TestPlaceTdkNeverUsesWallClock(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "placeTdk.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("解析 placeTdk.go 失败：%v", err)
	}
	ast.Inspect(f, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok || ident.Name != "time" || sel.Sel.Name != "Now" {
			return true
		}
		t.Errorf("provider/placeTdk.go 里出现了 time.Now()：{updated} 必须跟随内容版本而不是墙上时钟（文件 %s）",
			fset.Position(sel.Pos()))
		return true
	})
	// {updated} 的取值来源必须是内容版本/更新时间
	data, err := os.ReadFile("placeTdk.go")
	if err != nil {
		t.Fatalf("读取 placeTdk.go 失败：%v", err)
	}
	src := string(data)
	if !strings.Contains(src, "ContentVersion") {
		t.Error("placeTdk.go 没有引用 ContentVersion：{updated} 必须跟随内容版本")
	}
	if !strings.Contains(src, "UpdatedTime") {
		t.Error("placeTdk.go 没有引用 UpdatedTime：{updated} 必须回落到分站更新时间")
	}
}

// TestPlaceTdkCalledFromThreePlaces 锁定「三处联动」（R-401）。
//
// 直出页、静态缓存、模板标签三处必须都调同一个解析函数：
// 少一处，那个入口就会输出带占位符的标题
// （"思明区{keyword}_厂家" 这种半成品直接暴露给搜索引擎）。
func TestPlaceTdkCalledFromThreePlaces(t *testing.T) {
	calls := []struct {
		file string
		fn   string
	}{
		{"../controller/place.go", "PlacePage"},
		{"htmlCache.go", "BuildSinglePlaceCache"},
		{"../tags/tdk.go", "Execute"},
	}
	for _, c := range calls {
		src := readFuncSourceByName(t, c.file, c.fn)
		if !strings.Contains(src, "ParsePlaceTdk(") {
			t.Errorf("%s 的 %s 没有调用 ParsePlaceTdk：三处联动缺一处，该入口会输出带占位符的标题",
				c.file, c.fn)
		}
	}
	// tags/tdk.go 的 currentItem switch 必须认分站页，
	// 否则模板里 {title} 之类取不到分站字段。
	tdkSrc := readFuncSourceByName(t, "../tags/tdk.go", "Execute")
	for _, marker := range []string{"placeDetail", "placeIndex"} {
		if !strings.Contains(tdkSrc, marker) {
			t.Errorf("tags/tdk.go 的 switch 缺少 %s 分支：分站页取不到分站字段", marker)
		}
	}
}

// TestPlaceTdkReplacerKeepsDistrictsIntact 锁定 {districts} 不被拆开。
//
// {district} 是 {districts} 的前缀：一旦有人把 Replacer 换成逐个
// strings.Replace（先替 {district}），"思明区|海沧区" 就会变成 "思明区s|海沧区s"。
func TestPlaceTdkReplacerKeepsDistrictsIntact(t *testing.T) {
	vars := placeTdkVars{
		District:  "思明区",
		Districts: "思明区|海沧区|湖里区",
	}
	got := strings.NewReplacer(vars.replacerPairs()...).Replace("服务{districts}")
	if got != "服务思明区|海沧区|湖里区" {
		t.Errorf("{districts} 被拆开了，实际输出 %q", got)
	}
	got = strings.NewReplacer(vars.replacerPairs()...).Replace("服务{district}")
	if got != "服务思明区" {
		t.Errorf("{district} 替换错误，实际输出 %q", got)
	}
	// 反向对照：换成逐个 strings.Replace（先替短的），结果就会被拆开 ——
	// 说明这条断言真的在守东西，而不是恒真。
	naive := strings.ReplaceAll("服务{districts}", "{district}", "D")
	naive = strings.ReplaceAll(naive, "{districts}", "DS")
	if naive == got {
		t.Error("反向对照失效：逐个替换的结果竟与 Replacer 相同，说明这个断言抓不住问题")
	}
	t.Logf("逐个替换（先替短模式）时的输出：%q", naive)
}

// TestPlaceTdkResolvesRegionVariables 验证区域变量的实际取值。
func TestPlaceTdkResolvesRegionVariables(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}

	cases := []struct {
		regionId uint
		want     []string
		notWant  []string
	}{
		// 福建省 / 厦门市 / 思明区
		{350203, []string{"福建省", "厦门市", "思明区"}, nil},
		// 直辖市：北京市（is_city=1）/ 朝阳区
		{110105, []string{"北京市", "朝阳区"}, nil},
	}
	for _, c := range cases {
		path := w.GetRegionPath(c.regionId)
		if len(path) == 0 {
			t.Skipf("区域 %d 不在库里，跳过", c.regionId)
		}
		country, province, city, district := placeRegionVars(path)
		got := strings.Join([]string{province, city, district}, "|")
		for _, want := range c.want {
			if !strings.Contains(got, want) {
				t.Errorf("区域 %d 的变量取值 %q 里没有 %q", c.regionId, got, want)
			}
		}
		if country != "" {
			t.Errorf("国内分站的 {country} 应为空，实际 %q", country)
		}
	}
}

// TestPlaceTdkUpdatedFollowsContentVersion 锁定 {updated} 的取值来源。
func TestPlaceTdkUpdatedFollowsContentVersion(t *testing.T) {
	ts := time.Now().Add(-48 * time.Hour).Unix()
	place := &model.Place{UpdatedTime: ts, ContentVersion: 3}
	got := placeUpdatedText(place)
	want := time.Unix(ts, 0).Format("2006-01-02 15:04:05")
	if got != want {
		t.Errorf("{updated} 期望 %q，实际 %q", want, got)
	}
	// 版本为 0 时回落到更新时间
	place.ContentVersion = 0
	if got := placeUpdatedText(place); got != want {
		t.Errorf("版本为 0 时 {updated} 期望 %q，实际 %q", want, got)
	}
	// 没有任何时间信息时为空（占位符会被删掉，而不是显示 1970 年）
	empty := &model.Place{}
	if got := placeUpdatedText(empty); got != "" {
		t.Errorf("无更新时间时 {updated} 应为空，实际 %q", got)
	}
}

// TestParsePlaceTdkFallbackChain 锁定按段回落（R-410）。
//
// 三段独立判断：标题/关键词/描述各走各的链，
// 不能因为标题有值就把关键词、描述也一起"整块回落"。
func TestParsePlaceTdkFallbackChain(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}
	biz := newBatchTestBusiness(t, w)

	// 1、Place 自身有 SEO 标题 → 用自己的
	webInfo := &response.WebInfo{}
	place := &model.Place{Title: "思明区分站", SeoTitle: "自己的标题", BizId: biz.Id, RegionId: 350203}
	w.ParsePlaceTdk(place, webInfo)
	if webInfo.Title != "自己的标题" {
		t.Errorf("分站自有 SEO 标题应优先，实际 %q", webInfo.Title)
	}

	// 2、Place 自身为空 → 回落业务线模板
	webInfo = &response.WebInfo{}
	place = &model.Place{Title: "思明区分站", BizId: biz.Id, RegionId: 350203}
	w.ParsePlaceTdk(place, webInfo)
	if !strings.Contains(webInfo.Title, "思明区") {
		t.Errorf("应回落到业务线模板（含区县名），实际 %q", webInfo.Title)
	}
	if strings.Contains(webInfo.Title, "{district}") || strings.Contains(webInfo.Title, "{keyword}") {
		t.Errorf("回落后的标题仍有分站变量占位符：%q", webInfo.Title)
	}
	if !strings.Contains(webInfo.Keywords, "思明区") {
		t.Errorf("关键词也应独立回落到业务线模板，实际 %q", webInfo.Keywords)
	}
	if !strings.Contains(webInfo.Description, "思明区") {
		t.Errorf("描述也应独立回落到业务线模板，实际 %q", webInfo.Description)
	}

	// 3、既没有自有 TDK 也没有业务线 → 标题回落到分站名字
	webInfo = &response.WebInfo{}
	place = &model.Place{Title: "思明区分站", RegionId: 350203}
	w.ParsePlaceTdk(place, webInfo)
	if webInfo.Title != "思明区分站" {
		t.Errorf("无业务线时应回落到分站名字，实际 %q", webInfo.Title)
	}
	// 老分站没有描述时不能被首页描述顶掉（制造重复内容）
	if webInfo.Description != "" {
		t.Errorf("无业务线的老分站不该套用站点默认描述，实际 %q", webInfo.Description)
	}

	// 4、幂等：再调一次不改结果
	webInfo = &response.WebInfo{}
	place = &model.Place{Title: "思明区分站", BizId: biz.Id, RegionId: 350203}
	w.ParsePlaceTdk(place, webInfo)
	firstTitle, firstKeywords, firstDesc := webInfo.Title, webInfo.Keywords, webInfo.Description
	if w.ParsePlaceTdk(place, webInfo) {
		t.Error("第二次调用不应报告内容发生变化")
	}
	if webInfo.Title != firstTitle || webInfo.Keywords != firstKeywords || webInfo.Description != firstDesc {
		t.Errorf("第二次调用改动了结果：%q/%q/%q → %q/%q/%q",
			firstTitle, firstKeywords, firstDesc,
			webInfo.Title, webInfo.Keywords, webInfo.Description)
	}
}
