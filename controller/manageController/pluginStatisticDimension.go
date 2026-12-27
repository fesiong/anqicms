package manageController

import (
	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// GetStatisticDeviceReport 返回设备 / 浏览器 / 操作系统维度报表。
//
// 参数说明：
//   - 查询参数 start_date/end_date: 日期范围（默认最近 7 天）
func GetStatisticDeviceReport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.GetStatDeviceReport(startDay, endDay),
	})
}

// GetStatisticGeoReport 返回国家 / 省份 / 城市地域分布报表。
//
// 参数说明：
//   - 查询参数 start_date/end_date: 日期范围（默认最近 7 天）
func GetStatisticGeoReport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.GetStatGeoReport(startDay, endDay),
	})
}

// GetStatisticEventReport 返回事件明细报表（按事件名聚合）。
//
// 参数说明：
//   - 查询参数 start_date/end_date: 日期范围（默认最近 7 天）
func GetStatisticEventReport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.GetStatEventReport(startDay, endDay),
	})
}

// GetStatisticGoalList 返回站点全部转化目标定义（含未启用）。
func GetStatisticGoalList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.GetStatGoals(),
	})
}

// SaveStatisticGoal 新建或更新转化目标。
//
// 参数说明：
//   - 请求体 id: 目标 ID，0 表示新建
//   - 请求体 name: 目标名称
//   - 请求体 match_type: 匹配方式：event_match / url_match / pageview_event
//   - 请求体 pattern: 事件名或路径（以 * 结尾按前缀匹配）
//   - 请求体 value: 目标价值
//   - 请求体 active: 是否启用
func SaveStatisticGoal(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.StatGoalSaveRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	goal, err := currentSite.SaveStatGoal(req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, "保存转化目标")
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": goal,
	})
}

// DeleteStatisticGoal 删除转化目标及其日聚合。
//
// 参数说明：
//   - 请求体 id: 目标 ID
func DeleteStatisticGoal(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.StatGoalDeleteRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	if err := currentSite.DeleteStatGoal(req.Id); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, "删除转化目标")
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
	})
}

// GetStatisticGoalReport 返回转化目标达成报表（含未达成/未启用的目标）。
//
// 参数说明：
//   - 查询参数 start_date/end_date: 日期范围（默认最近 7 天）
func GetStatisticGoalReport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.GetStatGoalReport(startDay, endDay),
	})
}

// ExportStatisticReport 导出指定类型的统计报表（返回表头与行数据，由前端生成 CSV）。
//
// 参数说明：
//   - 请求体 type: 导出类型：overview|page|source|campaign|device|geo|event|goal|content
//   - 请求体 start_date: 起始日期（YYYY-MM-DD 或 YYYYMMDD）
//   - 请求体 end_date: 结束日期
//   - 请求体 keyword: 页面/内容报表关键词
func ExportStatisticReport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.StatExportRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	header, content := currentSite.ExportStatisticReport(req)
	currentSite.AddAdminLog(ctx, "导出统计报表")
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"header":  header,
			"content": content,
		},
	})
}
