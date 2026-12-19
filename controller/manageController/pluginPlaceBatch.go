package manageController

import (
	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// PluginPlaceBatchGenerate 批量建站（区域 × 业务线；未选业务线时每个区域生成一个不绑定业务线的分站）。
//
// 参数说明：
//   - "regions": 区域 id 数组，必填。
//   - "biz_ids": 业务线 id 数组，可选；为空时每个区域生成 1 个 biz_id=0、标题为区域名的分站。
//   - "dry_run": true 时只返回清单，不写库。
//   - "publish": true 时建站即发布。
//   - "theme": 模板档位，可选。
//   - "domain_mode": 域名模式，与站点配置不一致时整批拒绝。
func PluginPlaceBatchGenerate(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.PlaceBatchGenerateRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	result, err := currentSite.BatchGeneratePlaces(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, currentSite.Tr("SaveSuccessfully"))
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": result,
	})
}

// PluginPlaceBatchGenerateStatus 查询批量任务进度。
//
// 参数说明：
//   - 查询参数 "task_id": 任务号，必填。
func PluginPlaceBatchGenerateStatus(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	taskId := ctx.URLParam("task_id")
	if !requireNonEmpty(ctx, taskId, "task_id") {
		return
	}
	progress := currentSite.GetPlaceGenTaskProgress(taskId)
	if progress == nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  "任务不存在或已过期",
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": progress,
	})
}

// PluginPlaceBatchDelete 批量删除分站。
//
// 参数说明：
//   - "regions": 区域 id 数组，可选。
//   - "biz_ids": 业务线 id 数组，可选。
//   - "confirm": true 时才真正删除；缺省只预览清单。
func PluginPlaceBatchDelete(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.PlaceBatchDeleteRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	result, err := currentSite.BatchDeletePlaces(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	if req.Confirm {
		currentSite.AddAdminLog(ctx, currentSite.Tr("DeleteSuccessful"))
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": result,
	})
}
