package provider

import (
	"strings"
	"time"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

// placeTdkVars 是分站 TDK 的变量取值集合（R-401）。
//
// 变量表：
//
//	{country}   根节点名（境外分站的根节点即国家；国内为空）
//	{province}  省（直辖市与省同级）
//	{city}      市（直辖市节点 is_city=1，省市同名）
//	{district}  区县
//	{region}    叶子区域名（分站自己所在的那一级）
//	{districts} 该分站覆盖的区县列表（| 连接）
//	{business}  业务线名
//	{keyword}   业务线关键词
//	{phone}     站点实体电话
//	{company}   站点实体名称
//	{address}   站点实体地址
//	{updated}   内容更新时间（跟随内容版本）
type placeTdkVars struct {
	Country   string
	Province  string
	City      string
	District  string
	Region    string
	Districts string
	Business  string
	Keyword   string
	Phone     string
	Company   string
	Address   string
	Updated   string
}

// replacerPairs 生成占位符替换对。
//
// ⚠️ {districts} 与 {district} 是前缀关系（前者多一个 s）。
// Go 的 strings.NewReplacer 在同一位置命中多个模式时取**最长**的那个，
// 所以 {districts} 不会被 {district} 拆成 "思明区s" —— 但仍把更长的写在前面，
// 免得后人照抄这段时按"参数序优先"的旧认知改回去。
//
// 空值 → 替换成空串，即"删掉占位符"（规格 §4.1 的空值行为）：
// 页面标题里留一个 "{district}" 给用户看，比留一个空洞更糟。
func (v placeTdkVars) replacerPairs() []string {
	return []string{
		"{districts}", v.Districts,
		"{district}", v.District,
		"{country}", v.Country,
		"{province}", v.Province,
		"{city}", v.City,
		"{region}", v.Region,
		"{business}", v.Business,
		"{keyword}", v.Keyword,
		"{phone}", v.Phone,
		"{company}", v.Company,
		"{address}", v.Address,
		"{updated}", v.Updated,
	}
}

// ParsePlaceTdk 解析分站 TDK，写入 webInfo 的 Title / Keywords / Description。
//
// 这是分站 TDK 的**唯一**解析入口（R-401 / C9）：
// 直出页（controller/place.go）、静态缓存（provider/htmlCache.go）、
// 模板标签（tags/tdk.go）三处都只调它 —— 同一套变量在三个地方各解析一次，
// 结果一旦漂移，就是"缓存页的标题和直出页不一样"这类查不出来的差异。
//
// 幂等：占位符替换完之后再调一次不会改变结果（返回 false）。
// 返回值表示本次是否真的改动了 webInfo，调用方可据此决定要不要重建缓存。
func (w *Website) ParsePlaceTdk(place *model.Place, webInfo *response.WebInfo) bool {
	if place == nil || webInfo == nil {
		return false
	}
	vars := w.collectPlaceTdkVars(place)
	replacer := strings.NewReplacer(vars.replacerPairs()...)

	title := replacer.Replace(w.placeTdkTitle(place))
	keywords := replacer.Replace(w.placeTdkKeywords(place))
	description := replacer.Replace(w.placeTdkDescription(place))

	changed := false
	// 标题算出来是空串时不动 webInfo.Title：
	// 调用方（控制器）已经放上了分站名或页面标题，不能被空值抹掉。
	if title != "" && title != webInfo.Title {
		webInfo.Title = title
		changed = true
	}
	if keywords != "" && keywords != webInfo.Keywords {
		webInfo.Keywords = keywords
		changed = true
	}
	if description != "" && description != webInfo.Description {
		webInfo.Description = description
		changed = true
	}
	return changed
}

// placeTdkTitle 取分站标题模板（未做占位符替换）。
//
// 回落链（R-410，三段独立判断，不整块回落）：
//  1. Place 自身的 SeoTitle；
//  2. 业务线模板 TitleTpl（该分站挂在业务线上时）；
//  3. 分站自己的名字（保留历史行为：老分站没填 SEO 标题时显示分站名);
//  4. 站点默认 TDK。
func (w *Website) placeTdkTitle(place *model.Place) string {
	if place.SeoTitle != "" {
		return place.SeoTitle
	}
	if biz := w.placeTdkBusiness(place); biz != nil && biz.TitleTpl != "" {
		return biz.TitleTpl
	}
	if place.Title != "" {
		return place.Title
	}
	return w.Index.SeoTitle
}

// placeTdkKeywords 取分站关键词模板（未做占位符替换）。
//
// 回落链同标题，但第三段不是"分站名"而是站点默认关键词。
func (w *Website) placeTdkKeywords(place *model.Place) string {
	if place.Keywords != "" {
		return place.Keywords
	}
	if biz := w.placeTdkBusiness(place); biz != nil && biz.KeywordsTpl != "" {
		return biz.KeywordsTpl
	}
	if !w.placeTdkUseSiteDefault(place) {
		return ""
	}
	return w.Index.SeoKeywords
}

// placeTdkDescription 取分站描述模板（未做占位符替换）。
func (w *Website) placeTdkDescription(place *model.Place) string {
	if place.Description != "" {
		return place.Description
	}
	if biz := w.placeTdkBusiness(place); biz != nil && biz.DescTpl != "" {
		return biz.DescTpl
	}
	if !w.placeTdkUseSiteDefault(place) {
		return ""
	}
	return w.Index.SeoDescription
}

// placeTdkUseSiteDefault 判断能不能兜底到站点默认 TDK。
//
// 只对"挂了业务线"的分站开放：站点默认 TDK 是**首页**的标题/描述，
// 让一堆老分站集体套用首页描述，等于自己制造重复内容 ——
// 没有描述只是少一段 meta，比写错一段强。
func (w *Website) placeTdkUseSiteDefault(place *model.Place) bool {
	return w.placeTdkBusiness(place) != nil
}

// placeTdkBusiness 取分站关联的业务线（没有则返回 nil）。
func (w *Website) placeTdkBusiness(place *model.Place) *model.GeoBusiness {
	if place == nil || place.BizId == 0 || w.DB == nil {
		return nil
	}
	return w.GetGeoBusinessById(place.BizId)
}

// collectPlaceTdkVars 收集分站 TDK 的全部变量取值。
func (w *Website) collectPlaceTdkVars(place *model.Place) placeTdkVars {
	vars := placeTdkVars{}
	if place == nil {
		return vars
	}
	// 区域相关
	if place.RegionId > 0 {
		path := w.GetRegionPath(place.RegionId)
		vars.Country, vars.Province, vars.City, vars.District = placeRegionVars(path)
		if len(path) > 0 {
			vars.Region = path[len(path)-1].Name
		}
		vars.Districts = w.placeTdkDistricts(place.RegionId)
	}
	// 业务线
	if biz := w.placeTdkBusiness(place); biz != nil {
		vars.Business = biz.Name
		vars.Keyword = biz.Keyword
	}
	// 站点实体（电话/公司/地址统一走 GeoEntity 出口）
	if entity := w.GeoEntity(); entity != nil {
		vars.Phone = entity.Telephone
		vars.Company = entity.Name
		vars.Address = entity.AddressLine()
	}
	vars.Updated = placeUpdatedText(place)
	return vars
}

// placeRegionVars 按**路径位置**取省/市/区县（R-207 / R-402）。
//
// 不依赖固定 Level，因为境外分站可以是任意深度；国内还要兼容直辖市
// （省节点 is_city=1，省市同名）。
func placeRegionVars(path []*model.GeoRegion) (country, province, city, district string) {
	if len(path) == 0 {
		return
	}
	root := path[0]
	// 境外：根节点即国家（CountryCode 非 CN）。国内没有国家节点，
	// 根节点是省 —— 此时 {country} 为空，占位符被删掉。
	if root.CountryCode != "" && !strings.EqualFold(root.CountryCode, "CN") {
		country = root.Name
	}
	leaf := path[len(path)-1]
	switch {
	case len(path) >= 3:
		province = path[len(path)-3].Name
		city = path[len(path)-2].Name
		district = leaf.Name
	case len(path) == 2:
		province = path[0].Name
		if path[0].IsCity == 1 {
			// 直辖市：省节点兼作市（北京=北京市{province}{city}）
			city = path[0].Name
		}
		if leaf.Level >= 3 {
			district = leaf.Name
		} else {
			city = leaf.Name
		}
	default:
		province = path[0].Name
	}
	return
}

// placeTdkDistricts 取 {districts} 的取值：这个分站覆盖的区县列表。
//
// 口径：
//   - 区域有下级（市级分站）→ 取它的下级区域（本市各区县）；
//   - 区域没有下级（区县级分站）→ 取同父兄弟（同市其它区县）。
//
// 两种情况拿到的都是"这个分站覆盖的区县"，直接按规格字面的"同父兄弟"
// 只会让市级分站列出同省的其它城市 —— 那不是区县列表。
func (w *Website) placeTdkDistricts(regionId uint) string {
	if regionId == 0 {
		return ""
	}
	children := w.GetRegionChildren(regionId)
	names := make([]string, 0, len(children))
	for _, child := range children {
		names = append(names, child.Name)
	}
	if len(names) > 0 {
		return strings.Join(names, "|")
	}
	region := w.GetRegionById(regionId)
	if region == nil {
		return ""
	}
	for _, sibling := range w.GetRegionChildren(region.ParentId) {
		if sibling.Id == region.Id {
			continue
		}
		names = append(names, sibling.Name)
	}
	return strings.Join(names, "|")
}

// placeUpdatedText 取 {updated} 的取值（R-402）。
//
// 时间戳必须跟随**内容版本**，不能取当前时间：
// 用了 time.Now()，每次渲染都显示"刚刚更新"，而内容其实没变 ——
// AI 侧据此判断内容新鲜度就会一直判错。
//
// ContentVersion 是内容指纹（自增计数），本身不是时间；
// 内容变更时 UpdatedTime 与 ContentVersion 同步推进，
// 所以这里用 UpdatedTime 作为版本对应的时刻。
// 版本为 0（从未改过内容）时同样回落到 UpdatedTime。
func placeUpdatedText(place *model.Place) string {
	if place == nil {
		return ""
	}
	if place.ContentVersion == 0 && place.UpdatedTime == 0 {
		return ""
	}
	if place.UpdatedTime <= 0 {
		return ""
	}
	return time.Unix(place.UpdatedTime, 0).Format("2006-01-02 15:04:05")
}
