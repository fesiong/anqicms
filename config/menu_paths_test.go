package config

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// frontendRoutePaths 从前端声明式路由表提取全部已注册 path。
// 不写死路由总数（避免每次加页面都要改测试），只校验提取非空以防正则失配后空转。
func frontendRoutePaths(t *testing.T) map[string]bool {
	t.Helper()
	src, err := os.ReadFile("../anqicms-admin/config/routes.ts")
	if err != nil {
		t.Fatalf("读取前端路由表失败：%v", err)
	}
	re := regexp.MustCompile(`path:\s*['"]([^'"]+)['"]`)
	matches := re.FindAllStringSubmatch(string(src), -1)
	if len(matches) < 100 {
		t.Fatalf("只从前端路由表提取到 %d 条 path，正则很可能失配", len(matches))
	}
	paths := make(map[string]bool, len(matches))
	for _, m := range matches {
		paths[m[1]] = true
	}
	return paths
}

// 菜单 Path 同时是管理员分组权限 KEY，必须指向真实存在的前端路由，
// 否则权限页勾得上、菜单却匹配不到（或页面根本打不开）。
// 反向对照：把任一菜单 Path 改回旧值（如 /setting/diyfield）本测试立即变红。
func TestMenuPathsMatchFrontendRoutes(t *testing.T) {
	routes := frontendRoutePaths(t)
	seen := make(map[string]string)
	for _, g := range MenuGroups() {
		for _, m := range g.Menus {
			if m.Path == "" {
				t.Errorf("菜单 %q 缺少 Path", m.Name)
				continue
			}
			if !routes[m.Path] {
				t.Errorf("菜单 %q 的 Path %q 不存在于前端路由表 anqicms-admin/config/routes.ts", m.Name, m.Path)
			}
			if prev, ok := seen[m.Path]; ok {
				t.Errorf("菜单 Path %q 重复：%q 与 %q", m.Path, prev, m.Name)
			}
			seen[m.Path] = m.Name
		}
	}
}

// 每个菜单的 Backend/SubBackends 不能被「另一个前缀不同的菜单」抢先命中。
//
// 历史存量：文档回收站与文档列表共用 Backend /archive/list，单页面与分类共用
// /category/*，这类同 Backend 共享是有意设计（同一套接口对应多个前端页面），
// 首个命中的就是该 Backend 的归属菜单，这里不判错；真正要防的是
// /plugin/user/group 被前缀更短的 /plugin/user 吃掉这类跨 Backend 遮蔽。
func TestMenuBackendsResolveToOwnPath(t *testing.T) {
	all := MenuGroups()
	for _, g := range all {
		for _, m := range g.Menus {
			if m.Path == "" {
				continue
			}
			backends := append([]string{}, m.SubBackends...)
			if m.Backend != "" {
				backends = append(backends, m.Backend)
			}
			for _, backend := range backends {
				if backend == "" {
					continue
				}
				for _, uri := range []string{backend, backend + "/probe"} {
					got := firstMenuForURI(all, uri)
					if got == nil {
						t.Errorf("%s（菜单 %q）未映射到任何菜单", uri, m.Name)
						continue
					}
					if backend == m.Backend && got.Backend == m.Backend {
						// 同一 Backend 被多条菜单共享：首个菜单即归属，允许。
						continue
					}
					if got.Path != m.Path {
						t.Errorf("%s 应映射到菜单 %q 的 Path %q，实际被 %q（%q，Backend %q）抢走",
							uri, m.Name, m.Path, got.Path, got.Name, got.Backend)
					}
				}
			}
		}
	}
}

// 反向对照：证明 firstMenuForURI 的前缀顺序确实会造成遮蔽，
// 上面的不遮蔽断言不是恒真（旧顺序里 /plugin/user 排在 /plugin/user/group 前）。
func TestShadowDetectionWorks(t *testing.T) {
	bad := []*MenuGroup{{
		Key: "plugin",
		Menus: []*Menu{
			{Path: "/plugin/commerce/user", Name: "用户管理", Backend: "/plugin/user"},
			{Path: "/plugin/commerce/group", Name: "用户组VIP", Backend: "/plugin/user/group"},
		},
	}}
	if got := firstMenuForURI(bad, "/plugin/user/group/list"); got == nil || got.Path != "/plugin/commerce/user" {
		t.Fatalf("反向对照失败：前置 /plugin/user 应抢走 /plugin/user/group 的匹配，实际 %+v", got)
	}
}

