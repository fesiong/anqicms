package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider/fulltext"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

func (w *Website) GetCategories(ops func(tx *gorm.DB) *gorm.DB, parentId uint, showType int) ([]*model.Category, error) {
	var categories []*model.Category
	err := ops(w.DB).Omit("content", "extra").Find(&categories).Error
	if err != nil {
		return nil, err
	}
	for i := range categories {
		categories[i].GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(categories[i].Id)))
		categories[i].Link = w.GetUrl("category", categories[i], 0)
	}
	if showType == config.CategoryShowTypeList {
		return categories, nil
	}
	categoryTree := NewCategoryTree(categories)

	if showType == config.CategoryShowTypeNode {
		categories = categoryTree.GetTreeNode(0, "")
	} else {
		categories = categoryTree.GetTree(parentId, "")
	}

	return categories, nil
}

func (w *Website) GetCategoryByTitle(title string) (*model.Category, error) {
	return w.GetCategoryByFunc(func(tx *gorm.DB) *gorm.DB {
		return tx.Where(dialect.Q(tx, "`title` = ?"), title)
	})
}

func (w *Website) GetCategoryById(id uint) (*model.Category, error) {
	return w.GetCategoryByFunc(func(tx *gorm.DB) *gorm.DB {
		return tx.Where(dialect.Q(tx, "`id` = ?"), id)
	})
}

func (w *Website) GetCategoryByUrlToken(urlToken string) (*model.Category, error) {
	if urlToken == "" {
		return nil, errors.New("empty token")
	}
	return w.GetCategoryByFunc(func(tx *gorm.DB) *gorm.DB {
		return tx.Where(dialect.Q(tx, "`url_token` = ?"), urlToken)
	})
}

func (w *Website) GetCategoryByFunc(ops func(tx *gorm.DB) *gorm.DB) (*model.Category, error) {
	var category model.Category
	err := ops(w.DB).Take(&category).Error
	if err != nil {
		return nil, err
	}
	category.GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(category.Id)))
	category.Link = w.GetUrl("category", &category, 0)

	return &category, nil
}

