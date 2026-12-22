package intent

// catalog_geo_test.go —— seo_geo（GEO 可见度监测）意图护栏。
//
// 覆盖：
//  1. 规格元数据（域 / 风险 / 默认开放 / Caps / Required）与 action 枚举；
//  2. 11 条路由登记与分派（method/path 规范化）；
//  3. 未知 action 拒绝；
//  4. 动作级必填参数（ErrMissingParam 判定）；
//  5. filters/values 展平、不泄漏容器键、顶层 id/ids 优先、分页换算 current/pageSize；
//  6. 列表结构化输出 {list,total,page,page_size} 与空列表归一；
//  7. 曝光门禁：默认可见、不在 gated 名单、未标 DefaultOff。
//
// 反向对照：改动 action 枚举 / 路由 / 必填规则 / 展平优先级，对应断言必红。

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// geoRespInvoker 记录调用现场，返回可预测的 JSON 信封。
type geoRespInvoker struct {
	name string
	args map[string]any
	resp string
}

func (g *geoRespInvoker) invoke(_ context.Context, name string, args map[string]any) (string, error) {
	g.name = name
	g.args = args
	return g.resp, nil
}

func TestSeoGeoSpecMetadata(t *testing.T) {
	spec, ok := specByName("seo_geo")
	if !ok {
		t.Fatal("意图 seo_geo 不存在于 IntentCatalog")
	}
	if spec.Domain != DomainSeo {
		t.Errorf("归域应为 %s，实得 %s", DomainSeo, spec.Domain)
	}
	if spec.Risk != RiskWrite {
		t.Errorf("风险等级应为 %s，实得 %s", RiskWrite, spec.Risk)
	}
	if spec.DefaultOff {
		t.Error("seo_geo 应默认开放，未标 DefaultOff")
	}
	if len(spec.Caps) != 1 || spec.Caps[0] != "api_invoke" {
		t.Errorf("Caps 应为 [api_invoke]，实得 %v", spec.Caps)
	}
	if len(spec.Required) != 1 || spec.Required[0] != "action" {
		t.Errorf("Required 应为 [action]，实得 %v", spec.Required)
	}

	wantActions := []string{
		"overview", "monitor_setting_get", "monitor_setting_save",
		"question_list", "question_save",
		"sample_list", "sample_save", "sample_analyze", "sample_confirm",
		"source_list", "source_save",
	}
	actSpec := spec.Params["action"]
	if len(actSpec.Enum) != len(wantActions) {
		t.Fatalf("action 枚举应 %d 个，实得 %d: %v", len(wantActions), len(actSpec.Enum), actSpec.Enum)
	}
	for i, want := range wantActions {
		if actSpec.Enum[i] != want {
			t.Errorf("action 枚举顺序/内容不一致：第 %d 个应为 %q，实得 %q", i, want, actSpec.Enum[i])
		}
	}
	for _, p := range []string{"id", "ids", "filters", "values", "citations", "question_ids", "page", "page_size"} {
		if _, declared := spec.Params[p]; !declared {
			t.Errorf("seo_geo 缺少声明参数 %s", p)
		}
	}
}

// TestSeoGeoRoutesRegistered 逐条核对注册表的 method/path（规范化后与后台端点一致）。
func TestSeoGeoRoutesRegistered(t *testing.T) {
	routes, ok := intentRouteRegistry["seo_geo"]
	if !ok {
		t.Fatal("seo_geo 未登记路由注册表")
	}
	want := map[string]string{
		"overview":             "GET /system/api/plugin/geo/overview",
		"monitor_setting_get":  "GET /system/api/plugin/geo/monitor/setting",
		"monitor_setting_save": "POST /system/api/plugin/geo/monitor/setting",
		"question_list":        "GET /system/api/plugin/geo/questions",
		"question_save":        "POST /system/api/plugin/geo/question/save",
		"sample_list":          "GET /system/api/plugin/geo/samples",
		"sample_save":          "POST /system/api/plugin/geo/sample/save",
		"sample_analyze":       "POST /system/api/plugin/geo/sample/analyze",
		"sample_confirm":       "POST /system/api/plugin/geo/samples/confirm",
		"source_list":          "GET /system/api/plugin/geo/sources",
		"source_save":          "POST /system/api/plugin/geo/source/save",
	}
	if len(routes) != len(want) {
		t.Fatalf("路由登记 %d 条，应为 %d: %v", len(routes), len(want), routes)
	}
	for action, target := range want {
		got, declared := routes[action]
		if !declared {
			t.Errorf("seo_geo 缺少 %s 的路由登记", action)
			continue
		}
		if normalized := normalizeTarget(got); normalized != target {
			t.Errorf("%s 路由应为 %q，实得 %q", action, target, normalized)
		}
	}
}

