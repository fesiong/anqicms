package provider

import (
	"os"
	"strings"
	"testing"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
)

// newGeoEntityTestSite 构造一个不碰数据库的站点：实体解析只依赖配置，
// 这层逻辑必须能在没有 DB 的情况下验证，否则每次改都要起服务。
func newGeoEntityTestSite() *Website {
	return &Website{
		System: &config.SystemConfig{
			SiteName: "示例站点",
			SiteLogo: "/uploads/site.png",
			BaseUrl:  "https://example.com/",
		},
		Contact: &config.ContactConfig{
			Cellphone: "0571-11111111",
			Email:     "hi@example.com",
			Address:   "杭州市西湖区文三路 1 号",
		},
		PluginStorage: &config.PluginStorageConfig{StorageUrl: "https://cdn.example.com"},
		PluginJsonLd:  &config.PluginJsonLdConfig{},
	}
}

func geoTestConfig() *config.PluginGeoConfig {
	return &config.PluginGeoConfig{
		Open:                    true,
		EntityType:              "Organization",
		Name:                    "杭州示例建材有限公司",
		LegalName:               "杭州示例建材有限公司",
		UnifiedSocialCreditCode: "91330100MA2XXXXX1A",
		FoundingDate:            "2015-06-01",
		Url:                     "https://example.com",
		Logo:                    "/uploads/logo.png",
		Description:             "专注建材供应链十年",
		Telephone:               "0571-88888888",
		Email:                   "entity@example.com",
		StreetAddress:           "文三路 100 号",
		AddressLocality:         "杭州市",
		AddressRegion:           "浙江省",
		PostalCode:              "310000",
		AddressCountry:          "CN",
		GeoLatitude:             "30.2741",
		GeoLongitude:            "120.1551",
		AreaServed:              []string{"杭州", "长三角"},
		Credentials: []config.GeoCredential{
			{Name: "营业执照", Issuer: "杭州市市场监督管理局", Number: "91330100MA2XXXXX1A"},
			{Name: "食品经营许可证", Issuer: ""},
		},
		SameAs: []config.GeoProfile{
			{Type: "baike", Url: "https://baike.example.com/item/x"},
			{Type: "", Url: ""},
			{Type: "github", Url: "https://github.com/example"},
		},
	}
}

// 未启用时必须返回 nil：消费点靠它决定回落旧配置，返回空结构会让
// 「关了开关还在输出」这种最难查的问题出现。
func TestGeoEntityDisabledReturnsNil(t *testing.T) {
	w := newGeoEntityTestSite()
	if got := w.GeoEntity(); got != nil {
		t.Fatalf("未配置实体时 GeoEntity 应为 nil，实际 %#v", got)
	}
	w.PluginGeo = &config.PluginGeoConfig{Open: false, Name: "不该生效"}
	if got := w.GeoEntity(); got != nil {
		t.Fatalf("Open=false 时 GeoEntity 应为 nil，实际 %#v", got)
	}
}

// 名称/域名/Logo 的补全顺序，是「实体只有一半配置」时页脚不空的关键。
func TestGeoEntityFillsAndAbsolutizes(t *testing.T) {
	w := newGeoEntityTestSite()
	w.PluginGeo = &config.PluginGeoConfig{Open: true, Logo: "/uploads/logo.png"}

	e := w.GeoEntity()
	if e == nil {
		t.Fatal("Open=true 时必须返回实体")
	}
	if e.Name != "示例站点" {
		t.Fatalf("Name 应回落站点名，实际 %q", e.Name)
	}
	if e.Url != "https://example.com" {
		t.Fatalf("Url 应回落 BaseUrl 并去掉尾斜杠，实际 %q", e.Url)
	}
	if e.Logo != "https://cdn.example.com/uploads/logo.png" {
		t.Fatalf("相对 Logo 应补成存储域名绝对地址，实际 %q", e.Logo)
	}

	// 已经是绝对地址的不能再加前缀（否则会出现 https://cdn…https://…）。
	w.PluginGeo.Logo = "https://other.example.com/logo.png"
	if got := w.GeoEntity().Logo; got != "https://other.example.com/logo.png" {
		t.Fatalf("绝对 Logo 被改写：%q", got)
	}
	// 协议相对地址（//host/x）同样不动。
	w.PluginGeo.Logo = "//other.example.com/logo.png"
	if got := w.GeoEntity().Logo; got != "//other.example.com/logo.png" {
		t.Fatalf("协议相对 Logo 被改写：%q", got)
	}

	if w.PluginGeo.SeedsResolved {
		t.Fatal("种子配置不应默认已完成迁移")
	}
	if w.GeoEntity().Strict {
		t.Fatal("未完成迁移时 Strict 必须为 false")
	}
	w.PluginGeo.SeedsResolved = true
	if !w.GeoEntity().Strict {
		t.Fatal("SeedsResolved=true 时 Strict 必须为 true")
	}
}

