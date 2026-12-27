package graphql

import (
	"database/sql/driver"
	"strings"
	"testing"

	"github.com/graphql-go/graphql"
	"kandaoni.com/anqicms/provider"
)

// ---------------------------------------------------------------------------
// P1 护栏：archives / tags 的实参必须真的生效
//
// 假驱动会按 SQL 里的条件真实地过滤行、并真的按 LIMIT/OFFSET 截断，
// 这样「不存在的分类 → 结果为空」「第 2 页和第 1 页不一样」才是端到端的断言，
// 而不是只看 SQL 文本。
// ---------------------------------------------------------------------------

// archivesFixture 是假的内容行。
// 列顺序：id / title / category_id / module_id / price / stock / created_time /
// user_id / parent_id / status / type
var archivesFixture = [][]driver.Value{
	{int64(1), "文章一", int64(2), int64(1), int64(100), int64(3), int64(1700000000), int64(0), int64(0), int64(1), "article"},
	{int64(2), "文章二", int64(2), int64(1), int64(200), int64(4), int64(1700000001), int64(0), int64(0), int64(1), "article"},
	{int64(3), "文章三", int64(3), int64(1), int64(300), int64(5), int64(1700000002), int64(0), int64(0), int64(1), "article"},
	{int64(4), "文章四", int64(3), int64(1), int64(400), int64(6), int64(1700000003), int64(0), int64(0), int64(1), "article"},
}

// tagsFixture 是假的标签行。
// 列顺序：id / title / category_id / first_letter / status / created_time / url_token
var tagsFixture = [][]driver.Value{
	{int64(1), "标签一", int64(2), "b", int64(1), int64(1700000000), "t1"},
	{int64(2), "标签二", int64(2), "c", int64(1), int64(1700000001), "t2"},
	{int64(3), "标签三", int64(3), "d", int64(1), int64(1700000002), "t3"},
	{int64(4), "标签四", int64(3), "e", int64(1), int64(1700000003), "t4"},
}

// argIndexOf 返回 SQL 里 needle 处那个问号对应的参数下标。
// 参数是按问号出现顺序绑定的，所以「问号前面有几个问号」就是参数下标。
func argIndexOf(sql string, needle string) int {
	pos := strings.Index(sql, needle)
	if pos < 0 {
		return -1
	}
	return strings.Count(sql[:pos], "?")
}

// toInt64 把假驱动里的参数转成 int64。
func toInt64(v driver.Value) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case int32:
		return int64(n)
	case float64:
		return int64(n)
	}
	return 0
}

// argInts 取 IN(...) 里的那组参数。
// sql 必须是小写形式，needle 也要小写且以 "(" 结尾。
func argInts(sql string, args []driver.Value, needle string) []int64 {
	pos := strings.Index(sql, needle)
	if pos < 0 {
		return nil
	}
	// IN( 后面连续的 ? 数量
	rest := sql[pos+len(needle):]
	end := strings.Index(rest, ")")
	if end < 0 {
		end = len(rest)
	}
	n := strings.Count(rest[:end], "?")
	if n <= 0 {
		return nil
	}
	start := strings.Count(sql[:pos], "?")
	if start+n > len(args) {
		return nil
	}
	out := make([]int64, 0, n)
	for i := start; i < start+n; i++ {
		out = append(out, toInt64(args[i]))
	}
	return out
}

// filterByCategory 按 SQL 里的分类条件过滤行（category 列在下标 2）。
// sql 必须是小写形式。
func filterByCategory(sql string, args []driver.Value, rows [][]driver.Value) [][]driver.Value {
	// 排除分类：NOT IN(...)
	if ids := argInts(sql, args, "`category_id` not in"); len(ids) > 0 {
		out := make([][]driver.Value, 0, len(rows))
		for _, row := range rows {
			hit := false
			for _, id := range ids {
				if toInt64(row[2]) == id {
					hit = true
					break
				}
			}
			if !hit {
				out = append(out, row)
			}
		}
		return out
	}
	// 包含分类：IN(...)
	if ids := argInts(sql, args, "`category_id` in"); len(ids) > 0 {
		out := make([][]driver.Value, 0, len(rows))
		for _, row := range rows {
			for _, id := range ids {
				if toInt64(row[2]) == id {
					out = append(out, row)
					break
				}
			}
		}
		return out
	}
	// 单个分类：= ?
	if idx := argIndexOf(sql, "`category_id` = ?"); idx >= 0 && idx < len(args) {
		want := toInt64(args[idx])
		out := make([][]driver.Value, 0, len(rows))
		for _, row := range rows {
			if toInt64(row[2]) == want {
				out = append(out, row)
			}
		}
		return out
	}
	return rows
}

