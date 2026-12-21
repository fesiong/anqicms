package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"log"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

const (
	// placeBatchSyncLimit 是同步执行的站点数上限。
	// 超过这个量就转异步任务（R-313）：同步跑几百个站会让 HTTP 请求超时，
	// 而超时之后前端根本不知道后台到底建了几个。
	placeBatchSyncLimit = 100
	// placeBatchLockKey 是站点级批量任务锁的缓存键（R-318）。
	placeBatchLockKey = "place_batch_lock"
	// placeBatchLockTTL 是批量任务锁的存活时间（秒）。
	// 长任务执行期间会定期续期。
	placeBatchLockTTL = 1800
	// placeBatchPushRate 是批量推送的限速（条/分钟，R-316）。
	placeBatchPushRate = 100
)

// placeBatchMutex 保护批量任务的"取锁"动作。
//
// 站点缓存的 Set 是无条件覆盖的，光靠"先 Get 再 Set"存在竞态：
// 两个并发请求可能同时看到"没有锁"。这把进程内互斥锁补上，
// 多实例部署时仍以缓存键为准（缓存键是跨进程的）。
var placeBatchMutex sync.Mutex

// batchPlan 是批量建站前的清单（DryRun 与实际执行共用同一份计算结果）。
type batchPlan struct {
	items    []*response.PlaceBatchItem
	skipped  uint
	warnings []string
}

// BatchGeneratePlaces 批量建站（区域 × 业务线；未选业务线时每个区域生成一个不绑定业务线的分站）。
//
// 流程与规格 R-306~R-319 一致：
//  1. 参数校验（区域必须存在且启用；业务线可选，传了则必须存在且启用，否则整批拒绝并点名）；
//  2. 选业务线时按 (region_id, biz_id) 去重；未选业务线时按 (region_id, 0) 去重，已存在的算 skipped；
//  3. 生成全局唯一的分站地址（拼音重名自动升级，冲突时沿用 -1 起后缀）；
//     未选业务线时地址直接用区域唯一拼音 token，标题直接用区域名，title 不再拼接业务线名；
//  4. DryRun 只出清单不落库；
//  5. 超过 100 站转异步任务，逐站一条事务，失败不中断整批。
func (w *Website) BatchGeneratePlaces(req *request.PlaceBatchGenerateRequest) (*response.PlaceBatchResult, error) {
	if req == nil {
		return nil, errors.New("缺少请求参数")
	}
	if len(req.Regions) == 0 {
		return nil, errors.New("请至少选择一个区域")
	}
	if err := w.checkBatchDomainMode(req.DomainMode); err != nil {
		return nil, err
	}
	regions, err := w.resolveBatchRegions(req.Regions)
	if err != nil {
		return nil, err
	}
	// 业务线可选：BizIds 为空时 resolveBatchBusinesses 返回空列表，planBatchPlaces
	// 会为每个区域生成一个 biz_id=0 的不绑定业务线分站（区域 × 1）。
	bizs, err := w.resolveBatchBusinesses(req.BizIds)
	if err != nil {
		return nil, err
	}

	plan, err := w.planBatchPlaces(regions, bizs)
	if err != nil {
		return nil, err
	}

	// 规模保护：待新建数量超过上限直接拒绝（DryRun 与执行前都生效）。
	// 已存在的 skipped 不计入新建数；不落库、不取锁、不启动异步任务。
	maxSites := config.DefaultPlaceBatchMaxSites
	if w.PluginPlace != nil && w.PluginPlace.BatchMaxSites > 0 {
		maxSites = w.PluginPlace.BatchMaxSites
	}
	if len(plan.items) > maxSites {
		return nil, fmt.Errorf("本次需新建 %d 个分站，超过单次批量建站上限 %d；请缩小区域/业务线选择范围，或开启长尾虚拟页面（virtual_long_tail）",
			len(plan.items), maxSites)
	}

	result := &response.PlaceBatchResult{
		WillCreate: len(plan.items),
		Items:      plan.items,
		Warnings:   plan.warnings,
	}
	if req.DryRun {
		result.Skipped = plan.skipped
		return result, nil
	}
	if len(plan.items) == 0 {
		result.Skipped = plan.skipped
		return result, nil
	}

	lockId, err := w.acquirePlaceBatchLock()
	if err != nil {
		return nil, err
	}
	result.TaskId = lockId

	if len(plan.items) > placeBatchSyncLimit {
		// 异步：任务落库后由后台 goroutine 跑，前端拿 task_id 轮询进度。
		if err := w.startPlaceGenTask(lockId, "generate", req, plan); err != nil {
			w.releasePlaceBatchLock()
			return nil, err
		}
		return result, nil
	}

	// 同步执行（≤100 站）
	defer w.releasePlaceBatchLock()
	w.executeBatchPlaces(plan, req, result, nil)
	return result, nil
}

