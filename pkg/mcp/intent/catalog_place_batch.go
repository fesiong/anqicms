package intent

import "context"

// placeBatchAllowedParams 是「批量建站 / 批量删站 / 查进度」三个动作
// 允许透传给端点的参数白名单（R-328）。
//
// 为什么要有白名单：content_place 的 values 是给 save 用的通用对象，
// 批量动作如果照单全收，模型就能把任意字段塞进批量请求里 ——
// 比如往建站请求里塞 title/extra，语义完全对不上，还会让端点行为不可预期。
// 批量动作只认这几个参数，其余一律丢掉。
//
// id 在白名单里是"占位"：content_place 声明了 id 参数，平台护栏要求
// 每个 action 组装后仍要有 id 类键存活（provider/api_intent_routes_test.go
// 的 businessIDSurvives）。批量端点本身不用 id，传过去会被端点忽略，
// 但护栏不查端点语义，只查参数是否被悄悄丢弃。
var placeBatchAllowedParams = map[string]map[string]bool{
	"batch_generate": {
		"id":          true,
		"regions":     true,
		"biz_ids":     true,
		"theme":       true,
		"publish":     true,
		"dry_run":     true,
		"domain_mode": true,
	},
	"batch_delete": {
		"id":      true,
		"regions": true,
		"biz_ids": true,
		"confirm": true,
	},
	"batch_status": {
		"id":      true,
		"task_id": true,
	},
}

// placeCompose 组合「管理城市站」意图。
//
// 六个单站动作直接走 invokeRoutes；三个批量动作先按白名单过滤参数，
// 再交给同一个 invokeRoutes（端点路径仍以 route/manage.go 为准）。
func placeCompose() Compose {
	base := invokeRoutes("content_place", map[string]string{
		"list":           "GET /plugin/place/list",
		"detail":         "GET /plugin/place/detail",
		"save":           "POST /plugin/place/detail",
		"delete":         "POST /plugin/place/delete",
		"setting_get":    "GET /plugin/place/setting",
		"setting_save":   "POST /plugin/place/setting",
		"batch_generate": "POST /plugin/place/batch-generate",
		"batch_delete":   "POST /plugin/place/batch-delete",
		"batch_status":   "GET /plugin/place/batch-generate/status",
	})
	return func(ctx context.Context, args map[string]any, cap CapInvoker) (*Result, error) {
		action, _ := args["action"].(string)
		allowed, isBatch := placeBatchAllowedParams[action]
		if !isBatch {
			return base(ctx, args, cap)
		}
		filtered := make(map[string]any, len(allowed))
		filtered["action"] = action
		for key, val := range args {
			if allowed[key] {
				filtered[key] = val
			}
		}
		return base(ctx, filtered, cap)
	}
}