func (w *Website) SaveCategory(req *request.Category) (category *model.Category, err error) {
	newPost := false
	if req.Id > 0 {
		category, err = w.GetCategoryById(req.Id)
		if err != nil {
			// 传了 id 就是**更新**语义：目标不存在必须报错。
			//
			// 这里曾做成"不存在则新建一个并沿用 req.Id"，于是调用方（AI 或后台）
			// 传错 id 时会凭空造出一条指定主键的幽灵分类，回执还是 ok + 对象体——
			// 调用方以为改成功了某条已有数据（2026-10-27 实测：
			// content_manage category_update id=999999 直接建出了 id=999999 的空分类）。
			// 空分类会进前台导航与 sitemap，且没有标题，很难发现是从哪来的。
			//
			// 真需要"按指定 id 导入"的场景应走导入通道，不该复用更新入口。
			return nil, fmt.Errorf("分类不存在: id=%d", req.Id)
		}
	} else {
		category = &model.Category{
			Status: 1,
		}
		newPost = true
	}
	// ⚠️ 标量字段一律「指针非 nil 才写」：`if req.X > 0` / `req.X != ""` 会让
	// 0（隐藏分类、移到顶级、排序复位）与空串（清空 SEO 标题/模板）永远写不进去。
	// 护栏见 provider/archive_zero_guard_test.go。
	// 标题必填，空值永远不是合法写入值：UpdateAll 下漏传也不能把已有标题清空。
	if req.Title != "" {
		category.Title = req.Title
	}
	if req.SeoTitle != nil {
		category.SeoTitle = *req.SeoTitle
	}
	if req.Keywords != nil {
		category.Keywords = *req.Keywords
	}
	if req.Description != nil {
		category.Description = *req.Description
	}
	if req.UpdateAll || req.Type > 0 {
		category.Type = req.Type
	}
	if req.UpdateAll || req.ModuleId > 0 {
		category.ModuleId = req.ModuleId
	}
	if req.ParentId != nil {
		category.ParentId = *req.ParentId
	}
	if req.Sort != nil {
		category.Sort = *req.Sort
	}
	if req.Status != nil {
		category.Status = *req.Status
	}
	if req.Template != nil {
		category.Template = *req.Template
	}
	if req.DetailTemplate != nil {
		category.DetailTemplate = *req.DetailTemplate
	}
	if req.IsInherit != nil {
		category.IsInherit = *req.IsInherit
	}
	if req.Images != nil {
		category.Images = *req.Images
	}
	if req.Logo != nil {
		category.Logo = *req.Logo
	}
	if req.Extra != nil {
		category.Extra = req.Extra
	}
	// 自定义 JSON-LD：分类与单页（Type=3）共用 categories 表，一列覆盖两种页面。
	// 传空串表示恢复自动生成。
	if req.JsonLd != nil {
		category.JsonLd = *req.JsonLd
	}
	for i, v := range category.Images {
		category.Images[i] = strings.TrimPrefix(v, w.PluginStorage.StorageUrl)
	}
	if category.Logo != "" {
		category.Logo = strings.TrimPrefix(category.Logo, w.PluginStorage.StorageUrl)
	}
	//增加判断上级，强制类型与上级同步
	if category.ParentId > 0 {
		parent, err := w.GetCategoryById(category.ParentId)
		if err == nil {
			category.Type = parent.Type
			category.ModuleId = parent.ModuleId
		}
	}
	// 判断重复
	if req.UpdateAll || req.UrlToken != "" {
		req.UrlToken = library.ParseUrlToken(req.UrlToken)
		if !req.Force && len(req.UrlToken) > 0 {
			// 检查是否重复
			tmpCat, err := w.GetCategoryByUrlToken(req.UrlToken)
			if err == nil && tmpCat.Id != category.Id {
				return nil, errors.New("token duplication")
			}
		}

		if req.UrlToken == "" {
			req.UrlToken = library.GetPinyin(req.Title, w.Content.UrlTokenType == config.UrlTokenTypeSort)
		}
		if !req.Force {
			req.UrlToken = w.VerifyCategoryUrlToken(req.UrlToken, category.Id)
		}
		category.UrlToken = req.UrlToken
	}
	if category.ModuleId == 0 && category.Type == config.CategoryTypeArchive {
		modules := w.GetCacheModules()
		if len(modules) > 0 {
			category.ModuleId = modules[0].Id
		}
	}
	if category.Type == config.CategoryTypePage {
		category.ModuleId = 0
	}
	if req.Content != nil {
		// 将单个&nbsp;替换为空格
		content := library.ReplaceSingleSpace(*req.Content)
		category.Content = w.ReplaceContentUrl(content, false)
	}
	if category.Extra != nil {
		module := w.GetModuleFromCache(category.ModuleId)
		if module != nil && len(module.CategoryFields) > 0 {
			for _, field := range module.CategoryFields {
				if (field.Type == config.CustomFieldTypeImage || field.Type == config.CustomFieldTypeFile || field.Type == config.CustomFieldTypeEditor) &&
					category.Extra[field.FieldName] != nil {
					value, ok := category.Extra[field.FieldName].(string)
					if ok {
						category.Extra[field.FieldName] = w.ReplaceContentUrl(value, false)
					}
				}
				if field.Type == config.CustomFieldTypeImages {
					if val, ok := category.Extra[field.FieldName].([]interface{}); ok {
						for j, v2 := range val {
							v2s, _ := v2.(string)
							val[j] = w.ReplaceContentUrl(v2s, false)
						}
						category.Extra[field.FieldName] = val
					}
				} else if field.Type == config.CustomFieldTypeTexts && category.Extra[field.FieldName] != nil {
					// 条目可能带自己的 type：先校验，再规整后存 JSON。
					if err := w.ValidateCustomFieldTexts(category.Extra[field.FieldName], &field); err != nil {
						return nil, err
					}
					category.Extra[field.FieldName] = w.StringifyCustomFieldTexts(category.Extra[field.FieldName])
				} else if field.Type == config.CustomFieldTypeTimeline {
					// 存 json
					buf, _ := json.Marshal(category.Extra[field.FieldName])
					category.Extra[field.FieldName] = string(buf)
				}
			}
		}
	}
	baseHost := ""
	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	urls, err := url.Parse(frontUrl)
	if err == nil {
		baseHost = urls.Host
	}
	autoAddImage := false
	//提取描述
	if category.Description == "" {
		tmpContent := category.Content
		if w.Content.Editor == "markdown" {
			tmpContent = library.MarkdownToHTML(tmpContent)
		}
		category.Description = library.ParseDescription(strings.ReplaceAll(CleanTagsAndSpaces(tmpContent), "\n", " "), 250)
	}
	//提取缩略图
	if len(category.Logo) == 0 {
		re, _ := regexp.Compile(`(?i)<img.*?src="(.+?)".*?>`)
		match := re.FindStringSubmatch(category.Content)
		if len(match) > 1 {
			//提取缩略图
			category.Logo = match[1]
			autoAddImage = true
		} else {
			// 匹配Markdown ![新的图片](http://xxx/xxx.webp)
			re, _ = regexp.Compile(`!\[([^]]*)\]\(([^)]+)\)`)
			match = re.FindStringSubmatch(category.Content)
			if len(match) > 2 {
				category.Logo = match[2]
				autoAddImage = true
			}
		}
	}
	// 过滤外链
	if w.Content.FilterOutlink == 1 || w.Content.FilterOutlink == 2 {
		re, _ := regexp.Compile(`(?i)<a.*?href="(.+?)".*?>(.*?)</a>`)
		category.Content = re.ReplaceAllStringFunc(category.Content, func(s string) string {
			match := re.FindStringSubmatch(s)
			if len(match) < 3 {
				return s
			}
			aUrl, err2 := url.Parse(match[1])
			if err2 == nil {
				if aUrl.Host != "" && aUrl.Host != baseHost {
					//过滤外链
					if w.Content.FilterOutlink == 1 {
						return match[2]
					} else if !strings.Contains(match[0], "nofollow") {
						newUrl := match[1] + `" rel="nofollow`
						s = strings.Replace(s, match[1], newUrl, 1)
					}
				}
			}
			return s
		})
		// 匹配Markdown [link](url)
		// 由于不支持零宽断言，因此匹配所有
		re, _ = regexp.Compile(`!?\[([^]]*)\]\(([^)]+)\)`)
		category.Content = re.ReplaceAllStringFunc(category.Content, func(s string) string {
			// 过滤掉 ! 开头的
			if strings.HasPrefix(s, "!") {
				return s
			}
			match := re.FindStringSubmatch(s)
			if len(match) < 3 {
				return s
			}
			aUrl, err2 := url.Parse(match[2])
			if err2 == nil {
				if aUrl.Host != "" && aUrl.Host != baseHost {
					//过滤外链
					if w.Content.FilterOutlink == 1 {
						return match[1]
					}
					// 添加 nofollow 不在这里处理，因为md不支持
				}
			}
			return s
		})
	}

	err = category.Save(w.DB)
	if err != nil {
		return
	}
	//检查有多少个material
	var materialIds []uint
	re, _ := regexp.Compile(`(?i)<div.*?data-material="(\d+)".*?>`)
	matches := re.FindAllStringSubmatch(category.Content, -1)
	if len(matches) > 0 {
		for _, match := range matches {
			//记录material
			materialId, _ := strconv.Atoi(match[1])
			if materialId > 0 {
				materialIds = append(materialIds, uint(materialId))
			}
		}
	}
	go w.LogMaterialData(materialIds, "category", int64(category.Id))
	// 自动提取远程图片改成保存后处理
	if w.Content.RemoteDownload == 1 {
		hasChangeImg := false
		re, _ = regexp.Compile(`(?i)<img.*?src="(.+?)".*?>`)
		category.Content = re.ReplaceAllStringFunc(category.Content, func(s string) string {
			match := re.FindStringSubmatch(s)
			if len(match) < 2 {
				return s
			}
			imgUrl, err2 := url.Parse(match[1])
			if err2 == nil {
				if imgUrl.Host != "" && imgUrl.Host != baseHost && !strings.HasPrefix(match[1], w.PluginStorage.StorageUrl) {
					//外链
					attachment, err2 := w.DownloadRemoteImage(match[1], "", 0, "")
					if err2 == nil {
						// 下载完成
						hasChangeImg = true
						s = strings.Replace(s, match[1], attachment.Logo, 1)
					}
				}
			}
			return s
		})
		// 匹配Markdown ![新的图片](http://xxx/xxx.webp)
		re, _ = regexp.Compile(`!\[([^]]*)\]\(([^)]+)\)`)
		category.Content = re.ReplaceAllStringFunc(category.Content, func(s string) string {
			match := re.FindStringSubmatch(s)
			if len(match) < 3 {
				return s
			}
			imgUrl, err2 := url.Parse(match[2])
			if err2 == nil {
				if imgUrl.Host != "" && imgUrl.Host != baseHost && !strings.HasPrefix(match[2], w.PluginStorage.StorageUrl) {
					//外链
					attachment, err2 := w.DownloadRemoteImage(match[2], "", 0, "")
					if err2 == nil {
						// 下载完成
						hasChangeImg = true
						s = strings.Replace(s, match[2], attachment.Logo, 1)
					}
				}
			}
			return s
		})
		if hasChangeImg {
			w.DB.Model(category).UpdateColumn("content", category.Content)
			// 更新data
			if autoAddImage {
				//提取缩略图
				re, _ = regexp.Compile(`(?i)<img.*?src="(.+?)".*?>`)
				match := re.FindStringSubmatch(category.Content)
				if len(match) > 1 {
					category.Logo = match[1]
				} else {
					// 匹配Markdown ![新的图片](http://xxx/xxx.webp)
					re, _ = regexp.Compile(`!\[([^]]*)\]\(([^)]+)\)`)
					match = re.FindStringSubmatch(category.Content)
					if len(match) > 2 {
						category.Logo = match[2]
					}
				}
				w.DB.Model(category).UpdateColumn("logo", category.Logo)
			}
		}
	}
	// 如果隐藏的分类有下级，则下级也隐藏
	if category.Status == config.ContentStatusDraft {
		w.DB.Model(&model.Category{}).Where(dialect.Q(w.DB, "`parent_id` = ?"), category.Id).UpdateColumn("status", config.ContentStatusDraft)
	} else if category.Status == config.ContentStatusOK && category.ParentId > 0 {
		w.DB.Model(&model.Category{}).Where(dialect.Q(w.DB, "`id` = ?"), category.ParentId).UpdateColumn("status", config.ContentStatusOK)
	}

	if newPost && category.Status == config.ContentStatusOK {
		link := w.GetUrl("category", category, 0)
		go func() {
			w.PushArchives([]string{link})
			if w.PluginSitemap.AutoBuild == 1 {
				_ = w.AddonSitemap("category", link, time.Unix(category.UpdatedTime, 0).Format("2006-01-02"), category)
			}
		}()
	}
	// 栏目变化 → 标脏：新增走增量追加，改名/改地址/删除只能靠全量重建纠正
	// （增量路径没有「逐条删除」的能力）。
	w.MarkSitemapDirty()
	if w.PluginFulltext.UseCategory {
		w.AddFulltextIndex(fulltext.TinyArchive{
			Id:          int64(category.Id),
			Type:        fulltext.CategoryType,
			ModuleId:    category.ModuleId,
			Title:       category.Title,
			Keywords:    category.Keywords,
			Description: category.Description,
			Content:     category.Content,
		})
		w.FlushIndex()
	}
	category.GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(category.Id)))
	w.DeleteCacheCategories()
	w.DeleteCacheIndex()

	return
}

