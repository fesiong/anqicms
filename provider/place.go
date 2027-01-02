package provider

import (
	"encoding/json"
	"errors"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

func (w *Website) GetPlaces(ops func(tx *gorm.DB) *gorm.DB, parentId uint, showType int) ([]*model.Place, error) {
	var places []*model.Place
	// 列表/树展示不读正文、自定义字段与互链名单大字段；排序固定 sort asc, id desc 保证稳定。
	err := ops(w.DB).Order("sort asc, id desc").Omit("content", "extra", "siblings_json").Find(&places).Error
	if err != nil {
		return nil, err
	}
	for i := range places {
		places[i].GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(places[i].Id)))
		places[i].Link = w.GetUrl("place", places[i], 0)
	}
	if showType == config.CategoryShowTypeList {
		return places, nil
	}
	placeTree := NewPlaceTree(places)

	if showType == config.CategoryShowTypeNode {
		places = placeTree.GetTreeNode(0, "")
	} else {
		places = placeTree.GetTree(parentId, "")
	}

	return places, nil
}

// placeListPageDefaultSize 是分页列表的默认每页条数。
const placeListPageDefaultSize = 20

// placeListPageMaxSize 是分页列表每页条数的硬上限。
const placeListPageMaxSize = 100

// placeListExactCountThreshold 是分站列表自动回退精确计数估算值的阈值（与 archive 列表一致：< 100000）。
const placeListExactCountThreshold int64 = 100000

// decidePlaceListCount 根据 EXPLAIN 估算值与请求的 exact 标志决定 total 的取值方式。
//
// 口径与 archive 列表一致：
//   - 请求 exact=true：直接精确 COUNT；
//   - 请求 exact=false 且估算值 < 10 万：自动改为精确 COUNT，并返回 exact=true；
//   - 请求 exact=false 且估算值 >= 10 万：直接采用估算值，exact=false。
//
// 抽成纯函数便于单测边界，不依赖超大表。
func decidePlaceListCount(estimated int64, requestedExact bool) (total int64, needExactCount bool, exactOut bool) {
	if requestedExact {
		return 0, true, true
	}
	if estimated < placeListExactCountThreshold {
		return 0, true, true
	}
	return estimated, false, false
}

// ListPlacesPage 按过滤条件分页查询分站（精确总数版，保留给既有调用方/测试）。
//
// 与 GetPlaces 的区别：不构建树，先 COUNT 再 LIMIT/OFFSET；排序固定
// `sort asc, id desc` 保证翻页稳定；只取展示所需列，不加载 content/extra/siblings_json。
//
// 参数归一化：page < 1 按 1 处理；pageSize < 1 按默认 20，> 100 截断到 100。
// 返回的切片永不为 nil（空结果返回空切片，序列化为 [] 而非 null）；
// total 为满足过滤条件的总行数，与列表查询使用同一套 Where 条件。
func (w *Website) ListPlacesPage(ops func(tx *gorm.DB) *gorm.DB, page, pageSize int) ([]*model.Place, int64, error) {
	places, total, _, err := w.ListPlacesPageWithCount(ops, page, pageSize, true, nil)
	return places, total, err
}

// ListPlacesPageWithCount 按 archive 列表口径分页查询分站，并区分预估计数与精确计数。
//
//   - exact=true：直接精确 COUNT，exactOut=true；
//   - exact=false：先用 EXPLAIN 估算满足条件的行数（带筛选条件时用参数化
//     GetExplainCountParams，无筛选时用 GetExplainCount 固定 SQL）；估算值 < 10 万
//     自动改为精确 COUNT 并返回 exactOut=true，否则返回估算值 exactOut=false。
//
// tableRowsEstimate 可选：调用方本请求内已估算过 places 表总行数时复用，避免重复全表估算。
// 返回的 places 切片永不为 nil；列表查询仍只取展示列（Omit content/extra/siblings_json）。
func (w *Website) ListPlacesPageWithCount(ops func(tx *gorm.DB) *gorm.DB, page, pageSize int, exact bool, tableRowsEstimate func() int64) ([]*model.Place, int64, bool, error) {
	return w.listPlacesPageWithCount(ops, page, pageSize, exact, tableRowsEstimate, w.GetExplainCountParams)
}

// listPlacesPageWithCount 是 ListPlacesPageWithCount 的可注入估算实现：estimateFn 独立出来
// 便于单测验证「估算值 >= 10 万不回退 Count」等分支，避免测试依赖超大表。
func (w *Website) listPlacesPageWithCount(ops func(tx *gorm.DB) *gorm.DB, page, pageSize int, exact bool,
	tableRowsEstimate func() int64, estimateFn func(string, ...interface{}) int64) ([]*model.Place, int64, bool, error) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = placeListPageDefaultSize
	}
	if pageSize > placeListPageMaxSize {
		pageSize = placeListPageMaxSize
	}

	builder := w.DB.Model(&model.Place{})
	if ops != nil {
		builder = ops(builder)
	}

	var total int64
	exactOut := exact
	if exact {
		if err := builder.Count(&total).Error; err != nil {
			return nil, 0, false, err
		}
	} else {
		// 用 DryRun 求参数化 SQL + Vars（保留 ? 占位符），带筛选条件时走
		// GetExplainCountParams，杜绝把用户输入内联进 EXPLAIN SQL。
		sqlCount, countVars := w.dryRunSQL(func(tx *gorm.DB) *gorm.DB {
			tx = tx.Model(&model.Place{})
			if ops != nil {
				tx = ops(tx)
			}
			return tx.Select("id").Find(&[]*model.Place{})
		})
		var estimated int64
		if strings.Contains(strings.ToUpper(sqlCount), " WHERE ") {
			if estimateFn != nil {
				estimated = estimateFn(sqlCount, countVars...)
			}
		} else if tableRowsEstimate != nil {
			estimated = tableRowsEstimate()
		} else {
			estimated = w.GetExplainCount("SELECT id FROM places")
		}
		var needExact bool
		total, needExact, exactOut = decidePlaceListCount(estimated, false)
		if needExact {
			if err := builder.Count(&total).Error; err != nil {
				return nil, 0, false, err
			}
		}
	}

	offset := (page - 1) * pageSize
	var places []*model.Place
	if err := builder.
		Order("sort asc, id desc").
		Limit(pageSize).
		Offset(offset).
		Omit("content", "extra", "siblings_json").
		Find(&places).Error; err != nil {
		return nil, 0, false, err
	}
	if places == nil {
		places = make([]*model.Place, 0)
	}
	return places, total, exactOut, nil
}

