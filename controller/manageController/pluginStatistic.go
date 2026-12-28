package manageController

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// GetStatisticSetting 获取站点访问统计配置。
// 返回副本并清空站点密钥：site_secret 只用于服务端哈希加盐，不得下发。
func GetStatisticSetting(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	cfg := *currentSite.GetStatisticSetting()
	cfg.SiteSecret = ""
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": cfg,
	})
}

// SaveStatisticSetting 保存站点访问统计配置（部分更新）。
func SaveStatisticSetting(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req config.PluginStatisticConfig
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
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
	base := *currentSite.GetStatisticSetting()
	req = base
	if err := library.MergeJSONPayload(payload, &req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	req.Normalize()
	// 客户端提交的 site_secret 一律不采信：强制沿用服务端已有密钥，
	// 已有密钥为空时生成新密钥（确保最终 settings JSON 里一定带密钥）。
	req.SiteSecret = base.SiteSecret
	if w2 := provider.GetWebsite(currentSite.Id); w2 != nil {
		w2.PluginStatistics = &req
	}
	currentSite.PluginStatistics = &req
	if req.SiteSecret == "" {
		req.SiteSecret = currentSite.EnsureStatisticSecret()
	}
	if err := currentSite.SaveSettingValue(provider.StatisticSettingKey, req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	if req.GeoIPBackend == config.StatisticGeoIPBackendIp2Region {
		// 启用 ip2region 后若数据文件缺失，后台异步拉取；不阻塞配置保存。
		provider.StatGeoIPAutoDownload(req.GeoIPPath)
	}
	if req.Open {
		// 开启统计后，已缓存的静态 HTML / 内存页面缓存里还没有新 tracker 脚本，
		// 必须清理本站 HTML 缓存，否则要等缓存 TTL 过期才生效。
		// RemoveHtmlCache 依赖 System/Cache，未初始化时跳过，避免 panic。
		if currentSite.System != nil && currentSite.Cache != nil {
			currentSite.RemoveHtmlCache()
		}
	}
	currentSite.AddAdminLog(ctx, "更新访问统计配置")
	// 响应同样不回传站点密钥。
	resp := req
	resp.SiteSecret = ""
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ConfigurationUpdated"),
		"data": resp,
	})
}

func statisticRangeFromContext(ctx iris.Context, currentSite *provider.Website) (uint, uint) {
	startRaw := ctx.URLParam("start_date")
	if startRaw == "" {
		startRaw = ctx.URLParam("start_time")
	}
	if startRaw == "" {
		startRaw = ctx.URLParam("start")
	}
	endRaw := ctx.URLParam("end_date")
	if endRaw == "" {
		endRaw = ctx.URLParam("end_time")
	}
	if endRaw == "" {
		endRaw = ctx.URLParam("end")
	}
	startDay, endDay, _, _ := currentSite.StatReportRange(startRaw, endRaw, 7)
	return startDay, endDay
}

// GetStatisticOverview 返回新事件统计口径的访问概览（按天列表 + 区间汇总）。
//
// 参数说明：
//   - 查询参数 start_date/start_time: 起始日期（YYYY-MM-DD 或 YYYYMMDD），默认 7 天前
//   - 查询参数 end_date/end_time: 结束日期，默认今天
func GetStatisticOverview(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.GetStatOverview(startDay, endDay),
	})
}

// GetStatisticPageReport 返回页面级报表（按归一化路径聚合）。
//
// 参数说明：
//   - 查询参数 start_date/end_date: 日期范围
//   - 查询参数 current: 页码，默认 1
//   - 查询参数 pageSize: 每页条数，默认 20
//   - 查询参数 keyword: 路径关键词
//   - 查询参数 order_by: pv|visitors|entries|exits|bounces|duration_sum
//   - 查询参数 order: asc|desc
func GetStatisticPageReport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	current := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)
	rows, total := currentSite.GetStatPageReport(
		startDay, endDay,
		ctx.URLParam("keyword"),
		ctx.URLParam("order_by"), ctx.URLParam("order"),
		current, pageSize,
	)
	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"data":  rows,
		"total": total,
	})
}

// GetStatisticSourceReport 返回来源渠道与来源域名归因报表。
//
// 参数说明：
//   - 查询参数 start_date/end_date: 日期范围
func GetStatisticSourceReport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.GetStatSourceReport(startDay, endDay),
	})
}

// GetStatisticCampaignReport 返回 UTM / 广告平台活动报表。
//
// 参数说明：
//   - 查询参数 start_date/end_date: 日期范围
func GetStatisticCampaignReport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.GetStatCampaignReport(startDay, endDay),
	})
}

// GetStatisticRealtimeReport 返回近 N 分钟在线会话数与最近事件流水。
//
// 参数说明：
//   - 查询参数 minutes: 时间窗口（分钟），默认 5，最大 60
//   - 查询参数 limit: 返回条数，默认 20，最大 200
func GetStatisticRealtimeReport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	minutes := ctx.URLParamIntDefault("minutes", 5)
	limit := ctx.URLParamIntDefault("limit", 20)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.GetStatRealtimeReport(minutes, limit),
	})
}

// statisticGeoIPPath 返回站点 ip2region 数据路径；非 ip2region 后端时取默认路径。
func statisticGeoIPPath(ctx iris.Context) string {
	cfg := provider.CurrentSubSite(ctx).GetStatisticSetting()
	if cfg == nil || cfg.GeoIPBackend != config.StatisticGeoIPBackendIp2Region {
		return ""
	}
	return cfg.GeoIPPath
}

// GetStatisticGeoIPStatus 返回 ip2region 离线数据文件的就绪状态。
func GetStatisticGeoIPStatus(ctx iris.Context) {
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": provider.StatGeoIPStatus(statisticGeoIPPath(ctx)),
	})
}

// DownloadStatisticGeoIP 下载/更新 ip2region 离线数据文件（固定版本 + sha256 校验）。
func DownloadStatisticGeoIP(ctx iris.Context) {
	var req request.StatGeoIPDownloadRequest
	body, err := ctx.GetBody()
	if err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	if len(bytes.TrimSpace(body)) > 0 {
		ctx.Request().Body = io.NopCloser(bytes.NewReader(body))
		if err := ctx.ReadJSON(&req); err != nil {
			ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
			return
		}
	}
	result, err := provider.StatGeoIPDownload(statisticGeoIPPath(ctx), req.Force)
	if err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": result,
	})
}
