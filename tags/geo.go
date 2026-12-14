package tags

import (
	"strings"

	"github.com/flosch/pongo2/v6"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/provider"
)

// tagGeoNode 实现 {% geo with name="LegalName" %}。
//
// 为什么单独开一个标签，而不是把所有字段塞进 system：system 是「系统设置」的
// 出口，GEO 实体是另一份配置。模板里写 {% system with name="LegalName" %} 会
// 让人以为去改了系统设置；显式的 {% geo %} 一眼能看出取的是实体单一事实源。
//
// 实体未启用时所有字段输出空字符串 —— 模板里用 {% if %} 判断即可，不要在这里
// 回落旧配置，否则「关了开关还在输出」会让人以为开关坏了。
type tagGeoNode struct {
	name string
	args map[string]pongo2.IEvaluator
}

func (node *tagGeoNode) Execute(ctx *pongo2.ExecutionContext, writer pongo2.TemplateWriter) *pongo2.Error {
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
		currentSite = provider.GetWebsite(uint(args["siteId"].Integer()))
	}

	fieldName := ""
	if args["name"] != nil {
		fieldName = library.Case2Camel(args["name"].String())
	}

	content := geoFieldValue(currentSite, fieldName)

	// output
	if node.name == "" {
		writer.WriteString(content)
	} else {
		ctx.Private[node.name] = content
	}
	return nil
}

// geoFieldValue 把实体快照映射成模板可用的字符串。
//
// 多个值的字段（服务区域/资质/sameAs）用逗号拼接：模板里要循环的场景很少，
// 真需要结构化循环时应该走 JSON-LD 或 API，而不是逗号串。
func geoFieldValue(site *provider.Website, fieldName string) string {
	entity := site.GeoEntity()
	if entity == nil {
		return ""
	}
	switch fieldName {
	case "Name":
		return entity.Name
	case "LegalName":
		return entity.LegalName
	case "TaxId", "TaxID":
		return entity.TaxID
	case "FoundingDate":
		return entity.FoundingDate
	case "Url", "BaseUrl":
		return entity.Url
	case "Logo":
		return entity.Logo
	case "Description":
		return entity.Description
	case "Telephone":
		return entity.Telephone
	case "Email":
		return entity.Email
	case "Address":
		return entity.AddressLine()
	case "StreetAddress":
		return entity.Street
	case "AddressLocality":
		return entity.City
	case "AddressRegion":
		return entity.Region
	case "PostalCode":
		return entity.PostalCode
	case "AddressCountry":
		return entity.Country
	case "Latitude":
		return entity.Latitude
	case "Longitude":
		return entity.Longitude
	case "AreaServed":
		return strings.Join(entity.AreaServed, ",")
	case "Credentials":
		return strings.Join(entity.CredentialNames(), ",")
	case "SameAs":
		return strings.Join(entity.SameAsUrls(), ",")
	case "IsPerson":
		if entity.IsPerson() {
			return "true"
		}
		return ""
	}
	return ""
}

func TagGeoParser(doc *pongo2.Parser, start *pongo2.Token, arguments *pongo2.Parser) (pongo2.INodeTag, *pongo2.Error) {
	tagNode := &tagGeoNode{
		args: make(map[string]pongo2.IEvaluator),
	}
	nameToken := arguments.MatchType(pongo2.TokenIdentifier)
	if nameToken == nil {
		return nil, arguments.Error("geo-tag needs a accept name.", nil)
	}
	if nameToken.Val == "with" {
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
		return nil, arguments.Error("Malformed geo-tag arguments.", nil)
	}
	return tagNode, nil
}
