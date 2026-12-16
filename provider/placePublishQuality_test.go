package provider

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// B13 质检护栏（R-820）：SimHash、配置化禁用词、GeoEntity 电话/公司名一致性。

func TestSimHash64DistanceThreshold(t *testing.T) {
	base := "杭州企业网站建设服务提供响应式官网设计、搜索引擎优化与长期技术维护，支持多语言站点与独立部署，客户覆盖制造、物流、教育等行业。"
	same := SimHash64(base)
	if d := HammingDistance64(same, SimHash64(base)); d != 0 {
		t.Fatalf("相同文本汉明距离应为 0，实际 %d", d)
	}
	// 改一个字：只影响相邻二字组，汉明距离应在近重复阈值内（≤3）。
	near := strings.Replace(base, "杭", "宁", 1)
	if d := HammingDistance64(same, SimHash64(near)); d > 3 {
		t.Fatalf("仅替换一个字的近重复文本汉明距离=%d，应 ≤3", d)
	}
	far := "本页面说明水处理设备的安装流程、滤芯更换周期以及日常巡检记录要求，适用于工厂纯水系统与循环水系统。"
	if d := HammingDistance64(same, SimHash64(far)); d <= 3 {
		t.Fatalf("完全不同的文本汉明距离=%d，不应被误判为近重复", d)
	}
	// 反向对照：HTML 标签差异不影响归一化后的 SimHash。
	if d := HammingDistance64(SimHash64("<p>"+base+"</p>"), SimHash64(base)); d != 0 {
		t.Fatalf("HTML 包裹不应改变 SimHash，实际距离 %d", d)
	}
}

func TestPlacePublishDefaultBannedWordsFromConfig(t *testing.T) {
	w := &Website{}
	w.LoadPlaceSetting("")
	defaults := w.PluginPlace.PublishBannedWords
	if len(defaults) != 4 {
		t.Fatalf("默认禁用词表应有 4 项，实际 %#v", defaults)
	}
	for _, want := range []string{"最", "第一", "国家级", "100%"} {
		found := false
		for _, v := range defaults {
			if v == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("默认禁用词缺少 %q：%#v", want, defaults)
		}
	}

	// 存量配置缺 publish_banned_words 键时保持默认。
	w.LoadPlaceSetting(`{"open":true}`)
	if len(w.PluginPlace.PublishBannedWords) != 4 {
		t.Fatalf("旧配置缺键应回落默认词表，实际 %#v", w.PluginPlace.PublishBannedWords)
	}
	// 显式自定义覆盖默认。
	w.LoadPlaceSetting(`{"publish_banned_words":["自定义词"]}`)
	if len(w.PluginPlace.PublishBannedWords) != 1 || w.PluginPlace.PublishBannedWords[0] != "自定义词" {
		t.Fatalf("自定义词表未生效：%#v", w.PluginPlace.PublishBannedWords)
	}
	// 显式空数组表示关闭禁用词检查（不应被默认词表覆盖）。
	w.LoadPlaceSetting(`{"publish_banned_words":[]}`)
	if w.PluginPlace.PublishBannedWords == nil || len(w.PluginPlace.PublishBannedWords) != 0 {
		t.Fatalf("显式空数组应保持为空，实际 %#v", w.PluginPlace.PublishBannedWords)
	}
}

func TestCheckPlacePublishQualityBannedWords(t *testing.T) {
	w := &Website{}
	w.LoadPlaceSetting("")
	// 默认词表含“最”：命中拒收。
	if got := w.CheckPlacePublishQuality(nil, "标题", "<p>我们是最好的服务商</p>"); got != PlacePublishRejectBannedWords {
		t.Fatalf("命中默认禁用词应拒收 banned_words，实际 %q", got)
	}
	// 反向对照：自定义词表不含“最”且内容不含自定义词时通过。
	w.LoadPlaceSetting(`{"publish_banned_words":["绝对化词"]}`)
	if got := w.CheckPlacePublishQuality(nil, "标题", "<p>我们是最好的服务商</p>"); got != "" {
		t.Fatalf("自定义词表未命中应通过，实际 %q", got)
	}
	if got := w.CheckPlacePublishQuality(nil, "标题", "<p>这是绝对化词</p>"); got != PlacePublishRejectBannedWords {
		t.Fatalf("自定义词表命中应拒收，实际 %q", got)
	}
	// 显式关闭禁用词检查。
	w.LoadPlaceSetting(`{"publish_banned_words":[]}`)
	if got := w.CheckPlacePublishQuality(nil, "标题", "<p>全国第一100%</p>"); got != "" {
		t.Fatalf("禁用词检查关闭时应通过，实际 %q", got)
	}
}