// BatchDeletePlaces 批量删除分站。
//
// confirm=false 只预览（R-321）；confirm=true 才真删。
// 删除复用单条删除路径（provider.DeletePlace + 缓存清理），多语言子站同步删除。
func (w *Website) BatchDeletePlaces(req *request.PlaceBatchDeleteRequest) (*response.PlaceBatchResult, error) {
	if req == nil {
		return nil, errors.New("缺少请求参数")
	}
	if len(req.Regions) == 0 && len(req.BizIds) == 0 {
		return nil, errors.New("请至少选择一个区域或业务线")
	}
	places := w.findBatchPlaces(req.Regions, req.BizIds)
	result := &response.PlaceBatchResult{
		WillCreate: len(places),
	}
	for _, place := range places {
		result.Items = append(result.Items, &response.PlaceBatchItem{
			RegionId:   place.RegionId,
			RegionName: w.regionNameOf(place.RegionId),
			BizId:      place.BizId,
			BizName:    w.bizNameOf(place.BizId),
			UrlToken:   place.UrlToken,
			Host:       w.placeHostOf(place),
			Level:      place.Level,
			ParentHint: place.ParentId,
			PlaceId:    place.Id,
			Frozen:     place.FrozenAt > 0,
			Published:  place.PublishedAt > 0,
		})
	}
	if !req.Confirm {
		return result, nil
	}
	if len(places) == 0 {
		return result, nil
	}

	lockId, err := w.acquirePlaceBatchLock()
	if err != nil {
		return nil, err
	}
	result.TaskId = lockId
	defer w.releasePlaceBatchLock()

	// affected 收集"因为这些分站被删而需要重建 llms.txt"的兄弟站。
	affected := make([]*model.Place, 0, len(places))
	// 记录受影响的 (biz, 上级分站) 城市集合：删完后统一重算互链名单（R-701）。
	toRecalc := make([]*model.Place, 0, len(places))
	for _, place := range places {
		// 先收集受影响的兄弟站：删完之后就算不出"谁的互链名单变了"。
		// 批量删除时统一在循环外重建一次，避免每个站都重建一遍全体兄弟（O(n²)）。
		affected = append(affected, w.PlaceSiblings(place)...)
		if !isManualPlace(place) {
			toRecalc = append(toRecalc, place)
		}
		// 这里只删库与落盘文件，不重建 sitemap 分片：
		// 整批删完统一重建一次（下面），逐个重建就是几百次全量重建。
		if err := w.deletePlaceData(place); err != nil {
			result.Failed = append(result.Failed, &response.PlaceBatchFail{
				RegionId: place.RegionId,
				BizId:    place.BizId,
				Error:    err.Error(),
			})
			continue
		}
		// 多语言：同步删除子语言站上的同一个分站（R-324）
		w.deletePlaceInSubSites(place)
		result.Deleted++
	}
	w.DeleteCachePlaces()
	w.DeleteCacheIndex()
	// 互链名单重算（R-701）：删完后再算，剩余兄弟站的新名单才准确；
	// 版本推进与 HTML 缓存失效在 recalc 内部完成（R-625 ④）。
	w.recalcPlaceSiblingsForBatch(toRecalc)
	// 重建受影响的兄弟站 llms.txt：它们原来列着这些已删的分站。
	// affected 是在删除前收集的，同批被删的兄弟/上级分站也在里面，
	// 必须先剔除已不存在的分站，否则会把已删分站的 llms.txt 重新写回磁盘。
	if exists := w.existingPlaceIDSet(placeIDsOf(affected)); exists != nil {
		kept := affected[:0]
		for _, item := range affected {
			if item != nil && exists[item.Id] {
				kept = append(kept, item)
			}
		}
		affected = kept
	}
	w.RefreshPlaceLlms(affected...)
	// 分站 sitemap 分片重建（R-602）：整批删完统一重建一次。
	if err := w.RebuildPlaceSitemap(); err != nil {
		log.Printf("批量删除分站后重建分站 sitemap 分片失败：%v", err)
	}
	log.Printf("批量删除分站完成：共 %d 个，成功 %d 个，失败 %d 个",
		len(places), result.Deleted, len(result.Failed))
	return result, nil
}

