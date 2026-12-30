package manageController

import (
	"kandaoni.com/anqicms/library/dialect"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kataras/iris/v12"
	"github.com/kataras/iris/v12/context"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// archiveListModuleScope 应用文档列表的模型筛选。
//
// 未指定模型时默认排除产品模型（id=2）——产品有独立列表入口，文档列表的「全部」
// 只展示文章/案例等。但回收站（status=delete）例外：回收站页面只有一个且不传
// module_id，若继续排除产品模型，删除的产品会留在 archive_drafts(status=99)
// 却在回收站里永远看不到（也恢复不了）。
func archiveListModuleScope(tx *gorm.DB, moduleId uint, status string) *gorm.DB {
	if moduleId > 0 {
		return tx.Where(dialect.Q(tx, "`module_id` = ?"), moduleId)
	}
	if status != "delete" {
		return tx.Where(dialect.Q(tx, "`module_id` != ?"), 2)
	}
	return tx
}

// ArchiveList 分页查询文档列表，支持按分类、模型、状态、标签等条件筛选。
//
// 参数说明：
//   - 查询参数 "current": 当前页码，默认为 1。
//   - 查询参数 "pageSize": 每页条数，默认为 20。
//   - 查询参数 "category_id": 按分类 ID 筛选，0 表示不限。
//   - 查询参数 "module_id": 按模型 ID 筛选，0 表示不限。
//   - 查询参数 "place_id": 按城市站 ID 筛选，0 表示不限。
//   - 查询参数 "parent_id": 按父文档 ID 筛选，0 表示不限。
//   - 查询参数 "id": 按文档 ID 筛选，支持多个ID，用英文,隔开。
//   - 查询参数 "title": 按文档标题模糊筛选。
//   - 查询参数 "sort": 排序字段，默认为 id，可选 created_time/updated_time/views。
//   - 查询参数 "order": 排序方向，desc 或 asc，默认为 desc。
//   - 查询参数 "exact": 是否精确统计文档数量，默认为 false。
//   - 查询参数 "recycle": 是否查询回收站中的文档，默认为 false。
//   - 查询参数 "collect": 是否只查询采集的文档，默认为 false。
//   - 查询参数 "status": 文档状态：ok=正式文档，draft=草稿，plan=待发布文档；默认: ok。
//   - 查询参数 "flag": 按文档标记筛选，默认无：h=头条、c=推荐、f=幻灯、a=特荐、s=滚动、b=加粗、p=图片、j=跳转
//   - 查询参数 "productType": 按产品类型筛选，0 表示不限；1=普通商品、2=批发、3=定制、4=虚拟、5=服务、6=订阅。注意参数名是驼峰 productType，写成 product_type 不会生效。
func ArchiveList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	currentPage := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)
	categoryId := uint(ctx.URLParamIntDefault("category_id", 0))
	moduleId := uint(ctx.URLParamIntDefault("module_id", 0))
	parentId := ctx.URLParamInt64Default("parent_id", 0)
	placeId := uint(ctx.URLParamIntDefault("place_id", 0))
	status := ctx.URLParamDefault("status", "ok") // 支持 draft:草稿, ok:正式文档, plan:待发布文档
	sort := ctx.URLParamDefault("sort", "id")
	flag := ctx.URLParam("flag")
	productType := ctx.URLParamIntDefault("productType", 0)
	exact := ctx.URLParamBoolDefault("exact", false)
	order := strings.ToLower(ctx.URLParamDefault("order", "desc"))
	if order != "asc" {
		order = "desc"
	}
	if sort == "" {
		sort = "id"
	}
	sort = "archives." + sort
	orderBy := provider.ParseOrderBy(sort+" "+order, "archives")
	// 回收站
	recycle, _ := ctx.URLParamBool("recycle")
	if recycle {
		status = "delete"
	}
	// 采集的
	collect, _ := ctx.URLParamBool("collect")
	if currentPage < 1 {
		currentPage = 1
	}

	var archives []*model.ArchiveDraft

	var ops func(tx *gorm.DB) *gorm.DB

	var dbTable = func(tx *gorm.DB) *gorm.DB {
		if status == "ok" {
			tx = tx.Table(dialect.Q(tx, "`archives` as archives")).Select("*, 1 as status")
		} else {
			tx = tx.Table(dialect.Q(tx, "`archive_drafts` as archives"))
		}
		return tx
	}

	offset := (currentPage - 1) * pageSize
	if collect {
		ops = func(tx *gorm.DB) *gorm.DB {
			return tx.Where(dialect.Q(tx, "`origin_url` != ''")).Order(dialect.RandOrder(tx, orderBy))
		}
	} else {
		// 必须传递分类
		var paramIds []int64
		arcId := ctx.URLParam("id")
		if arcId != "" {
			tmpIds := strings.Split(arcId, ",")
			for _, v := range tmpIds {
				tmpId, _ := strconv.ParseInt(v, 10, 64)
				if tmpId > 0 {
					paramIds = append(paramIds, tmpId)
				}
			}
		}
		title := ctx.URLParam("title")
		ops = func(tx *gorm.DB) *gorm.DB {
			if categoryId > 0 {
				subIds := currentSite.GetSubCategoryIds(categoryId, nil)
				subIds = append(subIds, categoryId)
				if currentSite.Content.MultiCategory == 1 {
					tx = tx.Joins("INNER JOIN archive_categories ON archives.id = archive_categories.archive_id and archive_categories.category_id IN (?)", subIds)
				} else {
					if len(subIds) == 1 {
						tx = tx.Where(dialect.Q(tx, "`category_id` = ?"), subIds[0])
					} else {
						tx = tx.Where(dialect.Q(tx, "`category_id` IN(?)"), subIds)
					}
				}
			} else {
				tx = archiveListModuleScope(tx, moduleId, status)
			}
			if parentId > 0 {
				tx = tx.Where(dialect.Q(tx, "`parent_id` = ?"), parentId)
			}
			if placeId > 0 {
				tx = tx.Where(dialect.Q(tx, "`place_id` = ?"), placeId)
			}
			if productType > 0 {
				// product_type 3.8.0 起只在 archive_products 上（archives 的列已删）。
				// 用 LEFT JOIN + IFNULL 而不是 INNER：侧表只给"配过属性"的商品建行，
				// 普通商品（product_type=1 且其余全默认）没有行，INNER JOIN 会把它筛没。
				// 这里的外层表已被 alias 成 archives（正式稿/草稿两条路径共用），
				// 所以关联条件写 archives.id 对两边都成立。
				tx = tx.Joins("LEFT JOIN archive_products ON archive_products.archive_id = archives.id").
					Where("COALESCE(archive_products.product_type, 1) = ?", productType)
			}
			if status == "delete" {
				tx = tx.Where(dialect.Q(tx, "`status` = ?"), config.ContentStatusDelete)
			} else if status == "draft" {
				tx = tx.Where(dialect.Q(tx, "`status` = ?"), config.ContentStatusDraft)
			} else if status == "ok" {
				// nothing to do
			} else if status == "plan" {
				tx = tx.Where(dialect.Q(tx, "`status` = ?"), config.ContentStatusPlan)
			}
			if flag != "" {
				tx = tx.Joins("INNER JOIN archive_flags ON archives.id = archive_flags.archive_id and archive_flags.flag = ?", flag)
			}
			if len(paramIds) > 0 {
				tx = tx.Where("archives.id IN (?)", paramIds)
			}
			if title != "" {
				// 如果文章数量达到500万，则只能匹配开头，否则就模糊搜索
				var allArchives int64
				if status == "ok" {
					allArchives = currentSite.GetExplainCount("SELECT id FROM archives")
				} else {
					allArchives = currentSite.GetExplainCount("SELECT id FROM archive_drafts")
				}
				if allArchives > 5000000 {
					tx = tx.Where(dialect.Like(tx, "`title` like ?"), title+"%")
				} else {
					tx = tx.Where(dialect.Like(tx, "`title` like ?"), "%"+title+"%")
				}
			}
			tx = tx.Order(dialect.RandOrder(tx, orderBy))
			return tx
		}
	}
	builder := dbTable(ops(currentSite.DB))

	builder = dbTable(builder)

	var total int64
	if exact == false {
		sqlCount := currentSite.DB.ToSQL(func(tx *gorm.DB) *gorm.DB {
			tx = dbTable(ops(tx))
			return tx.Find(&[]*model.Archive{})
		})
		total = currentSite.GetExplainCount(sqlCount)
		if total < 100000 {
			builder.Count(&total)
			exact = true
		}
	} else {
		builder.Count(&total)
	}
	// 先查询ID
	var archiveIds []uint
	builder.Limit(pageSize).Offset(offset).Select("archives.id").Pluck("id", &archiveIds)
	if len(archiveIds) > 0 {
		dbTable(currentSite.DB).Where("id IN (?)", archiveIds).Order(dialect.RandOrder(currentSite.DB, orderBy)).Find(&archives)
		for i := range archives {
			archives[i].GetThumb(currentSite.PluginStorage.StorageUrl, currentSite.GetDefaultThumb(int(archives[i].Id)))
			archives[i].Link = currentSite.GetUrl("archive", archives[i], 0)
			if archives[i].Status != config.ContentStatusOK {
				// 未发布草稿的预览链接带签名令牌；前台预览页校验通过才允许读取草稿。
				archives[i].Link = currentSite.BuildArchivePreviewLink(archives[i].Link, archives[i].Id, archives[i].UrlToken)
			}
		}
	}

	//读取列表的分类
	categories := currentSite.GetCacheCategories()
	for i := range categories {
		categories[i].Link = currentSite.GetUrl("category", categories[i], 0)
	}
	// 模型
	modules := currentSite.GetCacheModules()
	for i, v := range archives {
		if currentSite.Content.MultiCategory == 1 {
			var catIds []uint
			currentSite.DB.Model(&model.ArchiveCategory{}).Where(dialect.Q(currentSite.DB, "`archive_id` = ?"), v.Id).Pluck("category_id", &catIds)
			for _, catId := range catIds {
				for _, cat := range categories {
					if cat.Id == catId {
						title := cat.Title
						if cat.Status != config.ContentStatusOK {
							title += ctx.Tr("(Hide)")
						}
						archives[i].CategoryTitles = append(archives[i].CategoryTitles, title)
					}
				}
			}
			archives[i].CategoryIds = catIds
		} else if v.CategoryId > 0 {
			for _, c := range categories {
				if c.Id == v.CategoryId {
					title := c.Title
					if c.Status != config.ContentStatusOK {
						title += ctx.Tr("(Hide)")
					}
					archives[i].CategoryTitles = []string{title}
					break
				}
			}
			archives[i].CategoryIds = []uint{archives[i].CategoryId}
		}
		for _, c := range modules {
			if c.Id == v.ModuleId {
				archives[i].ModuleName = c.Name
			}
		}
	}
	// 读取flags
	if len(archiveIds) > 0 {
		var flags []*model.ArchiveFlags
		currentSite.DB.Model(&model.ArchiveFlag{}).Where(dialect.Q(currentSite.DB, "`archive_id` IN (?)"), archiveIds).Select("archive_id", dialect.Of(currentSite.DB).GroupConcat(dialect.Of(currentSite.DB).QuoteIdent("flag"), ",")+" as flags").Group("archive_id").Scan(&flags)
		for i := range archives {
			for _, f := range flags {
				if f.ArchiveId == archives[i].Id {
					archives[i].Flag = f.Flags
					break
				}
			}
		}
	}

	// 空结果必须返回 []，否则前端会因 data:null 抛错并保留旧 total。
	archives = ensureNonNilArchives(archives)

	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": total,
		"exact": exact,
		"data":  archives,
	})
}

