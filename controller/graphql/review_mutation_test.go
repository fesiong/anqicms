package graphql

import (
	"database/sql/driver"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kataras/iris/v12/i18n"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
)

// ---------------------------------------------------------------------------
// P0-2：createReview 之前是 `// todo` 桩，返回 nil, nil 谎报成功
// ---------------------------------------------------------------------------

// newReviewSite 造一个带假订单/假用户的站点。
//
// orderUserId 是订单归属的会员；orderHasReview 是订单的「已评价」标记。
func newReviewSite(t *testing.T, orderUserId uint, orderHasReview int) (*provider.Website, *fakeSQL) {
	t.Helper()
	d := &fakeSQL{lastInsertID: 4242}
	d.rows = func(query string, _ []driver.NamedValue) (*fakeRows, error) {
		q := strings.ToLower(query)
		switch {
		case strings.HasPrefix(strings.TrimSpace(q), "explain"):
			return &fakeRows{columns: []string{"rows"}, data: [][]driver.Value{{"0"}}}, nil
		case strings.Contains(q, "count(*)"):
			return &fakeRows{columns: []string{"count(*)"}, data: [][]driver.Value{{int64(1)}}}, nil
		case strings.Contains(q, "from `orders`"):
			return &fakeRows{
				columns: []string{"id", "order_id", "user_id", "has_review", "type", "status", "amount", "created_time"},
				data: [][]driver.Value{{
					int64(7), "202601021504050001", int64(orderUserId), int64(orderHasReview),
					"goods", int64(1), int64(100), int64(1700000000),
				}},
			}, nil
		case strings.Contains(q, "from `order_details`"):
			return &fakeRows{
				columns: []string{"id", "order_id", "user_id", "goods_id", "goods_sku_id", "price", "quantity", "status", "created_time"},
				data: [][]driver.Value{{
					int64(11), "202601021504050001", int64(orderUserId), int64(555), int64(0),
					int64(100), int64(1), int64(1), int64(1700000000),
				}},
			}, nil
		case strings.Contains(q, "from `users`"):
			return fakeUserRows(46, "buyer", "buyer@example.com", "13800000000", "INVITE-BUYER", 100), nil
		default:
			return &fakeRows{}, nil
		}
	}
	site := newTestSite(t, d)
	site.System.ShopMode = 1
	// 挂真实语言包：TplTr 走的是 w.TplI18n，测试站点不挂的话
	// 找不到的键会原样返回键名（「权限不足」会变成 "InsufficientPermissions"），
	// 越权提示这类断言就测不出真实效果。
	tr := i18n.New()
	if err := tr.Load("../../locales/*/*.yml", "zh-CN"); err != nil {
		t.Fatalf("装载语言包失败：%v", err)
	}
	site.TplI18n = tr
	return site, d
}

// TestCreateReviewRequiresLogin 未登录不能发评价。
//
// 反向对照：把 createReview 里的登录校验删掉（return nil, nil 变回旧桩），
// 本用例立刻变红 —— 旧行为是 code 0 + data.createReview = null。
func TestCreateReviewRequiresLogin(t *testing.T) {
	site, d := newReviewSite(t, 46, 0)

	result := runGraphQL(t, site, `mutation{createReview(content:"很好",score:5){id}}`, 0)

	if len(result.Errors) == 0 {
		t.Fatalf("未登录发评价必须报错，实际结果：%#v", result.Data)
	}
	root, ok := result.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("结果不是对象：%#v", result.Data)
	}
	if v, ok := root["createReview"]; !ok || v != nil {
		t.Fatalf("未登录发评价时 createReview 必须为 null，实际 %#v", root["createReview"])
	}
	msg := result.Errors[0].Message
	if !strings.Contains(msg, "登录") && !strings.Contains(strings.ToLower(msg), "login") {
		t.Fatalf("错误提示应当说明需要登录，实际 %q", msg)
	}
	// 一条评价都不许写库
	for _, q := range d.sqlLog() {
		if strings.Contains(strings.ToLower(q.sql), "insert into `order_reviews`") {
			t.Fatalf("未登录时不得写入评价，实际 SQL：%s", q.sql)
		}
	}
}

