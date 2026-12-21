package provider

import (
	"encoding/json"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

func (w *Website) GetJsonLdSetting() *config.PluginJsonLdConfig {
	if w.PluginJsonLd == nil {
		return nil
	}
	if w.PluginJsonLd.OrganizationUrl == "" {
		w.PluginJsonLd.OrganizationUrl = w.System.BaseUrl
	} else if strings.Contains(w.PluginJsonLd.OrganizationUrl, "127.0.0.1") {
		w.PluginJsonLd.OrganizationUrl = w.System.BaseUrl
	}
	if w.PluginJsonLd.ContactNumber == "" {
		w.PluginJsonLd.ContactNumber = w.Contact.Cellphone
	}
	if len(w.PluginJsonLd.SocialProfiles) == 0 {
		var socialProfiles []string
		if w.Contact.Facebook != "" {
			socialProfiles = append(socialProfiles, w.Contact.Facebook)
		}
		if w.Contact.Twitter != "" {
			socialProfiles = append(socialProfiles, w.Contact.Twitter)
		}
		if w.Contact.Instagram != "" {
			socialProfiles = append(socialProfiles, w.Contact.Instagram)
		}
		if w.Contact.Youtube != "" {
			socialProfiles = append(socialProfiles, w.Contact.Youtube)
		}
		if w.Contact.Linkedin != "" {
			socialProfiles = append(socialProfiles, w.Contact.Linkedin)
		}
		if w.Contact.Pinterest != "" {
			socialProfiles = append(socialProfiles, w.Contact.Pinterest)
		}
		if w.Contact.Tiktok != "" {
			socialProfiles = append(socialProfiles, w.Contact.Tiktok)
		}
		w.PluginJsonLd.SocialProfiles = socialProfiles
	}

	return w.PluginJsonLd
}

func (w *Website) GetJsonLd(ctx iris.Context) string {
	if w.PluginJsonLd == nil || !w.PluginJsonLd.Open {
		return ""
	}

	viewData := ctx.GetViewData()
	webInfo, ok := viewData["webInfo"].(*response.WebInfo)
	if !ok {
		return ""
	}

	var jsonLdList []interface{}

	// 自定义 JSON-LD 优先：填了就整页按用户配置输出，不再自动生成。
	// 校验不过（非法 JSON / 顶层不是对象或数组 / 超长）时返回空串，回落自动生成。
	if custom := w.buildCustomJsonLd(viewData, webInfo); custom != "" {
		return custom
	}

	setting := w.GetJsonLdSetting()

	if setting.IncludeHomepage && webInfo.PageName == "index" {
		homepageLd := w.buildHomepageJsonLd()
		if homepageLd != nil {
			jsonLdList = append(jsonLdList, homepageLd)
		}
	}

	switch webInfo.PageName {
	case "archiveDetail":
		jsonLdList = append(jsonLdList, w.buildArchiveDetailJsonLd(viewData, webInfo)...)
	case "archiveList", "archiveIndex", "search", "tagIndex", "tag", "userDetail":
		jsonLdList = append(jsonLdList, w.buildListPageJsonLd(viewData, webInfo)...)
	case "pageDetail":
		jsonLdList = append(jsonLdList, w.buildPageDetailJsonLd(viewData, webInfo)...)
	case "placeDetail":
		jsonLdList = append(jsonLdList, w.buildPlaceDetailJsonLd(viewData, webInfo)...)
	}
	// FAQPage 不再从模板标签的 faqs 列表生成：改为读取 schema_role=faq 的
	// texts 自定义字段，由各页面构建器自己追加，避免同页出现两个 FAQPage。

	if len(jsonLdList) > 0 {
		var buf []byte
		if len(jsonLdList) == 1 {
			jsonLd := jsonLdList[0].(iris.Map)
			jsonLd["@context"] = "https://schema.org"
			buf, _ = json.MarshalIndent(jsonLd, "", "\t")
		} else {
			jsonLd := iris.Map{
				"@context": "https://schema.org",
				"@graph":   jsonLdList,
			}
			buf, _ = json.MarshalIndent(jsonLd, "", "\t")
		}
		return string(buf)
	}

	return ""
}

// jsonLdCurrency 返回结构化数据里的币种代码。站点未配置时用 USD 兜底，
// 避免把币种硬编码成 USD 而在人民币站点上给出错误报价。
func (w *Website) jsonLdCurrency() string {
	if w.Currency != nil {
		if c := strings.TrimSpace(w.Currency.Currency); c != "" {
			return c
		}
	}
	return "USD"
}

// buildAggregateRating 只在存在真实评分时生成 AggregateRating。
// 没有评分（或评分均值非法）时返回 nil，调用方不要写入该字段 ——
// 绝不根据评论数、文章 ID 或点赞数推算评分。
func buildAggregateRating(r *ArchiveRating) iris.Map {
	if r == nil || r.Count <= 0 || r.Average <= 0 {
		return nil
	}
	return iris.Map{
		"@type":       "AggregateRating",
		"ratingValue": math.Round(r.Average*10) / 10,
		"reviewCount": r.Count,
		"bestRating":  5,
		"worstRating": 1,
	}
}

// buildJsonLdReviews 生成详情页 JSON-LD 的 review 数组（最多 5 条）。
//
// 数据源优先级与评分聚合一致：
//  1. 商城订单评价（order_reviews，status=1）——优先；
//  2. 没有订单评价时回退到评论（comments，status=1）。
//
// 两者不混合：一篇文章有订单评价就只输出订单评价。
func (w *Website) buildJsonLdReviews(archiveId int64) []interface{} {
	// 1. 订单评价优先
	var orderReviews []*model.OrderReview
	err := w.DB.Where("archive_id = ? AND status = ?", archiveId, model.StatusOk).
		Order("id desc").Limit(5).Find(&orderReviews).Error
	if err == nil && len(orderReviews) > 0 {
		reviews := make([]interface{}, 0, len(orderReviews))
		for _, r := range orderReviews {
			if r == nil {
				continue
			}
			review := iris.Map{
				"@type":         "Review",
				"reviewBody":    r.Content,
				"datePublished": time.Unix(r.CreatedTime, 0).In(w.GetLocation()).Format(time.RFC3339),
				"author": iris.Map{
					"@type": "Person",
					"name":  r.UserName,
				},
			}
			if r.Score > 0 {
				review["reviewRating"] = iris.Map{
					"@type":       "Rating",
					"ratingValue": r.Score,
					"bestRating":  5,
					"worstRating": 1,
				}
			}
			if len(r.Images) > 0 {
				review["image"] = []string(r.Images)
			}
			reviews = append(reviews, review)
		}
		if len(reviews) > 0 {
			return reviews
		}
	}

	// 2. 评论兜底
	var comments []*model.Comment
	if err := w.DB.Where("archive_id = ? AND status = ?", archiveId, model.StatusOk).
		Order("id desc").Limit(5).Find(&comments).Error; err != nil {
		return nil
	}
	var reviews []interface{}
	for _, comment := range comments {
		if comment == nil {
			continue
		}
		review := iris.Map{
			"@type":         "Review",
			"reviewBody":    comment.Content,
			"datePublished": time.Unix(comment.CreatedTime, 0).In(w.GetLocation()).Format(time.RFC3339),
			"author": iris.Map{
				"@type": "Person",
				"name":  comment.UserName,
			},
		}
		if comment.Rating > 0 {
			// 评分只取用户实际填写的分数，不再用点赞数换算。
			review["reviewRating"] = iris.Map{
				"@type":       "Rating",
				"ratingValue": comment.Rating,
				"bestRating":  5,
				"worstRating": 1,
			}
		}
		reviews = append(reviews, review)
	}
	return reviews
}

func (w *Website) buildHomepageJsonLd() iris.Map {
	setting := w.GetJsonLdSetting()

	// 分发看 GEO 实体类型：实体配置说这是个人，就不能因为结构插件选的是
	// 「组织」而输出 Organization —— 那会让首页说自己是公司、关于页说是个人。
	var jsonLd iris.Map
	entity := w.GeoEntity()
	switch {
	case entity != nil && entity.IsPerson():
		jsonLd = w.buildPersonJsonLd()
	case entity == nil && setting.DataType == 2 && setting.PersonName != "":
		jsonLd = w.buildPersonJsonLd()
	default:
		jsonLd = w.buildOrganizationJsonLd()
	}

	if setting.IncludeSearch {
		jsonLd["potentialAction"] = iris.Map{
			"@type":       "SearchAction",
			"target":      w.System.BaseUrl + "/search?q={search_term_string}",
			"query-input": "required name=search_term_string",
		}
	}

	return jsonLd
}

func (w *Website) buildOrganizationJsonLd() iris.Map {
	setting := w.GetJsonLdSetting()

	orgType := "Organization"
	if setting.OrganizationType != "" {
		orgType = setting.OrganizationType
	}

	jsonLd := iris.Map{
		//	"@context": "https://schema.org",
		"@type": orgType,
	}

	if setting.OrganizationName != "" {
		jsonLd["name"] = setting.OrganizationName
	} else {
		jsonLd["name"] = w.System.SiteName
	}

	if setting.OrganizationLegalName != "" {
		jsonLd["legalName"] = setting.OrganizationLegalName
	}

	if setting.OrganizationUrl != "" {
		jsonLd["url"] = setting.OrganizationUrl
	} else {
		jsonLd["url"] = w.System.BaseUrl
	}
	jsonLd["@id"] = jsonLd["url"]

	if setting.LogoImage != "" {
		jsonLd["logo"] = setting.LogoImage
	} else if w.System.SiteLogo != "" {
		siteLogo := w.System.SiteLogo
		if !strings.HasPrefix(siteLogo, "http") && !strings.HasPrefix(siteLogo, "//") {
			siteLogo = w.PluginStorage.StorageUrl + siteLogo
		}
		jsonLd["logo"] = siteLogo
	}

	if len(setting.SocialProfiles) > 0 {
		jsonLd["sameAs"] = setting.SocialProfiles
	}

	if setting.ContactNumber != "" || setting.ContactUrl != "" || setting.ContactType != "" {
		contactPoint := iris.Map{
			"@type": "ContactPoint",
		}
		if setting.ContactNumber != "" {
			contactPoint["telephone"] = setting.ContactNumber
		}
		if setting.ContactUrl != "" {
			contactPoint["contactUrl"] = setting.ContactUrl
		}
		if setting.ContactType != "" {
			contactPoint["contactType"] = setting.ContactType
		}
		contactPoint["url"] = jsonLd["url"]

		jsonLd["contactPoint"] = contactPoint
	}

	if setting.GeoLatitude != "" && setting.GeoLongitude != "" {
		jsonLd["geo"] = iris.Map{
			"@type":     "GeoCoordinates",
			"latitude":  setting.GeoLatitude,
			"longitude": setting.GeoLongitude,
		}
	}

	if setting.StreetAddress != "" || setting.AddressLocality != "" || setting.AddressRegion != "" || setting.PostalCode != "" || setting.AddressCountry != "" {
		address := iris.Map{
			"@type": "PostalAddress",
		}
		if setting.StreetAddress != "" {
			address["streetAddress"] = setting.StreetAddress
		}
		if setting.AddressLocality != "" {
			address["addressLocality"] = setting.AddressLocality
		}
		if setting.AddressRegion != "" {
			address["addressRegion"] = setting.AddressRegion
		}
		if setting.PostalCode != "" {
			address["postalCode"] = setting.PostalCode
		}
		if setting.AddressCountry != "" {
			address["addressCountry"] = setting.AddressCountry
		}
		jsonLd["address"] = address
	}

	if len(setting.OpeningDayOfWeek) > 0 {
		openingHours := make([]iris.Map, 0)
		for _, day := range setting.OpeningDayOfWeek {
			hoursSpec := iris.Map{
				"@type":     "OpeningHoursSpecification",
				"dayOfWeek": day,
			}
			if setting.OpeningStartTime != "" && setting.OpeningEndTime != "" {
				hoursSpec["opens"] = setting.OpeningStartTime
				hoursSpec["closes"] = setting.OpeningEndTime
			}
			openingHours = append(openingHours, hoursSpec)
		}
		jsonLd["openingHoursSpecification"] = openingHours
	}

	if setting.PriceRange != "" {
		jsonLd["priceRange"] = setting.PriceRange
	}

	// GEO 实体是单一事实源：启用后由它覆盖实体身份字段（名称/法名/税号/
	// 地址/资质/sameAs 等），插件只继续提供实体配置里没有的营业信息。
	if e := w.GeoEntity(); e != nil {
		applyGeoOrganizationJsonLd(jsonLd, e)
	}

	return jsonLd
}

func (w *Website) buildPersonJsonLd() iris.Map {
	setting := w.GetJsonLdSetting()

	jsonLd := iris.Map{
		//	"@context": "https://schema.org",
		"@type": "Person",
	}

	if setting.PersonName != "" {
		jsonLd["name"] = setting.PersonName
	} else {
		jsonLd["name"] = w.System.SiteName
	}

	if setting.PersonJobTitle != "" {
		jsonLd["jobTitle"] = setting.PersonJobTitle
	}

	if setting.PersonImage != "" {
		jsonLd["image"] = setting.PersonImage
	}

	if setting.ContactUrl != "" {
		jsonLd["url"] = setting.ContactUrl
	} else {
		jsonLd["url"] = w.System.BaseUrl
	}

	if len(setting.SocialProfiles) > 0 {
		jsonLd["sameAs"] = setting.SocialProfiles
	}

	if e := w.GeoEntity(); e != nil {
		applyGeoPersonJsonLd(jsonLd, e)
	}

	return jsonLd
}

func (w *Website) buildBreadcrumbJsonLd(webInfo *response.WebInfo, crumbs []iris.Map) iris.Map {
	breadcrumbList := make([]iris.Map, 0, len(crumbs))
	for i, crumb := range crumbs {
		breadcrumbList = append(breadcrumbList, iris.Map{
			"@type":    "ListItem",
			"position": i + 1,
			"name":     crumb["name"],
			"item":     crumb["link"],
		})
	}

	return iris.Map{
		// "@context":        "https://schema.org",
		"@id":             webInfo.CanonicalUrl + "#breadcrumb",
		"@type":           "BreadcrumbList",
		"itemListElement": breadcrumbList,
	}
}

func (w *Website) buildArchiveDetailJsonLd(viewData map[string]interface{}, webInfo *response.WebInfo) []interface{} {
	var jsonLdList []interface{}
	setting := w.GetJsonLdSetting()

	archive, ok := viewData["archive"].(*model.Archive)
	if !ok {
		return nil
	}

	module := w.GetModuleFromCache(archive.ModuleId)
	var schemaType string

	for _, modSchema := range setting.Module {
		if modSchema.Id == module.Id {
			schemaType = modSchema.SchemaType
			break
		}
	}

	category, _ := viewData["category"].(*model.Category)
	if category != nil {
		for _, catSchema := range setting.Category {
			if catSchema.Id == category.Id {
				if catSchema.SchemaType != "" {
					schemaType = catSchema.SchemaType
				}
				break
			}
		}
	}

	if schemaType == "" {
		schemaType = w.defaultDetailSchemaType(archive)
	}

	webPage := iris.Map{
		// "@context": "https://schema.org",
		"@type":      "WebPage",
		"@id":        webInfo.CanonicalUrl,
		"url":        webInfo.CanonicalUrl,
		"name":       archive.Title,
		"inLanguage": w.System.Language,
		"mainEntity": iris.Map{"@id": webInfo.CanonicalUrl + "#" + schemaType},
	}

	if setting.IncludeBreadcrumb {
		crumbs := w.buildCrumbs(viewData, webInfo)
		if len(crumbs) > 0 {
			jsonLdList = append(jsonLdList, w.buildBreadcrumbJsonLd(webInfo, crumbs))
			webPage["breadcrumb"] = iris.Map{"@id": webInfo.CanonicalUrl + "#breadcrumb"}
		}
	}

	if setting.DataType == 2 && setting.PersonName != "" {
		jsonLdList = append(jsonLdList, w.buildPersonJsonLd())
	} else {
		jsonLdList = append(jsonLdList, w.buildOrganizationJsonLd())
	}

	// 属性（认证/MOQ/材质…）与问答都来自 schema_role 标记的自定义字段。
	// 没有标记的站点在这里拿到 nil，不产生额外查询。
	extra := w.jsonLdArchiveExtra(archive)

	detailLd := w.buildDetailJsonLd(schemaType, archive, webInfo, category, viewData, extra)
	if detailLd == nil {
		// 该类型必须有自己的数据源（HowTo 步骤 / FAQPage 问答 / Recipe…），
		// 数据不足时不输出只有 name 的空壳，回落文章/商品，保证页面仍有主实体。
		schemaType = w.defaultDetailSchemaType(archive)
		webPage["mainEntity"] = iris.Map{"@id": webInfo.CanonicalUrl + "#" + schemaType}
		detailLd = w.buildDetailJsonLd(schemaType, archive, webInfo, category, viewData, extra)
	}
	if detailLd != nil {
		jsonLdList = append(jsonLdList, detailLd)
	}
	jsonLdList = append(jsonLdList, webPage)

	// FAQ 是页面上的问答块，独立成节点，不抢占主实体类型。
	if faqLd := buildFaqPageJsonLd(jsonLdFaqItems(extra), webInfo); faqLd != nil {
		jsonLdList = append(jsonLdList, faqLd)
	}

	return jsonLdList
}

// defaultDetailSchemaType 返回详情页的默认主实体类型。
// 产品判定走 modules.kind，不硬编码 id==2：判错会让 Product 静默退化成 Article。
func (w *Website) defaultDetailSchemaType(archive *model.Archive) string {
	if w.IsProductModule(archive.ModuleId) {
		return "Product"
	}
	return "Article"
}

// buildJsonLdAuthorNode 组装 author 节点。
//
// setting.Author / AuthorUrl 是全站单值，所有文章共用一个作者；但文章本身带
// 真实作者（archives.user_id），能查到用户时优先用用户信息，查不到（user 为
// nil）才回落到全站设置。两边都没有真实姓名时返回 nil —— 不输出空的 author 节点。
func buildJsonLdAuthorNode(setting *config.PluginJsonLdConfig, user *model.User) iris.Map {
	if user != nil {
		// RealName 是用户自填的显示名，UserName 是登录名；显示名更适合当作者名。
		name := strings.TrimSpace(user.RealName)
		if name == "" {
			name = strings.TrimSpace(user.UserName)
		}
		if name != "" {
			author := iris.Map{"@type": "Person", "name": name}
			if user.AvatarURL != "" {
				author["image"] = user.AvatarURL
			}
			// 真人作者带自己的主页与简介，比只给一个名字更能支撑 E-E-A-T；
			// 这些列可能为空（老数据），空就不输出。
			if user.Link != "" {
				author["url"] = user.Link
			}
			if user.JobTitle != "" {
				author["jobTitle"] = user.JobTitle
			}
			if user.Introduce != "" {
				author["description"] = user.Introduce
			}
			// 资质（hasCredential）与社交账号（sameAs）是「这个人凭什么可信」的证据，
			// 比 jobTitle 一个头衔更能支撑 E-E-A-T。没填就不输出——
			// 空数组在结构化数据里等于「声明他有 0 条资质」，比不给更糟。
			if lines := authorLines(user.Credentials); len(lines) > 0 {
				credentials := make([]iris.Map, 0, len(lines))
				for _, line := range lines {
					credentials = append(credentials, iris.Map{
						"@type": "EducationalOccupationalCredential",
						"name":  line,
					})
				}
				author["hasCredential"] = credentials
			}
			if lines := authorLines(user.SocialProfiles); len(lines) > 0 {
				author["sameAs"] = lines
			}
			return author
		}
	}
	if setting == nil || setting.Author == "" {
		return nil
	}
	author := iris.Map{"@type": "Person", "name": setting.Author}
	if setting.AuthorUrl != "" {
		author["url"] = setting.AuthorUrl
	}
	if setting.AuthorJobTitle != "" {
		author["jobTitle"] = setting.AuthorJobTitle
	}
	// 全站兜底作者也能带资质/简介/社交账号，否则「站点只有一个主编」的场景
	// （作者没建用户账号）永远输出不出这些信号。
	if setting.AuthorImage != "" {
		author["image"] = setting.AuthorImage
	}
	if setting.AuthorDescription != "" {
		author["description"] = setting.AuthorDescription
	}
	if lines := nonEmptyStrings(setting.AuthorSameAs); len(lines) > 0 {
		author["sameAs"] = lines
	}

	return author
}

// getJsonLdAuthorUser 按文章的作者 ID 取作者信息，查不到就返回 nil。
//
// 刻意不走 GetUserInfoById：那条路径会重写缩略图、生成用户主页链接、再查一次
// 用户扩展表，结构化数据一样也用不上，纯属给每次详情页渲染多压几次查询。
// 这里只取 author 节点要用的列，走主键。
func (w *Website) getJsonLdAuthorUser(userId uint) *model.User {
	if userId == 0 || w.DB == nil {
		return nil
	}
	var user model.User
	// job_title / introduce / credentials / social_profiles 用于作者资质，
	// url_token 用于作者主页链接。
	// 这段列清单漏一列不会报错，只会永远读到空串——资质与社交账号因此要在
	// jsonLd_author_credential_test.go 里单独钉一次（源码断言）。
	if err := w.DB.Select("id", "user_name", "real_name", "avatar_url", "introduce", "job_title", "credentials", "social_profiles", "url_token").
		Where(dialect.Q(w.DB, "`id` = ?"), userId).Take(&user).Error; err != nil {
		return nil
	}
	// 库里存的是相对路径（/uploads/a.png），结构化数据里的 image 必须是绝对 URL：
	// 消费方按 JSON 所在域解析相对路径，CMS 放在子目录或独立域名时就会指错。
	// 只在这一处转换，buildJsonLdAuthorNode 保持纯函数。
	if w.PluginStorage != nil {
		user.AvatarURL = user.GetThumb(w.PluginStorage.StorageUrl)
	}
	if user.UrlToken != "" && w.System != nil {
		user.Link = w.GetUrl(PatternPeople, &user, 0)
	}

	return &user
}

func (w *Website) buildDetailJsonLd(schemaType string, archive *model.Archive, webInfo *response.WebInfo, category *model.Category, viewData map[string]any, extra map[string]*config.CustomField) iris.Map {
	setting := w.GetJsonLdSetting()

	jsonLd := iris.Map{
		// "@context": "https://schema.org",
		"@id":   webInfo.CanonicalUrl + "#" + schemaType,
		"@type": schemaType,
	}

	switch schemaType {
	case "Product":
		jsonLd["name"] = archive.Title
		jsonLd["sku"] = strconv.Itoa(int(archive.Id))

		if setting.DefaultBrand != "" {
			jsonLd["brand"] = iris.Map{
				"@type": "Brand",
				"name":  setting.DefaultBrand,
			}
		}

		if setting.OrganizationName != "" {
			jsonLd["manufacturer"] = iris.Map{
				"@type": "Organization",
				"name":  setting.OrganizationName,
			}
		}

		if archive.Description != "" {
			jsonLd["description"] = archive.Description
		}

		if len(archive.Images) > 0 {
			jsonLd["image"] = archive.Images
		} else if setting.DefaultImage != "" {
			jsonLd["image"] = setting.DefaultImage
		} else if w.System.SiteLogo != "" {
			// 使用站点Logo
			jsonLd["image"] = w.System.SiteLogo
		}

		// 只有价格大于0，才显示offer
		if archive.Price > 0 {
			availability := "https://schema.org/InStock"
			itemCondition := "https://schema.org/NewCondition"
			if archive.Stock <= 0 {
				availability = "https://schema.org/OutOfStock"
			} else if archive.Stock < 10 {
				availability = "https://schema.org/LowStock"
			}

			offers := iris.Map{
				"@type":         "Offer",
				"priceCurrency": w.jsonLdCurrency(),
				"availability":  availability,
				"itemCondition": itemCondition,
				"category":      category.Title,
				"url":           webInfo.CanonicalUrl,
			}
			if archive.Price > 0 {
				offers["price"] = fmt.Sprintf("%.2f", float32(archive.Price)/100.00)
				// 不输出 priceValidUntil：价格长期有效，凭当前时间推算一年后
				// 是编造的日期，Google 会把过期日期当成价格失效信号。
			}
			if archive.Stock > 0 {
				offers["inventoryLevel"] = iris.Map{
					"@type": "QuantitativeValue",
					"value": archive.Stock,
				}
			}
			jsonLd["offers"] = offers
		}

		// 评分只来自真实评价：已审核且填写了 1-5 分。没有评分时不输出
		// aggregateRating，绝不用评论数/文章 ID 拼出评分。
		ratings := w.GetArchiveRatings([]int64{int64(archive.Id)})
		if ratingLd := buildAggregateRating(ratings[int64(archive.Id)]); ratingLd != nil {
			jsonLd["aggregateRating"] = ratingLd
		}

		if setting.OrganizationName != "" {
			jsonLd["seller"] = iris.Map{
				"@type": "Organization",
				"name":  setting.OrganizationName,
			}
		}

	case "FAQPage", "Recipe", "Course", "Event", "Person", "Place":
		// 这些类型必须有专属数据（问答/配方/课程…）。当前 FAQ 由独立节点输出、
		// 其余类型没有数据源；没有数据就返回 nil，由调用方回落，绝不输出空壳。
		return nil

	case "HowTo":
		// 步骤来自 schema_role=howto_steps 的 timeline 自定义字段（模型字段，
		// 值随 GetArchiveExtra 一起来）。没标记、类型不对、或没填步骤 → 回落。
		steps := buildJsonLdHowToStepsFromFields(jsonLdSortedExtraFields(extra), func(field *config.CustomField) interface{} {
			return field.Value
		})
		if len(steps) == 0 {
			return nil
		}
		jsonLd["name"] = archive.Title
		jsonLd["step"] = steps

	default:
		if schemaType == "Article" || strings.HasSuffix(schemaType, "Article") || schemaType == "BlogPosting" || schemaType == "NewsArticle" {
			jsonLd["headline"] = archive.Title
		} else {
			jsonLd["name"] = archive.Title
		}
	}

	// 认证/MOQ/材质这类属性来自 schema_role=property 的自定义字段，
	// 统一输出成 PropertyValue，避免为每个行业加表列。
	if props := buildJsonLdPropertyValues(extra); len(props) > 0 {
		jsonLd["additionalProperty"] = props
	}

	if archive.Description != "" {
		jsonLd["description"] = archive.Description
	}

	if len(archive.Images) > 0 {
		jsonLd["image"] = archive.Images
	} else if setting.DefaultImage != "" {
		jsonLd["image"] = setting.DefaultImage
	}

	if archive.CreatedTime > 0 {
		jsonLd["datePublished"] = time.Unix(archive.CreatedTime, 0).In(w.GetLocation()).Format(time.RFC3339)
	}
	if archive.UpdatedTime > 0 {
		jsonLd["dateModified"] = time.Unix(archive.UpdatedTime, 0).In(w.GetLocation()).Format(time.RFC3339)
	}

	if setting.IncludeAuthor {
		// 有真实作者就用作者本人，没有才用全站配置里的作者。
		if author := buildJsonLdAuthorNode(setting, w.getJsonLdAuthorUser(archive.UserId)); author != nil {
			jsonLd["author"] = author
		}
	}

	if category != nil {
		if schemaType == "Article" || strings.HasSuffix(schemaType, "Article") || schemaType == "BlogPosting" || schemaType == "NewsArticle" {
			jsonLd["articleSection"] = category.Title
		} else if schemaType != "Product" {
			jsonLd["category"] = category.Title
		}
		if len(category.Parents) > 0 {
			jsonLd["genre"] = category.Parents[len(category.Parents)-1].Title
		}
	}

	// 评价/评论：优先订单评价（/product/review），没有订单评价时回退评论。
	if setting.IncludeComments {
		if reviews := w.buildJsonLdReviews(archive.Id); len(reviews) > 0 {
			jsonLd["review"] = reviews
		}
	}

	return jsonLd
}

func (w *Website) buildListPageJsonLd(viewData map[string]interface{}, webInfo *response.WebInfo) []interface{} {
	var jsonLdList []interface{}
	setting := w.GetJsonLdSetting()

	listType := "CollectionPage"
	schemaType := "Article"

	module, _ := viewData["module"].(*model.Module)
	if module != nil {
		for _, modSchema := range setting.Module {
			if modSchema.Id == module.Id {
				if modSchema.ListType != "" {
					listType = modSchema.ListType
				}
				if modSchema.SchemaType != "" {
					schemaType = modSchema.SchemaType
				}
				break
			}
		}
	}

	category, _ := viewData["category"].(*model.Category)
	if category != nil {
		for _, catSchema := range setting.Category {
			if catSchema.Id == category.Id {
				if catSchema.ListType != "" {
					listType = catSchema.ListType
				}
				if catSchema.SchemaType != "" {
					schemaType = catSchema.SchemaType
				}
				break
			}
		}
	}

	crumbs := w.buildCrumbs(viewData, webInfo)
	if setting.IncludeBreadcrumb && len(crumbs) > 0 {
		jsonLdList = append(jsonLdList, w.buildBreadcrumbJsonLd(webInfo, crumbs))
	}

	if setting.DataType == 2 && setting.PersonName != "" {
		jsonLdList = append(jsonLdList, w.buildPersonJsonLd())
	} else {
		jsonLdList = append(jsonLdList, w.buildOrganizationJsonLd())
	}

	listLd := iris.Map{
		// "@context": "https://schema.org",
		"@type": listType,
		"name":  webInfo.Title,
		"url":   webInfo.CanonicalUrl,
		"@id":   webInfo.CanonicalUrl,
	}
	if listType == "DetailedItemList" {
		listLd["@type"] = "CollectionPage"
	}

	if webInfo.Description != "" {
		listLd["description"] = webInfo.Description
	}

	listData, ok := viewData["listData"].([]*model.Archive)
	if ok && len(listData) > 0 {
		itemList := w.buildItemList(listData, listType, schemaType)
		if itemList != nil {
			if category != nil {
				itemList["name"] = category.Title
				if category.Description != "" {
					itemList["description"] = category.Description
				}
			}
			listLd["mainEntity"] = itemList
		}
	}

	jsonLdList = append(jsonLdList, listLd)

	// 分类页/模型页上的问答块：数据来自该分类模型 schema_role=faq 的 texts 字段。
	if category != nil {
		if faqLd := buildFaqPageJsonLd(w.jsonLdCategoryFaqItems(category), webInfo); faqLd != nil {
			jsonLdList = append(jsonLdList, faqLd)
		}
	}

	return jsonLdList
}

func (w *Website) buildItemList(archives []*model.Archive, listType string, schemaType string) iris.Map {
	if len(archives) == 0 {
		return nil
	}

	itemListElement := make([]iris.Map, 0, len(archives))
	// 列表页一次批量取真实评分，避免每条 Product 都查一次库。
	archiveIds := make([]int64, 0, len(archives))
	for _, archive := range archives {
		archiveIds = append(archiveIds, int64(archive.Id))
	}
	ratingMap := w.GetArchiveRatings(archiveIds)
	for i, archive := range archives {
		item := iris.Map{
			"@type":    "ListItem",
			"position": i + 1,
		}
		if listType == "DetailedItemList" || listType == "CollectionPage" {
			// 更丰富的结构
			setting := w.GetJsonLdSetting()
			subItem := iris.Map{}
			if schemaType == "Product" {
				subItem["@type"] = "Product"
				subItem["sku"] = strconv.Itoa(int(archive.Id))

				if setting.DefaultBrand != "" {
					subItem["brand"] = iris.Map{
						"@type": "Brand",
						"name":  setting.DefaultBrand,
					}
				}

				if setting.OrganizationName != "" {
					subItem["manufacturer"] = iris.Map{
						"@type": "Organization",
						"name":  setting.OrganizationName,
					}
				}

				availability := "https://schema.org/InStock"
				itemCondition := "https://schema.org/NewCondition"
				if archive.Stock <= 0 {
					availability = "https://schema.org/OutOfStock"
				} else if archive.Stock < 10 {
					availability = "https://schema.org/LowStock"
				}

				offers := iris.Map{
					"@type":         "Offer",
					"priceCurrency": w.jsonLdCurrency(),
					"availability":  availability,
					"itemCondition": itemCondition,
					"url":           archive.Link,
				}
				if archive.Price > 0 {
					offers["price"] = fmt.Sprintf("%.2f", float32(archive.Price)/100.00)
					// 不输出 priceValidUntil，理由同详情页：一年后的日期是编造的。
				} else {
					// AggregateOffer
					offers["@type"] = "AggregateOffer"
					offers["offerCount"] = 0
				}
				if archive.Stock > 0 && archive.Stock < 1000 {
					offers["inventoryLevel"] = iris.Map{
						"@type": "QuantitativeValue",
						"value": archive.Stock,
					}
				}
				subItem["offers"] = offers
				if ratingLd := buildAggregateRating(ratingMap[int64(archive.Id)]); ratingLd != nil {
					subItem["aggregateRating"] = ratingLd
				}
			} else {
				subItem["@type"] = schemaType
			}
			subItem["name"] = archive.Title
			subItem["url"] = archive.Link
			if archive.Description != "" {
				subItem["description"] = archive.Description
			}
			if len(archive.Logo) > 0 {
				subItem["image"] = archive.Logo
			} else if setting.DefaultImage != "" {
				subItem["image"] = setting.DefaultImage
			}
			if archive.CreatedTime > 0 {
				subItem["datePublished"] = time.Unix(archive.CreatedTime, 0).In(w.GetLocation()).Format(time.RFC3339)
			}
			if archive.UpdatedTime > 0 {
				subItem["dateModified"] = time.Unix(archive.UpdatedTime, 0).In(w.GetLocation()).Format(time.RFC3339)
			}

			item["item"] = subItem
		} else {
			item["name"] = archive.Title
			item["item"] = archive.Link
		}
		itemListElement = append(itemListElement, item)
	}

	return iris.Map{
		"@type":           "ItemList",
		"numberOfItems":   len(archives),
		"itemListElement": itemListElement,
	}
}

func (w *Website) buildPageDetailJsonLd(viewData map[string]interface{}, webInfo *response.WebInfo) []interface{} {
	var jsonLdList []interface{}
	setting := w.GetJsonLdSetting()

	page, ok := viewData["page"].(*model.Category)
	if !ok {
		return nil
	}

	crumbs := w.buildCrumbs(viewData, webInfo)
	if setting.IncludeBreadcrumb && len(crumbs) > 0 {
		jsonLdList = append(jsonLdList, w.buildBreadcrumbJsonLd(webInfo, crumbs))
	}

	if setting.DataType == 2 && setting.PersonName != "" {
		jsonLdList = append(jsonLdList, w.buildPersonJsonLd())
	} else {
		jsonLdList = append(jsonLdList, w.buildOrganizationJsonLd())
	}

	schemaType := "WebPage"

	for _, catSchema := range setting.Category {
		if catSchema.Id == page.Id {
			if catSchema.SchemaType != "" {
				schemaType = catSchema.SchemaType
			}
			break
		}
	}

	isAboutPage := page.Id == setting.AboutPageId
	isContactPage := page.Id == setting.ContactPageId
	if isAboutPage {
		schemaType = "AboutPage"
	} else if isContactPage {
		schemaType = "ContactPage"
	}

	// 单页/分类的步骤与问答同样来自模型的 category_fields（值在 categories.extra，
	// 读取不需要额外查询）。配了必须有专属数据的类型却拿不到数据时回落 WebPage，
	// 不能输出只有 name/url 的空壳 HowTo/FAQPage。
	pageFaqs := w.jsonLdCategoryFaqItems(page)
	pageSteps := buildJsonLdHowToStepsFromFields(w.jsonLdCategoryFields(page), func(field *config.CustomField) interface{} {
		return page.Extra[field.FieldName]
	})
	hasOwnPageData := false
	if schemaType == "HowTo" {
		hasOwnPageData = len(pageSteps) > 0
	} else if schemaType == "FAQPage" {
		hasOwnPageData = len(pageFaqs) > 0
	}
	schemaType = jsonLdPageSchemaTypeOrFallback(schemaType, hasOwnPageData)

	pageLd := iris.Map{
		// "@context": "https://schema.org",
		"@type": schemaType,
		"name":  page.Title,
		"url":   webInfo.CanonicalUrl,
	}

	if schemaType == "HowTo" && len(pageSteps) > 0 {
		pageLd["step"] = pageSteps
	}

	if page.Description != "" {
		pageLd["description"] = page.Description
	}

	if len(page.Images) > 0 {
		pageLd["image"] = page.Images
	} else if page.Logo != "" {
		pageLd["image"] = page.Logo
	} else if setting.DefaultImage != "" {
		pageLd["image"] = setting.DefaultImage
	}

	if page.CreatedTime > 0 {
		pageLd["datePublished"] = time.Unix(page.CreatedTime, 0).In(w.GetLocation()).Format(time.RFC3339)
	}
	if page.UpdatedTime > 0 {
		pageLd["dateModified"] = time.Unix(page.UpdatedTime, 0).In(w.GetLocation()).Format(time.RFC3339)
	}

	if isAboutPage {
		if setting.DataType == 2 && setting.PersonName != "" {
			pageLd["mainEntity"] = w.buildPersonJsonLd()
		} else {
			pageLd["mainEntity"] = w.buildOrganizationJsonLd()
		}
	}

	if isContactPage || isAboutPage {
		if setting.GeoLatitude != "" && setting.GeoLongitude != "" {
			pageLd["geo"] = iris.Map{
				"@type":     "GeoCoordinates",
				"latitude":  setting.GeoLatitude,
				"longitude": setting.GeoLongitude,
			}
		}
		if setting.StreetAddress != "" || setting.AddressLocality != "" || setting.AddressRegion != "" || setting.PostalCode != "" || setting.AddressCountry != "" {
			address := iris.Map{
				"@type": "PostalAddress",
			}
			if setting.StreetAddress != "" {
				address["streetAddress"] = setting.StreetAddress
			}
			if setting.AddressLocality != "" {
				address["addressLocality"] = setting.AddressLocality
			}
			if setting.AddressRegion != "" {
				address["addressRegion"] = setting.AddressRegion
			}
			if setting.PostalCode != "" {
				address["postalCode"] = setting.PostalCode
			}
			if setting.AddressCountry != "" {
				address["addressCountry"] = setting.AddressCountry
			}
			pageLd["address"] = address
		}
	}

	if isContactPage {
		if setting.ContactNumber != "" {
			pageLd["telephone"] = setting.ContactNumber
		}
		if setting.ContactUrl != "" {
			pageLd["url"] = setting.ContactUrl
		}
		if setting.ContactType != "" {
			pageLd["contactType"] = setting.ContactType
		}
		contactOption := iris.Map{}
		if setting.ContactNumber != "" {
			contactOption["telephone"] = setting.ContactNumber
		}
		if setting.ContactType != "" {
			contactOption["contactType"] = setting.ContactType
		}
		if len(contactOption) > 0 {
			contactOption["@type"] = "ContactPoint"
			pageLd["contactPoint"] = contactOption
		}
	}

	// 单页/分类是 *model.Category，没有 user_id（作者只落在 archives 上），
	// 这里只能走全站作者；但仍统一走同一个构造函数，避免两处规则各写一份。
	if setting.IncludeAuthor {
		if author := buildJsonLdAuthorNode(setting, nil); author != nil {
			pageLd["author"] = author
		}
	}

	if len(page.Parents) > 0 {
		pageLd["genre"] = page.Parents[len(page.Parents)-1].Title
	}

	pageLd["mainEntityOfPage"] = iris.Map{
		"@type": "WebPage",
		"@id":   webInfo.CanonicalUrl,
	}

	// 单页/分类页的属性与问答同样来自模型的 category_fields（值在 categories.extra）。
	if props := w.jsonLdCategoryPropertyValues(page); len(props) > 0 {
		pageLd["additionalProperty"] = props
	}

	jsonLdList = append(jsonLdList, pageLd)

	if faqLd := buildFaqPageJsonLd(pageFaqs, webInfo); faqLd != nil {
		jsonLdList = append(jsonLdList, faqLd)
	}

	return jsonLdList
}

func (w *Website) buildCrumbs(viewData map[string]interface{}, webInfo *response.WebInfo) []iris.Map {
	var crumbs []iris.Map

	crumbs = append(crumbs, iris.Map{
		"name": w.TplTr("Home"),
		"link": w.GetUrl("index", nil, 0),
	})

	switch webInfo.PageName {
	case "archiveIndex":
		if module, ok := viewData["module"].(*model.Module); ok {
			crumbs = append(crumbs, iris.Map{
				"name": module.Title,
				"link": w.GetUrl("archiveIndex", module, 0),
			})
		}
	case "archiveList":
		if category, ok := viewData["category"].(*model.Category); ok {
			if category.Parents != nil {
				for _, parent := range category.Parents {
					parentCat := w.GetCategoryFromCache(parent.Id)
					if parentCat.Link == "" {
						parentCat.Link = w.GetUrl("category", parentCat, 0)
					}
					crumbs = append(crumbs, iris.Map{
						"name": parentCat.Title,
						"link": parentCat.Link,
					})
				}
			}
			crumbs = append(crumbs, iris.Map{
				"name": category.Title,
				"link": w.GetUrl("category", category, 0),
			})
		}
	case "archiveDetail":
		if archive, ok := viewData["archive"].(*model.Archive); ok {
			categories := w.GetParentCategories(archive.CategoryId)
			for _, cat := range categories {
				crumbs = append(crumbs, iris.Map{
					"name": cat.Title,
					"link": w.GetUrl("category", cat, 0),
				})
			}
			crumbs = append(crumbs, iris.Map{
				"name": archive.Title,
				"link": w.GetUrl("archive", archive, 0),
			})
		}
	case "pageDetail":
		if page, ok := viewData["page"].(*model.Category); ok {
			crumbs = append(crumbs, iris.Map{
				"name": page.Title,
				"link": w.GetUrl("page", page, 0),
			})
		}
	}

	return crumbs
}

// jsonLdFaqItem 是 FAQPage 的一条问答。
// 来源固定为 schema_role=faq 的 texts 字段：条目 key=问题、value（多值取展示文本）=答案。
type jsonLdFaqItem struct {
	Question string
	Answer   string
}

// jsonLdArchiveExtra 只在模型声明了 schema_role 时才读自定义字段。
// GetArchiveExtra 是一次带 60s 缓存的模块表查询，没配结构化数据的站点不该付这笔开销。
func (w *Website) jsonLdArchiveExtra(archive *model.Archive) map[string]*config.CustomField {
	if archive == nil {
		return nil
	}
	module := w.GetModuleFromCache(archive.ModuleId)
	if module == nil || len(module.Fields) == 0 {
		return nil
	}
	for i := range module.Fields {
		if jsonLdNormalizeSchemaRole(&module.Fields[i]) != "" {
			return w.GetArchiveExtra(archive.ModuleId, archive.Id, true)
		}
	}
	return nil
}

// jsonLdNormalizeSchemaRole 校验 schema_role 与字段类型是否匹配，不匹配返回空串。
// fail closed：配错（例如把 image 标成 property）不会静默产出错误节点。
func jsonLdNormalizeSchemaRole(field *config.CustomField) string {
	if field == nil {
		return ""
	}
	switch role := strings.ToLower(strings.TrimSpace(field.SchemaRole)); role {
	case config.SchemaRoleProperty:
		switch field.Type {
		case config.CustomFieldTypeText, config.CustomFieldTypeTextarea, config.CustomFieldTypeNumber,
			config.CustomFieldTypeRadio, config.CustomFieldTypeSelect, config.CustomFieldTypeDate,
			config.CustomFieldTypeTime, config.CustomFieldTypeDatetime, config.CustomFieldTypeColor,
			config.CustomFieldTypeFile:
			return role
		}
	case config.SchemaRoleFaq:
		if field.Type == config.CustomFieldTypeTexts {
			return role
		}
	case config.SchemaRoleHowToSteps:
		if field.Type == config.CustomFieldTypeTimeline {
			return role
		}
	case config.SchemaRolePoints:
		if field.Type == config.CustomFieldTypeTexts {
			return role
		}
	}
	return ""
}

// jsonLdScalarText 把标量字段值转成字符串。空值、0、复合类型（图片/时间线/texts）
// 一律不输出，避免给没填的字段产出 PropertyValue。
func jsonLdScalarText(v interface{}) (string, bool) {
	switch t := v.(type) {
	case string:
		t = strings.TrimSpace(t)
		return t, t != ""
	case []byte:
		s := strings.TrimSpace(string(t))
		return s, s != ""
	case int:
		return strconv.Itoa(t), t != 0
	case int32:
		return strconv.FormatInt(int64(t), 10), t != 0
	case int64:
		return strconv.FormatInt(t, 10), t != 0
	case uint:
		return strconv.FormatUint(uint64(t), 10), t != 0
	case uint64:
		return strconv.FormatUint(t, 10), t != 0
	case float32:
		if t == 0 {
			return "", false
		}
		return strconv.FormatFloat(float64(t), 'f', -1, 32), true
	case float64:
		if t == 0 {
			return "", false
		}
		return strconv.FormatFloat(t, 'f', -1, 64), true
	}
	return "", false
}

// buildJsonLdPropertyValues 从 archive 自定义字段（已带字段定义与值）生成 additionalProperty。
func buildJsonLdPropertyValues(extra map[string]*config.CustomField) []iris.Map {
	return buildJsonLdPropertyValuesFromFields(jsonLdSortedExtraFields(extra), func(field *config.CustomField) interface{} {
		return field.Value
	})
}

func buildJsonLdPropertyValuesFromFields(defs []*config.CustomField, get func(*config.CustomField) interface{}) []iris.Map {
	props := make([]iris.Map, 0, len(defs))
	for _, field := range defs {
		if jsonLdNormalizeSchemaRole(field) != config.SchemaRoleProperty {
			continue
		}
		value, ok := jsonLdScalarText(get(field))
		if !ok {
			continue
		}
		name := strings.TrimSpace(field.Name)
		if name == "" {
			name = field.FieldName
		}
		if name == "" {
			continue
		}
		props = append(props, iris.Map{
			"@type": "PropertyValue",
			"name":  name,
			"value": value,
		})
	}
	if len(props) == 0 {
		return nil
	}
	return props
}

// jsonLdFaqItems 从 archive 自定义字段里取 schema_role=faq 的 texts 条目。
func jsonLdFaqItems(extra map[string]*config.CustomField) []jsonLdFaqItem {
	return jsonLdFaqItemsFromFields(jsonLdSortedExtraFields(extra), func(field *config.CustomField) interface{} {
		return field.Value
	})
}

// jsonLdSortedExtraFields 把 extra 收敛成按 field_name 排序的切片。
//
// map 遍历顺序随机，同一页面两次渲染可能产出不同的 additionalProperty / 步骤
// 顺序；排序后输出只取决于字段名，既稳定也便于测试断言。nil 字段排在最后。
func jsonLdSortedExtraFields(extra map[string]*config.CustomField) []*config.CustomField {
	if len(extra) == 0 {
		return nil
	}
	defs := make([]*config.CustomField, 0, len(extra))
	for _, field := range extra {
		defs = append(defs, field)
	}
	sort.Slice(defs, func(i, j int) bool {
		if defs[i] == nil {
			return false
		}
		if defs[j] == nil {
			return true
		}
		return defs[i].FieldName < defs[j].FieldName
	})
	return defs
}

// jsonLdTimelineValue 兼容 timeline 值的三种形态：
//   - config.TimelineField / *config.TimelineField：archive extra（GetArchiveExtra 解析后）；
//   - string：库里存的原始 JSON；
//   - map：categories.extra 这类整体 JSON 反序列化出来的通用 map。
func jsonLdTimelineValue(v interface{}) (config.TimelineField, bool) {
	switch t := v.(type) {
	case config.TimelineField:
		return t, true
	case *config.TimelineField:
		if t != nil {
			return *t, true
		}
	case string:
		if strings.TrimSpace(t) == "" {
			return config.TimelineField{}, false
		}
		var out config.TimelineField
		if json.Unmarshal([]byte(t), &out) == nil {
			return out, true
		}
	case map[string]interface{}:
		if raw, err := json.Marshal(t); err == nil {
			var out config.TimelineField
			if json.Unmarshal(raw, &out) == nil {
				return out, true
			}
		}
	}
	return config.TimelineField{}, false
}

// jsonLdPlainText 把编辑器 HTML 变成 JSON-LD 用的纯文本：去标签、空白归一。
func jsonLdPlainText(src string) string {
	return strings.Join(strings.Fields(library.StripTags(src)), " ")
}

func jsonLdTruncateRunes(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return strings.TrimSpace(string(r[:limit]))
}

// jsonLdAbsoluteURL 只放行绝对地址：timeline 里的图片可能是后台存的相对路径，
// 输出到结构化数据里就是坏 URL，宁可不给。
func jsonLdAbsoluteURL(raw string) string {
	u := strings.TrimSpace(raw)
	if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "//") {
		return u
	}
	return ""
}

