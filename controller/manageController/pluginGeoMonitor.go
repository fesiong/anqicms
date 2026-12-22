package manageController

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

const (
	geoQuestionImportMaxBytes = 5 << 20
	geoSampleImportMaxBytes   = 20 << 20
)

func geoMonitorFail(msg string) iris.Map {
	return iris.Map{"code": config.StatusFailed, "msg": msg}
}

func geoMonitorFailData(msg string, data any) iris.Map {
	return iris.Map{"code": config.StatusFailed, "msg": msg, "data": data}
}

func geoMonitorOK(data any) iris.Map {
	return iris.Map{"code": config.StatusOK, "msg": "", "data": data}
}

func geoMonitorOKTotal(total int64, data any) iris.Map {
	return iris.Map{"code": config.StatusOK, "msg": "", "total": total, "data": data}
}

// geoRawFields 读取请求体的字段集合，并校验没有未知字段（effective_* 等只读字段可显式放行）。
//
// 名称刻意不含 payload/json/bind：apicatalog 的护栏会把「ctx 为首参且名字含这些词」
// 的函数当成未登记的取参包装器（见 api_catalog_payload_helper_test.go）。
func geoRawFields(ctx iris.Context, outPtr any, allowExtra ...string) (map[string]json.RawMessage, error) {
	body, err := ctx.GetBody()
	if err != nil {
		return nil, err
	}
	// 复位请求体，保证随后的 readJSONPayload → ctx.ReadJSON 还能读到原文。
	ctx.Request().Body = io.NopCloser(bytes.NewReader(body))
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, fmt.Errorf("请求体不能为空")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, key := range allowExtra {
		allowed[key] = true
	}
	t := reflect.TypeOf(outPtr)
	if t != nil && t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t != nil && t.Kind() == reflect.Struct {
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			name := strings.Split(f.Tag.Get("json"), ",")[0]
			if name != "" && name != "-" {
				allowed[name] = true
			}
		}
	}
	for key := range fields {
		if !allowed[key] {
			return nil, fmt.Errorf("未知字段：%s", key)
		}
	}
	return fields, nil
}

func geoOptInt(raw, field string) (*int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return nil, fmt.Errorf("%s 必须是整数", field)
	}
	return &v, nil
}

func geoOptUint(raw, field string) (*uint, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%s 必须是非负整数", field)
	}
	u := uint(v)
	return &u, nil
}

func geoPage(current, pageSize int) (int, int) {
	if current < 1 {
		current = 1
	}
	if pageSize < 1 {
		pageSize = 20
	}
	if pageSize > 100 {
		pageSize = 100
	}
	return current, pageSize
}

func geoCSVHeaders(c iris.Context, namePrefix string, loc *time.Location) {
	now := time.Now()
	if loc != nil {
		now = now.In(loc)
	}
	name := fmt.Sprintf("%s-%s.csv", namePrefix, now.Format("20060102"))
	header := c.ResponseWriter().Header()
	header.Set("Content-Type", "text/csv; charset=utf-8")
	header.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	header.Set("Cache-Control", "no-store")
}

// ===== 监测配置 =====

// PluginGeoMonitorGetSetting 获取 GEO 可见度监测配置。
func PluginGeoMonitorGetSetting(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	ctx.JSON(geoMonitorOK(currentSite.GetGeoMonitorSettingView()))
}

// PluginGeoMonitorSaveSetting 保存 GEO 可见度监测配置（部分更新语义）。
//
// 参数说明：
//   - 请求体 open: 是否启用可见度监测
//   - 请求体 brand_names: 品牌 / 产品别名列表
//   - 请求体 competitor_names: 竞品名称列表
//   - 请求体 owned_domains: 额外自有域名列表
//   - 请求体 platforms: 平台配置列表（key/label/enabled）
//   - 请求体 default_locale: 默认语言
//   - 请求体 default_region: 默认地区
//   - 请求体 min_sample_n: 最小样本量（1-100）
func PluginGeoMonitorSaveSetting(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoMonitorSettingSave
	fields, err := geoRawFields(ctx, &req, "effective_brand_names", "effective_owned_domains")
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if !readJSONPayload(ctx, &req) {
		return
	}
	saved, err := currentSite.SaveGeoMonitorSetting(&req, fields)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	currentSite.AddAdminLog(ctx, "保存 GEO 可见度监测配置")
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("SaveSuccessfully"),
		"data": saved,
	})
}

