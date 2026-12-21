package manageController

import (
	"encoding/json"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"log/slog"
	"strconv"
	"strings"

	"github.com/kataras/iris/v12"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// PluginGetPlaceSetting 查询城市站功能的配置。
func PluginGetPlaceSetting(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	setting := currentSite.PluginPlace

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": setting,
	})
}

// PluginSavePlaceSetting 保存城市站功能的配置。
func PluginSavePlaceSetting(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req config.PluginPlaceConfig
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 部分更新：以现值为基底，仅覆盖请求体中显式出现的字段，未传字段保持原配置。
	body, err := ctx.GetBody()
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	oldSubsiteLLMs := false
	oldSubsiteJsonLd := true
	oldAreaSitesPage := false
	if currentSite.PluginPlace != nil {
		oldSubsiteLLMs = currentSite.PluginPlace.SubsiteLLMs
		oldSubsiteJsonLd = currentSite.PluginPlace.SubsiteJsonLd
		oldAreaSitesPage = currentSite.PluginPlace.AreaSitesPage
		req = *currentSite.PluginPlace
	} else {
		if _, ok := payload["subsite_json_ld"]; !ok {
			// 与 LoadPlaceSetting 的默认值保持一致：存量/未初始化配置默认开启。
			req.SubsiteJsonLd = true
		}
		if _, ok := payload["publish_banned_words"]; !ok {
			// 与 LoadPlaceSetting 的默认值保持一致：未传时使用 R-820 默认禁用词表。
			req.PublishBannedWords = config.DefaultPlacePublishBannedWords()
		}
	}
	if err := library.MergeJSONPayload(payload, &req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	w2 := provider.GetWebsite(currentSite.Id)
	w2.PluginPlace = &req
	err = currentSite.SaveSettingValue(provider.PlaceSettingKey, w2.PluginPlace)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 关闭即清理（R-432/R-507）：开关关了却留着已落盘的 llms.txt，
	// 等于对外还挂着一份没人维护的索引文件。
	// 清理失败不阻断保存（配置已经存下去了），但必须留日志。
	if oldSubsiteLLMs && !req.SubsiteLLMs {
		if err := currentSite.RemoveAllPlaceLlms(); err != nil {
			slog.Error("关闭分站 llms.txt 开关后清理旧文件失败", "site_id", currentSite.Id, "error", err)
		}
	}
	// 关闭（或重新开启）SubsiteJsonLd 都要清掉已缓存的分站页面（R-432）：
	// 缓存页里嵌着开关切换前渲染出的 JSON-LD，不清会继续对外输出旧 schema。
	if oldSubsiteJsonLd != req.SubsiteJsonLd {
		currentSite.RemoveHtmlCache()
	}
	// 关闭（或重新开启）枢纽页互链开关同样要清理已缓存页面（R-432）：
	// /cities 与分站页缓存里嵌着开关切换前渲染出的互链区块。
	if oldAreaSitesPage != req.AreaSitesPage {
		currentSite.RemoveHtmlCache()
	}

	currentSite.AddAdminLog(ctx, currentSite.Tr("UpdatePlaceConfiguration"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ConfigurationUpdated"),
	})
}

// PluginPlaceList 查询城市站（分站）列表，支持按父级ID、名称、业务线、区域、层级与发布状态筛选。
//
// 分页契约：仅当请求**显式传了 `page` 或 `page_size`** 时进入分页模式（按 Query().Has 判断存在性，
// 不用默认值判断）；分页模式强制列表模式，执行 COUNT + LIMIT/OFFSET，排序固定 `sort asc, id desc`。
// 未传 page/page_size 时保持旧行为（tree/node/list 按 show_type 与筛选条件返回，不截断）。
//
// 参数说明：
//   - 查询参数 "id": 精确查询指定分站 ID（供表单回显已选分站）；0/未传不限。
//   - 查询参数 "parent_id": 父级城市站 ID；列表/分页模式下 > 0 按 `parent_id = ?` 过滤，0/未传不限。
//   - 查询参数 "show_type": 0=tree，1=Node节点，2=列表（分页模式强制为列表）
//   - 查询参数 "title": 按城市站名称搜索；places 表超过 500 万行时只匹配开头，否则前后模糊匹配（口径同 archive 列表）。
//   - 查询参数 "biz_id": 按业务线筛选（走 idx_place_biz_sort）。
//   - 查询参数 "region_id": 按区域筛选（走 idx_place_region_sort）。
//   - 查询参数 "level": 按层级筛选，0=手工站、1=市级、2=区县级，缺省不限。
//   - 查询参数 "status": 分站启用状态 0=停用、1=启用，缺省不限。
//   - 查询参数 "published": 1=已发布、0=未发布，缺省不限。
//   - 查询参数 "page": 页码，默认 1；小于 1 按 1 处理。仅显式传入时进入分页模式。
//   - 查询参数 "page_size": 每页条数，默认 20，下限 1、上限 100（超限截断到 100）。仅显式传入时进入分页模式。
//   - 查询参数 "exact": 是否精确统计分站数量，默认为 false（口径同 archive 列表：非精确时先用 EXPLAIN 估算，估算值小于 10 万自动改为精确计数并返回 exact=true）。
func PluginPlaceList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	showType := ctx.URLParamIntDefault("show_type", 0)
	id := uint(ctx.URLParamIntDefault("id", 0))
	parentId := uint(ctx.URLParamIntDefault("parent_id", 0))
	title := ctx.URLParam("title")
	bizId := uint(ctx.URLParamIntDefault("biz_id", 0))
	regionId := uint(ctx.URLParamIntDefault("region_id", 0))
	level, hasLevel := parseOptionalIntParam(ctx.URLParam("level"))
	status, hasStatus := parseOptionalIntParam(ctx.URLParam("status"))
	published, hasPublished := parseOptionalIntParam(ctx.URLParam("published"))
	exact := ctx.URLParamBoolDefault("exact", false)

	// 分页模式判定：必须看 query 里是否存在该键，URLParamIntDefault 在缺失时返回默认值，
	// 不能用来区分「没传」和「传了 1」。
	query := ctx.Request().URL.Query()
	paged := query.Has("page") || query.Has("page_size")
	page := ctx.URLParamIntDefault("page", 1)
	pageSize := ctx.URLParamIntDefault("page_size", 20)

	hasFilter := id > 0 || title != "" || bizId > 0 || regionId > 0 || hasLevel || hasStatus || hasPublished
	// 非分页且有筛选时退化为列表模式（旧行为）；分页模式强制列表模式。
	if !paged && hasFilter {
		showType = config.CategoryShowTypeList
	}
	listMode := paged || showType == config.CategoryShowTypeList

	// 本请求内复用 places 表行数估算：title 大表前缀阈值与分页 total 估算共用一次 EXPLAIN，
	// 避免重复全表计数。
	var placeRowsEstimate int64
	placeRowsEstimated := false
	getPlaceRowsEstimate := func(string) int64 {
		if !placeRowsEstimated {
			placeRowsEstimate = currentSite.GetExplainCount("SELECT id FROM places")
			placeRowsEstimated = true
		}
		return placeRowsEstimate
	}

	var places []*model.Place
	var total int64
	exactOut := exact
	var ops func(tx *gorm.DB) *gorm.DB
	ops = func(tx *gorm.DB) *gorm.DB {
		if id > 0 {
			tx = tx.Where(dialect.Q(tx, "`id` = ?"), id)
		}
		if title != "" {
			// 口径同 archive 列表：places 表数据量超过 500 万行时只匹配开头，否则模糊搜索。
			// 分页 / 非分页 / 筛选模式共用同一个 ops 闭包，title 条件始终一致。
			// 行数估算走本请求内复用的 getPlaceRowsEstimate（底层仍是 currentSite.GetExplainCount）。
			like := resolvePlaceTitleLikePattern(title, getPlaceRowsEstimate)
			tx = tx.Where(dialect.Like(tx, "`title` like ?"), like)
		}
		if bizId > 0 {
			tx = tx.Where(dialect.Q(tx, "`biz_id` = ?"), bizId)
		}
		if regionId > 0 {
			tx = tx.Where(dialect.Q(tx, "`region_id` = ?"), regionId)
		}
		// parent_id 只在列表/分页模式下下沉 SQL 过滤；tree/node 模式语义不变（由树构建器处理）。
		if parentId > 0 && listMode {
			tx = tx.Where(dialect.Q(tx, "`parent_id` = ?"), parentId)
		}
		if hasLevel && level >= 0 {
			tx = tx.Where(dialect.Q(tx, "`level` = ?"), level)
		}
		if hasStatus && status >= 0 {
			tx = tx.Where(dialect.Q(tx, "`status` = ?"), status)
		}
		if hasPublished && published >= 0 {
			if published == 1 {
				tx = tx.Where(dialect.Q(tx, "`published_at` > 0"))
			} else {
				tx = tx.Where(dialect.Q(tx, "`published_at` = 0"))
			}
		}
		return tx
	}

	if paged {
		// 分页模式强制列表模式（忽略 show_type/tree），COUNT/EXPLAIN 估算 + LIMIT/OFFSET。
		// total 口径同 archive 列表：exact=false 时估算，估算值 < 10 万自动转为精确计数。
		var err error
		places, total, exactOut, err = currentSite.ListPlacesPageWithCount(ops, page, pageSize, exact,
			func() int64 { return getPlaceRowsEstimate("") })
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
	} else {
		var err error
		places, err = currentSite.GetPlaces(ops, parentId, showType)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
	}

	// 列表展示用：批量补业务线与区域名称/路径、模板继承标签（仅响应字段，不落库）。
	currentSite.FillPlaceDisplayMeta(places, ctx.Tr("(Default)"), ctx.Tr("(Inherited)"))
	for i := range places {
		places[i].Link = currentSite.GetUrl("place", places[i], 0)
	}

	if paged {
		ctx.JSON(iris.Map{
			"code":      config.StatusOK,
			"msg":       "",
			"data":      places,
			"total":     total,
			"exact":     exactOut,
			"page":      page,
			"page_size": pageSize,
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": places,
	})
}

// placeTitlePrefixThreshold 是分站列表 title 搜索改为前缀匹配的行数阈值（与 archive 列表一致）。
const placeTitlePrefixThreshold int64 = 5000000

// placeTitleLikePattern 根据 places 表行数估算值决定 title 搜索的 LIKE 模式：
// 超过 500 万行时只匹配开头（可使用索引/避免全表 LIKE 扫描），否则保持前后模糊匹配。
// 判定边界与 controller/manageController/archive.go 一致：`> 5000000`。
func placeTitleLikePattern(title string, estimatedRows int64) string {
	if estimatedRows > placeTitlePrefixThreshold {
		return title + "%"
	}
	return "%" + title + "%"
}

// resolvePlaceTitleLikePattern 通过注入的计数函数获取 places 行数估算并生成 LIKE 模式。
// countFn 独立注入便于单测（不依赖超大表）；生产调用传入 currentSite.GetExplainCount，
// 估算 SQL 与 archive 列表同款固定为 "SELECT id FROM places"（无外部参数）。
func resolvePlaceTitleLikePattern(title string, countFn func(sql string) int64) string {
	if title == "" || countFn == nil {
		return "%" + title + "%"
	}
	return placeTitleLikePattern(title, countFn("SELECT id FROM places"))
}

// parseOptionalIntParam 解析可缺省的整数查询参数，返回 (值, 是否传了合法整数)。
// 用于区分「没传」与「显式传 0」（例如 level=0 表示手工站）。
func parseOptionalIntParam(raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, false
	}
	return n, true
}

