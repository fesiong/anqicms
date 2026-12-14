package provider

import (
	"strings"

	"github.com/kataras/iris/v12"
)

// 本文件是「GEO 实体 → JSON-LD」的接线层。
//
// 原则：同一个事实只能有一个来源。启用 GEO 实体后，实体身份字段一律以它为准，
// JSON-LD 插件里同名字段被覆盖而不是「谁有值用谁」；插件只保留实体配置里没有
// 概念的字段（营业时间、价格区间、contactType）。
//
// Strict（已完成首次迁移确认）时还要把 Geo 里为空的字段从节点上删掉 —— 否则旧
// 配置会以「兜底」的名义长期留在输出里，五处载体永远对不上。

// applyGeoOrganizationJsonLd 用 GEO 实体覆盖 Organization 节点。
func applyGeoOrganizationJsonLd(jsonLd iris.Map, e *GeoEntity) {
	if jsonLd == nil || e == nil {
		return
	}
	if e.OrganizationType != "" {
		jsonLd["@type"] = e.OrganizationType
	}
	if e.Name != "" {
		jsonLd["name"] = e.Name
	}
	applyGeoIdFields(jsonLd, e)
	setOrDeleteKey(jsonLd, "legalName", e.LegalName, e.Strict)
	setOrDeleteKey(jsonLd, "description", e.Description, e.Strict)
	setOrDeleteKey(jsonLd, "taxID", e.TaxID, e.Strict)
	setOrDeleteKey(jsonLd, "foundingDate", e.FoundingDate, e.Strict)
	setOrDeleteKey(jsonLd, "logo", e.Logo, e.Strict)

	if urls := e.SameAsUrls(); len(urls) > 0 {
		jsonLd["sameAs"] = urls
	} else if e.Strict {
		delete(jsonLd, "sameAs")
	}
	if len(e.AreaServed) > 0 {
		jsonLd["areaServed"] = e.AreaServed
	} else if e.Strict {
		delete(jsonLd, "areaServed")
	}
	if addr := geoJsonLdAddress(e); addr != nil {
		jsonLd["address"] = addr
	} else if e.Strict {
		delete(jsonLd, "address")
	}
	if coord := geoJsonLdCoordinates(e); coord != nil {
		jsonLd["geo"] = coord
	} else if e.Strict {
		delete(jsonLd, "geo")
	}
	if cred := geoJsonLdHasCredential(e); len(cred) > 0 {
		jsonLd["hasCredential"] = cred
	} else if e.Strict {
		delete(jsonLd, "hasCredential")
	}
	applyGeoContactPoint(jsonLd, e)
}

// applyGeoPersonJsonLd 用 GEO 实体覆盖 Person 节点。
//
// Person 与 Organization 的差别：用 image 而不是 logo，职务（jobTitle）只能来自
// 旧配置（实体配置里没有这个字段），所以严格模式下直接删掉，避免「实体说这是
// 个人、却挂着旧插件留下的职务」。
func applyGeoPersonJsonLd(jsonLd iris.Map, e *GeoEntity) {
	if jsonLd == nil || e == nil {
		return
	}
	jsonLd["@type"] = "Person"
	if e.Name != "" {
		jsonLd["name"] = e.Name
	}
	applyGeoIdFields(jsonLd, e)
	setOrDeleteKey(jsonLd, "image", e.Logo, e.Strict)
	setOrDeleteKey(jsonLd, "description", e.Description, e.Strict)
	setOrDeleteKey(jsonLd, "email", e.Email, e.Strict)
	setOrDeleteKey(jsonLd, "telephone", e.Telephone, e.Strict)
	if e.Strict {
		delete(jsonLd, "jobTitle")
	}

	if urls := e.SameAsUrls(); len(urls) > 0 {
		jsonLd["sameAs"] = urls
	} else if e.Strict {
		delete(jsonLd, "sameAs")
	}
	if addr := geoJsonLdAddress(e); addr != nil {
		jsonLd["address"] = addr
	} else if e.Strict {
		delete(jsonLd, "address")
	}
	if coord := geoJsonLdCoordinates(e); coord != nil {
		jsonLd["geo"] = coord
	} else if e.Strict {
		delete(jsonLd, "geo")
	}
	if cred := geoJsonLdHasCredential(e); len(cred) > 0 {
		jsonLd["hasCredential"] = cred
	} else if e.Strict {
		delete(jsonLd, "hasCredential")
	}
}