// 实体地址行：空段要跳过，不能拼出多余空格或悬空标点。
func TestGeoEntityAddressLine(t *testing.T) {
	w := newGeoEntityTestSite()
	w.PluginGeo = geoTestConfig()

	if got := w.GeoEntity().AddressLine(); got != "浙江省 杭州市 文三路 100 号 310000 CN" {
		t.Fatalf("完整地址拼接异常：%q", got)
	}
	w.PluginGeo.AddressRegion = ""
	w.PluginGeo.PostalCode = ""
	if got := w.GeoEntity().AddressLine(); got != "杭州市 文三路 100 号 CN" {
		t.Fatalf("缺省段时应跳过而不留双空格：%q", got)
	}
}

// 组织节点：GEO 覆盖身份字段，但不该把插件里的营业时间/价格区间弄丢。
func TestApplyGeoOrganizationJsonLdOverrides(t *testing.T) {
	w := newGeoEntityTestSite()
	w.PluginGeo = geoTestConfig()
	e := w.GeoEntity()

	jsonLd := iris.Map{
		"@type":                     "Corporation",
		"name":                      "旧名称",
		"legalName":                 "旧全称",
		"url":                       "https://old.example.com",
		"@id":                       "https://old.example.com",
		"logo":                      "https://old.example.com/logo.png",
		"sameAs":                    []string{"https://old.example.com/profile"},
		"address":                   iris.Map{"@type": "PostalAddress", "addressLocality": "旧城市"},
		"priceRange":                "¥¥",
		"openingHoursSpecification": []iris.Map{{"@type": "OpeningHoursSpecification", "dayOfWeek": "Monday"}},
		"contactPoint":              iris.Map{"@type": "ContactPoint", "contactType": "sales", "telephone": "旧电话"},
	}
	applyGeoOrganizationJsonLd(jsonLd, e)

	if jsonLd["name"] != "杭州示例建材有限公司" {
		t.Fatalf("name 未被实体覆盖：%v", jsonLd["name"])
	}
	if jsonLd["legalName"] != "杭州示例建材有限公司" {
		t.Fatalf("legalName 未被实体覆盖：%v", jsonLd["legalName"])
	}
	if jsonLd["taxID"] != "91330100MA2XXXXX1A" {
		t.Fatalf("taxID 缺失：%v", jsonLd["taxID"])
	}
	if jsonLd["foundingDate"] != "2015-06-01" {
		t.Fatalf("foundingDate 缺失：%v", jsonLd["foundingDate"])
	}
	if jsonLd["url"] != "https://example.com" || jsonLd["@id"] != "https://example.com" {
		t.Fatalf("url/@id 必须一致且指向实体地址：%v %v", jsonLd["url"], jsonLd["@id"])
	}
	if jsonLd["logo"] != "https://cdn.example.com/uploads/logo.png" {
		t.Fatalf("logo 未绝对化：%v", jsonLd["logo"])
	}

	sameAs, ok := jsonLd["sameAs"].([]string)
	if !ok || len(sameAs) != 2 {
		t.Fatalf("sameAs 应只含 2 个非空 URL，实际 %#v", jsonLd["sameAs"])
	}

	addr, _ := jsonLd["address"].(iris.Map)
	if addr == nil || addr["addressLocality"] != "杭州市" || addr["streetAddress"] != "文三路 100 号" {
		t.Fatalf("address 未被实体覆盖：%#v", addr)
	}
	coord, _ := jsonLd["geo"].(iris.Map)
	if coord == nil || coord["latitude"] != "30.2741" {
		t.Fatalf("geo 未输出：%#v", coord)
	}
	area, _ := jsonLd["areaServed"].([]string)
	if len(area) != 2 {
		t.Fatalf("areaServed 应输出 2 项：%#v", jsonLd["areaServed"])
	}

	cred, _ := jsonLd["hasCredential"].([]iris.Map)
	if len(cred) != 2 {
		t.Fatalf("hasCredential 应输出 2 条，实际 %#v", jsonLd["hasCredential"])
	}
	if cred[0]["@type"] != "EducationalOccupationalCredential" {
		t.Fatalf("hasCredential @type 错误：%v", cred[0]["@type"])
	}
	if _, ok := cred[1]["recognizedBy"]; ok {
		t.Fatal("颁发机构为空时不该输出 recognizedBy")
	}

	cp, _ := jsonLd["contactPoint"].(iris.Map)
	if cp == nil || cp["telephone"] != "0571-88888888" {
		t.Fatalf("contactPoint.telephone 未被实体覆盖：%#v", cp)
	}
	if cp["email"] != "entity@example.com" {
		t.Fatalf("contactPoint.email 未取实体：%v", cp["email"])
	}
	// 同一个节点里的 url 不能还指向旧域名，否则一段结构化数据里两个站点地址。
	if cp["url"] != "https://example.com" {
		t.Fatalf("contactPoint.url 应跟实体地址走，实际 %v", cp["url"])
	}
	if cp["contactType"] != "sales" {
		t.Fatal("实体没有 contactType 概念，插件里的值不该被删")
	}

	// 实体不拥有的字段必须保留，否则等于用「一致性」换掉营业信息。
	if jsonLd["priceRange"] != "¥¥" {
		t.Fatalf("priceRange 被误删：%v", jsonLd["priceRange"])
	}
	if _, ok := jsonLd["openingHoursSpecification"]; !ok {
		t.Fatal("openingHoursSpecification 被误删")
	}
}

