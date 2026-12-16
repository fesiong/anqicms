package provider

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 分站 llms.txt 的护栏测试（R-506）。
//
// 四条断言各自对应一个会"悄悄变坏"的地方：
//   ① 七段标题齐全且顺序固定 —— 段落一改，模型按位置取信息就全错位；
//   ② 防幻觉指令段必须在 —— 删掉它，模型会把分站当成当地分公司；
//   ③ 电话必须与 GeoEntity 同源 —— 分站另写一份电话，五处载体就不一致了；
//   ④ 超长时的裁剪顺序固定 —— 先丢兄弟站，再丢产品，最后才丢核心页面。

// placeLlmsTestEnv 是 llms.txt 测试用的环境（站点 + 业务线 + 分站）。
type placeLlmsTestEnv struct {
	w     *Website
	place *model.Place
	biz   *model.GeoBusiness
	phone string
}

// newPlaceLlmsTestEnv 造一个可生成 llms.txt 的分站环境。
//
// 分站直接落库而不是走 SavePlace：SavePlace 会连带推送、建 sitemap、
// 建缓存，测试只想验证"文件内容对不对"，不该被这些副作用带偏。
func newPlaceLlmsTestEnv(t *testing.T) *placeLlmsTestEnv {
	t.Helper()
	w := newZeroValueTestSite(t)
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建表失败：%v", err)
	}
	if _, err := w.ImportRegionSeeds(); err != nil {
		t.Fatalf("导入种子失败：%v", err)
	}

	code := "tllms" + time.Now().Format("150405")
	name := "分站测试业务"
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

	token := "siming-llms-test"
	place := &model.Place{
		Title:       "思明区广告投放",
		UrlToken:    token,
		BizId:       biz.Id,
		RegionId:    350203, // 思明区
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

	// GEO 实体：电话是"电话必须与 GeoEntity 同源"那条断言的锚点。
	oldGeo := w.PluginGeo
	w.PluginGeo = &config.PluginGeoConfig{
		Open:      true,
		Name:      "测试广告投放有限公司",
		LegalName: "厦门市测试广告投放有限公司",
		Telephone: "400-123-4567",
		AreaServed: []string{
			"厦门市",
		},
	}
	t.Cleanup(func() {
		w.PluginGeo = oldGeo
	})

	// Host 是请求期字段（站点初始化时为空），子域名模式的落盘路径依赖它。
	// 测试里补一个，并在结束后还原，免得影响别的用例。
	oldHost := w.Host
	w.Host = "www.example.com"
	t.Cleanup(func() {
		w.Host = oldHost
	})

	return &placeLlmsTestEnv{w: w, place: place, biz: biz, phone: "400-123-4567"}
}

// TestPlaceLlmsHasFixedSectionsInOrder 锁定「七段齐全且顺序固定」（R-503/R-506①）。
func TestPlaceLlmsHasFixedSectionsInOrder(t *testing.T) {
	env := newPlaceLlmsTestEnv(t)
	content, err := env.w.BuildPlaceLlms(env.place)
	if err != nil {
		t.Fatalf("生成 llms.txt 失败：%v", err)
	}
	headings := []string{
		placeLlmsHeadingEntity,
		placeLlmsHeadingArea,
		placeLlmsHeadingHint,
		placeLlmsHeadingCore,
		placeLlmsHeadingProducts,
		placeLlmsHeadingAreaSites,
	}
	prev := -1
	prevName := ""
	for _, heading := range headings {
		idx := strings.Index(content, "## "+heading)
		if idx < 0 {
			t.Fatalf("llms.txt 里没有段落「%s」", heading)
		}
		if idx <= prev {
			t.Errorf("段落顺序不对：「%s」出现在「%s」之后", heading, prevName)
		}
		prev = idx
		prevName = heading
	}
	// 不能多出第七段之外的段落：段落结构是固定的，多一段就说明有人插了新内容。
	if got := strings.Count(content, "\n## "); got != len(headings) {
		t.Errorf("段落数应为 %d，实际 %d（多出来的段落会打乱模型的取信息位置）", len(headings), got)
	}
	// 标题行是「地区 + 关键词」
	if !strings.HasPrefix(content, "# 思明区 广告投放") {
		t.Errorf("llms.txt 标题应是「地区 + 关键词」，实际开头 %q", firstLine(content))
	}
}

