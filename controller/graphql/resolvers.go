package graphql

import (
	"errors"
	"fmt"
	"strings"

	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/language/ast"
	"github.com/kataras/iris/v12"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/controller"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// 查询解析器
func existQueryField(fieldName string, queryFields []*ast.Field) bool {
	for _, field := range queryFields {
		if field.Name.Value == fieldName {
			return true
		}
	}
	return false
}

func resolvePageMeta(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	ctx := rootValue["ctx"].(iris.Context)
	// params 参数可选，缺失或类型不对时按空参数处理，避免类型断言 panic
	searchParams, _ := p.Args["params"].(map[string]interface{})
	path, _ := p.Args["path"].(string)
	ctx.Params().Set("path", path)
	params, _ := controller.ParseRoute(ctx)
	if params == nil {
		params = map[string]string{}
	}
	for i, v := range params {
		if len(i) == 0 {
			continue
		}
		ctx.Params().Set(i, v)
	}
	for i, v := range searchParams {
		params[i] = fmt.Sprint(v)
		ctx.Params().Set(i, params[i])
	}

	webInfo := currentSite.GetMetadata(params)

	if params["match"] == provider.PatternSearch {
		// 记录搜索
		userId := ctx.Values().GetUintDefault("userId", 0)
		addr := ctx.RemoteAddr()
		go currentSite.AddSearchLog(params["q"], userId, addr)
	}

	return webInfo, nil
}

func resolveArchive(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	ctx := rootValue["ctx"].(iris.Context)

	id, _ := p.Args["id"].(int)
	urlToken, _ := p.Args["url_token"].(string)
	if p.Args["filename"] != nil {
		urlToken, _ = p.Args["filename"].(string)
	}
	password, _ := p.Args["password"].(string)
	render := currentSite.Content.Editor == "markdown"
	if p.Args["render"] != nil {
		render, _ = p.Args["render"].(bool)
	}
	variant, _ := p.Args["variant"].(int)
	userId := ctx.Values().GetUintDefault("userId", 0)
	userGroup, _ := ctx.Values().Get("userGroup").(*model.UserGroup)
	userInfo, _ := ctx.Values().Get("userInfo").(*model.User)

	req := &request.ApiArchiveRequest{
		Id:        int64(id),
		UrlToken:  urlToken,
		Render:    render,
		Password:  password,
		UserId:    userId,
		UserGroup: userGroup,
		UserInfo:  userInfo,
		Variant:   int64(variant),
	}

	return currentSite.ApiGetArchive(req)
}

func resolveArchives(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	//ctx := rootValue["ctx"].(iris.Context)

	id := argInt(p, "id")
	parentId := argInt(p, "parent_id")
	placeId := argInt(p, "place_id")
	categoryId := argInt(p, "category_id")
	// 列表实参在 graphql-go 里一律是 []interface{}，直接断言 []int 恒假，
	// 筛选会被静默丢掉（详见 args.go 的说明）。
	categoryIds := argIntSlice(p, "category_ids")
	if categoryId > 0 {
		categoryIds = append(categoryIds, categoryId)
	}
	moduleId := argInt(p, "module_id")
	userId := argInt(p, "user_id")
	authorId := argInt(p, "author_id")
	if authorId > 0 {
		userId = authorId
	}
	showFlag, _ := p.Args["show_flag"].(bool)
	showContent, _ := p.Args["show_content"].(bool)
	showExtra, _ := p.Args["show_extra"].(bool)
	draft, _ := p.Args["draft"].(bool)
	excludeCategoryId := argInt(p, "exclude_category_id")
	excludeCategoryIds := argIntSlice(p, "exclude_category_ids")
	if excludeCategoryId > 0 {
		excludeCategoryIds = append(excludeCategoryIds, excludeCategoryId)
	}
	order, _ := p.Args["order"].(string)
	listType, _ := p.Args["type"].(string)
	flag, _ := p.Args["flag"].(string)
	child := true
	if p.Args["child"] != nil {
		child, _ = p.Args["child"].(bool)
	}
	tag, _ := p.Args["tag"].(string)
	tagId := argInt(p, "tag_id")
	// tag_ids / product_type 之前只在 schema 里声明、resolver 从不读 → 传了等于没传。
	// TagIds 在 request 里是 []int64。
	tagIds := argInt64Slice(p, "tag_ids")
	productType := argInt(p, "product_type")
	q, _ := p.Args["q"].(string)
	like, _ := p.Args["like"].(string)
	keywords, _ := p.Args["keywords"].(string)
	render := currentSite.Content.Editor == "markdown"
	if p.Args["render"] != nil {
		render, _ = p.Args["render"].(bool)
	}
	page := argInt(p, "page")
	limit := argInt(p, "limit")
	offset := argInt(p, "offset")
	if page < 1 {
		page = 1
	}

	// limit 缺省取站点的 Content.MaxLimit（默认 100），客户端传的值也封顶到同一个数，
	// 与 REST 侧 controller/apiTag.go 的口径一致：公开接口不能一次拉全表。
	// Content.MaxLimit 可能是 0（老站点没写过这项设置），兜底成 100，
	// 与 provider/setting.go 的 LoadContentSetting 同一口径。
	maxLimit := currentSite.Content.MaxLimit
	if maxLimit < 1 {
		maxLimit = 100
	}
	if limit < 1 {
		limit = maxLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}

	// page / limit 只有在真正分页时才有意义：provider 只在 Type=="page" 时处理 Page，
	// 否则会把 req.Page 清零（provider/apiService.go:799）。
	// 客户端显式传了 type（例如 "related" / "list"）就尊重它；没传时**一律**用分页模式 ——
	// 只有分页模式才会做真实 COUNT，total 才是「匹配该筛选条件的记录总数」；
	// 显式传了非 "page" 的 type 时走不分页分支、不 COUNT，total 是本次返回的条数
	// （schema 的 ArchiveList.total 描述已按这两种模式分别写明）。
	// 旧规则是「带了 limit/page 才切分页」，于是不带实参的 archives 走进了
	// 不分页的列表分支：limit=0 → SQL 变成 LIMIT 0 → 一条都返回不了，
	// 且 total 冷热两次还不一样（冷缓存 0、热缓存 len(items)）。
	if p.Args["type"] == nil {
		listType = "page"
	}

	//curUserId := ctx.Values().GetUintDefault("userId", 0)

	// 动态筛选统一走 filter 实参（JSON 对象）：模块自定义字段是运行时动态的，
	// 没法在静态 schema 里逐个声明实参；key 沿用 REST 的 query 参数命名
	// （price / filter.v.availability / filter.option.<选项名> / 模块字段名）。
	// ⚠️ GraphQL 对象字面量不允许带引号的字段名，所以 filter.v.availability 这类
	// 带点的 key 只能通过 variables 传（query($f: JSON){ archives(filter:$f) }）。
	extraFields := map[string]interface{}{}
	if raw, ok := p.Args["filter"].(map[string]interface{}); ok {
		for k, v := range raw {
			if value, ok := normalizeFilterValue(v); ok {
				extraFields[k] = value
			}
		}
	}
	if len(categoryIds) > 0 {
		categoryId = categoryIds[0]
		categoryDetail := currentSite.GetCategoryFromCache(uint(categoryId))
		if categoryDetail != nil && moduleId == 0 {
			moduleId = int(categoryDetail.ModuleId)
		}
	}

	req := request.ApiArchiveListRequest{
		Id:                 int64(id),
		Render:             render,
		ParentId:           int64(parentId),
		PlaceId:            int64(placeId),
		ProductType:        productType,
		CategoryIds:        categoryIds,
		ExcludeCategoryIds: excludeCategoryIds,
		ModuleId:           int64(moduleId),
		AuthorId:           int64(authorId),
		ShowFlag:           showFlag,
		ShowContent:        showContent,
		ShowExtra:          showExtra,
		ShowCategory:       existQueryField("category", p.Info.FieldASTs),
		ShowTag:            existQueryField("tags", p.Info.FieldASTs),
		ShowSkus:           existQueryField("skus", p.Info.FieldASTs),
		ShowWholesaleRules: existQueryField("wholesale_rules", p.Info.FieldASTs),
		ShowOptions:        existQueryField("options", p.Info.FieldASTs),
		Draft:              draft,
		Child:              child,
		Order:              order,
		Tag:                tag,
		TagId:              int64(tagId),
		TagIds:             tagIds,
		Flag:               flag,
		Q:                  q,
		Like:               like,
		Keywords:           keywords,
		Type:               listType,
		Page:               page,
		Limit:              limit,
		Offset:             offset,
		UserId:             uint(userId),
		ExtraFields:        extraFields,
	}

	archives, total := currentSite.ApiGetArchives(&req)

	return iris.Map{
		"items": archives,
		"total": total,
		// schema 里声明了 page 字段，之前一直没填（永远返回 null）。
		// 这里补上请求的页码，让声明与实际一致。
		"page": page,
	}, nil
}

func resolveFilters(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)

	moduleId, _ := p.Args["module_id"].(int)
	showAll, _ := p.Args["show_all"].(bool)
	allText, _ := p.Args["all_text"].(string)
	showAvailability, _ := p.Args["show_availability"].(bool)
	showPrice, _ := p.Args["show_price"].(bool)
	showCategory, _ := p.Args["show_category"].(bool)
	parentId, _ := p.Args["parent_id"].(int)
	categoryId, _ := p.Args["category_id"].(int)

	req := request.ApiFilterRequest{
		ModuleId:         int64(moduleId),
		ShowAll:          showAll,
		AllText:          allText,
		ShowAvailability: showAvailability,
		ShowPrice:        showPrice,
		ShowCategory:     showCategory,
		ParentId:         int64(parentId),
		CategoryId:       int64(categoryId),
	}

	return currentSite.ApiGetFilters(&req)
}