const jsonLdHowToNameLimit = 60

// jsonLdTimelineSteps 把 timeline 映射成 HowTo.step。
//
// 映射规则刻意最小：title → name、content → text、images[0] → image。
// status 是「已完成/进行中」的自由文本、extra 可能含内部标识，都不是 schema 字段，
// 输出出去等于编造语义。顶层没有 items 但根节点有内容时折成单步。
func jsonLdTimelineSteps(timeline config.TimelineField) []iris.Map {
	items := timeline.Items
	if len(items) == 0 {
		if strings.TrimSpace(timeline.Title) == "" && strings.TrimSpace(timeline.Content) == "" {
			return nil
		}
		items = []config.TimelineField{timeline}
	}

	steps := make([]iris.Map, 0, len(items))
	for _, item := range items {
		text := jsonLdPlainText(item.Content)
		name := strings.TrimSpace(item.Title)
		if name == "" {
			// 标题留空、只写了正文时用正文兜底；两条都空则不是一步操作，跳过。
			name = jsonLdTruncateRunes(text, jsonLdHowToNameLimit)
		}
		if name == "" {
			continue
		}
		step := iris.Map{
			"@type": "HowToStep",
			"name":  name,
		}
		if text != "" {
			step["text"] = text
		}
		if len(item.Images) > 0 {
			if image := jsonLdAbsoluteURL(item.Images[0]); image != "" {
				step["image"] = image
			}
		}
		steps = append(steps, step)
	}
	if len(steps) == 0 {
		return nil
	}
	return steps
}

