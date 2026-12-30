package provider

import (
	"database/sql/driver"
	"errors"
	"fmt"
	"strings"
	"testing"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/request"
)

// ── 会员投稿「只能改自己的文档」的护栏 ─────────────────────────────────
//
// 会员投稿接口 POST /api/archive/publish 接受请求体里的 id 来更新已有文档。
// 「可投稿栏目」只是在该栏目内发新稿的权限，不等于可以编辑同栏目下的他人文章或草稿。
// 下面的测试同时钉住正例（自己的草稿放行）与反例（他人草稿 / 管理员已发布文章 /
// 不存在的 id 一律拒绝），并证明拒绝发生在 SaveArchive 之前（没有任何写操作）。

func newOwnershipSite(t *testing.T, draftOwner, archiveOwner uint, categoryId uint) (*Website, *reviewSQLDriver) {
	t.Helper()
	d := &reviewSQLDriver{}
	d.onQuery = func(query string, _ []driver.NamedValue) (driver.Rows, error) {
		switch {
		case strings.Contains(query, "`archive_drafts`") && strings.Contains(query, "user_id"):
			if draftOwner == 0 {
				return reviewEmptyRows("user_id"), nil
			}
			return &reviewSQLRows{cols: []string{"user_id"}, rows: [][]driver.Value{{int64(draftOwner)}}}, nil
		case strings.Contains(query, "`archives`") && strings.Contains(query, "user_id"):
			if archiveOwner == 0 {
				return reviewEmptyRows("user_id"), nil
			}
			return &reviewSQLRows{cols: []string{"user_id"}, rows: [][]driver.Value{{int64(archiveOwner)}}}, nil
		case strings.Contains(query, "`archive_categories`"):
			return reviewEmptyRows("category_id"), nil
		case strings.Contains(query, "`archives`") && strings.Contains(query, "category_id"):
			if categoryId == 0 {
				return reviewEmptyRows("category_id"), nil
			}
			return &reviewSQLRows{cols: []string{"category_id"}, rows: [][]driver.Value{{int64(categoryId)}}}, nil
		}
		return nil, fmt.Errorf("unexpected query: %s", query)
	}
	return &Website{DB: newReviewSQLDB(t, d)}, d
}

func TestCheckMemberArchiveOwnership(t *testing.T) {
	cases := []struct {
		name         string
		draftOwner   uint // 0 = 草稿表无此行
		archiveOwner uint // 0 = 正式表无此行
		caller       uint
		wantRejected bool
	}{
		{
			name:         "会员只能更新自己名下的草稿",
			draftOwner:   7,
			caller:       7,
			wantRejected: false,
		},
		{
			name:         "会员不能更新他人的草稿",
			draftOwner:   8,
			caller:       7,
			wantRejected: true,
		},
		{
			name:         "会员不能更新管理员已发布的文章",
			archiveOwner: 1,
			caller:       7,
			wantRejected: true,
		},
		{
			name:         "自己已发布的文章允许更新",
			archiveOwner: 7,
			caller:       7,
			wantRejected: false,
		},
		{
			name:         "草稿属于自己但正式行属于他人也要拒绝",
			draftOwner:   7,
			archiveOwner: 1,
			caller:       7,
			wantRejected: true,
		},
		{
			name:         "不存在的 id 直接拒绝（SaveArchive 否则会按该 id 新建）",
			caller:       7,
			wantRejected: true,
		},
		{
			name:         "调用方 userId 为 0 一律拒绝",
			draftOwner:   0,
			archiveOwner: 0,
			caller:       0,
			wantRejected: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w, _ := newOwnershipSite(t, c.draftOwner, c.archiveOwner, 1)
			err := w.checkMemberArchiveOwnership(10, c.caller)
			if c.wantRejected {
				var ownership *PublishArchiveOwnershipError
				if !errors.As(err, &ownership) {
					t.Fatalf("期望归属拒绝，实际 err=%v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("期望放行，实际 err=%v", err)
			}
		})
	}

	// 反向对照：同一组用例里既有放行也有拒绝，证明校验器不是「恒拒绝」空转。
	w, _ := newOwnershipSite(t, 7, 0, 1)
	if err := w.checkMemberArchiveOwnership(10, 7); err != nil {
		t.Fatalf("反向对照失败：自己的草稿应当放行，实际 %v", err)
	}
}

// TestCheckMemberArchiveOwnershipFailClosed 查询失败不能退回放行。
func TestCheckMemberArchiveOwnershipFailClosed(t *testing.T) {
	d := &reviewSQLDriver{}
	d.onQuery = func(string, []driver.NamedValue) (driver.Rows, error) {
		return nil, errors.New("db down")
	}
	w := &Website{DB: newReviewSQLDB(t, d)}
	err := w.checkMemberArchiveOwnership(10, 7)
	var ownership *PublishArchiveOwnershipError
	if !errors.As(err, &ownership) {
		t.Fatalf("DB 查询失败时应 fail closed，实际 err=%v", err)
	}
}

// TestPublishArchiveAsUserRejectsNonOwner 端到端走会员投稿入口：
// 拿别人草稿的 id 更新，必须在任何写操作（SaveArchive）之前被拒。
func TestPublishArchiveAsUserRejectsNonOwner(t *testing.T) {
	w, d := newOwnershipSite(t, 8, 0, 1)
	req := &request.Archive{
		Id:         10,
		Title:      "hijacked",
		Content:    "<p>replaced</p>",
		CategoryId: 1,
		UserId:     library.Ptr(uint(7)),
	}
	_, err := w.PublishArchiveAsUser(req, nil)
	var ownership *PublishArchiveOwnershipError
	if !errors.As(err, &ownership) {
		t.Fatalf("更新他人草稿应返回归属错误，实际 err=%v", err)
	}
	if len(d.snapshotExecs()) != 0 {
		t.Fatalf("拒绝前不得产生任何写操作，实际 execs=%v", d.snapshotExecs())
	}
	if queries := d.snapshotQueries(); len(queries) != 1 {
		// 归属拒绝发生在读草稿之后，不应继续读栏目/授权表。
		t.Fatalf("归属拒绝后不应继续查询，实际 queries=%v", queries)
	}
}

// TestPublishArchiveAsUserOwnDraftPassesOwnership 自己草稿的更新请求应通过归属校验，
// 进入后续栏目授权流程（此处交给 nil 用户组，得到的是栏目权限错误而不是归属错误）。
func TestPublishArchiveAsUserOwnDraftPassesOwnership(t *testing.T) {
	w, _ := newOwnershipSite(t, 7, 0, 1)
	req := &request.Archive{
		Id:         10,
		Title:      "my update",
		Content:    "<p>ok</p>",
		CategoryId: 1,
		UserId:     library.Ptr(uint(7)),
	}
	_, err := w.PublishArchiveAsUser(req, nil)
	if err == nil {
		t.Fatal("用户组无授权时不应保存成功（fake DB 无法完成落库）")
	}
	var ownership *PublishArchiveOwnershipError
	if errors.As(err, &ownership) {
		t.Fatalf("自己的草稿不应被归属校验拒绝，实际 %v", err)
	}
	var forbidden *PublishCategoryForbiddenError
	if !errors.As(err, &forbidden) {
		t.Fatalf("通过归属校验后应进入栏目授权校验，实际 err=%v", err)
	}
}