// 5 个历史错配权限项的现行契约：修正后的 Path、归属接口与合并关系。
func TestLegacyMenuMismatchesFixed(t *testing.T) {
	cases := map[string]string{
		"/setting/diyfield":       "/design/diyfield",
		"/setting/diyfield/save":  "/design/diyfield",
		"/plugin/finance/list":    "/plugin/commerce/finance",
		"/plugin/withdraw/list":   "/plugin/commerce/finance",
		"/plugin/withdraw/apply":  "/plugin/commerce/finance",
		"/plugin/commission/list": "/plugin/commerce/finance",
		"/plugin/subscriber/list": "/plugin/channel/subscription",
		"/plugin/subscriber/send": "/plugin/channel/subscription",
		"/admin/group/list":       "/account/group/list",
		"/admin/group/detail":     "/account/group/list",
		"/admin/group/delete":     "/account/group/list",
		"/plugin/user/group/list": "/plugin/commerce/group",
		"/plugin/user/list":       "/plugin/commerce/user",
	}
	for uri, want := range cases {
		got := firstMenuForURI(DefaultMenuGroups, uri)
		if got == nil {
			t.Errorf("%s 未映射到任何菜单，期望 %s", uri, want)
			continue
		}
		if got.Path != want {
			t.Errorf("%s 映射到 %q，期望 %s", uri, got.Path, want)
		}
	}
	for _, legacy := range []string{"/plugin/withdraw", "/plugin/佣金管理", "/plugin/subscriber", "/account/group/detail"} {
		for _, g := range DefaultMenuGroups {
			for _, m := range g.Menus {
				if m.Path == legacy {
					t.Errorf("失效菜单 Path %q 仍残留在菜单清单（%q）", legacy, m.Name)
				}
			}
		}
	}
	// 邮件订阅只应有一条菜单项，且 Backend 指向真实接口前缀。
	count := 0
	for _, g := range DefaultMenuGroups {
		for _, m := range g.Menus {
			if m.Name == "邮件订阅" {
				count++
				if m.Path != "/plugin/channel/subscription" || m.Backend != "/plugin/subscriber" {
					t.Errorf("邮件订阅菜单错配：%+v", m)
				}
			}
		}
	}
	if count != 1 {
		t.Errorf("邮件订阅菜单应有且仅有 1 条，实际 %d 条", count)
	}
}

// 存量管理员分组里保存的旧权限 KEY 读取时必须归一到现行 Path，且去重。
func TestNormalizeMenuPermissionsLegacyAliases(t *testing.T) {
	in := []string{
		"/setting/diyfield",
		"/plugin/withdraw",
		"/plugin/佣金管理",
		"/plugin/subscriber",
		"/account/group/detail",
		"/plugin/commerce/finance",
	}
	got := NormalizeMenuPermissions(in)
	want := []string{
		"/design/diyfield",
		"/plugin/commerce/finance",
		"/plugin/channel/subscription",
		"/account/group/list",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("旧权限 KEY 归一化结果=%v，期望 %v", got, want)
	}
	for _, p := range got {
		if legacyMenuPathAliases[p] != "" {
			t.Errorf("归一化后仍残留旧 KEY %q", p)
		}
	}

	// 反向对照：现行合法 KEY 必须原样保留，不能被误改。
	current := []string{"/design/diyfield", "/plugin/commerce/finance", "/account/group/list"}
	if out := NormalizeMenuPermissions(current); !reflect.DeepEqual(out, current) {
		t.Errorf("现行权限被改动：%v -> %v", current, out)
	}
	if out := NormalizeMenuPermissions(nil); out != nil {
		t.Errorf("nil 权限应保持 nil，实际 %#v", out)
	}
	// 确认别名字典非空且每个旧值确实与现行菜单 Path 一致，防字典写错掩盖问题。
	routePaths := map[string]bool{}
	for _, g := range DefaultMenuGroups {
		for _, m := range g.Menus {
			routePaths[m.Path] = true
		}
	}
	for old, np := range legacyMenuPathAliases {
		if !strings.HasPrefix(old, "/") || !strings.HasPrefix(np, "/") {
			t.Errorf("别名 %q -> %q 格式非法", old, np)
		}
		if !routePaths[np] {
			t.Errorf("旧权限 %q 的目标 %q 不是现行菜单 Path", old, np)
		}
	}
}