// FillPlaceDisplayMeta 批量填充后台分站列表的展示字段：业务线名、区域名/路径、模板继承标签。
//
// 全部走内存索引（regionIndex）与本次缓存集，避免在循环里逐行 GetRegionById/
// GetRegionPath，也避免 GetPlaceFromCache 那种 O(n²) 线性查找。仅写响应字段，不落库。
//
// defaultLabel / inheritedLabel 为模板标签前缀（由调用方按多语言传入）；
// 解析出继承模板时拼 inheritedLabel + 模板名，否则拼 defaultLabel + 默认模板。
func (w *Website) FillPlaceDisplayMeta(places []*model.Place, defaultLabel, inheritedLabel string) {
	if len(places) == 0 {
		return
	}
	bizNames := make(map[uint]string)
	for _, biz := range w.GetGeoBusinesses(-1) {
		if biz != nil {
			bizNames[biz.Id] = biz.Name
		}
	}

	index := w.regionIndex()
	byId := map[uint]*model.GeoRegion{}
	if index != nil {
		byId = index.byId
	}
	regionPathCache := make(map[uint]string)

	// 模板继承与父级路径需要祖先分站。不再加载全部分站缓存（大数据量时
	// GetCachePlaces 会把整个 places 表拉进内存），只收集本页分站的祖先链，
	// 缺失的祖先按层批量查库补齐，最多 8 层，与既有继承/路径深度上限一致。
	placeById := make(map[uint]*model.Place, len(places))
	missing := make(map[uint]bool)
	for _, p := range places {
		if p != nil {
			placeById[p.Id] = p
		}
	}
	if w.DB != nil {
		for _, p := range places {
			if p == nil || len(p.Parents) > 0 {
				continue
			}
			id := p.ParentId
			seen := make(map[uint]bool)
			for depth := 0; depth < 8 && id > 0; depth++ {
				if seen[id] {
					break
				}
				seen[id] = true
				if _, ok := placeById[id]; !ok {
					missing[id] = true
				}
				parent := placeById[id]
				if parent == nil {
					break
				}
				id = parent.ParentId
			}
		}
	}
	requested := make(map[uint]bool)
	for round := 0; round < 8 && len(missing) > 0; round++ {
		ids := make([]uint, 0, len(missing))
		for id := range missing {
			if !requested[id] {
				requested[id] = true
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			break
		}
		var ancestors []*model.Place
		if err := w.DB.Model(&model.Place{}).
			Select("id", "title", "parent_id", "template", "is_inherit").
			Where(dialect.Q(w.DB, "`id` IN (?)"), ids).
			Find(&ancestors).Error; err != nil {
			break
		}
		next := make(map[uint]bool)
		for _, ancestor := range ancestors {
			if ancestor == nil {
				continue
			}
			placeById[ancestor.Id] = ancestor
			if ancestor.ParentId > 0 {
				if _, ok := placeById[ancestor.ParentId]; !ok {
					next[ancestor.ParentId] = true
				}
			}
		}
		missing = next
	}

	for _, p := range places {
		if p == nil {
			continue
		}
		if p.BizId > 0 {
			p.BizName = bizNames[p.BizId]
		}
		if p.RegionId > 0 {
			if region := byId[p.RegionId]; region != nil {
				p.RegionName = region.Name
				p.RegionPath = regionPathFromIndex(byId, p.RegionId, regionPathCache)
			}
		}
		if len(p.Parents) == 0 && p.ParentId > 0 {
			var chain []model.ParentCategory
			id := p.ParentId
			seen := make(map[uint]bool)
			for depth := 0; depth < 8 && id > 0; depth++ {
				if seen[id] {
					break
				}
				seen[id] = true
				parent := placeById[id]
				if parent == nil {
					break
				}
				chain = append(chain, model.ParentCategory{Id: parent.Id, Title: parent.Title})
				id = parent.ParentId
			}
			for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
				chain[i], chain[j] = chain[j], chain[i]
			}
			p.Parents = chain
		}
		if p.Template == "" {
			if tpl := w.resolveInheritedTemplate(p, placeById); tpl != "" {
				p.Template = inheritedLabel + tpl
			} else {
				p.Template = defaultLabel + "place/detail.html"
			}
		}
	}
}