// TestCreateReviewRejectsOtherUsersOrder 订单不是自己的：拒绝。
func TestCreateReviewRejectsOtherUsersOrder(t *testing.T) {
	site, d := newReviewSite(t, 99, 0)

	result := runGraphQL(t, site, `mutation{createReview(order_id:"202601021504050001",content:"很好",score:5){id}}`, 46)

	if len(result.Errors) == 0 {
		t.Fatalf("评价别人的订单必须报错，实际结果：%#v", result.Data)
	}
	for _, q := range d.sqlLog() {
		if strings.Contains(strings.ToLower(q.sql), "insert into `order_reviews`") {
			t.Fatalf("订单不属于自己时不得写入评价，实际 SQL：%s", q.sql)
		}
	}
}

// TestCreateReviewRejectsReviewedOrder 订单已评价过：拒绝。
func TestCreateReviewRejectsReviewedOrder(t *testing.T) {
	site, d := newReviewSite(t, 46, 1)

	result := runGraphQL(t, site, `mutation{createReview(order_id:"202601021504050001",content:"很好",score:5){id}}`, 46)

	if len(result.Errors) == 0 {
		t.Fatalf("已评价的订单必须报错，实际结果：%#v", result.Data)
	}
	for _, q := range d.sqlLog() {
		if strings.Contains(strings.ToLower(q.sql), "insert into `order_reviews`") {
			t.Fatalf("已评价的订单不得重复写入，实际 SQL：%s", q.sql)
		}
	}
}

// TestCreateReviewRequiresShopMode 非商城模式：拒绝。
func TestCreateReviewRequiresShopMode(t *testing.T) {
	site, d := newReviewSite(t, 46, 0)
	site.System.ShopMode = 0

	result := runGraphQL(t, site, `mutation{createReview(content:"很好",score:5){id}}`, 46)

	if len(result.Errors) == 0 {
		t.Fatalf("非商城模式必须报错，实际结果：%#v", result.Data)
	}
	for _, q := range d.sqlLog() {
		if strings.Contains(strings.ToLower(q.sql), "insert into `order_reviews`") {
			t.Fatalf("非商城模式不得写入评价，实际 SQL：%s", q.sql)
		}
	}
}

// TestCreateReviewActuallySaves 已登录 + 自己的订单：真的写库，并返回真实评价。
//
// 反向对照：把 createReview 改回 `return nil, nil` 的旧桩，本用例立刻变红
// （既没有 INSERT，也没有返回带 id 的评价对象）。
func TestCreateReviewActuallySaves(t *testing.T) {
	site, d := newReviewSite(t, 46, 0)

	result := runGraphQL(t, site, `mutation{createReview(order_id:"202601021504050001",content:"很好",score:4){id archive_id content score status}}`, 46)

	if len(result.Errors) > 0 {
		t.Fatalf("正常发评价不该报错：%v", result.Errors)
	}
	review := dataMap(t, result, "createReview")
	if id, ok := review["id"].(int); !ok || id == 0 {
		t.Fatalf("返回的评价必须带真实 id，实际 %#v", review["id"])
	}
	if review["content"] != "很好" {
		t.Fatalf("返回的评价内容不对，实际 %#v", review["content"])
	}
	if score, ok := review["score"].(int); !ok || score != 4 {
		t.Fatalf("返回的评分不对，实际 %#v", review["score"])
	}
	if status, ok := review["status"].(int); !ok || status != 1 {
		t.Fatalf("已登录的评价应当直接通过（status=1），实际 %#v", review["status"])
	}
	if archiveId, ok := review["archive_id"].(int); !ok || archiveId != 555 {
		t.Fatalf("订单评价应当落到订单里的商品（archive_id=555），实际 %#v", review["archive_id"])
	}

	inserted := false
	for _, q := range d.sqlLog() {
		if strings.Contains(strings.ToLower(q.sql), "insert into `order_reviews`") {
			inserted = true
		}
	}
	if !inserted {
		t.Fatalf("评价必须真的写库，实际 SQL：%v", d.sqlLog())
	}
}