// QuickImportArchive 通过上传的 zip/xlsx 文件批量导入文档。
func QuickImportArchive(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	// 需要导入的文件，zip/xlsx 文件
	file, info, err := ctx.FormFile("file")
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	defer file.Close()

	var req request.QuickImportArchiveRequest
	if err = ctx.ReadForm(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	w2 := provider.GetWebsite(currentSite.Id)
	// 增加支持分片上传
	if req.Chunks > 0 {
		// 使用了分片上传
		tmpFile, err := w2.UploadByChunks(file, req.Md5, req.Chunk, req.Chunks)

		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		if tmpFile == nil {
			// 表示分片上传，不需要返回结果
			ctx.JSON(iris.Map{
				"code": config.StatusOK,
				"msg":  "",
			})
			return
		}
		stat, err := tmpFile.Stat()
		if err != nil {
			func() {
				tmpName := tmpFile.Name()
				_ = tmpFile.Close()
				_ = os.Remove(tmpName)
			}()
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}

		tmpFile.Seek(0, 0)
		req.Size = stat.Size()

		quickImport, err := w2.NewQuickImportArchive(&req)
		if err != nil {
			func() {
				tmpName := tmpFile.Name()
				_ = tmpFile.Close()
				_ = os.Remove(tmpName)
			}()

			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		go func() {
			tmpName := tmpFile.Name()
			_ = quickImport.Start(tmpFile)

			time.Sleep(2 * time.Second)
			_ = os.Remove(tmpName)
		}()

	} else {
		req.FileName = info.Filename
		req.Size = info.Size

		quickImport, err := w2.NewQuickImportArchive(&req)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		go quickImport.Start(file)
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("ImportArchiveFileLog", req.FileName))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("FileUploadCompleted"),
		"data": iris.Map{
			"status": "success",
			"file":   req.FileName,
		},
	})
}

