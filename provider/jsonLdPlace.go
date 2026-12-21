package provider

import (
	"kandaoni.com/anqicms/library/dialect"
	"log/slog"
	"strings"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

// buildPlaceDetailJsonLd 生成分站详情页的结构化数据（R-611 ~ R-614）。
//
// 输出两个节点：
//   - LocalBusiness：复用 buildOrganizationJsonLd（内部已走
//     applyGeoOrganizationJsonLd + geoJsonLdAddress），再按分站上下文覆盖
//     areaServed / knowsAbout / url / addressLocality / addressCountry；
//   - FAQPage：来自绑定到该分站的文档里 schema_role=faq 的 texts 字段，
//     @id 基于分站 canonical（R-612）。
//
// 关闭开关（PluginPlace.SubsiteJsonLd=false）时不输出任何分站 schema，
// FAQPage 也不能漏出去（R-613）。手工分站（Level=0 且 BizId=0）不参与
// 站群新行为（R-901），同样返回 nil。
func (w *Website) buildPlaceDetailJsonLd(viewData map[string]interface{}, webInfo *response.WebInfo) []interface{} {
	if webInfo == nil {
		return nil
	}
	if w.PluginPlace == nil || !w.PluginPlace.Open || !w.PluginPlace.SubsiteJsonLd {
		return nil
	}
	place, ok := viewData["place"].(*model.Place)
	if !ok || place == nil {
		return nil
	}
	// R-901：手工分站（Level=0 && BizId=0）不走分站 JSON-LD 扩展。
	if place.Level == 0 && place.BizId == 0 {
		return nil
	}

	canonical := strings.TrimSpace(webInfo.CanonicalUrl)
	if canonical == "" {
		canonical = strings.TrimSpace(place.Link)
	}
	if canonical == "" {
		canonical = strings.TrimSpace(w.GetUrl("place", place, 0))
	}

	var jsonLdList []interface{}
	if business := w.buildPlaceLocalBusinessJsonLd(place, canonical); business != nil {
		jsonLdList = append(jsonLdList, business)
	}

	// FAQPage 的 @id 固定基于分站 canonical：复制一份 webInfo，避免把
	// 空 canonical 的页面信息带进结构化数据。
	faqInfo := jsonLdWebInfoWithCanonical(webInfo, canonical)
	if faqLd := buildFaqPageJsonLd(w.placeBoundFaqItems(place), faqInfo); faqLd != nil {
		jsonLdList = append(jsonLdList, faqLd)
	}

	return jsonLdList
}

// buildPlaceLocalBusinessJsonLd 在组织节点基础上生成分站的 LocalBusiness。
func (w *Website) buildPlaceLocalBusinessJsonLd(place *model.Place, canonical string) iris.Map {
	if place == nil {
		return nil
	}
	// buildOrganizationJsonLd 已复用 GEO 实体（applyGeoOrganizationJsonLd）
	// 与 geoJsonLdAddress；这里只做分站上下文覆盖。
	jsonLd := w.buildOrganizationJsonLd()
	jsonLd["@type"] = "LocalBusiness"
	w.applyPlaceGeoCoordinatesJsonLd(jsonLd, place)

	if canonical != "" {
		jsonLd["url"] = canonical
		jsonLd["@id"] = canonical
	}

	var leaf *model.GeoRegion
	if place.RegionId > 0 {
		leaf = w.GetRegionById(place.RegionId)
		if leaf == nil {
			if path := w.GetRegionPath(place.RegionId); len(path) > 0 {
				leaf = path[len(path)-1]
			}
		}
	}

	addressLocality := ""
	addressCountry := ""
	areaServed := ""
	if leaf != nil {
		addressLocality = strings.TrimSpace(leaf.Name)
		addressCountry = strings.TrimSpace(leaf.CountryCode)
		// 叶子区域全名优先用地区库的 merger_name（如「福建省 厦门市 思明区」），
		// 缺失时回落到叶子区域名。
		areaServed = strings.TrimSpace(leaf.MergerName)
		if areaServed == "" {
			areaServed = addressLocality
		}
	}
	if areaServed != "" {
		jsonLd["areaServed"] = areaServed
	}

	if biz := w.placeTdkBusiness(place); biz != nil {
		if keyword := strings.TrimSpace(biz.Keyword); keyword != "" {
			jsonLd["knowsAbout"] = keyword
		}
	}

	// R-614：addressCountry 取区域 CountryCode（境外必需），addressLocality
	// 取叶子区域名。其余地址字段沿用组织/实体地址，不丢失街道与邮编。
	addr := iris.Map{}
	if existing, ok := jsonLd["address"].(iris.Map); ok {
		for k, v := range existing {
			addr[k] = v
		}
	}
	if _, ok := addr["@type"]; !ok && len(addr) > 0 {
		addr["@type"] = "PostalAddress"
	}
	if addressLocality != "" {
		addr["addressLocality"] = addressLocality
	}
	if addressCountry != "" {
		addr["addressCountry"] = addressCountry
	}
	if len(addr) > 0 {
		if _, ok := addr["@type"]; !ok {
			addr["@type"] = "PostalAddress"
		}
		jsonLd["address"] = addr
	}

	return jsonLd
}

// applyPlaceGeoCoordinatesJsonLd 给分站 LocalBusiness 输出该分站所在地区的 GeoCoordinates。
//
// 取值优先级：分站自身坐标 → 所属区域沿父链继承的坐标 → 保留组织 JSON-LD
// 已有的站点级坐标（站点设置里配了 geo_latitude/geo_longitude 时）。
// 经纬度必须成对非零（0,0 视为未设置），避免只输出半截坐标。
func (w *Website) applyPlaceGeoCoordinatesJsonLd(jsonLd iris.Map, place *model.Place) {
	if jsonLd == nil || place == nil {
		return
	}
	lat, lng := place.Latitude, place.Longitude
	if lat == 0 || lng == 0 {
		regionLat, regionLng, _ := w.RegionCoordinates(place.RegionId)
		if regionLat != 0 && regionLng != 0 {
			lat, lng = regionLat, regionLng
		}
	}
	if lat == 0 || lng == 0 {
		return
	}
	jsonLd["geo"] = iris.Map{
		"@type":     "GeoCoordinates",
		"latitude":  lat,
		"longitude": lng,
	}
}

// placeBoundFaqItems 取分站绑定的文档里 schema_role=faq 的问答条目（R-612）。
//
// archives 表只存已发布内容，没有 status 列可过滤；按 id 升序保证同页输出
// 顺序稳定（禁止 map/数据库自然序漂移）。
func (w *Website) placeBoundFaqItems(place *model.Place) []jsonLdFaqItem {
	if place == nil || place.Id == 0 || w.DB == nil {
		return nil
	}
	var archives []*model.Archive
	if err := w.DB.Model(&model.Archive{}).
		Where(dialect.Q(w.DB, "`place_id` = ?"), place.Id).
		Order(dialect.Q(w.DB, "`id` ASC")).
		Find(&archives).Error; err != nil {
		slog.Error("查询分站绑定的 FAQ 文档失败", "place_id", place.Id, "error", err)
		return nil
	}
	var items []jsonLdFaqItem
	for _, archive := range archives {
		items = append(items, jsonLdFaqItems(w.jsonLdArchiveExtra(archive))...)
	}
	return items
}

// jsonLdWebInfoWithCanonical 返回把 canonical 覆盖后的 webInfo 副本。
func jsonLdWebInfoWithCanonical(webInfo *response.WebInfo, canonical string) *response.WebInfo {
	if webInfo == nil {
		return nil
	}
	if webInfo.CanonicalUrl == canonical {
		return webInfo
	}
	cloned := *webInfo
	cloned.CanonicalUrl = canonical
	return &cloned
}
