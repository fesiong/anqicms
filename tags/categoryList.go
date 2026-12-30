package tags

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/flosch/pongo2/v6"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/response"
)

type tagCategoryListNode struct {
	name    string
	args    map[string]pongo2.IEvaluator
	wrapper *pongo2.NodeWrapper
}

func (node *tagCategoryListNode) Execute(ctx *pongo2.ExecutionContext, writer pongo2.TemplateWriter) *pongo2.Error {
	currentSite, _ := ctx.Public["website"].(*provider.Website)
	if currentSite == nil || currentSite.DB == nil {
		return nil
	}
	args, err := parseArgs(node.args, ctx)
	if err != nil {
		return err
	}

	if args["site_id"] != nil {
		args["siteId"] = args["site_id"]
	}
	if args["siteId"] != nil {
		siteId := args["siteId"].Integer()
		currentSite = provider.GetWebsite(uint(siteId))
	}
	all := false
	if args["all"] != nil {
		all = args["all"].Bool()
	}

	limit := 0
	offset := 0
	moduleId := uint(0)
	argModuleId := uint(0)
	if args["moduleId"] != nil {
		moduleId = uint(args["moduleId"].Integer())
		argModuleId = moduleId
	}

	categoryDetail, _ := ctx.Public["category"].(*model.Category)
	parentId := uint(0)
	excludeId := uint(0)
	if args["parentId"] != nil {
		if args["parentId"].String() == "parent" {
			if categoryDetail != nil {
				parentId = categoryDetail.ParentId
				//	excludeId = categoryDetail.Id
			}
		} else {
			parentId = uint(args["parentId"].Integer())
		}
	} else if categoryDetail != nil {
		parentId = categoryDetail.Id
	}
	if parentId > 0 {
		// fix moduleId
		parentCategory := currentSite.GetCategoryFromCache(parentId)
		if parentCategory != nil {
			moduleId = parentCategory.ModuleId
		}
	}
	if moduleId == 0 {
		module, _ := ctx.Public["module"].(*model.Module)
		if module != nil {
			moduleId = module.Id
		}
	}

	if args["limit"] != nil {
		limitArgs := strings.Split(args["limit"].String(), ",")
		if len(limitArgs) == 2 {
			offset, _ = strconv.Atoi(limitArgs[0])
			limit, _ = strconv.Atoi(limitArgs[1])
		} else if len(limitArgs) == 1 {
			limit, _ = strconv.Atoi(limitArgs[0])
		}
		if limit > currentSite.Content.MaxLimit {
			limit = currentSite.Content.MaxLimit
		}
		if limit < 1 {
			limit = 1
		}
	}

	webInfo, webOk := ctx.Public["webInfo"].(*response.WebInfo)

	categoryList := currentSite.GetCategoriesFromCache(moduleId, parentId, config.CategoryTypeArchive, all)
	var resultList []*model.Category
	for i := 0; i < len(categoryList); i++ {
		if offset > i || categoryList[i].Id == excludeId {
			continue
		}
		if limit > 0 && i >= (limit+offset) {
			break
		}
		// 值拷贝：缓存里的分类对象被多个请求共享，渲染期字段（Link/Thumb/IsCurrent）
		// 必须写到副本上，不能写回缓存，否则一次带 moduleId 的渲染会污染后续所有请求。
		item := provider.CloneCategory(categoryList[i])
		if argModuleId > 0 {
			// 保留 ed79c58b 能力：模板可用 moduleId 显式指定分类链接生成到哪个模块。
			// item 已是缓存对象的副本，直接改 ModuleId 不会污染共享缓存。
			item.ModuleId = argModuleId
		}
		item.Link = currentSite.GetUrl("category", item, 0)
		item.Thumb = item.GetThumb(currentSite.PluginStorage.StorageUrl, currentSite.GetDefaultThumb(int(item.Id)))
		item.IsCurrent = false
		if webOk {
			if (webInfo.PageName == "archiveList" || webInfo.PageName == "archiveDetail") && int64(item.Id) == webInfo.NavBar {
				item.IsCurrent = true
			}
		}
		resultList = append(resultList, item)
	}

	ctx.Private[node.name] = resultList

	//execute
	node.wrapper.Execute(ctx, writer)

	return nil
}

func TagCategoryListParser(doc *pongo2.Parser, start *pongo2.Token, arguments *pongo2.Parser) (pongo2.INodeTag, *pongo2.Error) {
	tagNode := &tagCategoryListNode{
		args: make(map[string]pongo2.IEvaluator),
	}

	nameToken := arguments.MatchType(pongo2.TokenIdentifier)
	if nameToken == nil {
		return nil, arguments.Error("categoryList-tag needs a accept name.", nil)
	}

	tagNode.name = nameToken.Val

	// After having parsed the name we're gonna parse the with options
	args, err := parseWith(arguments)
	if err != nil {
		return nil, err
	}
	tagNode.args = args

	for arguments.Remaining() > 0 {
		return nil, arguments.Error("Malformed categoryList-tag arguments.", nil)
	}

	wrapper, endtagargs, err := doc.WrapUntilTag("endcategoryList")
	if err != nil {
		return nil, err
	}
	if endtagargs.Remaining() > 0 {
		endtagnameToken := endtagargs.MatchType(pongo2.TokenIdentifier)
		if endtagnameToken != nil {
			if endtagnameToken.Val != nameToken.Val {
				return nil, endtagargs.Error(fmt.Sprintf("Name for 'endcategoryList' must equal to 'categoryList'-tag's name ('%s' != '%s').",
					nameToken.Val, endtagnameToken.Val), nil)
			}
		}

		if endtagnameToken == nil || endtagargs.Remaining() > 0 {
			return nil, endtagargs.Error("Either no or only one argument (identifier) allowed for 'endcategoryList'.", nil)
		}
	}
	tagNode.wrapper = wrapper

	return tagNode, nil
}