func resolveArchiveParams(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	ctx := rootValue["ctx"].(iris.Context)
	id, _ := p.Args["id"].(int)
	urlToken, _ := p.Args["url_token"].(string)
	if p.Args["filename"] != nil {
		urlToken, _ = p.Args["filename"].(string)
	}
	render := currentSite.Content.Editor == "markdown"
	if p.Args["render"] != nil {
		render, _ = p.Args["render"].(bool)
	}
	userId := ctx.Values().GetUintDefault("userId", 0)
	userGroup, _ := ctx.Values().Get("userGroup").(*model.UserGroup)
	userInfo, _ := ctx.Values().Get("userInfo").(*model.User)
	req := &request.ApiArchiveRequest{
		Id:        int64(id),
		UrlToken:  urlToken,
		UserId:    userId,
		UserGroup: userGroup,
		UserInfo:  userInfo,
		Render:    render,
	}

	return currentSite.ApiGetArchiveParams(req)
}

func resolveSku(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	ctx := rootValue["ctx"].(iris.Context)

	id, _ := p.Args["id"].(int)
	urlToken, _ := p.Args["url_token"].(string)
	if p.Args["filename"] != nil {
		urlToken, _ = p.Args["filename"].(string)
	}

	userId := ctx.Values().GetUintDefault("userId", 0)

	req := &request.ApiArchiveRequest{
		Id:       int64(id),
		UrlToken: urlToken,
		UserId:   userId,
	}

	return currentSite.ApiGetSku(req)
}