// buildJsonLdHowToStepsFromFields 从按 field_name 排序的字段定义里取 howto_steps。
//
// 只取第一个有数据的标记字段：同一模型出现两个 howto_steps 时，行为必须是确定的，
// 不能随 map 遍历顺序在「制作步骤 / 发展历程」之间漂移。
func buildJsonLdHowToStepsFromFields(defs []*config.CustomField, get func(*config.CustomField) interface{}) []iris.Map {
	if get == nil {
		return nil
	}
	for _, field := range defs {
		if jsonLdNormalizeSchemaRole(field) != config.SchemaRoleHowToSteps {
			continue
		}
		timeline, ok := jsonLdTimelineValue(get(field))
		if !ok {
			continue
		}
		if steps := jsonLdTimelineSteps(timeline); len(steps) > 0 {
			return steps
		}
	}
	return nil
}

// jsonLdTypeNeedsOwnData 列出「拿不到专属数据就不能输出」的类型。
// 配了这些类型却只剩 name/url 的节点就是空壳：机器读到 @type=HowTo 却没有 step，
// 只会得到一个错误信号，不如回落成 WebPage/Article。
func jsonLdTypeNeedsOwnData(schemaType string) bool {
	switch schemaType {
	case "HowTo", "FAQPage", "Recipe", "Course", "Event", "Person", "Place", "Product":
		return true
	}
	return false
}

