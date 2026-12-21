package tags

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/flosch/pongo2/v6"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/provider"
)

type tagSystemNode struct {
	name string
	args map[string]pongo2.IEvaluator
}

func (node *tagSystemNode) Execute(ctx *pongo2.ExecutionContext, writer pongo2.TemplateWriter) *pongo2.Error {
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

	fieldName := ""
	if args["name"] != nil {
		fieldName = args["name"].String()
		fieldName = library.Case2Camel(fieldName)
	}

	var content string

	// GEO 实体启用后，站点标识类字段以实体配置为准：页脚、页头都靠这几个标签
	// 取名字/域名/Logo，不在这里接管的话，页脚与 JSON-LD 立刻各说一套
	// （G-24 五处载体一致性就是这么挂的）。
	geoHandled := false
	if entity := currentSite.GeoEntity(); entity != nil {
		switch fieldName {
		case "SiteName":
			content = entity.Name
			geoHandled = true
		case "SiteUrl", "BaseUrl":
			content = entity.Url
			geoHandled = true
		case "SiteLogo":
			content = entity.Logo
			geoHandled = true
		case "LegalName":
			content = entity.LegalName
			geoHandled = true
		case "TaxID":
			content = entity.TaxID
			geoHandled = true
		case "FoundingDate":
			content = entity.FoundingDate
			geoHandled = true
		case "EntityDescription":
			content = entity.Description
			geoHandled = true
		}
	}

	// TemplateUrl 实时算出来, 它的计算方式是 /static/{TemplateName}
	if geoHandled {
		// 已由 GEO 实体接管，不再走系统设置/自定义字段/反射兜底。
	} else if fieldName == "TemplateUrl" {
		// 多语言的调整
		mainSite := currentSite.GetMainWebsite()
		baseUrl := currentSite.System.BaseUrl
		if mainSite.MultiLanguage.Open && mainSite.Id != currentSite.Id {
			if mainSite.MultiLanguage.Type == config.MultiLangTypeDirectory {
				// 替换目录
				baseUrl = mainSite.System.BaseUrl + "/" + currentSite.System.Language
			} else if mainSite.MultiLanguage.Type == config.MultiLangTypeSame {
				baseUrl = mainSite.System.BaseUrl
			}
		}
		content = strings.TrimRight(baseUrl, "/") + "/static/" + currentSite.System.TemplateName + "/"
		// 如果是多站点，除了独立域名外，另外两种方式的静态资源，都采用目录形式，否则会导致加载异常
	} else if fieldName == "SiteLogo" {
		content = currentSite.System.SiteLogo
		if !strings.HasPrefix(content, "http") {
			content = currentSite.PluginStorage.StorageUrl + currentSite.System.SiteLogo
		}
	} else if fieldName == "Now" {
		format := ""
		if args["format"] != nil {
			format = args["format"].String()
		}
		nowTime := time.Now().In(currentSite.GetLocation())
		if format != "" {
			content = nowTime.Format(format)
		} else {
			content = strconv.FormatInt(nowTime.Unix(), 10)
		}
	} else if fieldName == "SeoTitle" || fieldName == "SiteTitle" {
		content = currentSite.Index.SeoTitle
	} else if fieldName == "SeoKeywords" || fieldName == "SiteKeywords" {
		content = currentSite.Index.SeoKeywords
	} else if fieldName == "SeoDescription" || fieldName == "SiteDescription" {
		content = currentSite.Index.SeoDescription
	} else if fieldName == "Sep" {
		content = currentSite.Index.Sep
		if content == "" {
			content = " - "
		}
	} else if fieldName == "MaxSnippet" {
		// R-621：模板也可用 {% system with name="MaxSnippet" %} 取开关；
		// 为空字符串时 if 视为 false，非空时输出 "true"。
		if currentSite.Index != nil && currentSite.Index.MaxSnippet {
			content = "true"
		}
	} else if fieldName == "SiteName" {
		content = currentSite.System.SiteName
	} else if fieldName == "SiteUrl" || fieldName == "BaseUrl" {
		content = currentSite.System.BaseUrl
	} else if fieldName == "Language" || fieldName == "CurrentLanguage" {
		content = currentSite.System.Language
		if lang := ctx.Public["language"]; lang != nil {
			content = lang.(string)
		}
	}
	if !geoHandled && content == "" {
		if currentSite.System.ExtraFields != nil {
			for i := range currentSite.System.ExtraFields {
				if currentSite.System.ExtraFields[i].Name == fieldName {
					content = fmt.Sprint(currentSite.System.ExtraFields[i].Value)
					if content == "" && currentSite.System.ExtraFields[i].Content != "" {
						content = currentSite.System.ExtraFields[i].Content
					}
					break
				}
			}
		}
	}
	if !geoHandled && content == "" {
		v := reflect.ValueOf(*currentSite.System)
		f := v.FieldByName(fieldName)

		content = fmt.Sprint(f)
		// 增加header支持
		if !f.IsValid() {
			content = currentSite.CtxOri().GetHeader(fieldName)
		}
	}

	// output
	if node.name == "" {
		writer.WriteString(content)
	} else {
		ctx.Private[node.name] = content
	}

	return nil
}

func TagSystemParser(doc *pongo2.Parser, start *pongo2.Token, arguments *pongo2.Parser) (pongo2.INodeTag, *pongo2.Error) {
	tagNode := &tagSystemNode{
		args: make(map[string]pongo2.IEvaluator),
	}

	nameToken := arguments.MatchType(pongo2.TokenIdentifier)
	if nameToken == nil {
		return nil, arguments.Error("system-tag needs a accept name.", nil)
	}

	if nameToken.Val == "with" {
		//with 需要退回
		arguments.ConsumeN(-1)
	} else {
		tagNode.name = nameToken.Val
	}

	// After having parsed the name we're gonna parse the with options
	args, err := parseWith(arguments)
	if err != nil {
		return nil, err
	}
	tagNode.args = args

	for arguments.Remaining() > 0 {
		return nil, arguments.Error("Malformed system-tag arguments.", nil)
	}

	return tagNode, nil
}
