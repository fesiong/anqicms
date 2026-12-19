package provider

import (
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// 长尾虚拟分站（方案 A MVP）。
//
// places 表只保存真实分站（手工 + 已物化批量）；区域 × 业务线长尾组合不落库，
// 开启开关后由路由按 token 动态解析为虚拟分站，复用现有模板/区域/业务线/TDK/JSON-LD/HTML 缓存链路。
//
// 硬约束：
//   - 真实分站永远优先：同 token 已存在真实分站时，虚拟解析返回 nil，绝不覆盖/隐藏；
//   - 虚拟分站 Id=0，不进后台列表/sitemap/llms.txt/枢纽页/批量缓存/互链重算；
//   - 开关关闭（默认）时整条路径不产生任何虚拟对象；
//   - 内容指纹随区域/业务线/相关配置变化，ETag 与 HTML 缓存自动失效。

// virtualTokenPattern 校验虚拟分站 token 字符集：小写字母、数字、连字符。
// 业务码进子域名/目录段，必须严格；非法字符直接拒绝解析。
var virtualTokenPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$`)

// VirtualPlaceEnabled 是否启用长尾虚拟页面。
func (w *Website) VirtualPlaceEnabled() bool {
	return w != nil && w.PluginPlace != nil && w.PluginPlace.Open && w.PluginPlace.VirtualLongTail
}

// ResolveVirtualPlaceByToken 按 token 解析一个不落库的虚拟分站；无法解析返回 nil。
//
// token 规则与批量建站一致：{区域唯一 token}-{业务线 pinyin_code}
// （区域 token 自带 `-`，如 beijing-zhaoyang-cleaning），按最长区域前缀尝试拆分。
// 必须恰好命中唯一的启用区域 + 启用业务线；歧义/停用/未知/非法一律返回 nil。
func (w *Website) ResolveVirtualPlaceByToken(token string) *model.Place {
	if !w.VirtualPlaceEnabled() {
		return nil
	}
	token = strings.TrimSpace(token)
	if !virtualTokenPattern.MatchString(token) {
		return nil
	}
	// 真实分站永远优先。
	if w.GetPlaceFromCacheByToken(token) != nil {
		return nil
	}

	regionByToken, regionById := w.virtualRegionIndex()
	bizByCode := w.virtualBusinessIndex()
	if len(regionByToken) == 0 || len(bizByCode) == 0 {
		return nil
	}

	segments := strings.Split(token, "-")
	// 优先最长 region token：从最接近整段的拆分点往下试。
	for k := len(segments) - 1; k >= 1; k-- {
		regionToken := strings.Join(segments[:k], "-")
		bizCode := strings.ToLower(strings.Join(segments[k:], "-"))
		region, ok := regionByToken[regionToken]
		if !ok {
			continue
		}
		biz, ok := bizByCode[bizCode]
		if !ok {
			continue
		}
		return w.buildVirtualPlace(token, region, biz, regionById)
	}
	return nil
}

// virtualRegionIndex 构建「启用且父链全启用」的区域索引：token→region 与 id→region。
// 只取市/区县（level 2/3），与批量建站口径一致。
func (w *Website) virtualRegionIndex() (map[string]*model.GeoRegion, map[uint]*model.GeoRegion) {
	byToken := make(map[string]*model.GeoRegion)
	byId := make(map[uint]*model.GeoRegion)
	index := w.regionIndex()
	if index == nil {
		return byToken, byId
	}
	// byId 保存全部区域（含省/国家等祖先），供 RegionPath 沿父链取名；
	// byToken 只收录「启用且父链全启用」的市/区县。
	for id, region := range index.byId {
		byId[id] = region
	}
	for _, region := range index.byId {
		if region == nil || region.Status != 1 {
			continue
		}
		if region.Level < 2 || region.Level > 3 {
			continue
		}
		if !w.virtualRegionChainEnabled(index.byId, region.Id) {
			continue
		}
		// 直接用本次已构建的 index，避免在循环里重复调用 UniqueRegionToken
		// 触发 regionIndex() 反复重建（O(n²)）。
		token := uniqueRegionToken(index, region)
		if token == "" {
			continue
		}
		byToken[token] = region
	}
	return byToken, byId
}

// virtualRegionChainEnabled 沿父链校验所有祖先区域均启用（成环截断兜底）。
func (w *Website) virtualRegionChainEnabled(byId map[uint]*model.GeoRegion, regionId uint) bool {
	visited := make(map[uint]bool)
	current := regionId
	for depth := 0; depth < 8 && current != 0; depth++ {
		if visited[current] {
			return false
		}
		visited[current] = true
		region := byId[current]
		if region == nil {
			return false
		}
		if region.Status != 1 {
			return false
		}
		current = region.ParentId
	}
	return true
}

// virtualBusinessIndex 构建启用业务线索引：lower(pinyin_code)→biz。
func (w *Website) virtualBusinessIndex() map[string]*model.GeoBusiness {
	byCode := make(map[string]*model.GeoBusiness)
	for _, biz := range w.GetGeoBusinesses(1) {
		if biz == nil || biz.Status != 1 || strings.TrimSpace(biz.PinyinCode) == "" {
			continue
		}
		byCode[strings.ToLower(strings.TrimSpace(biz.PinyinCode))] = biz
	}
	return byCode
}

// buildVirtualPlace 构造虚拟分站对象（不落库）。
func (w *Website) buildVirtualPlace(token string, region *model.GeoRegion, biz *model.GeoBusiness,
	regionById map[uint]*model.GeoRegion) *model.Place {
	level := w.placeLevelOfRegion(region.Id)
	parentId := w.findParentPlaceId(biz.Id, region.Id)
	title := region.Name + biz.Name

	lat, lng, tz := w.RegionCoordinates(region.Id)

	place := &model.Place{
		IsVirtual:      true,
		UrlToken:       token,
		BizId:          biz.Id,
		RegionId:       region.Id,
		Level:          level,
		ParentId:       parentId,
		Title:          title,
		Status:         config.ContentStatusOK,
		PublishedAt:    1,
		ExpireAt:       0,
		Theme:          w.PluginPlace.BatchTheme,
		Template:       "",
		Latitude:       lat,
		Longitude:      lng,
		Timezone:       tz,
		BizName:        biz.Name,
		RegionName:     region.Name,
		RegionPath:     regionPathFromIndex(regionById, region.Id, make(map[uint]string)),
		ContentVersion: w.virtualPlaceFingerprint(region, biz),
	}
	place.Link = w.GetUrl("place", place, 0)
	return place
}

// virtualPlaceFingerprint 计算虚拟分站的确定性内容版本指纹（>0）。
//
// 纳入：区域名/编码/拼音/父链/坐标/时区/状态/更新时间；业务线名/码/关键词/TDK 模板/状态/更新时间；
// 影响渲染的站点配置（BatchTheme、SubsiteJsonLd、AreaSitesPage、Expiry*）。
// 任一项变化后指纹改变，ETag 与 HTML 缓存随之失效。
func (w *Website) virtualPlaceFingerprint(region *model.GeoRegion, biz *model.GeoBusiness) int64 {
	var cfg config.PluginPlaceConfig
	if w.PluginPlace != nil {
		cfg = *w.PluginPlace
	}
	raw := strings.Join([]string{
		// region
		fmt.Sprintf("r%d|%d|%s|%s|%s|%d|%f|%f|%s|%d|%d|%s|%s",
			region.Id, region.ParentId, region.Name, region.Code, region.Pinyin,
			region.Level, region.Latitude, region.Longitude, region.Timezone,
			region.Status, region.UpdatedTime, region.MergerName, region.CountryCode),
		// biz
		fmt.Sprintf("b%d|%s|%s|%s|%s|%s|%s|%d|%d",
			biz.Id, biz.Name, biz.PinyinCode, biz.Keyword,
			biz.TitleTpl, biz.KeywordsTpl, biz.DescTpl, biz.Status, biz.UpdatedTime),
		// config affecting render
		fmt.Sprintf("c%s|%t|%t|%d|%d",
			cfg.BatchTheme, cfg.SubsiteJsonLd, cfg.AreaSitesPage,
			cfg.ExpiryNoindex, cfg.ExpiryGone),
	}, "||")

	sum := fnv.New64a()
	_, _ = sum.Write([]byte(raw))
	// 清掉最高位保证是正 int64；fnv64a 散列足够确定性，MVP 不依赖抗碰撞。
	v := int64(sum.Sum64() & 0x7FFFFFFFFFFFFFFF)
	if v <= 0 {
		return 1
	}
	return v
}