// TestCreateReviewIgnoresClientUserName 客户端传的 user_name / email 一律忽略。
func TestCreateReviewIgnoresClientUserName(t *testing.T) {
	site, d := newReviewSite(t, 46, 0)

	result := runGraphQL(t, site, `mutation{createReview(archive_id:555,content:"很好",score:5,user_name:"冒充者",email:"fake@example.com"){id}}`, 46)
	if len(result.Errors) > 0 {
		t.Fatalf("正常发评价不该报错：%v", result.Errors)
	}

	for _, q := range d.sqlLog() {
		if strings.Contains(strings.ToLower(q.sql), "insert into `order_reviews`") {
			if strings.Contains(sprintJSON(q.args), "冒充者") || strings.Contains(sprintJSON(q.args), "fake@example.com") {
				t.Fatalf("评价人必须以登录用户为准，实际写入参数：%v", q.args)
			}
		}
	}
}

// TestCreateReviewValidatesScore 分数越界要报错。
func TestCreateReviewValidatesScore(t *testing.T) {
	site, d := newReviewSite(t, 46, 0)

	result := runGraphQL(t, site, `mutation{createReview(content:"很好",score:9){id}}`, 46)
	if len(result.Errors) == 0 {
		t.Fatalf("越界的分数必须报错，实际结果：%#v", result.Data)
	}
	for _, q := range d.sqlLog() {
		if strings.Contains(strings.ToLower(q.sql), "insert into `order_reviews`") {
			t.Fatalf("越界的分数不得写入评价，实际 SQL：%s", q.sql)
		}
	}
}

// TestCreateReviewRequiresArchiveOrOrder 评价必须指明是哪个商品。
//
// 没有 archive_id 也没有 order_id 时，SaveOrderReview 会写出一条 archive_id=0 的
// 「孤儿评价」——谁的商品页面上都不会出现它；走更新分支（id > 0）时更糟：
// req.ArchiveId 会把原来的 archive_id 整个覆盖成 0。
//
// 反向对照：把 createReview 里「archive_id 或 order_id 至少给一个」的校验删掉，
// 本用例立刻变红。
func TestCreateReviewRequiresArchiveOrOrder(t *testing.T) {
	site, d := newReviewSite(t, 46, 0)

	result := runGraphQL(t, site, `mutation{createReview(content:"很好",score:5){id}}`, 46)

	if len(result.Errors) == 0 {
		t.Fatalf("没有指定商品时必须报错，实际结果：%#v", result.Data)
	}
	for _, q := range d.sqlLog() {
		if strings.Contains(strings.ToLower(q.sql), "insert into `order_reviews`") {
			t.Fatalf("不得写出 archive_id=0 的孤儿评价，实际 SQL：%s", q.sql)
		}
	}
}

// TestCreateReviewDoesNotEchoIpAndEmail mutation 返回的评价不得带出评价人的邮箱和 IP。
//
// Review 类型暴露了 ip / email 字段，而查询侧（resolveReviews）走的是
// provider.SanitizePublicReviews —— 公开路径统一不回吐这两个字段。
// 写侧必须同口径，否则「评价接口」就成了绕过脱敏的后门。
//
// 反向对照：把 createReview 里的 SanitizePublicReview 调用去掉，本用例立刻变红。
func TestCreateReviewDoesNotEchoIpAndEmail(t *testing.T) {
	site, _ := newReviewSite(t, 46, 0)

	result := runGraphQL(t, site,
		`mutation{createReview(archive_id:555,content:"很好",score:5){id email ip user_name}}`, 46)

	if len(result.Errors) > 0 {
		t.Fatalf("正常发评价不该报错：%v", result.Errors)
	}
	review := dataMap(t, result, "createReview")
	if v, ok := review["email"].(string); !ok || v != "" {
		t.Fatalf("评价回执不得带出邮箱，实际 %#v", review["email"])
	}
	if v, ok := review["ip"].(string); !ok || v != "" {
		t.Fatalf("评价回执不得带出 IP，实际 %#v", review["ip"])
	}
}