// jsonLdPageSchemaTypeOrFallback 决策单页/分类的主实体 @type。
func jsonLdPageSchemaTypeOrFallback(schemaType string, hasOwnData bool) string {
	if jsonLdTypeNeedsOwnData(schemaType) && !hasOwnData {
		return "WebPage"
	}
	return schemaType
}

// ── 自定义 JSON-LD ────────────────────────────────────────────────────
//
// 用户在文档/分类上填了 json_ld 就整页使用它，不再自动生成。三条安全约束：
//
//  1. 非法 JSON、顶层不是对象/数组、超过 32KB → 一律忽略并回落自动生成，
//     绝不能把半截字符串拼进 <script>；
//  2. 解析后用 json.MarshalIndent 重新序列化（默认 HTML 转义），
//     `</script><script>…` 里的小于号会被转成 \u003c，跳不出标签；
//  3. 变量替换在解析后的值上做，不是字符串拼接 —— 标题里带引号/换行也不会
//     产出非法 JSON。

const jsonLdCustomMaxSize = 32 << 10

var jsonLdTokenPattern = regexp.MustCompile(`\{[a-zA-Z0-9_.]+\}`)

func (w *Website) buildCustomJsonLd(viewData map[string]interface{}, webInfo *response.WebInfo) string {
	if webInfo == nil {
		return ""
	}

	var archive *model.Archive
	var page *model.Category
	raw := ""
	switch webInfo.PageName {
	case "archiveDetail":
		archive, _ = viewData["archive"].(*model.Archive)
		if archive != nil {
			raw = archive.JsonLd
		}
	case "pageDetail":
		page, _ = viewData["page"].(*model.Category)
		if page != nil {
			raw = page.JsonLd
		}
	case "archiveList":
		// 分类列表页就是这个分类自己的页面（单页是 Type=3 的同一张表），
		// 自定义 JSON-LD 挂在分类行上；漏了这条，分类上填了也不生效。
		if c, _ := viewData["category"].(*model.Category); c != nil {
			raw = c.JsonLd
		}
	}

	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}

	category, _ := viewData["category"].(*model.Category)
	return renderCustomJsonLd(raw, w.jsonLdCustomTokens(raw, archive, page, category, webInfo))
}