// PlaceDetail 查询单个城市站的详情及其自定义字段。
//
// 参数说明：
//   - 查询参数 "id": 城市站 ID，必填。
func PlaceDetail(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	id := uint(ctx.URLParamIntDefault("id", 0))

	place, err := currentSite.GetPlaceById(id)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	place.Content = currentSite.ReplaceContentUrl(place.Content, true)
	// extra replace
	if place.Extra != nil {
		placeFields := currentSite.PluginPlace.Fields
		if len(placeFields) > 0 {
			for _, field := range placeFields {
				if (field.Type == config.CustomFieldTypeImage || field.Type == config.CustomFieldTypeFile || field.Type == config.CustomFieldTypeEditor) &&
					place.Extra[field.FieldName] != nil {
					place.Extra[field.FieldName] = currentSite.ReplaceContentUrl(place.Extra[field.FieldName].(string), true)
				}
				if field.Type == config.CustomFieldTypeImages && place.Extra[field.FieldName] != nil {
					if val, ok := place.Extra[field.FieldName].([]interface{}); ok {
						for j, v2 := range val {
							v2s, _ := v2.(string)
							val[j] = currentSite.ReplaceContentUrl(v2s, true)
						}
						place.Extra[field.FieldName] = val
					}
				} else if field.Type == config.CustomFieldTypeTexts && place.Extra[field.FieldName] != nil {
					place.Extra[field.FieldName] = currentSite.FormatCustomFieldTexts(place.Extra[field.FieldName], true)
				} else if field.Type == config.CustomFieldTypeTimeline && place.Extra[field.FieldName] != nil {
					var val config.TimelineField
					_ = json.Unmarshal([]byte(fmt.Sprint(place.Extra[field.FieldName])), &val)
					place.Extra[field.FieldName] = val
				}
			}
		}
	}

	// 列表/详情展示用：补业务线与区域名称/路径（仅响应字段，不落库）。
	if place.BizId > 0 {
		if biz := currentSite.GetGeoBusinessById(place.BizId); biz != nil {
			place.BizName = biz.Name
		}
	}
	if place.RegionId > 0 {
		if region := currentSite.GetRegionById(place.RegionId); region != nil {
			place.RegionName = region.Name
			path := currentSite.GetRegionPath(region.Id)
			names := make([]string, 0, len(path))
			for _, node := range path {
				names = append(names, node.Name)
			}
			place.RegionPath = strings.Join(names, " / ")
		}
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": place,
	})
}