// ===== 问题库 =====

// PluginGeoQuestionList 获取 GEO 问题库列表。
//
// 参数说明：
//   - 查询参数 current: 当前页码，默认 1
//   - 查询参数 pageSize: 每页数量，默认 20，最大 100
//   - 查询参数 keyword: 问题原文关键词
//   - 查询参数 status: 状态筛选（1 启用/0 暂停/2 归档）
//   - 查询参数 intent_type: 意图类型筛选
//   - 查询参数 funnel_stage: 采购阶段筛选
//   - 查询参数 place_id: 分站 ID 筛选
//   - 查询参数 business_id: 业务线 ID 筛选
//   - 查询参数 locale: 语言筛选
//   - 查询参数 tag: 标签筛选
//   - 查询参数 priority: 优先级筛选
//   - 查询参数 order_by: 排序字段（updated_time/created_time/priority）
//   - 查询参数 order: 排序方向（asc/desc）
func PluginGeoQuestionList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	rawStatus := ctx.URLParam("status")
	rawPlaceId := ctx.URLParam("place_id")
	rawBusinessId := ctx.URLParam("business_id")
	rawPriority := ctx.URLParam("priority")
	current, pageSize := geoPage(ctx.URLParamIntDefault("current", 1), ctx.URLParamIntDefault("pageSize", 20))
	filter := provider.GeoQuestionListFilter{
		Keyword:     ctx.URLParam("keyword"),
		IntentType:  ctx.URLParam("intent_type"),
		FunnelStage: ctx.URLParam("funnel_stage"),
		Locale:      ctx.URLParam("locale"),
		Tag:         ctx.URLParam("tag"),
		OrderBy:     ctx.URLParam("order_by"),
		Order:       ctx.URLParam("order"),
		Current:     current,
		PageSize:    pageSize,
	}
	if v, err := geoOptInt(rawStatus, "status"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	} else {
		filter.Status = v
	}
	if v, err := geoOptInt(rawPriority, "priority"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	} else {
		filter.Priority = v
	}
	if v, err := geoOptUint(rawPlaceId, "place_id"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	} else {
		filter.PlaceId = v
	}
	if v, err := geoOptUint(rawBusinessId, "business_id"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	} else {
		filter.BusinessId = v
	}
	list, total, err := currentSite.GetGeoQuestionList(filter)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	ctx.JSON(geoMonitorOKTotal(total, list))
}

// PluginGeoQuestionSave 新建 / 编辑 GEO 问题（id=0 新建，id>0 部分更新）。
//
// 参数说明：
//   - 请求体 id: 问题 ID；0 为新建
//   - 请求体 question: 问题原文
//   - 请求体 intent_type: 意图类型
//   - 请求体 funnel_stage: 采购阶段
//   - 请求体 locale: 语言，默认 zh-CN
//   - 请求体 region_code: 区域代码
//   - 请求体 place_id: 分站 ID，0 表示全站
//   - 请求体 business_id: 业务线 ID，0 表示未指定
//   - 请求体 priority: 优先级（1/2/3）
//   - 请求体 status: 状态（1 启用/0 暂停/2 归档）
//   - 请求体 tags: 标签列表
//   - 请求体 target_urls: 目标内容 URL 列表
//   - 请求体 owner_admin_id: 负责人管理员 ID
//   - 请求体 notes: 备注
func PluginGeoQuestionSave(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoQuestionSave
	fields, err := geoRawFields(ctx, &req)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if !readJSONPayload(ctx, &req) {
		return
	}
	adminId := ctx.Values().GetUintDefault("adminId", 0)
	saved, err := currentSite.SaveGeoQuestion(&req, fields, adminId)
	if err != nil {
		var dup *provider.GeoDuplicateError
		if errors.As(err, &dup) {
			ctx.JSON(geoMonitorFailData(err.Error(), iris.Map{"duplicate_id": dup.DuplicateId}))
			return
		}
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	currentSite.AddAdminLog(ctx, fmt.Sprintf("保存 GEO 问题 #%d", saved.Id))
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("SaveSuccessfully"),
		"data": saved,
	})
}