// 未完成迁移（Strict=false）时，实体为空的字段保留旧值 —— 刚点开开关就清空
// 站点数据是不可接受的；确认迁移后（Strict=true）才真的删掉。
func TestApplyGeoOrganizationJsonLdStrictDeletes(t *testing.T) {
	w := newGeoEntityTestSite()
	w.PluginGeo = &config.PluginGeoConfig{Open: true, Name: "只填了名字"}
	e := w.GeoEntity()

	base := func() iris.Map {
		return iris.Map{
			"@type":     "Corporation",
			"name":      "只填了名字",
			"legalName": "旧全称",
			"taxID":     "旧税号",
			"logo":      "https://old.example.com/logo.png",
			"sameAs":    []string{"https://old.example.com/profile"},
		}
	}

	lax := base()
	applyGeoOrganizationJsonLd(lax, e)
	if lax["legalName"] != "旧全称" || lax["taxID"] != "旧税号" {
		t.Fatal("未完成迁移时不应删除旧值")
	}

	w.PluginGeo.SeedsResolved = true
	strict := base()
	applyGeoOrganizationJsonLd(strict, w.GeoEntity())
	for _, key := range []string{"legalName", "taxID", "logo", "sameAs"} {
		if _, ok := strict[key]; ok {
			t.Fatalf("严格模式下 %s 应被删除（实体为空），实际 %v", key, strict[key])
		}
	}
}

// 个人节点：用 image 不用 logo；严格模式要删掉旧插件留下的职务。
func TestApplyGeoPersonJsonLd(t *testing.T) {
	w := newGeoEntityTestSite()
	w.PluginGeo = geoTestConfig()
	w.PluginGeo.EntityType = "Person"
	w.PluginGeo.Logo = "https://cdn.example.com/a.png"

	jsonLd := iris.Map{"@type": "Person", "jobTitle": "主编", "image": "https://old/x.png"}
	applyGeoPersonJsonLd(jsonLd, w.GeoEntity())

	if jsonLd["@type"] != "Person" {
		t.Fatalf("@type 应为 Person：%v", jsonLd["@type"])
	}
	if jsonLd["image"] != "https://cdn.example.com/a.png" {
		t.Fatalf("image 未取实体 Logo：%v", jsonLd["image"])
	}
	if jsonLd["email"] != "entity@example.com" || jsonLd["telephone"] != "0571-88888888" {
		t.Fatalf("联系方式未取实体：%v %v", jsonLd["email"], jsonLd["telephone"])
	}
	if _, ok := jsonLd["jobTitle"]; !ok {
		t.Fatal("未完成迁移时不该删旧职务")
	}

	w.PluginGeo.SeedsResolved = true
	strict := iris.Map{"@type": "Person", "jobTitle": "主编"}
	applyGeoPersonJsonLd(strict, w.GeoEntity())
	if _, ok := strict["jobTitle"]; ok {
		t.Fatal("实体没有职务字段，严格模式下旧职务必须删除")
	}
}

