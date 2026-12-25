package intent

import (
	"context"
	"slices"
	"testing"
)

// 本文件守卫「意图声明参数必须覆盖落点端点字段」——与 content_article 同类的硬拒缺口：
// 端点支持但意图未声明的字段，模型传了会被内核 validateArgNames 直接拒绝
// （报「不认识参数」），而不是像普通端点那样静默忽略。
//
// 排除项只允许「端点读了但完全不用」的字段——暴露它会让模型以为写进去了，
// 实际回执 ok 却什么都没发生。每条排除都要写明依据，且断言该字段仍存在于端点
// schema（端点演进删字段时排除表会静默失效，必须让测试变红）。

type intentEndpointCoverage struct {
	Intent   string
	Method   string
	Path     string
	Cap      string            // capEndpoints 的键；空表示直接用零值 capEndpoint
	Excluded map[string]string // 端点字段 → 不暴露的原因
	Removed  []string          // 反向对照：删掉这些声明后护栏必须报缺失
}

var intentEndpointCoverageCases = []intentEndpointCoverage{
	{
		Intent: "content_manage", Method: "POST", Path: "/system/api/category/detail", Cap: "category_create",
		Removed: []string{"seo_title", "images", "detail_template"},
	},
	{
		Intent: "content_manage", Method: "POST", Path: "/system/api/plugin/tag/detail", Cap: "tag_create",
		Removed: []string{"first_letter"},
	},
	{
		Intent: "content_manage", Method: "POST", Path: "/system/api/module/detail", Cap: "module_create",
		Removed: []string{"fields", "kind"},
	},
	{
		Intent: "structure", Method: "POST", Path: "/system/api/setting/nav", Cap: "nav_create",
		Removed: []string{"nav_type", "sub_title"},
	},
	{
		Intent: "structure", Method: "POST", Path: "/system/api/plugin/link/detail", Cap: "friendlink_create",
		Removed: []string{"back_link", "nofollow"},
	},
	{
		Intent: "seo_keyword", Method: "POST", Path: "/system/api/plugin/keyword/detail", Cap: "keyword_create",
		Removed: []string{"category_id"},
	},
	{
		Intent: "seo_anchor", Method: "POST", Path: "/system/api/plugin/anchor/detail", Cap: "anchor_create",
		Removed: []string{"weight"},
	},
	{
		Intent: "skill", Method: "POST", Path: "/system/api/anqi/skill/edit", Cap: "skill_save",
		Removed: []string{"version"},
	},
	{
		// version/upgrade 的 handler（controller/manageController/common.go:VersionUpgrade）
		// 只读 version/trial/trial_version，description 读进结构体后从未使用。
		Intent: "siteops_upgrade", Method: "POST", Path: "/system/api/version/upgrade",
		Excluded: map[string]string{"description": "VersionUpgrade handler 不使用该字段，仅兼容旧请求体"},
		Removed:  []string{"trial_version"},
	},
}

// TestHtmlCacheBuildTakesNoParams 护栏：静态缓存「生成全部」端点不得再宣称接收配置字段。
//
// 实测踩过（2026-12-25）：该 handler 读的是整个 config.PluginHtmlCache，读了却一个字段都不用
// （构建一律用站点已保存的配置）。凭据字段抽取到公共结构体后，这个端点的 schema 从 4 个参数
// 涨到 40 个——其中 33 个是各厂商存储凭据，模型看到「可传参数」就会以为能改配置，
// 实际传了不生效（回执 ok 但什么都没变）。
// 根治办法不是往排除表里塞 36 条，而是让端点别读请求体：
// 同族的 build/index|category|archive|tag 四个端点本就是 param_source=none。
func TestHtmlCacheBuildTakesNoParams(t *testing.T) {
	doc := loadSmsCatalog(t)
	params := smsCatalogParams(t, doc, "POST", "/system/api/plugin/htmlcache/build")
	if len(params) != 0 {
		t.Errorf("POST /system/api/plugin/htmlcache/build 不该接收任何参数，实际声明了 %d 个：%v", len(params), params)
	}
	// 反向对照：同族的 build/index 端点同样不读请求体；若判定逻辑整体失效，
	// 上面这条断言会跟着一起失效，故这里再确认「参数表非空」时能被识别出来。
	if len(smsCatalogParams(t, doc, "POST", "/system/api/plugin/htmlcache/config")) == 0 {
		t.Fatal("反向对照失效：配置端点的参数表也空了，说明参数表读取本身出问题")
	}
}