// renderCustomJsonLd 校验 + 变量替换 + 重新序列化。返回空串表示「不可用，回落自动生成」。
func renderCustomJsonLd(raw string, tokens map[string]string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > jsonLdCustomMaxSize {
		return ""
	}
	var node interface{}
	if err := json.Unmarshal([]byte(raw), &node); err != nil {
		return ""
	}
	switch node.(type) {
	case map[string]interface{}, []interface{}:
	default:
		// 顶层必须是对象或数组：字符串/数字不是合法的 JSON-LD 文档。
		return ""
	}

	node = jsonLdReplaceTokens(node, tokens)
	out, err := json.MarshalIndent(node, "", "\t")
	if err != nil {
		return ""
	}
	return string(out)
}

func jsonLdReplaceTokens(node interface{}, tokens map[string]string) interface{} {
	if len(tokens) == 0 {
		return node
	}
	switch t := node.(type) {
	case string:
		if !strings.Contains(t, "{") {
			return t
		}
		// 单次扫描替换：替换结果里若恰好含 {xxx} 也不会被二次展开。
		return jsonLdTokenPattern.ReplaceAllStringFunc(t, func(m string) string {
			if v, ok := tokens[m]; ok {
				return v
			}
			// 未知 token 原样保留：模板写错时能在页面上看见，而不是被静默清空。
			return m
		})
	case map[string]interface{}:
		for k, v := range t {
			t[k] = jsonLdReplaceTokens(v, tokens)
		}
		return t
	case []interface{}:
		for i := range t {
			t[i] = jsonLdReplaceTokens(t[i], tokens)
		}
		return t
	}
	return node
}

