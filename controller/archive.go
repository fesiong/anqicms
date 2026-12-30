package controller

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/response"
)

// isPreviewBlockedUserAgent 判断访问预览页的 UA 是否应被拒绝。
// 预览页只面向人类审阅者：爬虫/蜘蛛（含识别不出名字的 bot/spider 兜底与 AI 抓取器）
// 以及空 UA 一律拒绝。注意这与旧实现相反 —— 旧判断写成
// `!strings.Contains(ua, "spider") && !strings.Contains(ua, "bot")`，
// 结果正常浏览器被 403、爬虫反而放行。
func isPreviewBlockedUserAgent(ua string) bool {
	if strings.TrimSpace(ua) == "" {
		return true
	}
	return library.GetSpiderKind(ua) != ""
}

func ArchiveDetail(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	preview := ctx.URLParam("preview")
	if preview == "" {
		cacheFile, ok := currentSite.LoadCachedHtml(ctx)
		if ok {
			writeCachedHTML(ctx, cacheFile)
			return
		}
	}
	if preview != "" {
		ctx.Header("X-Robots-Tag", "noindex, nofollow")
		ctx.Header("Cache-Control", "no-cache, no-store, must-revalidate")
		ctx.Header("Pragma", "no-cache")
		ctx.Header("Referrer-Policy", "no-referrer")
		// 禁止一切蜘蛛访问预览页
		if isPreviewBlockedUserAgent(ctx.GetHeader("User-Agent")) {
			ctx.StatusCode(403)
			ShowMessage(ctx, currentSite.TplTr("YouHaveBeenBanned"), nil)
			return
		}
	}
	id := ctx.Params().GetInt64Default("id", 0)
	urlToken := ctx.Params().GetString("filename")
	var archive *model.Archive
	var err error
	if urlToken != "" {
		//优先使用urlToken
		archive, err = currentSite.GetArchiveByUrlToken(urlToken)
	} else {
		archive, err = currentSite.GetArchiveById(id)
	}
	if preview != "" && err != nil {
		var archiveDraft *model.ArchiveDraft
		// 尝试获取预览内容
		if urlToken != "" {
			//优先使用urlToken
			archiveDraft, err = currentSite.GetArchiveDraftByUrlToken(urlToken)
		} else {
			archiveDraft, err = currentSite.GetArchiveDraftById(id)
		}
		if err == nil {
			// 未发布草稿不是公开资源：只允许携带服务端签发预览令牌的链接访问。
			// 缺少/伪造/属于其它草稿的令牌一律按不存在处理（不区分 403/404，避免探测草稿）。
			if currentSite.VerifyArchivePreviewToken(archiveDraft.Id, archiveDraft.UrlToken, ctx.URLParam(provider.ArchivePreviewTokenParam)) {
				archive = &archiveDraft.Archive
			} else {
				err = errors.New("archive preview token invalid")
			}
		}
	}
	if err != nil {
		// 检查 sku
		archiveSku, err := currentSite.GetArchiveSkuByUrlToken(urlToken)
		if err != nil {
			NotFound(ctx)
			return
		}
		archive, err = currentSite.GetArchiveById(archiveSku.ArchiveId)
		if err != nil {
			NotFound(ctx)
			return
		}
		archive.Sku = archiveSku
		// 设置sku
		ctx.ViewData("sku", archiveSku)
	}
	// 检查是否接收 variant
	if ctx.URLParamExists("variant") {
		variant := ctx.URLParamInt64Default("variant", 0)
		archiveSku, err := currentSite.GetArchiveSkuById(archive.Id, variant)
		if err == nil {
			archive.Sku = archiveSku
			// options, _ := currentSite.GetArchiveOptions(archive.Id)
			// archiveSku.Values = archiveSku.BuildValues(options)
			// 设置sku
			ctx.ViewData("sku", archiveSku)
		}
	}
	// 验证 module
	moduleName := ctx.Params().GetString("module")
	if moduleName != "" {
		module := currentSite.GetModuleFromCacheByToken(moduleName)
		if module == nil {
			NotFound(ctx)
			return
		}
		// 验证 module
		if module.Id != archive.ModuleId {
			NotFound(ctx)
			return
		}
	}
	var category *model.Category
	multiCatNames := ctx.Params().GetString("multicatname")
	if multiCatNames != "" {
		chunkCatNames := strings.Split(multiCatNames, "/")
		for _, catName := range chunkCatNames {
			tmpCat := currentSite.GetCategoryFromCacheByToken(catName, category)
			if tmpCat == nil || (category != nil && tmpCat.ParentId != category.Id) {
				// 则跳到正确的链接上
				ctx.Redirect(currentSite.GetUrl("archive", archive, 0), 301)
				return
			}
			category = tmpCat
		}
	}
	// catname 也要验证
	catName := ctx.Params().GetString("catname")
	if catName != "" {
		category = currentSite.GetCategoryFromCacheByToken(catName)
		if category == nil {
			NotFound(ctx)
			return
		}
		// 不是上级也不行
		if category.Id != archive.CategoryId {
			NotFound(ctx)
			return
		}
	}
	if category == nil {
		category = currentSite.GetCategoryFromCache(archive.CategoryId)
	}
	if category.Link == "" {
		category.Link = currentSite.GetUrl("category", category, 0)
	}

	createTime := time.Unix(archive.CreatedTime, 0).In(currentSite.GetLocation())
	year := ctx.Params().GetString("year")
	month := ctx.Params().GetString("month")
	day := ctx.Params().GetString("day")
	hour := ctx.Params().GetString("hour")
	minute := ctx.Params().GetString("minute")
	second := ctx.Params().GetString("second")
	if year != "" && year != createTime.Format("2006") {
		NotFound(ctx)
		return
	}
	if month != "" && month != createTime.Format("01") {
		NotFound(ctx)
		return
	}
	if day != "" && day != createTime.Format("02") {
		NotFound(ctx)
		return
	}
	if hour != "" && hour != createTime.Format("15") {
		NotFound(ctx)
		return
	}
	if minute != "" && minute != createTime.Format("04") {
		NotFound(ctx)
		return
	}
	if second != "" && second != createTime.Format("05") {
		NotFound(ctx)
		return
	}
	// 支持 combine，最多支持5个
	combineName := ctx.Params().GetString("combine")
	var combineArchives []*model.Archive
	var combineIds []int64
	if combineName != "" {
		// 需要先验证是否是archive
		// 支持多个ID，用 - 隔开
		combines := strings.Split(combineName, "-")
		for i, v := range combines {
			var combineArchive *model.Archive
			tmpId, err := strconv.ParseInt(v, 10, 64)
			if err == nil {
				combineArchive, err = currentSite.GetArchiveById(tmpId)
			}
			if err != nil || i > 5 {
				// 只要有一个不存在，都报错
				// 超过5个也不行
				NotFound(ctx)
				return
			}
			combineIds = append(combineIds, combineArchive.Id)
			combineArchives = append(combineArchives, combineArchive)
		}
		ctx.ViewData("combineIds", combineIds)
		ctx.ViewData("combineArchives", combineArchives)
	}

	// check the archive had paid if the archive need to pay.
	userId := ctx.Values().GetUintDefault("userId", 0)
	userGroup, _ := ctx.Values().Get("userGroup").(*model.UserGroup)
	archive = currentSite.CheckArchiveHasOrder(userId, archive, userGroup)
	if archive.Price > 0 {
		userInfo, _ := ctx.Values().Get("userInfo").(*model.User)
		discount, _ := currentSite.GetUserDiscount(userId, userInfo)
		if discount > 0 {
			archive.FavorablePrice = archive.Price * discount / 100
		}
	}

	if webInfo, ok := ctx.Value("webInfo").(*response.WebInfo); ok {
		webInfo.Title = archive.Title
		if archive.SeoTitle != "" {
			webInfo.Title = archive.SeoTitle
		}
		if len(combineArchives) > 0 {
			for _, combineArchive := range combineArchives {
				webInfo.Title += "_" + combineArchive.Title
			}
		}
		webInfo.Keywords = archive.Keywords
		webInfo.Description = archive.Description
		webInfo.NavBar = int64(archive.CategoryId)
		webInfo.PageId = archive.Id
		//设置页面名称，方便tags识别
		webInfo.PageName = "archiveDetail"
		webInfo.CanonicalUrl = archive.CanonicalUrl
		if webInfo.CanonicalUrl == "" {
			if len(combineArchives) > 0 {
				webInfo.CanonicalUrl = currentSite.GetUrl("archive", archive, 0, combineArchives)
			} else {
				webInfo.CanonicalUrl = currentSite.GetUrl("archive", archive, 0)
			}
		}
		ctx.ViewData("webInfo", webInfo)
	}
	ctx.ViewData("archive", archive)
	ctx.ViewData("category", category)
	//设置页面名称，方便tags识别
	ctx.ViewData("pageName", "archiveDetail")

	module := currentSite.GetModuleFromCache(archive.ModuleId)
	if module == nil {
		ctx.StatusCode(404)
		ShowMessage(ctx, currentSite.TplTr("UndefinedModelName%d", archive.ModuleId), nil)
		return
	}
	ctx.ViewData("module", module)
	// 默认模板规则：表名 / index,list, detail .html
	//模板优先级：1、设置的template；2、存在分类id为名称的模板；3、继承的上级模板；4、默认模板
	var tplName string
	if archive.Template != "" {
		tplName = archive.Template
	} else {
		if category != nil {
			categoryTemplate := currentSite.GetCategoryTemplate(category)
			if categoryTemplate != nil {
				tplName = categoryTemplate.DetailTemplate
			}
		}
	}
	if tplName != "" {
		if !strings.HasSuffix(tplName, ".html") {
			tplName += ".html"
		}
	}
	tmpTpl := fmt.Sprintf("%s/detail-%d.html", module.TableName, archive.Id)

	tplName, ok := currentSite.TemplateExist(tplName, tmpTpl, module.TableName+"/detail.html", module.TableName+"_detail.html")
	if !ok {
		NotFound(ctx)
		return
	}

	recorder := ctx.Recorder()
	err = renderView(ctx, GetViewPath(ctx, tplName))
	if err != nil {
		ctx.Values().Set("message", err.Error())
	} else {
		// 带密码的链接不缓存；草稿预览页 （?preview=...） 也不写入公开 HTML 缓存
		if preview == "" && currentSite.PluginHtmlCache.Open && currentSite.PluginHtmlCache.DetailCache > 0 && archive.Password == "" {
			cacheRenderedHtml(ctx, currentSite, recorder.Body())
		}
	}
}