// filterByPrice 按 SQL 里的价格区间过滤行（price 列在下标 4）。
func filterByPrice(sql string, args []driver.Value, rows [][]driver.Value) [][]driver.Value {
	lowIdx := argIndexOf(sql, "archives.price >= ?")
	if lowIdx < 0 {
		lowIdx = argIndexOf(sql, "`archives`.`price` >= ?")
	}
	if lowIdx < 0 || lowIdx >= len(args) {
		return rows
	}
	low := toInt64(args[lowIdx])
	high := int64(-1)
	if highIdx := argIndexOf(sql, "archives.price <= ?"); highIdx >= 0 && highIdx < len(args) {
		high = toInt64(args[highIdx])
	} else if highIdx := argIndexOf(sql, "`archives`.`price` <= ?"); highIdx >= 0 && highIdx < len(args) {
		high = toInt64(args[highIdx])
	}
	out := make([][]driver.Value, 0, len(rows))
	for _, row := range rows {
		price := toInt64(row[4])
		if price < low {
			continue
		}
		if high >= 0 && price > high {
			continue
		}
		out = append(out, row)
	}
	return out
}

// applyLimitOffset 按 SQL 里的 LIMIT/OFFSET 截断行。
func applyLimitOffset(sql string, args []driver.Value, rows [][]driver.Value) [][]driver.Value {
	limitIdx := argIndexOf(sql, "limit ?")
	offsetIdx := argIndexOf(sql, "offset ?")
	if limitIdx < 0 || limitIdx >= len(args) {
		return rows
	}
	limit := int(toInt64(args[limitIdx]))
	offset := 0
	if offsetIdx >= 0 && offsetIdx < len(args) {
		offset = int(toInt64(args[offsetIdx]))
	}
	if offset >= len(rows) {
		return nil
	}
	end := len(rows)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}
	return rows[offset:end]
}

// newListSite 造一个带假内容/假标签的站点。
func newListSite(t *testing.T) (*provider.Website, *fakeSQL) {
	t.Helper()
	d := &fakeSQL{lastInsertID: 1}
	d.rows = func(query string, args []driver.NamedValue) (*fakeRows, error) {
		q := strings.ToLower(query)
		values := make([]driver.Value, 0, len(args))
		for _, a := range args {
			values = append(values, a.Value)
		}
		switch {
		case strings.HasPrefix(strings.TrimSpace(q), "explain"):
			return &fakeRows{columns: []string{"rows"}, data: [][]driver.Value{{"0"}}}, nil
		case strings.Contains(q, "count(*)"):
			return &fakeRows{columns: []string{"count(*)"}, data: [][]driver.Value{{int64(4)}}}, nil
		case strings.Contains(q, "select archives.id from `archives`"):
			// 列表查询的第一步：只取 id。条件与分页都在这一步生效。
			rows := filterByCategory(q, values, archivesFixture)
			rows = filterByPrice(q, values, rows)
			rows = applyLimitOffset(q, values, rows)
			out := make([][]driver.Value, 0, len(rows))
			for _, row := range rows {
				out = append(out, []driver.Value{row[0]})
			}
			return &fakeRows{columns: []string{"id"}, data: out}, nil
		case strings.Contains(q, "from `archives`"):
			// 第二步：按 id 取完整行
			ids := argInts(q, values, "id in")
			out := make([][]driver.Value, 0, len(ids))
			for _, row := range archivesFixture {
				for _, id := range ids {
					if toInt64(row[0]) == id {
						out = append(out, row)
					}
				}
			}
			return &fakeRows{columns: archiveColumns(), data: out}, nil
		case strings.Contains(q, "from `tags`"):
			rows := filterByCategory(q, values, tagsFixture)
			rows = applyLimitOffset(q, values, rows)
			return &fakeRows{columns: tagColumns(), data: rows}, nil
		default:
			return &fakeRows{}, nil
		}
	}
	site := newTestSite(t, d)
	site.Content.MultiCategory = 0
	return site, d
}

func archiveColumns() []string {
	return []string{"id", "title", "category_id", "module_id", "price", "stock", "created_time", "user_id", "parent_id", "status", "type"}
}

func tagColumns() []string {
	return []string{"id", "title", "category_id", "first_letter", "status", "created_time", "url_token"}
}

