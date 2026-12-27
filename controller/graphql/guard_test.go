package graphql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/graphql-go/graphql"
	"github.com/kataras/iris/v12"
	"github.com/kataras/iris/v12/i18n"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/provider"
)

// ---------------------------------------------------------------------------
// 假数据库驱动
//
// 参照 provider 包既有的做法（provider/archive_query_count_test.go 的
// archiveQuerySQL）：用 driver.Conn 的实现顶替真实连接，记录所有 SQL，
// 按 SQL 文本返回假行。这样既能验证「筛选条件真的进了 SQL」，
// 又不依赖任何真实数据库。
// ---------------------------------------------------------------------------

// fakeRows 是一组假行。
type fakeRows struct {
	columns []string
	data    [][]driver.Value
	pos     int
}

func (r *fakeRows) Columns() []string { return r.columns }
func (r *fakeRows) Close() error      { return nil }
func (r *fakeRows) Next(dest []driver.Value) error {
	if r.pos >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.pos])
	r.pos++
	return nil
}

// fakeQuery 是被记录下来的一条查询。
type fakeQuery struct {
	sql  string
	args []driver.Value
}

// fakeSQL 是假数据库驱动。
type fakeSQL struct {
	mu      sync.Mutex
	queries []fakeQuery
	// rows 按 SQL 文本返回假行；nil 表示「认识这条 SQL，但结果为空」。
	rows func(query string, args []driver.NamedValue) (*fakeRows, error)
	// countTotal 是 count(*) 的返回值。
	countTotal int64
	// lastInsertID 是 INSERT 返回的自增 id。
	lastInsertID int64
}

func (d *fakeSQL) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *fakeSQL) Driver() driver.Driver                        { return d }
func (d *fakeSQL) Open(string) (driver.Conn, error)             { return d, nil }
func (d *fakeSQL) Close() error                                 { return nil }
func (d *fakeSQL) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("fakeSQL: 不允许 Prepare")
}
func (d *fakeSQL) Begin() (driver.Tx, error) {
	return nil, errors.New("fakeSQL: 不允许事务")
}

func (d *fakeSQL) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	d.mu.Lock()
	values := make([]driver.Value, 0, len(args))
	for _, a := range args {
		values = append(values, a.Value)
	}
	d.queries = append(d.queries, fakeQuery{sql: query, args: values})
	d.mu.Unlock()

	if d.rows == nil {
		return &fakeRows{}, nil
	}
	return d.rows(query, args)
}

// fakeResult 是一次写操作的结果。
type fakeResult struct {
	lastInsertID int64
	rowsAffected int64
}

func (r fakeResult) LastInsertId() (int64, error) { return r.lastInsertID, nil }
func (r fakeResult) RowsAffected() (int64, error) { return r.rowsAffected, nil }

func (d *fakeSQL) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	d.mu.Lock()
	values := make([]driver.Value, 0, len(args))
	for _, a := range args {
		values = append(values, a.Value)
	}
	d.queries = append(d.queries, fakeQuery{sql: query, args: values})
	id := d.lastInsertID
	d.mu.Unlock()

	return fakeResult{lastInsertID: id, rowsAffected: 1}, nil
}

// sqlLog 返回记录下来的所有查询。
func (d *fakeSQL) sqlLog() []fakeQuery {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]fakeQuery, len(d.queries))
	copy(out, d.queries)
	return out
}

// findQuery 返回第一条 SQL 里含有 needle 的查询（大小写不敏感）。
func (d *fakeSQL) findQuery(needle string) (fakeQuery, bool) {
	for _, q := range d.sqlLog() {
		if strings.Contains(strings.ToLower(q.sql), strings.ToLower(needle)) {
			return q, true
		}
	}
	return fakeQuery{}, false
}

// ---------------------------------------------------------------------------
// 站点与请求脚手架
// ---------------------------------------------------------------------------

// newTestSite 造一个带假数据库的测试站点。
func newTestSite(t *testing.T, d *fakeSQL) *provider.Website {
	t.Helper()
	conn := sql.OpenDB(d)
	t.Cleanup(func() { _ = conn.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: conn, SkipInitializeWithVersion: true}), &gorm.Config{
		DisableAutomaticPing: true,
		// 假驱动不支持事务（评价写入会走 gorm 的默认事务包装）。
		SkipDefaultTransaction: true,
		Logger:                 logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开假数据库失败：%v", err)
	}

	return &provider.Website{
		Id:         1,
		Initialed:  true,
		Name:       "test-site",
		DB:         db,
		Cache:      library.InitMemoryCache(),
		System:     &config.SystemConfig{ShopMode: 1, Language: "zh-CN"},
		Content:    &config.ContentConfig{},
		Safe:       &config.SafeConfig{APIOpen: 1},
		Currency:   &config.CurrencyConfig{},
		PluginUser: &config.PluginUserConfig{},
		// PluginStorage / PluginPlace / MultiLanguage 不能是 nil：
		// GetThumb、GetCacheCategories、GetMainSite 会直接取它们的字段。
		PluginStorage:  &config.PluginStorageConfig{},
		PluginPlace:    &config.PluginPlaceConfig{},
		MultiLanguage:  &config.PluginMultiLangConfig{},
		PluginOrder:    &config.PluginOrderConfig{},
		PluginRetailer: &config.PluginRetailerConfig{},
		PluginRewrite:  &config.PluginRewriteConfig{},
	}
}