// GetCategoryTemplate 获取分类模板，如果检测到不继承，则停止获取
func (w *Website) GetCategoryTemplate(category *model.Category) *response.CategoryTemplate {
	if category == nil {
		return nil
	}

	if category.Template != "" || category.DetailTemplate != "" {
		return &response.CategoryTemplate{
			Template:       category.Template,
			DetailTemplate: category.DetailTemplate,
		}
	}

	//查找上级
	if category.ParentId > 0 {
		parent := w.GetCategoryFromCache(category.ParentId)
		if parent != nil {
			// 如果上级存在模板，并且选择不继承，从这里阻止
			if parent.Template != "" && parent.IsInherit == 0 {
				return nil
			}
		}
		return w.GetCategoryTemplate(parent)
	}

	//不存在，则返回空
	return nil
}

func (w *Website) GetParentCategories(parentId uint) []*model.Category {
	var categories []*model.Category
	if parentId == 0 {
		return nil
	}
	for {
		category := w.GetCategoryFromCache(parentId)
		if category == nil {
			break
		}
		if category.Link == "" {
			category.Link = w.GetUrl("category", category, 0)
		}
		categories = append(categories, category)
		parentId = category.ParentId
	}
	// 将 categories 翻转
	for i, j := 0, len(categories)-1; i < j; i, j = i+1, j-1 {
		categories[i], categories[j] = categories[j], categories[i]
	}

	return categories
}

