package manageController

import (
	"encoding/json"
	"fmt"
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
// 参数说明：
//   - 查询参数 "parent_id": 按父级城市站 ID 筛选，0 表示不限。
//   - 查询参数 "show_type": 0=tree，1=Node节点，2=列表
//   - 查询参数 "title": 按城市站名称模糊搜索。
//   - 查询参数 "biz_id": 按业务线筛选（走 idx_place_biz_id）。
//   - 查询参数 "region_id": 按区域筛选（走 idx_place_region_id）。
//   - 查询参数 "level": 按层级筛选，0=手工站、1=市级、2=区县级，缺省不限。
//   - 查询参数 "status": 分站启用状态 0=停用、1=启用，缺省不限。
//   - 查询参数 "published": 1=已发布、0=未发布，缺省不限。
func PluginPlaceList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	showType := ctx.URLParamIntDefault("show_type", 0)
	parentId := uint(ctx.URLParamIntDefault("parent_id", 0))
	title := ctx.URLParam("title")
	bizId := uint(ctx.URLParamIntDefault("biz_id", 0))
	regionId := uint(ctx.URLParamIntDefault("region_id", 0))
	level, hasLevel := parseOptionalIntParam(ctx.URLParam("level"))
	status, hasStatus := parseOptionalIntParam(ctx.URLParam("status"))
	published, hasPublished := parseOptionalIntParam(ctx.URLParam("published"))

	hasFilter := title != "" || bizId > 0 || regionId > 0 || hasLevel || hasStatus || hasPublished
	var places []*model.Place
	var err error
	var ops func(tx *gorm.DB) *gorm.DB
	ops = func(tx *gorm.DB) *gorm.DB {
		tx = tx.Order("sort asc")
		if title != "" {
			tx = tx.Where("`title` like ?", "%"+title+"%")
		}
		if bizId > 0 {
			tx = tx.Where("`biz_id` = ?", bizId)
		}
		if regionId > 0 {
			tx = tx.Where("`region_id` = ?", regionId)
		}
		if hasLevel && level >= 0 {
			tx = tx.Where("`level` = ?", level)
		}
		if hasStatus && status >= 0 {
			tx = tx.Where("`status` = ?", status)
		}
		if hasPublished && published >= 0 {
			if published == 1 {
				tx = tx.Where("`published_at` > 0")
			} else {
				tx = tx.Where("`published_at` = 0")
			}
		}
		return tx
	}
	// 搜索/筛选模式下，不构建tree
	if hasFilter {
		showType = config.CategoryShowTypeList
	}
	places, err = currentSite.GetPlaces(ops, parentId, showType)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	// 列表展示用：补业务线与区域名称/路径（仅响应字段，不落库）。
	bizNames := make(map[uint]string)
	for _, biz := range currentSite.GetGeoBusinesses(-1) {
		if biz != nil {
			bizNames[biz.Id] = biz.Name
		}
	}
	for i := range places {
		places[i].Link = currentSite.GetUrl("place", places[i], 0)
		if places[i].BizId > 0 {
			places[i].BizName = bizNames[places[i].BizId]
		}
		if places[i].RegionId > 0 {
			if region := currentSite.GetRegionById(places[i].RegionId); region != nil {
				places[i].RegionName = region.Name
				path := currentSite.GetRegionPath(region.Id)
				names := make([]string, 0, len(path))
				for _, node := range path {
					names = append(names, node.Name)
				}
				places[i].RegionPath = strings.Join(names, " / ")
			}
		}
		// 计算template
		if places[i].Template == "" {
			places[i].Template = ctx.Tr("(Default)") + "place/detail.html"
			// 跟随上级
			if places[i].ParentId > 0 {
				placeTemplate := currentSite.GetPlaceTemplate(places[i])
				if placeTemplate != "" {
					places[i].Template = ctx.Tr("(Inherited)") + placeTemplate
				}
			}
		}
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": places,
	})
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
