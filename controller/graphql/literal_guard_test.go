package graphql

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/graphql-go/graphql"
	"github.com/graphql-go/graphql/language/ast"
	"github.com/kataras/iris/v12"
	"github.com/kataras/iris/v12/i18n"
)

// ---------------------------------------------------------------------------
// A（P0）：深层嵌套字面量导致未认证 DoS
//
// graphql-go v0.8.1 对「深层嵌套的值」是 O(D²)：
//   - 类型不匹配时 coerceString 会用 fmt.Sprint 把整棵子树在每一层重新打印一遍；
//   - 类型匹配时 ValidateDocument 的 visitor 每层都要 json.Marshal + json.Unmarshal。
// 实测（修复前）：4 KB 的嵌套 1000 层查询占用一个 CPU 核 87 秒；
// 64 KB（maxQueryBytes 上限）占用 30~46 秒，且完全绕过只统计选择集的旧上限。
//
// 本文件锁住三道闸门：
//   1. 守卫层：值节点深度 / 节点总数上限（主闸门）
//   2. parseLiteral：递归深度闸门（纵深防御）
//   3. 变量深度闸门（纵深防御）
// ---------------------------------------------------------------------------

// buildNestedObjectLiteral 构造嵌套 depth 层的对象字面量值。
//
// 形如 {a:{a:{a:...1...}}}，共 depth 层对象 + 1 个标量。
func buildNestedObjectLiteral(depth int) string {
	var b strings.Builder
	b.WriteString("{a:")
	for i := 0; i < depth; i++ {
		b.WriteString("{a:")
	}
	b.WriteString("1")
	for i := 0; i < depth; i++ {
		b.WriteString("}")
	}
	b.WriteString("}")
	return b.String()
}

// buildLiteralQuery 构造一条带嵌套字面量实参的查询。
//
// argName 决定实参落在哪个字段上：
//   - "filter" 是 JSON 标量 → 类型匹配，走 ValidateDocument 那条 O(D²) 路径；
//   - "q" 是 String → 类型不匹配，走 coerceString 的 fmt.Sprint 那条 O(D²) 路径。
func buildLiteralQuery(argName string, depth int) string {
	return "{ archives(" + argName + ":" + buildNestedObjectLiteral(depth) + ") { total } }"
}

// ---------------------------------------------------------------------------
// 守卫层：值节点深度闸门
// ---------------------------------------------------------------------------

// TestAnalyzeQueryRejectsDeepLiteral 实参值嵌套过深必须被拒绝。
//
// 反向对照：删掉 query_guard.go 里 `case c.stats.LiteralDepth > maxLiteralDepth`
// 这一条分支 → 本用例立刻变红（查询会被放行，err 为 nil）。
func TestAnalyzeQueryRejectsDeepLiteral(t *testing.T) {
	stats, err := analyzeQuery(buildLiteralQuery("filter", 1000))
	if !errors.Is(err, ErrQueryTooDeepLiteral) {
		t.Fatalf("嵌套 1000 层的字面量应判为 %v，实际 err=%v", ErrQueryTooDeepLiteral, err)
	}
	if stats == nil {
		t.Fatal("超限时仍应返回统计结果")
	}
	if stats.LiteralDepth <= maxLiteralDepth {
		t.Fatalf("值节点深度应超过上限 %d，实际 %d", maxLiteralDepth, stats.LiteralDepth)
	}
	// 反向对照的前提：这条查询的**选择集**规模全部在旧上限之内，
	// 也就是说旧的三层上限对它完全放行，真正拦住它的只能是新闸门。
	if stats.Depth > maxQueryDepth {
		t.Fatalf("对照组前提不成立：选择集深度 %d 已超上限", stats.Depth)
	}
	if stats.RootFields > maxQueryComplexity {
		t.Fatalf("对照组前提不成立：根级字段数 %d 已超上限", stats.RootFields)
	}
	if stats.MaxSetFields > maxFieldsPerSelectionSet {
		t.Fatalf("对照组前提不成立：单 set 字段数 %d 已超上限", stats.MaxSetFields)
	}
	if stats.TotalFields > maxTotalFields {
		t.Fatalf("对照组前提不成立：字段节点总数 %d 已超上限", stats.TotalFields)
	}
}