// TestCreateReviewUsesLocalePermissionMessage 越权访问订单时，提示要用真实存在的语言包键。
//
// TplTr 找不到键时会原样返回键名（locales 里没有 NoPermission 这个键），
// 那会把 "NoPermission" 这种内部键名直接甩给 API 使用者。
func TestCreateReviewUsesLocalePermissionMessage(t *testing.T) {
	site, _ := newReviewSite(t, 99, 0)

	result := runGraphQL(t, site,
		`mutation{createReview(order_id:"202601021504050001",content:"很好",score:5){id}}`, 46)

	if len(result.Errors) == 0 {
		t.Fatalf("评价别人的订单必须报错，实际结果：%#v", result.Data)
	}
	msg := result.Errors[0].Message
	if strings.Contains(msg, "NoPermission") || strings.Contains(msg, "OrderStatusError") {
		t.Fatalf("提示里出现了语言包里并不存在的键名：%q", msg)
	}
	if !strings.Contains(msg, "权限") {
		t.Fatalf("越权提示应当是翻译好的文案，实际 %q", msg)
	}
}

// ---------------------------------------------------------------------------
// P0-3：POST /api/graphql 必须挂 CheckApiOpen
// ---------------------------------------------------------------------------

// postGraphQL 通过真实路由 POST 一条 GraphQL 查询，返回响应体。
func postGraphQL(t *testing.T, site *provider.Website, query string) string {
	t.Helper()

	// 把站点放进注册表，provider.CurrentSite 才会认它。
	restore := provider.RegisterWebsiteForTest(site)
	t.Cleanup(restore)

	app := irisAppForTest(t)
	RegisterRoutes(app.Party("/api"))
	if err := app.Build(); err != nil {
		t.Fatalf("构建 iris 应用失败：%v", err)
	}

	body := `{"query":"` + strings.ReplaceAll(query, `"`, `\"`) + `"}`
	req := httptest.NewRequest(http.MethodPost, "/api/graphql", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	return rec.Body.String()
}

// TestGraphQLEndpointRequiresApiOpen 站点没开放 API 接口时，GraphQL 端点必须拒绝。
//
// 反向对照：把 routes.go 里的 controller.CheckApiOpen 摘掉，本用例立刻变红
// （响应会变成 code 0 + 正常数据）。
func TestGraphQLEndpointRequiresApiOpen(t *testing.T) {
	site, _ := newReviewSite(t, 46, 0)
	site.Safe = &config.SafeConfig{APIOpen: 0}

	body := postGraphQL(t, site, `{__typename}`)

	if !strings.Contains(body, `"code":-1`) {
		t.Fatalf("API 接口未开放时必须被拒绝，实际响应：%s", body)
	}
	if !strings.Contains(body, "API接口功能未开放") {
		t.Fatalf("拒绝提示应当是「API接口功能未开放」，实际响应：%s", body)
	}
	// 一个数据都不许返回
	if strings.Contains(body, `"data"`) {
		t.Fatalf("被拒绝时不得返回任何数据，实际响应：%s", body)
	}
}

// TestGraphQLEndpointWorksWhenApiOpen 开放 API 接口时，端点照常工作（防止把接口改死）。
func TestGraphQLEndpointWorksWhenApiOpen(t *testing.T) {
	site, _ := newReviewSite(t, 46, 0)
	site.Safe = &config.SafeConfig{APIOpen: 1}

	body := postGraphQL(t, site, `{__typename}`)

	if !strings.Contains(body, `"code":0`) {
		t.Fatalf("API 接口开放时必须正常返回，实际响应：%s", body)
	}
}
