package provider

import (
	"sort"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// placeSiblingsMax 是互链名单的人数上限（R-701）。
//
// 同市最多约 30 个区县，130 是含跨级（市级 + 兄弟区县）、直辖市与历史数据的保守值。
// 上限存在的意义是"再多人也不至于把页面撑爆"，不是精确配额。
const placeSiblingsMax = 130

// PlaceSiblings 返回分站互链网格里的兄弟分站（R-701）。
//
// 口径：
//   - 只对「批量分站」参与（Level>0 || BizId>0）：手工分站没有地区×关键词的主题，
//     把它拉进互链网格，等于给一个没有主题的站导流（R-706）；
//   - 兄弟 = 同 biz_id 且同上级分站；
//   - 跨级：再加上上级分站本身（市级分站 + 兄弟区县构成一个网格）；
//   - 按 id 升序 —— 禁止 map 迭代序（AGENTS.md §11.5），否则每次生成的
//     llms.txt 内容顺序都在变，缓存与 diff 全是噪声；
//   - 上限 placeSiblingsMax。
//
// 这份名单有两个消费点：/cities 枢纽页的互链区块（R-704）与
// 分站 llms.txt 的 Customer Area Sites 段（R-705）—— 两者必须同源。
func (w *Website) PlaceSiblings(place *model.Place) []*model.Place {
	if place == nil {
		return nil
	}
	if place.BizId == 0 && place.Level == 0 {
		return nil
	}
	places := w.GetCachePlaces()
	result := make([]*model.Place, 0, 16)
	seen := map[uint]bool{place.Id: true}
	for _, item := range places {
		if item == nil || item.Id == place.Id {
			continue
		}
		if item.Status != config.ContentStatusOK {
			continue
		}
		if item.BizId == 0 && item.Level == 0 {
			continue
		}
		if item.BizId != place.BizId || item.ParentId != place.ParentId {
			continue
		}
		if seen[item.Id] {
			continue
		}
		seen[item.Id] = true
		result = append(result, item)
	}
	// 跨级：上级分站本身（市级分站）。
	if place.ParentId > 0 {
		if parent := w.GetPlaceFromCache(place.ParentId); parent != nil && !seen[parent.Id] {
			if parent.Status == config.ContentStatusOK && (parent.BizId != 0 || parent.Level != 0) {
				seen[parent.Id] = true
				result = append(result, parent)
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Id < result[j].Id })
	if len(result) > placeSiblingsMax {
		result = result[:placeSiblingsMax]
	}
	return result
}