// checkBatchDomainMode 校验域名模式与站点配置是否一致。
//
// 显式传入且与站点当前配置不一致时整批拒绝 —— 半程切换域名模式会让
// 一批分站建在错误的位置上，比直接拒绝难收拾得多。
func (w *Website) checkBatchDomainMode(mode string) error {
	mode = strings.TrimSpace(mode)
	if mode == "" {
		return nil
	}
	if mode != config.PlaceUrlTypeDirectory && mode != config.PlaceUrlTypeSubdomain {
		return errors.New("域名模式只能是 directory 或 subdomain")
	}
	current := w.PluginPlace.UrlType
	if current == "" {
		current = config.PlaceUrlTypeDirectory
	}
	if mode != current {
		return fmt.Errorf("域名模式与站点当前配置不一致（当前=%s，请求=%s），请先修改分站设置", current, mode)
	}
	return nil
}

// resolveBatchRegions 校验并去重区域列表。
//
// 区域必须存在、自身启用、且父链全部启用（R-307）：
// 停用的区域不静默跳过，而是整批拒绝并点名 —— 静默跳过会让用户以为
// "这批都建好了"，实际少建了一半。
func (w *Website) resolveBatchRegions(ids []uint) ([]*model.GeoRegion, error) {
	result := make([]*model.GeoRegion, 0, len(ids))
	seen := make(map[uint]bool, len(ids))
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		region := w.GetRegionById(id)
		if region == nil {
			return nil, fmt.Errorf("区域不存在（id=%d）", id)
		}
		if region.Status != 1 {
			return nil, fmt.Errorf("区域「%s」已停用，请先启用", region.Name)
		}
		for _, ancestor := range w.GetRegionPath(region.Id) {
			if ancestor.Status != 1 {
				return nil, fmt.Errorf("区域「%s」的上级「%s」已停用，请先启用", region.Name, ancestor.Name)
			}
		}
		result = append(result, region)
	}
	if len(result) == 0 {
		return nil, errors.New("请至少选择一个有效区域")
	}
	return result, nil
}

// resolveBatchBusinesses 校验并去重业务线列表（R-306：停用的业务线不参与建站）。
//
// 业务线是可选条件：ids 为空（或只含 0/重复项）时返回空列表且不报错，
// 调用方据此走「每个区域一个 biz_id=0 分站」的无业务线分支。
func (w *Website) resolveBatchBusinesses(ids []uint) ([]*model.GeoBusiness, error) {
	result := make([]*model.GeoBusiness, 0, len(ids))
	seen := make(map[uint]bool, len(ids))
	for _, id := range ids {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		biz := w.GetGeoBusinessById(id)
		if biz == nil {
			return nil, fmt.Errorf("业务线不存在（id=%d）", id)
		}
		if biz.Status != 1 {
			return nil, fmt.Errorf("业务线「%s」已停用，请先启用", biz.Name)
		}
		result = append(result, biz)
	}
	return result, nil
}

