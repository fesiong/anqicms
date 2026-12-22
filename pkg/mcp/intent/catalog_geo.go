package intent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// catalog_geo.go —— GEO 可见度监测（问题库 / AI 答案样本 / 信源台账）的语义化入口。
//
// 与其它补齐域意图同构：Caps 只有 api_invoke，Compose 按 action 分派到后台端点。
// 覆盖规格 5.8 节列出的 11 个动作：
//   - overview / monitor_setting_get / monitor_setting_save
//   - question_list / question_save
//   - sample_list / sample_save / sample_analyze / sample_confirm
//   - source_list / source_save
//
// 说明口径（写进 Desc，供模型面自我约束）：本工具只做只读查询与人工录入管理，
// 不提供自动抓取、模型训练，也不承诺任何排名结果。

// geoRoutes 是 action → "METHOD PATH" 的路由声明，与后台端点一一对应。
// 路径写简写（/system/api 前缀由 normalizeEndpointPath 统一补全）。
var geoRoutes = map[string]string{
	"overview":             "GET /plugin/geo/overview",
	"monitor_setting_get":  "GET /plugin/geo/monitor/setting",
	"monitor_setting_save": "POST /plugin/geo/monitor/setting",
	"question_list":        "GET /plugin/geo/questions",
	"question_save":        "POST /plugin/geo/question/save",
	"sample_list":          "GET /plugin/geo/samples",
	"sample_save":          "POST /plugin/geo/sample/save",
	"sample_analyze":       "POST /plugin/geo/sample/analyze",
	"sample_confirm":       "POST /plugin/geo/samples/confirm",
	"source_list":          "GET /plugin/geo/sources",
	"source_save":          "POST /plugin/geo/source/save",
}

// geoRequired 是「新建类」动作的必填参数（requireArgs 按点路径校验）。
//
// 字段一律取端点自身必填的叶子字段（values.question / values.title …），不用裸
// 容器 "values"：provider 侧参数认识门禁的补参器只填充缺失的叶子键，不会回填
// 已存在的空对象，裸容器必填会让那条门禁卡死。空 body 的最终拦截仍由端点校验负责。
//
// ⚠️ 注意：id>0 的保存 action 遵循规格 8.1 的部分更新语义，未传字段保持原值，
// 因此新建必填项只能在校验时按「是否有 id」动态判断（见 geoRequireArgs）。
// monitor_setting_save 本身就是部分更新，没有必填字段（空 values 为无害 no-op）。
var geoRequired = map[string][]string{
	"sample_analyze": {"values.answer_text"},
	"sample_confirm": {"ids"},
}

// geoActionRequired 返回本次调用必须存在的参数路径：仅新建保存动作要求完整必填项。
func geoActionRequired(action string, args map[string]any) []string {
	if req, ok := geoRequired[action]; ok {
		return req
	}
	// 顶层 id 优先，其次接受 values.id（展平后同样会进端点 body）。
	id := toInt64(args["id"])
	if id <= 0 {
		if values, ok := args["values"].(map[string]any); ok {
			id = toInt64(values["id"])
		}
	}
	if id > 0 {
		return nil // 部分更新：未传字段保持原值
	}
	switch action {
	case "question_save":
		return []string{"values.question"}
	case "sample_save":
		return []string{"values.question_id", "values.platform", "values.answer_text"}
	case "source_save":
		return []string{"values.title", "values.url"}
	}
	return nil
}

// geoRequireArgs 在 seoGeoCompose 外层做动作级必填校验（错误文案格式与 requireArgs 一致，
// 便于 provider 的参数认识门禁按错误路径补参）。
func geoRequireArgs(inner Compose) Compose {
	return func(ctx context.Context, args map[string]any, inv CapInvoker) (*Result, error) {
		action, _ := args["action"].(string)
		for _, f := range geoActionRequired(action, args) {
			if isBlankValue(lookupArgPath(args, f)) {
				return nil, fmt.Errorf("%w: action=%s 需要提供 %s（当前未传或为空）", ErrMissingParam, action, f)
			}
		}
		return inner(ctx, args, inv)
	}
}

func init() {
	registerIntentRoutes("seo_geo", geoRoutes)
}