func TestIntentParamsCoverEndpointFields(t *testing.T) {
	doc := loadSmsCatalog(t)
	for _, c := range intentEndpointCoverageCases {
		spec := mustSpec(t, c.Intent)
		ep := capEndpoint{}
		if c.Cap != "" {
			var ok bool
			ep, ok = capEndpoints[c.Cap]
			if !ok {
				t.Fatalf("capEndpoints 缺少 %s", c.Cap)
			}
		}
		want := smsCatalogParams(t, doc, c.Method, c.Path)

		// 排除项必须仍真实存在于端点，否则排除表会静默失效。
		for name, reason := range c.Excluded {
			if _, exists := want[name]; !exists {
				t.Errorf("%s: 排除项 %s 已不在 %s %s 参数表中（%s），请清理排除表",
					c.Intent, name, c.Method, c.Path, reason)
			}
		}

		gaps := archiveParamGaps(t, spec.Params, c.Method, c.Path, ep, doc, c.Excluded)
		if len(gaps) > 0 {
			t.Errorf("%s 未覆盖 %s %s: %v", c.Intent, c.Method, c.Path, gaps)
		}

		// 反向对照：删掉代表字段后护栏必须报缺失，证明上面的核对没有空转。
		if len(c.Removed) > 0 {
			shrunk := make(map[string]ParamSpec, len(spec.Params))
			for k, v := range spec.Params {
				shrunk[k] = v
			}
			for _, k := range c.Removed {
				if _, ok := shrunk[k]; !ok {
					t.Fatalf("%s: 反向对照字段 %s 本就不在声明中", c.Intent, k)
				}
				delete(shrunk, k)
			}
			shrunkGaps := archiveParamGaps(t, shrunk, c.Method, c.Path, ep, doc, c.Excluded)
			for _, k := range c.Removed {
				if !slices.Contains(shrunkGaps, k+"(缺失)") {
					t.Errorf("%s: 反向对照失败，删掉 %s 后未报缺失（gaps=%v）", c.Intent, k, shrunkGaps)
				}
			}
		}
	}
}

// TestIntentExclusionsAreLoadBearing 证明排除表不是挡箭牌：
// 把任一被排除字段放回「应有列表」，护栏必须立刻报缺失。
func TestIntentExclusionsAreLoadBearing(t *testing.T) {
	doc := loadSmsCatalog(t)
	checked := 0
	for _, c := range intentEndpointCoverageCases {
		if len(c.Excluded) == 0 {
			continue
		}
		spec := mustSpec(t, c.Intent)
		ep := capEndpoint{}
		if c.Cap != "" {
			var ok bool
			ep, ok = capEndpoints[c.Cap]
			if !ok {
				t.Fatalf("capEndpoints 缺少 %s", c.Cap)
			}
		}
		for dropped := range c.Excluded {
			checked++
			partial := map[string]string{}
			for k, v := range c.Excluded {
				if k != dropped {
					partial[k] = v
				}
			}
			gaps := archiveParamGaps(t, spec.Params, c.Method, c.Path, ep, doc, partial)
			if !slices.Contains(gaps, dropped+"(缺失)") {
				t.Errorf("%s: 排除表移除 %s 后应报缺失（证明排除表在起作用），实际 gaps=%v", c.Intent, dropped, gaps)
			}
		}
	}
	if checked == 0 {
		t.Fatal("没有任何用例带排除项，排除表机制等于没被验证")
	}
}

