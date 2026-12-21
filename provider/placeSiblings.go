package provider

import (
	"encoding/json"
	"kandaoni.com/anqicms/library/dialect"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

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

// PlaceSiblingPlaces 返回渲染互链网格用的兄弟分站名单（R-702 / R-706）。
//
// 优先读取落库的 SiblingsJSON（id 数组），再用分站缓存拼装 title/link/level ——
// 这样标题改名后互链文案自动生效（R-702），不必回写每个兄弟站的 JSON。
// SiblingsJSON 为空串表示尚未重算过（存量/新建站），此时回落为实时计算，
// 避免升级后到首次重算之间页面没有互链。手工分站不读任何人的 SiblingsJSON（R-706）。
func (w *Website) PlaceSiblingPlaces(place *model.Place) []*model.Place {
	if place == nil || isManualPlace(place) {
		return nil
	}
	raw := strings.TrimSpace(place.SiblingsJSON)
	if raw == "" {
		return w.PlaceSiblings(place)
	}
	ids, ok := parsePlaceSiblingIDs(raw)
	if !ok {
		// 脏数据不让页面报错：回落实时计算。
		return w.PlaceSiblings(place)
	}
	result := make([]*model.Place, 0, len(ids))
	seen := map[uint]bool{place.Id: true}
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		item := w.GetPlaceFromCache(id)
		if item == nil || isManualPlace(item) || item.Status != config.ContentStatusOK {
			continue
		}
		result = append(result, item)
	}
	return result
}

// PlaceHubPlaces 返回 /cities 枢纽页互链区块要列出的分站（R-703 / R-706）。
//
// 口径：启用（status=1）、已发布（published_at>0）、批量分站（level>0 || biz_id>0），
// 且父链全为启用（R-206）；按 id 升序。手工分站不进枢纽互链（R-221 / R-706）。
func (w *Website) PlaceHubPlaces() []*model.Place {
	if w == nil || w.DB == nil {
		return nil
	}
	if !w.DB.Migrator().HasTable(&model.Place{}) {
		return nil
	}
	var places []*model.Place
	if err := w.DB.Model(&model.Place{}).
		Where(dialect.Q(w.DB, "`status` = ?"), config.ContentStatusOK).
		Where(dialect.Q(w.DB, "`published_at` > ?"), 0).
		Where(dialect.Q(w.DB, "(`level` > ? OR `biz_id` > ?)"), 0, 0).
		Order(dialect.Q(w.DB, "`id` ASC")).
		Find(&places).Error; err != nil {
		slog.Error("查询枢纽页分站失败", "site_id", w.Id, "error", err)
		return nil
	}
	byId := make(map[uint]*model.Place, len(places))
	for _, p := range places {
		if p != nil {
			byId[p.Id] = p
		}
	}
	result := make([]*model.Place, 0, len(places))
	now := time.Now()
	for _, p := range places {
		if p == nil {
			continue
		}
		// R-920：到期 410 的分站从枢纽页移除。
		if w.PlacePublishState(p, now) == PlaceStateGone {
			continue
		}
		// 父链全为启用：未启用的上级分站会让整棵子树从枢纽页消失（R-206）。
		parentId := p.ParentId
		disabled := false
		for parentId > 0 {
			parent, ok := byId[parentId]
			if !ok {
				// 上级不在本结果集里：再查一次缓存，停用的上级也会被过滤掉。
				if parent = w.GetPlaceFromCache(parentId); parent == nil {
					break
				}
			}
			if parent.Status != config.ContentStatusOK || w.PlacePublishState(parent, now) == PlaceStateGone {
				disabled = true
				break
			}
			if parent.ParentId == parentId {
				break
			}
			parentId = parent.ParentId
		}
		if disabled {
			continue
		}
		p.Link = w.GetUrl("place", p, 0)
		result = append(result, p)
	}
	return result
}

// placeSiblingIDs 从兄弟分站列表里提取 id 数组（id ASC，去重，上限 130）。
func placeSiblingIDs(place *model.Place, siblings []*model.Place) []uint {
	ids := make([]uint, 0, len(siblings))
	seen := make(map[uint]bool, len(siblings))
	for _, item := range siblings {
		if item == nil || item.Id == 0 {
			continue
		}
		if place != nil && item.Id == place.Id {
			continue
		}
		if seen[item.Id] {
			continue
		}
		seen[item.Id] = true
		ids = append(ids, item.Id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if len(ids) > placeSiblingsMax {
		ids = ids[:placeSiblingsMax]
	}
	return ids
}

// marshalPlaceSiblingIDs 把 id 数组序列化为 R-702 规定的 JSON 数组形式。
//
// 必须是 `[]` 而不是 `null`：空名单与"尚未重算"（空串）语义不同。
func marshalPlaceSiblingIDs(ids []uint) string {
	if ids == nil {
		ids = []uint{}
	}
	data, err := json.Marshal(ids)
	if err != nil {
		return "[]"
	}
	return string(data)
}

// parsePlaceSiblingIDs 解析 SiblingsJSON（只接受 JSON 数组）。
func parsePlaceSiblingIDs(raw string) ([]uint, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "[") {
		return nil, false
	}
	var ids []uint
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, false
	}
	if len(ids) > placeSiblingsMax {
		ids = ids[:placeSiblingsMax]
	}
	return ids, true
}