// planBatchPlaces 计算建站清单（不写库）。
//
// 地址生成规则（R-309）：
//   - 选了业务线：基础式 {区域拼音}-{业务码}；
//   - 未选业务线：基础式直接是区域唯一拼音 token（biz_id=0、biz_name=""、标题=区域名）；
//   - 区域拼音用「全局唯一的最短后缀」，跨市同名区县自动升级为带父级拼音的形式；
//   - 与既有分站重名时沿用 VerifyPlaceUrlToken 的 -1 起后缀；
//   - 命中保留字则整批拒绝并点名（R-310）。
func (w *Website) planBatchPlaces(regions []*model.GeoRegion, bizs []*model.GeoBusiness) (*batchPlan, error) {
	plan := &batchPlan{}
	existing := w.existingBatchPairs()
	usedTokens := make(map[string]bool)
	// 本批覆盖的区域：上级分站可能就在这一批里新建（先市后区县），
	// 这种情况下不该提示"找不到上级分站"。
	inBatch := make(map[uint]bool, len(regions))
	for _, region := range regions {
		inBatch[region.Id] = true
	}
	// 未选业务线：用 nil 元素遍历一次，语义是「每个区域生成 1 个 biz_id=0 的分站」。
	plannedBizs := bizs
	if len(plannedBizs) == 0 {
		plannedBizs = []*model.GeoBusiness{nil}
	}
	for _, region := range regions {
		for _, biz := range plannedBizs {
			bizId := uint(0)
			bizName := ""
			if biz != nil {
				bizId = biz.Id
				bizName = biz.Name
			}
			key := batchPairKey(region.Id, bizId)
			if _, ok := existing[key]; ok {
				plan.skipped++
				continue
			}
			base := w.batchUrlToken(region, biz)
			if err := CheckPlaceUrlToken(base); err != nil {
				if biz != nil {
					return nil, fmt.Errorf("区域「%s」与业务线「%s」生成的地址 %q 不可用：%w",
						region.Name, biz.Name, base, err)
				}
				return nil, fmt.Errorf("区域「%s」生成的地址 %q 不可用：%w",
					region.Name, base, err)
			}
			// 同一批内部也可能撞车（两个组合算出同一个地址）。
			token := base
			for i := 1; usedTokens[token]; i++ {
				token = base + "-" + strconv.Itoa(i)
			}
			usedTokens[token] = true

			level := w.placeLevelOfRegion(region.Id)
			parentId := w.findParentPlaceId(bizId, region.Id)
			if level == 2 && parentId == 0 && !w.parentRegionInBatch(region.Id, inBatch) {
				if biz != nil {
					plan.warnings = append(plan.warnings, fmt.Sprintf(
						"区域「%s」没有找到同业务线的市级分站，将作为独立站建立", region.Name))
				} else {
					plan.warnings = append(plan.warnings, fmt.Sprintf(
						"区域「%s」没有找到同级的市级无业务线分站，将作为独立站建立", region.Name))
				}
			}
			plan.items = append(plan.items, &response.PlaceBatchItem{
				RegionId:   region.Id,
				RegionName: region.Name,
				BizId:      bizId,
				BizName:    bizName,
				UrlToken:   token,
				Host:       w.batchHostOf(token),
				Level:      level,
				ParentHint: parentId,
			})
		}
	}
	// 先建市级再建区县级：区县级分站要挂到市级分站下（R-311）。
	sortBatchItems(plan.items)
	return plan, nil
}

// parentRegionInBatch 判断该区县的同级上级区域是否也在本批清单里。
//
// 市级分站在同一批里先建好，区县级随后就能挂上去 —— 这时不该提示
// "找不到上级分站"，否则每次预览都会冒出一条假警告。
func (w *Website) parentRegionInBatch(regionId uint, inBatch map[uint]bool) bool {
	path := w.GetRegionPath(regionId)
	if len(path) < 2 {
		return false
	}
	return inBatch[path[len(path)-2].Id]
}

// batchUrlToken 生成一个分站地址。
//
// 有业务线：{区域唯一拼音 token}-{业务码}；biz 为 nil（未选业务线）时直接使用
// 区域唯一拼音 token。与既有分站重名时统一走 VerifyPlaceUrlToken 的 -1 起后缀。
func (w *Website) batchUrlToken(region *model.GeoRegion, biz *model.GeoBusiness) string {
	regionToken := w.UniqueRegionToken(region)
	if regionToken == "" {
		regionToken = strings.ToLower(region.Pinyin)
	}
	token := regionToken
	if biz != nil {
		bizCode := strings.ToLower(biz.PinyinCode)
		if bizCode == "" {
			bizCode = "site"
		}
		token = regionToken + "-" + bizCode
	}
	return w.VerifyPlaceUrlToken(token, 0)
}

// existingBatchPairs 取出已存在的批次分站 (region_id, biz_id) 组合。
//
// 幂等键是 (region_id, biz_id)（R-308）：已存在（任意状态）都算 skipped。
// 未选业务线的批次分站 biz_id=0，也纳入幂等；手工分站（region_id=0 且非批次层级）
// 必须排除，避免被误判成某个区域的已有分站。
func (w *Website) existingBatchPairs() map[string]uint {
	result := make(map[string]uint)
	if w.DB == nil {
		return result
	}
	var places []model.Place
	if err := w.DB.Model(&model.Place{}).
		Where(dialect.Q(w.DB, "`region_id` > 0 AND (`biz_id` > 0 OR `level` > 0)")).
		Find(&places).Error; err != nil {
		return result
	}
	for _, p := range places {
		result[batchPairKey(p.RegionId, p.BizId)] = p.Id
	}
	return result
}

// batchPairKey 是 (区域, 业务线) 的幂等键。
func batchPairKey(regionId uint, bizId uint) string {
	return strconv.FormatUint(uint64(regionId), 10) + ":" + strconv.FormatUint(uint64(bizId), 10)
}