// 首页分发：实体说这是个人，就必须输出 Person，不能被插件的「组织」设置盖掉。
func TestHomepageJsonLdFollowsGeoEntityType(t *testing.T) {
	w := newGeoEntityTestSite()
	w.PluginJsonLd.DataType = 1 // 插件说组织
	w.PluginGeo = geoTestConfig()

	if got := w.buildHomepageJsonLd(); got["@type"] != "Organization" {
		t.Fatalf("组织实体应输出 Organization，实际 %v", got["@type"])
	}

	w.PluginGeo.EntityType = "Person"
	if got := w.buildHomepageJsonLd(); got["@type"] != "Person" {
		t.Fatalf("个人实体应输出 Person，实际 %v", got["@type"])
	}

	// 关掉实体后回到插件行为：插件说组织就是组织。
	w.PluginGeo.Open = false
	if got := w.buildHomepageJsonLd(); got["@type"] != "Organization" {
		t.Fatalf("未启用实体时应回落插件配置，实际 %v", got["@type"])
	}
}

// 审计快照取的是「已补全的实体」，不是配置原文。
func TestGeoEntitySnapshotUsesResolvedValues(t *testing.T) {
	w := newGeoEntityTestSite()
	w.PluginGeo = &config.PluginGeoConfig{Open: true, Logo: "/uploads/logo.png"}
	w.PluginGeo.Credentials = []config.GeoCredential{{Name: "营业执照", Issuer: "市监局"}}

	snap := w.GeoEntity().Snapshot()
	if snap.Name != "示例站点" {
		t.Fatalf("快照名称应取补全后的实体名，实际 %q", snap.Name)
	}
	if len(snap.Credentials) != 1 || !strings.Contains(snap.Credentials[0], "市监局") {
		t.Fatalf("资质应带颁发机构：%#v", snap.Credentials)
	}

	// 反向对照：读原始配置会得到空名称，审计就会误报「实体无名称」。
	raw := geoEntitySnapshot(w.GetGeoSetting())
	if raw.Name != "" {
		t.Fatalf("原始配置快照不该自带名称，实际 %q", raw.Name)
	}
}

// llms.txt 事实块：没值的字段整行不输出，不留半截事实。
func TestGeoLlmsFacts(t *testing.T) {
	w := newGeoEntityTestSite()
	w.PluginGeo = geoTestConfig()
	lines := strings.Join(geoLlmsFacts(w.GeoEntity()), "\n")

	for _, want := range []string{
		"**Name**: 杭州示例建材有限公司",
		"**Unified social credit code**: 91330100MA2XXXXX1A",
		"**Address**: 浙江省 杭州市 文三路 100 号 310000 CN",
		"**Credentials**: 营业执照（杭州市市场监督管理局）; 食品经营许可证",
	} {
		if !strings.Contains(lines, want) {
			t.Fatalf("缺少事实行 %q，实际：\n%s", want, lines)
		}
	}
	if strings.Contains(lines, "**Legal name**: 杭州示例建材有限公司") {
		t.Fatal("法名与名称相同时不该重复一行")
	}

	empty := strings.Join(geoLlmsFacts(&GeoEntity{Name: "只有名字"}), "\n")
	if empty != "- **Name**: 只有名字" {
		t.Fatalf("空字段应整行省略，实际：%q", empty)
	}
}

