package manageController

import (
	"encoding/json"
	"io"
	"kandaoni.com/anqicms/library/dialect"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// PluginHtmlCacheConfig 获取静态缓存插件的配置信息。
// 敏感凭据不回显明文：静态缓存内嵌了存储配置，统一替换为固定哨兵，
// 前端原样回传表示沿用库中真值。
func PluginHtmlCacheConfig(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var masked config.PluginHtmlCache
	if currentSite.PluginHtmlCache != nil {
		masked = config.MaskStorageSecrets(*currentSite.PluginHtmlCache)
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": masked,
	})
}

// PluginHtmlCacheConfigForm 保存静态缓存插件配置，包括缓存范围和各类存储引擎参数。
func PluginHtmlCacheConfigForm(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var raw config.PluginHtmlCache
	if err := ctx.ReadJSON(&raw); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 部分更新：以现值为基底，仅覆盖请求体中显式出现的字段，未传字段保持原配置。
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
	w2 := provider.GetWebsite(currentSite.Id)
	if w2 == nil {
		w2 = currentSite
	}
	// base 必须是合并前的真值基底：前端回传的哨兵会在合并时覆盖合并结果里的密钥，
	// 若拿合并结果回写，等于把 ****** 当成真密钥落库。
	base := config.PluginHtmlCache{}
	if w2.PluginHtmlCache != nil {
		base = *w2.PluginHtmlCache
	}
	req := base
	if err := library.MergeJSONPayload(payload, &req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	config.ApplyStorageSecretSentinels(&req, &base, &raw)

	if w2.PluginHtmlCache == nil {
		w2.PluginHtmlCache = &config.PluginHtmlCache{}
	}
	w2.PluginHtmlCache.Open = req.Open
	w2.PluginHtmlCache.IndexCache = req.IndexCache
	w2.PluginHtmlCache.ListCache = req.ListCache
	w2.PluginHtmlCache.DetailCache = req.DetailCache
	// storage 部分
	w2.PluginHtmlCache.KeepLocal = false
	w2.PluginHtmlCache.StorageUrl = strings.TrimRight(req.StorageUrl, "/")
	w2.PluginHtmlCache.StorageType = req.StorageType
	// 凭据整体拷贝（值拷贝 + 路径归一化）：与资源存储页共用同一份实现，
	// 不再各维护一份逐字段赋值白名单。
	req.PluginStorageCredentials.AssignTo(&w2.PluginHtmlCache.PluginStorageCredentials)

	err = w2.SaveSettingValue(provider.HtmlCacheSettingKey, w2.PluginHtmlCache)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("UpdateCacheConfiguration"))
	w2.InitCacheBucket()

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ConfigurationUpdated"),
	})
}

// PluginHtmlCacheBuild 手动触发全站静态缓存生成任务，异步执行。
//
// ⚠️ 本端点不读请求体：构建一律使用站点已保存的缓存配置。
// 历史上这里读的是整个 config.PluginHtmlCache —— 读了却一个字段都不用，
// 于是端点 schema 凭空多出 30 多个「可传参数」（含各厂商存储凭据），
// 模型传了也不会生效（表现为「回执 ok 但什么都没变」）。
// 同族的 build/index|category|archive|tag 四个端点本就不读请求体，
// 这里对齐它们：param_source=none，schema 不再谎报参数。
func PluginHtmlCacheBuild(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	w2 := provider.GetWebsite(currentSite.Id)
	if w2 == nil {
		slog.Error("PluginHtmlCacheBuild 站点未加载，跳过构建", "siteId", currentSite.Id)
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("WebsiteConfigurationError"),
		})
		return
	}
	// 状态重置与构建锁必须在 handler 返回前同步完成：
	// 否则前端紧接着查询状态仍读到上一轮的 finished_time，会直接停止轮询。
	if !w2.BeginHtmlCacheBuild() {
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  ctx.Tr("GenerateTaskInProgress"),
		})
		return
	}
	renderCtx := w2.NewCacheTaskContext(ctx)
	//开始生成
	go func() {
		defer w2.EndHtmlCacheBuild()
		w2.BuildHtmlCache(renderCtx)
		w2.MarkHtmlCacheFinished()
	}()

	currentSite.AddAdminLog(ctx, ctx.Tr("GenerateCacheManually"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("GenerateTaskInProgress"),
	})
}