// sortBatchItems 排序：先市级（level 小）再建区县级，同级按区域 id 升序。
//
// 顺序必须确定 —— 区县级分站要挂到市级分站下，顺序错了父子关系就断了。
func sortBatchItems(items []*response.PlaceBatchItem) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Level != items[j].Level {
			return items[i].Level < items[j].Level
		}
		return items[i].RegionId < items[j].RegionId
	})
}

// batchHostOf 算出分站的主机名（子域名模式才有意义）。
func (w *Website) batchHostOf(token string) string {
	baseHost := w.baseHost()
	if w.PluginPlace.UrlType != config.PlaceUrlTypeSubdomain || baseHost == "" {
		return baseHost
	}
	return token + "." + baseHost
}

// placeHostOf 算已存在分站的主机名。
func (w *Website) placeHostOf(place *model.Place) string {
	if place == nil {
		return w.baseHost()
	}
	return w.batchHostOf(place.UrlToken)
}

// baseHost 取站点的主域名。
func (w *Website) baseHost() string {
	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	if frontUrl == "" {
		return ""
	}
	parsed, err := url.Parse(frontUrl)
	if err != nil {
		return ""
	}
	return parsed.Host
}

// regionNameOf 取区域名（取不到就回空串，不报错）。
func (w *Website) regionNameOf(regionId uint) string {
	if regionId == 0 {
		return ""
	}
	if region := w.GetRegionById(regionId); region != nil {
		return region.Name
	}
	return ""
}

// bizNameOf 取业务线名。
func (w *Website) bizNameOf(bizId uint) string {
	if bizId == 0 {
		return ""
	}
	if biz := w.GetGeoBusinessById(bizId); biz != nil {
		return biz.Name
	}
	return ""
}

// findBatchPlaces 找出符合（区域集合 × 业务线集合）的分站。
//
// 只给一组时按那一组过滤；两组都为空返回 nil（调用方已拦）。
func (w *Website) findBatchPlaces(regionIds []uint, bizIds []uint) []*model.Place {
	if w.DB == nil || (len(regionIds) == 0 && len(bizIds) == 0) {
		return nil
	}
	var places []*model.Place
	q := w.DB.Model(&model.Place{})
	switch {
	case len(regionIds) > 0 && len(bizIds) > 0:
		q = q.Where(dialect.Q(q, "`region_id` IN ? AND `biz_id` IN ?"), regionIds, bizIds)
	case len(regionIds) > 0:
		q = q.Where(dialect.Q(q, "`region_id` IN ?"), regionIds)
	default:
		q = q.Where(dialect.Q(q, "`biz_id` IN ?"), bizIds)
	}
	if err := q.Order(dialect.Q(q, "`id` asc")).Find(&places).Error; err != nil {
		return nil
	}
	return places
}

// deletePlaceInSubSites 同步删除多语言子站上的同一个分站（R-324）。
func (w *Website) deletePlaceInSubSites(place *model.Place) {
	if place == nil || !w.MultiLanguage.Open {
		return
	}
	for _, sub := range w.MultiLanguage.SubSites {
		if sub.Id == w.Id || sub.Id == 0 {
			continue
		}
		subSite := GetWebsite(sub.Id)
		if subSite == nil || !subSite.Initialed {
			continue
		}
		subPlace, err := subSite.GetPlaceById(place.Id)
		if err != nil {
			continue
		}
		_ = subSite.DeletePlace(subPlace)
	}
}

// placeIDsOf 提取分站 id 列表（忽略 nil，供批量存在性过滤使用）。
func placeIDsOf(places []*model.Place) []uint {
	ids := make([]uint, 0, len(places))
	for _, place := range places {
		if place != nil && place.Id > 0 {
			ids = append(ids, place.Id)
		}
	}
	return ids
}

// acquirePlaceBatchLock 取站点级批量任务锁（R-318）。
//
// 第二个并发请求直接拒绝并回已有任务号，不排队 —— 排队会让用户以为
// "再等等就好"，实际上两个批次叠在一起会把分站建乱。
func (w *Website) acquirePlaceBatchLock() (string, error) {
	placeBatchMutex.Lock()
	defer placeBatchMutex.Unlock()
	if w.Cache != nil {
		var current string
		if err := w.Cache.Get(placeBatchLockKey, &current); err == nil && current != "" {
			return "", fmt.Errorf("已有批量任务在执行中（task_id=%s），请等它结束再试", current)
		}
	}
	lockId := newPlaceBatchTaskId()
	if w.Cache != nil {
		if err := w.Cache.Set(placeBatchLockKey, lockId, placeBatchLockTTL); err != nil {
			return "", err
		}
	}
	return lockId, nil
}