// TestAnalyzeQueryRejectsDeepLiteralQuickly 闸门必须自己就是廉价的。
//
// 修复前这条查询要烧掉一个 CPU 核 87 秒；闸门装在守卫里就是为了在
// 毫秒级拦掉它。断言 < 1 秒，防止将来有人把闸门挪到 graphql.Do 之后。
func TestAnalyzeQueryRejectsDeepLiteralQuickly(t *testing.T) {
	start := time.Now()
	_, err := analyzeQuery(buildLiteralQuery("q", 2000))
	elapsed := time.Since(start)

	if !errors.Is(err, ErrQueryTooDeepLiteral) {
		t.Fatalf("嵌套 2000 层的字面量应判为 %v，实际 err=%v", ErrQueryTooDeepLiteral, err)
	}
	if elapsed > time.Second {
		t.Fatalf("守卫自身耗时过长：%v", elapsed)
	}
}

// TestAnalyzeQueryRejectsDeepLiteralInTypeMismatchPath 类型不匹配路径同样要拦。
//
// q 是 String 实参，收到对象 → 类型不匹配 → graphql-go 会把整棵子树
// fmt.Sprint 进错误消息。这正是修复前 4 KB 查询烧 87 秒的那条路径。
func TestAnalyzeQueryRejectsDeepLiteralInTypeMismatchPath(t *testing.T) {
	stats, err := analyzeQuery(buildLiteralQuery("q", 1000))
	if !errors.Is(err, ErrQueryTooDeepLiteral) {
		t.Fatalf("类型不匹配路径上的深层字面量应判为 %v，实际 err=%v", ErrQueryTooDeepLiteral, err)
	}
	if stats.LiteralDepth <= maxLiteralDepth {
		t.Fatalf("值节点深度应超过上限 %d，实际 %d", maxLiteralDepth, stats.LiteralDepth)
	}
}

// TestAnalyzeQueryRejectsTooManyLiteralNodes 「又宽又浅」的值节点也要拦。
//
// 深度没超，但节点总数爆了：5001 个并列的键。
func TestAnalyzeQueryRejectsTooManyLiteralNodes(t *testing.T) {
	var b strings.Builder
	b.WriteString("{ archives(filter:{")
	for i := 0; i < maxLiteralNodes+1; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, "k%d:1", i)
	}
	b.WriteString("}) { total } }")

	stats, err := analyzeQuery(b.String())
	if !errors.Is(err, ErrQueryTooManyLiteralNodes) {
		t.Fatalf("值节点总数超限应判为 %v，实际 err=%v", ErrQueryTooManyLiteralNodes, err)
	}
	if stats.LiteralNodes <= maxLiteralNodes {
		t.Fatalf("值节点总数应超过上限 %d，实际 %d", maxLiteralNodes, stats.LiteralNodes)
	}
	// 反向对照的前提：深度没超，否则拦住它的可能是深度闸门而不是节点数闸门。
	if stats.LiteralDepth > maxLiteralDepth {
		t.Fatalf("对照组前提不成立：值节点深度 %d 已超上限", stats.LiteralDepth)
	}
}

// TestAnalyzeQueryCountsLiteralInDirectives 指令里的实参值也要计数。
//
// 片段定义上的指令、字段上的指令都能带实参，漏掉任何一处都是绕过。
func TestAnalyzeQueryCountsLiteralInDirectives(t *testing.T) {
	// query { site { title @skip(if: {a:{a:1}}) } }
	deep := buildNestedObjectLiteral(200)
	query := "{ site { title @skip(if:" + deep + ") } }"
	stats, err := analyzeQuery(query)
	if !errors.Is(err, ErrQueryTooDeepLiteral) {
		t.Fatalf("指令里的深层字面量应判为 %v，实际 err=%v", ErrQueryTooDeepLiteral, err)
	}
	if stats.LiteralDepth <= maxLiteralDepth {
		t.Fatalf("值节点深度应超过上限 %d，实际 %d", maxLiteralDepth, stats.LiteralDepth)
	}
}

// TestAnalyzeQueryAllowsNormalLiteralDepth 正常深度的实参必须放行。
//
// 不能把闸门做成「一律拒绝」：业务里的 filter / extra 可能带几层嵌套的 JSON 块。
func TestAnalyzeQueryAllowsNormalLiteralDepth(t *testing.T) {
	for _, depth := range []int{1, 5, 10, maxLiteralDepth - 1} {
		query := buildLiteralQuery("filter", depth)
		if _, err := analyzeQuery(query); err != nil {
			t.Errorf("嵌套 %d 层的正常字面量不应被拒绝，实际 err=%v", depth, err)
		}
	}
	// 再深一层就必须拒（边界必须卡死，不能差一）
	if _, err := analyzeQuery(buildLiteralQuery("filter", maxLiteralDepth)); !errors.Is(err, ErrQueryTooDeepLiteral) {
		t.Fatalf("嵌套 %d 层应判为 %v，实际 err=%v", maxLiteralDepth, ErrQueryTooDeepLiteral, err)
	}
}

