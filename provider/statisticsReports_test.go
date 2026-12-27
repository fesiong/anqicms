package provider

import (
	"reflect"
	"strings"
	"testing"

	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// ===== 目标匹配纯函数 =====

func TestStatGoalURLPatternMatchesPure(t *testing.T) {
	cases := []struct {
		name    string
		pattern string
		path    string
		want    bool
	}{
		{"完全相等", "/pricing", "/pricing", true},
		{"无星号不做前缀", "/pricing", "/pricing/enterprise", false},
		{"星号前缀精确落点", "/pricing*", "/pricing", true},
		{"星号前缀子路径", "/pricing*", "/pricing/enterprise", true},
		{"星号前缀按字符串比较", "/pricing*", "/pricing2", true},
		{"目录星号带斜杠", "/blog/*", "/blog/", true},
		{"目录星号不带斜杠不命中", "/blog/*", "/blog", false},
		{"仅星号匹配任意路径", "*", "/any/path", true},
		{"空规则不命中", "", "/pricing", false},
		{"空规则不命中空路径", "", "", false},
		{"星号在中间按字面比较", "/a*b", "/axxb", false},
		{"前缀不足不命中", "/pricing*", "/price", false},
		{"完全相等规则不受问号影响", "/search?q=1", "/search?q=1", true},
		{"无星号大小写敏感", "/Pricing", "/pricing", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := statGoalURLPatternMatches(tc.pattern, tc.path); got != tc.want {
				t.Fatalf("statGoalURLPatternMatches(%q, %q) = %v, want %v", tc.pattern, tc.path, got, tc.want)
			}
		})
	}
}

func TestStatGoalEventMatchesPure(t *testing.T) {
	newGoal := func(matchType, pattern string, active bool) *model.StatGoal {
		return &model.StatGoal{Id: 1, Name: "g", MatchType: matchType, Pattern: pattern, Active: active}
	}
	evPage := &model.StatEvent{EventName: StatEventPageView, UrlPath: "/pricing/a"}
	evLead := &model.StatEvent{EventName: "generate_lead", UrlPath: "/contact"}
	evClick := &model.StatEvent{EventName: "click", UrlPath: "/blog/post"}
	evLeave := &model.StatEvent{EventName: StatEventPageLeave, UrlPath: "/pricing/a"}

	cases := []struct {
		name string
		goal *model.StatGoal
		ev   *model.StatEvent
		want bool
	}{
		{"nil 目标", nil, evLead, false},
		{"nil 事件", newGoal(statGoalMatchEvent, "generate_lead", true), nil, false},
		{"停用目标不命中", newGoal(statGoalMatchEvent, "generate_lead", false), evLead, false},

		{"event_match 精确命中", newGoal(statGoalMatchEvent, "generate_lead", true), evLead, true},
		{"event_match 首尾空白归一", newGoal(statGoalMatchEvent, " generate_lead ", true), evLead, true},
		{"event_match 类型首尾空白归一", newGoal(" event_match ", "generate_lead", true), evLead, true},
		{"event_match 不做前缀", newGoal(statGoalMatchEvent, "generate", true), evLead, false},
		{"event_match 区分大小写", newGoal(statGoalMatchEvent, "Generate_Lead", true), evLead, false},
		{"event_match 不按路径匹配", newGoal(statGoalMatchEvent, "generate_lead", true), evPage, false},
		{"event_match 空事件名不命中", newGoal(statGoalMatchEvent, "generate_lead", true), &model.StatEvent{EventName: "", UrlPath: "/generate_lead"}, false},
		{"event_match 空规则不命中", newGoal(statGoalMatchEvent, "   ", true), evLead, false},

		{"url_match 命中 pageview", newGoal(statGoalMatchURL, "/pricing*", true), evPage, true},
		{"url_match 命中自定义事件", newGoal(statGoalMatchURL, "/blog/*", true), evClick, true},
		{"url_match 命中 pageleave", newGoal(statGoalMatchURL, "/pricing*", true), evLeave, true},
		{"url_match 未命中", newGoal(statGoalMatchURL, "/pricing*", true), evLead, false},
		{"url_match 空规则不命中", newGoal(statGoalMatchURL, "", true), evPage, false},

		{"pageview_event 命中 pageview", newGoal(statGoalMatchPageviewEvent, "/pricing*", true), evPage, true},
		{"pageview_event 不认自定义事件", newGoal(statGoalMatchPageviewEvent, "/blog/*", true), evClick, false},
		{"pageview_event 不认 pageleave", newGoal(statGoalMatchPageviewEvent, "/pricing*", true), evLeave, false},
		{"pageview_event 路径不命中", newGoal(statGoalMatchPageviewEvent, "/pricing*", true), &model.StatEvent{EventName: StatEventPageView, UrlPath: "/other"}, false},
		{"pageview_event 空规则不命中", newGoal(statGoalMatchPageviewEvent, "  ", true), evPage, false},

		{"未知类型不命中", newGoal("bogus", "generate_lead", true), evLead, false},
		{"空类型不命中", newGoal("", "generate_lead", true), evLead, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := statGoalEventMatches(tc.goal, tc.ev); got != tc.want {
				t.Fatalf("statGoalEventMatches(%+v, %+v) = %v, want %v", tc.goal, tc.ev, got, tc.want)
			}
		})
	}
}