// TestSeoGeoRejectsUnknownAction 未登记的 action 必须报错，不能静默落到默认路由。
func TestSeoGeoRejectsUnknownAction(t *testing.T) {
	spec, _ := specByName("seo_geo")
	for _, bad := range []string{"question_status", "sample_status", "source_status", "source_verify", "nope"} {
		g := &geoRespInvoker{resp: "{}"}
		_, err := spec.Compose(context.Background(), map[string]any{"action": bad}, g.invoke)
		if err == nil {
			t.Errorf("未知 action %q 应报错", bad)
			continue
		}
		if !strings.Contains(err.Error(), "不支持的操作") {
			t.Errorf("错误文案应标明不支持的操作，实得 %v", err)
		}
		if g.name != "" {
			t.Errorf("未知 action 不应触达底层能力，实得 %s", g.name)
		}
	}
}

// TestSeoGeoRequiredArgs 动作级必填参数缺失必须返回 ErrMissingParam。
func TestSeoGeoRequiredArgs(t *testing.T) {
	spec, _ := specByName("seo_geo")
	cases := []struct {
		action string
		args   map[string]any
		field  string
	}{
		{"question_save", map[string]any{"action": "question_save", "values": map[string]any{}}, "values.question"},
		{"sample_save", map[string]any{"action": "sample_save", "values": map[string]any{}}, "values.question_id"},
		{"sample_analyze", map[string]any{"action": "sample_analyze", "values": map[string]any{}}, "values.answer_text"},
		{"sample_confirm", map[string]any{"action": "sample_confirm"}, "ids"},
		{"source_save", map[string]any{"action": "source_save", "values": map[string]any{}}, "values.title"},
		// 新建样本必须带 question_id/platform/answer_text 三个必填项。
		{"sample_save", map[string]any{"action": "sample_save", "values": map[string]any{"question_id": 1}}, "values.platform"},
	}
	for _, c := range cases {
		g := &geoRespInvoker{resp: "{}"}
		_, err := spec.Compose(context.Background(), c.args, g.invoke)
		if !errors.Is(err, ErrMissingParam) {
			t.Errorf("%s 缺必填 %s 应报 ErrMissingParam，实得 %v", c.action, c.field, err)
			continue
		}
		if !strings.Contains(err.Error(), c.field) {
			t.Errorf("错误应指出缺失字段 %s，实得 %v", c.field, err)
		}
	}

	// 正向：question_save 带上 values 应通过校验并落到端点参数。
	g := &geoRespInvoker{resp: `{"code":0,"data":{"id":9}}`}
	_, err := spec.Compose(context.Background(), map[string]any{
		"action": "question_save",
		"values": map[string]any{"question": "品牌词问题", "priority": 2},
		"id":     9,
	}, g.invoke)
	if err != nil {
		t.Fatalf("question_save 合法参数不应报错: %v", err)
	}
	params, _ := g.args["params"].(map[string]any)
	if params["question"] != "品牌词问题" || params["priority"] != 2 {
		t.Errorf("values 未展平进端点参数: %#v", params)
	}
	if _, leaked := params["values"]; leaked {
		t.Error("values 容器键不应出现在端点参数里")
	}

	// 部分更新：id>0 的保存动作不要求传新建必填项（规格 8.1 部分更新语义）。
	partialCases := []struct {
		action string
		args   map[string]any
		key    string
		value  any
	}{
		{"question_save", map[string]any{"action": "question_save", "id": 3, "values": map[string]any{"status": 0}}, "status", 0},
		{"sample_save", map[string]any{"action": "sample_save", "id": 4, "values": map[string]any{"notes": "仅改备注"}}, "notes", "仅改备注"},
		{"source_save", map[string]any{"action": "source_save", "id": 5, "values": map[string]any{"publish_status": 2}}, "publish_status", 2},
		{"monitor_setting_save", map[string]any{"action": "monitor_setting_save", "values": map[string]any{"min_sample_n": 5}}, "min_sample_n", 5},
	}
	for _, c := range partialCases {
		pg := &geoRespInvoker{resp: `{"code":0,"data":{}}`}
		if _, err := spec.Compose(context.Background(), c.args, pg.invoke); err != nil {
			t.Errorf("%s 部分更新（id>0）不应要求新建必填项: %v", c.action, err)
			continue
		}
		pp, _ := pg.args["params"].(map[string]any)
		if pp[c.key] != c.value {
			t.Errorf("%s 部分更新字段 %s 未传到端点：%#v", c.action, c.key, pp)
		}
	}

	// 反向对照：id>0 但仍缺新建必填项的另一类动作不受影响（sample_analyze 无 id 豁免）。
	ag := &geoRespInvoker{resp: `{"code":0,"data":{}}`}
	if _, err := spec.Compose(context.Background(), map[string]any{
		"action": "sample_analyze", "id": 1, "values": map[string]any{},
	}, ag.invoke); !errors.Is(err, ErrMissingParam) {
		t.Errorf("sample_analyze 带 id 仍必须要求 values.answer_text，实得 %v", err)
	}
}