// regionPathFromIndex 从内存区域索引取根→自身父链名，按 " / " 拼接。
// pathCache 按区域 id 复用已算好的路径，同区域只走一次父链。
func regionPathFromIndex(byId map[uint]*model.GeoRegion, id uint, pathCache map[uint]string) string {
	if cached, ok := pathCache[id]; ok {
		return cached
	}
	var path []*model.GeoRegion
	visited := make(map[uint]bool)
	current := id
	for depth := 0; depth < 8 && current != 0; depth++ {
		if visited[current] {
			break // 父链成环兜底，与 GetRegionPath 口径一致
		}
		visited[current] = true
		r := byId[current]
		if r == nil {
			break
		}
		path = append(path, r)
		current = r.ParentId
	}
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	names := make([]string, 0, len(path))
	for _, r := range path {
		names = append(names, r.Name)
	}
	s := strings.Join(names, " / ")
	pathCache[id] = s
	return s
}

// resolveInheritedTemplate 沿父链解析继承模板，byId 为 id→分站索引。
// 口径与 GetPlaceTemplate 一致：上级显式指定模板且不继承时返回空；
// 上级有模板且继承时返回该模板；否则继续向上找。
func (w *Website) resolveInheritedTemplate(place *model.Place, byId map[uint]*model.Place) string {
	parentId := place.ParentId
	for depth := 0; depth < 8 && parentId != 0; depth++ {
		parent := byId[parentId]
		if parent == nil {
			break
		}
		if parent.Template != "" && parent.IsInherit == 0 {
			return ""
		}
		if parent.Template != "" {
			return parent.Template
		}
		parentId = parent.ParentId
	}
	return ""
}

func (w *Website) GetPlaceByTitle(title string) (*model.Place, error) {
	return w.GetPlaceByFunc(func(tx *gorm.DB) *gorm.DB {
		return tx.Where(dialect.Q(tx, "`title` = ?"), title)
	})
}

func (w *Website) GetPlaceById(id uint) (*model.Place, error) {
	return w.GetPlaceByFunc(func(tx *gorm.DB) *gorm.DB {
		return tx.Where(dialect.Q(tx, "`id` = ?"), id)
	})
}

func (w *Website) GetPlaceByUrlToken(urlToken string) (*model.Place, error) {
	if urlToken == "" {
		return nil, errors.New("empty token")
	}
	return w.GetPlaceByFunc(func(tx *gorm.DB) *gorm.DB {
		return tx.Where(dialect.Q(tx, "`url_token` = ?"), urlToken)
	})
}

func (w *Website) GetPlaceByFunc(ops func(tx *gorm.DB) *gorm.DB) (*model.Place, error) {
	var place model.Place
	err := ops(w.DB).Take(&place).Error
	if err != nil {
		return nil, err
	}
	place.GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(place.Id)))
	place.Link = w.GetUrl("place", &place, 0)

	return &place, nil
}

