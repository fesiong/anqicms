package graphql

import (
	"database/sql/driver"
	"strings"
	"testing"

	"github.com/graphql-go/graphql"
)

// ---------------------------------------------------------------------------
// B（P2）：total 语义明确 + archives 不带 limit 时返回空列表
//
// 目标口径（与 schema 的 ArchiveList.total / TagList.total 描述一致）：
//   - 客户端没显式传 type（或传 type:"page"）时一律走分页模式（provider 只在分页
//     模式做 COUNT），total = 匹配该筛选条件的记录总数（真实 COUNT）；
//   - 客户端显式传其它 type（如 "list" / "related"）时尊重原不分页语义、不做 COUNT，
//     total = 本次返回的条数（冷热一致）。
// ---------------------------------------------------------------------------

// totalOf 取列表结果里的 total。
func totalOf(t *testing.T, result *graphql.Result, key string) int {
	t.Helper()
	m := dataMap(t, result, key)
	total, ok := m["total"].(int)
	if !ok {
		t.Fatalf("%s 的 total 不是整数：%#v", key, m["total"])
	}
	return total
}

// enforceLimitZero 让假驱动真正模拟 LIMIT 0。
//
// 共享的假驱动（archives_filter_test.go 的 applyLimitOffset）把 limit<=0
// 当成「不限行」，于是 limit=0 的查询在假库里看起来照样有数据 ——
// 真实的 SQL 是 `LIMIT 0`，一条都返回不了。这个包装把语义补齐，
// 「archives 不带实参返回空列表」那条用例才是真的在守闸门。
func enforceLimitZero(d *fakeSQL) {
	inner := d.rows
	d.rows = func(query string, args []driver.NamedValue) (*fakeRows, error) {
		lowered := strings.ToLower(query)
		if idx := argIndexOf(lowered, "limit ?"); idx >= 0 && idx < len(args) {
			if toInt64(args[idx].Value) == 0 {
				return &fakeRows{}, nil
			}
		}
		return inner(query, args)
	}
}

// archivesLimitParam 取 archives 列表查询里 LIMIT 绑定的参数值。
func archivesLimitParam(t *testing.T, d *fakeSQL) int64 {
	t.Helper()
	q, ok := d.findQuery("select archives.id from `archives`")
	if !ok {
		t.Fatalf("没有执行 archives 列表查询，实际 SQL：%v", d.sqlLog())
	}
	idx := argIndexOf(strings.ToLower(q.sql), "limit ?")
	if idx < 0 || idx >= len(q.args) {
		t.Fatalf("archives 列表 SQL 里没有 LIMIT 参数，实际 %s", q.sql)
	}
	return toInt64(q.args[idx])
}

// TestArchivesWithoutArgumentsReturnsItems archives 不带实参必须返回非空列表。
//
// 反向对照：把 resolveArchives 里的「limit 缺省取 Content.MaxLimit」删掉 →
// limit=0 → SQL 变成 LIMIT 0 → 一条都返回不了，本用例立刻变红
// （列表为空，且 LIMIT 参数是 0）。
func TestArchivesWithoutArgumentsReturnsItems(t *testing.T) {
	site, d := newListSite(t)
	enforceLimitZero(d)

	result := runGraphQL(t, site, `{archives{total items{id}}}`, 0)
	ids := itemIDs(t, result, "archives")
	if len(ids) == 0 {
		t.Fatal("archives 不带实参必须返回非空列表（修复前返回空列表）")
	}
	if total := totalOf(t, result, "archives"); total != len(archivesFixture) {
		t.Fatalf("total 应是匹配记录总数 %d，实际 %d", len(archivesFixture), total)
	}
	// LIMIT 参数必须是正数：limit=0 会被 gorm 渲染成 LIMIT 0，一条都返回不了
	if limit := archivesLimitParam(t, d); limit < 1 {
		t.Fatalf("archives 列表的 LIMIT 参数必须是正数，实际 %d", limit)
	}
}

// TestArchivesTotalIsRealCount total 必须是真实总数，且与分页无关。
func TestArchivesTotalIsRealCount(t *testing.T) {
	site, _ := newListSite(t)

	result := runGraphQL(t, site, `{archives(limit:2){total items{id}}}`, 0)
	total := totalOf(t, result, "archives")
	if total != len(archivesFixture) {
		t.Fatalf("total 应是匹配记录总数 %d，实际 %d", len(archivesFixture), total)
	}
}