// TestSeoGeoFlattenAndPagination 校验 filters/values 展平、容器键不泄漏、
// 顶层 id/ids 优先，以及 page/page_size → current/pageSize 的换算（GET 与 POST 两类）。
func TestSeoGeoFlattenAndPagination(t *testing.T) {
	spec, _ := specByName("seo_geo")

	// GET 列表：filters 筛选 + 顶层分页覆盖。
	g := &geoRespInvoker{resp: `{"code":0,"total":0,"data":[]}`}
	_, err := spec.Compose(context.Background(), map[string]any{
		"action": "question_list",
		"filters": map[string]any{
			"keyword": "品牌词", "status": 1, "page": 2, "pageSize": 50,
		},
		"page":      3,
		"page_size": 30,
		"id":        7,
	}, g.invoke)
	if err != nil {
		t.Fatalf("question_list 不应报错: %v", err)
	}
	params, _ := g.args["params"].(map[string]any)
	if params["keyword"] != "品牌词" || params["status"] != 1 {
		t.Errorf("filters 键值未展平: %#v", params)
	}
	if params["current"] != 3 {
		t.Errorf("顶层 page 应换算为 current=3，实得 %v", params["current"])
	}
	if params["pageSize"] != 30 {
		t.Errorf("顶层 page_size 应换算为 pageSize=30，实得 %v", params["pageSize"])
	}
	if _, leaked := params["page"]; leaked {
		t.Error("原始分页键 page 应删除")
	}
	if _, leaked := params["page_size"]; leaked {
		t.Error("原始分页键 page_size 应删除")
	}
	if _, leaked := params["filters"]; leaked {
		t.Error("filters 容器键不应出现在端点参数里")
	}
	if params["id"] != 7 {
		t.Errorf("顶层 id 应保留，实得 %v", params["id"])
	}

	// POST 保存：values 展平；顶层 ids/citations 覆盖 filters/values 同名键。
	g2 := &geoRespInvoker{resp: `{"code":0,"data":{"id":5}}`}
	_, err = spec.Compose(context.Background(), map[string]any{
		"action": "sample_save",
		"values": map[string]any{
			"question_id": 3, "platform": 1, "answer_text": "答案正文",
			"citations": []any{map[string]any{"url": "https://nested"}},
		},
		"citations": []any{map[string]any{"url": "https://top"}},
		"ids":       []any{1, 2},
		"filters":   map[string]any{"ids": []any{9}},
	}, g2.invoke)
	if err != nil {
		t.Fatalf("sample_save 不应报错: %v", err)
	}
	p2, _ := g2.args["params"].(map[string]any)
	if p2["question_id"] != 3 || p2["answer_text"] != "答案正文" {
		t.Errorf("values 键值未展平: %#v", p2)
	}
	topCite, _ := p2["citations"].([]any)
	if len(topCite) != 1 || topCite[0].(map[string]any)["url"] != "https://top" {
		t.Errorf("顶层 citations 应覆盖 values 同名键: %#v", p2["citations"])
	}
	if ids, _ := p2["ids"].([]any); len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Errorf("顶层 ids 应覆盖 filters.ids: %#v", p2["ids"])
	}
	if _, leaked := p2["values"]; leaked {
		t.Error("values 容器键不应出现在端点参数里")
	}

	// filters 自带 current/pageSize、顶层不传分页时，原样保留。
	g3 := &geoRespInvoker{resp: `{"code":0,"total":0,"data":[]}`}
	_, err = spec.Compose(context.Background(), map[string]any{
		"action":  "source_list",
		"filters": map[string]any{"current": 4, "pageSize": 25, "keyword": "来源"},
	}, g3.invoke)
	if err != nil {
		t.Fatalf("source_list 不应报错: %v", err)
	}
	p3, _ := g3.args["params"].(map[string]any)
	if p3["current"] != 4 || p3["pageSize"] != 25 || p3["keyword"] != "来源" {
		t.Errorf("filters 的 current/pageSize 应保留: %#v", p3)
	}
	if _, leaked := p3["page"]; leaked {
		t.Error("不应残留 page 键")
	}
}