func ArchiveIndex(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	cacheFile, ok := currentSite.LoadCachedHtml(ctx)
	if ok {
		writeCachedHTML(ctx, cacheFile)
		return
	}
	urlToken := ctx.Params().GetString("module")
	module := currentSite.GetModuleFromCacheByToken(urlToken)
	if module == nil {
		NotFound(ctx)
		return
	}
	currentPage := ctx.Values().GetIntDefault("page", 1)
	if currentPage > currentSite.Content.MaxPage {
		// 最大1000页
		NotFound(ctx)
		return
	}

	if webInfo, ok := ctx.Value("webInfo").(*response.WebInfo); ok {
		webInfo.Title = module.Title
		webInfo.Keywords = module.Keywords
		webInfo.Description = module.Description

		//设置页面名称，方便tags识别
		webInfo.CurrentPage = currentPage
		webInfo.PageName = "archiveIndex"
		webInfo.NavBar = int64(module.Id)
		webInfo.CanonicalUrl = currentSite.GetUrl("archiveIndex", module, 0)
		ctx.ViewData("webInfo", webInfo)
	}
	ctx.ViewData("module", module)
	//设置页面名称，方便tags识别
	ctx.ViewData("pageName", "archiveIndex")

	// 默认模板规则：表名 / index,list, detail .html
	//模板优先级：1、设置的template；2、存在分类id为名称的模板；3、继承的上级模板；4、默认模板
	tplName, ok := currentSite.TemplateExist(module.TableName+"/index.html", module.TableName+"_index.html")
	if !ok {
		NotFound(ctx)
		return
	}
	recorder := ctx.Recorder()
	err := renderView(ctx, GetViewPath(ctx, tplName))
	if err != nil {
		ctx.Values().Set("message", err.Error())
	} else {
		if currentSite.PluginHtmlCache.Open && currentSite.PluginHtmlCache.ListCache > 0 {
			cacheRenderedHtml(ctx, currentSite, recorder.Body())
		}
	}
}
