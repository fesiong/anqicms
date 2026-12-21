package tags

import (
	"fmt"
	"hash/crc32"
	"kandaoni.com/anqicms/library/dialect"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

type tagArchiveDetailNode struct {
	args map[string]pongo2.IEvaluator
	name string
}

func (node *tagArchiveDetailNode) Execute(ctx *pongo2.ExecutionContext, writer pongo2.TemplateWriter) *pongo2.Error {
	currentSite, _ := ctx.Public["website"].(*provider.Website)
	if currentSite == nil || currentSite.DB == nil {
		return nil
	}
	args, err := parseArgs(node.args, ctx)
	if err != nil {
		return err
	}
	id := int64(0)
	token := ""
	if args["token"] != nil {
		token = args["token"].String()
	}

	if args["site_id"] != nil {
		args["siteId"] = args["site_id"]
	}
	if args["siteId"] != nil {
		siteId := args["siteId"].Integer()
		currentSite = provider.GetWebsite(uint(siteId))
	}

	fieldName := ""
	inputName := ""
	if args["name"] != nil {
		inputName = args["name"].String()
		fieldName = library.Case2Camel(inputName)
	}

	format := "2006-01-02"
	if args["format"] != nil {
		format = args["format"].String()
	}

	lazy := ""
	if args["lazy"] != nil {
		lazy = args["lazy"].String()
	}
	// 只有content字段有效
	render := currentSite.Content.Editor == "markdown"
	if args["render"] != nil {
		render = args["render"].Bool()
	}

	userId, _ := ctx.Public["userId"].(uint)

	archiveDetail, _ := ctx.Public["archive"].(*model.Archive)
	if args["id"] != nil {
		id = int64(args["id"].Integer())
	}

	// 使用上下文缓存避免重复查找
	cacheKey := "archive_detail_cache_"
	if id > 0 {
		cacheKey += fmt.Sprintf("id_%d", id)
	} else if token != "" {
		cacheKey += "token_" + strings.ReplaceAll(token, "-", "_")
	} else {
		cacheKey += "default"
	}

	if cached, ok := ctx.Private[cacheKey].(*model.Archive); ok {
		archiveDetail = cached
	} else {
		if id > 0 {
			if archiveDetail == nil || archiveDetail.Id != id {
				archiveDetail = currentSite.GetArchiveByIdFromCache(id)
			}
		} else if token != "" {
			if (token == "prev" || token == "next") && archiveDetail != nil {
				if token == "prev" {
					archiveDetail, _ = currentSite.GetPreviousArchive(int64(archiveDetail.CategoryId), archiveDetail.Id)
				} else {
					archiveDetail, _ = currentSite.GetNextArchive(int64(archiveDetail.CategoryId), archiveDetail.Id)
				}
			} else {
				archiveDetail, _ = currentSite.GetArchiveByUrlToken(token)
			}
		}

		if archiveDetail != nil {
			// 预处理
			if len(archiveDetail.Password) > 0 {
				archiveDetail.HasPassword = true
				urlParams, ok := ctx.Public["urlParams"].(map[string]string)
				if ok {
					password := urlParams["password"]
					if !library.IsMd5(password) {
						password = library.Md5(password)
					}
					if password == library.Md5(archiveDetail.Password) {
						archiveDetail.PasswordValid = true
					}
				}
			}
			// 存入缓存
			ctx.Private[cacheKey] = archiveDetail
		}
	}

	if archiveDetail == nil {
		return nil
	}

	// 支持获取整个detail
	if fieldName == "" && node.name != "" {
		if archiveDetail.Link == "" {
			archiveDetail.Link = currentSite.GetUrl("archive", archiveDetail, 0)
		}
		ctx.Private[node.name] = archiveDetail
		return nil
	}

	var content interface{}
	// 消除反射，改用直接字段访问
	switch fieldName {
	case "Id":
		content = archiveDetail.Id
	case "Title":
		content = archiveDetail.Title
	case "SeoTitle":
		content = archiveDetail.SeoTitle
		if archiveDetail.SeoTitle == "" {
			content = archiveDetail.Title
		}
		if strings.Contains(content.(string), "{") {
			content = parseTdkParams(content.(string), currentSite, ctx, archiveDetail)
		}
	case "Keywords":
		content = archiveDetail.Keywords
		if strings.Contains(content.(string), "{") {
			content = parseTdkParams(content.(string), currentSite, ctx, archiveDetail)
		}
	case "Description":
		content = archiveDetail.Description
		if strings.Contains(content.(string), "{") {
			content = parseTdkParams(content.(string), currentSite, ctx, archiveDetail)
		}
	case "Link":
		if archiveDetail.Link == "" {
			archiveDetail.Link = currentSite.GetUrl("archive", archiveDetail, 0)
		}
		content = archiveDetail.Link
	case "CreatedTime":
		content = time.Unix(archiveDetail.CreatedTime, 0).In(currentSite.GetLocation()).Format(format)
	case "UpdatedTime":
		content = time.Unix(archiveDetail.UpdatedTime, 0).In(currentSite.GetLocation()).Format(format)
	case "Flag", "Flags":
		if archiveDetail.Flag == "" {
			archiveDetail.Flag = currentSite.GetArchiveFlags(archiveDetail.Id)
		}
		content = archiveDetail.Flag
	case "IsFavorite":
		if userId > 0 && !archiveDetail.IsFavorite {
			exist := currentSite.CheckFavorites(int64(userId), []int64{archiveDetail.Id})
			if len(exist) > 0 {
				archiveDetail.IsFavorite = true
			}
		}
		content = archiveDetail.IsFavorite
	case "HasOrdered":
		if !archiveDetail.HasOrdered {
			currUserId := uint(0)
			userInfo, ok := ctx.Public["userInfo"].(*model.User)
			if ok && userInfo.Id > 0 {
				currUserId = userInfo.Id
				discount, _ := currentSite.GetUserDiscount(userInfo.Id, userInfo)
				if discount > 0 {
					archiveDetail.FavorablePrice = archiveDetail.Price * discount / 100
				}
			}
			userGroup, _ := ctx.Public["userGroup"].(*model.UserGroup)
			archiveDetail = currentSite.CheckArchiveHasOrder(currUserId, archiveDetail, userGroup)
		}
		content = archiveDetail.HasOrdered
	case "PasswordValid":
		content = archiveDetail.PasswordValid
	case "Content", "ContentTitles":
		archiveData, err := currentSite.GetArchiveDataById(archiveDetail.Id)
		if err == nil {
			tmpContent := archiveData.Content
			if render {
				tmpContent = library.MarkdownToHTML(archiveData.Content, currentSite.System.BaseUrl, currentSite.Content.FilterOutlink)
			}
			if fieldName == "ContentTitles" {
				ctx.Private["showContentTitle"] = true
				showType := "list"
				if args["showType"] != nil {
					showType = args["showType"].String()
				}
				content, _ = library.ParseContentTitles(tmpContent, showType)
			} else {
				if currentSite.PluginAnchor.ReplaceWay == 2 {
					tmpContent, _ = currentSite.ReplaceContentText(nil, tmpContent, archiveDetail.Link)
				}
				var showContentTitle bool
				tmpContent, showContentTitle = currentSite.RenderTemplateMacro(tmpContent, ctx.Private)
				if showContentTitle {
					ctx.Private["showContentTitle"] = showContentTitle
				}
				if isShow, ok := ctx.Private["showContentTitle"]; ok && isShow == true {
					_, tmpContent = library.ParseContentTitles(tmpContent, "list")
				}
				if lazy != "" {
					re, _ := regexp.Compile(`(?i)<img.*?src="(.+?)".*?>`)
					tmpContent = re.ReplaceAllStringFunc(tmpContent, func(s string) string {
						match := re.FindStringSubmatch(s)
						if len(match) < 2 {
							return s
						}
						res := fmt.Sprintf("%s\" %s=\"%s", currentSite.GetDefaultThumb(int(archiveDetail.Id)), lazy, match[1])
						s = strings.Replace(s, match[1], res, 1)
						return s
					})
				}
				// 干扰码逻辑
				if currentSite.PluginInterference.Open && currentSite.PluginInterference.Mode == config.InterferenceModeText {
					// ... (干扰码逻辑) ...
					// 这里保留原逻辑
					webInfo, ok := ctx.Public["webInfo"].(*response.WebInfo)
					if ok {
						tmpContent = applyInterference(tmpContent, webInfo.CanonicalUrl)
					}
				}
				tmpContent = currentSite.ReplaceContentUrl(tmpContent, true)
				content = tmpContent
			}
		}
	case "Category":
		category := currentSite.GetCategoryFromCache(archiveDetail.CategoryId)
		if category != nil {
			category.Link = currentSite.GetUrl("category", category, 0)
		}
		content = category
	case "Images":
		content = archiveDetail.Images
	case "Options":
		options, _ := currentSite.GetArchiveOptions(archiveDetail.Id)
		archiveDetail.Options = options
		content = options
	case "WholesaleRules":
		if archiveDetail.ProductType == config.ProductTypeWholesale {
			archiveDetail.WholesaleRules, _ = currentSite.GetArchiveWholesaleRules(archiveDetail.Id)
		}
		content = archiveDetail.WholesaleRules
	case "Skus":
		// skuInfo
		skuInfo, _ := currentSite.ApiGetSku(&request.ApiArchiveRequest{Id: archiveDetail.Id, UserId: userId})
		content = skuInfo.Skus
	case "Sku":
		options, _ := currentSite.GetArchiveOptions(archiveDetail.Id)
		if archiveDetail.Sku == nil {
			archiveDetail.Sku, _ = currentSite.GetDefaultSku(options)
		}
		if archiveDetail.Sku != nil {
			archiveDetail.Sku.Values = archiveDetail.Sku.BuildValues(options)
			archiveDetail.Sku.Link = currentSite.GetUrl("archive", archiveDetail, 0, archiveDetail.Sku)
		}
		content = archiveDetail.Sku
	case "OrderFields":
		content = archiveDetail.OrderFields
	default:
		// 备选方案：使用反射获取
		if fieldName != "Extra" {
			v := reflect.ValueOf(*archiveDetail)
			f := v.FieldByName(fieldName)
			if f.IsValid() {
				content = f.Interface()
			}
		}
		if content == nil {
			// 数据可能来自自定义字段
			archiveParams := currentSite.GetArchiveExtra(archiveDetail.ModuleId, archiveDetail.Id, true)
			if len(archiveParams) > 0 {
				if fieldName == "Extra" {
					sorted := true
					if args["sorted"] != nil {
						sorted = args["sorted"].Bool()
					}
					// schemaRole 过滤：模板靠它把「常见问题（faq）」和「技术参数（property）」
					// 这类自定义字段分开取。指定过滤时一律返回切片（按 field_name 排序），
					// 否则 map 形态会让 {% for f in extras %} 拿到的是 key 字符串而不是字段对象。
					schemaRole := ""
					if args["schemaRole"] != nil {
						schemaRole = strings.ToLower(strings.TrimSpace(args["schemaRole"].String()))
					}
					if schemaRole != "" {
						content = filterArchiveExtrasBySchemaRole(archiveParams, schemaRole)
					} else if sorted {
						var extras = make([]config.CustomField, 0, len(archiveParams))
						for _, field := range archiveParams {
							extras = append(extras, config.CustomField{
								Name:      field.Name,
								Value:     field.Value,
								Default:   field.Content,
								Type:      field.Type,
								FieldName: field.FieldName,
								// SchemaRole 必须一起带出去：模板要靠它认出
								// schema_role=faq 的 texts 字段才能渲染可见问答块，
								// 漏了模板只能按类型猜，猜错就会把普通字段当 FAQ 输出。
								SchemaRole: field.SchemaRole,
							})
						}
						content = extras
					} else {
						content = archiveParams
					}
				} else if item, ok := archiveParams[inputName]; ok {
					if item.FollowLevel && !archiveDetail.HasOrdered {
						content = ""
					} else {
						content = item.Value
						if (content == nil || content == "" || content == 0) &&
							item.Type != config.CustomFieldTypeRadio &&
							item.Type != config.CustomFieldTypeCheckbox &&
							item.Type != config.CustomFieldTypeSelect {
							content = item.Default
						}
						if item.Type == config.CustomFieldTypeEditor && render {
							content = library.MarkdownToHTML(fmt.Sprint(content), currentSite.System.BaseUrl, currentSite.Content.FilterOutlink)
						} else if item.Type == config.CustomFieldTypeArchive {
							// 列表处理
							arcIds, _ := content.([]int64)
							if len(arcIds) == 0 && item.Default != "" {
								value, _ := strconv.ParseInt(fmt.Sprint(item.Default), 10, 64)
								if value > 0 {
									arcIds = append(arcIds, value)
								}
							}
							if len(arcIds) > 0 {
								archives, _, _ := currentSite.GetArchiveList(func(tx *gorm.DB) *gorm.DB {
									return tx.Where(dialect.Q(tx, "archives.`id` IN (?)"), arcIds)
								}, "archives.id ASC", 0, len(arcIds))
								content = archives
							} else {
								content = nil
							}
						} else if item.Type == config.CustomFieldTypeCategory {
							value, ok := content.(int64)
							if !ok && item.Default != "" {
								value, _ = strconv.ParseInt(fmt.Sprint(item.Default), 10, 64)
							}
							if value > 0 {
								category := currentSite.GetCategoryFromCache(uint(value))
								if category.Link == "" {
									category.Link = currentSite.GetUrl("category", category, 0)
								}
								content = category
							} else {
								content = nil
							}
						}
					}
				}
			}
		}
	}

	// output
	if node.name == "" {
		writer.WriteString(fmt.Sprint(content))
	} else {
		ctx.Private[node.name] = content
	}

	return nil
}

func applyInterference(tmpContent string, canonicalUrl string) string {
	var classes = make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		tmpClass := library.DecimalToLetter(int64(crc32.ChecksumIEEE([]byte(canonicalUrl + strconv.Itoa(i)))))
		classes = append(classes, tmpClass)
	}
	// 给随机位置添加隐藏标签
	crcNum := int(crc32.ChecksumIEEE([]byte(canonicalUrl)))
	first := 2
	var tmpData []string
	var tmpRune = []rune(tmpContent)
	var start = 0
	for i := 0; i < len(tmpRune); i++ {
		if tmpRune[i] == '>' {
			tmpData = append(tmpData, string(tmpRune[start:i+1]))
			start = i + 1
			num := crcNum%10*first/2 + 2
			first = crcNum % 10
			crcNum = crcNum / 10
			j := i + 1
			for ; j < len(tmpRune)-1; j++ {
				if tmpRune[j] == '<' {
					sepLen := j - i - 1
					if sepLen > num {
						tmpData = append(tmpData, string(tmpRune[i+1:i+1+num]))
						if j%2 == 0 {
							var addText []rune
							for k := 0; k < sepLen/2; k++ {
								addText = append(addText, tmpRune[j-k-1])
								if k > first+1 {
									break
								}
							}
							tmpData = append(tmpData, "<span class=\""+classes[i%5]+"\">"+string(addText)+"</span>")
							tmpData = append(tmpData, string(tmpRune[i+1+num:j]))
						} else {
							var addText []rune
							for k := num; k < sepLen; k++ {
								addText = append(addText, tmpRune[i+1+k])
								if k > num+first+1 {
									break
								}
							}
							tmpData = append(tmpData, "<span class=\""+classes[i%5+5]+"\">"+string(addText)+"</span>")
							tmpData = append(tmpData, string(tmpRune[i+1+num+len(addText):j]))
						}
					} else {
						tmpData = append(tmpData, string(tmpRune[i+1:j]))
					}
					start = j
					break
				}
			}
			i = j
			continue
		}

		if crcNum == 0 || i == len(tmpRune)-1 {
			tmpData = append(tmpData, string(tmpRune[start:]))
			break
		}
	}
	return strings.Join(tmpData, "")
}