// TestSeoGeoListOutput 列表响应带 total 时输出 {list,total,page,page_size}；空列表归一 []。
func TestSeoGeoListOutput(t *testing.T) {
	spec, _ := specByName("seo_geo")

	// 带 total 的分页列表。
	g := &geoRespInvoker{resp: `{"code":0,"total":42,"data":[{"id":1},{"id":2}]}`}
	res, err := spec.Compose(context.Background(), map[string]any{
		"action": "question_list", "page": 2, "page_size": 20,
	}, g.invoke)
	if err != nil {
		t.Fatalf("question_list 不应报错: %v", err)
	}
	data, ok := res.Data.(map[string]any)
	if !ok {
		t.Fatalf("列表结构化输出应为对象，实得 %#v", res.Data)
	}
	list, _ := data["list"].([]any)
	if len(list) != 2 {
		t.Errorf("list 应含 2 条，实得 %#v", data["list"])
	}
	if toInt64(data["total"]) != 42 {
		t.Errorf("total 应为 42，实得 %#v", data["total"])
	}
	if toInt64(data["page"]) != 2 || toInt64(data["page_size"]) != 20 {
		t.Errorf("分页回执应为 page=2/page_size=20，实得 %#v", data)
	}

	// 0 条：data 为 null 时归一为空数组。
	g2 := &geoRespInvoker{resp: `{"code":0,"data":null}`}
	res2, err := spec.Compose(context.Background(), map[string]any{"action": "sample_list"}, g2.invoke)
	if err != nil {
		t.Fatalf("sample_list 不应报错: %v", err)
	}
	if res2.Data == nil {
		t.Fatal("空列表归一不应为 nil")
	}
	empty, ok := res2.Data.([]any)
	if !ok || len(empty) != 0 {
		t.Errorf("空列表应归一为 []any{}，实得 %#v", res2.Data)
	}

	// 非列表动作（save）不套 list 信封，data 原样回传。
	g3 := &geoRespInvoker{resp: `{"code":0,"data":{"id":8,"question":"x"}}`}
	res3, err := spec.Compose(context.Background(), map[string]any{
		"action": "source_save", "values": map[string]any{"title": "信源", "url": "https://example.com/a"},
	}, g3.invoke)
	if err != nil {
		t.Fatalf("source_save 不应报错: %v", err)
	}
	saved, ok := res3.Data.(map[string]any)
	if !ok || toInt64(saved["id"]) != 8 {
		t.Errorf("保存动作的 data 应原样回传，实得 %#v", res3.Data)
	}
}