// jsonLdCustomTokens 只暴露真实存在的字段。raw 用于跳过用不到的查询：
// 模板里没写 {author.*} 时不去查用户表。
func (w *Website) jsonLdCustomTokens(raw string, archive *model.Archive, page *model.Category, category *model.Category, webInfo *response.WebInfo) map[string]string {
	tokens := map[string]string{}
	if webInfo != nil {
		tokens["{page.title}"] = webInfo.Title
		tokens["{page.description}"] = webInfo.Description
		tokens["{page.url}"] = webInfo.CanonicalUrl
	}
	if w.System != nil {
		tokens["{site.name}"] = w.System.SiteName
		tokens["{site.url}"] = w.System.BaseUrl
		tokens["{site.logo}"] = w.System.SiteLogo
	}
	if archive != nil {
		tokens["{archive.title}"] = archive.Title
		tokens["{archive.description}"] = archive.Description
		tokens["{archive.keywords}"] = archive.Keywords
		tokens["{archive.url}"] = webInfo.CanonicalUrl
		if archive.CreatedTime > 0 {
			tokens["{archive.published}"] = time.Unix(archive.CreatedTime, 0).In(w.GetLocation()).Format(time.RFC3339)
		}
		if archive.UpdatedTime > 0 {
			tokens["{archive.modified}"] = time.Unix(archive.UpdatedTime, 0).In(w.GetLocation()).Format(time.RFC3339)
		}
	}
	if page != nil {
		tokens["{page.title}"] = page.Title
		tokens["{page.description}"] = page.Description
		tokens["{page.url}"] = webInfo.CanonicalUrl
	}
	if category != nil {
		tokens["{archive.category}"] = category.Title
		tokens["{category.title}"] = category.Title
		tokens["{category.description}"] = category.Description
	}
	if strings.Contains(raw, "{author.") {
		var user *model.User
		if archive != nil {
			user = w.getJsonLdAuthorUser(archive.UserId)
		}
		if author := buildJsonLdAuthorNode(w.GetJsonLdSetting(), user); author != nil {
			if name, ok := author["name"].(string); ok {
				tokens["{author.name}"] = name
			}
			if link, ok := author["url"].(string); ok {
				tokens["{author.url}"] = link
			}
			if jobTitle, ok := author["jobTitle"].(string); ok {
				tokens["{author.job_title}"] = jobTitle
			}
			if image, ok := author["image"].(string); ok {
				tokens["{author.image}"] = image
			}
			if description, ok := author["description"].(string); ok {
				tokens["{author.description}"] = description
			}
			// 数组型字段按 `,` 拼成字符串：模板里就是一个值的位置，
			// 想分开用请写多行 JSON-LD 或直接用默认 JSON-LD 输出。
			if sameAs, ok := author["sameAs"].([]string); ok {
				tokens["{author.same_as}"] = strings.Join(sameAs, ",")
			}
			if credentials, ok := author["hasCredential"].([]iris.Map); ok {
				names := make([]string, 0, len(credentials))
				for _, credential := range credentials {
					if name, ok := credential["name"].(string); ok {
						names = append(names, name)
					}
				}
				tokens["{author.credentials}"] = strings.Join(names, ",")
			}
		}
	}
	return tokens
}

