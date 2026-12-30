package provider

import (
	"fmt"
	"sort"
	"strings"

	"kandaoni.com/anqicms/config"
)

// GeoSeedCandidate 是一个实体字段在三份旧配置里的候选值。
//
// 迁移不是「一键导入」：三处配置之所以会各说各话，正是因为它们本来就不同源
// （系统设置是站点级、联系设置是客服级、结构化数据插件是给搜索引擎的）。
// 直接按某一份覆盖会静默改掉站点对外的说法，所以把三份摆出来逐字段选。
type GeoSeedCandidate struct {
	Field             string            `json:"field"`              // PluginGeoConfig 的 json 字段名
	Sources           map[string]string `json:"sources"`            // system|contact|json_ld → 候选值（无该来源则为空）
	Current           string            `json:"current"`            // 当前实体配置里的值
	RecommendedSource string            `json:"recommended_source"` // 推荐的来源（按字段权威度）
	Recommended       string            `json:"recommended"`        // 推荐值
}

// geoSeedRecommendOrder 是每个字段的候选来源优先顺序。
//
// 顺序不是随手排的：结构化数据插件里的字段是专门为实体声明填的（工商全称、
// 注册地址、经纬度），最接近 GEO 实体语义；系统设置是站点级（名字/域名/Logo）；
// 联系设置是客服口径（电话/邮箱/门店名）。电话这类两处都有值的字段，客服口径
// 更常更新，所以把 contact 放前面。
var geoSeedRecommendOrder = map[string][]string{
	"name":             {"json_ld", "system", "contact"},
	"legal_name":       {"json_ld"},
	"url":              {"json_ld", "system"},
	"logo":             {"json_ld", "system", "contact"},
	"description":      {"json_ld", "contact"},
	"telephone":        {"contact", "json_ld"},
	"email":            {"contact", "json_ld"},
	"street_address":   {"json_ld", "contact"},
	"address_locality": {"json_ld", "contact"},
	"address_region":   {"json_ld", "contact"},
	"postal_code":      {"json_ld", "contact"},
	"address_country":  {"json_ld", "contact"},
	"geo_latitude":     {"json_ld"},
	"geo_longitude":    {"json_ld"},
}

// GeoSeedCandidates 汇总三份旧配置对每个实体字段的说法。
//
// 返回顺序固定（按 geoSeedFieldOrder），前端表格不会因为 map 遍历而跳动。
func (w *Website) GeoSeedCandidates() []GeoSeedCandidate {
	result := make([]GeoSeedCandidate, 0, len(geoSeedFieldOrder))
	current := w.GetGeoSetting()
	for _, field := range geoSeedFieldOrder {
		sources := w.geoSeedSources(field)
		cand := GeoSeedCandidate{
			Field:   field,
			Sources: sources,
			Current: geoSeedValue(current, field),
		}
		for _, src := range geoSeedRecommendOrder[field] {
			if v := strings.TrimSpace(sources[src]); v != "" {
				cand.RecommendedSource = src
				cand.Recommended = v
				break
			}
		}
		result = append(result, cand)
	}
	return result
}

// ApplyGeoSeed 按 choices（field → 来源）写回实体配置，并标记迁移已确认。
//
// 语义细节：
//   - 选中的来源值为空时跳过该字段（不把现有值写成空），并把字段名返回给调用方，
//     让管理员看到「这一项那份配置里也是空的」，而不是静默成功；
//   - 全部应用完才置 SeedsResolved：部分失败时仍保持「未确认」，消费点继续回落
//     旧配置，不会出现「一半字段迁移了、一半没有」还被当成已完成。
func (w *Website) ApplyGeoSeed(choices map[string]string, now int64) ([]string, error) {
	if len(choices) == 0 {
		return nil, fmt.Errorf("没有选择任何字段")
	}
	base := w.GetGeoSetting()
	skipped := make([]string, 0)
	applied := 0
	// 记录逐字段选择：确认后旧配置不再参与输出，事后核对「这个值取自哪份」只能靠这张表。
	recorded := make(map[string]string, len(choices))
	for field, src := range choices {
		if _, ok := geoSeedRecommendOrder[field]; !ok {
			return nil, fmt.Errorf("未知字段 %q", field)
		}
		recorded[field] = src
		value := strings.TrimSpace(w.geoSeedSources(field)[src])
		if value == "" {
			skipped = append(skipped, field)
			continue
		}
		geoSeedSetValue(base, field, value)
		applied++
	}
	if applied == 0 {
		return skipped, fmt.Errorf("所选来源在这些字段上都是空的，没有写入任何值")
	}
	sort.Strings(skipped)
	base.SeedsResolved = true
	base.SeedsResolvedAt = now
	base.SeedSource = "mixed"
	base.SeedChoices = recorded
	base.SeedSkipped = skipped
	// 写回站点内存态：调用方（端点）接着用它落库。不写回的话，
	// 「迁移成功」的响应后面保存的仍是旧配置 —— 静默丢数据。
	w.PluginGeo = base
	return skipped, nil
}