func TestStatParseEventValuePure(t *testing.T) {
	cases := []struct {
		raw  string
		want int64
	}{
		{"0", 0},
		{"12", 12},
		{" 42 ", 42},
		{"-7", -7},
		{"+3", 3},
		{"", 0},
		{"   ", 0},
		{"12.5", 0},
		{"abc", 0},
		{"12abc", 0},
		{"99999999999999999999", 0}, // int64 溢出按 0
	}
	for _, tc := range cases {
		if got := statParseEventValue(tc.raw); got != tc.want {
			t.Errorf("statParseEventValue(%q) = %d, want %d", tc.raw, got, tc.want)
		}
	}
}

// ===== 目标保存校验纯函数 =====

func TestStatValidateGoalSavePure(t *testing.T) {
	okReq := request.StatGoalSaveRequest{
		Id:        5,
		Name:      "  提交线索  ",
		MatchType: " EVENT_MATCH ",
		Pattern:   " generate_lead ",
		Value:     10,
		Active:    true,
	}
	got, err := statValidateGoalSave(okReq)
	if err != nil {
		t.Fatalf("合法请求校验失败: %v", err)
	}
	if got.Id != 5 || got.Name != "提交线索" || got.MatchType != statGoalMatchEvent ||
		got.Pattern != "generate_lead" || got.Value != 10 || !got.Active {
		t.Fatalf("归一化结果不符: %+v", got)
	}

	// Active=false 必须原样保留（不能被默认值覆盖）。
	inactive := okReq
	inactive.Active = false
	gotInactive, err := statValidateGoalSave(inactive)
	if err != nil {
		t.Fatalf("Active=false 合法请求校验失败: %v", err)
	}
	if gotInactive.Active {
		t.Fatalf("Active=false 被改写为 true: %+v", gotInactive)
	}

	// url_match / pageview_event 均合法；大小写不敏感。
	for _, mt := range []string{"url_match", "pageview_event", " URL_MATCH "} {
		req := okReq
		req.MatchType = mt
		req.Pattern = "/pricing*"
		if _, err := statValidateGoalSave(req); err != nil {
			t.Fatalf("match_type=%q 应合法: %v", mt, err)
		}
	}

	// 边界：名称 120 字符通过；规则 500 字符通过；价值 ±1e12 通过；Id=0（新建）通过。
	maxName := okReq
	maxName.Id = 0
	maxName.Name = strings.Repeat("名", 120)
	if _, err := statValidateGoalSave(maxName); err != nil {
		t.Fatalf("120 字符名称应通过: %v", err)
	}
	maxPattern := okReq
	maxPattern.Pattern = strings.Repeat("a", 500)
	if _, err := statValidateGoalSave(maxPattern); err != nil {
		t.Fatalf("500 字符规则应通过: %v", err)
	}
	for _, v := range []int64{0, statGoalMaxValue, -statGoalMaxValue} {
		req := okReq
		req.Value = v
		if _, err := statValidateGoalSave(req); err != nil {
			t.Fatalf("value=%d 应通过: %v", v, err)
		}
	}

	badCases := []struct {
		name string
		mod  func(*request.StatGoalSaveRequest)
	}{
		{"名称为空", func(r *request.StatGoalSaveRequest) { r.Name = "" }},
		{"名称仅空白", func(r *request.StatGoalSaveRequest) { r.Name = "   " }},
		{"名称超长", func(r *request.StatGoalSaveRequest) { r.Name = strings.Repeat("名", 121) }},
		{"match_type 为空", func(r *request.StatGoalSaveRequest) { r.MatchType = "" }},
		{"match_type 非法", func(r *request.StatGoalSaveRequest) { r.MatchType = "click" }},
		{"规则为空", func(r *request.StatGoalSaveRequest) { r.Pattern = "" }},
		{"规则仅空白", func(r *request.StatGoalSaveRequest) { r.Pattern = "   " }},
		{"规则超长", func(r *request.StatGoalSaveRequest) { r.Pattern = strings.Repeat("a", 501) }},
		{"价值过大", func(r *request.StatGoalSaveRequest) { r.Value = statGoalMaxValue + 1 }},
		{"价值过小", func(r *request.StatGoalSaveRequest) { r.Value = -statGoalMaxValue - 1 }},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			req := okReq
			tc.mod(&req)
			if _, err := statValidateGoalSave(req); err == nil {
				t.Fatalf("非法请求应报错: %+v", req)
			}
		})
	}
}