// seoGeoCompose 组装意图参数并分派到 api_invoke。
//
// 参数组装规则：
//  1. filters 对象的键值展平进端点参数（不带 filters 本身）；
//  2. values 对象的键值展平进端点参数（不带 values 本身），与 filters 同名时 values 覆盖；
//  3. 顶层明确值（id/ids/citations/question_ids 等）覆盖 filters/values 同名键；
//  4. page/page_size 换算为 current/pageSize，原始分页键删除；
//  5. action 是分派字段，不进入端点参数。
func seoGeoCompose(ctx context.Context, args map[string]any, inv CapInvoker) (*Result, error) {
	action, _ := args["action"].(string)
	target, ok := geoRoutes[action]
	if !ok {
		return nil, fmt.Errorf("不支持的操作: %s（可选: %v）", action, keysOf(geoRoutes))
	}
	parts := strings.Fields(target)
	if len(parts) != 2 {
		return nil, fmt.Errorf("意图路由声明格式错误（应为 \"METHOD PATH\"）: %q", target)
	}

	params := geoFlattenParams(args)

	out, err := inv(ctx, "api_invoke", map[string]any{
		"method": parts[0],
		"path":   normalizeEndpointPath(parts[1]),
		"params": params,
	})
	if err != nil {
		return nil, err
	}

	// 解析 JSON 响应，提取 data 字段填充 Result.Data（与 invokeRoutes 同口径）。
	res := &Result{Text: out}
	var envelope map[string]any
	if err := json.Unmarshal([]byte(out), &envelope); err == nil {
		data, hasData := envelope["data"]
		switch {
		case hasData && data != nil:
			// 端点自己回了 total 就说明它是分页列表，把分页信息一起带上。
			res.Data = listWithTotal(data, envelope, args)
		case hasData && isListAction(action) && endpointFailure(out) == "":
			// 列表端点命中 0 条时回 data:null，归一成空数组，语义明确、形状稳定。
			res.Data = []any{}
		}
	}
	return res, nil
}

// geoFlattenParams 把 filters/values 展平、并入顶层非控制参数，并完成分页词表换算。
//
// 优先级：filters < values < 顶层明确值（顶层 id/ids 优先，filters 里其余保留）。
func geoFlattenParams(args map[string]any) map[string]any {
	params := map[string]any{}
	overlay := func(src map[string]any) {
		for k, v := range src {
			params[k] = v
		}
	}
	if filters, ok := args["filters"].(map[string]any); ok {
		overlay(filters)
	}
	if values, ok := args["values"].(map[string]any); ok {
		overlay(values)
	}
	for k, v := range args {
		switch k {
		case "action", "filters", "values", "page", "page_size":
			continue
		}
		params[k] = v // 顶层明确值优先
	}
	// 分页词表换算：page→current，page_size→pageSize；原始分页键删除。
	// 顶层 page/page_size 优先于 filters 里的同名键；filters 自带的 current/pageSize 保留。
	if v, ok := args["page"]; ok {
		params["current"] = v
	} else if v, ok := params["page"]; ok {
		params["current"] = v
	}
	delete(params, "page")
	if v, ok := args["page_size"]; ok {
		params["pageSize"] = v
	} else if v, ok := params["page_size"]; ok {
		params["pageSize"] = v
	}
	delete(params, "page_size")
	return params
}

// geoIntentCatalog 是 GEO 监测域的意图清单，由 init 合并进 domainIntentCatalog。
var geoIntentCatalog = []*IntentSpec{
	{
		Name: "seo_geo", Title: "GEO 可见度监测", Domain: DomainSeo, Risk: RiskWrite,
		Desc: "GEO 可见度监测：问题库 / AI 答案样本 / 信源台账的只读查询与人工录入管理。" +
			"本工具不提供自动抓取、模型训练，也不承诺任何排名结果。" +
			"action: overview（看板聚合）、monitor_setting_get/monitor_setting_save（监测配置）、" +
			"question_list/question_save（问题库）、sample_list/sample_save/sample_analyze/sample_confirm（答案样本）、" +
			"source_list/source_save（信源台账）。" +
			"列表类用 filters 传筛选条件（keyword/status/platform/question_id/…）；保存/分析类用 values 传字段，未传字段保持原值；" +
			"page/page_size 换算为 current/pageSize。",
		Params: map[string]ParamSpec{
			"action": {Type: "string", Desc: "操作", Required: true, Enum: []string{
				"overview", "monitor_setting_get", "monitor_setting_save",
				"question_list", "question_save",
				"sample_list", "sample_save", "sample_analyze", "sample_confirm",
				"source_list", "source_save",
			}},
			"id":           {Type: "integer", Desc: "主键 ID：question_save/sample_save/source_save 编辑时传，0 或省略为新建"},
			"ids":          {Type: "array", Items: "integer", Desc: "批量操作的 ID 列表（sample_confirm 必填）"},
			"filters":      {Type: "object", Desc: "列表筛选条件键值对，展平后随查询参数下发（keyword/status/platform/question_id/intent_type/place_id/business_id/date_from/date_to/…）"},
			"values":       {Type: "object", Desc: "保存/分析字段键值对，展平后随请求体下发；未传字段保持原值（question/sample/source 各字段见 api_schema）"},
			"citations":    {Type: "array", Items: "object", Desc: "引用列表 [{url,title}]（sample_save/sample_analyze）"},
			"question_ids": {Type: "array", Items: "integer", Desc: "关联问题 ID 列表（source_save 时可用顶层 question_ids）"},
			"page":         {Type: "integer", Desc: "页码，从 1 开始（列表类）", Default: 1},
			"page_size":    {Type: "integer", Desc: "每页条数（列表类）", Default: 20},
		},
		Required: []string{"action"},
		Caps:     []string{"api_invoke"},
		Compose:  geoRequireArgs(seoGeoCompose),
	},
}