// itemIDs 取列表结果的 id 集合。
func itemIDs(t *testing.T, result *graphql.Result, key string) []int {
	t.Helper()
	ids := make([]int, 0)
	for _, raw := range itemList(t, result, key) {
		m, ok := raw.(map[string]interface{})
		if !ok {
			t.Fatalf("列表项不是对象：%#v", raw)
		}
		id, ok := m["id"].(int)
		if !ok {
			t.Fatalf("列表项没有 id：%#v", m)
		}
		ids = append(ids, id)
	}
	return ids
}

// ---------------------------------------------------------------------------
// P1-4：列表实参 []int 断言恒假 → category_ids / exclude_category_ids 静默失效
// ---------------------------------------------------------------------------

// TestArchivesCategoryIdsFilter 真的按分类过滤。
//
// 反向对照：把 resolver 改回 `p.Args["category_ids"].([]int)`（恒假断言），
// 分类条件就进不了 SQL，不存在的分类也会「有结果」——本用例立刻变红。
func TestArchivesCategoryIdsFilter(t *testing.T) {
	site, d := newListSite(t)

	// 分类 2 存在
	result := runGraphQL(t, site, `{archives(category_ids:[2],limit:10){total items{id}}}`, 0)
	ids := itemIDs(t, result, "archives")
	if len(ids) != 2 {
		t.Fatalf("分类 2 应当命中 2 条，实际 %v", ids)
	}

	// 分类 999 不存在 → 结果必须为空
	site2, _ := newListSite(t)
	result = runGraphQL(t, site2, `{archives(category_ids:[999],limit:10){total items{id}}}`, 0)
	ids = itemIDs(t, result, "archives")
	if len(ids) != 0 {
		t.Fatalf("不存在的分类应当返回空列表，实际 %v", ids)
	}

	// 条件必须真的进了 SQL
	q, ok := d.findQuery("select archives.id from `archives`")
	if !ok {
		t.Fatalf("没有执行 archives 列表查询，实际 SQL：%v", d.sqlLog())
	}
	if !strings.Contains(q.sql, "`category_id`") {
		t.Fatalf("archives 列表 SQL 里应当有分类条件，实际 %s", q.sql)
	}
}

// TestArchivesExcludeCategoryIdsFilter exclude_category_ids 也要生效。
func TestArchivesExcludeCategoryIdsFilter(t *testing.T) {
	site, d := newListSite(t)

	result := runGraphQL(t, site, `{archives(exclude_category_ids:[2],limit:10){total items{id}}}`, 0)
	ids := itemIDs(t, result, "archives")
	if len(ids) != 2 {
		t.Fatalf("排除分类 2 后应当剩 2 条，实际 %v", ids)
	}
	for _, id := range ids {
		if id == 1 || id == 2 {
			t.Fatalf("结果里混进了被排除的分类：%v", ids)
		}
	}
	q, ok := d.findQuery("select archives.id from `archives`")
	if !ok {
		t.Fatalf("没有执行 archives 列表查询，实际 SQL：%v", d.sqlLog())
	}
	if !strings.Contains(strings.ToLower(q.sql), "not in") {
		t.Fatalf("archives 列表 SQL 里应当有排除分类条件，实际 %s", q.sql)
	}
}

// TestTagsCategoryIdsFilter tags 的 category_ids 也要生效。
func TestTagsCategoryIdsFilter(t *testing.T) {
	site, d := newListSite(t)

	result := runGraphQL(t, site, `{tags(category_ids:[2],limit:10){total items{id}}}`, 0)
	ids := itemIDs(t, result, "tags")
	if len(ids) != 2 {
		t.Fatalf("分类 2 应当命中 2 个标签，实际 %v", ids)
	}

	site2, _ := newListSite(t)
	result = runGraphQL(t, site2, `{tags(category_ids:[999],limit:10){total items{id}}}`, 0)
	if ids = itemIDs(t, result, "tags"); len(ids) != 0 {
		t.Fatalf("不存在的分类应当返回空标签列表，实际 %v", ids)
	}

	q, ok := d.findQuery("from `tags`")
	if !ok {
		t.Fatalf("没有执行 tags 列表查询，实际 SQL：%v", d.sqlLog())
	}
	if !strings.Contains(q.sql, "`category_id`") {
		t.Fatalf("tags 列表 SQL 里应当有分类条件，实际 %s", q.sql)
	}
}

// ---------------------------------------------------------------------------
// P1-5：tag_ids / product_type 声明了但 resolver 从不读
// ---------------------------------------------------------------------------