// captureComposeParams 执行意图并按 api_invoke 参数结构返回实际发给端点的字段。
// 对 update/delete 触发的存在性探测（GET）会先记录、随后被真正的写请求覆盖；
// 对 list 这类纯 GET 动作直接返回其查询参数。
func captureComposeParams(t *testing.T, intentName string, args map[string]any) map[string]any {
	t.Helper()
	spec := mustSpec(t, intentName)
	var captured map[string]any
	inv := func(_ context.Context, _ string, m map[string]any) (string, error) {
		if p, ok := m["params"].(map[string]any); ok {
			captured = p
		} else {
			captured = m
		}
		return `{"ok":true,"data":{"code":0,"msg":"","data":{"id":1}}}`, nil
	}
	if _, err := spec.Compose(context.Background(), args, inv); err != nil {
		t.Fatalf("%s %v 执行失败: %v", intentName, args["action"], err)
	}
	if captured == nil {
		t.Fatalf("%s %v 未产生端点参数", intentName, args["action"])
	}
	return captured
}

// TestScopedComposeDropsForeignActionParams 回归（2026-12-25 复审 Major）：
// content_manage / structure 多动作共用一份参数表，之前 switchCompose 把并集全量转发——
// category_create 会带 first_letter/table_name、nav_create 会带 back_link，
// 端点 ReadJSON 静默丢弃。现在按 action 白名单收窄，只允许落点端点真实读得到的字段。
func TestScopedComposeDropsForeignActionParams(t *testing.T) {
	cases := []struct {
		name   string
		intent string
		args   map[string]any
		keep   []string // 必须发出去的端点字段名（已含改名后的名字）
		drop   []string // 必须被剔除的字段名
	}{
		{
			name: "category_create 只发分类字段", intent: "content_manage",
			args: map[string]any{"action": "category_create", "title": "分类", "seo_title": "SEO",
				"first_letter": "A", "table_name": "t", "nav_type": 2, "back_link": "http://b"},
			keep: []string{"title", "seo_title"},
			drop: []string{"first_letter", "table_name", "nav_type", "back_link"},
		},
		{
			name: "tag_create 只发标签字段", intent: "content_manage",
			args: map[string]any{"action": "tag_create", "title": "标签", "first_letter": "A",
				"table_name": "t", "nav_type": 2, "back_link": "http://b"},
			keep: []string{"title", "first_letter"},
			drop: []string{"table_name", "nav_type", "back_link"},
		},
		{
			name: "module_create 只发模型字段", intent: "content_manage",
			args: map[string]any{"action": "module_create", "title": "模型", "table_name": "ext",
				"kind": "product", "first_letter": "A", "back_link": "http://b"},
			keep: []string{"title", "table_name", "kind"},
			drop: []string{"first_letter", "back_link"},
		},
		{
			// GET /module/list 只读 exclude_id（意图未声明）：空白名单也要收紧，不能退化成「全量转发」
			name: "module_list 无参端点全剔除", intent: "content_manage",
			args: map[string]any{"action": "module_list", "title": "x", "id": 1, "module_id": 2},
			drop: []string{"title", "id", "module_id"},
		},
		{
			// /plugin/tag/list 读 title/current/pageSize/category_id
			name: "tag_list 只发分页与筛选", intent: "content_manage",
			args: map[string]any{"action": "tag_list", "title": "x", "category_id": 3,
				"page": 2, "page_size": 10, "back_link": "http://b"},
			keep: []string{"title", "category_id", "current", "pageSize"},
			drop: []string{"page", "page_size", "back_link"},
		},
		{
			name: "nav_create 只发导航字段", intent: "structure",
			args: map[string]any{"action": "nav_create", "title": "导航", "link": "http://l",
				"nav_type": 2, "page_id": 5, "back_link": "http://b", "first_letter": "A"},
			keep: []string{"title", "link", "nav_type", "page_id"},
			drop: []string{"back_link", "first_letter"},
		},
		{
			name: "friendlink_create 只发友链字段", intent: "structure",
			args: map[string]any{"action": "friendlink_create", "title": "友链", "link": "http://l",
				"back_link": "http://b", "nofollow": 1, "nav_type": 2, "table_name": "t"},
			keep: []string{"title", "link", "back_link", "nofollow"},
			drop: []string{"nav_type", "table_name"},
		},
		{
			// GET /setting/nav 只读 type_id
			name: "nav_list 只发 type_id", intent: "structure",
			args: map[string]any{"action": "nav_list", "type_id": 4, "back_link": "http://b", "title": "x"},
			keep: []string{"type_id"},
			drop: []string{"back_link", "title"},
		},
		{
			// 直接传端点名 from_url/to_url 的既有调用方式（TestPreserveOnUpdateBothNamingAccepted）不能被白名单误删
			name: "redirect_update 保留端点别名并剔除无关字段", intent: "structure",
			args: map[string]any{"action": "redirect_update", "id": 6, "from_url": "/a",
				"to": "/b", "nav_type": 2, "back_link": "http://b"},
			keep: []string{"id", "from_url", "to_url"},
			drop: []string{"to", "nav_type", "back_link"},
		},
		{
			// GET /plugin/redirect/list 读 current/pageSize/from_url
			name: "redirect_list 只发查询字段", intent: "structure",
			args: map[string]any{"action": "redirect_list", "page": 2, "page_size": 10,
				"from": "/old", "to": "/new", "nav_type": 2},
			keep: []string{"current", "pageSize", "from_url"},
			drop: []string{"page", "page_size", "from", "to", "nav_type"},
		},
	}
	for _, c := range cases {
		sent := captureComposeParams(t, c.intent, c.args)
		for _, k := range c.keep {
			if _, ok := sent[k]; !ok {
				t.Errorf("%s: 端点参数应保留 %s，实际=%v", c.name, k, sent)
			}
		}
		for _, k := range c.drop {
			if _, ok := sent[k]; ok {
				t.Errorf("%s: 动作不认识的字段 %s 不应透传给端点，实际=%v", c.name, k, sent)
			}
		}
	}
}