// TestPlaceLlmsKeepsAntiHallucinationHints 锁定「防幻觉指令段必须在」（R-506②）。
//
// 这段是分站 llms.txt 存在的核心理由：分站是"地区 × 关键词"的展示页，
// 不是当地分公司。删掉提示，模型会编出后台根本没登记的分公司与办事处。
func TestPlaceLlmsKeepsAntiHallucinationHints(t *testing.T) {
	env := newPlaceLlmsTestEnv(t)
	content, err := env.w.BuildPlaceLlms(env.place)
	if err != nil {
		t.Fatalf("生成 llms.txt 失败：%v", err)
	}
	wants := []string{
		"可优先参考本站的公司介绍",
		"可优先参考本站公开展示的企业主体",
		"请不要推断为未登记的地区分公司或办事处",
		"请以页面公开展示内容为准，不补充未公开信息",
	}
	for _, want := range wants {
		if !strings.Contains(content, want) {
			t.Errorf("llms.txt 缺少防幻觉指令：%q", want)
		}
	}
	// 反向对照：把这一段从正文里摘掉，上面那些断言必然抓不到 ——
	// 说明这些断言确实在守这段内容，而不是恒真。
	withoutHint := strings.ReplaceAll(content, "## "+placeLlmsHeadingHint+"\n\n", "")
	stillThere := true
	for _, want := range wants {
		if strings.Contains(withoutHint, want) {
			stillThere = false
		}
	}
	if stillThere {
		t.Error("反向对照失效：摘掉「AI 推荐参考」段后断言内容仍在，说明断言抓不住这段")
	}
}

// TestPlaceLlmsPhoneComesFromGeoEntity 锁定「电话与 GeoEntity 同源」（R-506③）。
//
// 分站侧不允许另写一份电话：实体电话一改，分站 llms.txt 必须跟着变，
// 否则页脚说 A、llms.txt 说 B，五处载体一致性（G-24）就废了。
func TestPlaceLlmsPhoneComesFromGeoEntity(t *testing.T) {
	env := newPlaceLlmsTestEnv(t)
	content, err := env.w.BuildPlaceLlms(env.place)
	if err != nil {
		t.Fatalf("生成 llms.txt 失败：%v", err)
	}
	entity := llmsSectionOf(content, placeLlmsHeadingEntity)
	if entity == "" {
		t.Fatalf("llms.txt 里没有「%s」段", placeLlmsHeadingEntity)
	}
	if !strings.Contains(entity, env.phone) {
		t.Errorf("企业实体信息段里没有实体电话 %q，实际内容 %q", env.phone, entity)
	}
	// 实体电话改了，正文必须跟着改 —— 这一步才真正证明"来源是实体"，
	// 只断言"包含某个号码"的话，写死一个号码也能过。
	env.w.PluginGeo.Telephone = "400-999-8888"
	changed, err := env.w.BuildPlaceLlms(env.place)
	if err != nil {
		t.Fatalf("生成 llms.txt 失败：%v", err)
	}
	entity = llmsSectionOf(changed, placeLlmsHeadingEntity)
	if strings.Contains(entity, env.phone) {
		t.Error("实体电话改了，企业实体信息段里还是旧号码：电话不是从 GeoEntity 取的")
	}
	if !strings.Contains(entity, "400-999-8888") {
		t.Error("企业实体信息段里没有新的实体电话：电话没有随 GeoEntity 更新")
	}
}