// GetQuickImportArchiveStatus 查询批量导入文档任务的进度状态。
func GetQuickImportArchiveStatus(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	w2 := provider.GetWebsite(currentSite.Id)
	status := w2.GetQuickImportStatus()

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": status,
	})
}

// GetQuickImportExcelTemplate 生成批量导入文档时使用的 Excel 模板。
func GetQuickImportExcelTemplate(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.ImportExcelTemplateRequest
	err := ctx.ReadJSON(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  "category_id is required",
		})
		return
	}
	category := currentSite.GetCategoryFromCache(req.CategoryId)
	if category == nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  "category is empty",
		})
		return
	}
	module := currentSite.GetModuleFromCache(category.ModuleId)
	if module == nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  "module is empty",
		})
		return
	}
	// 开始生成 Excel 模板
	// 主表字段 id, parent_id, seo_title, url_token,logo,images, keywords, description, user_id, price, stock, read_level, password, sort, origin_url, origin_title
	type Item struct {
		Field string
		Value string
	}
	var fields = []Item{
		{Field: "title", Value: "示例标题"},
		{Field: "content", Value: "示例内容"},
		{Field: "seo_title", Value: "示例SEO标题"},
		// 示例值用 example.com 而不是官网图片：这份 Excel 是给客户下载编辑的，
		// 里面带官方图片地址等于把品牌印在客户的导入模板上。
		{Field: "logo", Value: "https://www.example.com/logo.png"},
		{Field: "keywords", Value: "示例关键词"},
		{Field: "description", Value: "示例介绍"},
		{Field: "price", Value: "9980"},
		{Field: "stock", Value: "9999"},
	}
	if module.Fields != nil {
		for _, field := range module.Fields {
			fields = append(fields, Item{
				Field: field.FieldName,
				Value: field.Name,
			})
		}
	}
	// 生成Excel
	f := excelize.NewFile()
	defer func() {
		_ = f.Close()
	}()
	// 26个字母
	colLetters := []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K", "L", "M", "N", "O", "P", "Q", "R", "S", "T", "U", "V", "W", "X", "Y", "Z"}
	for i, field := range fields {
		_ = f.SetCellValue("Sheet1", colLetters[i]+"1", field.Field)
		_ = f.SetCellValue("Sheet1", colLetters[i]+"2", field.Value)
	}
	// 输出文件
	buf, err := f.WriteToBuffer()
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	destName := "import-template.xlsx"
	ctx.ResponseWriter().Header().Set(context.ContentDispositionHeaderKey, context.MakeDisposition(destName))

	_, _ = ctx.Write(buf.Bytes())
}