// TestArchivesTagIdsFilter tag_ids 真的生效。
func TestArchivesTagIdsFilter(t *testing.T) {
	site, d := newListSite(t)

	runGraphQL(t, site, `{archives(tag_ids:[7],limit:10){total items{id}}}`, 0)

	q, ok := d.findQuery("select archives.id from `archives`")
	if !ok {
		t.Fatalf("没有执行 archives 列表查询，实际 SQL：%v", d.sqlLog())
	}
	if !strings.Contains(q.sql, "tag_data") || !strings.Contains(q.sql, "tag_id") {
		t.Fatalf("archives 列表 SQL 里应当有标签条件，实际 %s", q.sql)
	}
	if !containsArg(q.args, int64(7)) {
		t.Fatalf("tag_ids 的值应当进到 SQL 参数里，实际参数：%v", q.args)
	}
}

// TestArchivesProductTypeFilter product_type 真的生效。
func TestArchivesProductTypeFilter(t *testing.T) {
	site, d := newListSite(t)

	runGraphQL(t, site, `{archives(product_type:3,limit:10){total items{id}}}`, 0)

	q, ok := d.findQuery("select archives.id from `archives`")
	if !ok {
		t.Fatalf("没有执行 archives 列表查询，实际 SQL：%v", d.sqlLog())
	}
	if !strings.Contains(q.sql, "archive_products") || !strings.Contains(q.sql, "product_type") {
		t.Fatalf("archives 列表 SQL 里应当有商品类型条件，实际 %s", q.sql)
	}
	if !containsArg(q.args, int64(3)) {
		t.Fatalf("product_type 的值应当进到 SQL 参数里，实际参数：%v", q.args)
	}
}