// ---------------------------------------------------------------------------
// 端到端：真实 HTTP 链路
// ---------------------------------------------------------------------------

// graphqlTestServer 起一个真实的 iris 服务，路由与生产一致。
func graphqlTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	app := iris.New()
	tr := i18n.New()
	if err := tr.LoadKV(i18n.LangMap{"en-US": map[string]interface{}{"anqicms": "anqicms"}}, "en-US"); err != nil {
		t.Fatalf("装载测试语言包失败：%v", err)
	}
	app.I18n = tr
	// GraphQL 端点挂了站点的「API接口」开关，测试需要一个已注册且开放了 API 的站点。
	registerTestSite(t)
	RegisterRoutes(app.Party("/api"))
	app.Build()

	srv := httptest.NewServer(app)
	t.Cleanup(srv.Close)
	return srv
}

// postGraphQL 发一条 GraphQL 请求，返回响应体与耗时。
func postGraphQLRaw(t *testing.T, srv *httptest.Server, payload map[string]interface{}) (string, time.Duration) {
	t.Helper()
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("构造请求体失败：%v", err)
	}
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/graphql", strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("构造请求失败：%v", err)
	}
	req.Header.Set("Content-Type", "application/json")

	start := time.Now()
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("请求失败：%v", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("读取响应失败：%v", err)
	}
	return string(data), time.Since(start)
}

// TestGraphQLHandlerRejectsDeepLiteral 端到端：未认证的深层字面量查询被快速拒绝，
// 而且错误消息里不得出现用户输入的值。
//
// 反向对照：删掉守卫里的 LiteralDepth 分支 → 本用例立刻变红
// （响应会变成 graphql-go 的类型错误 / 或者直接放行到执行阶段，耗时暴涨）。
func TestGraphQLHandlerRejectsDeepLiteral(t *testing.T) {
	srv := graphqlTestServer(t)

	// 对照组：正常查询必须照常返回
	data, _ := postGraphQLRaw(t, srv, map[string]interface{}{"query": "{ __typename }"})
	if !strings.Contains(data, `"code":0`) {
		t.Fatalf("正常查询应返回 code 0，实际 %s", data)
	}

	// 攻击组：类型不匹配路径（q 是 String，收到对象）
	body, elapsed := postGraphQLRaw(t, srv, map[string]interface{}{"query": buildLiteralQuery("q", 2000)})
	if !strings.Contains(body, `"code":-1`) {
		t.Fatalf("深层字面量查询必须被拒绝，实际 %s", body)
	}
	if !strings.Contains(body, ErrQueryTooDeepLiteral.Error()) {
		t.Fatalf("拒绝提示应是 %q，实际 %s", ErrQueryTooDeepLiteral.Error(), body)
	}
	// 旧漏洞正是把整棵子树塞进错误消息：既烧 CPU 又放大响应。
	if strings.Contains(body, "invalid value") || strings.Contains(body, "{a: {a:") {
		t.Fatalf("错误消息里不得回显用户输入的值，实际 %s", body)
	}
	if elapsed > time.Second {
		t.Fatalf("拒绝耗时过长：%v", elapsed)
	}
}

// TestGraphQLHandlerAllowsNormalLiteralDepth 正常深度的实参不能被误伤。
func TestGraphQLHandlerAllowsNormalLiteralDepth(t *testing.T) {
	srv := graphqlTestServer(t)

	body, _ := postGraphQLRaw(t, srv, map[string]interface{}{
		"query": "{ archives(filter:" + buildNestedObjectLiteral(6) + ") { total } }",
	})
	if strings.Contains(body, ErrQueryTooDeepLiteral.Error()) {
		t.Fatalf("正常深度的实参不应被拒，实际 %s", body)
	}
}

// ---------------------------------------------------------------------------
// parseLiteral 深度闸门（纵深防御）
// ---------------------------------------------------------------------------