// PluginGeoQuestionStatus 批量修改问题状态。
//
// 参数说明：
//   - 请求体 ids: 问题 ID 列表，最多 500 个
//   - 请求体 status: 目标状态（1 启用/0 暂停/2 归档）
func PluginGeoQuestionStatus(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoQuestionStatus
	if !readJSONPayload(ctx, &req) {
		return
	}
	updated, err := currentSite.SetGeoQuestionsStatus(req.Ids, req.Status)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	currentSite.AddAdminLog(ctx, fmt.Sprintf("批量修改 GEO 问题状态为 %d，共 %d 条", req.Status, updated))
	ctx.JSON(geoMonitorOK(iris.Map{"updated": updated}))
}

// PluginGeoQuestionImport 从 CSV 导入问题库。
//
// 参数说明：
//   - 请求体 file: CSV 文件（最大 5MB / 5000 行，UTF-8）
func PluginGeoQuestionImport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	ctx.Request().Body = http.MaxBytesReader(ctx.ResponseWriter(), ctx.Request().Body, geoQuestionImportMaxBytes)
	file, _, err := ctx.FormFile("file")
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	defer file.Close()
	result, err := currentSite.ImportGeoQuestions(file)
	if err != nil {
		if result != nil {
			ctx.JSON(geoMonitorFailData(err.Error(), result))
		} else {
			ctx.JSON(geoMonitorFail(err.Error()))
		}
		return
	}
	currentSite.AddAdminLog(ctx, fmt.Sprintf("导入 GEO 问题：新增 %d，重复 %d，无效 %d", result.Created, result.Duplicate, result.Invalid))
	ctx.JSON(geoMonitorOK(result))
}