// geoSeedSources 按来源取某个字段的候选值。没有对应来源的字段给空串，
// 前端据此把那一列显示为「—」。
func (w *Website) geoSeedSources(field string) map[string]string {
	out := map[string]string{
		"system":  "",
		"contact": "",
		"json_ld": "",
	}
	sys := w.System
	if sys != nil {
		switch field {
		case "name":
			out["system"] = sys.SiteName
		case "url":
			out["system"] = sys.BaseUrl
		case "logo":
			out["system"] = sys.SiteLogo
		}
	}
	if c := w.Contact; c != nil {
		switch field {
		case "name":
			out["contact"] = c.ShopName
		case "logo":
			out["contact"] = c.ShopLogo
		case "description":
			out["contact"] = c.ShopDescription
		case "telephone":
			out["contact"] = c.Cellphone
		case "email":
			out["contact"] = c.Email
		case "street_address", "address_locality", "address_region", "postal_code", "address_country":
			// 联系设置只有一整行地址，作为街道/城市等结构化字段的候选都很勉强；
			// 只让它参与 street_address，其余留给结构化数据插件，免得把整行地址
			// 拆错位置写进 addressLocality。
			if field == "street_address" {
				out["contact"] = c.Address
			}
		}
	}
	if j := w.PluginJsonLd; j != nil {
		switch field {
		case "name":
			out["json_ld"] = j.OrganizationName
			if out["json_ld"] == "" {
				out["json_ld"] = j.PersonName
			}
		case "legal_name":
			out["json_ld"] = j.OrganizationLegalName
		case "url":
			out["json_ld"] = j.OrganizationUrl
		case "logo":
			out["json_ld"] = j.LogoImage
			if out["json_ld"] == "" {
				out["json_ld"] = j.PersonImage
			}
		case "telephone":
			out["json_ld"] = j.ContactNumber
		case "street_address":
			out["json_ld"] = j.StreetAddress
		case "address_locality":
			out["json_ld"] = j.AddressLocality
		case "address_region":
			out["json_ld"] = j.AddressRegion
		case "postal_code":
			out["json_ld"] = j.PostalCode
		case "address_country":
			out["json_ld"] = j.AddressCountry
		case "geo_latitude":
			out["json_ld"] = j.GeoLatitude
		case "geo_longitude":
			out["json_ld"] = j.GeoLongitude
		}
	}
	// 地址里的国家常被填成中文（「中国」），结构化数据要 ISO 代码（CN）。
	// 这里不猜：原样给候选，让管理员自己看清是哪一种。
	return out
}

// geoSeedFieldOrder 固定字段展示顺序：先标识、后联系、最后地理坐标。
var geoSeedFieldOrder = []string{
	"name",
	"legal_name",
	"url",
	"logo",
	"description",
	"telephone",
	"email",
	"street_address",
	"address_locality",
	"address_region",
	"postal_code",
	"address_country",
	"geo_latitude",
	"geo_longitude",
}

// geoSeedValue 读实体配置里对应字段的现值。
func geoSeedValue(s *config.PluginGeoConfig, field string) string {
	if s == nil {
		return ""
	}
	switch field {
	case "name":
		return s.Name
	case "legal_name":
		return s.LegalName
	case "url":
		return s.Url
	case "logo":
		return s.Logo
	case "description":
		return s.Description
	case "telephone":
		return s.Telephone
	case "email":
		return s.Email
	case "street_address":
		return s.StreetAddress
	case "address_locality":
		return s.AddressLocality
	case "address_region":
		return s.AddressRegion
	case "postal_code":
		return s.PostalCode
	case "address_country":
		return s.AddressCountry
	case "geo_latitude":
		return s.GeoLatitude
	case "geo_longitude":
		return s.GeoLongitude
	}
	return ""
}

// geoSeedSetValue 写实体配置里对应字段。
func geoSeedSetValue(s *config.PluginGeoConfig, field, value string) {
	if s == nil {
		return
	}
	switch field {
	case "name":
		s.Name = value
	case "legal_name":
		s.LegalName = value
	case "url":
		s.Url = value
	case "logo":
		s.Logo = value
	case "description":
		s.Description = value
	case "telephone":
		s.Telephone = value
	case "email":
		s.Email = value
	case "street_address":
		s.StreetAddress = value
	case "address_locality":
		s.AddressLocality = value
	case "address_region":
		s.AddressRegion = value
	case "postal_code":
		s.PostalCode = value
	case "address_country":
		s.AddressCountry = value
	case "geo_latitude":
		s.GeoLatitude = value
	case "geo_longitude":
		s.GeoLongitude = value
	}
}