// ArchiveDetail 查询单个文档的详情，含正文、自定义字段、关联文档与标签。
//
// 参数说明：
//   - 查询参数 "id": 文档 ID，必填。
func ArchiveDetail(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	id := ctx.URLParamInt64Default("id", 0)

	archiveDraft, err := currentSite.GetArchiveDraftById(id)
	if err != nil {
		// 从草稿读取
		archive, err := currentSite.GetArchiveById(id)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		archiveDraft = &model.ArchiveDraft{
			Archive: *archive,
			Status:  config.ContentStatusOK,
		}
	} else if archiveDraft.Status != config.ContentStatusOK {
		// 草稿详情返回的预览链接必须带签名令牌，否则前台预览页会 404。
		archiveDraft.Link = currentSite.BuildArchivePreviewLink(archiveDraft.Link, archiveDraft.Id, archiveDraft.UrlToken)
	}
	// 读取分类
	if currentSite.Content.MultiCategory == 1 {
		var catIds []uint
		currentSite.DB.Model(&model.ArchiveCategory{}).Where(dialect.Q(currentSite.DB, "`archive_id` = ?"), archiveDraft.Id).Pluck("category_id", &catIds)
		archiveDraft.CategoryIds = catIds
	} else {
		archiveDraft.CategoryIds = []uint{archiveDraft.CategoryId}
	}
	// 读取flag
	archiveDraft.Flag = currentSite.GetArchiveFlags(archiveDraft.Id)

	// 读取data
	archiveDraft.ArchiveData, err = currentSite.GetArchiveDataById(archiveDraft.Id)
	// 读取 extraDat
	extras := currentSite.GetArchiveExtra(archiveDraft.ModuleId, archiveDraft.Id, false)
	archiveDraft.Extra = make(map[string]config.CustomField, len(extras))
	for i := range extras {
		archiveDraft.Extra[i] = *extras[i]
	}
	// 读取relation
	archiveDraft.Relations = currentSite.GetArchiveRelations(archiveDraft.Id)

	tags := currentSite.GetTagsByItemId(archiveDraft.Id)
	archiveDraft.Tags = tags
	// 读取options
	archiveDraft.Options, _ = currentSite.GetArchiveOptions(archiveDraft.Id)
	archiveDraft.Skus, _ = currentSite.GetArchiveSkus(archiveDraft.Id)
	for _, sku := range archiveDraft.Skus {
		for i, value := range sku.Values {
			if value.OptionTitle == "" {
				for _, option := range archiveDraft.Options {
					if option.Id == value.OptionId {
						sku.Values[i].OptionTitle = option.Title
						break
					}
				}
			}
		}
	}
	archiveDraft.WholesaleRules, _ = currentSite.GetArchiveWholesaleRules(archiveDraft.Id)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": archiveDraft,
	})
}