// buildNestedObjectValue 造一个嵌套 depth 层的 ast.ObjectValue。
func buildNestedObjectValue(depth int) *ast.ObjectValue {
	var value ast.Value = &ast.IntValue{Value: "1"}
	for i := 0; i < depth; i++ {
		value = &ast.ObjectValue{
			Kind: "ObjectValue",
			Fields: []*ast.ObjectField{
				{
					Kind:  "ObjectField",
					Name:  &ast.Name{Value: "a"},
					Value: value,
				},
			},
		}
	}
	return value.(*ast.ObjectValue)
}

// literalDepthOf 数一数解析结果里嵌了多少层 map。
func literalDepthOf(value interface{}) int {
	depth := 0
	current := value
	for {
		m, ok := current.(map[string]interface{})
		if !ok || len(m) == 0 {
			return depth
		}
		next, ok := m["a"]
		if !ok {
			return depth
		}
		depth++
		current = next
	}
}

// TestParseLiteralStopsAtDepthLimit parseLiteral 必须在深度上限处停住。
//
// 反向对照：把 parseLiteralDepth 里的 `if depth >= maxLiteralDepth { return nil }`
// 删掉 → 递归会一路走到 1000 层，本用例立刻变红（深度变成 1000 而不是上限）。
func TestParseLiteralStopsAtDepthLimit(t *testing.T) {
	result := parseLiteral(buildNestedObjectValue(1000))
	depth := literalDepthOf(result)
	if depth != maxLiteralDepth {
		t.Fatalf("parseLiteral 应在深度 %d 处停住，实际递归了 %d 层", maxLiteralDepth, depth)
	}
	// 停住的地方必须是 nil（而不是继续把子树解析完）
	m, ok := result.(map[string]interface{})
	if !ok {
		t.Fatalf("结果不是对象：%#v", result)
	}
	_ = m
	leaf := result
	for i := 0; i < maxLiteralDepth; i++ {
		leaf = leaf.(map[string]interface{})["a"]
	}
	if leaf != nil {
		t.Fatalf("超过深度上限的那一层应当返回 nil，实际 %#v", leaf)
	}
}

// TestParseLiteralKeepsNormalValues 正常深度的值必须完整解析。
func TestParseLiteralKeepsNormalValues(t *testing.T) {
	result := parseLiteral(buildNestedObjectValue(5))
	if depth := literalDepthOf(result); depth != 5 {
		t.Fatalf("正常值应完整解析出 5 层，实际 %d 层", depth)
	}
	leaf := result
	for i := 0; i < 5; i++ {
		leaf = leaf.(map[string]interface{})["a"]
	}
	// parseLiteral 对 IntValue 返回的是 ast 里的原始字符串（既有行为，不改）
	if leaf != "1" {
		t.Fatalf("最内层应当是标量 \"1\"，实际 %#v", leaf)
	}
}

// TestJSONScalarParseLiteralStopsAtDepthLimit 标量入口同样要受闸门约束。
func TestJSONScalarParseLiteralStopsAtDepthLimit(t *testing.T) {
	value := JSONScalar.ParseLiteral(buildNestedObjectValue(1000))
	if depth := literalDepthOf(value); depth != maxLiteralDepth {
		t.Fatalf("JSONScalar.ParseLiteral 应在深度 %d 处停住，实际 %d 层", maxLiteralDepth, depth)
	}
}

// ---------------------------------------------------------------------------
// 变量深度闸门（纵深防御）
// ---------------------------------------------------------------------------

// buildDeepVariable 造一个嵌套 depth 层的变量值。
func buildDeepVariable(depth int) map[string]interface{} {
	var value interface{} = "x"
	for i := 0; i < depth; i++ {
		value = map[string]interface{}{"a": value}
	}
	return map[string]interface{}{"f": value}
}

// TestVariablesDepthComputation 变量深度计算口径要正确。
func TestVariablesDepthComputation(t *testing.T) {
	cases := []struct {
		name  string
		vars  map[string]interface{}
		depth int
	}{
		{"空变量", map[string]interface{}{}, 0},
		{"标量变量", map[string]interface{}{"f": "x"}, 0},
		{"一层对象", map[string]interface{}{"f": map[string]interface{}{"a": 1}}, 1},
		{"三层对象", map[string]interface{}{"f": map[string]interface{}{"a": map[string]interface{}{"b": map[string]interface{}{"c": 1}}}}, 3},
		{"数组也算一层", map[string]interface{}{"f": []interface{}{1, 2}}, 1},
	}
	for _, c := range cases {
		if got := variablesDepth(c.vars); got != c.depth {
			t.Errorf("%s：变量深度应为 %d，实际 %d", c.name, c.depth, got)
		}
	}
}