func TestCheckPlacePublishQualityPhoneAndCompany(t *testing.T) {
	w := &Website{
		System:      &config.SystemConfig{BaseUrl: "https://www.example.com"},
		PluginPlace: &config.PluginPlaceConfig{PublishBannedWords: []string{}},
		PluginGeo: &config.PluginGeoConfig{
			Open:      true,
			Name:      "厦门测试科技有限公司",
			LegalName: "厦门测试科技有限公司",
			Telephone: "0592-1234567",
		},
	}

	okContent := "<p>欢迎致电 0592-1234567，联系厦门测试科技有限公司获取方案。</p>"
	if got := w.CheckPlacePublishQuality(nil, "标题", okContent); got != "" {
		t.Fatalf("电话与公司名均一致应通过，实际 %q", got)
	}
	if got := w.CheckPlacePublishQuality(nil, "标题", "<p>欢迎致电 13800138000 咨询。</p>"); got != PlacePublishRejectPhoneMismatch {
		t.Fatalf("正文电话与 GeoEntity 不一致应拒收 phone_mismatch，实际 %q", got)
	}
	if got := w.CheckPlacePublishQuality(nil, "标题", "<p>本服务由北京别的有限公司提供。</p>"); got != PlacePublishRejectCompanyMismatch {
		t.Fatalf("正文公司名与 GeoEntity 不一致应拒收 company_mismatch，实际 %q", got)
	}
	// 反向对照：Geo 实体未启用时不阻断（无法比较）。
	w.PluginGeo.Open = false
	if got := w.CheckPlacePublishQuality(nil, "标题", "<p>欢迎致电 13800138000，北京别的有限公司。</p>"); got != "" {
		t.Fatalf("Geo 实体关闭时不应做电话/公司名阻断，实际 %q", got)
	}
}

func TestCheckPlacePublishQualitySimhashSameBiz(t *testing.T) {
	w := newZeroValueTestSite(t)
	if err := w.ensurePlaceColumns(); err != nil {
		t.Fatalf("补列失败：%v", err)
	}
	oldPlace, oldGeo := w.PluginPlace, w.PluginGeo
	w.PluginPlace = &config.PluginPlaceConfig{PublishBannedWords: []string{}}
	w.PluginGeo = &config.PluginGeoConfig{}
	t.Cleanup(func() {
		w.PluginPlace, w.PluginGeo = oldPlace, oldGeo
	})

	suffix := time.Now().UnixNano()
	bizId := uint(suffix%100000) + 950000
	place := &model.Place{
		Title:       fmt.Sprintf("同业务线测试站-%d", suffix),
		UrlToken:    fmt.Sprintf("qc-place-%d", suffix),
		BizId:       bizId,
		Status:      config.ContentStatusOK,
		PublishedAt: time.Now().Unix(),
	}
	if err := w.DB.Create(place).Error; err != nil {
		t.Skipf("测试库无 places 表，跳过：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`place_id` = ?", place.Id).Delete(&model.Archive{}).Error
		_ = w.DB.Unscoped().Where("`id` = ?", place.Id).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})

	content := "<p>" + strings.Repeat("杭州企业网站建设提供官网设计、关键词优化、内容运营与长期技术支持，服务制造与物流行业客户，支持独立部署与多语言展示。", 2) + "</p>"
	archive := &model.Archive{
		Title:    fmt.Sprintf("同业务线已发布文章-%d", suffix),
		UrlToken: fmt.Sprintf("qc-archive-%d", suffix),
		PlaceId:  place.Id,
		Content:  content,
	}
	if err := w.DB.Create(archive).Error; err != nil {
		t.Fatalf("创建测试文章失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", archive.Id).Delete(&model.ArchiveData{}).Error
		_ = w.DB.Unscoped().Where("`id` = ?", archive.Id).Delete(&model.Archive{}).Error
	})
	if err := w.DB.Create(&model.ArchiveData{Id: archive.Id, Content: content}).Error; err != nil {
		t.Fatalf("创建测试文章正文失败：%v", err)
	}

	// 同一 biz_id 下近重复（改一个字）应拒收 simhash。
	near := strings.Replace(content, "杭", "宁", 1)
	if got := w.CheckPlacePublishQuality(place, "新文章标题", near); got != PlacePublishRejectSimhash {
		t.Fatalf("同 biz 近重复应拒收 simhash，实际 %q", got)
	}
	// 明显不同的文章应通过。
	far := "<p>水处理设备安装需要确认进水压力、预处理工艺、滤芯更换周期与巡检记录，工厂纯水系统与循环水系统的管路材质也需匹配现场条件。</p>"
	if got := w.CheckPlacePublishQuality(place, "新文章标题", far); got != "" {
		t.Fatalf("不同内容应通过 simhash 检查，实际 %q", got)
	}
	// 反向对照：不同 biz_id 下即使内容完全相同也不比较。
	otherPlace := &model.Place{
		Title:       fmt.Sprintf("不同业务线测试站-%d", suffix),
		UrlToken:    fmt.Sprintf("qc-other-place-%d", suffix),
		BizId:       bizId + 1,
		Status:      config.ContentStatusOK,
		PublishedAt: time.Now().Unix(),
	}
	if err := w.DB.Create(otherPlace).Error; err != nil {
		t.Fatalf("创建对照分站失败：%v", err)
	}
	t.Cleanup(func() {
		_ = w.DB.Unscoped().Where("`id` = ?", otherPlace.Id).Delete(&model.Place{}).Error
		w.DeleteCachePlaces()
	})
	if got := w.CheckPlacePublishQuality(otherPlace, "新文章标题", content); got != "" {
		t.Fatalf("不同 biz_id 不应触发 simhash 拒收，实际 %q", got)
	}
}
