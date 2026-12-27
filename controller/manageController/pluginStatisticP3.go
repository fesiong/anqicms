package manageController

import (
	"strings"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// ============================================================================
// P3 增强管理端：预设细分 / 固定模板漏斗 / 跨站汇总 / CDN 日志导入 / 请求权预览
//
// 边界声明（方案 §10）：只提供预设维度过滤与固定模板漏斗，
// **不提供任意 Segment SQL 构建器**（请求只含白名单字段，列名由服务端映射）。
// ============================================================================

// statSegmentFilterFromQuery 从查询参数读取白名单细分条件（与 JSON 体字段一致）。
func statSegmentFilterFromQuery(ctx iris.Context) request.StatSegmentFilter {
	return request.StatSegmentFilter{
		Channel:   ctx.URLParam("channel"),
		Device:    ctx.URLParam("device"),
		PageGroup: ctx.URLParam("page_group"),
		UtmSource: ctx.URLParam("utm_source"),
		Country:   ctx.URLParam("country"),
	}
}

// GetStatisticSegmentReport 返回预设细分过滤后的访问报表（原始事件口径）。
//
// 参数说明：
//   - 查询参数 start_date/end_date: 日期范围（超过 31 天自动裁剪，clamped=true）
//   - 查询参数 channel/device/page_group/utm_source/country: 白名单细分条件
func GetStatisticSegmentReport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	filter := statSegmentFilterFromQuery(ctx)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.GetStatSegmentReport(startDay, endDay, filter),
	})
}

// GetStatisticSegmentOptions 返回细分过滤项可选值（渠道/设备/页面组/国家）。
func GetStatisticSegmentOptions(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.GetStatSegmentOptions(),
	})
}

// StatSegmentPreset 是预设细分的命名预设（前端一键筛选）。
type StatSegmentPreset struct {
	Name   string                    `json:"name"`
	Filter request.StatSegmentFilter `json:"filter"`
}

// GetStatisticSegmentPresets 返回预设细分清单（固定内置，不接受自定义表达式）。
func GetStatisticSegmentPresets(ctx iris.Context) {
	presets := []StatSegmentPreset{
		{Name: "自然搜索", Filter: request.StatSegmentFilter{Channel: "search"}},
		{Name: "直接访问", Filter: request.StatSegmentFilter{Channel: "direct"}},
		{Name: "广告活动", Filter: request.StatSegmentFilter{Channel: "campaign"}},
		{Name: "社交媒体", Filter: request.StatSegmentFilter{Channel: "social"}},
		{Name: "引荐流量", Filter: request.StatSegmentFilter{Channel: "referral"}},
		{Name: "邮件流量", Filter: request.StatSegmentFilter{Channel: "email"}},
		{Name: "AI 来源", Filter: request.StatSegmentFilter{Channel: "ai"}},
		{Name: "移动端", Filter: request.StatSegmentFilter{Device: "mobile"}},
		{Name: "桌面端", Filter: request.StatSegmentFilter{Device: "pc"}},
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": presets,
	})
}

// GetStatisticFunnelTemplates 返回固定模板漏斗的模板清单（模板名 → 步骤名）。
func GetStatisticFunnelTemplates(ctx iris.Context) {
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": provider.StatFunnelTemplates(),
	})
}

// GetStatisticFunnel 返回固定模板漏斗报表。
//
// 参数说明：
//   - 查询参数 template: lead|shop（固定模板，不接受自定义步骤）
//   - 查询参数 start_date/end_date: 日期范围（超过 31 天自动裁剪）
func GetStatisticFunnel(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	template := strings.TrimSpace(ctx.URLParam("template"))
	if template == "" {
		template = "lead"
	}
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.GetStatFunnelReport(template, startDay, endDay),
	})
}

// GetStatisticSites 返回跨站汇总看板（P3 决策 5）。
//
// 参数说明：
//   - 查询参数 start_date/end_date: 日期范围
func GetStatisticSites(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	_ = currentSite
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": provider.GetStatSitesReport(startDay, endDay),
	})
}

// ImportStatisticCdnLog 导入 CDN 访问日志补齐缓存命中页 PV。
//
// 请求体（request.StatCdnImportRequest）：
//   - format: json|combined，默认 json
//   - preview: true 时只统计不入库
//   - content: 日志正文（多行；8MB / 50000 行上限）
func ImportStatisticCdnLog(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.StatCdnImportRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	req.Content = strings.TrimSpace(req.Content)
	if req.Content == "" {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  "日志内容为空",
		})
		return
	}
	switch strings.ToLower(strings.TrimSpace(req.Format)) {
	case "", "json":
		req.Format = "json"
	case "combined":
		req.Format = "combined"
	default:
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  "format 只支持 json|combined",
		})
		return
	}
	result := currentSite.ImportStatCdnLog(req)
	if !req.Preview {
		currentSite.AddAdminLog(ctx, "导入 CDN 日志")
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": result,
	})
}

// PreviewStatisticVisitor 返回按访客标识匹配到的数据量（导出/删除前预览）。
//
// 请求体（request.StatVisitorRequest）：visitor_id / visitor_hash / session_id / phone 至少其一。
func PreviewStatisticVisitor(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.StatVisitorRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	data, err := currentSite.PreviewStatVisitor(req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": data,
	})
}