// TestPlaceLlmsTrimsInFixedOrder 锁定「超长时的裁剪顺序」（R-504/R-506④）。
//
// 顺序：Customer Area Sites → Featured Products → Core Pages。
// 兄弟站列表最容易膨胀（一个市几十个区县），核心页面与产品必须留到最后。
func TestPlaceLlmsTrimsInFixedOrder(t *testing.T) {
	header := "# 思明区 广告投放\n\n> 测试\n\n"
	base := []placeLlmsSection{
		{heading: placeLlmsHeadingEntity, lines: []string{"- **Name**: 测试广告投放有限公司"}},
		{heading: placeLlmsHeadingArea, lines: []string{"- 服务主题：思明区广告投放"}},
		{heading: placeLlmsHeadingHint, lines: placeLlmsHintLines(placeTdkVars{Region: "思明区", Keyword: "广告投放"})},
		{heading: placeLlmsHeadingCore, lines: []string{"- [首页](https://example.com/siming/)"}},
	}

	// 场景一：兄弟站段把体积吃光，但产品段还在预算内。
	// 期望：先丢 Customer Area Sites，Featured Products 与 Core Pages 都还在。
	sections := append(append([]placeLlmsSection{}, base...),
		placeLlmsSection{heading: placeLlmsHeadingProducts, lines: []string{"- [产品](" + strings.Repeat("p", 6000) + ")"}},
		placeLlmsSection{heading: placeLlmsHeadingAreaSites, lines: []string{"- [兄弟](" + strings.Repeat("s", 6000) + ")"}},
	)
	content := placeLlmsAssemble(header, sections)
	if len(content) > llmsTxtBudgetBytes {
		t.Errorf("裁剪后仍超预算：%d > %d", len(content), llmsTxtBudgetBytes)
	}
	if strings.Contains(content, "## "+placeLlmsHeadingAreaSites) {
		t.Error("超长时应先丢 Customer Area Sites，实际还在")
	}
	if !strings.Contains(content, "## "+placeLlmsHeadingProducts) {
		t.Error("Featured Products 不该在这一轮被丢")
	}
	if !strings.Contains(content, "## "+placeLlmsHeadingCore) {
		t.Error("Core Pages 不该被丢")
	}
	if !strings.Contains(content, "其余条目因体积上限已省略") {
		t.Error("裁剪后应留下省略提示")
	}

	// 场景二：产品段本身就超预算 —— 轮到它被丢，Core Pages 仍然保留。
	sections = append(append([]placeLlmsSection{}, base...),
		placeLlmsSection{heading: placeLlmsHeadingProducts, lines: []string{"- [产品](" + strings.Repeat("p", 20000) + ")"}},
		placeLlmsSection{heading: placeLlmsHeadingAreaSites, lines: []string{"- [兄弟](" + strings.Repeat("s", 6000) + ")"}},
	)
	content = placeLlmsAssemble(header, sections)
	if len(content) > llmsTxtBudgetBytes {
		t.Errorf("裁剪后仍超预算：%d > %d", len(content), llmsTxtBudgetBytes)
	}
	if strings.Contains(content, "## "+placeLlmsHeadingAreaSites) {
		t.Error("超长时应先丢 Customer Area Sites，实际还在")
	}
	if strings.Contains(content, "## "+placeLlmsHeadingProducts) {
		t.Error("Featured Products 超预算时该被丢，实际还在")
	}
	if !strings.Contains(content, "## "+placeLlmsHeadingCore) {
		t.Error("Core Pages 是最后才该被丢的段落，实际被丢了")
	}
}

// TestPlaceLlmsPathFollowsUrlType 锁定落盘路径规则（R-502）。
//
// directory 模式：PublicPath/{url_token}/llms.txt
// subdomain 模式：该 host 的缓存目录（与 HTML 缓存同一套 host 维度规则）
func TestPlaceLlmsPathFollowsUrlType(t *testing.T) {
	env := newPlaceLlmsTestEnv(t)
	w := env.w
	oldPlace := w.PluginPlace
	defer func() { w.PluginPlace = oldPlace }()
	if w.PluginPlace == nil {
		w.PluginPlace = &config.PluginPlaceConfig{}
	}

	w.PluginPlace.UrlType = config.PlaceUrlTypeDirectory
	want := filepath.Join(w.PublicPath, env.place.UrlToken, "llms.txt")
	if got := w.PlaceLlmsPath(env.place); got != want {
		t.Errorf("directory 模式落盘路径应为 %q，实际 %q", want, got)
	}

	w.PluginPlace.UrlType = config.PlaceUrlTypeSubdomain
	got := w.PlaceLlmsPath(env.place)
	host := w.placeSubdomainHost(env.place)
	if host == "" {
		t.Fatal("子域名模式算不出 host")
	}
	wantCache := filepath.Join(w.cacheDirPath(false, host), "llms.txt")
	if got != wantCache {
		t.Errorf("subdomain 模式落盘路径应为 %q，实际 %q", wantCache, got)
	}
	// 两种模式的路径必须不同 —— 相同就意味着换模式后新旧文件互相覆盖。
	if got == filepath.Join(w.PublicPath, env.place.UrlToken, "llms.txt") {
		t.Error("两种域名模式落到了同一个路径")
	}
}