// TestGraphQLHandlerRejectsDeepVariables 超深变量必须在 graphql.Do 之前被拒。
//
// 反向对照：把 graphql.go 里的变量深度闸门整段删掉 → 本用例立刻变红
// （响应不再是「variables nest too deeply」）。
func TestGraphQLHandlerRejectsDeepVariables(t *testing.T) {
	srv := graphqlTestServer(t)

	// 对照组：正常深度的变量放行
	body, _ := postGraphQLRaw(t, srv, map[string]interface{}{
		"query":     "query($f: JSON){ archives(filter:$f) { total } }",
		"variables": buildDeepVariable(10),
	})
	if strings.Contains(body, "variables nest too deeply") {
		t.Fatalf("正常深度的变量不应被拒，实际 %s", body)
	}

	// 攻击组：超过 maxVariableDepth 的变量被拒
	body, elapsed := postGraphQLRaw(t, srv, map[string]interface{}{
		"query":     "query($f: JSON){ archives(filter:$f) { total } }",
		"variables": buildDeepVariable(maxVariableDepth + 1),
	})
	if !strings.Contains(body, "variables nest too deeply") {
		t.Fatalf("超深变量必须被拒绝，实际 %s", body)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("拒绝耗时过长：%v", elapsed)
	}
}

// TestGraphQLDoStillAcceptsNormalLiteral 正常字面量仍然能跑通 graphql.Do。
//
// 确认闸门没有把接口改死：JSON 标量实参在变量路径与字面量路径都要能用。
func TestGraphQLDoStillAcceptsNormalLiteral(t *testing.T) {
	site, _ := newListSite(t)

	result := runGraphQL(t, site, "{ archives(filter:{price:\"1~9999\"},limit:2) { total items { id } } }", 0)
	if len(result.Errors) > 0 {
		t.Fatalf("正常字面量不应报错：%v", result.Errors)
	}
	items := itemList(t, result, "archives")
	if len(items) != 2 {
		t.Fatalf("正常字面量应返回 2 条，实际 %d", len(items))
	}
	_ = graphql.NewObject
}

// ---------------------------------------------------------------------------
// 守卫层：type-system 定义与变量类型嵌套（绕开值节点口径的两种形态）
// ---------------------------------------------------------------------------

// buildNestedListType 构造 depth 层 List 包装的类型，如 [[[Int]]]。
func buildNestedListType(depth int) string {
	return strings.Repeat("[", depth) + "Int" + strings.Repeat("]", depth)
}

// TestAnalyzeQueryRejectsTypeSystemDefinition 含 type-system 定义的文档必须被直接拒绝。
//
// graphql-go 的 parser.Parse 接受 SDL（input / type / schema 等定义），而它们不属于
// OperationDefinition / FragmentDefinition，旧 analyzeQuery 的 switch 没有 default，
// 于是定义里的深层默认值字面量完全不计入值节点口径，被放行到 graphql.Do 的
// ValidateDocument 里走 O(D²) 路径（实测 16 KB / 4000 层约 0.94 秒、64 KB / 16000 层 18.6 秒）。
//
// 反向对照：去掉 analyzeQuery 里的 default 分支 → 本用例立刻变红（err 变回 nil）。
func TestAnalyzeQueryRejectsTypeSystemDefinition(t *testing.T) {
	shallow := "type Query { x: Int }\n{ __typename }"
	if _, err := analyzeQuery(shallow); !errors.Is(err, ErrQueryUnsupportedDefinition) {
		t.Fatalf("含 type-system 定义的文档应判为 %v，实际 err=%v", ErrQueryUnsupportedDefinition, err)
	}

	deep := "input X { a: String = " + buildNestedObjectLiteral(1000) + " }\n{ __typename }"
	stats, err := analyzeQuery(deep)
	if !errors.Is(err, ErrQueryUnsupportedDefinition) {
		t.Fatalf("藏在 input 定义默认值里的深层字面量应判为 %v，实际 err=%v stats=%+v",
			ErrQueryUnsupportedDefinition, err, stats)
	}
}