// TestSeoGeoExposure 默认开放：未配白名单时可见，不在 gated 名单，未标 DefaultOff。
func TestSeoGeoExposure(t *testing.T) {
	spec, ok := specByName("seo_geo")
	if !ok {
		t.Fatal("意图 seo_geo 不存在")
	}
	if spec.DefaultOff {
		t.Error("seo_geo 不应 DefaultOff")
	}
	if _, gated := gatedDomainIntents["seo_geo"]; gated {
		t.Error("seo_geo 不应登记进 gatedDomainIntents")
	}
	for _, n := range defaultOpenDomainIntents {
		if n == "seo_geo" {
			// 命中即符合预期。
			return
		}
	}
	t.Error("seo_geo 未加入 defaultOpenDomainIntents")
}

// TestSeoGeoParamKeysRecognized 核对顶层声明参数与端点请求字段一致：
// 这里按 request/geoMonitor.go 的 json tag 记录每个 POST 动作可接收的 values 键，
// 防止 Desc/参数声明漂移到端点不认的字段上。端点穷举识别由 provider 侧
// TestIntentParamsRecognizedByEndpoints 再钉一遍。
func TestSeoGeoParamKeysRecognized(t *testing.T) {
	spec, _ := specByName("seo_geo")

	// 各保存/分析动作端点请求结构体识别的字段（json tag）。
	endpointFields := map[string]map[string]bool{
		"question_save": {"id": true, "question": true, "intent_type": true, "funnel_stage": true,
			"locale": true, "region_code": true, "place_id": true, "business_id": true, "priority": true,
			"status": true, "tags": true, "target_urls": true, "owner_admin_id": true, "notes": true},
		"sample_save": {"id": true, "question_id": true, "platform": true, "model_name": true,
			"search_mode": true, "locale": true, "region": true, "sampled_at": true, "query_variant": true,
			"answer_text": true, "screenshot_ids": true, "citations": true, "citation_observable": true,
			"brand_mentioned": true, "recommendation_level": true, "sentiment": true, "accuracy_status": true,
			"competitors": true, "external_key": true, "notes": true, "confirm": true},
		"sample_analyze": {"question_id": true, "answer_text": true, "citations": true},
		"sample_confirm": {"ids": true},
		"source_save": {"id": true, "title": true, "url": true, "source_type": true, "publisher": true,
			"published_at": true, "publish_status": true, "next_review_at": true, "owner_admin_id": true,
			"notes": true, "question_ids": true},
		"monitor_setting_save": {"open": true, "brand_names": true, "competitor_names": true,
			"owned_domains": true, "platforms": true, "default_locale": true, "default_region": true,
			"min_sample_n": true},
	}

	// 顶层声明参数必须在至少一个端点字段集合里出现。
	recognized := map[string]bool{}
	for _, fields := range endpointFields {
		for k := range fields {
			recognized[k] = true
		}
	}
	for _, top := range []string{"id", "ids", "citations", "question_ids"} {
		if !recognized[top] {
			t.Errorf("顶层参数 %s 未被任何端点识别", top)
		}
	}

	// 跑一遍每个 POST 动作，values 里塞字段哨兵，确认组装后键名落在端点识别集合内。
	for action, fields := range endpointFields {
		g := &geoRespInvoker{resp: `{"code":0,"data":{}}`}
		args := map[string]any{"action": action}
		if action == "sample_confirm" {
			// 批量确认的 ids 走顶层参数，不在 values 里。
			args["ids"] = []any{1}
		} else {
			values := map[string]any{}
			for k := range fields {
				values[k] = "x"
			}
			args["values"] = values
		}
		_, err := spec.Compose(context.Background(), args, g.invoke)
		if err != nil {
			t.Errorf("%s 带全字段参数不应报错: %v", action, err)
			continue
		}
		params, _ := g.args["params"].(map[string]any)
		for k := range params {
			if !fields[k] {
				t.Errorf("%s 透出了端点不认的字段 %q: %#v", action, k, params)
			}
		}
	}
}