func (w *Website) SavePlace(req *request.PlaceRequest) (place *model.Place, err error) {
	newPost := false
	explicitID := false
	if req.Id > 0 {
		place, err = w.GetPlaceById(req.Id)
		if err != nil {
			// 表示不存在，则新建一个
			place = &model.Place{
				Status: 1,
			}
			place.Id = req.Id
			newPost = true
			explicitID = true
		}
	} else {
		place = &model.Place{
			Status: 1,
		}
		newPost = true
	}
	force := req.UpdateAll && !req.Partial
	// R-625 ①：SavePlace 只有在 TDK/正文实际变更时才推进 content_version。
	// 快照必须在字段赋值之前取，否则永远是「改后 == 改后」。
	beforeContent := placeContentSnapshot{
		Title:       place.Title,
		SeoTitle:    place.SeoTitle,
		Keywords:    place.Keywords,
		Description: place.Description,
		Content:     place.Content,
	}
	// 互链重算（R-701）需要旧分组定位：
	// 改上级/业务线时旧城市也要重算，否则旧兄弟的名单里会留着已移走的站。
	oldBizId, oldParentId := place.BizId, place.ParentId
	oldLevel := place.Level
	oldUrlToken := place.UrlToken
	oldRegionId := place.RegionId
	oldTheme := place.Theme
	oldTemplate := place.Template

	library.Assign(&place.Title, req.Title, force)
	library.Assign(&place.SeoTitle, req.SeoTitle, force)
	library.Assign(&place.Keywords, req.Keywords, force)
	library.Assign(&place.Description, req.Description, force)
	library.Assign(&place.ParentId, req.ParentId, force)
	library.Assign(&place.Sort, req.Sort, force)
	library.Assign(&place.Template, req.Template, force)
	library.Assign(&place.IsInherit, req.IsInherit, force)
	library.Assign(&place.Images, req.Images, force)
	library.Assign(&place.Logo, req.Logo, force)
	library.Assign(&place.Latitude, req.Latitude, force)
	library.Assign(&place.Longitude, req.Longitude, force)
	library.Assign(&place.Timezone, req.Timezone, force)
	// 站群字段：与其它字段同一条 PATCH 语义（不传=保持原值）。
	library.Assign(&place.BizId, req.BizId, force)
	library.Assign(&place.RegionId, req.RegionId, force)
	library.Assign(&place.Level, req.Level, force)
	library.Assign(&place.PublishedAt, req.PublishedAt, force)
	library.Assign(&place.ExpireAt, req.ExpireAt, force)
	if req.Theme != nil {
		theme := strings.TrimSpace(*req.Theme)
		// 模板档位会拼进模板路径，必须限定字符集（防路径穿越）。
		if theme != "" && !placeThemePattern.MatchString(theme) {
			return nil, errors.New("模板档位只能包含小写字母、数字与连字符")
		}
		place.Theme = theme
	}
	// 区域变了，层级与上级分站跟着重算（层级来自区域，不接受外部随意指定）。
	// R-227：不允许把分站指向停用/不存在的区域（仅在新建或确实改了区域时校验，
	// 避免区域后来被停用后连分站自身的标题都改不了）。
	if req.RegionId != nil {
		if *req.RegionId > 0 {
			if newPost || *req.RegionId != oldRegionId {
				region := w.GetRegionById(*req.RegionId)
				if region == nil || region.Status != 1 {
					return nil, errors.New("区域不存在或已停用")
				}
			}
			place.Level = w.placeLevelOfRegion(*req.RegionId)
			place.ParentId = w.findParentPlaceId(place.BizId, *req.RegionId)
		} else if oldRegionId > 0 {
			// 从站群分站退回手工站：清掉由区域派生的层级与上级分站。
			place.Level = 0
			place.ParentId = 0
		}
	}
	// R-227：只改业务线（PATCH 未传 region_id）时，上级分站也必须按新业务线重算，
	// 否则区县分站会继续挂在旧业务线的市级分站下（siblings 分组、枢纽父子链、
	// llms 互链段都会串线）。
	if req.RegionId == nil && req.BizId != nil && oldBizId != place.BizId && place.RegionId > 0 {
		place.Level = w.placeLevelOfRegion(place.RegionId)
		place.ParentId = w.findParentPlaceId(place.BizId, place.RegionId)
	}
	// Status 的 0 是合法值（停用）。原实现先给新建记录 Status=1，紧接着被
	// `place.Status = req.Status`（未传时为 0）覆盖，于是新建的城市站在前台
	// 默认是停用的——后台看得见、用户打不开，且不报错。
	if newPost {
		place.Status = library.DerefOr(req.Status, 1)
	} else {
		library.Assign(&place.Status, req.Status, force)
	}
	if req.Extra != nil {
		place.Extra = req.Extra
	}

	for i, v := range place.Images {
		place.Images[i] = strings.TrimPrefix(v, w.PluginStorage.StorageUrl)
	}
	if place.Logo != "" {
		place.Logo = strings.TrimPrefix(place.Logo, w.PluginStorage.StorageUrl)
	}
	// url_token 三态：nil=保持原值、空串=按标题重新生成、非空=用它。
	//
	// 原实现无条件 `ParseUrlToken(req.UrlToken)` 再在空时用 `req.Title` 生成拼音。
	// PATCH 只传 status 时两者都是空串 → url_token 被改写成空/残片，城市站旧链接
	// 直接 404。这是本端点里后果最重的一处，因为它不可回滚（别人已经收录的链接）。
	urlToken := place.UrlToken
	if req.UrlToken != nil {
		urlToken = library.ParseUrlToken(*req.UrlToken)
	}
	if urlToken == "" {
		urlToken = library.GetPinyin(place.Title, w.Content.UrlTokenType == config.UrlTokenTypeSort)
	}
	// 保留字校验：只拦"将要变成的新 token"。
	// 存量分站若已经占用了保留字，保存其它字段时不能被拦死
	//（否则这个分站从此再也改不了，只能进数据库改）。
	if urlToken != place.UrlToken {
		if err := CheckPlaceUrlToken(urlToken); err != nil {
			return nil, err
		}
	}
	urlToken = w.VerifyPlaceUrlToken(urlToken, place.Id)
	place.UrlToken = urlToken
	// 内容同理：nil=保持原值，否则「改个状态」会把整篇正文清空。
	content := place.Content
	if req.Content != nil {
		content = library.ReplaceSingleSpace(*req.Content)
		content = w.ReplaceContentUrl(content, false)
	} else if force {
		content = ""
	}
	if place.Extra != nil {
		placeFields := w.PluginPlace.Fields
		if len(placeFields) > 0 {
			for _, field := range placeFields {
				if (field.Type == config.CustomFieldTypeImage || field.Type == config.CustomFieldTypeFile || field.Type == config.CustomFieldTypeEditor) &&
					place.Extra[field.FieldName] != nil {
					value, ok := place.Extra[field.FieldName].(string)
					if ok {
						place.Extra[field.FieldName] = w.ReplaceContentUrl(value, false)
					}
				}
				if field.Type == config.CustomFieldTypeImages {
					if val, ok := place.Extra[field.FieldName].([]interface{}); ok {
						for j, v2 := range val {
							v2s, _ := v2.(string)
							val[j] = w.ReplaceContentUrl(v2s, false)
						}
						place.Extra[field.FieldName] = val
					}
				} else if field.Type == config.CustomFieldTypeTexts && place.Extra[field.FieldName] != nil {
					// 条目可能带自己的 type：先校验，再规整后存 JSON。
					if err := w.ValidateCustomFieldTexts(place.Extra[field.FieldName], &field); err != nil {
						return nil, err
					}
					place.Extra[field.FieldName] = w.StringifyCustomFieldTexts(place.Extra[field.FieldName])
				} else if field.Type == config.CustomFieldTypeTimeline {
					// 存 json
					buf, _ := json.Marshal(place.Extra[field.FieldName])
					place.Extra[field.FieldName] = string(buf)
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
	if place.Description == "" {
		tmpContent := content
		if w.Content.Editor == "markdown" {
			tmpContent = library.MarkdownToHTML(tmpContent)
		}
		place.Description = library.ParseDescription(strings.ReplaceAll(CleanTagsAndSpaces(tmpContent), "\n", " "), 250)
	}
	//提取缩略图
	if len(place.Logo) == 0 {
		re, _ := regexp.Compile(`(?i)<img.*?src="(.+?)".*?>`)
		match := re.FindStringSubmatch(content)
		if len(match) > 1 {
			//提取缩略图
			place.Logo = match[1]
			autoAddImage = true
		} else {
			// 匹配Markdown ![新的图片](http://xxx/xxx.webp)
			re, _ = regexp.Compile(`!\[([^]]*)\]\(([^)]+)\)`)
			match = re.FindStringSubmatch(content)
			if len(match) > 2 {
				place.Logo = match[2]
				autoAddImage = true
			}
		}
	}
	// 过滤外链：只对本次要写入的内容生效（PATCH 没传 content 时不必对旧正文
	// 再跑一遍正则，也没有「改写库里已有内容」的授权）。
	if req.Content != nil && (w.Content.FilterOutlink == 1 || w.Content.FilterOutlink == 2) {
		re, _ := regexp.Compile(`(?i)<a.*?href="(.+?)".*?>(.*?)</a>`)
		content = re.ReplaceAllStringFunc(content, func(s string) string {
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
		content = re.ReplaceAllStringFunc(content, func(s string) string {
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
	place.Content = content

	err = w.DB.Save(place).Error
	if err != nil {
		return
	}
	if explicitID {
		// 按传入 ID 新建后序列会滞后，不补同步下一次自增插入会撞主键。
		SyncSequenceAfterExplicitID(w.DB, "places")
	}
	// R-625 ①：TDK/正文实际变更时推进内容版本（ETag 不陈旧）。
	// 仅编辑状态/排序等非内容字段不推进，避免无意义的缓存失效。
	selfBumped := false
	contentChanged := !newPost && beforeContent != (placeContentSnapshot{
		Title:       place.Title,
		SeoTitle:    place.SeoTitle,
		Keywords:    place.Keywords,
		Description: place.Description,
		Content:     place.Content,
	})
	// R-227：改区域或改业务线都会改变分站的层级与上级分站（展示位置/互链），也推进内容版本。
	regionChanged := !newPost && (oldRegionId != place.RegionId || oldLevel != place.Level || oldParentId != place.ParentId || oldBizId != place.BizId)
	// 模板档位/模板变化改变页面渲染结果，同样推进版本，避免旧 ETag/旧 HTML 缓存继续命中。
	templateChanged := !newPost && (oldTheme != place.Theme || oldTemplate != place.Template)
	if contentChanged || regionChanged || templateChanged {
		// R-940：冻结分站允许纠错修改，但返回确认级警告（不阻断），
		// 且照常推进 ContentVersion 让 ETag / 缓存 / llms 实体同步刷新。
		if contentChanged && place.FrozenAt > 0 {
			place.Warnings = append(place.Warnings, "分站已冻结：本次修改了 TDK/正文，请确认是纠错修改")
		}
		if bumpErr := w.BumpPlaceContentVersion(place.Id); bumpErr != nil {
			slog.Error("保存分站后推进内容版本失败", "place_id", place.Id, "error", bumpErr)
		} else {
			place.ContentVersion++
			selfBumped = true
		}
	}
	// 自动提取远程图片改成保存后处理
	if w.Content.RemoteDownload == 1 {
		hasChangeImg := false
		re, _ := regexp.Compile(`(?i)<img.*?src="(.+?)".*?>`)
		place.Content = re.ReplaceAllStringFunc(place.Content, func(s string) string {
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
		place.Content = re.ReplaceAllStringFunc(place.Content, func(s string) string {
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
			w.DB.Model(place).UpdateColumn("content", place.Content)
			// 更新data
			if autoAddImage {
				//提取缩略图
				re, _ = regexp.Compile(`(?i)<img.*?src="(.+?)".*?>`)
				match := re.FindStringSubmatch(content)
				if len(match) > 1 {
					place.Logo = match[1]
				} else {
					// 匹配Markdown ![新的图片](http://xxx/xxx.webp)
					re, _ = regexp.Compile(`!\[([^]]*)\]\(([^)]+)\)`)
					match = re.FindStringSubmatch(content)
					if len(match) > 2 {
						place.Logo = match[2]
					}
				}
				w.DB.Model(place).UpdateColumn("logo", place.Logo)
			}
		}
	}
	// 如果隐藏的分类有下级，则下级也隐藏
	if place.Status == config.ContentStatusDraft {
		w.DB.Model(&model.Place{}).Where(dialect.Q(w.DB, "`parent_id` = ?"), place.Id).UpdateColumn("status", config.ContentStatusDraft)
	} else if place.Status == config.ContentStatusOK && place.ParentId > 0 {
		w.DB.Model(&model.Place{}).Where(dialect.Q(w.DB, "`id` = ?"), place.ParentId).UpdateColumn("status", config.ContentStatusOK)
	}

	if newPost && place.Status == config.ContentStatusOK && !req.SuppressPush {
		link := w.GetUrl("place", place, 0)
		go func() {
			w.PushArchives([]string{link})
		}()
	}
	place.GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(place.Id)))
	w.DeleteCachePlaces()
	w.DeleteCacheIndex()

	// 分站 sitemap 分片重建（R-601/R-602）。
	//
	// 分站集合变了（新建、停用、改 URL）就要重建分片：sitemap 里留着
	// 一个已停用分站的地址，搜索引擎会反复去抓一个打不开的页面。
	//
	// 这里不走 AutoBuild 开关 —— AutoBuild 管的是"发布时增量追加一条"，
	// 分站分片是整体重建，漏一次就是对外多一条死链。
	//
	// 批量建站由批量流程统一重建一次（request 的 SuppressSitemap），
	// 否则几百个站会触发几百次全量重建。
	if !req.SuppressSitemap {
		w.rebuildPlaceSitemapAsync()
	}

	// R-701：分站增删改后同市互链名单异步去抖重算（5 秒窗口合并）。
	// 标题/URL/层级变化会让兄弟站网格文案变化（id 数组不变），需要整组失效；
	// 源分站本身若已在上面的 R-625 ① 推进过版本，则跳过一次避免重复 +1。
	if !req.SuppressSiblings && !isManualPlace(place) {
		gridChanged := !newPost && (beforeContent.Title != place.Title ||
			oldUrlToken != place.UrlToken || oldLevel != place.Level)
		skipBumpId := uint(0)
		if selfBumped {
			skipBumpId = place.Id
		}
		w.schedulePlaceSiblingsRecalc(place.BizId, place.ParentId, gridChanged, skipBumpId)
	}
	if !newPost && (oldBizId != place.BizId || oldParentId != place.ParentId) &&
		(oldBizId != 0 || oldLevel != 0) {
		w.schedulePlaceSiblingsRecalc(oldBizId, oldParentId, true, 0)
	}

	return
}

func (w *Website) DeletePlace(place *model.Place) (err error) {
	if err = w.deletePlaceData(place); err != nil {
		return
	}
	// R-701：删除分站后同市剩余兄弟的互链名单需要重算。
	if !isManualPlace(place) {
		w.schedulePlaceSiblingsRecalc(place.BizId, place.ParentId, false, 0)
	}
	// 分站 sitemap 分片重建（R-602）。
	//
	// 删除后必须重建：sitemap 生成器没有逐条删除的能力，
	// 留着旧条目就等于对外挂着一个已删分站的地址。
	// 不走 AutoBuild 开关 —— 删除属于"必须清理"，不是"发布时增量更新"。
	w.rebuildPlaceSitemapAsync()

	return
}

// deletePlaceData 只删库与落盘文件，不触发分站 sitemap 重建。
//
// 批量删除时用它：批量流程统一重建一次，避免每个站都重建一遍
// （几百个站就是几百次全量重建）。
func (w *Website) deletePlaceData(place *model.Place) (err error) {
	err = w.DB.Delete(place).Error
	if err != nil {
		return
	}
	// 落盘文件清理（R-322/R-507）：只删库不删文件，public 目录里会留下
	// 一份指向已删分站的 llms.txt，对外仍可访问。
	// 失败必须留 ERROR 日志，不能静默（否则没人知道旧文件还挂着）。
	if err := w.RemovePlaceLlms(place); err != nil {
		slog.Error("删除分站时清理 llms.txt 失败", "place_id", place.Id, "error", err)
	}

	return
}

// BumpPlaceContentVersion 推进分站的内容版本号。
//
// content_version 是分站页面的"内容指纹"：ETag、llms.txt 实体校验、
// {updated} 时间戳都依赖它。内容变了而版本没变，AI 侧看到的就是"内容漂移"。
//
// 全站只允许通过本函数自增 —— 直接写 content_version 的地方一律视为 bug，
// 护栏见 provider/place_version_guard_test.go。
//
// 依赖 places.content_version 列：该列由站点初始化时的 ensurePlaceColumns 补齐，
// 老库升级后第一次启动即具备。
func (w *Website) BumpPlaceContentVersion(placeId uint) error {
	if placeId == 0 || w.DB == nil {
		return nil
	}
	if err := w.DB.Model(&model.Place{}).
		Where(dialect.Q(w.DB, "`id` = ?"), placeId).
		UpdateColumn("content_version", gorm.Expr("content_version + 1")).Error; err != nil {
		return err
	}
	// 版本号推进后：分站内存缓存与页面缓存（含 .etag 元数据）都必须失效，
	// 否则下一次请求仍会命中旧缓存、输出旧正文与新 ETag 的错配。
	w.DeleteCachePlaces()
	var place model.Place
	if err := w.DB.Select("id", "url_token").Where(dialect.Q(w.DB, "`id` = ?"), placeId).Take(&place).Error; err == nil {
		w.RemovePlaceHtmlCache(&place)
	}
	return nil
}

// placeContentSnapshot 是分站可见内容（TDK + 正文）的快照，用于判断
// SavePlace 是否真的改了内容（R-625 ①）。
type placeContentSnapshot struct {
	Title       string
	SeoTitle    string
	Keywords    string
	Description string
	Content     string
}

// GetPlaceTemplate 获取模板，如果检测到不继承，则停止获取
func (w *Website) GetPlaceTemplate(place *model.Place) string {
	if place == nil {
		return ""
	}

	if place.Template != "" {
		return place.Template
	}

	//查找上级
	if place.ParentId > 0 {
		parent := w.GetPlaceFromCache(place.ParentId)
		if parent != nil {
			// 如果上级存在模板，并且选择不继承，从这里阻止
			if parent.Template != "" && parent.IsInherit == 0 {
				return ""
			}
		}
		return w.GetPlaceTemplate(parent)
	}

	//不存在，则返回空
	return ""
}

// ResolvePlaceTemplate 解析分站详情页应使用的模板名（不含 mobile 前缀）。
//
// 这条优先级链此前在两处各写了一份：
//   - controller/place.go 的 PlacePage（直出页面）
//   - provider/htmlCache.go 的 BuildSinglePlaceCache（静态缓存）
//
// 两份一旦漂移，就会出现「缓存里的页面和直出页面不是同一个模板」的诡异现象，
// 且这种不一致只在命中缓存时才显形，极难排查。现统一到本函数。
//
// 优先级：1、设置的 template；2、存在 place/detail-{id}.html 的模板；
//
//	3、继承的上级模板；4、默认 place/detail.html。
//
// exists 由调用方注入，用于判断候选模板是否存在：controller 传移动端感知的版本
// （ViewExists(ctx, …)），provider 缓存构建传磁盘版本（ViewExists(newCtx, …)），
// 保证直出页与缓存页解析出同一个模板。
func (w *Website) ResolvePlaceTemplate(place *model.Place, exists func(tplName string) bool) string {
	const defaultTpl = "place/detail.html"
	if place == nil {
		return defaultTpl
	}
	if exists == nil {
		exists = func(string) bool { return false }
	}
	// 1、后台显式指定的模板优先级最高，不做存在性校验（沿用历史行为：
	// 指定了但不存在时由调用方的 TemplateExist 守卫转成 404）。
	if place.Template != "" {
		return place.Template
	}
	// 2、模板档位：place/theme/{theme}.html（档位模板不存在时静默跳过）
	if place.Theme != "" {
		themeTpl := fmt.Sprintf("place/theme/%s.html", place.Theme)
		if exists(themeTpl) {
			return themeTpl
		}
	}
	// 3、单个分站专属模板
	if tpl := fmt.Sprintf("place/detail-%d.html", place.Id); exists(tpl) {
		return tpl
	}
	// 4、继承的上级模板（上级不继承时返回空）
	if tpl := w.GetPlaceTemplate(place); tpl != "" {
		return tpl
	}
	// 5、默认模板
	return defaultTpl
}

func (w *Website) GetParentPlaces(parentId uint) []*model.Place {
	var places []*model.Place
	if parentId == 0 {
		return nil
	}
	for {
		place := w.GetPlaceFromCache(parentId)
		if place == nil {
			break
		}
		places = append(places, place)
		parentId = place.ParentId
	}
	// 将 places 翻转
	for i, j := 0, len(places)-1; i < j; i, j = i+1, j-1 {
		places[i], places[j] = places[j], places[i]
	}

	return places
}

func (w *Website) GetTopPlaceId(placeId uint) uint {
	if placeId == 0 {
		return 0
	}
	for {
		place := w.GetPlaceFromCache(placeId)
		if place == nil {
			break
		}
		if place.ParentId == 0 {
			break
		}
		placeId = place.ParentId
	}

	return placeId
}

func (w *Website) DeleteCachePlaces() {
	w.Cache.Delete("places")
}

func (w *Website) GetCachePlaces() []*model.Place {
	if w.DB == nil {
		return nil
	}
	var places []*model.Place
	// 快路径同 GetCacheCategories：缓存命中不拿锁，避免所有请求串行。
	if err := w.Cache.Get("places", &places); err == nil && len(places) > 0 {
		return places
	}

	// 慢路径：加锁防击穿 + 双重检查。
	mu.Lock()
	defer mu.Unlock()
	if err := w.Cache.Get("places", &places); err == nil && len(places) > 0 {
		return places
	}

	// 大字段瘦身：content/extra 不进分站内存缓存。
	// 注意 siblings_json 必须保留加载：recalcPlaceSiblingsCity 会拿缓存里
	// 每条分站的 SiblingsJSON 与新算名单比对来判断「是否变化」（漏加载会让每次
	// 重算都误判为全量变更，连带推进版本号、失效 HTML 缓存）。
	err := w.DB.Model(model.Place{}).
		Omit("content", "extra").
		Order("sort asc, id desc").
		Find(&places).Error
	if err != nil {
		return nil
	}
	for i := range places {
		places[i].GetThumb(w.PluginStorage.StorageUrl, w.GetDefaultThumb(int(places[i].Id)))
	}
	placeTree := NewPlaceTree(places)
	places = placeTree.GetTree(0, "")

	if len(places) > 0 {
		_ = w.Cache.Set("places", places, 0)
	}

	return places
}

func (w *Website) GetCachePlacesByIds(ids []uint) []*model.Place {
	places := w.GetCachePlaces()
	var tmpPlaces = make([]*model.Place, 0, len(ids))
	for _, place := range places {
		link := place.Link
		if link == "" {
			link = w.GetUrl("place", place, 0)
		}
		for _, id := range ids {
			if place.Id == id {
				// 值拷贝：避免并发写共享的缓存对象。
				item := *place
				item.Link = link
				tmpPlaces = append(tmpPlaces, &item)
			}
		}
	}

	return tmpPlaces
}

// GetSubPlaceIds 返回指定分站下所有启用的后代分站 ID（不包含自身）。
// 按 parent_id 建一次索引后广度遍历，避免递归逐层全表扫描；
// visited 防止异常数据里的父子环导致无限递归。
func (w *Website) GetSubPlaceIds(placeId uint, places []*model.Place) []uint {
	if placeId == 0 {
		return nil
	}
	if places == nil {
		places = w.GetCachePlaces()
	}

	children := make(map[uint][]uint, len(places))
	for i := range places {
		if places[i] == nil || places[i].Status != config.ContentStatusOK {
			continue
		}
		children[places[i].ParentId] = append(children[places[i].ParentId], places[i].Id)
	}

	subIds := make([]uint, 0)
	visited := map[uint]bool{placeId: true}
	queue := []uint{placeId}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		for _, id := range children[current] {
			if visited[id] {
				continue
			}
			visited[id] = true
			subIds = append(subIds, id)
			queue = append(queue, id)
		}
	}

	return subIds
}

func (w *Website) GetPlaceFromCache(placeId uint) *model.Place {
	if placeId == 0 {
		return nil
	}
	places := w.GetCachePlaces()
	for i := range places {
		if places[i].Id == placeId {
			if places[i].Link == "" {
				places[i].Link = w.GetUrl(PatternPlace, places[i], 0)
			}
			return places[i]
		}
	}

	return nil
}

// HydratePlaceDetail 为分站补齐大字段 content / extra，返回补齐后的副本。
//
// 背景：GetCachePlaces 为了内存占用，查询时 Omit("content", "extra")
// （见 TestGetCachePlacesOmitsLargeFields），但分站详情页模板仍要靠这两个字段渲染：
//   - {% placeDetail with name="Extra" %} / {% placeDetail with name="字段名" %} 取自定义字段；
//   - {% placeDetail with name="Content" %} 与 {{ place.Content }} 取分站正文。
//
// 若调用方直接拿缓存对象去渲染，Extra 恒为 nil、Content 恒为空串，
// 自定义字段就「调不到模板里」——不报错、只是整块空白。
//
// 缓存对象跨请求共享，绝不能就地回写，所以必须返回副本。
// 已带全量数据（DB 直查得到）时原样返回，不会多查一次库。
func (w *Website) HydratePlaceDetail(place *model.Place) *model.Place {
	if place == nil || place.Id == 0 || w == nil || w.DB == nil || place.IsVirtual {
		return place
	}
	if place.Content != "" && place.Extra != nil {
		return place
	}
	var loaded model.Place
	if err := w.DB.Model(&model.Place{}).
		Select("content", "extra").
		Where(dialect.Q(w.DB, "`id` = ?"), place.Id).
		Take(&loaded).Error; err != nil {
		return place
	}
	cp := *place
	cp.Content = loaded.Content
	cp.Extra = loaded.Extra
	return &cp
}

func (w *Website) GetPlaceFromCacheByToken(urlToken string, parents ...*model.Place) *model.Place {
	// 空 token 不能参与匹配：库里只要有一条 url_token 为空的记录，
	// 任何拿空串来查的调用方都会命中它（子域名解析、路由兜底都走这里）。
	if urlToken == "" {
		return nil
	}
	places := w.GetCachePlaces()
	var parent *model.Place
	if len(parents) > 0 {
		parent = parents[0]
	}
	if parent != nil {
		for i := range places {
			if places[i].UrlToken == urlToken && parent.Id == places[i].ParentId {
				return places[i]
			}
		}
	} else {
		for i := range places {
			if places[i].Link == "" {
				places[i].Link = w.GetUrl("place", places[i], 0)
			}
			if places[i].UrlToken == urlToken {
				return places[i]
			}
		}
	}

	return nil
}

func (w *Website) GetPlacesFromCache(parentId uint, all bool) []*model.Place {
	places := w.GetCachePlaces()
	var tmpPlaces = make([]*model.Place, 0, len(places))
	for i := range places {
		if places[i].Status != config.ContentStatusOK {
			// 跳过隐藏的
			continue
		}
		if all || places[i].ParentId == parentId {
			if places[i].Link == "" {
				places[i].Link = w.GetUrl("place", places[i], 0)
			}
			tmpPlaces = append(tmpPlaces, places[i])
		}
	}

	return tmpPlaces
}

// PlaceReservedTokens 是分站 UrlToken 的禁用词。
//
// 分站 URL 形如 /{url_token}（目录模式）或 {url_token}.主域（子域名模式），
// 下列词要么被站点固定路由占用，要么被伪静态规则占用：
// 分站一旦取了这个名字，路由会先命中固定规则，那个分站永远打不开。
//
// 与 VerifyPlaceUrlToken 同源（本文件），增删只需改这一处。
var PlaceReservedTokens = map[string]bool{
	// 伪静态规则占用（provider/rewrite.go 的默认规则）
	"cities": true, // PatternPlaceIndex 默认 /cities
	"tags":   true, // PatternTagIndex 默认 /tags
	"tag":    true, // PatternTag 默认 /tag/{id}
	// 前台固定路由占用
	"api":       true,
	"install":   true,
	"logout":    true,
	"user":      true,
	"account":   true,
	"guestbook": true,
	"notify":    true,
	"return":    true,
	// 后台与静态资源
	"admin":   true,
	"system":  true,
	"static":  true,
	"uploads": true,
	// AI 与搜索引擎文件：分站根目录要放自己的 llms.txt，取了同名就写不进去
	"robots.txt":    true,
	"sitemap.xml":   true,
	"llms.txt":      true,
	"llms-full.txt": true,
}

// CheckPlaceUrlToken 校验分站地址（UrlToken）是否可用。
// 只检查保留字与非法字符，不做重名判断（重名由 VerifyPlaceUrlToken 处理）。
func CheckPlaceUrlToken(urlToken string) error {
	token := strings.ToLower(strings.TrimSpace(urlToken))
	if token == "" {
		return errors.New("分站地址不能为空")
	}
	if PlaceReservedTokens[token] {
		return errors.New("分站地址 " + token + " 是系统保留字，请换一个")
	}
	if len(token) > 150 {
		return errors.New("分站地址长度不能超过 150 个字符")
	}
	// 只允许字母、数字、连字符与下划线，避免路径穿越与 URL 编码歧义
	for _, r := range token {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return errors.New("分站地址只能包含字母、数字、连字符与下划线")
		}
	}
	return nil
}

func (w *Website) VerifyPlaceUrlToken(urlToken string, id uint) string {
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
		// 判断URLToken
		tmpPlace, err := w.GetPlaceByUrlToken(tmpToken)
		if err == nil && tmpPlace.Id != id {
			index++
			continue
		}
		urlToken = tmpToken
		break
	}

	return urlToken
}