// ===== 无数据库时报表读取与目标写入的降级 =====

func TestStatDimensionReportsWithoutDB(t *testing.T) {
	for _, w := range []*Website{nil, {}} {
		dev := w.GetStatDeviceReport(20261220, 20261226)
		if dev == nil || dev.Devices == nil || dev.Browsers == nil || dev.Os == nil ||
			len(dev.Devices)+len(dev.Browsers)+len(dev.Os) != 0 {
			t.Fatalf("GetStatDeviceReport(%v) 应返回空切片: %+v", w, dev)
		}
		geo := w.GetStatGeoReport(20261220, 20261226)
		if geo == nil || geo.Countries == nil || geo.Regions == nil || geo.Cities == nil ||
			len(geo.Countries)+len(geo.Regions)+len(geo.Cities) != 0 {
			t.Fatalf("GetStatGeoReport(%v) 应返回空切片: %+v", w, geo)
		}
		if rows := w.GetStatEventReport(20261220, 20261226); rows == nil || len(rows) != 0 {
			t.Fatalf("GetStatEventReport(%v) = %#v, want 空切片", w, rows)
		}
		if goals := w.GetStatGoals(); goals == nil || len(goals) != 0 {
			t.Fatalf("GetStatGoals(%v) = %#v, want 空切片", w, goals)
		}
		if rows := w.GetStatGoalReport(20261220, 20261226); rows == nil || len(rows) != 0 {
			t.Fatalf("GetStatGoalReport(%v) = %#v, want 空切片", w, rows)
		}
	}
}

