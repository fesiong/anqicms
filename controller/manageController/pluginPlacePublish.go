package manageController

import (
	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// PluginPlaceTitlePool 查询标题池候选与可分配标题（R-802）。
//
// 参数说明：
//   - 查询参数 "biz_id": 业务线 ID，0 表示全部启用业务线 + 站点关键词库。
func PluginPlaceTitlePool(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	bizId := uint(ctx.URLParamIntDefault("biz_id", 0))
	pool := currentSite.GetPlaceTitlePool(bizId)
	available := currentSite.GetAvailablePlaceTitles(bizId)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"titles":          pool,
			"available":       available,
			"total":           len(pool),
			"available_total": len(available),
		},
	})
}

// PluginPlaceTitleAllocate 从标题池给分站分配一个写作标题（R-801/R-802）。
func PluginPlaceTitleAllocate(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.PlaceTitleAllocateRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	plan, err := currentSite.AllocatePlaceTitle(&req)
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
		"msg":  currentSite.Tr("SaveSuccessfully"),
		"data": plan,
	})
}

// PluginPlacePublishTaskList 查询定量发布任务列表（含质检失败率与原因分布，R-821）。
func PluginPlacePublishTaskList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	tasks := currentSite.GetPlacePublishTasks()
	if tasks == nil {
		tasks = []*model.PlacePublishTask{}
	}
	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": len(tasks),
		"data":  tasks,
	})
}

// PluginPlacePublishTaskForm 新增或修改定量发布任务（R-810）。
func PluginPlacePublishTaskForm(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.PlacePublishTaskRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	task, err := currentSite.SavePlacePublishTask(&req)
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
		"msg":  currentSite.Tr("SaveSuccessfully"),
		"data": task,
	})
}

// PluginPlacePublishTaskDelete 删除定量发布任务。
func PluginPlacePublishTaskDelete(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.PlacePublishTaskRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	if !requirePositive(ctx, req.Id, "id") {
		return
	}
	if err := currentSite.DeletePlacePublishTask(req.Id); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, currentSite.Tr("DeleteSuccessful"))
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.Tr("DeleteSuccessful"),
		"data": iris.Map{"id": req.Id},
	})
}