// 迁移候选：三份配置各说各话时，逐字段给出来源与推荐，且推荐顺序按字段权威度。
func TestGeoSeedCandidates(t *testing.T) {
	w := newGeoEntityTestSite()
	w.Contact.ShopName = "示例小店"
	w.PluginJsonLd = &config.PluginJsonLdConfig{
		OrganizationName:      "插件里的组织名",
		OrganizationLegalName: "杭州示例建材有限公司",
		ContactNumber:         "0571-22222222",
		StreetAddress:         "文三路 100 号",
		AddressLocality:       "杭州市",
	}

	fields := w.GeoSeedCandidates()
	byField := map[string]GeoSeedCandidate{}
	for _, f := range fields {
		byField[f.Field] = f
	}
	if len(fields) != len(geoSeedFieldOrder) {
		t.Fatalf("候选字段数 %d 与字段表 %d 不一致", len(fields), len(geoSeedFieldOrder))
	}

	name := byField["name"]
	if name.Sources["system"] != "示例站点" || name.Sources["contact"] != "示例小店" || name.Sources["json_ld"] != "插件里的组织名" {
		t.Fatalf("name 三份候选不全：%#v", name.Sources)
	}
	if name.RecommendedSource != "json_ld" {
		t.Fatalf("name 应推荐 json_ld（实体声明最具体），实际 %q", name.RecommendedSource)
	}

	tel := byField["telephone"]
	if tel.RecommendedSource != "contact" {
		t.Fatalf("telephone 应推荐 contact（客服口径更新最勤），实际 %q", tel.RecommendedSource)
	}
	if tel.Sources["system"] != "" {
		t.Fatal("系统设置没有电话字段，候选应为空")
	}

	// 只有一整行地址的来源不能冒充结构化字段。
	if byField["address_locality"].Sources["contact"] != "" {
		t.Fatal("联系设置的一整行地址不该作为城市候选")
	}
	if byField["street_address"].Sources["contact"] == "" {
		t.Fatal("街道地址应把联系设置里的整行地址作为候选")
	}
}

// 迁移应用：只写选中的字段；来源为空时跳过并回报；应用成功才置已确认。
func TestApplyGeoSeed(t *testing.T) {
	w := newGeoEntityTestSite()
	w.PluginJsonLd = &config.PluginJsonLdConfig{
		OrganizationLegalName: "杭州示例建材有限公司",
		StreetAddress:         "文三路 100 号",
		AddressLocality:       "杭州市",
	}

	skipped, err := w.ApplyGeoSeed(map[string]string{
		"name":        "system",
		"legal_name":  "json_ld",
		"telephone":   "contact",
		"description": "contact", // 联系设置的店铺简介为空 → 应被跳过
	}, 1767000000)
	if err != nil {
		t.Fatalf("应用失败：%v", err)
	}
	if len(skipped) != 1 || skipped[0] != "description" {
		t.Fatalf("应回报 description 被跳过，实际 %#v", skipped)
	}

	s := w.GetGeoSetting()
	if s.Name != "示例站点" || s.LegalName != "杭州示例建材有限公司" || s.Telephone != "0571-11111111" {
		t.Fatalf("字段写入异常：%#v", s)
	}
	if s.Description != "" {
		t.Fatalf("空来源不该写入值，实际 %q", s.Description)
	}
	if !s.SeedsResolved || s.SeedsResolvedAt != 1767000000 {
		t.Fatalf("应用成功后应标记已确认并记时间：%#v", s)
	}

	// 未知字段必须报错而不是静默忽略（前端拼错字段名时最难查）。
	if _, err := w.ApplyGeoSeed(map[string]string{"whatever": "system"}, 1); err == nil {
		t.Fatal("未知字段应报错")
	}
	// 全部来源为空时不能静默成功，也不能把已确认标记写脏。
	w.PluginGeo.SeedsResolved = false
	if _, err := w.ApplyGeoSeed(map[string]string{"geo_latitude": "system"}, 1); err == nil {
		t.Fatal("所选来源全为空时应报错")
	}
	if w.PluginGeo.SeedsResolved {
		t.Fatal("没有任何写入时不该标记为已确认")
	}
}

// 接线护栏：四个消费点必须真的读 GeoEntity()。
//
// 这类「函数写好了但没人调」的缺陷不会编译报错、不会 panic，只会让功能静默
// 不生效 —— 之前 SpiderBanKinds 漏赋值就是同一个坑，所以按源码断言锁住。
func TestGeoEntityIsWiredIntoAllConsumers(t *testing.T) {
	files := map[string]string{
		"JSON-LD": "jsonLd.go",
		"LLMs":    "llms.go",
		"页脚/系统":   "../tags/system.go",
		"联系页":     "../tags/contact.go",
		"实体模板标签":  "../tags/geo.go",
	}
	for name, file := range files {
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("读取 %s 失败：%v", name, err)
		}
		if !strings.Contains(string(src), "GeoEntity()") {
			t.Fatalf("%s（%s）没有读取 GeoEntity()，实体配置接不上", name, file)
		}
	}
}
