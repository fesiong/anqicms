package tags

import (
	"strings"
	"testing"

	"github.com/flosch/pongo2/v6"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/response"
)

// 回归：共享导航树里的 IsCurrent 是「按当前请求」的渲染期字段，
// 必须写在副本上；若写回共享缓存，并发请求会互相覆盖高亮状态。

func TestNavListDoesNotPolluteSharedCache(t *testing.T) {
	_ = pongo2.RegisterTag("navList", TagNavListParser)

	w := newCategoryLinkTestSite(t, config.RewriteStringMode1, newCategoryLinkTestCats())
	navs := []*model.Nav{
		{Id: 1, Title: "首页", TypeId: 1, NavType: model.NavTypeCategory, PageId: 5, Status: config.ContentStatusOK},
		{Id: 2, Title: "产品", TypeId: 1, NavType: model.NavTypeCategory, PageId: 6, Status: config.ContentStatusOK},
		{Id: 3, Title: "钻床", TypeId: 1, NavType: model.NavTypeCategory, PageId: 7, ParentId: 2, Status: config.ContentStatusOK},
	}
	if err := w.Cache.Set("navs-1-children", navs, 0); err != nil {
		t.Fatalf("写入导航缓存失败：%v", err)
	}

	tpl, err := pongo2.FromString(`{% navList list with typeId=1 %}{% for n in list %}{{ n.Title }}:{{ n.IsCurrent }}|{% for c in n.NavList %}{{ c.Title }}:{{ c.IsCurrent }}{% endfor %}{% endfor %}{% endnavList %}`)
	if err != nil {
		t.Fatalf("解析模板失败：%v", err)
	}
	// 当前页命中「产品」导航（PageId=6）
	out, err := tpl.Execute(pongo2.Context{
		"website": w,
		"webInfo": &response.WebInfo{PageName: "archiveList", NavBar: 6},
	})
	if err != nil {
		t.Fatalf("执行模板失败：%v", err)
	}
	if got := strings.TrimSpace(out); !strings.Contains(got, "产品:True") {
		t.Fatalf("当前导航未正确标记：got %q", got)
	}
	for _, n := range navs {
		if n.IsCurrent {
			t.Fatalf("navList 污染了共享导航缓存（根节点 %s）：%+v", n.Title, n)
		}
		for _, c := range n.NavList {
			if c.IsCurrent {
				t.Fatalf("navList 污染了共享导航缓存（子节点 %s）：%+v", c.Title, c)
			}
		}
	}
}