func resolveUser(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	ctx := rootValue["ctx"].(iris.Context)

	// 调用者身份：GraphQL 端点是公开的，登录态只由 ParseUserToken 解析、不拦截，
	// 所以这里必须自己判断「读的是不是我自己的记录」。
	callerId := uint(ctx.Values().GetUintDefault("userId", 0))

	targetId, hasId := p.Args["id"].(int)
	if !hasId || targetId <= 0 {
		// 没指定 id：只可能是「读自己」
		if callerId == 0 {
			return nil, nil
		}
		targetId = int(callerId)
	}

	user, err := currentSite.GetUserInfoById(uint(targetId))
	if err != nil {
		// 查不到就返回 null：不要用错误把整个 data 打成 null，
		// 也不要泄露「这个 id 存不存在」。
		return nil, nil
	}

	// 只有读自己的记录才给完整资料；读别人（以及未登录读别人）一律只给公开资料。
	isSelf := callerId > 0 && uint(targetId) == callerId
	return provider.SanitizePublicUser(user, isSelf), nil
}

func resolveCategory(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	id, _ := p.Args["id"].(int)
	urlToken, _ := p.Args["url_token"].(string)
	if p.Args["filename"] != nil {
		urlToken, _ = p.Args["filename"].(string)
	}
	if p.Args["catname"] != nil {
		urlToken, _ = p.Args["catname"].(string)
	}
	render := currentSite.Content.Editor == "markdown"
	if p.Args["render"] != nil {
		render, _ = p.Args["render"].(bool)
	}

	req := &request.ApiCategoryRequest{
		Id:       int64(id),
		UrlToken: urlToken,
		Render:   render,
	}

	return currentSite.ApiGetCategory(req)
}