// PluginHtmlCacheBuildIndex 手动触发首页静态缓存生成任务，异步执行。
func PluginHtmlCacheBuildIndex(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	w2 := provider.GetWebsite(currentSite.Id)
	if w2 == nil {
		// GetWebsite 在站点未登记/已注销时返回 nil（见 provider.RemoveWebsite 的 nil 判断）。
		// 直接 w2.BuildIndexCache() 会 nil panic 打挂整个进程 —— 后台异步任务崩溃
		// 不只是这次构建失败，进程退出后所有 MCP 调用都断。
		slog.Error("PluginHtmlCacheBuildIndex 站点未加载，跳过构建", "siteId", currentSite.Id)
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("WebsiteConfigurationError"),
		})
		return
	}
	if !w2.BeginHtmlCacheBuild() {
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  ctx.Tr("GenerateTaskInProgress"),
		})
		return
	}
	go func() {
		defer w2.EndHtmlCacheBuild()
		w2.BuildIndexCache()
		w2.MarkHtmlCacheFinished()
		cachePath := w2.CachePath + "pc"
		_ = w2.SyncHtmlCacheToStorage(cachePath+"/index.html", "index.html")
	}()
	currentSite.AddAdminLog(ctx, ctx.Tr("GenerateHomepageCacheManually"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("GenerateTaskInProgress"),
	})
}

// PluginHtmlCacheBuildCategory 手动触发栏目（分类）页静态缓存生成任务，异步执行。
func PluginHtmlCacheBuildCategory(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	w2 := provider.GetWebsite(currentSite.Id)
	if w2 == nil {
		slog.Error("PluginHtmlCacheBuildCategory 站点未加载，跳过构建", "siteId", currentSite.Id)
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("WebsiteConfigurationError"),
		})
		return
	}
	if !w2.BeginHtmlCacheBuild() {
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  ctx.Tr("GenerateTaskInProgress"),
		})
		return
	}
	renderCtx := w2.NewCacheTaskContext(ctx)
	go func() {
		defer w2.EndHtmlCacheBuild()
		w2.BuildModuleCache(renderCtx)
		w2.BuildCategoryCache(renderCtx)
		w2.MarkHtmlCacheFinished()
		cachePath := w2.CachePath + "pc"
		// 更新的html
		_ = w2.ReadAndSendLocalFiles(cachePath)
	}()
	currentSite.AddAdminLog(ctx, ctx.Tr("GenerateColumnCacheManually"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("GenerateTaskInProgress"),
	})
}

// PluginHtmlCacheBuildArchive 手动触发文档详情页静态缓存生成任务，异步执行。
func PluginHtmlCacheBuildArchive(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	w2 := provider.GetWebsite(currentSite.Id)
	if w2 == nil {
		slog.Error("PluginHtmlCacheBuildArchive 站点未加载，跳过构建", "siteId", currentSite.Id)
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("WebsiteConfigurationError"),
		})
		return
	}
	if !w2.BeginHtmlCacheBuild() {
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  ctx.Tr("GenerateTaskInProgress"),
		})
		return
	}
	go func() {
		defer w2.EndHtmlCacheBuild()
		w2.BuildArchiveCache()
		w2.MarkHtmlCacheFinished()
		cachePath := w2.CachePath + "pc"
		// 更新的html
		_ = w2.ReadAndSendLocalFiles(cachePath)
	}()
	currentSite.AddAdminLog(ctx, ctx.Tr("GenerateDocumentCacheManually"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("GenerateTaskInProgress"),
	})
}

// PluginHtmlCacheBuildTag 手动触发tag（标签）页静态缓存生成任务，异步执行。
func PluginHtmlCacheBuildTag(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	w2 := provider.GetWebsite(currentSite.Id)
	if w2 == nil {
		slog.Error("PluginHtmlCacheBuildTag 站点未加载，跳过构建", "siteId", currentSite.Id)
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("WebsiteConfigurationError"),
		})
		return
	}
	if !w2.BeginHtmlCacheBuild() {
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  ctx.Tr("GenerateTaskInProgress"),
		})
		return
	}
	renderCtx := w2.NewCacheTaskContext(ctx)
	go func() {
		defer w2.EndHtmlCacheBuild()
		w2.BuildTagIndexCache(renderCtx)
		w2.BuildTagCache(renderCtx)
		w2.MarkHtmlCacheFinished()
		cachePath := w2.CachePath + "pc"
		// 更新的html
		_ = w2.ReadAndSendLocalFiles(cachePath)
	}()
	currentSite.AddAdminLog(ctx, ctx.Tr("GenerateTagCacheManually"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("GenerateTaskInProgress"),
	})
}