// shouldLintArchiveGeo 判断这次文章保存是否要做 GEO 发布检查。
//
// 抽成纯函数是为了让「站点开关默认关闭」这件事有行为级测试：
// 开关漏接或默认值写反，保存端点不会报错，只会静默不再弹（或一直弹）建议。
func shouldLintArchiveGeo(content *config.ContentConfig, draft bool, body string) bool {
	return !draft && strings.TrimSpace(body) != "" &&
		content != nil && content.GeoLintOpen == 1
}

// ArchiveDetailForm 新建或更新文档，含标题、正文与自定义字段。
func ArchiveDetailForm(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.Archive
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	// 检查是否有重名
	if !req.ForceSave {
		exists, err := currentSite.GetArchiveByTitle(req.Title)
		if err == nil && exists.Id != req.Id {
			exists.Link = currentSite.GetUrl("archive", exists, 0)
			// 做提示
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  ctx.Tr("ContentWithTheSameTitleAlreadyExists"),
				"data": exists,
			})
			return
		}
		// 再检查草稿
		exists2, err := currentSite.GetArchiveDraftByTitle(req.Title)
		if err == nil && exists2.Id != req.Id {
			exists.Link = currentSite.GetUrl("archive", exists, 0)
			// 做提示
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  ctx.Tr("ContentWithTheSameTitleAlreadyExists"),
				"data": exists,
			})
			return
		}
	}
	// 检查 fixed_link
	if req.FixedLink != nil && *req.FixedLink != "" {
		exists, err := currentSite.GetArchiveByFixedLink(*req.FixedLink)
		if err == nil && exists.Id != req.Id {
			// 做提示
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  ctx.Tr("TheSameFixedLinkAlreadyExists"),
			})
			return
		}
		// 再检查草稿
		exists2, err := currentSite.GetArchiveDraftByFixedLink(*req.FixedLink)
		if err == nil && exists2.Id != req.Id {
			// 做提示
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  ctx.Tr("TheSameFixedLinkAlreadyExists"),
			})
			return
		}
	}
	// 图片/标签/标记/关联文档的「清空」由「传空数组」表达（见 request.Archive 的指针语义），
	// 这里不再把「没传」翻译成 RemoveXxx —— 那样一次 PATCH 就会把没涉及的数据抹掉。
	if len(req.Flag) > 0 && req.Flags == nil {
		req.Flags = library.Ptr(strings.Split(req.Flag, ","))
	}
	// UpdateAll 决定「列表类字段」（skus/options/wholesale_rules）与扩展字段补默认值的行为：
	//   true  —— 全量覆盖。未传=零值的列表会被清空。这是**表单提交**的语义：
	//            前端提交整个表单，某个字段没出现在表单里就意味着用户清空了它。
	//   false —— PATCH 语义。只覆盖显式传入的字段，未传的一律保持库里的原值。
	//            这是 **AI/程序化调用**需要的语义：只想改标题，不该动其它字段。
	//
	// 用 Partial（反向开关）而非直接暴露 UpdateAll，是为了区分「调用方没传这个字段」
	// 与「调用方显式传了 false」——Go 的 bool 零值做不到，前端又不传该字段。
	// Partial 优先于调用方传的 update_all。
	//
	// 自 2026-10-29 起，标量字段一律由 request.Archive 的指针是否为 nil 判断，
	// UpdateAll 不再参与它们的取舍。
	if !req.Partial {
		req.UpdateAll = true
	}
	archive, err := currentSite.SaveArchive(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// GEO 发布检查：只警告、不拦截，随保存响应返回。
	//
	// 为什么放在保存之后而不是「发布」端点：后台的「保存」本身就带
	// 发布语义（status=ok），而发布状态端点也可能被批量/程序化调用，
	// 在那里跑会让每次列表操作都解析一遍正文。
	//
	// 草稿不检查：草稿允许半成品，每次中断保存都弹一次警告只会让人关掉提示。
	// 站点未开启 GEO 发布检查（默认关闭）也不检查：并非所有站点都需要这套建议，
	// 返回空切片而不是 nil，前端 geo_warnings 判断与开启时保持一致。
	//
	// 正文可能是 Markdown（markdown 编辑器站点），转换与渲染的判定都收在
	// LintArchiveGeoForEditor 里，这里不再自己判断格式 —— 否则加一个调用点
	// 就会漏一次转换，而漏了不会报错，只会静默错判成「没有小标题」。
	geoWarnings := make([]provider.GeoLintWarning, 0)
	if shouldLintArchiveGeo(currentSite.Content, req.Draft, req.Content) {
		geoWarnings = currentSite.LintArchiveGeoForEditor(archive.Title, req.Content, archive.UserId > 0)
	}
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 插入记录
				if req.Id == 0 {
					req.Id = archive.Id
					subArchive, err := subSite.SaveArchive(&req)
					if err == nil {
						// 同步成功，进行翻译
						if currentSite.MultiLanguage.AutoTranslate {
							// 文章的翻译，使用另一个接口
							// 读取 data
							archiveData, err := subSite.GetArchiveDataById(subArchive.Id)
							if err != nil {
								continue
							}
							transReq := &provider.AnqiTranslateTextRequest{
								Text: []string{
									subArchive.Title,       // 0
									subArchive.Description, // 1
									subArchive.Keywords,    // 2
									archiveData.Content,    // 3
								},
								Language:   currentSite.System.Language,
								ToLanguage: subSite.System.Language,
							}
							result, err := currentSite.AnqiTranslateString(transReq)
							if err != nil {
								continue
							}
							// 更新文档
							subArchive.Title = result.Text[0]
							subArchive.Description = result.Text[1]
							subArchive.Keywords = result.Text[2]
							subSite.DB.Save(subArchive)
							// 再保存内容
							archiveData.Content = result.Text[3]
							subSite.DB.Save(archiveData)
						}
					}
				} else {
					// 修改的话，就排除 title, content，description，keywords 字段
					tmpArchive, err := subSite.GetArchiveById(req.Id)
					if err == nil {
						tmpContent, err := subSite.GetArchiveDataById(req.Id)
						if err == nil {
							req.Content = tmpContent.Content
						}
						req.Title = tmpArchive.Title
						req.Description = library.Ptr(tmpArchive.Description)
						req.Keywords = library.Ptr(tmpArchive.Keywords)
						req.SeoTitle = library.Ptr(tmpArchive.SeoTitle)
					}
					_, _ = subSite.SaveArchive(&req)
				}
			}
		}
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("UpdateDocumentLog", archive.Id, archive.Title))
	currentSite.TriggerNewProductNotify(archive.Id)

	ctx.JSON(iris.Map{
		"code":         config.StatusOK,
		"msg":          ctx.Tr("DocumentUpdated"),
		"data":         archive,
		"geo_warnings": geoWarnings,
	})
}