func resolveCategories(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	moduleId, _ := p.Args["module_id"].(int)
	parentId, _ := p.Args["parent_id"].(int)
	all, _ := p.Args["all"].(bool)
	limit, _ := p.Args["limit"].(int)
	offset, _ := p.Args["offset"].(int)

	req := &request.ApiCategoryListRequest{
		ModuleId: int64(moduleId),
		ParentId: int64(parentId),
		All:      all,
		Limit:    limit,
		Offset:   offset,
	}

	categories, _ := currentSite.ApiGetCategories(req)

	return categories, nil
}

func resolvePage(p graphql.ResolveParams) (interface{}, error) {
	// 复用 category
	return resolveCategory(p)
}

func resolvePages(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	limit, _ := p.Args["limit"].(int)
	offset, _ := p.Args["offset"].(int)

	pageList := currentSite.GetCategoriesFromCache(0, 0, config.CategoryTypePage, true)
	var resultList []*model.Category

	for i := range pageList {
		if offset > i {
			continue
		}
		if limit > 0 && i >= (limit+offset) {
			break
		}
		// 共享缓存里的指针不能就地改：改一次，所有消费者（REST 接口、模板标签、
		// 其它 GraphQL 查询）看到的都是被改过的对象。
		// GetCategoriesFromCache 返回的就是缓存切片里的指针，先拷贝再改。
		item := provider.CloneCategory(pageList[i])
		item.Link = currentSite.GetUrl("page", item, 0)
		item.Thumb = item.GetThumb(currentSite.PluginStorage.StorageUrl, currentSite.GetDefaultThumb(int(item.Id)))

		resultList = append(resultList, item)
	}

	return resultList, nil
}

func resolveTag(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	id, _ := p.Args["id"].(int)
	urlToken, _ := p.Args["url_token"].(string)
	if p.Args["filename"] != nil {
		urlToken, _ = p.Args["filename"].(string)
	}
	render := currentSite.Content.Editor == "markdown"
	if p.Args["render"] != nil {
		render, _ = p.Args["render"].(bool)
	}

	req := &request.ApiTagRequest{
		Id:       int64(id),
		UrlToken: urlToken,
		Render:   render,
	}

	return currentSite.ApiGetTag(req)
}

func resolveTags(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	itemId := argInt(p, "item_id")
	categoryId := argInt(p, "category_id")
	categoryIds := argIntSlice(p, "category_ids")
	if categoryId > 0 {
		categoryIds = append(categoryIds, categoryId)
	}
	// schema 里声明的实参名是 type，resolver 之前读的是 list_type → 永远读不到，
	// 于是永远不分页、total 永远等于 len。
	listType := argString(p, "type")
	letter, _ := p.Args["letter"].(string)
	order, _ := p.Args["order"].(string)
	limit := argInt(p, "limit")
	offset := argInt(p, "offset")
	page := argInt(p, "page")
	if page < 1 {
		page = 1
	}
	// limit 缺省 10，并封顶到站点的 Content.MaxLimit（默认 100），
	// 与 REST 侧 controller/apiTag.go 的口径一致。
	maxLimit := currentSite.Content.MaxLimit
	if maxLimit < 1 {
		maxLimit = 100
	}
	if limit < 1 {
		limit = 10
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	// 与 archives 同理：provider 只在 Type=="page" 时按 Page 算 offset、
	// 才做真实 COUNT（provider/apiService.go:1690、1701）。
	// 客户端显式传了 type 就尊重它；没传时一律用分页模式，
	// 这样 total 就是「匹配该筛选条件的记录总数」；显式传非 "page" 的 type 时
	// 走不分页分支，total 是本次返回的条数（见 schema 的 TagList.total 描述）。
	if p.Args["type"] == nil {
		listType = "page"
	}

	req := &request.ApiTagListRequest{
		ItemId:      int64(itemId),
		CategoryIds: categoryIds,
		Type:        listType,
		Letter:      letter,
		Order:       order,
		Limit:       limit,
		Offset:      offset,
		Page:        page,
	}

	tags, total := currentSite.ApiGetTags(req)

	return iris.Map{
		"items": tags,
		"total": total,
		// 同 resolveArchives：schema 声明了 page 字段，这里补上请求的页码。
		"page": page,
	}, nil
}

func resolveModule(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	id, _ := p.Args["id"].(int)
	urlToken, _ := p.Args["url_token"].(string)
	if p.Args["filename"] != nil {
		urlToken, _ = p.Args["filename"].(string)
	}
	module := currentSite.GetModuleFromCache(uint(id))
	if module == nil {
		if urlToken != "" {
			module = currentSite.GetModuleFromCacheByToken(urlToken)
		}
	}
	if module == nil {
		return nil, errors.New("no module found")
	}

	return module, nil
}

func resolveModules(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)

	modules := currentSite.GetCacheModules()

	return modules, nil
}