func jsonLdFaqItemsFromFields(defs []*config.CustomField, get func(*config.CustomField) interface{}) []jsonLdFaqItem {
	var items []jsonLdFaqItem
	for _, field := range defs {
		if jsonLdNormalizeSchemaRole(field) != config.SchemaRoleFaq {
			continue
		}
		for _, entry := range ParseCustomFieldTexts(get(field)) {
			question := strings.TrimSpace(entry.Key)
			answer := strings.TrimSpace(entry.DisplayText())
			// 问题或答案为空都不构成一条 FAQ：空答案输出出去等于给机器一张空白卡片。
			if question == "" || answer == "" {
				continue
			}
			items = append(items, jsonLdFaqItem{Question: question, Answer: answer})
		}
	}
	return items
}

func buildFaqPageJsonLd(items []jsonLdFaqItem, webInfo *response.WebInfo) iris.Map {
	if len(items) == 0 || webInfo == nil {
		return nil
	}
	questions := make([]interface{}, 0, len(items))
	for _, item := range items {
		questions = append(questions, iris.Map{
			"@type": "Question",
			"name":  item.Question,
			"acceptedAnswer": iris.Map{
				"@type": "Answer",
				"text":  item.Answer,
			},
		})
	}

	return iris.Map{
		"@type":      "FAQPage",
		"@id":        webInfo.CanonicalUrl + "#faq",
		"mainEntity": questions,
	}
}