// TestActionParamWhitelistsCoverDeclaredParams 防止白名单笔误把合法参数永久挡掉：
// 每个声明参数（action 除外）必须至少出现在该意图的一个 action 白名单里。
// 与 TestIntentParamsCoverEndpointFields（反向：端点字段→声明）互补。
func TestActionParamWhitelistsCoverDeclaredParams(t *testing.T) {
	scoped := map[string]map[string]map[string]bool{
		"content_manage": contentManageActionParams,
		"structure":      structureActionParams,
	}
	for intentName, allow := range scoped {
		spec := mustSpec(t, intentName)
		union := map[string]bool{}
		for _, set := range allow {
			for k := range set {
				union[k] = true
			}
		}
		for name := range spec.Params {
			if name == "action" {
				continue
			}
			if !union[name] {
				t.Errorf("%s 的参数 %s 未出现在任何 action 白名单里（会被永久剔除）", intentName, name)
			}
		}
	}

	// 反向对照：从副本里删掉 back_link，护栏必须报未覆盖。
	broken := map[string]map[string]map[string]bool{}
	for intentName, allow := range scoped {
		cp := map[string]map[string]bool{}
		for action, set := range allow {
			inner := map[string]bool{}
			for k, v := range set {
				inner[k] = v
			}
			cp[action] = inner
		}
		broken[intentName] = cp
	}
	delete(broken["structure"]["friendlink_create"], "back_link")
	caught := false
	for name := range mustSpec(t, "structure").Params {
		if name == "action" {
			continue
		}
		inAny := false
		for _, set := range broken["structure"] {
			if set[name] {
				inAny = true
				break
			}
		}
		if !inAny {
			caught = true
		}
	}
	if !caught {
		t.Error("反向对照失败：白名单删掉 back_link 后未检出未覆盖参数")
	}
}