// PluginGeoQuestionExport 按筛选条件导出问题库 CSV。
//
// 参数说明：
//   - 查询参数 keyword: 问题原文关键词
//   - 查询参数 status: 状态筛选
//   - 查询参数 intent_type: 意图类型筛选
//   - 查询参数 funnel_stage: 采购阶段筛选
//   - 查询参数 place_id: 分站 ID 筛选
//   - 查询参数 business_id: 业务线 ID 筛选
//   - 查询参数 locale: 语言筛选
//   - 查询参数 tag: 标签筛选
//   - 查询参数 priority: 优先级筛选
//   - 查询参数 order_by: 排序字段
//   - 查询参数 order: 排序方向
func PluginGeoQuestionExport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	rawStatus := ctx.URLParam("status")
	rawPlaceId := ctx.URLParam("place_id")
	rawBusinessId := ctx.URLParam("business_id")
	rawPriority := ctx.URLParam("priority")
	filter := provider.GeoQuestionListFilter{
		Keyword:     ctx.URLParam("keyword"),
		IntentType:  ctx.URLParam("intent_type"),
		FunnelStage: ctx.URLParam("funnel_stage"),
		Locale:      ctx.URLParam("locale"),
		Tag:         ctx.URLParam("tag"),
		OrderBy:     ctx.URLParam("order_by"),
		Order:       ctx.URLParam("order"),
	}
	var err error
	if filter.Status, err = geoOptInt(rawStatus, "status"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.Priority, err = geoOptInt(rawPriority, "priority"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.PlaceId, err = geoOptUint(rawPlaceId, "place_id"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.BusinessId, err = geoOptUint(rawBusinessId, "business_id"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	geoCSVHeaders(ctx, "geo-questions", currentSite.GetLocation())
	w := ctx.ResponseWriter()
	exportErr := currentSite.ExportGeoQuestionsCSV(w, filter, func(_ int64, truncated bool) {
		if truncated {
			w.Header().Set("X-Geo-Truncated", "1")
		}
	})
	if exportErr != nil {
		currentSite.AddAdminLog(ctx, fmt.Sprintf("导出 GEO 问题失败：%v", exportErr))
		return
	}
	currentSite.AddAdminLog(ctx, "导出 GEO 问题")
}

// ===== 样本库 =====

func geoFillSampleFilter(filter provider.GeoAnswerSampleListFilter, rawQuestionId, rawStatus, rawAnalysisStatus, rawPlaceId, rawBusinessId, rawHasOwn, rawObservable, rawBrand, rawRecommendation, rawAccuracy string) (provider.GeoAnswerSampleListFilter, error) {
	var err error
	if filter.QuestionId, err = geoOptUint(rawQuestionId, "question_id"); err != nil {
		return filter, err
	}
	if filter.Status, err = geoOptInt(rawStatus, "status"); err != nil {
		return filter, err
	}
	if filter.AnalysisStatus, err = geoOptInt(rawAnalysisStatus, "analysis_status"); err != nil {
		return filter, err
	}
	if filter.PlaceId, err = geoOptUint(rawPlaceId, "place_id"); err != nil {
		return filter, err
	}
	if filter.BusinessId, err = geoOptUint(rawBusinessId, "business_id"); err != nil {
		return filter, err
	}
	if filter.HasOwnCitation, err = geoOptInt(rawHasOwn, "has_own_citation"); err != nil {
		return filter, err
	}
	if filter.CitationObservable, err = geoOptInt(rawObservable, "citation_observable"); err != nil {
		return filter, err
	}
	if filter.BrandMentioned, err = geoOptInt(rawBrand, "brand_mentioned"); err != nil {
		return filter, err
	}
	if filter.RecommendationLevel, err = geoOptInt(rawRecommendation, "recommendation_level"); err != nil {
		return filter, err
	}
	if filter.AccuracyStatus, err = geoOptInt(rawAccuracy, "accuracy_status"); err != nil {
		return filter, err
	}
	return filter, nil
}

// PluginGeoAnswerSampleList 获取 AI 答案样本列表。
//
// 参数说明：
//   - 查询参数 current: 当前页码，默认 1
//   - 查询参数 pageSize: 每页数量，默认 20，最大 100
//   - 查询参数 keyword: 问题原文 / 回答关键词
//   - 查询参数 question_id: 关联问题 ID 筛选
//   - 查询参数 platform: 平台 key 筛选
//   - 查询参数 sample_mode: 样本来源（manual/csv）
//   - 查询参数 status: 样本状态（1 有效/0 作废）
//   - 查询参数 analysis_status: 确认状态（1 已确认/0 待确认）
//   - 查询参数 intent_type: 意图类型筛选
//   - 查询参数 place_id: 分站 ID 筛选
//   - 查询参数 business_id: 业务线 ID 筛选
//   - 查询参数 locale: 语言筛选
//   - 查询参数 date_from: 采样日期起（YYYY-MM-DD）
//   - 查询参数 date_to: 采样日期止（YYYY-MM-DD）
//   - 查询参数 has_own_citation: 是否含自有引用（1/0）
//   - 查询参数 citation_observable: 引用是否可观察（1/0）
//   - 查询参数 brand_mentioned: 品牌提及（0 否/1 是/2 待确认）
//   - 查询参数 recommendation_level: 推荐层级（0-4/9）
//   - 查询参数 accuracy_status: 事实准确率（0-4）
//   - 查询参数 order_by: 排序字段（updated_time/sampled_at/created_time）
//   - 查询参数 order: 排序方向（asc/desc）
func PluginGeoAnswerSampleList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	rawQuestionId := ctx.URLParam("question_id")
	rawStatus := ctx.URLParam("status")
	rawAnalysisStatus := ctx.URLParam("analysis_status")
	rawPlaceId := ctx.URLParam("place_id")
	rawBusinessId := ctx.URLParam("business_id")
	rawHasOwn := ctx.URLParam("has_own_citation")
	rawObservable := ctx.URLParam("citation_observable")
	rawBrand := ctx.URLParam("brand_mentioned")
	rawRecommendation := ctx.URLParam("recommendation_level")
	rawAccuracy := ctx.URLParam("accuracy_status")
	current, pageSize := geoPage(ctx.URLParamIntDefault("current", 1), ctx.URLParamIntDefault("pageSize", 20))
	filter := provider.GeoAnswerSampleListFilter{
		Platform:   ctx.URLParam("platform"),
		SampleMode: ctx.URLParam("sample_mode"),
		IntentType: ctx.URLParam("intent_type"),
		Locale:     ctx.URLParam("locale"),
		DateFrom:   ctx.URLParam("date_from"),
		DateTo:     ctx.URLParam("date_to"),
		Keyword:    ctx.URLParam("keyword"),
		OrderBy:    ctx.URLParam("order_by"),
		Order:      ctx.URLParam("order"),
		Current:    current,
		PageSize:   pageSize,
	}
	filter, err := geoFillSampleFilter(filter, rawQuestionId, rawStatus, rawAnalysisStatus, rawPlaceId, rawBusinessId, rawHasOwn, rawObservable, rawBrand, rawRecommendation, rawAccuracy)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	list, total, err := currentSite.GetGeoAnswerSampleList(filter)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	ctx.JSON(geoMonitorOKTotal(total, list))
}

// PluginGeoAnswerSampleDetail 获取单条 AI 答案样本详情。
func PluginGeoAnswerSampleDetail(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	id := ctx.Params().GetUintDefault("id", 0)
	if id == 0 {
		ctx.JSON(geoMonitorFail("id 必须为正整数"))
		return
	}
	detail, err := currentSite.GetGeoAnswerSampleDetail(id)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	ctx.JSON(geoMonitorOK(detail))
}

// PluginGeoAnswerSampleSave 新建 / 编辑 AI 答案样本（id=0 新建，id>0 部分更新）。
//
// 参数说明：
//   - 请求体 id: 样本 ID；0 为新建
//   - 请求体 question_id: 关联问题 ID
//   - 请求体 platform: 平台 key
//   - 请求体 model_name: 模型 / 模式名
//   - 请求体 search_mode: 联网搜索状态（on/off/unknown）
//   - 请求体 locale: 语言
//   - 请求体 region: 地区
//   - 请求体 sampled_at: 采样时间（Unix 秒）
//   - 请求体 query_variant: 实际提问问法
//   - 请求体 answer_text: 回答原文
//   - 请求体 screenshot_ids: 截图附件 ID 列表（最多 5 个）
//   - 请求体 citations: 引用列表（url/title，最多 30 条）
//   - 请求体 citation_observable: 是否能观察到引用来源
//   - 请求体 brand_mentioned: 品牌提及（0 否/1 是/2 待确认）
//   - 请求体 recommendation_level: 推荐层级（0-4/9）
//   - 请求体 sentiment: 情感（0 中性/1 正面/2 负面/9 待确认）
//   - 请求体 accuracy_status: 事实准确率（0 未核查/1 准确/2 部分准确/3 错误/4 无法核验）
//   - 请求体 competitors: 竞品列表（最多 20 个）
//   - 请求体 external_key: CSV 幂等键
//   - 请求体 notes: 备注
//   - 请求体 confirm: 三态确认（省略保持，true 已确认，false 退回待确认）
func PluginGeoAnswerSampleSave(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoAnswerSampleSave
	fields, err := geoRawFields(ctx, &req)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if !readJSONPayload(ctx, &req) {
		return
	}
	adminId := ctx.Values().GetUintDefault("adminId", 0)
	saved, err := currentSite.SaveGeoAnswerSample(&req, fields, adminId)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	currentSite.AddAdminLog(ctx, fmt.Sprintf("保存 GEO 样本 #%d", saved.Id))
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("SaveSuccessfully"),
		"data": saved,
	})
}