// jsonLdCategoryFields 取分类/单页所属模型里声明了结构化数据用途的字段定义。
// 分类自定义字段的值存在 categories.extra，读取不需要额外查询。
func (w *Website) jsonLdCategoryFields(category *model.Category) []*config.CustomField {
	if category == nil {
		return nil
	}
	module := w.GetModuleFromCache(category.ModuleId)
	if module == nil || len(module.CategoryFields) == 0 {
		return nil
	}
	defs := make([]*config.CustomField, 0, len(module.CategoryFields))
	for i := range module.CategoryFields {
		if jsonLdNormalizeSchemaRole(&module.CategoryFields[i]) != "" {
			defs = append(defs, &module.CategoryFields[i])
		}
	}
	sort.Slice(defs, func(i, j int) bool { return defs[i].FieldName < defs[j].FieldName })
	return defs
}

func (w *Website) jsonLdCategoryPropertyValues(category *model.Category) []iris.Map {
	defs := w.jsonLdCategoryFields(category)
	return buildJsonLdPropertyValuesFromFields(defs, func(field *config.CustomField) interface{} {
		return category.Extra[field.FieldName]
	})
}

func (w *Website) jsonLdCategoryFaqItems(category *model.Category) []jsonLdFaqItem {
	defs := w.jsonLdCategoryFields(category)
	return jsonLdFaqItemsFromFields(defs, func(field *config.CustomField) interface{} {
		return category.Extra[field.FieldName]
	})
}