func TestStatGoalMutationsWithoutDB(t *testing.T) {
	valid := request.StatGoalSaveRequest{
		Name:      "线索",
		MatchType: statGoalMatchEvent,
		Pattern:   "generate_lead",
		Value:     10,
		Active:    true,
	}
	for _, w := range []*Website{nil, {}} {
		if _, err := w.SaveStatGoal(valid); err == nil {
			t.Fatalf("无数据库时 SaveStatGoal 应返回错误")
		}
		if err := w.DeleteStatGoal(1); err == nil {
			t.Fatalf("无数据库时 DeleteStatGoal 应返回错误")
		}
	}
	// 非法请求先被校验函数拦截，不触达数据库。
	bad := valid
	bad.MatchType = "bogus"
	if _, err := (*Website)(nil).SaveStatGoal(bad); err == nil {
		t.Fatalf("非法目标请求应返回校验错误")
	}
	// DeleteStatGoal 的 id=0 校验（在有数据库时先于删除返回错误；此处只断言无数据库也报错）。
	if err := (&Website{}).DeleteStatGoal(0); err == nil {
		t.Fatalf("id=0 删除目标应返回错误")
	}
}

func TestStatExportReportHeadersWithoutDB(t *testing.T) {
	known := map[string][]string{
		"overview": {"日期", "PV", "访客", "会话", "跳出", "跳出率(%)", "事件数", "停留总时长(秒)", "平均停留(秒)", "新访客"},
		"page":     {"路径", "文档ID", "标题", "PV", "访客", "入口", "退出", "跳出", "跳出率(%)", "平均停留(秒)"},
		"source":   {"渠道", "来源域名", "PV", "访客", "会话"},
		"campaign": {"平台", "来源", "媒介", "活动", "内容", "关键词", "PV", "访客", "会话", "转化"},
		"device":   {"类型", "名称", "PV", "访客"},
		"geo":      {"类型", "国家", "省份", "城市", "PV", "访客"},
		"event":    {"事件名", "次数", "访客", "价值合计"},
		"goal":     {"目标ID", "目标名称", "匹配类型", "匹配规则", "是否启用", "转化次数", "访客", "价值合计"},
		"content":  {"文档ID", "路径", "标题", "PV", "访客", "线索", "订单"},
	}
	w := &Website{}
	for typ, wantHeader := range known {
		header, content := w.ExportStatisticReport(request.StatExportRequest{
			Type:      typ,
			StartDate: "2026-12-20",
			EndDate:   "2026-12-26",
			Keyword:   "abc",
		})
		if !reflect.DeepEqual(header, wantHeader) {
			t.Errorf("type=%s header = %v, want %v", typ, header, wantHeader)
		}
		if content == nil || len(content) != 0 {
			t.Errorf("type=%s 无数据时 content = %#v, want 非 nil 空切片", typ, content)
		}
	}

	// 类型大小写与首尾空白归一。
	header, content := w.ExportStatisticReport(request.StatExportRequest{Type: " Device ", StartDate: "2026-12-20", EndDate: "2026-12-26"})
	if !reflect.DeepEqual(header, known["device"]) || content == nil || len(content) != 0 {
		t.Fatalf("大写/空白 type 未归一: header=%v content=%#v", header, content)
	}

	// 未知类型返回空 header 与空 content（均非 nil），不报错。
	for _, typ := range []string{"", "bogus", "devices"} {
		header, content := w.ExportStatisticReport(request.StatExportRequest{Type: typ, StartDate: "2026-12-20", EndDate: "2026-12-26"})
		if header == nil || len(header) != 0 {
			t.Fatalf("未知 type=%q header = %#v, want 非 nil 空切片", typ, header)
		}
		if content == nil || len(content) != 0 {
			t.Fatalf("未知 type=%q content = %#v, want 非 nil 空切片", typ, content)
		}
	}

	// nil 站点：任何类型都返回非 nil 空切片，不 panic。
	header, content = (*Website)(nil).ExportStatisticReport(request.StatExportRequest{Type: "device", StartDate: "2026-12-20", EndDate: "2026-12-26"})
	if header == nil || len(header) != 0 || content == nil || len(content) != 0 {
		t.Fatalf("nil 站点导出 = %#v / %#v, want 非 nil 空切片", header, content)
	}
}