// releasePlaceBatchLock 释放批量任务锁。
func (w *Website) releasePlaceBatchLock() {
	if w.Cache == nil {
		return
	}
	w.Cache.Delete(placeBatchLockKey)
}

// refreshPlaceBatchLock 给长任务续期锁。
func (w *Website) refreshPlaceBatchLock(lockId string) {
	if w.Cache == nil {
		return
	}
	_ = w.Cache.Set(placeBatchLockKey, lockId, placeBatchLockTTL)
}

// newPlaceBatchTaskId 生成任务号。
func newPlaceBatchTaskId() string {
	return fmt.Sprintf("pg%d", time.Now().UnixNano())
}

// batchItemLabel 返回任务进度 current 文案：有业务线为「区域·业务线」，
// 未选业务线（BizName 为空）只显示区域名，避免出现「思明区·」这种尾随分隔符。
func batchItemLabel(item *response.PlaceBatchItem) string {
	if item == nil {
		return ""
	}
	if strings.TrimSpace(item.BizName) == "" {
		return item.RegionName
	}
	return item.RegionName + "·" + item.BizName
}

// executeBatchPlaces 执行建站（同步与异步共用）。
//
// 每站一条事务（R-319）：SavePlace 落库是单条语句，失败只影响这一站，
// 不影响其它站（R-315：失败进 failed 组继续）。
func (w *Website) executeBatchPlaces(plan *batchPlan, req *request.PlaceBatchGenerateRequest,
	result *response.PlaceBatchResult, task *model.PlaceGenTask) {
	result.Skipped = plan.skipped
	publish := req != nil && req.Publish
	theme := ""
	if req != nil {
		theme = strings.TrimSpace(req.Theme)
	}
	var links []string
	created := make([]*model.Place, 0, len(plan.items))
	for i, item := range plan.items {
		if task != nil {
			task.Current = batchItemLabel(item)
		}
		place, err := w.createBatchPlace(item, theme, publish)
		if err != nil {
			result.Failed = append(result.Failed, &response.PlaceBatchFail{
				RegionId: item.RegionId,
				BizId:    item.BizId,
				Error:    err.Error(),
			})
		} else {
			item.PlaceId = place.Id
			// 实际落库的上级分站才是准的（预览时市级分站还没建，parent_hint 是 0）
			item.ParentHint = place.ParentId
			item.Published = place.PublishedAt > 0
			// R-317：开启多语言时，为每个子语言站点按同一 (region_id, biz_id) 各建一条。
			w.createBatchPlaceInSubSites(place, item, theme, publish)
			result.Created++
			links = append(links, place.Link)
			created = append(created, place)
		}
		if task != nil {
			task.Done = i + 1
			task.Created = int(result.Created)
			task.Failed = len(result.Failed)
			task.Skipped = int(result.Skipped)
			w.updatePlaceGenTask(task)
			if i%20 == 0 {
				w.refreshPlaceBatchLock(task.TaskId)
			}
		}
	}
	w.DeleteCachePlaces()
	w.DeleteCacheIndex()
	// R-701：批量建站尾部统一重算同市互链名单（整批建完才算得准）。
	// 放在 llms.txt 之前：互链名单落库后再生成 Customer Area Sites 段。
	w.recalcPlaceSiblingsForBatch(created)
	// 分站 llms.txt（R-501）：批量任务尾部是它的另一个触发点。
	// 放在建站之后、推送之前：先让文件落地，再把链接推给搜索引擎，
	// 免得爬虫拿到的是还没有 llms.txt 的站。
	//
	// 互链名单要在全部站建完之后才算得准（区县站的兄弟是同批建的其它区县），
	// 所以这里统一在尾部生成，不在建站循环里逐个生成。
	w.buildPlaceLlmsBatch(created)
	// 分站 sitemap 分片重建（R-601/R-602）：整批建完统一重建一次。
	// 单条保存时的重建已被 SuppressSitemap 抑制（逐个重建就是几百次全量重建）。
	if err := w.RebuildPlaceSitemap(); err != nil {
		log.Printf("批量建站后重建分站 sitemap 分片失败：%v", err)
	}
	// 只推送已发布的分站：草稿态的站还没对外，推给搜索引擎是噪声（R-316）。
	if publish && len(links) > 0 {
		w.pushBatchPlaces(links)
	}
	log.Printf("批量建站完成：新建 %d 个，跳过 %d 个，失败 %d 个",
		result.Created, result.Skipped, len(result.Failed))
}