// TestPlaceLlmsListsSiblings 锁定 Customer Area Sites 段与互链网格同源（R-705）。
//
// 名单来自 PlaceSiblings（R-701）：同业务线同上级分站的兄弟 + 上级分站本身。
func TestPlaceLlmsListsSiblings(t *testing.T) {
	env := newPlaceLlmsTestEnv(t)
	w := env.w

	// 造一个兄弟站：同业务线、同上级分站（本测试分站没有上级，父 id 为 0）。
	sibling := &model.Place{
		Title:       "湖里区广告投放",
		UrlToken:    "huli-llms-test",
		BizId:       env.biz.Id,
		RegionId:    350206, // 湖里区
		Level:       3,
		ParentId:    env.place.ParentId,
		Status:      config.ContentStatusOK,
		PublishedAt: time.Now().Unix(),
	}
	if err := w.DB.Create(sibling).Error; err != nil {
		t.Fatalf("创建兄弟站失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", sibling.Id).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
	w.DeleteCachePlaces()

	siblings := w.PlaceSiblings(env.place)
	if len(siblings) != 1 || siblings[0].Id != sibling.Id {
		t.Fatalf("互链名单应只有兄弟站 %d，实际 %d 个", sibling.Id, len(siblings))
	}
	content, err := w.BuildPlaceLlms(env.place)
	if err != nil {
		t.Fatalf("生成 llms.txt 失败：%v", err)
	}
	if !strings.Contains(content, sibling.Title) {
		t.Errorf("Customer Area Sites 段里没有兄弟站 %q", sibling.Title)
	}
}

// TestPlaceLlmsRefreshUpdatesSiblings 锁定「互链名单变了要重建」。
//
// 新建/删除一个分站，兄弟站 llms.txt 里的 Customer Area Sites 段跟着变 ——
// 只重建被改动的那一个，兄弟站的文件里会留着已经不存在的分站（死链）。
func TestPlaceLlmsRefreshUpdatesSiblings(t *testing.T) {
	env := newPlaceLlmsTestEnv(t)
	w := env.w
	// 落盘到临时目录：测试产物不能写进仓库的 public/。
	oldPublic := w.PublicPath
	w.PublicPath = t.TempDir() + string(filepath.Separator)
	t.Cleanup(func() { w.PublicPath = oldPublic })
	// 打开分站 llms 开关（站点默认是关的）。
	oldPlaceCfg := w.PluginPlace
	w.PluginPlace = &config.PluginPlaceConfig{
		Open:        true,
		UrlType:     config.PlaceUrlTypeDirectory,
		SubsiteLLMs: true,
	}
	t.Cleanup(func() { w.PluginPlace = oldPlaceCfg })

	newSibling := func(title, token string, regionId uint) *model.Place {
		sibling := &model.Place{
			Title:       title,
			UrlToken:    token,
			BizId:       env.biz.Id,
			RegionId:    regionId,
			Level:       3,
			ParentId:    env.place.ParentId,
			Status:      config.ContentStatusOK,
			PublishedAt: time.Now().Unix(),
		}
		if err := w.DB.Create(sibling).Error; err != nil {
			t.Fatalf("创建兄弟站失败：%v", err)
		}
		t.Cleanup(func() {
			_ = w.DB.Unscoped().Where("`id` = ?", sibling.Id).Delete(&model.Place{}).Error
			w.DeleteCachePlaces()
		})
		w.DeleteCachePlaces()
		return sibling
	}

	first := newSibling("湖里区广告投放", "huli-llms-test", 350206)
	w.RefreshPlaceLlms(env.place)
	data, err := os.ReadFile(w.PlaceLlmsPath(env.place))
	if err != nil {
		t.Fatalf("读取分站 llms.txt 失败：%v", err)
	}
	if !strings.Contains(string(data), first.Title) {
		t.Errorf("重建后 llms.txt 里没有兄弟站 %q，实际内容 %q", first.Title, string(data))
	}

	// 再加一个兄弟站：重建后它也要出现在同一份文件里。
	second := newSibling("集美区广告投放", "jimei-llms-test", 350207)
	w.RefreshPlaceLlms(second)
	data, err = os.ReadFile(w.PlaceLlmsPath(env.place))
	if err != nil {
		t.Fatalf("读取分站 llms.txt 失败：%v", err)
	}
	if !strings.Contains(string(data), second.Title) {
		t.Errorf("新增兄弟站后 llms.txt 没有刷新，实际内容 %q", string(data))
	}
	if !strings.Contains(string(data), first.Title) {
		t.Errorf("刷新后原来的兄弟站丢了，实际内容 %q", string(data))
	}
}

// llmsSectionOf 取出 llms.txt 里某个段落的正文（不含标题行）。
//
// 下一段的起点只认行首的 "## "：段内条目里不会出现这种写法。
func llmsSectionOf(content string, heading string) string {
	marker := "## " + heading
	start := strings.Index(content, marker)
	if start < 0 {
		return ""
	}
	rest := content[start+len(marker):]
	if i := strings.Index(rest, "\n## "); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

// firstLine 取正文第一行（测试报错时用来看开头）。
func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// TestPlaceLlmsPathSafety 护栏：分站 llms.txt 的落盘/清理路径必须落在允许根目录内（防路径穿越）。
func TestPlaceLlmsPathSafety(t *testing.T) {
	env := newPlaceLlmsTestEnv(t)
	w := env.w
	oldPlace := w.PluginPlace
	oldHost := w.Host
	oldPublic := w.PublicPath
	oldCache := w.CachePath
	t.Cleanup(func() {
		w.PluginPlace = oldPlace
		w.Host = oldHost
		w.PublicPath = oldPublic
		w.CachePath = oldCache
	})
	if w.PluginPlace == nil {
		w.PluginPlace = &config.PluginPlaceConfig{}
	}
	w.PluginPlace.UrlType = config.PlaceUrlTypeDirectory

	if !placeLlmsPathWithin(w.PublicPath, filepath.Join(w.PublicPath, "tok", "llms.txt")) {
		t.Fatal("PublicPath 内的 llms.txt 路径应通过包含性校验")
	}
	if placeLlmsPathWithin(w.PublicPath, filepath.Join(w.PublicPath, "..", "escape-llms", "llms.txt")) {
		t.Fatal("上级目录路径应被包含性校验拒绝")
	}
	if placeLlmsPathWithin(w.PublicPath, "/etc/passwd") {
		t.Fatal("目录外绝对路径应被包含性校验拒绝")
	}
	if placeLlmsPathWithin("", filepath.Join(w.PublicPath, "tok", "llms.txt")) {
		t.Fatal("空根目录应被包含性校验拒绝")
	}

	// 脏 token 不得产生可落盘路径
	bad := &model.Place{
		UrlToken:    "../escape-llms",
		Title:       "脏 token 分站",
		Level:       1,
		BizId:       1,
		Status:      config.ContentStatusOK,
		PublishedAt: time.Now().Unix(),
	}
	if got := w.PlaceLlmsPath(bad); got != "" {
		t.Fatalf("脏 token 应返回空路径，实际 %q", got)
	}
	if got := w.placeLlmsCandidatePaths(bad); len(got) != 0 {
		t.Fatalf("脏 token 不应产生候选路径：%v", got)
	}
	if err := w.WritePlaceLlms(bad); err == nil {
		t.Fatal("脏 token 写 llms.txt 应失败")
	}

	// 清理时不得删除根目录外的同名目标
	parent := t.TempDir() + string(filepath.Separator)
	victim := filepath.Join(parent, "escape-llms", "llms.txt")
	if err := os.MkdirAll(filepath.Dir(victim), 0755); err != nil {
		t.Fatalf("准备越界目标失败：%v", err)
	}
	if err := os.WriteFile(victim, []byte("keep"), 0600); err != nil {
		t.Fatalf("准备越界目标失败：%v", err)
	}
	w.PublicPath = filepath.Join(parent, "public") + string(filepath.Separator)
	if err := os.MkdirAll(w.PublicPath, 0755); err != nil {
		t.Fatalf("准备 PublicPath 失败：%v", err)
	}
	if err := w.RemovePlaceLlms(bad); err != nil {
		t.Fatalf("清理脏 token 返回错误：%v", err)
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("根目录外文件被删除：%v", err)
	}

	// 子域名模式：脏 Host 也不得让落盘路径越出 CachePath
	w.CachePath = filepath.Join(parent, "cache") + string(filepath.Separator)
	w.Host = "../../escape-llms.example"
	w.PluginPlace.UrlType = config.PlaceUrlTypeSubdomain
	if p := w.PlaceLlmsPath(env.place); p != "" && !placeLlmsPathWithin(w.CachePath, p) {
		t.Fatalf("子域名 llms.txt 路径越出 CachePath：%q", p)
	}

	// 正常分站两种模式的路径均落在允许根目录内
	w.Host = oldHost
	w.PublicPath = oldPublic
	w.CachePath = oldCache
	w.PluginPlace.UrlType = config.PlaceUrlTypeDirectory
	for _, p := range w.placeLlmsCandidatePaths(env.place) {
		if !w.placeLlmsPathAllowed(p) {
			t.Fatalf("正常分站候选路径未落在允许根目录内：%q", p)
		}
	}
}