// TestArchivesPagesShareSameTotal 两页的 total 必须一致（都是真实总数）。
//
// 反向对照：把 resolveArchives 里的分页模式判定改坏（例如让第 1 页不分页）→
// 两页的 total 就不一样了，本用例立刻变红。
func TestArchivesPagesShareSameTotal(t *testing.T) {
	site, _ := newListSite(t)

	page1 := runGraphQL(t, site, `{archives(limit:2,page:1){total items{id}}}`, 0)
	page2 := runGraphQL(t, site, `{archives(limit:2,page:2){total items{id}}}`, 0)

	ids1 := itemIDs(t, page1, "archives")
	ids2 := itemIDs(t, page2, "archives")
	if len(ids1) != 2 || len(ids2) != 2 {
		t.Fatalf("每页应当各返回 2 条，实际 %v / %v", ids1, ids2)
	}
	if ids1[0] == ids2[0] && ids1[1] == ids2[1] {
		t.Fatalf("第 1 页与第 2 页内容相同，分页没生效：%v / %v", ids1, ids2)
	}
	total1 := totalOf(t, page1, "archives")
	total2 := totalOf(t, page2, "archives")
	if total1 != total2 {
		t.Fatalf("两页的 total 必须相同：第 1 页 %d，第 2 页 %d", total1, total2)
	}
	if total1 != len(archivesFixture) {
		t.Fatalf("total 应是匹配记录总数 %d，实际 %d", len(archivesFixture), total1)
	}
}

// TestArchivesLimitIsCappedToMaxLimit limit 必须被封顶到 Content.MaxLimit。
//
// 反向对照：把 resolveArchives 里「limit 超过 maxLimit 就封顶」那段删掉 →
// limit:99999 会一路传到 SQL，本用例立刻变红（返回条数超过 MaxLimit）。
func TestArchivesLimitIsCappedToMaxLimit(t *testing.T) {
	site, d := newListSite(t)
	site.Content.MaxLimit = 2

	result := runGraphQL(t, site, `{archives(limit:99999){total items{id}}}`, 0)
	ids := itemIDs(t, result, "archives")
	if len(ids) != 2 {
		t.Fatalf("limit 应当被封顶到 Content.MaxLimit=2，实际返回 %d 条：%v", len(ids), ids)
	}
	// 缺省的 limit 同样按 MaxLimit 兜底
	result = runGraphQL(t, site, `{archives{total items{id}}}`, 0)
	if ids = itemIDs(t, result, "archives"); len(ids) != 2 {
		t.Fatalf("缺省 limit 应当取 Content.MaxLimit=2，实际返回 %d 条：%v", len(ids), ids)
	}
	// SQL 里也要真的带上封顶后的 limit
	q, ok := d.findQuery("select archives.id from `archives`")
	if !ok {
		t.Fatalf("没有执行 archives 列表查询，实际 SQL：%v", d.sqlLog())
	}
	if !containsArg(q.args, int64(2)) {
		t.Fatalf("SQL 参数里应当是封顶后的 limit=2，实际参数：%v", q.args)
	}
}

// TestArchivesTotalIsColdHotConsistent 显式传 type 时 total = 本次返回条数，且冷热一致。
//
// 根因：provider 的不分页分支在冷缓存时 total 从没被赋值（=0），
// 热缓存时却是 len(archives) —— 同一个查询冷热两次返回的 total 不一样。
// 修复在 provider/apiService.go 的 ApiGetArchives（把 total 归一为不少于返回条数）。
// 注意 limit 取 2（小于 fixture 的 4 条）：若 fixture 条数 <= limit，返回条数与
// 匹配总数恰好相等，会把「total 其实是匹配总数」的实现错误掩盖掉。
//
// 反向对照：把 ApiGetArchives 里的归一语句
// 「if total < int64(len(tmpResult)) { total = int64(len(tmpResult)) }」删掉 →
// 冷缓存那次返回 0、热缓存那次返回 2 → 本用例立刻变红。
func TestArchivesTotalIsColdHotConsistent(t *testing.T) {
	site, _ := newListSite(t)

	// type:"list" 走 provider 的不分页分支（不分页、不 COUNT）
	const query = `{archives(type:"list",limit:2){total items{id}}}`
	cold := runGraphQL(t, site, query, 0)
	hot := runGraphQL(t, site, query, 0)

	coldTotal := totalOf(t, cold, "archives")
	hotTotal := totalOf(t, hot, "archives")
	if coldTotal != hotTotal {
		t.Fatalf("冷热两次的 total 必须一致：冷 %d，热 %d", coldTotal, hotTotal)
	}
	if ids := itemIDs(t, cold, "archives"); len(ids) != 2 {
		t.Fatalf("limit:2 应返回 2 条，实际 %d 条：%v", len(ids), ids)
	}
	if coldTotal != 2 {
		t.Fatalf("显式传非 page 的 type 时 total 应是本页返回条数 2，实际 %d", coldTotal)
	}
}