// createBatchPlace 建一个分站。
//
// 走 SavePlace（与后台手工保存同一条路径），字段全部显式给出：
// 未传的字段保持零值（新建记录本来就是空的）。
func (w *Website) createBatchPlace(item *response.PlaceBatchItem, theme string, publish bool) (*model.Place, error) {
	req := w.batchPlaceRequest(item, theme, publish)
	place, err := w.SavePlace(req)
	if err != nil {
		return nil, err
	}
	place.Link = w.GetUrl("place", place, 0)
	return place, nil
}

// batchPlaceRequest 构造批量建站单个分站的保存请求（主站与子语言站点共用）。
//
// 新建分站时从区域继承坐标与时区（叶子优先、沿父链向上取最近的非空值）；
// 只在新建时写入，已有分站不会被批量流程覆盖手工坐标。
func (w *Website) batchPlaceRequest(item *response.PlaceBatchItem, theme string, publish bool) *request.PlaceRequest {
	title := item.RegionName + item.BizName
	status := uint(config.ContentStatusDraft)
	if publish {
		status = config.ContentStatusOK
	}
	regionId := item.RegionId
	bizId := item.BizId
	level := item.Level
	parentId := item.ParentHint
	token := item.UrlToken
	req := &request.PlaceRequest{
		Title:    &title,
		UrlToken: &token,
		BizId:    &bizId,
		RegionId: &regionId,
		Level:    &level,
		ParentId: &parentId,
		Status:   &status,
		// 批量建站由批量流程统一限速推送，这里抑制单条自动推送。
		SuppressPush: true,
		// 分站 sitemap 分片由批量流程统一重建一次（R-601/R-602）。
		SuppressSitemap: true,
		// 互链重算由批量流程在全部建完之后按城市统一重算一次（R-701）。
		SuppressSiblings: true,
	}
	if theme != "" {
		req.Theme = &theme
	}
	if publish {
		now := time.Now().Unix()
		req.PublishedAt = &now
	}
	if w != nil {
		lat, lng, tz := w.RegionCoordinates(item.RegionId)
		if lat != 0 && lng != 0 {
			req.Latitude = &lat
			req.Longitude = &lng
		}
		if tz != "" {
			req.Timezone = &tz
		}
	}
	return req
}

// createBatchPlaceInSubSites 为多语言子站同步建立同一 (region_id, biz_id) 的分站（R-317）。
//
// 与删除侧 deletePlaceInSubSites 对称：主站建成功后，在各已初始化的子语言站点
// 以同一个主键（沿用 PlaceDetailForm 多语言同步的 id 对齐约定）与同一个 url_token 建一条。
// 失败只记日志不中断主流程（与批量建站 R-315 单站失败不影响其它站的口径一致）。
func (w *Website) createBatchPlaceInSubSites(place *model.Place, item *response.PlaceBatchItem, theme string, publish bool) {
	if place == nil || w.MultiLanguage == nil || !w.MultiLanguage.Open {
		return
	}
	for _, sub := range w.MultiLanguage.SubSites {
		if sub.Id == w.Id || sub.Id == 0 {
			continue
		}
		subSite := GetWebsite(sub.Id)
		if subSite == nil || !subSite.Initialed || subSite.DB == nil {
			continue
		}
		// 坐标与时区从主站区域库带出（子语言站点的区划数据未初始化也不丢坐标）。
		subReq := w.batchPlaceRequest(item, theme, publish)
		subReq.Id = place.Id
		if _, err := subSite.SavePlace(subReq); err != nil {
			log.Printf("批量建站：子语言站点 %d 同步建立分站失败（place_id=%d）：%v", sub.Id, place.Id, err)
		}
	}
}

// pushBatchPlaces 限速推送新建的分站链接（R-316：100 条/分钟）。
//
// 推送放在后台跑：几百个站要推好几分钟，不能让建站请求一直等着。
func (w *Website) pushBatchPlaces(links []string) {
	if len(links) == 0 {
		return
	}
	go func() {
		const perMinute = placeBatchPushRate
		for start := 0; start < len(links); start += perMinute {
			end := start + perMinute
			if end > len(links) {
				end = len(links)
			}
			if err := w.PushArchives(links[start:end]); err != nil {
				log.Printf("批量推送分站链接失败（第 %d-%d 条）：%v", start+1, end, err)
			}
			if end < len(links) {
				time.Sleep(time.Minute)
			}
		}
	}()
}