// ArchiveRecover 从回收站恢复文档。
func ArchiveRecover(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ArchiveRecoverRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	archive, err := currentSite.GetArchiveDraftById(req.Id)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	err = currentSite.RecoverArchive(archive)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 同步更新
				subArchive, err := subSite.GetArchiveDraftById(req.Id)
				if err == nil {
					_ = subSite.RecoverArchive(subArchive)
				}
			}
		}
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("RestoreDocumentLog", archive.Id, archive.Title))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ArticleRestored"),
	})
}

// ArchiveRelease 发布指定的草稿文档。
func ArchiveRelease(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ArchiveRecoverRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	archive, err := currentSite.GetArchiveDraftById(req.Id)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	archive.CreatedTime = time.Now().Unix()
	if err := currentSite.PublishPlanArchive(archive); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.TriggerNewProductNotify(archive.Id)
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 同步更新
				subArchive, err := subSite.GetArchiveDraftById(req.Id)
				if err == nil {
					subSite.PublishPlanArchive(subArchive)
				}
			}
		}
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("PublishDocumentLog", archive.Id, archive.Title))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ArticlePublished"),
	})
}

// ArchiveDelete 删除文档：正式表的移到回收站；草稿/待发布文档也移到回收站；
// 已经进入回收站（status=99）的再次删除才是永久删除。
func ArchiveDelete(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ArchiveRecoverRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	// 没有 id 就没有删除目标。
	if !requirePositive(ctx, req.Id, "id") {
		return
	}
	// 正式表和草稿表都没命中时，不能回"文章已删除"。
	found := false
	archive, err := currentSite.GetArchiveById(req.Id)
	if err == nil {
		found = true
		// 文档在正式表，把它移到草稿箱
		err = currentSite.DeleteArchive(archive)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		// 如果开启了多语言，则自动同步文章,分类
		if currentSite.MultiLanguage.Open {
			for _, sub := range currentSite.MultiLanguage.SubSites {
				if sub.Id == currentSite.Id || sub.Id == 0 {
					continue
				}
				// 同步分类，先同步，再添加翻译计划
				subSite := provider.GetWebsite(sub.Id)
				if subSite != nil && subSite.Initialed {
					// 同步更新
					_ = subSite.DeleteArchive(archive)
				}
			}
		}

		currentSite.AddAdminLog(ctx, ctx.Tr("DeleteDocumentLog", archive.Id, archive.Title))
	} else {
		// 草稿表：回收站里的（status=99）再次删除 = 永久删除；
		// 草稿/待发布（status=0/2）的删除改为移入回收站（status=99），不再物理删除。
		archiveDraft, err := currentSite.GetArchiveDraftById(req.Id)
		if err == nil {
			found = true
			permanent := archiveDraft.Status == config.ContentStatusDelete
			if permanent {
				err = currentSite.DeleteArchiveDraft(archiveDraft)
			} else {
				var moved bool
				moved, err = currentSite.TrashArchiveDraft(archiveDraft)
				if err == nil && !moved {
					// 草稿已被并发发布/永久删除：不能当删除成功
					found = false
				}
			}
			if err != nil {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  err.Error(),
				})
				return
			}
			if found {
				// 如果开启了多语言，则自动同步文章,分类
				if currentSite.MultiLanguage.Open {
					for _, sub := range currentSite.MultiLanguage.SubSites {
						if sub.Id == currentSite.Id || sub.Id == 0 {
							continue
						}
						// 同步分类，先同步，再添加翻译计划
						subSite := provider.GetWebsite(sub.Id)
						if subSite != nil && subSite.Initialed {
							// 同步更新：与主站保持同一语义（入回收站或彻底删除）
							if permanent {
								_ = subSite.DeleteArchiveDraft(archiveDraft)
							} else if subDraft, subErr := subSite.GetArchiveDraftById(archiveDraft.Id); subErr == nil {
								_, _ = subSite.TrashArchiveDraft(subDraft)
							}
						}
					}
				}

				currentSite.AddAdminLog(ctx, ctx.Tr("DeleteDocumentLog", archiveDraft.Id, archiveDraft.Title))
			}
		}
	}

	if !requireFound(ctx, found) {
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ArticleDeleted"),
	})
}