// PlaceDetailForm 新建或更新城市站。
func PlaceDetailForm(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.PlaceRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	// 传了 id 说明是修改，记录不存在时必须报错，不能顺手新建一条带该 id 的记录。
	if req.Id > 0 {
		if _, err := currentSite.GetPlaceById(req.Id); err != nil {
			ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
			return
		}
	}

	// 后台表单是全量提交（req.UpdateAll），AI/MCP 默认走 PATCH（partial）。
	if !req.Partial {
		req.UpdateAll = true
	}

	place, err := currentSite.SavePlace(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 插入记录
				if req.Id == 0 {
					req.Id = place.Id
					subPlace, err := subSite.SavePlace(&req)
					if err == nil {
						// 同步成功，进行翻译
						if currentSite.MultiLanguage.AutoTranslate {
							transReq := &provider.AnqiTranslateTextRequest{
								Text: []string{
									subPlace.Title,       // 0
									subPlace.Description, // 1
									subPlace.Keywords,    // 2
									subPlace.Content,     // 3
								},
								Language:   currentSite.System.Language,
								ToLanguage: subSite.System.Language,
							}
							res, err := currentSite.AnqiTranslateString(transReq)
							if err == nil {
								// 只处理成功的结果
								subSite.DB.Model(subPlace).UpdateColumns(map[string]interface{}{
									"title":       res.Text[0],
									"description": res.Text[1],
									"keywords":    res.Text[2],
									"content":     res.Text[3],
								})
							}
						}
					}
				} else {
					// 修改的话，就排除 title, content，description，keywords 字段
					tmpPlace, err := subSite.GetPlaceById(req.Id)
					if err == nil {
						// 这些字段是各语言站点自己维护的，同步时用子站的现值覆盖，
						// 避免主站内容把子站译文冲掉。指针化后要显式包一层。
						req.Title = library.Ptr(tmpPlace.Title)
						req.Content = library.Ptr(tmpPlace.Content)
						req.Description = library.Ptr(tmpPlace.Description)
						req.Keywords = library.Ptr(tmpPlace.Keywords)
					}
					_, _ = subSite.SavePlace(&req)
				}
			}
		}
	}

	// 更新缓存（ctx 同步脱钩，避免 goroutine 使用已被回池的请求 ctx）
	renderCtx := currentSite.NewCacheTaskContext(ctx)
	go func() {
		currentSite.BuildModuleCache(renderCtx)
		currentSite.BuildSinglePlaceCache(renderCtx, place)
		// 分站 llms.txt（R-501）：单条保存是它的两个触发点之一。
		// 放这里而不是请求主流程里：生成要查实体、业务线、绑定文档与互链名单，
		// 不能让保存接口等它。
		currentSite.BuildPlaceLlmsAsync(place)
		// 上传到静态服务器
		_ = currentSite.SyncHtmlCacheToStorage("", "")
	}()

	currentSite.AddAdminLog(ctx, ctx.Tr("SaveDocumentCategoryLog", place.Id, place.Title))

	// R-940：冻结分站修改 TDK/正文时 SavePlace 返回确认级警告（不阻断），
	// 这里把警告并入 msg（MCP 出口会把它补进 StructuredContent 的 msg，
	// 且 code=0 保证 isError=false）。
	msg := ctx.Tr("SaveSuccessfully")
	if len(place.Warnings) > 0 {
		msg += "；" + strings.Join(place.Warnings, "；")
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  msg,
		"data": place,
	})
}