// ensurePlaceGenTaskTable 幂等补建批量任务表。
//
// 与区域库同理：AutoMigrateDB 只在版本变化时跑，
// 老站升级后第一次启动必须把表补上，否则批量任务一写就报"表不存在"。
func (w *Website) ensurePlaceGenTaskTable() error {
	if w.DB == nil {
		return nil
	}
	if w.DB.Migrator().HasTable(&model.PlaceGenTask{}) {
		return nil
	}
	if err := w.DB.Set("gorm:table_options", "DEFAULT CHARSET=utf8mb4").AutoMigrate(&model.PlaceGenTask{}); err != nil {
		log.Println("创建批量建站任务表失败：", err)
		return err
	}
	return nil
}

// startPlaceGenTask 把批次交给后台任务执行，并落库进度。
func (w *Website) startPlaceGenTask(taskId string, action string,
	req *request.PlaceBatchGenerateRequest, plan *batchPlan) error {
	if err := w.ensurePlaceGenTaskTable(); err != nil {
		return err
	}
	params, _ := json.Marshal(req)
	task := &model.PlaceGenTask{
		TaskId:  taskId,
		SiteId:  w.Id,
		Action:  action,
		Status:  "pending",
		Total:   len(plan.items),
		Skipped: int(plan.skipped),
		Params:  string(params),
	}
	if err := w.DB.Create(task).Error; err != nil {
		return err
	}
	go w.runPlaceGenTask(task, plan, req)
	return nil
}

// runPlaceGenTask 后台执行批量建站任务。
//
// 进度每站写一次库：前端轮询状态端点就能看到"跑到第几个了"。
func (w *Website) runPlaceGenTask(task *model.PlaceGenTask, plan *batchPlan,
	req *request.PlaceBatchGenerateRequest) {
	defer w.releasePlaceBatchLock()
	task.Status = "running"
	w.updatePlaceGenTask(task)

	result := &response.PlaceBatchResult{
		TaskId:     task.TaskId,
		WillCreate: len(plan.items),
		Items:      plan.items,
		Warnings:   plan.warnings,
	}
	w.executeBatchPlaces(plan, req, result, task)

	resultBytes, _ := json.Marshal(result)
	task.Result = string(resultBytes)
	task.Current = ""
	task.Status = "done"
	w.updatePlaceGenTask(task)
	log.Printf("批量建站任务完成：task_id=%s，新建 %d 个，跳过 %d 个，失败 %d 个",
		task.TaskId, result.Created, result.Skipped, len(result.Failed))
}

// updatePlaceGenTask 写回任务进度。
func (w *Website) updatePlaceGenTask(task *model.PlaceGenTask) {
	if w.DB == nil || task == nil {
		return
	}
	if err := w.DB.Model(&model.PlaceGenTask{}).Where(dialect.Q(w.DB, "`id` = ?"), task.Id).Updates(map[string]any{
		"status":  task.Status,
		"total":   task.Total,
		"done":    task.Done,
		"created": task.Created,
		"skipped": task.Skipped,
		"failed":  task.Failed,
		"current": task.Current,
		"result":  task.Result,
		"error":   task.Error,
	}).Error; err != nil {
		log.Printf("更新批量任务进度失败：%v", err)
	}
}

// GetPlaceGenTask 按任务号取任务（进度端点用）。
func (w *Website) GetPlaceGenTask(taskId string) *model.PlaceGenTask {
	if taskId == "" || w.DB == nil {
		return nil
	}
	var task model.PlaceGenTask
	if err := w.DB.Where(dialect.Q(w.DB, "`task_id` = ?"), taskId).First(&task).Error; err != nil {
		return nil
	}
	return &task
}

// PlaceGenTaskProgress 是任务进度（进度端点返回）。
type PlaceGenTaskProgress struct {
	TaskId  string `json:"task_id"`
	Status  string `json:"status"`
	Total   int    `json:"total"`
	Done    int    `json:"done"`
	Created int    `json:"created"`
	Skipped int    `json:"skipped"`
	Failed  int    `json:"failed"`
	Current string `json:"current"`
	Error   string `json:"error"`
}

// GetPlaceGenTaskProgress 取任务进度。
func (w *Website) GetPlaceGenTaskProgress(taskId string) *PlaceGenTaskProgress {
	task := w.GetPlaceGenTask(taskId)
	if task == nil {
		return nil
	}
	return &PlaceGenTaskProgress{
		TaskId:  task.TaskId,
		Status:  task.Status,
		Total:   task.Total,
		Done:    task.Done,
		Created: task.Created,
		Skipped: task.Skipped,
		Failed:  task.Failed,
		Current: task.Current,
		Error:   task.Error,
	}
}