// ArchiveDeleteImage 删除文档相册中的指定图片。
func ArchiveDeleteImage(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ArchiveImageDeleteRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	isReleased := false
	archiveDraft, err := currentSite.GetArchiveDraftById(req.Id)
	if err != nil {
		archive, err := currentSite.GetArchiveById(req.Id)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		isReleased = true
		archiveDraft = &model.ArchiveDraft{
			Archive: *archive,
			Status:  config.StatusOK,
		}
	}

	if len(archiveDraft.Images) > req.ImageIndex {
		archiveDraft.Images = append(archiveDraft.Images[:req.ImageIndex], archiveDraft.Images[req.ImageIndex+1:]...)
	} else {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("ImageDoesNotExist"),
		})
		return
	}

	if isReleased {
		currentSite.DB.Save(&archiveDraft.Archive)
	} else {
		currentSite.DB.Save(archiveDraft)
	}
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 同步更新
				if isReleased {
					subSite.DB.Model(&archiveDraft.Archive).UpdateColumn("images", archiveDraft.Images)
				} else {
					currentSite.DB.Model(archiveDraft).UpdateColumn("images", archiveDraft.Images)
				}
			}
		}
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("DeleteDocumentImageLog", archiveDraft.Id, archiveDraft.Title))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ArticleImagesHaveBeenDeleted"),
	})
}

// UpdateArchiveRecommend 批量修改文档的推荐标记属性。
func UpdateArchiveRecommend(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ArchiveFlagsRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	err := currentSite.UpdateArchiveRecommend(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 同步更新
				_ = subSite.UpdateArchiveRecommend(&req)
			}
		}
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("BatchUpdateDocumentFlagLog", req.Ids, req.Flag))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ArticleUpdated"),
	})
}

// UpdateArchiveStatus 批量修改文档的状态。
func UpdateArchiveStatus(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ArchiveStatusRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	err := currentSite.UpdateArchiveStatus(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 同步更新
				_ = subSite.UpdateArchiveStatus(&req)
			}
		}
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("BatchUpdateDocumentStatusLog", req.Ids, req.Status))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ArticleUpdated"),
	})
}