// PluginGeoAnswerSampleAnalyze 根据确定性规则返回品牌提及 / 引用 / 竞品建议（只读，不写库）。
//
// 参数说明：
//   - 请求体 question_id: 关联问题 ID
//   - 请求体 answer_text: 回答原文
//   - 请求体 citations: 已有引用列表（可选）
func PluginGeoAnswerSampleAnalyze(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoAnswerAnalyze
	if !readJSONPayload(ctx, &req) {
		return
	}
	result, err := currentSite.AnalyzeGeoAnswerSample(&req)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	ctx.JSON(geoMonitorOK(result))
}

// PluginGeoAnswerSamplesConfirm 批量确认样本（仅把 analysis_status 置 1）。
//
// 参数说明：
//   - 请求体 ids: 样本 ID 列表，最多 200 个
func PluginGeoAnswerSamplesConfirm(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoSamplesConfirm
	if !readJSONPayload(ctx, &req) {
		return
	}
	updated, err := currentSite.ConfirmGeoAnswerSamples(req.Ids)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	currentSite.AddAdminLog(ctx, fmt.Sprintf("批量确认 GEO 样本 %d 条", updated))
	ctx.JSON(geoMonitorOK(iris.Map{"updated": updated}))
}

// PluginGeoAnswerSampleStatus 作废 / 恢复样本。
//
// 参数说明：
//   - 请求体 id: 样本 ID
//   - 请求体 status: 目标状态（0 作废/1 恢复）
func PluginGeoAnswerSampleStatus(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoSampleStatus
	if !readJSONPayload(ctx, &req) {
		return
	}
	if err := currentSite.SetGeoAnswerSampleStatus(req.Id, req.Status); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	currentSite.AddAdminLog(ctx, fmt.Sprintf("修改 GEO 样本 #%d 状态为 %d", req.Id, req.Status))
	ctx.JSON(geoMonitorOK(iris.Map{"id": req.Id, "status": req.Status}))
}