func resolveComments(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	itemId, _ := p.Args["id"].(int)
	userId, _ := p.Args["user_id"].(int)
	order, _ := p.Args["order"].(string)
	limit, _ := p.Args["limit"].(int)
	if limit <= 0 {
		limit = 10
	}
	offset, _ := p.Args["offset"].(int)
	page, _ := p.Args["page"].(int)
	if page < 1 {
		page = 1
	}

	comments, total, _ := currentSite.GetCommentList(int64(itemId), uint(userId), order, page, limit, offset)
	comments = provider.SanitizePublicComments(comments)

	return iris.Map{
		"items": comments,
		"total": total,
		// 同 resolveArchives：schema 声明了 page 字段，这里补上请求的页码。
		"page": page,
	}, nil
}

func resolveReviews(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	itemId, _ := p.Args["id"].(int)
	userId, _ := p.Args["user_id"].(int)
	order, _ := p.Args["order"].(string)
	limit, _ := p.Args["limit"].(int)
	if limit <= 0 {
		limit = 10
	}
	offset, _ := p.Args["offset"].(int)
	page, _ := p.Args["page"].(int)
	if page < 1 {
		page = 1
	}

	reviews, total := currentSite.GetOrderReviews(func(tx *gorm.DB) *gorm.DB {
		if userId > 0 {
			tx = tx.Where("user_id = ?", userId)
		}
		if itemId > 0 {
			tx = tx.Where("archive_id = ?", itemId)
		}
		return tx.Where("status = ?", 1)
	}, order, page, limit, offset)
	reviews = provider.SanitizePublicReviews(reviews)

	return iris.Map{
		"items": reviews,
		"total": total,
		// 同 resolveArchives：schema 声明了 page 字段，这里补上请求的页码。
		"page": page,
	}, nil
}

func resolveCurrency(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)

	return currentSite.Currency, nil
}

func resolveSystemSetting(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)

	return currentSite.ApiGetSystemSetting(), nil
}

func resolveContactSetting(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)

	return currentSite.ApiGetContactSetting(), nil
}

func resolveDiyFields(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	render := currentSite.Content.Editor == "markdown"
	if p.Args["render"] != nil {
		render, _ = p.Args["render"].(bool)
	}

	return currentSite.ApiGetDiyFields(render), nil
}

func resolveIndexSetting(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)

	return currentSite.ApiGetIndexSetting(), nil
}

func resolveGuestbookFields(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)

	return currentSite.ApiGetGuestbookFields(), nil
}

func resolveBanners(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	bannerType, _ := p.Args["type"].(string)
	if bannerType == "" {
		bannerType = "default"
	}
	banners, _ := currentSite.ApiGetBanners(bannerType)

	return banners, nil
}

func resolveLanguages(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)

	languages, _ := currentSite.ApiGetLanguages()

	return languages, nil
}

func resolveFriendLinks(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)

	friendLinks, _ := currentSite.GetLinkList()

	return friendLinks, nil
}

func resolveNavs(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	typeId, _ := p.Args["type_id"].(int)
	showType, _ := p.Args["show_type"].(string)
	if showType == "" {
		showType = "children"
	}
	if typeId <= 0 {
		typeId = 1
	}

	navs := currentSite.GetNavsFromCache(uint(typeId), showType)

	return navs, nil
}