// applyGeoIdFields 处理 url 与 @id：两者必须一致，@id 是图里被其它节点引用的锚。
func applyGeoIdFields(jsonLd iris.Map, e *GeoEntity) {
	if e.Url != "" {
		jsonLd["url"] = e.Url
		jsonLd["@id"] = e.Url
		return
	}
	if e.Strict {
		delete(jsonLd, "url")
		delete(jsonLd, "@id")
	}
}

// applyGeoContactPoint 让 contactPoint 的电话/邮箱也来自实体配置。
//
// 这里只覆盖电话与邮箱：contactType（客服/技术支持）与 contactUrl 是旧插件的
// 概念，实体配置里没有，保留。节点上只剩 @type 时整个删掉，不留空壳。
func applyGeoContactPoint(jsonLd iris.Map, e *GeoEntity) {
	if e.Telephone == "" && e.Email == "" && !e.Strict {
		return
	}
	cp, _ := jsonLd["contactPoint"].(iris.Map)
	if cp == nil {
		cp = iris.Map{"@type": "ContactPoint"}
	}
	if e.Telephone != "" {
		cp["telephone"] = e.Telephone
	} else if e.Strict {
		delete(cp, "telephone")
	}
	if e.Email != "" {
		cp["email"] = e.Email
	} else if e.Strict {
		delete(cp, "email")
	}
	// contactPoint.url 必须跟着实体地址走：节点里 url/@id 已被实体覆盖，
	// 联系方式却还指向旧域名，就会在同一段结构化数据里出现两个站点地址。
	if e.Url != "" {
		cp["url"] = e.Url
	} else if u, ok := jsonLd["url"]; ok {
		cp["url"] = u
	}
	if len(cp) <= 1 {
		delete(jsonLd, "contactPoint")
		return
	}
	jsonLd["contactPoint"] = cp
}

// setOrDeleteKey 有值就写，没值且处于严格模式就删；非严格模式保留原值。
func setOrDeleteKey(m iris.Map, key, val string, strict bool) {
	if val != "" {
		m[key] = val
		return
	}
	if strict {
		delete(m, key)
	}
}

// geoJsonLdAddress 只在至少有一个地址分量时返回 PostalAddress，避免空壳节点。
func geoJsonLdAddress(e *GeoEntity) iris.Map {
	addr := iris.Map{"@type": "PostalAddress"}
	if e.Street != "" {
		addr["streetAddress"] = e.Street
	}
	if e.City != "" {
		addr["addressLocality"] = e.City
	}
	if e.Region != "" {
		addr["addressRegion"] = e.Region
	}
	if e.PostalCode != "" {
		addr["postalCode"] = e.PostalCode
	}
	if e.Country != "" {
		addr["addressCountry"] = e.Country
	}
	if len(addr) == 1 {
		return nil
	}
	return addr
}

// geoJsonLdCoordinates 经纬度缺一不可：只给经度比不给更糟（会被当成配置错误）。
func geoJsonLdCoordinates(e *GeoEntity) iris.Map {
	if e.Latitude == "" || e.Longitude == "" {
		return nil
	}
	return iris.Map{
		"@type":     "GeoCoordinates",
		"latitude":  e.Latitude,
		"longitude": e.Longitude,
	}
}

// geoJsonLdHasCredential 输出资质。schema.org 的 hasCredential 接受
// EducationalOccupationalCredential，名称是必需，颁发机构用 recognizedBy。
//
// 证书编号与取得日期不强塞进结构化字段：配置里是自由文本，硬映射到
// dateCreated/identifier 会产出非法日期。编号放 identifier（允许纯文本即可），
// 日期只在人工可见的载体（页脚/llms）出现。
func geoJsonLdHasCredential(e *GeoEntity) []iris.Map {
	out := make([]iris.Map, 0, len(e.Credentials))
	for _, c := range e.Credentials {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		item := iris.Map{
			"@type": "EducationalOccupationalCredential",
			"name":  name,
		}
		if issuer := strings.TrimSpace(c.Issuer); issuer != "" {
			item["recognizedBy"] = iris.Map{
				"@type": "Organization",
				"name":  issuer,
			}
		}
		if num := strings.TrimSpace(c.Number); num != "" {
			item["identifier"] = num
		}
		out = append(out, item)
	}
	return out
}
