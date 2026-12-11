package manageController

import (
	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

func AttachmentFolderList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	list, err := currentSite.GetAttachmentFolders()
	if err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	ctx.JSON(iris.Map{"code": config.StatusOK, "msg": "", "data": list})
}

func AttachmentFolderDetail(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.AttachmentFolderRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	folder, err := currentSite.SaveAttachmentFolder(&req)
	if err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	currentSite.AddAdminLog(ctx, ctx.Tr("SaveAttachmentFolderLog", folder.Id, folder.Title))
	ctx.JSON(iris.Map{"code": config.StatusOK, "msg": ctx.Tr("SaveSuccessfully"), "data": folder})
}

func AttachmentFolderDelete(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.AttachmentFolderRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	if req.Id == 0 {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": "id required"})
		return
	}
	if err := currentSite.DeleteAttachmentFolder(req.Id); err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	currentSite.AddAdminLog(ctx, ctx.Tr("DeleteAttachmentFolderLog", req.Id))
	ctx.JSON(iris.Map{"code": config.StatusOK, "msg": ctx.Tr("DeleteSuccessful")})
}

func AttachmentChangeFolder(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ChangeAttachmentFolder
	if !readJSONPayload(ctx, &req) {
		return
	}
	if !requireAnyID(ctx, 0, req.Ids) {
		return
	}
	if err := currentSite.ChangeAttachmentFolder(req.FolderId, req.Ids); err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	currentSite.AddAdminLog(ctx, ctx.Tr("ChangeAttachmentFolderLog", req.FolderId, req.Ids))
	ctx.JSON(iris.Map{"code": config.StatusOK, "msg": ctx.Tr("CategoryUpdated")})
}