// RecalcPlaceSiblings 重算某分站所在城市的兄弟分站清单（R-701）。
//
// 同一城市的所有兄弟站一起重算：新增/删除/改标题影响的是整组互链网格，
// 只写单个站点的 SiblingsJSON 会让同市兄弟看到不同的名单。
func (w *Website) RecalcPlaceSiblings(place *model.Place) error {
	if place == nil || isManualPlace(place) {
		return nil
	}
	return w.RecalcPlaceSiblingsByCity(place.BizId, place.ParentId)
}

// RecalcPlaceSiblingsByCity 重算同一 (biz_id, 上级分站) 城市的互链名单并落库（R-701/R-702）。
//
// 公开入口按「整组重算即失效整组」处理：互链网格变化（含兄弟站标题改名）
// 会让同市兄弟站的页面内容变化，必须推进各站点的 ContentVersion（R-625 ④）
// 并失效其 HTML 缓存。异步触发路径内部按变更条件收窄推进范围。
func (w *Website) RecalcPlaceSiblingsByCity(bizId uint, cityPlaceId uint) error {
	return w.recalcPlaceSiblingsCity(bizId, cityPlaceId, true, 0)
}

// recalcPlaceSiblingsCity 是互链重算的唯一实现。
//
// forceBump 为 true 时，即使 id 列表没变也推进整组版本（标题/URL 改名时
// 互链文案变了但 id 数组不变）；skipBumpId 用于跳过触发本次重算的源分站
// （它已在保存路径里推进过版本，不重复 +1）。
func (w *Website) recalcPlaceSiblingsCity(bizId uint, cityPlaceId uint, forceBump bool, skipBumpId uint) error {
	if w == nil || w.DB == nil {
		return nil
	}
	if bizId == 0 && cityPlaceId == 0 {
		// 手工分站组不参与 sibling 计算（R-706）。
		return nil
	}
	if !w.DB.Migrator().HasTable(&model.Place{}) {
		return nil
	}
	// 先清缓存，确保按最新的启用/删除/改名状态计算。
	w.DeleteCachePlaces()
	cached := w.GetCachePlaces()
	members := make([]*model.Place, 0, 16)
	for _, p := range cached {
		if p == nil || isManualPlace(p) {
			continue
		}
		if p.BizId != bizId || p.ParentId != cityPlaceId {
			continue
		}
		members = append(members, p)
	}
	if len(members) == 0 {
		return nil
	}
	sort.Slice(members, func(i, j int) bool { return members[i].Id < members[j].Id })

	type siblingUpdate struct {
		place   *model.Place
		jsonStr string
		changed bool
	}
	updates := make([]siblingUpdate, 0, len(members))
	for _, member := range members {
		var ids []uint
		if member.Status == config.ContentStatusOK {
			ids = placeSiblingIDs(member, w.PlaceSiblings(member))
		}
		jsonStr := marshalPlaceSiblingIDs(ids)
		changed := strings.TrimSpace(member.SiblingsJSON) != jsonStr
		updates = append(updates, siblingUpdate{place: member, jsonStr: jsonStr, changed: changed})
	}

	var firstErr error
	for i := range updates {
		up := &updates[i]
		if !up.changed {
			continue
		}
		if err := w.DB.Model(&model.Place{}).
			Where(dialect.Q(w.DB, "`id` = ?"), up.place.Id).
			UpdateColumn("siblings_json", up.jsonStr).Error; err != nil {
			slog.Error("写入分站互链名单失败", "place_id", up.place.Id, "error", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		up.place.SiblingsJSON = up.jsonStr
	}

	// R-625 ④：互链网格变化影响的分站推进版本并失效 HTML 缓存。
	for i := range updates {
		up := &updates[i]
		if up.place.Id == skipBumpId {
			continue
		}
		if !up.changed && !forceBump {
			continue
		}
		if err := w.BumpPlaceContentVersion(up.place.Id); err != nil {
			slog.Error("互链重算后推进分站内容版本失败", "place_id", up.place.Id, "error", err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		up.place.ContentVersion++
	}
	return firstErr
}

// placeSiblingsDebounceDelay 是同一城市互链重算的去抖窗口（R-701 / 方案 §6）。
//
// 变量而非常量：测试可临时调小；生产保持 5 秒合并窗口（K11 防缓存雪崩）。
var placeSiblingsDebounceDelay = 5 * time.Second

// placeSiblingsJob 是一次待执行的同市互链重算任务。
type placeSiblingsJob struct {
	w           *Website
	bizId       uint
	cityPlaceId uint
	forceBump   bool
	skipBumpId  uint
}

var (
	placeSiblingsMu      sync.Mutex
	placeSiblingsPending = map[string]*placeSiblingsJob{}
	placeSiblingsTimers  = map[string]*time.Timer{}
)

func placeSiblingsJobKey(siteId, bizId, cityPlaceId uint) string {
	return strconv.FormatUint(uint64(siteId), 10) + ":" +
		strconv.FormatUint(uint64(bizId), 10) + ":" +
		strconv.FormatUint(uint64(cityPlaceId), 10)
}

// schedulePlaceSiblingsRecalc 异步去抖地安排一次同市互链重算（R-701）。
//
// 同一城市 5 秒内的多次增删改合并成一次；所有待处理任务共用一张表，
// 失败记 ERROR 日志（R-314 的可观测线索要求）。
func (w *Website) schedulePlaceSiblingsRecalc(bizId uint, cityPlaceId uint, forceBump bool, skipBumpId uint) {
	if w == nil || w.PluginPlace == nil || !w.PluginPlace.Open {
		return
	}
	key := placeSiblingsJobKey(w.Id, bizId, cityPlaceId)
	placeSiblingsMu.Lock()
	job, ok := placeSiblingsPending[key]
	if !ok {
		job = &placeSiblingsJob{w: w}
		placeSiblingsPending[key] = job
	}
	job.w = w
	job.bizId = bizId
	job.cityPlaceId = cityPlaceId
	if forceBump {
		job.forceBump = true
	}
	if skipBumpId != 0 {
		job.skipBumpId = skipBumpId
	}
	if old, exists := placeSiblingsTimers[key]; exists {
		old.Stop()
	}
	placeSiblingsTimers[key] = time.AfterFunc(placeSiblingsDebounceDelay, func() {
		runPlaceSiblingsJob(key)
	})
	placeSiblingsMu.Unlock()
}

// runPlaceSiblingsJob 取出并执行去抖到期的互链重算任务。
func runPlaceSiblingsJob(key string) {
	placeSiblingsMu.Lock()
	job, ok := placeSiblingsPending[key]
	if !ok {
		placeSiblingsMu.Unlock()
		return
	}
	pending := *job
	delete(placeSiblingsPending, key)
	delete(placeSiblingsTimers, key)
	placeSiblingsMu.Unlock()
	if pending.w == nil {
		return
	}
	if err := pending.w.recalcPlaceSiblingsCity(pending.bizId, pending.cityPlaceId, pending.forceBump, pending.skipBumpId); err != nil {
		slog.Error("异步重算分站互链失败", "site_id", pending.w.Id,
			"biz_id", pending.bizId, "city_place_id", pending.cityPlaceId, "error", err)
	}
}

// recalcPlaceSiblingsForBatch 批量建站/批量删除尾部按城市统一重算互链名单（R-314/R-701）。
//
// 同一城市只重算一次：批量建几百个站时逐个重算是几百次整组扫描。
func (w *Website) recalcPlaceSiblingsForBatch(places []*model.Place) {
	if w == nil || w.DB == nil || len(places) == 0 {
		return
	}
	type cityKey struct {
		bizId       uint
		cityPlaceId uint
	}
	seen := make(map[cityKey]bool, len(places))
	keys := make([]cityKey, 0, len(places))
	for _, place := range places {
		if place == nil || isManualPlace(place) {
			continue
		}
		key := cityKey{bizId: place.BizId, cityPlaceId: place.ParentId}
		if seen[key] {
			continue
		}
		seen[key] = true
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].bizId != keys[j].bizId {
			return keys[i].bizId < keys[j].bizId
		}
		return keys[i].cityPlaceId < keys[j].cityPlaceId
	})
	for _, key := range keys {
		if err := w.recalcPlaceSiblingsCity(key.bizId, key.cityPlaceId, false, 0); err != nil {
			slog.Error("批量操作后重算分站互链失败", "site_id", w.Id,
				"biz_id", key.bizId, "city_place_id", key.cityPlaceId, "error", err)
		}
	}
}
