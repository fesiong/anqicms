package provider

import (
	"strings"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider/geo"
)

// GeoEntity 是 GEO 实体配置在「已启用」状态下的解析结果。
//
// 四个消费点（JSON-LD、页脚的 system/contact 标签、联系页、llms.txt）共用
// 这一份，避免各读一套配置导致同一实体在不同载体上说法不一 —— 那正是
// G-24（五处载体一致性）与 G-25（实体唯一性）过不了的根因。
//
// GeoEntity() 返回 nil 表示未启用，调用方必须回落旧配置：既能上单一事实源，
// 又不会让「刚装上插件、还没填内容」的站点突然输出一个空实体。
type GeoEntity struct {
	// Type 是 Organization 或 Person，空值按 Organization 处理。
	Type             string
	OrganizationType string

	Name         string // 对外名称（已保证非空：空则回落到站点名）
	LegalName    string // 工商全称
	TaxID        string // 统一社会信用代码
	FoundingDate string // 成立日期 YYYY-MM-DD
	Url          string // 官网地址（已保证绝对地址）
	Logo         string // Logo（已补全为绝对地址）
	Description  string // 一句话实体描述
	Telephone    string
	Email        string

	Street     string
	City       string
	Region     string
	PostalCode string
	Country    string
	Latitude   string
	Longitude  string

	AreaServed       []string
	Credentials      []config.GeoCredential
	SameAs           []config.GeoProfile
	RequiredPhrases  []string
	ForbiddenPhrases []string

	// Strict 表示已完成首次迁移确认（SeedsResolved=true）。
	//
	// 未确认时，Geo 里为空的字段允许回落旧配置 —— 管理员刚点开「启用」还没
	// 逐字段确认，立刻把页脚电话清空是不可接受的。确认之后 Geo 就是唯一来源，
	// 空字段就是空：否则旧配置会以「兜底」的名义长期活在输出里，五处一致性
	// 永远修不掉。
	Strict bool
}

// IsPerson 判断实体是否为自然人。
func (e *GeoEntity) IsPerson() bool {
	return strings.EqualFold(strings.TrimSpace(e.Type), "Person")
}

// AddressLine 把结构化地址拼成一行，供页脚/联系页的纯文本展示使用。
//
// 顺序按中文习惯：省 市 街道，再补邮编与国家。空段跳过，避免出现
// 「浙江省 杭州市 街道」这种多余空格。
func (e *GeoEntity) AddressLine() string {
	parts := make([]string, 0, 5)
	for _, v := range []string{e.Region, e.City, e.Street} {
		if s := strings.TrimSpace(v); s != "" {
			parts = append(parts, s)
		}
	}
	line := strings.Join(parts, " ")
	for _, v := range []string{e.PostalCode, e.Country} {
		if s := strings.TrimSpace(v); s != "" {
			line = strings.TrimSpace(line + " " + s)
		}
	}
	return line
}

// SameAsUrls 只取 URL：JSON-LD 的 sameAs 是 URL 数组，类型只用于审计判定。
func (e *GeoEntity) SameAsUrls() []string {
	out := make([]string, 0, len(e.SameAs))
	for _, p := range e.SameAs {
		if u := strings.TrimSpace(p.Url); u != "" {
			out = append(out, u)
		}
	}
	return out
}

// CredentialNames 取「资质名称（颁发机构）」形式，供纯文本载体使用
// （llms.txt、模板标签）。JSON-LD 用的是结构化 hasCredential，不走这里。
func (e *GeoEntity) CredentialNames() []string {
	out := make([]string, 0, len(e.Credentials))
	for _, c := range e.Credentials {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		if issuer := strings.TrimSpace(c.Issuer); issuer != "" {
			name += "（" + issuer + "）"
		}
		out = append(out, name)
	}
	return out
}

// GeoEntity 解析当前站点的 GEO 实体；未启用时返回 nil。
//
// 这里集中做「补全与兜底」，消费点只读结果，不要各自再判断空值：
//   - Name 空 → 站点名（JSON-LD 的 name 不能为空，否则实体无从识别）；
//   - Url  空 → System.BaseUrl；
//   - Logo 相对路径 → 存储域名前缀（结构化数据要求绝对 URL）。
func (w *Website) GeoEntity() *GeoEntity {
	if w == nil || w.PluginGeo == nil || !w.PluginGeo.Open {
		return nil
	}
	s := w.PluginGeo

	e := &GeoEntity{
		Type:             strings.TrimSpace(s.EntityType),
		OrganizationType: strings.TrimSpace(s.OrganizationType),
		Name:             strings.TrimSpace(s.Name),
		LegalName:        strings.TrimSpace(s.LegalName),
		TaxID:            strings.TrimSpace(s.UnifiedSocialCreditCode),
		FoundingDate:     strings.TrimSpace(s.FoundingDate),
		Url:              w.geoAbsoluteURL(s.Url),
		Logo:             w.geoAbsoluteURL(s.Logo),
		Description:      strings.TrimSpace(s.Description),
		Telephone:        strings.TrimSpace(s.Telephone),
		Email:            strings.TrimSpace(s.Email),
		Street:           strings.TrimSpace(s.StreetAddress),
		City:             strings.TrimSpace(s.AddressLocality),
		Region:           strings.TrimSpace(s.AddressRegion),
		PostalCode:       strings.TrimSpace(s.PostalCode),
		Country:          strings.TrimSpace(s.AddressCountry),
		Latitude:         strings.TrimSpace(s.GeoLatitude),
		Longitude:        strings.TrimSpace(s.GeoLongitude),
		AreaServed:       nonEmptyStrings(s.AreaServed),
		Credentials:      s.Credentials,
		SameAs:           s.SameAs,
		RequiredPhrases:  nonEmptyStrings(s.RequiredPhrases),
		ForbiddenPhrases: nonEmptyStrings(s.ForbiddenPhrases),
		Strict:           s.SeedsResolved,
	}

	if e.Name == "" && w.System != nil {
		e.Name = strings.TrimSpace(w.System.SiteName)
	}
	if e.Url == "" && w.System != nil {
		e.Url = strings.TrimRight(strings.TrimSpace(w.System.BaseUrl), "/")
	}
	if e.Url != "" {
		e.Url = strings.TrimRight(e.Url, "/")
	}
	return e
}