// registerTestSite 把测试站点放进 provider 的进程注册表。
//
// CheckApiOpen 这类中间件走 provider.CurrentSite(ctx) 找站点，
// 注册表为空时它拿到的是「兜底站点」（Safe 为 nil），闸门行为无法测试。
func registerTestSite(t *testing.T) *provider.Website {
	t.Helper()
	d := &fakeSQL{lastInsertID: 1}
	d.rows = func(query string, _ []driver.NamedValue) (*fakeRows, error) {
		return &fakeRows{}, nil
	}
	site := newTestSite(t, d)
	restore := provider.RegisterWebsiteForTest(site)
	t.Cleanup(restore)
	return site
}

// irisAppForTest 造一个带真实语言包的 iris 应用。
//
// 装载真实的 locales（而不是塞两个假 key）：P0-3 的断言要求拒绝提示是
// 站点实际会给用户看的那句「API接口功能未开放」。
func irisAppForTest(t *testing.T) *iris.Application {
	t.Helper()
	app := iris.New()
	tr := i18n.New()
	// 测试的工作目录是包目录，locales 在仓库根下两级。
	if err := tr.Load("../../locales/*/*.yml", "zh-CN"); err != nil {
		t.Fatalf("装载语言包失败：%v", err)
	}
	app.I18n = tr
	return app
}

// runGraphQL 在一次真实的 iris 请求里执行 GraphQL 查询。
//
// 走真实链路而不是直接调 resolver，有两个原因：
//  1. resolver 要用 iris.Context（登录态 userId、RemoteAddr）；
//  2. graphql-go 的实参物化规则（列表实参 → []interface{}）只有真实链路才生效，
//     这正是 P1-4/P1-5 的失效根因。
func runGraphQL(t *testing.T, site *provider.Website, query string, userId uint) *graphql.Result {
	t.Helper()

	app := irisAppForTest(t)

	var result *graphql.Result
	app.Post("/graphql", func(ctx iris.Context) {
		if userId > 0 {
			ctx.Values().Set("userId", userId)
		}
		result = graphql.Do(graphql.Params{
			Schema:        Schema,
			RequestString: query,
			RootObject: map[string]interface{}{
				"site": site,
				"ctx":  ctx,
			},
		})
	})
	if err := app.Build(); err != nil {
		t.Fatalf("构建 iris 应用失败：%v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader("{}"))
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if result == nil {
		t.Fatalf("GraphQL 没有执行，响应：%s", rec.Body.String())
	}
	return result
}

// runGraphQLWithVars 是 runGraphQL 的带变量版本。
//
// 变量路径的实参物化规则与字面量不同（coerceValue 而不是 valueFromAST），
// 而且 GraphQL 对象字面量不允许带引号的字段名 —— 带点的 key（filter.v.availability）
// 只能走变量，所以这类用例必须单独有入口。
func runGraphQLWithVars(t *testing.T, site *provider.Website, query string, vars map[string]interface{}, userId uint) *graphql.Result {
	t.Helper()

	app := irisAppForTest(t)

	var result *graphql.Result
	app.Post("/graphql", func(ctx iris.Context) {
		if userId > 0 {
			ctx.Values().Set("userId", userId)
		}
		result = graphql.Do(graphql.Params{
			Schema:         Schema,
			RequestString:  query,
			VariableValues: vars,
			RootObject: map[string]interface{}{
				"site": site,
				"ctx":  ctx,
			},
		})
	})
	if err := app.Build(); err != nil {
		t.Fatalf("构建 iris 应用失败：%v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/graphql", strings.NewReader("{}"))
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)

	if result == nil {
		t.Fatalf("GraphQL 没有执行，响应：%s", rec.Body.String())
	}
	return result
}

// dataMap 取结果里的一个字段。
func dataMap(t *testing.T, result *graphql.Result, key string) map[string]interface{} {
	t.Helper()
	if len(result.Errors) > 0 {
		t.Fatalf("查询出错：%v", result.Errors)
	}
	root, ok := result.Data.(map[string]interface{})
	if !ok {
		t.Fatalf("结果不是对象：%#v", result.Data)
	}
	raw, ok := root[key]
	if !ok {
		t.Fatalf("结果里没有 %s 字段：%#v", key, root)
	}
	m, ok := raw.(map[string]interface{})
	if !ok {
		t.Fatalf("%s 不是对象：%#v", key, raw)
	}
	return m
}

// itemList 取列表结果里的 items 数组。
func itemList(t *testing.T, result *graphql.Result, key string) []interface{} {
	t.Helper()
	m := dataMap(t, result, key)
	raw, ok := m["items"]
	if !ok {
		t.Fatalf("%s 里没有 items 字段：%#v", key, m)
	}
	list, ok := raw.([]interface{})
	if !ok {
		t.Fatalf("items 不是数组：%#v", raw)
	}
	return list
}

// sprintJSON 把任意结果序列化成 JSON 文本，便于做「整段响应里有没有这个值」的断言。
func sprintJSON(v interface{}) string {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(data)
}