func (w *Website) GetTopCategoryId(categoryId uint) uint {
	if categoryId == 0 {
		return 0
	}
	for {
		category := w.GetCategoryFromCache(categoryId)
		if category == nil {
			break
		}
		if category.ParentId == 0 {
			break
		}
		categoryId = category.ParentId
	}

	return categoryId
}

func (w *Website) DeleteCacheCategories() {
	w.Cache.Delete("categories")
}

func (w *Website) GetCacheCategories() []*model.Category {
	if w.DB == nil {
		return nil
	}
	var categories []*model.Category
	// 快路径：缓存命中直接返回，不拿锁。
	// Cache.Get 自身用 RWMutex 保护（library/memoryCache.go），并发安全；
	// 原实现把整个函数包在包级 mu 里，而模板每个页面都会渲染导航/面包屑，
	// 于是所有请求在这把锁上串行 —— 压测里 68% 的 futex 时间来自这里。
	if err := w.Cache.Get("categories", &categories); err == nil && len(categories) > 0 {
		return categories
	}

	// 慢路径：加锁只为防缓存击穿（多个请求同时查库），并双重检查。
	mu.Lock()
	defer mu.Unlock()
	if err := w.Cache.Get("categories", &categories); err == nil && len(categories) > 0 {
		return categories
	}

	err := w.DB.Model(model.Category{}).Order("sort asc").Find(&categories).Error
	if err != nil {
		return nil
	}
	for i := range categories {
		categories[i].GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(categories[i].Id)))
	}
	categoryTree := NewCategoryTree(categories)
	categories = categoryTree.GetTree(0, "")

	if len(categories) > 0 {
		_ = w.Cache.Set("categories", categories, 0)
	}

	return categories
}