// filterArchiveExtrasBySchemaRole 按 schema_role 过滤自定义字段，返回按 field_name 排序的切片。
//
// 为什么必须有这个过滤：模板要分开取「常见问题（faq）」和「技术参数（property）」两类字段，
// 唯一的依据就是模型上声明的 schema_role。没有它，模板只能自己判断字段类型去猜，
// 猜错就会把普通 texts 字段当成 FAQ 输出。
//
// 返回切片而不是 map：map 形态下 {% for f in extras %} 迭代到的是 key（字符串），
// 模板里的 {{f.Name}} 会在运行期报「can't access a field by name on type string」，
// 而模板解析测试抓不到这种错误。
func filterArchiveExtrasBySchemaRole(fields map[string]*config.CustomField, role string) []config.CustomField {
	role = strings.ToLower(strings.TrimSpace(role))
	if role == "" || len(fields) == 0 {
		return nil
	}
	out := make([]config.CustomField, 0, len(fields))
	for _, field := range fields {
		if field == nil {
			continue
		}
		if strings.ToLower(strings.TrimSpace(field.SchemaRole)) != role {
			continue
		}
		// property 角色只保留有值的标量字段：空值既不该在模板里渲染成空表格行，
		// 也不该在 JSON-LD 里产出空的 PropertyValue（jsonLdScalarText 同样跳过空值）。
		// 模板用 {% if props %} 判断"有没有参数表"，过滤掉空值后这个判断才成立。
		if role == config.SchemaRoleProperty && isEmptyCustomFieldValue(field.Value) {
			continue
		}
		out = append(out, config.CustomField{
			Name:       field.Name,
			Value:      field.Value,
			Default:    field.Content,
			Type:       field.Type,
			FieldName:  field.FieldName,
			SchemaRole: field.SchemaRole,
		})
	}
	// map 迭代顺序随机，必须排序，否则同一页面每次渲染字段顺序可能不同。
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].FieldName < out[j].FieldName
	})
	return out
}

