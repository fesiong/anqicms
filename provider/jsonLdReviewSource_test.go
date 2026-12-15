package provider

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

// reviewSourceSQL 用假 driver 模拟 order_reviews / comments 两类查询。
// 用于验证 JSON-LD 的评分与评价数组是否按「订单评价优先、评论兜底」取数。
type reviewSourceSQL struct {
	queries         []string
	args            [][]driver.NamedValue
	orderAggRows    [][]driver.Value // GetArchiveRatings 订单聚合行（archive_id, cnt, avg）
	commentAggRows  [][]driver.Value // GetArchiveRatings 评论聚合行（archive_id, cnt, avg）
	orderFindRows   [][]driver.Value // buildJsonLdReviews 订单评价行
	commentFindRows [][]driver.Value // buildJsonLdReviews 评论行
	orderFindCols   []string
	commentFindCols []string
}

func (d *reviewSourceSQL) Connect(context.Context) (driver.Conn, error) { return d, nil }
func (d *reviewSourceSQL) Driver() driver.Driver                        { return d }
func (d *reviewSourceSQL) Open(string) (driver.Conn, error)             { return d, nil }
func (d *reviewSourceSQL) Close() error                                 { return nil }
func (d *reviewSourceSQL) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected prepare")
}
func (d *reviewSourceSQL) Begin() (driver.Tx, error) {
	return nil, errors.New("unexpected transaction")
}

func (d *reviewSourceSQL) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	d.queries = append(d.queries, query)
	d.args = append(d.args, args)
	isAgg := strings.Contains(query, "COUNT(*)")
	switch {
	case strings.Contains(query, "FROM `order_reviews`"):
		if isAgg {
			return &reviewSourceRows{
				columns: []string{"archive_id", "cnt", "avg"},
				data:    d.orderAggRows,
			}, nil
		}
		return &reviewSourceRows{columns: d.orderFindCols, data: d.orderFindRows}, nil
	case strings.Contains(query, "FROM `comments`"):
		if isAgg {
			return &reviewSourceRows{
				columns: []string{"archive_id", "cnt", "avg"},
				data:    d.commentAggRows,
			}, nil
		}
		return &reviewSourceRows{columns: d.commentFindCols, data: d.commentFindRows}, nil
	}
	return nil, errors.New("unexpected query: " + query)
}

type reviewSourceRows struct {
	columns []string
	data    [][]driver.Value
}

func (r *reviewSourceRows) Columns() []string { return r.columns }
func (r *reviewSourceRows) Close() error      { return nil }
func (r *reviewSourceRows) Next(dest []driver.Value) error {
	if len(r.data) == 0 {
		return io.EOF
	}
	copy(dest, r.data[0])
	r.data = r.data[1:]
	return nil
}

func newReviewSourceSite(t *testing.T, d *reviewSourceSQL) *Website {
	t.Helper()
	conn := sql.OpenDB(d)
	t.Cleanup(func() { _ = conn.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: conn, SkipInitializeWithVersion: true}), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	return &Website{DB: db}
}

// 评分聚合：有订单评价的文档只用订单评价，评论查询不能拿到这些 ID（不混合）。
func TestGetArchiveRatingsPrefersOrderReviews(t *testing.T) {
	d := &reviewSourceSQL{
		orderAggRows: [][]driver.Value{
			{int64(1), int64(2), float64(4.5)},
			{int64(3), int64(1), float64(5.0)},
		},
		// 只有 archive 2 没有订单评价，评论兜底查询应只返回它的聚合行。
		commentAggRows: [][]driver.Value{
			{int64(2), int64(3), float64(3.0)},
		},
	}
	w := newReviewSourceSite(t, d)
	got := w.GetArchiveRatings([]int64{1, 2, 3})

	if got[1] == nil || got[1].Count != 2 || got[1].Average != 4.5 {
		t.Fatalf("archive 1 应使用订单评价 (count=2, avg=4.5)，实际 %+v", got[1])
	}
	if got[2] == nil || got[2].Count != 3 || got[2].Average != 3.0 {
		t.Fatalf("archive 2 无订单评价，应回退评论 (count=3, avg=3.0)，实际 %+v", got[2])
	}
	if got[3] == nil || got[3].Count != 1 || got[3].Average != 5.0 {
		t.Fatalf("archive 3 应使用订单评价 (count=1, avg=5.0)，实际 %+v", got[3])
	}
	if len(d.queries) != 2 {
		t.Fatalf("应查询两次（订单聚合 + 评论兜底），实际 %d 次: %v", len(d.queries), d.queries)
	}
	if !strings.Contains(d.queries[0], "`order_reviews`") || !strings.Contains(d.queries[0], "status") || !strings.Contains(d.queries[0], "score > 0") {
		t.Fatalf("订单评价查询缺少必要过滤: %s", d.queries[0])
	}
	if !strings.Contains(d.queries[1], "`comments`") || !strings.Contains(d.queries[1], "rating > 0") {
		t.Fatalf("评论兜底查询缺少必要过滤: %s", d.queries[1])
	}
	// 兜底查询只应带 archive 2 的 ID：IN 的第一个参数是归档 ID，第二个是 status。
	if len(d.args[1]) == 0 || d.args[1][0].Value != int64(2) {
		ids := make([]interface{}, 0, len(d.args[1]))
		for _, a := range d.args[1] {
			ids = append(ids, a.Value)
		}
		t.Fatalf("评论兜底查询只能带无订单评价的 ID(2)，实际参数 %v", ids)
	}
}