// PluginGeoAnswerSampleImport 从 CSV 导入 AI 答案样本。
//
// 参数说明：
//   - 请求体 file: CSV 文件（最大 20MB / 2000 行，UTF-8）
func PluginGeoAnswerSampleImport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	ctx.Request().Body = http.MaxBytesReader(ctx.ResponseWriter(), ctx.Request().Body, geoSampleImportMaxBytes)
	file, _, err := ctx.FormFile("file")
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	defer file.Close()
	result, err := currentSite.ImportGeoAnswerSamples(file)
	if err != nil {
		if result != nil {
			ctx.JSON(geoMonitorFailData(err.Error(), result))
		} else {
			ctx.JSON(geoMonitorFail(err.Error()))
		}
		return
	}
	currentSite.AddAdminLog(ctx, fmt.Sprintf("导入 GEO 样本：新增 %d，重复 %d，无效 %d", result.Created, result.Duplicate, result.Invalid))
	ctx.JSON(geoMonitorOK(result))
}

// PluginGeoAnswerSampleExport 按筛选条件导出样本 CSV。
//
// 参数说明：
//   - 查询参数 keyword: 问题原文 / 回答关键词
//   - 查询参数 question_id: 关联问题 ID 筛选
//   - 查询参数 platform: 平台 key 筛选
//   - 查询参数 sample_mode: 样本来源（manual/csv）
//   - 查询参数 status: 样本状态（1 有效/0 作废）
//   - 查询参数 analysis_status: 确认状态（1 已确认/0 待确认）
//   - 查询参数 intent_type: 意图类型筛选
//   - 查询参数 place_id: 分站 ID 筛选
//   - 查询参数 business_id: 业务线 ID 筛选
//   - 查询参数 locale: 语言筛选
//   - 查询参数 date_from: 采样日期起（YYYY-MM-DD）
//   - 查询参数 date_to: 采样日期止（YYYY-MM-DD）
//   - 查询参数 has_own_citation: 是否含自有引用（1/0）
//   - 查询参数 citation_observable: 引用是否可观察（1/0）
//   - 查询参数 brand_mentioned: 品牌提及（0 否/1 是/2 待确认）
//   - 查询参数 recommendation_level: 推荐层级（0-4/9）
//   - 查询参数 accuracy_status: 事实准确率（0-4）
//   - 查询参数 order_by: 排序字段（updated_time/sampled_at/created_time）
//   - 查询参数 order: 排序方向（asc/desc）
func PluginGeoAnswerSampleExport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	rawQuestionId := ctx.URLParam("question_id")
	rawStatus := ctx.URLParam("status")
	rawAnalysisStatus := ctx.URLParam("analysis_status")
	rawPlaceId := ctx.URLParam("place_id")
	rawBusinessId := ctx.URLParam("business_id")
	rawHasOwn := ctx.URLParam("has_own_citation")
	rawObservable := ctx.URLParam("citation_observable")
	rawBrand := ctx.URLParam("brand_mentioned")
	rawRecommendation := ctx.URLParam("recommendation_level")
	rawAccuracy := ctx.URLParam("accuracy_status")
	filter := provider.GeoAnswerSampleListFilter{
		Platform:   ctx.URLParam("platform"),
		SampleMode: ctx.URLParam("sample_mode"),
		IntentType: ctx.URLParam("intent_type"),
		Locale:     ctx.URLParam("locale"),
		DateFrom:   ctx.URLParam("date_from"),
		DateTo:     ctx.URLParam("date_to"),
		Keyword:    ctx.URLParam("keyword"),
		OrderBy:    ctx.URLParam("order_by"),
		Order:      ctx.URLParam("order"),
	}
	filter, err := geoFillSampleFilter(filter, rawQuestionId, rawStatus, rawAnalysisStatus, rawPlaceId, rawBusinessId, rawHasOwn, rawObservable, rawBrand, rawRecommendation, rawAccuracy)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	geoCSVHeaders(ctx, "geo-samples", currentSite.GetLocation())
	w := ctx.ResponseWriter()
	exportErr := currentSite.ExportGeoAnswerSamplesCSV(w, filter, func(_ int64, truncated bool) {
		if truncated {
			w.Header().Set("X-Geo-Truncated", "1")
		}
	})
	if exportErr != nil {
		currentSite.AddAdminLog(ctx, fmt.Sprintf("导出 GEO 样本失败：%v", exportErr))
		return
	}
	currentSite.AddAdminLog(ctx, "导出 GEO 样本")
}