// geoAbsoluteURL 把可能是相对路径的地址补成绝对 URL。
//
// 与 JSON-LD 里 logo 的既有处理同源：站内上传的图片库里存的是 /uploads/x.png，
// 直接塞进结构化数据会被搜索引擎忽略（要求绝对地址）。
func (w *Website) geoAbsoluteURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(raw, "//") {
		return raw
	}
	base := ""
	if w.PluginStorage != nil {
		base = strings.TrimRight(strings.TrimSpace(w.PluginStorage.StorageUrl), "/")
	}
	if base == "" && w.System != nil {
		base = strings.TrimRight(strings.TrimSpace(w.System.BaseUrl), "/")
	}
	if base == "" {
		return raw
	}
	return base + "/" + strings.TrimLeft(raw, "/")
}

// Snapshot 把实体拍平成审计引擎可用的快照。
//
// 审计要审「实际输出」：经过空值兜底（Name 回落站点名、Logo 补全为绝对地址）
// 之后的实体，才是页脚/JSON-LD/llms.txt 里真正的那一份。直接读原始配置会让
// 「配置里没填名字、但页面输出了站点名」这种情况审成缺字段。
func (e *GeoEntity) Snapshot() geo.EntitySnapshot {
	if e == nil {
		return geo.EntitySnapshot{}
	}
	snap := geo.EntitySnapshot{
		Name:                    e.Name,
		LegalName:               e.LegalName,
		UnifiedSocialCreditCode: e.TaxID,
		Url:                     e.Url,
		Logo:                    e.Logo,
		Telephone:               e.Telephone,
		Email:                   e.Email,
		StreetAddress:           e.Street,
		AddressLocality:         e.City,
		AddressRegion:           e.Region,
		PostalCode:              e.PostalCode,
		AddressCountry:          e.Country,
		AreaServed:              e.AreaServed,
		FoundedDate:             e.FoundingDate,
		Credentials:             e.CredentialNames(),
	}
	for _, p := range e.SameAs {
		if u := strings.TrimSpace(p.Url); u != "" {
			snap.SameAs = append(snap.SameAs, u)
			snap.SameAsTypes = append(snap.SameAsTypes, p.Type)
		}
	}
	return snap
}

// geoLlmsFacts 生成 llms.txt 的实体事实块。
//
// 为什么放在 llms.txt 头部：「这是什么公司、叫什么全称、在哪、怎么联系、
// 有什么资质」是 AI 抓取时最先要回答的问题。只有结构化数据里有、正文里没有，
// 模型无法引用；只写在页脚又没有稳定的抓取入口。llms.txt 是给模型看的索引，
// 这几行放在这里最省事也最稳定。
//
// 标签用英文：llms.txt 的读者是模型不是人，与文件其余部分的英文标题一致。
// 没有值的字段整行不输出，不留 `- **Phone**: ` 这种半截事实。
func geoLlmsFacts(e *GeoEntity) []string {
	if e == nil {
		return nil
	}
	lines := make([]string, 0, 10)
	add := func(label, value string) {
		if v := strings.TrimSpace(value); v != "" {
			lines = append(lines, "- **"+label+"**: "+v)
		}
	}
	add("Name", e.Name)
	if e.LegalName != "" && e.LegalName != e.Name {
		add("Legal name", e.LegalName)
	}
	add("Unified social credit code", e.TaxID)
	add("Founded", e.FoundingDate)
	add("Address", e.AddressLine())
	add("Phone", e.Telephone)
	add("Email", e.Email)
	add("Area served", strings.Join(e.AreaServed, ", "))
	add("Credentials", strings.Join(e.CredentialNames(), "; "))
	if e.SameAsUrls() != nil {
		add("Profiles", strings.Join(e.SameAsUrls(), ", "))
	}
	return lines
}

// nonEmptyStrings 去掉空白项并 trim：配置里来自 textarea/tags 的输入经常带空行，
// 留着会在 JSON-LD 里输出空数组元素。
func nonEmptyStrings(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if s := strings.TrimSpace(v); s != "" {
			out = append(out, s)
		}
	}
	return out
}