func (w *Website) GetCacheCategoriesByIds(ids []uint) []*model.Category {
	categories := w.GetCacheCategories()
	var tmpCategories = make([]*model.Category, 0, len(ids))
	for _, category := range categories {
		link := category.Link
		if link == "" {
			link = w.GetUrl("category", category, 0)
		}
		for _, id := range ids {
			if category.Id == id {
				// 值拷贝：缓存对象是多个请求共享的，去锁后并发写 Link 会产生数据竞争。
				item := *category
				item.Link = link
				tmpCategories = append(tmpCategories, &item)
			}
		}
	}

	return tmpCategories
}

// GetSubCategoryIds 获取分类的子分类
func (w *Website) GetSubCategoryIds(categoryId uint, categories []*model.Category) []uint {
	var subIds []uint
	if categories == nil {
		categories = w.GetCacheCategories()
	}

	for i := range categories {
		if categories[i].Status != config.ContentStatusOK {
			continue
		}
		if categories[i].ParentId == categoryId {
			subIds = append(subIds, categories[i].Id)
			subIds = append(subIds, w.GetSubCategoryIds(categories[i].Id, categories)...)
		}
	}

	return subIds
}

func (w *Website) GetCategoryFromCache(categoryId uint) *model.Category {
	if categoryId == 0 {
		return nil
	}
	categories := w.GetCacheCategories()
	for i := range categories {
		if categories[i].Id == categoryId {
			return categories[i]
		}
	}

	return nil
}