// TestAnalyzeQueryRejectsDeepVariableType 变量类型包装过深必须被拒绝，边界不多不少。
//
// graphql-go 对嵌套 List 类型的校验同样是 O(D²)（实测 14 KB / 7000 层校验 278ms，
// 60 KB / 30000 层执行阶段 6.46 秒），而类型不是值节点，旧守卫统计不到。
//
// 反向对照：去掉 analyzeQuery 里的 TypeDepth 分支 → 本用例立刻变红（err 变回 nil）。
func TestAnalyzeQueryRejectsDeepVariableType(t *testing.T) {
	allowed := "query($v: " + buildNestedListType(maxTypeNesting) + ") { __typename }"
	if _, err := analyzeQuery(allowed); err != nil {
		t.Fatalf("嵌套 %d 层的变量类型应放行，实际 err=%v", maxTypeNesting, err)
	}

	rejected := "query($v: " + buildNestedListType(maxTypeNesting+1) + ") { __typename }"
	stats, err := analyzeQuery(rejected)
	if !errors.Is(err, ErrQueryTooDeepType) {
		t.Fatalf("嵌套 %d 层的变量类型应判为 %v，实际 err=%v", maxTypeNesting+1, ErrQueryTooDeepType, err)
	}
	if stats == nil || stats.TypeDepth != maxTypeNesting+1 {
		t.Fatalf("TypeDepth 应记录为 %d，实际 %+v", maxTypeNesting+1, stats)
	}

	// NonNull 包装同样计入层数：maxTypeNesting-1 层 List + 1 层 NonNull = maxTypeNesting 放行，
	// maxTypeNesting 层 List + 1 层 NonNull = maxTypeNesting+1 拒绝。
	nnAllowed := "query($v: " + strings.Repeat("[", maxTypeNesting-1) + "Int!" +
		strings.Repeat("]", maxTypeNesting-1) + ") { __typename }"
	if _, err := analyzeQuery(nnAllowed); err != nil {
		t.Fatalf("List+NonNull 合计 %d 层应放行，实际 err=%v", maxTypeNesting, err)
	}
	nnRejected := "query($v: " + strings.Repeat("[", maxTypeNesting) + "Int!" +
		strings.Repeat("]", maxTypeNesting) + ") { __typename }"
	if _, err := analyzeQuery(nnRejected); !errors.Is(err, ErrQueryTooDeepType) {
		t.Fatalf("List+NonNull 合计 %d 层应判为 %v，实际 err=%v",
			maxTypeNesting+1, ErrQueryTooDeepType, err)
	}
}

// TestGraphQLHandlerRejectsDefinitionAndTypeBypass 端到端：两种绕过形态在 HTTP 链路
// 上都必须被毫秒级拒绝，正常列表类型变量不被误伤。
//
// 反向对照：去掉 default 分支或 TypeDepth 分支 → 对应请求会放行到 graphql.Do，
// 耗时从毫秒级涨到秒级（实测 SDL 4000 层约 0.94 秒、16000 层 18.6 秒，8000 层按 O(D²)
// 约 4 秒；嵌套类型 30000 层约 6.5 秒）。
func TestGraphQLHandlerRejectsDefinitionAndTypeBypass(t *testing.T) {
	srv := graphqlTestServer(t)

	// 对照组：正常的列表类型变量不能误伤
	body, _ := postGraphQLRaw(t, srv, map[string]interface{}{
		"query": "query($ids: [Int!]) { __typename }",
	})
	if strings.Contains(body, ErrQueryTooDeepType.Error()) ||
		strings.Contains(body, ErrQueryUnsupportedDefinition.Error()) {
		t.Fatalf("正常变量类型不应被守卫拒绝，实际 %s", body)
	}

	// type-system 定义里藏深层默认值字面量（约 32 KB / 8000 层）
	sdl := "input X { a: String = " + buildNestedObjectLiteral(8000) + " }\n{ __typename }"
	body, elapsed := postGraphQLRaw(t, srv, map[string]interface{}{"query": sdl})
	if !strings.Contains(body, ErrQueryUnsupportedDefinition.Error()) {
		t.Fatalf("含 type-system 定义的查询必须被拒绝，实际 %s", body)
	}
	if elapsed > time.Second {
		t.Fatalf("拒绝 SDL 定义耗时过长：%v", elapsed)
	}

	// 超深嵌套变量类型（约 60 KB / 30000 层 List）
	deepType := "query($v: " + buildNestedListType(30000) + ") { __typename }"
	body, elapsed = postGraphQLRaw(t, srv, map[string]interface{}{"query": deepType})
	if !strings.Contains(body, ErrQueryTooDeepType.Error()) {
		t.Fatalf("超深变量类型必须被拒绝，实际 %s", body)
	}
	if elapsed > time.Second {
		t.Fatalf("拒绝超深变量类型耗时过长：%v", elapsed)
	}
}