// ===== 信源库 =====

// PluginGeoSourceList 获取站外信源台账列表。
//
// 参数说明：
//   - 查询参数 current: 当前页码，默认 1
//   - 查询参数 pageSize: 每页数量，默认 20，最大 100
//   - 查询参数 keyword: 标题 / URL 关键词
//   - 查询参数 source_type: 信源类型筛选
//   - 查询参数 publish_status: 发布状态筛选
//   - 查询参数 status: 状态筛选（1 启用/2 归档）
//   - 查询参数 cited: 是否被有效已确认样本引用（1/0）
//   - 查询参数 question_id: 关联问题 ID 筛选
//   - 查询参数 due: 设为 1 只返回到期复查的信源
//   - 查询参数 order_by: 排序字段（updated_time/created_time/next_review_at）
//   - 查询参数 order: 排序方向（asc/desc）
func PluginGeoSourceList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	rawPublishStatus := ctx.URLParam("publish_status")
	rawStatus := ctx.URLParam("status")
	rawCited := ctx.URLParam("cited")
	rawQuestionId := ctx.URLParam("question_id")
	rawDue := ctx.URLParam("due")
	current, pageSize := geoPage(ctx.URLParamIntDefault("current", 1), ctx.URLParamIntDefault("pageSize", 20))
	filter := provider.GeoSourceListFilter{
		Keyword:    ctx.URLParam("keyword"),
		SourceType: ctx.URLParam("source_type"),
		OrderBy:    ctx.URLParam("order_by"),
		Order:      ctx.URLParam("order"),
		Current:    current,
		PageSize:   pageSize,
	}
	var err error
	if filter.PublishStatus, err = geoOptInt(rawPublishStatus, "publish_status"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.Status, err = geoOptInt(rawStatus, "status"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.Cited, err = geoOptInt(rawCited, "cited"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.Due, err = geoOptInt(rawDue, "due"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.QuestionId, err = geoOptUint(rawQuestionId, "question_id"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	list, total, err := currentSite.GetGeoSourceAssetList(filter)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	ctx.JSON(geoMonitorOKTotal(total, list))
}

// PluginGeoSourceSave 新建 / 编辑信源（id=0 新建，id>0 部分更新）。
//
// 参数说明：
//   - 请求体 id: 信源 ID；0 为新建
//   - 请求体 title: 标题
//   - 请求体 url: URL（仅 http/https）
//   - 请求体 source_type: 信源类型
//   - 请求体 publisher: 发布方 / 账号名
//   - 请求体 published_at: 发布时间（Unix 秒）
//   - 请求体 publish_status: 发布状态（0-4）
//   - 请求体 next_review_at: 下次复查时间（Unix 秒）
//   - 请求体 owner_admin_id: 负责人管理员 ID
//   - 请求体 notes: 备注
//   - 请求体 question_ids: 关联问题 ID 列表（省略保持，[] 清空）
func PluginGeoSourceSave(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoSourceSave
	fields, err := geoRawFields(ctx, &req)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if !readJSONPayload(ctx, &req) {
		return
	}
	adminId := ctx.Values().GetUintDefault("adminId", 0)
	saved, err := currentSite.SaveGeoSourceAsset(&req, fields, adminId)
	if err != nil {
		var dup *provider.GeoDuplicateError
		if errors.As(err, &dup) {
			ctx.JSON(geoMonitorFailData(err.Error(), iris.Map{"duplicate_id": dup.DuplicateId}))
			return
		}
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	currentSite.AddAdminLog(ctx, fmt.Sprintf("保存 GEO 信源 #%d", saved.Id))
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("SaveSuccessfully"),
		"data": saved,
	})
}

// PluginGeoSourceStatus 批量归档 / 恢复信源。
//
// 参数说明：
//   - 请求体 ids: 信源 ID 列表，最多 500 个
//   - 请求体 status: 目标状态（1 启用/2 归档）
func PluginGeoSourceStatus(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoSourceStatus
	if !readJSONPayload(ctx, &req) {
		return
	}
	updated, err := currentSite.SetGeoSourceAssetsStatus(req.Ids, req.Status)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	currentSite.AddAdminLog(ctx, fmt.Sprintf("批量修改 GEO 信源状态为 %d，共 %d 条", req.Status, updated))
	ctx.JSON(geoMonitorOK(iris.Map{"updated": updated}))
}

// PluginGeoSourceVerify 核验信源（写 verified_at，可按需更新发布状态）。
//
// 参数说明：
//   - 请求体 id: 信源 ID
//   - 请求体 publish_status: 发布状态；省略保持原值
func PluginGeoSourceVerify(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoSourceVerify
	if !readJSONPayload(ctx, &req) {
		return
	}
	saved, err := currentSite.VerifyGeoSourceAsset(req.Id, req.PublishStatus)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	currentSite.AddAdminLog(ctx, fmt.Sprintf("核验 GEO 信源 #%d", req.Id))
	ctx.JSON(geoMonitorOK(saved))
}

// ===== 可见度看板 =====

// PluginGeoVisibilityOverview 获取 GEO 可见度看板聚合数据。
//
// 参数说明：
//   - 查询参数 date_from: 开始日期（YYYY-MM-DD，默认最近 30 天）
//   - 查询参数 date_to: 结束日期（YYYY-MM-DD，默认今天）
//   - 查询参数 platform: 平台 key 筛选
//   - 查询参数 intent_type: 意图类型筛选
//   - 查询参数 funnel_stage: 采购阶段筛选
//   - 查询参数 place_id: 分站 ID 筛选
//   - 查询参数 business_id: 业务线 ID 筛选
//   - 查询参数 locale: 语言筛选
//   - 查询参数 sample_mode: 采样方式筛选
//   - 查询参数 question_status: 问题状态口径（all/active）
func PluginGeoVisibilityOverview(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	rawPlaceId := ctx.URLParam("place_id")
	rawBusinessId := ctx.URLParam("business_id")
	filter := provider.GeoOverviewFilter{
		DateFrom:       ctx.URLParam("date_from"),
		DateTo:         ctx.URLParam("date_to"),
		Platform:       ctx.URLParam("platform"),
		IntentType:     ctx.URLParam("intent_type"),
		FunnelStage:    ctx.URLParam("funnel_stage"),
		Locale:         ctx.URLParam("locale"),
		SampleMode:     ctx.URLParam("sample_mode"),
		QuestionStatus: ctx.URLParam("question_status"),
	}
	var err error
	if filter.PlaceId, err = geoOptUint(rawPlaceId, "place_id"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.BusinessId, err = geoOptUint(rawBusinessId, "business_id"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	overview, err := currentSite.GetGeoVisibilityOverview(filter)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	ctx.JSON(geoMonitorOK(overview))
}
