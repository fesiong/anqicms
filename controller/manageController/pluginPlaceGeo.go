package manageController

import (
	"strconv"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// PluginPlaceRegionList 查询区域库（省 / 市 / 区县）。
//
// 参数说明：
//   - 查询参数 "parent_id": 按父级区域 ID 查询，0 表示查顶级（省级）。
//   - 查询参数 "keyword": 按区域名模糊搜索（跨级搜索）。
//   - 查询参数 "level": 按层级过滤，1=省、2=市、3=区县，0=不限。
//   - 查询参数 "status": 1=启用、2=停用、0=不限；缺省只列启用。
//   - 查询参数 "all": 为 1 时忽略 parent_id，返回全部符合条件的扁平列表
//     （批量建站区域选择器做级联勾选/全选/反选用）。
func PluginPlaceRegionList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	parentId := uint(ctx.URLParamIntDefault("parent_id", 0))
	keyword := ctx.URLParam("keyword")
	level := uint(ctx.URLParamIntDefault("level", 0))
	status := uint(1)
	if raw := ctx.URLParam("status"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			status = uint(n)
		}
	}

	all := ctx.URLParamIntDefault("all", 0) == 1
	var regions []*model.GeoRegion
	if all {
		// 关键词为空时 SearchRegions 返回全部启用区域（按 id 稳定排序）。
		regions = currentSite.SearchRegions(keyword, level, status)
	} else if keyword != "" {
		regions = currentSite.SearchRegions(keyword, level, status)
	} else {
		// 管理端需要看到停用行（status=0 不限 / status=2 只看停用），
		// 不能用只返回启用项的 GetRegionChildren。
		regions = currentSite.ListRegionChildren(parentId, status)
	}
	list := make([]*model.GeoRegion, 0, len(regions))
	for _, r := range regions {
		if level > 0 && r.Level != level {
			continue
		}
		if status > 0 && r.Status != status {
			continue
		}
		list = append(list, r)
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": list,
	})
}

// PluginPlaceRegionCount 统计区域的启用子级数量。
//
// 批量建站向导用它决定「这个区域下面还有没有区县」，
// 从而判断该区域是市级分站还是区县级分站。
//
// 参数说明：
//   - 查询参数 "parent_id": 父级区域 ID，0 表示查省级下的市级区域。
func PluginPlaceRegionCount(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	parentId := uint(ctx.URLParamIntDefault("parent_id", 0))
	count := currentSite.CountRegionChildren(parentId)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"parent_id": parentId,
			"count":     count,
		},
	})
}

// PluginPlaceRegionForm 新增或修改区域。
func PluginPlaceRegionForm(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoRegionRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	region, err := currentSite.SaveGeoRegion(&req)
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
		"msg":  ctx.Tr("SaveSuccessfully"),
		"data": region,
	})
}

// PluginPlaceRegionDelete 删除区域。
//
// 有启用子级或有分站引用时拒绝删除：区域是分站的骨架，
// 删掉会让历史分站的地区路径断链。
func PluginPlaceRegionDelete(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoRegionRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	if !requirePositive(ctx, req.Id, "id") {
		return
	}
	used, err := currentSite.DeleteGeoRegion(req.Id)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, currentSite.Tr("DeleteSuccessful"))
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("DeleteSuccessful"),
		"data": iris.Map{
			"id":         req.Id,
			"used_count": used,
		},
	})
}

// PluginPlaceBusinessList 查询业务线列表。
//
// 参数说明：
//   - 查询参数 "status": 1=启用、0=停用、-1 或缺省=全部（与 GetGeoBusinesses 的过滤口径一致）。
func PluginPlaceBusinessList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	status := ctx.URLParamIntDefault("status", -1)
	list := currentSite.GetGeoBusinesses(status)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": list,
	})
}

// PluginPlaceBusinessDetail 查询单个业务线。
//
// 参数说明：
//   - 查询参数 "id": 业务线 ID，必填。
func PluginPlaceBusinessDetail(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	id := uint(ctx.URLParamIntDefault("id", 0))
	if !requirePositive(ctx, id, "id") {
		return
	}
	biz := currentSite.GetGeoBusinessById(id)
	if biz == nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  "业务线不存在",
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": biz,
	})
}

// PluginPlaceBusinessForm 新增或修改业务线。
func PluginPlaceBusinessForm(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoBusinessRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	biz, err := currentSite.SaveGeoBusiness(&req)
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
		"msg":  ctx.Tr("SaveSuccessfully"),
		"data": biz,
	})
}

// PluginPlaceBusinessDelete 删除业务线。
//
// 有分站引用时拒绝删除并回引用数量。
func PluginPlaceBusinessDelete(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoBusinessRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	if !requirePositive(ctx, req.Id, "id") {
		return
	}
	used, err := currentSite.DeleteGeoBusiness(req.Id)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, currentSite.Tr("DeleteSuccessful"))
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("DeleteSuccessful"),
		"data": iris.Map{
			"id":         req.Id,
			"used_count": used,
		},
	})
}
