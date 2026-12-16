package tags

import (
	"fmt"

	"github.com/flosch/pongo2/v6"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
)

type tagPlaceSiblingsNode struct {
	name    string
	args    map[string]pongo2.IEvaluator
	wrapper *pongo2.NodeWrapper
}

// Execute 输出分站互链网格的兄弟分站（R-701 / R-702 / R-704 / R-706）。
//
// 名单优先读 places.siblings_json（id 数组），渲染期用分站缓存拼装 title/link，
// 因此标题改名后自动生效。手工分站不返回任何互链（R-706）；无数据时输出空列表，
// 模板里的 {% if siblings %} 直接跳过，不报错（R-704）。
func (node *tagPlaceSiblingsNode) Execute(ctx *pongo2.ExecutionContext, writer pongo2.TemplateWriter) *pongo2.Error {
	currentSite, _ := ctx.Public["website"].(*provider.Website)
	if currentSite == nil || currentSite.DB == nil {
		ctx.Private[node.name] = []model.Place{}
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
		if site := provider.GetWebsite(uint(siteId)); site != nil {
			currentSite = site
		}
	}
	place, _ := ctx.Public["place"].(*model.Place)
	if args["id"] != nil {
		place = currentSite.GetPlaceFromCache(uint(args["id"].Integer()))
	}
	if args["token"] != nil {
		place = currentSite.GetPlaceFromCacheByToken(args["token"].String())
	}

	itemList := currentSite.PlaceSiblingPlaces(place)
	resultList := make([]model.Place, 0, len(itemList))
	for _, item := range itemList {
		if item == nil {
			continue
		}
		tmpPlace := *item
		tmpPlace.Link = currentSite.GetUrl(provider.PatternPlace, &tmpPlace, 0)
		tmpPlace.Thumb = tmpPlace.GetThumb(currentSite.PluginStorage.StorageUrl, currentSite.GetDefaultThumb(int(tmpPlace.Id)))
		resultList = append(resultList, tmpPlace)
	}
	ctx.Private[node.name] = resultList
	node.wrapper.Execute(ctx, writer)
	return nil
}

func TagPlaceSiblingsParser(doc *pongo2.Parser, start *pongo2.Token, arguments *pongo2.Parser) (pongo2.INodeTag, *pongo2.Error) {
	tagNode := &tagPlaceSiblingsNode{
		args: make(map[string]pongo2.IEvaluator),
	}

	nameToken := arguments.MatchType(pongo2.TokenIdentifier)
	if nameToken == nil {
		return nil, arguments.Error("placeSiblings-tag needs a accept name.", nil)
	}
	tagNode.name = nameToken.Val

	args, err := parseWith(arguments)
	if err != nil {
		return nil, err
	}
	tagNode.args = args

	for arguments.Remaining() > 0 {
		return nil, arguments.Error("Malformed placeSiblings-tag arguments.", nil)
	}

	wrapper, endtagargs, err := doc.WrapUntilTag("endplaceSiblings")
	if err != nil {
		return nil, err
	}
	if endtagargs.Remaining() > 0 {
		endtagnameToken := endtagargs.MatchType(pongo2.TokenIdentifier)
		if endtagnameToken != nil {
			if endtagnameToken.Val != nameToken.Val {
				return nil, endtagargs.Error(fmt.Sprintf("Name for 'endplaceSiblings' must equal to 'placeSiblings'-tag's name ('%s' != '%s').",
					nameToken.Val, endtagnameToken.Val), nil)
			}
		}
		if endtagnameToken == nil || endtagargs.Remaining() > 0 {
			return nil, endtagargs.Error("Either no or only one argument (identifier) allowed for 'endplaceSiblings'.", nil)
		}
	}
	tagNode.wrapper = wrapper
	return tagNode, nil
}