// UpdateArchiveTime 批量修改文档的时间。
func UpdateArchiveTime(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ArchivesTimeRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	err := currentSite.UpdateArchiveTime(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 同步更新
				_ = subSite.UpdateArchiveTime(&req)
			}
		}
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("BatchUpdateDocumentTimeLog", req.Ids, req.Time))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ArticleUpdated"),
	})
}

// UpdateArchiveReleasePlan 批量设置文档的定时发布计划。
func UpdateArchiveReleasePlan(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ArchivesPlanRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	err := currentSite.UpdateArchiveReleasePlan(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 同步更新
				_ = subSite.UpdateArchiveReleasePlan(&req)
			}
		}
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("BatchUpdateDocumentScheduledReleaseLog", req.Ids, req.DailyLimit))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ArticleUpdated"),
	})
}

// UpdateArchiveSort 修改文档的排序值。
func UpdateArchiveSort(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ArchiveSortRequest
	if !readJSONPayload(ctx, &req) {
		return
	}
	if !requirePositive(ctx, req.Id, "id") {
		return
	}

	err := currentSite.DB.Model(&model.Archive{}).Where("id = ?", req.Id).UpdateColumn("sort", req.Sort).Error
	err = currentSite.DB.Model(&model.ArchiveDraft{}).Where("id = ?", req.Id).UpdateColumn("sort", req.Sort).Error
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 同步更新
				subSite.DB.Model(&model.Archive{}).Where("id = ?", req.Id).UpdateColumn("sort", req.Sort)
				subSite.DB.Model(&model.ArchiveDraft{}).Where("id = ?", req.Id).UpdateColumn("sort", req.Sort)
			}
		}
	}
	// 删除列表缓存
	currentSite.Cache.CleanAll("archive-list")

	currentSite.AddAdminLog(ctx, ctx.Tr("UpdateDocumentCustomSortLog", req.Id, req.Sort))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("SortingUpdated"),
	})
}

// UpdateArchiveParent 批量修改文档的父级，用于多级文档结构。
func UpdateArchiveParent(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ArchivesParentRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	err := currentSite.UpdateArchiveParent(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 同步更新
				_ = subSite.UpdateArchiveParent(&req)
			}
		}
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("BatchUpdateDocumentParentLog", req.Ids, req.ParentId))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ArticleUpdated"),
	})
}

// UpdateArchiveCategory 批量修改文档所属的分类。
func UpdateArchiveCategory(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ArchiveCategoryRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	err := currentSite.UpdateArchiveCategory(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 同步更新
				_ = subSite.UpdateArchiveCategory(&req)
			}
		}
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("BatchUpdateDocumentCategoryLog", req.Ids, req.CategoryIds))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ArticleUpdated"),
	})
}

// UpdateArchiveTags 批量修改文档的标签。
func UpdateArchiveTags(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ArchivesTagRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	err := currentSite.UpdateArchiveTags(&req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 如果开启了多语言，则自动同步文章,分类
	if currentSite.MultiLanguage.Open {
		for _, sub := range currentSite.MultiLanguage.SubSites {
			if sub.Id == currentSite.Id || sub.Id == 0 {
				continue
			}
			// 同步分类，先同步，再添加翻译计划
			subSite := provider.GetWebsite(sub.Id)
			if subSite != nil && subSite.Initialed {
				// 同步更新
				_ = subSite.UpdateArchiveTags(&req)
			}
		}
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("BatchUpdateDocumentTagsLog", req.Ids, req.Tags))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ArticleUpdated"),
	})
}

// ArchiveFillImgAlt 全站回填图片 Alt：为所有文档正文里没有 alt 的图片
// 补充文档标题（保存新文档时的自动补全由内容设置 img_alt_auto 控制）。
// 只补空 alt，不覆盖已有值；处理完成自动清理相关页面缓存。
func ArchiveFillImgAlt(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	docs, imgs, err := currentSite.FillAllArchiveImgAlt()
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.AddAdminLog(ctx, ctx.Tr("FillArchiveImgAlt", docs, imgs))
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("FillArchiveImgAltLog", docs, imgs),
		"data": iris.Map{
			"docs": docs,
			"imgs": imgs,
		},
	})
}

// ensureNonNilArchives 保证空结果序列化为 [] 而不是 null。
//
// 前端 ProTable 在 total=0 且 data=null 时会求值 null.length，
// 抛 "Cannot read properties of null (reading 'length')"，
// 并且 total 不会从上一页的值更新为 0。
func ensureNonNilArchives(list []*model.ArchiveDraft) []*model.ArchiveDraft {
	if list == nil {
		return make([]*model.ArchiveDraft, 0)
	}
	return list
}