func (w *Website) GetCategoryFromCacheByToken(urlToken string, parents ...*model.Category) *model.Category {
	categories := w.GetCacheCategories()
	var parent *model.Category
	if len(parents) > 0 {
		parent = parents[0]
	}
	if parent != nil {
		for i := range categories {
			if categories[i].UrlToken == urlToken && parent.Id == categories[i].ParentId {
				return categories[i]
			}
		}
	} else {
		for i := range categories {
			if categories[i].Link == "" {
				categories[i].Link = w.GetUrl("category", categories[i], 0)
			}
			if categories[i].UrlToken == urlToken {
				return categories[i]
			}
		}
	}

	return nil
}

func (w *Website) GetCategoriesFromCache(moduleId, parentId uint, pageType int, all bool) []*model.Category {
	categories := w.GetCacheCategories()
	var tmpCategories = make([]*model.Category, 0, len(categories))
	for i := range categories {
		if categories[i].Status != config.ContentStatusOK {
			// 跳过隐藏的分类
			continue
		}
		if categories[i].Type != uint(pageType) {
			continue
		}
		if parentId == 0 && moduleId > 0 && pageType != config.CategoryTypePage {
			if categories[i].ModuleId != moduleId {
				continue
			}
		}
		if all || categories[i].ParentId == parentId {
			if categories[i].Link == "" {
				categories[i].Link = w.GetUrl("category", categories[i], 0)
			}
			tmpCategories = append(tmpCategories, categories[i])
		}
	}

	return tmpCategories
}

func (w *Website) VerifyCategoryUrlToken(urlToken string, id uint) string {
	index := 0
	// 防止超出长度
	if len(urlToken) > 150 {
		urlToken = urlToken[:150]
	}
	urlToken = strings.ToLower(urlToken)
	for {
		tmpToken := urlToken
		if index > 0 {
			tmpToken = urlToken + "-" + strconv.Itoa(index)
		}
		// 判断分类
		tmpCat, err := w.GetCategoryByUrlToken(tmpToken)
		if err == nil && tmpCat.Id != id {
			index++
			continue
		}
		// 判断archive
		_, err = w.GetArchiveByUrlToken(tmpToken)
		if err == nil {
			index++
			continue
		}
		urlToken = tmpToken
		break
	}

	return urlToken
}

func (w *Website) UpdateCategoryArchiveCounts() {
	var categories []*model.Category
	w.DB.Model(model.Category{}).Find(&categories)
	for _, category := range categories {
		w.UpdateCategoryArchiveCount(category.Id)
	}
}

func (w *Website) UpdateCategoryArchiveCount(categoryId uint) {
	var archiveCount int64
	// 同时计算子分类文章数量
	var subIds = w.GetSubCategoryIds(categoryId, nil)
	subIds = append(subIds, categoryId)
	if w.Content.MultiCategory == 1 {
		w.DB.Model(&model.ArchiveCategory{}).Joins("JOIN archives ON archives.id = archive_categories.archive_id").Where("archive_categories.category_id in (?)", subIds).Count(&archiveCount)
	} else {
		w.DB.Model(&model.Archive{}).Where("category_id in (?)", subIds).Count(&archiveCount)
	}
	w.DB.Model(&model.Category{}).Where("id = ?", categoryId).UpdateColumn("archive_count", archiveCount)
}