// PluginHtmlCacheBuildStatus 获取静态缓存生成任务的执行状态。
func PluginHtmlCacheBuildStatus(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	status := currentSite.GetHtmlCacheStatus()

	if status != nil && status.FinishedTime > 0 && !status.Removing {
		status.Removing = true
		finishedStatus := status
		time.AfterFunc(30*time.Second, func() {
			w2 := provider.GetWebsite(currentSite.Id)
			// 只清理「本轮已完成的那份状态」：30 秒内可能已经发起了新一轮构建，
			// 无条件置 nil 会把新任务的进度一起抹掉（前端随即停止轮询）。
			if w2 != nil && w2.HtmlCacheStatus == finishedStatus {
				w2.HtmlCacheStatus = nil
			}
		})
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": status,
	})
}

// PluginCleanHtmlCache 清空网站的全部静态缓存文件。
func PluginCleanHtmlCache(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	currentSite.RemoveHtmlCache()

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
	})
}

// PluginHtmlCacheUploadFile 上传SSH私钥证书文件，用于SSH方式推送静态缓存。
//
// 参数说明：
//   - 请求体 "file": 上传的SSH私钥文件。
func PluginHtmlCacheUploadFile(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)

	file, _, err := ctx.FormFile("file")
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	defer file.Close()
	fileName := "htmlcache_ssh_private_key.key"
	filePath := currentSite.DataPath + "cert/" + fileName
	buff, err := io.ReadAll(file)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("ReadFailed"),
		})
		return
	}

	err = os.MkdirAll(filepath.Dir(filePath), os.ModePerm)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("DirectoryCreationFailed"),
		})
		return
	}
	err = os.WriteFile(filePath, buff, 0644)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("FileSaveFailed"),
		})
		return
	}
	currentSite.PluginHtmlCache.SSHPrivateKey = fileName

	err = currentSite.SaveSettingValue(provider.HtmlCacheSettingKey, currentSite.PluginHtmlCache)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("UploadSshCertificateFileLog", fileName))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("FileUploadCompleted"),
		"data": fileName,
	})
}

// PluginHtmlCachePush 手动推送静态缓存文件到远程存储，支持按路径推送或全量推送。全量推送时为异步执行
//
// 参数说明：
//   - 请求体 "paths": 要推送的文件路径列表，为空时执行整体推送。
//   - 请求体 "all": 是否全量推送并重置推送记录。
func PluginHtmlCachePush(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.PluginHtmlCachePushRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	w2 := provider.GetWebsite(currentSite.Id)
	// 开始执行推送
	if len(req.Paths) > 0 {
		// 逐个进行
		for _, v := range req.Paths {
			fullName := currentSite.RootPath + v
			var remotePath string
			if strings.HasPrefix(fullName, currentSite.PublicPath) {
				// 来自public目录
				remotePath = strings.TrimPrefix(fullName, currentSite.PublicPath)
			} else {
				// 来自cache目录, 只传PC目录
				cachePath := currentSite.CachePath + "pc"
				remotePath = strings.TrimPrefix(fullName, cachePath)
			}
			_ = w2.SyncHtmlCacheToStorage(fullName, remotePath)
		}
	} else {
		go func() {
			if req.All {
				// 全量推送，重置所有推送数据
				w2.CleanHtmlPushLog()
			}
			_ = w2.SyncHtmlCacheToStorage("", "")
		}()
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("PushFileToStaticServerManually"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("PushTaskInProgress"),
	})
}

// PluginHtmlCachePushStatus 获取静态缓存推送任务的执行状态。
func PluginHtmlCachePushStatus(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	status := currentSite.GetHtmlCachePushStatus()

	if status != nil && status.FinishedTime > 0 && !status.Removing {
		status.Removing = true
		time.AfterFunc(30*time.Second, func() {
			w2 := provider.GetWebsite(currentSite.Id)
			w2.HtmlCachePushStatus = nil
		})
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": status,
	})
}

// PluginHtmlCachePushLogs 分页查询静态化推送（HTML 缓存推送）日志，支持按状态筛选。
//
// 参数说明：
//   - 查询参数 "current": 当前页码，默认为 1。
//   - 查询参数 "pageSize": 每页条数，默认为 20。
//   - 查询参数 "status": 状态筛选；传 "error" 时仅返回推送失败的记录。
func PluginHtmlCachePushLogs(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	//需要支持分页，还要支持搜索
	currentPage := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)
	status := ctx.URLParam("status")

	var list []*model.HtmlPushLog
	offset := (currentPage - 1) * pageSize
	var total int64

	tx := currentSite.DB.Model(&model.HtmlPushLog{}).Order("created_time desc")
	if status == "error" {
		//模糊搜索
		tx = tx.Where(dialect.Q(tx, "`status` = 0"))
	}

	tx.Count(&total).Limit(pageSize).Offset(offset).Find(&list)

	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": total,
		"data":  list,
	})
}