// containsArg 判断参数里有没有这个值。
func containsArg(args []driver.Value, want int64) bool {
	for _, a := range args {
		if toInt64(a) == want {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// P1-6：page 是哑弹（只有 type:"page" 才分页）
// ---------------------------------------------------------------------------

// TestArchivesPageActuallyPaginates 第 2 页的内容必须与第 1 页不同。
//
// 反向对照：把 resolver 里的「没显式传 type 就切 page 模式」那段删掉，
// provider 会把 req.Page 清零 → 两页返回同样的内容 → 本用例立刻变红。
func TestArchivesPageActuallyPaginates(t *testing.T) {
	site, _ := newListSite(t)

	page1 := runGraphQL(t, site, `{archives(page:1,limit:2){total items{id}}}`, 0)
	page2 := runGraphQL(t, site, `{archives(page:2,limit:2){total items{id}}}`, 0)

	ids1 := itemIDs(t, page1, "archives")
	ids2 := itemIDs(t, page2, "archives")
	if len(ids1) != 2 || len(ids2) != 2 {
		t.Fatalf("每页应当各返回 2 条，实际 %v / %v", ids1, ids2)
	}
	if ids1[0] == ids2[0] && ids1[1] == ids2[1] {
		t.Fatalf("第 1 页与第 2 页内容相同，分页没生效：%v / %v", ids1, ids2)
	}
}

// TestArchivesExplicitTypeRespected 客户端显式传 type 时要尊重它（不强制切分页）。
func TestArchivesExplicitTypeRespected(t *testing.T) {
	site, d := newListSite(t)

	runGraphQL(t, site, `{archives(type:"related",page:2,limit:2){total items{id}}}`, 0)

	for _, q := range d.sqlLog() {
		if strings.Contains(strings.ToLower(q.sql), "select archives.id from `archives`") {
			if strings.Contains(strings.ToLower(q.sql), "offset") {
				t.Fatalf("显式传 type 时不应自行切分页，实际 SQL：%s", q.sql)
			}
			return
		}
	}
	t.Fatalf("没有执行 archives 列表查询，实际 SQL：%v", d.sqlLog())
}

// ---------------------------------------------------------------------------
// P1-7：price / filter.* / 模块自定义字段筛选不可达
// ---------------------------------------------------------------------------

// TestArchivesPriceFilter price 筛选真的生效。
//
// 反向对照：把 filter 实参那段删掉（或不写进 ExtraFields），
// 价格条件就进不了 SQL → 本用例立刻变红。
func TestArchivesPriceFilter(t *testing.T) {
	site, d := newListSite(t)

	result := runGraphQL(t, site, `{archives(filter:{price:"100~200"},limit:10){total items{id}}}`, 0)
	ids := itemIDs(t, result, "archives")
	if len(ids) != 2 {
		t.Fatalf("价格区间 100~200 应当命中 2 条，实际 %v", ids)
	}
	for _, id := range ids {
		if id != 1 && id != 2 {
			t.Fatalf("结果里有超出价格区间的条目：%v", ids)
		}
	}

	q, ok := d.findQuery("select archives.id from `archives`")
	if !ok {
		t.Fatalf("没有执行 archives 列表查询，实际 SQL：%v", d.sqlLog())
	}
	if !strings.Contains(q.sql, "price") {
		t.Fatalf("archives 列表 SQL 里应当有价格条件，实际 %s", q.sql)
	}
}

// TestArchivesFilterArgumentIsDeclared filter 实参必须在 schema 里声明。
//
// GraphQL 校验阶段就会以 Unknown argument 拒绝没声明的实参，
// 所以这条断言直接锁住「filter 可达」。
func TestArchivesFilterArgumentIsDeclared(t *testing.T) {
	site, _ := newListSite(t)

	result := runGraphQL(t, site, `{archives(filter:{price:"1"},limit:1){total items{id}}}`, 0)
	if len(result.Errors) > 0 {
		t.Fatalf("filter 实参必须被接受，实际报错：%v", result.Errors)
	}
}

// TestArchivesFilterDottedKeysViaVariables 带点的筛选键必须能通过 variables 传。
//
// GraphQL 的对象字面量不允许带引号的字段名，所以 filter.v.availability /
// filter.option.<选项名> 这类 key 写不进字面量，只能走变量。
// schema 的 filter 实参描述里写了这条约束，这里锁住它真的能用。
//
// 反向对照：把 resolver 里 filter 实参的解析改成只认字面量（忽略 variables 传进来的
// map），本用例立刻变红。
func TestArchivesFilterDottedKeysViaVariables(t *testing.T) {
	site, d := newListSite(t)

	result := runGraphQLWithVars(t, site,
		`query($f: JSON){archives(filter:$f,limit:10){total items{id}}}`,
		map[string]interface{}{"f": map[string]interface{}{"filter.v.availability": "1"}}, 0)

	if len(result.Errors) > 0 {
		t.Fatalf("带点的筛选键应当被接受，实际报错：%v", result.Errors)
	}

	q, ok := d.findQuery("select archives.id from `archives`")
	if !ok {
		t.Fatalf("没有执行 archives 列表查询，实际 SQL：%v", d.sqlLog())
	}
	if !strings.Contains(strings.ToLower(q.sql), "stock") {
		t.Fatalf("availability 筛选应当进到 SQL（archives.stock），实际 %s", q.sql)
	}
}

// ---------------------------------------------------------------------------
// P1-8：tags 的实参名是 type，resolver 之前读的是 list_type
// ---------------------------------------------------------------------------

// TestTagsPageActuallyPaginates tags 的分页必须真的生效。
//
// 反向对照：把 resolveTags 里的 type 改回 list_type（或删掉切 page 模式那段），
// tags 就永远不分页 → 两页内容相同 → 本用例立刻变红。
func TestTagsPageActuallyPaginates(t *testing.T) {
	site, _ := newListSite(t)

	page1 := runGraphQL(t, site, `{tags(page:1,limit:1){total items{id}}}`, 0)
	page2 := runGraphQL(t, site, `{tags(page:2,limit:1){total items{id}}}`, 0)

	ids1 := itemIDs(t, page1, "tags")
	ids2 := itemIDs(t, page2, "tags")
	if len(ids1) != 1 || len(ids2) != 1 {
		t.Fatalf("每页应当各返回 1 条，实际 %v / %v", ids1, ids2)
	}
	if ids1[0] == ids2[0] {
		t.Fatalf("第 1 页与第 2 页内容相同，分页没生效：%v / %v", ids1, ids2)
	}
}

// TestTagsTypeArgumentIsUsed tags 的 type 实参必须被 resolver 读到。
func TestTagsTypeArgumentIsUsed(t *testing.T) {
	site, d := newListSite(t)

	runGraphQL(t, site, `{tags(type:"page",page:1,limit:1){total items{id}}}`, 0)

	// type:"page" 时 provider 会做真实 count
	found := false
	for _, q := range d.sqlLog() {
		if strings.Contains(q.sql, "count(*)") && strings.Contains(q.sql, "`tags`") {
			found = true
		}
	}
	if !found {
		t.Fatalf("type:\"page\" 时应当触发标签总数统计，实际 SQL：%v", d.sqlLog())
	}
}
