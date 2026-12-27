package graphql

import (
	"log"
	"net/http"

	"github.com/graphql-go/graphql"
	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
)

const (
	// maxGraphQLBodyBytes GraphQL 请求体最大字节数。
	// 查询语句本身受 maxQueryBytes 限制，这里再兜一层，防止超大 body 打满内存。
	maxGraphQLBodyBytes = 256 * 1024
	// maxVariableDepth 变量里允许的最大嵌套深度。
	//
	// 变量路径当前**实测不构成 DoS**：Go 的 encoding/json 对嵌套深度有 10000 的上限，
	// 更深的变量在 ctx.ReadJSON 阶段就被拒（实测 9900 层 graphql.Do 耗时 0.1 毫秒）；
	// 而且变量已经被物化成 map，coerceString 走 fmt.Sprintf("%v", map) ——
	// 整棵树只打印一次，是 O(D) 而不是字面量路径的 O(D²)。
	//
	// 这里加闸门是纵深防御：挡住「未来 graphql-go 行为变化」，
	// 以及「绕过字面量闸门、从变量侧绕行」的路径。
	// 上限比字面量的 maxLiteralDepth（32）宽松：filter / extra 这类 JSON 标量实参
	// 可能带几层嵌套的 JSON 块。
	maxVariableDepth = 64
)

// GraphQLHandler 处理GraphQL请求
func GraphQLHandler(ctx iris.Context) {
	// 限制请求体大小，避免超大 body 打满内存
	if ctx.Request().Body != nil {
		ctx.Request().Body = http.MaxBytesReader(ctx.ResponseWriter(), ctx.Request().Body, maxGraphQLBodyBytes)
	}

	// 解析GraphQL请求
	var params struct {
		Query         string                 `json:"query"`
		OperationName string                 `json:"operationName"`
		Variables     map[string]interface{} `json:"variables"`
	}

	if err := ctx.ReadJSON(&params); err != nil {
		ctx.JSON(iris.Map{
			"code": -1,
			"msg":  "invalid GraphQL params",
		})
		return
	}

	// 验证查询安全性：片段必须展开后再统计，否则 fragments 可以绕过复杂度限制，
	// 让超大字段集进入 graphql-go 的两两比较规则（O(n²)）打满 CPU。
	// 这里失败即拒绝，不再往下交给 graphql.Do（否则会二次解析并跳过守卫）。
	if params.Query != "" {
		if _, err := analyzeQuery(params.Query); err != nil {
			log.Printf("GraphQL query rejected: %v", err)
			ctx.JSON(iris.Map{
				"code": -1,
				"msg":  queryErrorMessage(err),
			})
			return
		}
	}

	// 通过守卫之后再取站点：不合规的请求不该碰到站点状态
	currentSite := provider.CurrentSite(ctx)

	// 变量深度闸门（纵深防御）：在 graphql.Do 之前挡住超深的变量。
	if depth := variablesDepth(params.Variables); depth > maxVariableDepth {
		log.Printf("GraphQL variables rejected: depth=%d", depth)
		ctx.JSON(iris.Map{
			"code": -1,
			"msg":  "GraphQL variables nest too deeply",
		})
		return
	}

	// 执行GraphQL查询
	result := graphql.Do(graphql.Params{
		Schema:         Schema,
		RequestString:  params.Query,
		VariableValues: params.Variables,
		OperationName:  params.OperationName,
		Context:        ctx.Request().Context(),
		RootObject: map[string]interface{}{
			"site": currentSite,
			"ctx":  ctx,
		},
	})

	if len(result.Errors) > 0 {
		log.Printf("GraphQL Error: %#v", result.Errors)
		ctx.JSON(iris.Map{
			"code": -1,
			"msg":  result.Errors[0].Message,
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": 0,
		"data": result.Data,
		"msg":  "",
	})
}

// variablesDepth 计算变量值的最大嵌套深度。
//
// 最外层的 variables 映射本身是 GraphQL 协议的一部分，不计入深度，
// 只看每个变量值自己的嵌套层数。
func variablesDepth(vars map[string]interface{}) int {
	depth := 0
	for _, value := range vars {
		if d := variableValueDepth(value); d > depth {
			depth = d
		}
	}
	return depth
}

// variableValueDepth 计算单个变量值的嵌套深度。
//
// 标量深度为 0；对象 / 数组算一层，再加上下层里的最大值。
func variableValueDepth(value interface{}) int {
	switch v := value.(type) {
	case map[string]interface{}:
		depth := 0
		for _, item := range v {
			if d := variableValueDepth(item); d > depth {
				depth = d
			}
		}
		return depth + 1
	case []interface{}:
		depth := 0
		for _, item := range v {
			if d := variableValueDepth(item); d > depth {
				depth = d
			}
		}
		return depth + 1
	default:
		return 0
	}
}

// GraphQLPlaygroundHandler 提供GraphQL Playground界面
func GraphQLPlaygroundHandler(ctx iris.Context) {
	// 非开发环境禁用 Playground
	if config.Server.Server.Env != "development" {
		ctx.StatusCode(404)
		return
	}
	// 使用 WriteString 输出，避免 HTML 中的 % (如 width: 100%) 被 fmt.Fprintf 当作格式符处理
	htmlContent := `
<!DOCTYPE html>
<html>
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>GraphQL Playground</title>
  <link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/graphql-playground-react/build/static/css/index.css" />
  <link rel="shortcut icon" href="https://cdn.jsdelivr.net/npm/graphql-playground-react/build/favicon.png" />
  <script src="https://cdn.jsdelivr.net/npm/graphql-playground-react/build/static/js/middleware.js"></script>
</head>
<body>
  <div id="root">
    <style>
      body {
        background-color: rgb(23, 42, 58);
        font-family: Open Sans, sans-serif;
        height: 90vh;
      }
      #root {
        height: 100%;
        width: 100%;
        display: flex;
        align-items: center;
        justify-content: center;
      }
      .loading {
        font-size: 32px;
        font-weight: 200;
        color: rgba(255, 255, 255, .6);
        margin-left: 20px;
      }
      img {
        width: 78px;
        height: 78px;
      }
      .title {
        font-weight: 400;
      }
    </style>
    <img src='https://cdn.jsdelivr.net/npm/graphql-playground-react/build/logo.png' alt=''>
    <div class="loading"> Loading
      <span class="title">GraphQL Playground</span>
    </div>
  </div>
  <script>window.addEventListener('load', function (event) {
      GraphQLPlayground.init(document.getElementById('root'), {
        endpoint: '/api/graphql'
      })
    })</script>
</body>
</html>
`
	ctx.ContentType("text/html; charset=utf-8")
	_, _ = ctx.WriteString(htmlContent)
}