// createReview 发布商品评价。
//
// 之前这里是 `// todo` 桩：直接 return nil, nil，接口回
// {"code":0,"data":{"createReview":null}} —— 报告成功，实际什么都没写库。
// 语义照抄 REST 的 POST /api/review/publish（controller/apiOrder.go 的
// ApiReviewPublish），但 GraphQL 是公开端点，两道闸门得在这里自己补：
//   - 登录态：REST 靠路由上的中间件，GraphQL 端点只解析不拦截；
//   - 商城模式：REST 用 middleware.ShopModeGuard（只对单路由生效）。
func createReview(p graphql.ResolveParams) (interface{}, error) {
	rootValue := p.Info.RootValue.(map[string]interface{})
	currentSite := rootValue["site"].(*provider.Website)
	ctx := rootValue["ctx"].(iris.Context)

	// 发评价必须登录，否则任何人都能刷评价。
	userId := ctx.Values().GetUintDefault("userId", 0)
	if userId == 0 {
		return nil, errors.New(currentSite.TplTr("ThisOperationRequiresLogin"))
	}
	// 商城模式闸门，与 middleware.ShopModeGuard 同一口径。
	if currentSite.System == nil || currentSite.System.ShopMode == 0 {
		return nil, errors.New("shop mode is not enabled")
	}

	content, _ := p.Args["content"].(string)
	if strings.TrimSpace(content) == "" {
		return nil, errors.New("review content is required")
	}
	score := argInt(p, "score")
	if score == 0 {
		// 与 REST 一致：没给分数按满分算。
		score = 5
	}
	if score < 1 || score > 5 {
		return nil, errors.New("review score must be between 1 and 5")
	}

	// 评价人一律以登录用户为准，忽略客户端传的 user_name / email
	// （REST 也是这么做的：req.UserName = user.RealName; req.Email = user.Email）。
	user, err := currentSite.GetUserInfoById(userId)
	if err != nil {
		return nil, err
	}

	orderId := argString(p, "order_id")
	archiveId := int64(argInt(p, "archive_id"))
	// 必须指明评价的是哪个商品：既避免写出「谁的商品都不是」的孤儿评价，
	// 也避免走更新分支（id > 0）时把原来的 archive_id 覆盖成 0
	// （SaveOrderReview 会用 req.ArchiveId 整字段覆盖）。
	if archiveId <= 0 && orderId == "" {
		return nil, errors.New("archive_id or order_id is required")
	}
	var order *model.Order
	if orderId != "" {
		order, err = currentSite.GetOrderInfoByOrderId(orderId)
		if err != nil {
			return nil, err
		}
		if order.UserId != userId {
			// 注意：语言包里没有 NoPermission / OrderStatusError 这两个键
			// （TplTr 找不到键时会原样返回键名），所以这里用确实存在的
			// InsufficientPermissions（9 个语言包都有）。
			return nil, errors.New(currentSite.TplTr("InsufficientPermissions"))
		}
		if order.HasReview == 1 {
			return nil, errors.New("order has already been reviewed")
		}
	}

	review := request.OrderReviewRequest{
		Id:           int64(argInt(p, "id")),
		UserId:       userId,
		OrderId:      orderId,
		ArchiveId:    archiveId,
		ArchiveSkuId: int64(argInt(p, "archive_sku_id")),
		Ip:           ctx.RemoteAddr(),
		UserName:     user.RealName,
		Email:        user.Email,
		Score:        score,
		Content:      content,
		Images:       argStringSlice(p, "images"),
		// 已登录的评价直接通过（与 REST 的 `if userId > 0 { review.Status = 1 }` 一致）。
		Status: 1,
	}

	if order != nil {
		// 订单场景：每件商品存一条（照抄 REST 的 newItem 复制逻辑）。
		var saved *model.OrderReview
		for _, v := range order.Details {
			newItem := review
			newItem.ArchiveId = v.GoodsId
			newItem.ArchiveSkuId = v.GoodsSkuId
			saved, err = currentSite.SaveOrderReview(&newItem)
			if err != nil {
				return nil, err
			}
		}
		if saved == nil {
			return nil, errors.New("order has no details")
		}
		// Review 类型暴露了 ip / email，与查询侧（resolveReviews → SanitizePublicReviews）
		// 保持一致：公开路径不回吐评价人的邮箱和 IP。
		return provider.SanitizePublicReview(saved), nil
	}

	saved, err := currentSite.SaveOrderReview(&review)
	if err != nil {
		return nil, err
	}

	return provider.SanitizePublicReview(saved), nil
}