// 全都有订单评价时不应再查评论表。
func TestGetArchiveRatingsSkipsCommentQueryWhenAllHaveOrderReviews(t *testing.T) {
	d := &reviewSourceSQL{
		orderAggRows: [][]driver.Value{
			{int64(1), int64(1), float64(4.0)},
			{int64(2), int64(1), float64(5.0)},
		},
		commentAggRows: [][]driver.Value{
			{int64(1), int64(9), float64(1.0)},
		},
	}
	w := newReviewSourceSite(t, d)
	got := w.GetArchiveRatings([]int64{1, 2})

	if got[1].Count != 1 || got[1].Average != 4.0 || got[2].Count != 1 || got[2].Average != 5.0 {
		t.Fatalf("应完全使用订单评价，实际 %+v %+v", got[1], got[2])
	}
	if len(d.queries) != 1 {
		t.Fatalf("全部有订单评价时不应查询评论，实际查询: %v", d.queries)
	}
}

// 没有订单评价（普通网站/新商品）时回退到评论聚合。
func TestGetArchiveRatingsFallsBackToComments(t *testing.T) {
	d := &reviewSourceSQL{
		orderAggRows: nil,
		commentAggRows: [][]driver.Value{
			{int64(1), int64(4), float64(4.25)},
			{int64(2), int64(1), float64(5.0)},
		},
	}
	w := newReviewSourceSite(t, d)
	got := w.GetArchiveRatings([]int64{1, 2})

	if got[1] == nil || got[1].Count != 4 || got[1].Average != 4.25 {
		t.Fatalf("无订单评价时应用评论聚合，实际 %+v", got[1])
	}
	if got[2] == nil || got[2].Count != 1 || got[2].Average != 5.0 {
		t.Fatalf("无订单评价时应用评论聚合，实际 %+v", got[2])
	}
	if len(d.queries) != 2 {
		t.Fatalf("应先查订单评价再查评论，实际 %d 次: %v", len(d.queries), d.queries)
	}
}

// 详情页 review 数组：有订单评价时只输出订单评价，不查评论。
func TestBuildJsonLdReviewsPrefersOrderReviews(t *testing.T) {
	d := &reviewSourceSQL{
		orderFindCols: []string{"id", "created_time", "archive_id", "score", "content", "user_name", "status"},
		orderFindRows: [][]driver.Value{
			{int64(11), int64(1700000000), int64(1), int64(5), "订单评价内容", "张三", int64(1)},
		},
		commentFindCols: []string{"id", "created_time", "archive_id", "user_id", "user_name", "rating", "content", "parent_id", "status"},
		commentFindRows: [][]driver.Value{
			{int64(21), int64(1700000100), int64(1), int64(0), "李四", int64(1), "评论内容", int64(0), int64(1)},
		},
	}
	w := newReviewSourceSite(t, d)
	reviews := w.buildJsonLdReviews(1)

	if len(reviews) != 1 {
		t.Fatalf("应输出 1 条订单评价，实际 %d 条: %v", len(reviews), reviews)
	}
	if got := reviews[0].(map[string]interface{})["reviewBody"]; got != "订单评价内容" {
		t.Fatalf("reviewBody = %v, want 订单评价内容（应来自 order_reviews）", got)
	}
	// 订单评价优先时不应再查评论表，且必须过滤 status=1（待审/删除的不进 JSON-LD）
	if len(d.queries) != 1 || !strings.Contains(d.queries[0], "`order_reviews`") || !strings.Contains(d.queries[0], "status") {
		t.Fatalf("有订单评价时应只查询 order_reviews 且带 status 过滤，实际: %v", d.queries)
	}
	rating, ok := reviews[0].(map[string]interface{})["reviewRating"].(map[string]interface{})
	if !ok {
		t.Fatalf("缺少 reviewRating，实际 %v", reviews[0])
	}
	if rating["ratingValue"] != 5 {
		t.Fatalf("ratingValue = %v, want 5", rating["ratingValue"])
	}
	author, ok := reviews[0].(map[string]interface{})["author"].(map[string]interface{})
	if !ok || author["name"] != "张三" {
		t.Fatalf("author = %v, want 张三", reviews[0].(map[string]interface{})["author"])
	}
}

// 详情页 review 数组：无订单评价时回退评论。
func TestBuildJsonLdReviewsFallsBackToComments(t *testing.T) {
	d := &reviewSourceSQL{
		orderFindCols:   []string{"id", "created_time", "archive_id", "score", "content", "user_name", "status"},
		orderFindRows:   nil,
		commentFindCols: []string{"id", "created_time", "archive_id", "user_id", "user_name", "rating", "content", "parent_id", "status"},
		commentFindRows: [][]driver.Value{
			{int64(21), int64(1700000100), int64(1), int64(0), "李四", int64(4), "评论内容", int64(0), int64(1)},
		},
	}
	w := newReviewSourceSite(t, d)
	reviews := w.buildJsonLdReviews(1)

	if len(reviews) != 1 {
		t.Fatalf("应输出 1 条评论，实际 %d 条: %v", len(reviews), reviews)
	}
	m := reviews[0].(map[string]interface{})
	if m["reviewBody"] != "评论内容" {
		t.Fatalf("reviewBody = %v, want 评论内容（应来自 comments）", m["reviewBody"])
	}
	r, ok := m["reviewRating"].(map[string]interface{})
	if !ok || r["ratingValue"] != 4 {
		t.Fatalf("ratingValue = %v, want 4", m["reviewRating"])
	}
	// 评论兜底查询要过滤 status=1（未审核的不应进 JSON-LD）
	found := false
	for _, q := range d.queries {
		if strings.Contains(q, "`comments`") && strings.Contains(q, "status") {
			found = true
		}
	}
	if !found {
		t.Fatalf("评论兜底查询缺少 status 过滤: %v", d.queries)
	}
}