// TestTagsPaginatedTotalIsRealCount tags 在默认分页模式下 limit 截断时 total 仍是匹配总数。
func TestTagsPaginatedTotalIsRealCount(t *testing.T) {
	site, _ := newListSite(t)

	result := runGraphQL(t, site, `{tags(limit:2){total items{id}}}`, 0)
	if ids := itemIDs(t, result, "tags"); len(ids) != 2 {
		t.Fatalf("limit:2 应返回 2 条，实际 %d 条：%v", len(ids), ids)
	}
	if total := totalOf(t, result, "tags"); total != len(tagsFixture) {
		t.Fatalf("tags 的 total 应是匹配记录总数 %d，实际 %d", len(tagsFixture), total)
	}
}

// TestTagsExplicitTypeIsReturnedCount tags 显式传非 page 的 type 时走不分页分支，
// total 是本页返回条数，且冷热一致（与 schema 的 TagList.total 描述一致）。
//
// 反向对照：去掉 provider 的 total 归一 → 冷缓存返回 0，本用例立刻变红。
func TestTagsExplicitTypeIsReturnedCount(t *testing.T) {
	site, _ := newListSite(t)

	const query = `{tags(type:"list",limit:2){total items{id}}}`
	cold := runGraphQL(t, site, query, 0)
	hot := runGraphQL(t, site, query, 0)

	coldTotal := totalOf(t, cold, "tags")
	hotTotal := totalOf(t, hot, "tags")
	if coldTotal != hotTotal {
		t.Fatalf("冷热两次的 total 必须一致：冷 %d，热 %d", coldTotal, hotTotal)
	}
	if ids := itemIDs(t, cold, "tags"); len(ids) != 2 {
		t.Fatalf("limit:2 应返回 2 条，实际 %d 条：%v", len(ids), ids)
	}
	if coldTotal != 2 {
		t.Fatalf("显式传非 page 的 type 时 total 应是本页返回条数 2，实际 %d", coldTotal)
	}
}

// TestTagsTotalIsRealCount tags 的 total 同样是真实总数。
func TestTagsTotalIsRealCount(t *testing.T) {
	site, _ := newListSite(t)

	result := runGraphQL(t, site, `{tags{total items{id}}}`, 0)
	total := totalOf(t, result, "tags")
	if total != len(tagsFixture) {
		t.Fatalf("tags 的 total 应是匹配记录总数 %d，实际 %d", len(tagsFixture), total)
	}
	if ids := itemIDs(t, result, "tags"); len(ids) == 0 {
		t.Fatal("tags 不带实参必须返回非空列表")
	}
}

// TestTagsLimitIsCappedToMaxLimit tags 的 limit 同样封顶到 Content.MaxLimit。
func TestTagsLimitIsCappedToMaxLimit(t *testing.T) {
	site, _ := newListSite(t)
	site.Content.MaxLimit = 2

	result := runGraphQL(t, site, `{tags(limit:99999){total items{id}}}`, 0)
	if ids := itemIDs(t, result, "tags"); len(ids) != 2 {
		t.Fatalf("tags 的 limit 应当被封顶到 Content.MaxLimit=2，实际返回 %d 条：%v", len(ids), ids)
	}
}

// TestArchivesExplicitTypeStillRespected 显式传 type 时不能被强制改成 page。
//
// 上一轮 P1-6 的护栏：客户端显式传 type（例如 "related"）要尊重它。
func TestArchivesExplicitTypeStillRespected(t *testing.T) {
	site, d := newListSite(t)

	runGraphQL(t, site, `{archives(type:"related",page:2,limit:2){total items{id}}}`, 0)

	for _, q := range d.sqlLog() {
		if containsFold(q.sql, "select archives.id from `archives`") {
			if containsFold(q.sql, "offset") {
				t.Fatalf("显式传 type 时不应自行切分页，实际 SQL：%s", q.sql)
			}
			return
		}
	}
	t.Fatalf("没有执行 archives 列表查询，实际 SQL：%v", d.sqlLog())
}

// containsFold 大小写无关地判断子串。
func containsFold(s, sub string) bool {
	return len(s) >= len(sub) && indexFold(s, sub) >= 0
}

func indexFold(s, sub string) int {
	lower := func(b byte) byte {
		if b >= 'A' && b <= 'Z' {
			return b + 32
		}
		return b
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		match := true
		for j := 0; j < len(sub); j++ {
			if lower(s[i+j]) != lower(sub[j]) {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}