// PlaceDelete 删除指定城市站。
func PlaceDelete(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.PlaceDeleteRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	// 删除必须指定城市 id，缺省时不能回"已删除"。
	if !requirePositive(ctx, req.Id, "id") {
		return
	}
	place, err := currentSite.GetPlaceById(req.Id)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	// R-323：冻结分站（FrozenAt>0）删除必须显式 confirm=true，并在响应里回显冻结数量；
	// 未确认时不得删除任何数据，让前端/调用方拿到数量后再确认一次。
	frozenCount := 0
	if place.FrozenAt > 0 {
		frozenCount = 1
	}
	if frozenCount > 0 && !req.Confirm {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  fmt.Sprintf("分站已冻结，删除需要确认（冻结分站 %d 个）", frozenCount),
			"data": iris.Map{
				"frozen_count":    frozenCount,
				"require_confirm": true,
			},
		})
		return
	}

	// 先收集受影响的兄弟站：删完之后就算不出"谁的互链名单变了"。
	affected := currentSite.PlaceSiblings(place)

	err = currentSite.DeletePlace(place)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 同步删除
				_ = subSite.DeletePlace(place)
			}
		}
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("DeletePlaceLog", place.Id, place.Title))

	currentSite.DeleteCachePlaces()
	currentSite.DeleteCacheIndex()
	// 兄弟站的 llms.txt 里还列着这个已删的分站，要一并重建（死链不能留在对外文件里）。
	currentSite.RefreshPlaceLlms(affected...)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("PlaceDeleted"),
		"data": iris.Map{
			"id":           place.Id,
			"frozen_count": frozenCount,
		},
	})
}