// isEmptyCustomFieldValue 判断自定义字段的标量值是否为空。
//
// 口径与 JSON-LD 侧一致（jsonLdScalarText）：空串、纯空白、0 都算空，
// 避免同一份数据在页面上显示一行空参数、在结构化数据里却被静默丢掉。
//
// 复合类型（texts/timeline/images 等）一律视为非空：它们的"空"取决于条目内容，
// 由模板自己按条目判断，后端不替它做决定。
func isEmptyCustomFieldValue(v interface{}) bool {
	switch t := v.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(t) == ""
	case int:
		return t == 0
	case int32:
		return t == 0
	case int64:
		return t == 0
	case float32:
		return t == 0
	case float64:
		return t == 0
	}
	return false
}

func TagArchiveDetailParser(doc *pongo2.Parser, start *pongo2.Token, arguments *pongo2.Parser) (pongo2.INodeTag, *pongo2.Error) {
	tagNode := &tagArchiveDetailNode{
		args: make(map[string]pongo2.IEvaluator),
	}

	nameToken := arguments.MatchType(pongo2.TokenIdentifier)
	if nameToken == nil {
		return nil, arguments.Error("archiveDetail-tag needs a archive field name.", nil)
	}

	if nameToken.Val == "with" {
		//with 需要退回
		arguments.ConsumeN(-1)
	} else {
		tagNode.name = nameToken.Val
	}

	args, err := parseWith(arguments)
	if err != nil {
		return nil, err
	}
	tagNode.args = args

	for arguments.Remaining() > 0 {
		return nil, arguments.Error("Malformed archiveDetail-tag arguments.", nil)
	}

	return tagNode, nil
}
