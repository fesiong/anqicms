package provider

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/model"
)

// ===== 调度规则 =====

func TestStatRollupScheduleDays(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, loc) // today = 20261226

	cases := []struct {
		name       string
		now        time.Time
		loc        *time.Location
		lastRunDay uint
		lateDays   []uint
		want       []uint
	}{
		{
			name:       "首次运行补算昨天与前3天加今天",
			now:        now,
			loc:        loc,
			lastRunDay: 0,
			want:       []uint{20261222, 20261223, 20261224, 20261225, 20261226},
		},
		{
			name:       "同日只算今天",
			now:        now,
			loc:        loc,
			lastRunDay: 20261226,
			want:       []uint{20261226},
		},
		{
			name:       "跨日后首次任务补算过去4天加今天",
			now:        now,
			loc:        loc,
			lastRunDay: 20261225,
			want:       []uint{20261222, 20261223, 20261224, 20261225, 20261226},
		},
		{
			name:       "同日带迟到日去重升序",
			now:        now,
			loc:        loc,
			lastRunDay: 20261226,
			lateDays:   []uint{20261224, 20261220},
			want:       []uint{20261220, 20261224, 20261226},
		},
		{
			name:       "同日迟到日重复当天零值与非法值被过滤",
			now:        now,
			loc:        loc,
			lastRunDay: 20261226,
			lateDays:   []uint{20261226, 20261220, 20261220, 0, 20260230},
			want:       []uint{20261220, 20261226},
		},
		{
			name:       "首次运行叠加迟到日且与补算窗口去重",
			now:        now,
			loc:        loc,
			lastRunDay: 0,
			lateDays:   []uint{20261224, 20261201, 20261201},
			want:       []uint{20261201, 20261222, 20261223, 20261224, 20261225, 20261226},
		},
		{
			name:       "跨年边界",
			now:        time.Date(2027, 1, 1, 0, 5, 0, 0, loc),
			loc:        loc,
			lastRunDay: 0,
			want:       []uint{20261228, 20261229, 20261230, 20261231, 20270101},
		},
		{
			name:       "时区边界按站点时区判定今天",
			now:        time.Date(2026, 12, 25, 17, 30, 0, 0, time.UTC),
			loc:        loc,
			lastRunDay: 20261226,
			want:       []uint{20261226},
		},
		{
			name:       "时区反向对照UTC仍是25日",
			now:        time.Date(2026, 12, 25, 17, 30, 0, 0, time.UTC),
			loc:        time.UTC,
			lastRunDay: 20261225,
			want:       []uint{20261225},
		},
		{
			name:       "lastRunDay远早于今天仍按跨日补4天",
			now:        now,
			loc:        loc,
			lastRunDay: 20261220,
			want:       []uint{20261222, 20261223, 20261224, 20261225, 20261226},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := statRollupScheduleDays(tc.now, tc.loc, tc.lastRunDay, tc.lateDays)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}

// ===== 纯聚合（跨天会话 / 转化归因 / 幂等 / 跳出与时长） =====

func rollupTestEvent(id uint, dayKey uint, at time.Time, name, session, visitor, urlPath string) *model.StatEvent {
	return &model.StatEvent{
		Id:        id,
		DayKey:    dayKey,
		EventAt:   at.Unix(),
		EventName: name,
		SessionId: session,
		VisitorId: visitor,
		UrlKey:    urlPath,
		UrlPath:   urlPath,
		Channel:   "direct",
	}
}

func rollupTestFindPage(rows []model.StatPageDaily, urlKey string) *model.StatPageDaily {
	for i := range rows {
		if rows[i].UrlKey == urlKey {
			return &rows[i]
		}
	}
	return nil
}

func TestBuildStatDayAggregatesCrossMidnight(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	d := uint(20261226)
	nextDay := uint(20261227)
	dayStart, ok := StatDayTime(d, loc)
	if !ok {
		t.Fatalf("invalid day key")
	}
	nextStart := dayStart.AddDate(0, 0, 1)

	// 跨天会话 s1：D 23:50 落地 pageview + pageleave，D+1 00:10 再看一个页面。
	evPV := rollupTestEvent(1, d, dayStart.Add(23*time.Hour+50*time.Minute), StatEventPageView, "s1", "v1", "/a")
	evLeave := rollupTestEvent(2, d, dayStart.Add(23*time.Hour+50*time.Minute+10*time.Second), StatEventPageLeave, "s1", "v1", "/a")
	evNext := rollupTestEvent(3, nextDay, nextStart.Add(10*time.Minute), StatEventPageView, "s1", "v1", "/b")
	crossEvents := []*model.StatEvent{evPV, evLeave, evNext}

	resD := buildStatDayAggregates(d, crossEvents, loc)
	if resD.daily.Sessions != 1 {
		t.Fatalf("D sessions = %d, want 1 (跨天会话归首日)", resD.daily.Sessions)
	}
	if resD.daily.Pv != 1 || resD.daily.Events != 2 {
		t.Fatalf("D pv/events = %d/%d, want 1/2 (只计 own-day 事件)", resD.daily.Pv, resD.daily.Events)
	}
	if resD.daily.Visitors != 1 || resD.daily.Bounces != 0 {
		t.Fatalf("D visitors/bounces = %d/%d, want 1/0", resD.daily.Visitors, resD.daily.Bounces)
	}
	if resD.daily.DurationSum != 1200 {
		t.Fatalf("D duration = %d, want 1200 (23:50 -> 次日 00:10)", resD.daily.DurationSum)
	}
	pageA := rollupTestFindPage(resD.pageRows, "/a")
	pageB := rollupTestFindPage(resD.pageRows, "/b")
	if pageA == nil || pageA.Pv != 1 || pageA.Visitors != 1 || pageA.Entries != 1 || pageA.Exits != 0 || pageA.DurationSum != 0 {
		t.Fatalf("D /a page = %+v", pageA)
	}
	// 退出页是次日页面：D 的页表里仍需有该页 row（pv=0，仅会话指标）。
	if pageB == nil || pageB.Pv != 0 || pageB.Visitors != 0 || pageB.Entries != 0 || pageB.Exits != 1 || pageB.DurationSum != 1200 {
		t.Fatalf("D /b page = %+v, want pv=0 exits=1 duration_sum=1200", pageB)
	}
	if len(resD.refRows) != 1 || resD.refRows[0].Pv != 1 || resD.refRows[0].Sessions != 1 {
		t.Fatalf("D ref rows = %+v, want 仅 own-day /a 计 1", resD.refRows)
	}

	resNext := buildStatDayAggregates(nextDay, crossEvents, loc)
	if resNext.daily.Sessions != 0 {
		t.Fatalf("D+1 sessions = %d, want 0 (该会话首事件不在 D+1)", resNext.daily.Sessions)
	}
	if resNext.daily.Pv != 1 || resNext.daily.Events != 1 {
		t.Fatalf("D+1 pv/events = %d/%d, want 1/1", resNext.daily.Pv, resNext.daily.Events)
	}
	if len(resNext.pageRows) != 1 || resNext.pageRows[0].UrlKey != "/b" || resNext.pageRows[0].Pv != 1 {
		t.Fatalf("D+1 page rows = %+v, want 仅 /b pv=1", resNext.pageRows)
	}
	if sum := resD.daily.Sessions + resNext.daily.Sessions; sum != 1 {
		t.Fatalf("两日 sessions 之和 = %d, want 1（跨天会话可相加）", sum)
	}

	// D+1 00:05 新会话 s2：D+1 sessions=1，D 仍=1。
	evNew := rollupTestEvent(4, nextDay, nextStart.Add(5*time.Minute), StatEventPageView, "s2", "v2", "/c")
	withNew := []*model.StatEvent{evPV, evLeave, evNext, evNew}
	resD2 := buildStatDayAggregates(d, withNew, loc)
	resNext2 := buildStatDayAggregates(nextDay, withNew, loc)
	if resD2.daily.Sessions != 1 || resD2.daily.Pv != 1 || resD2.daily.Events != 2 {
		t.Fatalf("加新会话后 D = %+v, want sessions=1 pv=1 events=2", resD2.daily)
	}
	if rollupTestFindPage(resD2.pageRows, "/c") != nil {
		t.Fatalf("D 不应包含 D+1 才开始的会话页面 /c: %+v", resD2.pageRows)
	}
	if resNext2.daily.Sessions != 1 || resNext2.daily.Pv != 2 || resNext2.daily.Events != 2 {
		t.Fatalf("加新会话后 D+1 = %+v, want sessions=1 pv=2 events=2", resNext2.daily)
	}
	if resNext2.daily.Bounces != 1 || resNext2.daily.Visitors != 2 {
		t.Fatalf("D+1 bounces/visitors = %d/%d, want 1/2", resNext2.daily.Bounces, resNext2.daily.Visitors)
	}
	if sum := resD2.daily.Sessions + resNext2.daily.Sessions; sum != 2 {
		t.Fatalf("两日 sessions 之和 = %d, want 2（可相加）", sum)
	}

	// 反向对照：移除该跨天会话的 D 日事件后，D 不再计入该会话。
	onlyNext := []*model.StatEvent{evNext}
	resDReverse := buildStatDayAggregates(d, onlyNext, loc)
	if resDReverse.daily.Sessions != 0 || resDReverse.daily.Pv != 0 || resDReverse.daily.Events != 0 {
		t.Fatalf("反向对照 D = %+v, want 全 0（没有 D 日事件就不应计入该会话）", resDReverse.daily)
	}
	if len(resDReverse.pageRows) != 0 {
		t.Fatalf("反向对照 D page rows = %+v, want 空", resDReverse.pageRows)
	}
	if resNextReverse := buildStatDayAggregates(nextDay, onlyNext, loc); resNextReverse.daily.Sessions != 1 {
		t.Fatalf("反向对照 D+1 sessions = %d, want 1（会话改归首事件日 D+1）", resNextReverse.daily.Sessions)
	}
}

func TestBuildStatDayAggregatesCampaignConversions(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	d := uint(20261226)
	dayStart, _ := StatDayTime(d, loc)
	base := dayStart.Add(10 * time.Hour)

	// s1：落地 pageview 带 google/spring，同会话两次 generate_lead（自身无 UTM）=> conversions=1。
	land1 := rollupTestEvent(1, d, base, StatEventPageView, "s1", "v1", "/land1")
	land1.Channel = "campaign"
	land1.Platform = "google"
	land1.UtmSource = "google"
	land1.UtmMedium = "cpc"
	land1.UtmCampaign = "spring"
	lead1a := rollupTestEvent(2, d, base.Add(time.Minute), "generate_lead", "s1", "v1", "/thanks")
	lead1b := rollupTestEvent(3, d, base.Add(2*time.Minute), "generate_lead", "s1", "v1", "/thanks")

	// s2：落地 pageview 带 bing/winter，form_submit 自身无 UTM => 归到 winter，conversions=1。
	land2 := rollupTestEvent(4, d, base.Add(5*time.Minute), StatEventPageView, "s2", "v2", "/land2")
	land2.Channel = "campaign"
	land2.UtmSource = "bing"
	land2.UtmCampaign = "winter"
	lead2 := rollupTestEvent(5, d, base.Add(6*time.Minute), "form_submit", "s2", "v2", "/thanks")

	// s3：无任何 campaign 触点 => 转化不计入任何活动行。
	direct := rollupTestEvent(6, d, base.Add(10*time.Minute), StatEventPageView, "s3", "v3", "/direct")
	lead3 := rollupTestEvent(7, d, base.Add(11*time.Minute), "generate_lead", "s3", "v3", "/thanks")

	events := []*model.StatEvent{land1, lead1a, lead1b, land2, lead2, direct, lead3}
	res := buildStatDayAggregates(d, events, loc)

	if len(res.campRows) != 2 {
		t.Fatalf("campaign rows = %d (%+v), want 2（无触点会话不计入）", len(res.campRows), res.campRows)
	}
	byCampaign := map[string]model.StatCampaignDaily{}
	var totalConversions int64
	for _, row := range res.campRows {
		byCampaign[row.Campaign] = row
		totalConversions += row.Conversions
	}
	spring, ok := byCampaign["spring"]
	if !ok {
		t.Fatalf("缺少 spring 活动行: %+v", res.campRows)
	}
	if spring.Conversions != 1 {
		t.Fatalf("spring conversions = %d, want 1（同会话两次 generate_lead 去重）", spring.Conversions)
	}
	if spring.Pv != 1 || spring.Sessions != 1 || spring.Visitors != 1 {
		t.Fatalf("spring pv/sessions/visitors = %d/%d/%d, want 1/1/1", spring.Pv, spring.Sessions, spring.Visitors)
	}
	winter, ok := byCampaign["winter"]
	if !ok {
		t.Fatalf("缺少 winter 活动行: %+v", res.campRows)
	}
	if winter.Conversions != 1 {
		t.Fatalf("winter conversions = %d, want 1（从落地 pageview 继承 campaign）", winter.Conversions)
	}
	if totalConversions != 2 {
		t.Fatalf("总 conversions = %d, want 2（两个会话各一次）", totalConversions)
	}
	if res.daily.Pv != 3 || res.daily.Sessions != 3 {
		t.Fatalf("daily pv/sessions = %d/%d, want 3/3", res.daily.Pv, res.daily.Sessions)
	}
}

func TestBuildStatDayAggregatesDeterministic(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	d := uint(20261226)
	next := uint(20261227)
	dayStart, _ := StatDayTime(d, loc)
	nextStart := dayStart.AddDate(0, 0, 1)

	land := rollupTestEvent(1, d, dayStart.Add(23*time.Hour+40*time.Minute), StatEventPageView, "s1", "v1", "/a")
	land.UtmSource = "google"
	land.UtmCampaign = "spring"
	lead := rollupTestEvent(2, d, dayStart.Add(23*time.Hour+50*time.Minute), "form_submit", "s1", "v1", "/a")
	leave := rollupTestEvent(3, d, dayStart.Add(23*time.Hour+55*time.Minute), StatEventPageLeave, "s1", "v1", "/a")
	cont := rollupTestEvent(4, next, nextStart.Add(5*time.Minute), StatEventPageView, "s1", "v1", "/b")
	// 打乱输入顺序，函数内部按 event_at, id 稳定排序。
	events := []*model.StatEvent{cont, leave, lead, land}

	first := buildStatDayAggregates(d, events, loc)
	second := buildStatDayAggregates(d, events, loc)
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("纯聚合两次结果不一致:\nfirst=%+v\nsecond=%+v", first, second)
	}
	// UpdatedTime 必须留 0，避免时间流逝导致幂等对比失败。
	if first.daily.UpdatedTime != 0 {
		t.Fatalf("daily UpdatedTime = %d, want 0", first.daily.UpdatedTime)
	}
	for _, row := range first.pageRows {
		if row.UpdatedTime != 0 {
			t.Fatalf("page row UpdatedTime = %d, want 0", row.UpdatedTime)
		}
	}
	// 同一会话首次事件 23:40、最后事件次日 00:05 = 25 分钟 = 1500s（未超上限）。
	if first.daily.DurationSum != 1500 {
		t.Fatalf("duration = %d, want 1500", first.daily.DurationSum)
	}
}

func TestBuildStatDayAggregatesDurationAndBounce(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	d := uint(20261226)
	dayStart, _ := StatDayTime(d, loc)
	base := dayStart.Add(10 * time.Hour)

	// s1：pageview + pageleave 同一秒 => 时长 0，仍算跳出（pageleave 不计业务事件）。
	s1PV := rollupTestEvent(1, d, base, StatEventPageView, "s1", "v1", "/a")
	s1Leave := rollupTestEvent(2, d, base, StatEventPageLeave, "s1", "v1", "/a")
	// s2：pageview + 1 小时后 pageleave => 时长截断到 1800s，仅 1 次 pageview 仍算跳出。
	s2PV := rollupTestEvent(3, d, base, StatEventPageView, "s2", "v2", "/b")
	s2Leave := rollupTestEvent(4, d, base.Add(time.Hour), StatEventPageLeave, "s2", "v2", "/b")
	// s3：仅 1 个 pageview => 时长 0，跳出。
	s3PV := rollupTestEvent(5, d, base, StatEventPageView, "s3", "v3", "/c")
	// s4：pageview + 10 秒后业务事件 => 时长 10，不算跳出。
	s4PV := rollupTestEvent(6, d, base, StatEventPageView, "s4", "v4", "/d")
	s4Event := rollupTestEvent(7, d, base.Add(10*time.Second), "download", "s4", "v4", "/d")

	res := buildStatDayAggregates(d, []*model.StatEvent{s1PV, s1Leave, s2PV, s2Leave, s3PV, s4PV, s4Event}, loc)
	if res.daily.Pv != 4 || res.daily.Sessions != 4 {
		t.Fatalf("daily pv/sessions = %d/%d, want 4/4", res.daily.Pv, res.daily.Sessions)
	}
	if res.daily.Bounces != 3 {
		t.Fatalf("daily bounces = %d, want 3（s1/s2/s3 跳出，s4 有业务事件不跳出）", res.daily.Bounces)
	}
	if res.daily.DurationSum != 1810 {
		t.Fatalf("daily duration = %d, want 1810 (0 + 1800 + 0 + 10)", res.daily.DurationSum)
	}
	pageA := rollupTestFindPage(res.pageRows, "/a")
	if pageA == nil || pageA.Bounces != 1 || pageA.DurationSum != 0 {
		t.Fatalf("/a = %+v, want bounces=1 duration_sum=0", pageA)
	}
	pageB := rollupTestFindPage(res.pageRows, "/b")
	if pageB == nil || pageB.Bounces != 1 || pageB.DurationSum != 1800 {
		t.Fatalf("/b = %+v, want bounces=1 duration_sum=1800（上限截断）", pageB)
	}
	pageC := rollupTestFindPage(res.pageRows, "/c")
	if pageC == nil || pageC.Bounces != 1 || pageC.DurationSum != 0 {
		t.Fatalf("/c = %+v, want bounces=1 duration_sum=0", pageC)
	}
	pageD := rollupTestFindPage(res.pageRows, "/d")
	if pageD == nil || pageD.Bounces != 0 || pageD.DurationSum != 10 {
		t.Fatalf("/d = %+v, want bounces=0 duration_sum=10", pageD)
	}
}

// ===== 迟到标记并发结构 =====

func TestStatMarkLateDayDedupAndCap(t *testing.T) {
	w := &Website{Id: 987654321}
	siteID := w.Id
	defer func() {
		statLateDayMu.Lock()
		delete(statLateDays, siteID)
		statLateDayMu.Unlock()
	}()

	w.MarkStatLateDay(0) // 忽略
	if got := statLateDaysSnapshot(siteID); len(got) != 0 {
		t.Fatalf("mark 0 should be ignored, got %v", got)
	}
	w.MarkStatLateDay(20261220)
	w.MarkStatLateDay(20261221)
	w.MarkStatLateDay(20261220) // 重复标记只保留一份
	got := statLateDaysSnapshot(siteID)
	if len(got) != 2 {
		t.Fatalf("snapshot = %v, want 2 entries", got)
	}
	clearStatLateDay(siteID, 20261221)
	if got = statLateDaysSnapshot(siteID); !reflect.DeepEqual(got, []uint{20261220}) {
		t.Fatalf("after clear = %v, want [20261220]", got)
	}
	clearStatLateDay(siteID, 20261220)
	if got = statLateDaysSnapshot(siteID); len(got) != 0 {
		t.Fatalf("after clear all = %v, want empty", got)
	}

	// 容量保护：最多保留最近 statLateDayCap 个。
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var marked []uint
	for i := 0; i < statLateDayCap+16; i++ {
		day := StatDayKey(base.AddDate(0, 0, i), time.UTC)
		marked = append(marked, day)
		w.MarkStatLateDay(day)
	}
	got = statLateDaysSnapshot(siteID)
	if len(got) != statLateDayCap {
		t.Fatalf("snapshot len = %d, want cap %d", len(got), statLateDayCap)
	}
	kept := map[uint]bool{}
	for _, day := range got {
		kept[day] = true
	}
	for _, old := range marked[:16] {
		if kept[old] {
			t.Fatalf("old marked day %d should be evicted", old)
		}
	}
	if !kept[marked[len(marked)-1]] {
		t.Fatalf("latest marked day %d should be kept", marked[len(marked)-1])
	}
}

// ===== AST 守卫：报表读取路径不得整段重算 =====

type statFnCallCounts struct {
	found       bool
	rollupCalls int
	refreshCall int
}

func statInspectFunctionCalls(t *testing.T, src, funcName string) statFnCallCounts {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "statisticsRollup.go", src, 0)
	if err != nil {
		t.Fatalf("parse source: %v", err)
	}
	var counts statFnCallCounts
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil || fn.Recv == nil || fn.Name.Name != funcName {
			continue
		}
		counts.found = true
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "RollupStatRange", "RollupStatDays", "rollupStatDaysInternal", "rollupStatDay":
				counts.rollupCalls++
			case "refreshStatRecentRollups":
				counts.refreshCall++
			}
			return true
		})
	}
	return counts
}

// TestStatReportsReadAggregatesOnly 守住方案 §3「读路径只读聚合」：
// 报表查询函数不得在请求内触发任何原始事件重算（rollup* / RollupStat*）。
func TestStatReportsReadAggregatesOnly(t *testing.T) {
	raw, err := os.ReadFile("statisticsRollup.go")
	if err != nil {
		t.Fatalf("read statisticsRollup.go: %v", err)
	}
	src := string(raw)

	targets := []string{
		"GetStatOverview",
		"GetStatPageReport",
		"GetStatSourceReport",
		"GetStatCampaignReport",
		"GetStatRealtimeReport",
	}
	for _, name := range targets {
		counts := statInspectFunctionCalls(t, src, name)
		if !counts.found {
			t.Errorf("未在 statisticsRollup.go 找到报表函数 %s（锚点失效）", name)
			continue
		}
		if counts.rollupCalls != 0 {
			t.Errorf("%s 是报表读路径，不得触发原始事件重算，实得 %d 次 rollup 调用", name, counts.rollupCalls)
		}
		if counts.refreshCall != 0 {
			t.Errorf("%s 是报表读路径，不得调用 refreshStatRecentRollups，实得 %d 次", name, counts.refreshCall)
		}
	}
	if strings.Contains(src, "refreshStatRecentRollups") {
		t.Errorf("refreshStatRecentRollups 已移除，不应再出现在 statisticsRollup.go（避免报表请求内同步重算）")
	}

	// 反向对照：同一套 AST 检查必须能抓出违规调用（证明守门测试不是空转）。
	badReport := "package provider\ntype fakeSite struct{}\nfunc (w *fakeSite) GetStatPageReport() { _ = w.rollupStatDaysInternal(nil, nil) }\n"
	if got := statInspectFunctionCalls(t, badReport, "GetStatPageReport"); !got.found || got.rollupCalls != 1 {
		t.Fatalf("AST 守卫应抓出 rollupStatDaysInternal 调用，实得 %+v", got)
	}
	badRefresh := "package provider\ntype fakeSite struct{}\nfunc (w *fakeSite) GetStatOverview() { w.refreshStatRecentRollups(1, 2) }\n"
	if got := statInspectFunctionCalls(t, badRefresh, "GetStatOverview"); !got.found || got.refreshCall != 1 {
		t.Fatalf("AST 守卫应抓出 refreshStatRecentRollups 调用，实得 %+v", got)
	}
	if got := statInspectFunctionCalls(t, "package provider\n", "GetStatOverview"); got.found {
		t.Fatalf("锚点失效时 found 应为 false，实得 %+v", got)
	}
}

func TestStatPageRowFromAggUsesSessionDenominators(t *testing.T) {
	// 一个会话落地 /a 停留 60s 并看了 4 个页面：bounces/entries=1/1，duration/exits=60/1。
	row := statPageRowFromAgg(statPageAggRow{
		UrlKey: "/a", UrlPath: "/a", Pv: 4, Visitors: 1,
		Entries: 1, Exits: 1, Bounces: 1, DurationSum: 60,
	})
	if row.BounceRate != 1 || row.AvgDuration != 60 {
		t.Fatalf("单会话 4 PV 的页面行 = bounce_rate %.2f avg_duration %.2f, want 1 / 60", row.BounceRate, row.AvgDuration)
	}
	// 两个会话共 10 PV：1 个跳出、时长合计 100s => 跳出率 1/2，平均 100/2。
	row = statPageRowFromAgg(statPageAggRow{
		UrlKey: "/b", UrlPath: "/b", Pv: 10, Visitors: 2,
		Entries: 2, Exits: 2, Bounces: 1, DurationSum: 100,
	})
	if row.BounceRate != 0.5 || row.AvgDuration != 50 {
		t.Fatalf("两会话 10 PV 的页面行 = bounce_rate %.2f avg_duration %.2f, want 0.5 / 50", row.BounceRate, row.AvgDuration)
	}
	// 分母为 0 时返回 0，不产生 NaN/Inf。
	row = statPageRowFromAgg(statPageAggRow{UrlKey: "/c", UrlPath: "/c", Pv: 2})
	if row.BounceRate != 0 || row.AvgDuration != 0 {
		t.Fatalf("零会话分母应返回 0，实得 %.2f / %.2f", row.BounceRate, row.AvgDuration)
	}
}

func TestBuildStatDayAggregatesIgnoresPageLeaveOnlySession(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	d := uint(20261226)
	dayStart, _ := StatDayTime(d, loc)
	base := dayStart.Add(10 * time.Hour)

	// 无 Cookie 口径超窗/跨零点切出的 pageleave-only 会话：不得计入 sessions/bounces。
	leaveOnly := rollupTestEvent(1, d, base, StatEventPageLeave, "lx", "vx", "/a")
	// 正常会话作为对照：pageview + pageleave 同一会话。
	pv := rollupTestEvent(2, d, base, StatEventPageView, "s1", "v1", "/a")
	leave := rollupTestEvent(3, d, base.Add(20*time.Second), StatEventPageLeave, "s1", "v1", "/a")

	res := buildStatDayAggregates(d, []*model.StatEvent{leaveOnly, pv, leave}, loc)
	if res.daily.Pv != 1 || res.daily.Sessions != 1 || res.daily.Bounces != 1 {
		t.Fatalf("daily pv/sessions/bounces = %d/%d/%d, want 1/1/1（pageleave-only 会话不计入）",
			res.daily.Pv, res.daily.Sessions, res.daily.Bounces)
	}
	if res.daily.DurationSum != 20 {
		t.Fatalf("daily duration = %d, want 20", res.daily.DurationSum)
	}

	// 只有 pageleave 时整天 sessions 必须为 0。
	leaves := buildStatDayAggregates(d, []*model.StatEvent{leaveOnly}, loc)
	if leaves.daily == nil {
		t.Fatalf("仅 pageleave 也应产出 daily 行（全部指标为 0）")
	}
	if leaves.daily.Sessions != 0 || leaves.daily.Pv != 0 || leaves.daily.Bounces != 0 {
		t.Fatalf("仅 pageleave 时 sessions/pv/bounces = %d/%d/%d, want 0/0/0",
			leaves.daily.Sessions, leaves.daily.Pv, leaves.daily.Bounces)
	}
}

// ===== 维度扩展：设备 / 地域 / 事件明细 / 转化目标 =====

func rollupTestFindDevice(rows []model.StatDeviceDaily, device, browser, os string) *model.StatDeviceDaily {
	for i := range rows {
		if rows[i].Device == device && rows[i].Browser == browser && rows[i].Os == os {
			return &rows[i]
		}
	}
	return nil
}

func rollupTestFindGeo(rows []model.StatGeoDaily, country, region, city string) *model.StatGeoDaily {
	for i := range rows {
		if rows[i].Country == country && rows[i].Region == region && rows[i].City == city {
			return &rows[i]
		}
	}
	return nil
}

func rollupTestFindEventDim(rows []model.StatEventDaily, eventName, urlKey string) *model.StatEventDaily {
	for i := range rows {
		if rows[i].EventName == eventName && rows[i].UrlKey == urlKey {
			return &rows[i]
		}
	}
	return nil
}

func rollupTestFindGoal(rows []model.StatGoalDaily, goalID uint) *model.StatGoalDaily {
	for i := range rows {
		if rows[i].GoalId == goalID {
			return &rows[i]
		}
	}
	return nil
}

func TestBuildStatDayAggregatesDeviceGeoEvent(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	d := uint(20261226)
	nextDay := uint(20261227)
	prevDay := uint(20261225)
	dayStart, ok := StatDayTime(d, loc)
	if !ok {
		t.Fatalf("invalid day key")
	}
	nextStart, _ := StatDayTime(nextDay, loc)
	base := dayStart.Add(10 * time.Hour)

	// 同一访客 v1 两次 pageview（同设备同地域）；不同访客的设备/地域；空维度 pageview。
	pv1 := rollupTestEvent(1, d, base, StatEventPageView, "s1", "v1", "/a")
	pv1.Device, pv1.Browser, pv1.Os = "desktop", "Chrome", "Windows"
	pv1.Country, pv1.Region, pv1.City = "中国", "广东省", "深圳市"

	pv2 := rollupTestEvent(2, d, base.Add(20*time.Second), StatEventPageView, "s1", "v1", "/a")
	pv2.Device, pv2.Browser, pv2.Os = "desktop", "Chrome", "Windows"
	pv2.Country, pv2.Region, pv2.City = "中国", "广东省", "深圳市"

	pv3 := rollupTestEvent(3, d, base.Add(40*time.Second), StatEventPageView, "s2", "v2", "/b")
	pv3.Device, pv3.Browser, pv3.Os = "mobile", "Safari", "iOS"
	pv3.Country, pv3.Region, pv3.City = "美国", "加利福尼亚州", "圣何塞"

	// 会话 s3/v3：设备同 pv3，地域为空（GeoIP 缺失时只有部分维度为空）。
	pv4 := rollupTestEvent(4, d, base.Add(60*time.Second), StatEventPageView, "s3", "v3", "/b")
	pv4.Device, pv4.Browser, pv4.Os = "mobile", "Safari", "iOS"

	// 无任何维度信息的 pageview：空串分组照实保留一行。
	pv5 := rollupTestEvent(5, d, base.Add(80*time.Second), StatEventPageView, "s4", "v4", "/c")

	// 同 (event_name, url_key) 的事件聚合：EventValue 数字 / 非数字 / 带空格 / 负数。
	lead1 := rollupTestEvent(6, d, base.Add(100*time.Second), "generate_lead", "s2", "v2", "/b")
	lead1.Device, lead1.Browser, lead1.Os = "mobile", "Safari", "iOS"
	lead1.EventValue = "12"

	lead2 := rollupTestEvent(7, d, base.Add(120*time.Second), "generate_lead", "s3", "v3", "/b")
	lead2.EventValue = "abc" // 非数字按 0

	signup1 := rollupTestEvent(8, d, base.Add(140*time.Second), "signup", "s4", "v4", "/c")
	signup1.EventValue = " 8 " // 带空格整数 → 8

	signup2 := rollupTestEvent(9, d, base.Add(160*time.Second), "signup", "s1", "v1", "/c")
	signup2.EventValue = "-3" // 负数 → -3

	// 跨天窗口事件：次日 00:10 的 pageview/事件、前日 23:55 的事件都不得进入维度聚合。
	nextPV := rollupTestEvent(10, nextDay, nextStart.Add(10*time.Minute), StatEventPageView, "s1", "v1", "/next")
	nextPV.Device, nextPV.Browser, nextPV.Os = "tablet", "Firefox", "Android"
	nextPV.Country, nextPV.Region, nextPV.City = "日本", "东京都", "东京"
	nextLead := rollupTestEvent(11, nextDay, nextStart.Add(12*time.Minute), "generate_lead", "s1", "v1", "/next")
	nextLead.EventValue = "100"
	prev := rollupTestEvent(12, prevDay, dayStart.Add(-5*time.Minute), StatEventPageView, "s9", "v9", "/prev")
	prev.Device, prev.Browser, prev.Os = "tablet", "Firefox", "Android"
	prev.Country, prev.Region, prev.City = "法国", "法兰西岛", "巴黎"

	events := []*model.StatEvent{pv1, pv2, pv3, pv4, pv5, lead1, lead2, signup1, signup2, nextPV, nextLead, prev}
	res := buildStatDayAggregates(d, events, loc)

	// own-day 事件数：pv1..pv5 + lead1/2 + signup1/2 = 9；PV 只算 5 个 pageview。
	if res.daily.Events != 9 || res.daily.Pv != 5 {
		t.Fatalf("daily events/pv = %d/%d, want 9/5", res.daily.Events, res.daily.Pv)
	}
	if res.daily.Visitors != 4 || res.daily.Sessions != 4 {
		t.Fatalf("daily visitors/sessions = %d/%d, want 4/4", res.daily.Visitors, res.daily.Sessions)
	}

	// 设备：3 行（空、desktop/Chrome/Windows、mobile/Safari/iOS），按 (device,browser,os) 升序。
	if len(res.deviceRows) != 3 {
		t.Fatalf("device rows = %d, want 3: %+v", len(res.deviceRows), res.deviceRows)
	}
	for _, r := range res.deviceRows {
		if r.DayKey != d {
			t.Fatalf("device row day_key = %d, want %d", r.DayKey, d)
		}
	}
	if res.deviceRows[0].Device != "" || res.deviceRows[1].Device != "desktop" || res.deviceRows[2].Device != "mobile" {
		t.Fatalf("device rows 排序不符: %+v", res.deviceRows)
	}
	emptyDev := rollupTestFindDevice(res.deviceRows, "", "", "")
	if emptyDev == nil || emptyDev.Pv != 1 || emptyDev.Visitors != 1 {
		t.Fatalf("空设备行 = %+v, want pv=1 visitors=1", emptyDev)
	}
	desktop := rollupTestFindDevice(res.deviceRows, "desktop", "Chrome", "Windows")
	if desktop == nil || desktop.Pv != 2 || desktop.Visitors != 1 {
		t.Fatalf("desktop 行 = %+v, want pv=2 visitors=1（同访客去重）", desktop)
	}
	mobile := rollupTestFindDevice(res.deviceRows, "mobile", "Safari", "iOS")
	if mobile == nil || mobile.Pv != 2 || mobile.Visitors != 2 {
		t.Fatalf("mobile 行 = %+v, want pv=2 visitors=2", mobile)
	}
	if rollupTestFindDevice(res.deviceRows, "tablet", "Firefox", "Android") != nil {
		t.Fatalf("跨天事件设备 tablet 不应计入 deviceRows: %+v", res.deviceRows)
	}

	// 地域：3 行（空、中国/广东省/深圳市、美国/加利福尼亚州/圣何塞），按 (country,region,city) 升序。
	if len(res.geoRows) != 3 {
		t.Fatalf("geo rows = %d, want 3: %+v", len(res.geoRows), res.geoRows)
	}
	for _, r := range res.geoRows {
		if r.DayKey != d {
			t.Fatalf("geo row day_key = %d, want %d", r.DayKey, d)
		}
	}
	if res.geoRows[0].Country != "" || res.geoRows[1].Country != "中国" || res.geoRows[2].Country != "美国" {
		t.Fatalf("geo rows 排序不符: %+v", res.geoRows)
	}
	// 空地域行含 pv4（v3，设备有值但 GeoIP 缺失）与 pv5（v4，全空维度）。
	emptyGeo := rollupTestFindGeo(res.geoRows, "", "", "")
	if emptyGeo == nil || emptyGeo.Pv != 2 || emptyGeo.Visitors != 2 {
		t.Fatalf("空地域行 = %+v, want pv=2 visitors=2", emptyGeo)
	}
	cn := rollupTestFindGeo(res.geoRows, "中国", "广东省", "深圳市")
	if cn == nil || cn.Pv != 2 || cn.Visitors != 1 {
		t.Fatalf("中国地域行 = %+v, want pv=2 visitors=1", cn)
	}
	us := rollupTestFindGeo(res.geoRows, "美国", "加利福尼亚州", "圣何塞")
	if us == nil || us.Pv != 1 || us.Visitors != 1 {
		t.Fatalf("美国地域行 = %+v, want pv=1 visitors=1（仅 pv3；pv4 地域为空）", us)
	}
	if rollupTestFindGeo(res.geoRows, "日本", "", "") != nil || rollupTestFindGeo(res.geoRows, "法国", "", "") != nil {
		t.Fatalf("跨天事件地域不应计入 geoRows: %+v", res.geoRows)
	}

	// 事件明细：5 行 (event_name,url_key)：generate_lead/b、pageview/a、pageview/b、pageview/c、signup/c。
	if len(res.eventRows) != 5 {
		t.Fatalf("event rows = %d, want 5: %+v", len(res.eventRows), res.eventRows)
	}
	for _, r := range res.eventRows {
		if r.DayKey != d {
			t.Fatalf("event row day_key = %d, want %d", r.DayKey, d)
		}
	}
	if res.eventRows[0].EventName != "generate_lead" || res.eventRows[0].UrlKey != "/b" ||
		res.eventRows[1].EventName != "pageview" || res.eventRows[1].UrlKey != "/a" ||
		res.eventRows[2].EventName != "pageview" || res.eventRows[2].UrlKey != "/b" ||
		res.eventRows[3].EventName != "pageview" || res.eventRows[3].UrlKey != "/c" ||
		res.eventRows[4].EventName != "signup" || res.eventRows[4].UrlKey != "/c" {
		t.Fatalf("event rows 排序不符: %+v", res.eventRows)
	}
	gl := rollupTestFindEventDim(res.eventRows, "generate_lead", "/b")
	if gl == nil || gl.Count != 2 || gl.Visitors != 2 || gl.ValueSum != 12 {
		t.Fatalf("generate_lead/b = %+v, want count=2 visitors=2 value_sum=12（12 + 非数字 0）", gl)
	}
	pgA := rollupTestFindEventDim(res.eventRows, "pageview", "/a")
	if pgA == nil || pgA.Count != 2 || pgA.Visitors != 1 || pgA.ValueSum != 0 {
		t.Fatalf("pageview/a = %+v, want count=2 visitors=1 value_sum=0", pgA)
	}
	pgB := rollupTestFindEventDim(res.eventRows, "pageview", "/b")
	if pgB == nil || pgB.Count != 2 || pgB.Visitors != 2 || pgB.ValueSum != 0 {
		t.Fatalf("pageview/b = %+v, want count=2 visitors=2 value_sum=0", pgB)
	}
	signup := rollupTestFindEventDim(res.eventRows, "signup", "/c")
	if signup == nil || signup.Count != 2 || signup.Visitors != 2 || signup.ValueSum != 5 {
		t.Fatalf("signup/c = %+v, want count=2 visitors=2 value_sum=5（8 + -3）", signup)
	}
	if rollupTestFindEventDim(res.eventRows, "generate_lead", "/next") != nil {
		t.Fatalf("次日 generate_lead 不应计入 eventRows: %+v", res.eventRows)
	}
	if rollupTestFindEventDim(res.eventRows, "pageview", "/prev") != nil {
		t.Fatalf("前日 pageview 不应计入 eventRows: %+v", res.eventRows)
	}
	if len(res.goalRows) != 0 {
		t.Fatalf("未传 goals 时 goalRows 应为空: %+v", res.goalRows)
	}

	// 无 pageview 的日期：设备/地域为空切片（非 nil），事件明细仍统计；未传 goals 时目标为空切片。
	onlyCustom := rollupTestEvent(20, d, base, "generate_lead", "s1", "v1", "/a")
	onlyCustom.EventValue = "6"
	noPV := buildStatDayAggregates(d, []*model.StatEvent{onlyCustom}, loc)
	if noPV.deviceRows == nil || len(noPV.deviceRows) != 0 {
		t.Fatalf("无 pageview 时 deviceRows = %#v, want 空切片", noPV.deviceRows)
	}
	if noPV.geoRows == nil || len(noPV.geoRows) != 0 {
		t.Fatalf("无 pageview 时 geoRows = %#v, want 空切片", noPV.geoRows)
	}
	if noPV.eventRows == nil || len(noPV.eventRows) != 1 || noPV.eventRows[0].Count != 1 || noPV.eventRows[0].ValueSum != 6 {
		t.Fatalf("无 pageview 时 eventRows = %#v, want 1 行 count=1 value_sum=6", noPV.eventRows)
	}
	if noPV.goalRows == nil || len(noPV.goalRows) != 0 {
		t.Fatalf("未传 goals 时 goalRows = %#v, want 空切片", noPV.goalRows)
	}
}

func TestBuildStatDayAggregatesGoals(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	d := uint(20261226)
	nextDay := uint(20261227)
	prevDay := uint(20261225)
	dayStart, ok := StatDayTime(d, loc)
	if !ok {
		t.Fatalf("invalid day key")
	}
	nextStart, _ := StatDayTime(nextDay, loc)
	base := dayStart.Add(10 * time.Hour)

	goals := []model.StatGoal{
		{Id: 1, Name: "提交线索", MatchType: statGoalMatchEvent, Pattern: "generate_lead", Value: 50, Active: true},
		{Id: 2, Name: "定价页访问", MatchType: statGoalMatchURL, Pattern: "/pricing*", Value: 10, Active: true},
		{Id: 3, Name: "博客浏览", MatchType: statGoalMatchPageviewEvent, Pattern: "/blog/*", Value: 0, Active: true},
		{Id: 4, Name: "停用同规则", MatchType: statGoalMatchEvent, Pattern: "generate_lead", Value: 100, Active: false},
		{Id: 5, Name: "从未命中", MatchType: statGoalMatchEvent, Pattern: "never_fired", Value: 1, Active: true},
		{Id: 6, Name: "非法类型", MatchType: "bogus", Pattern: "generate_lead", Value: 1, Active: true},
		{Id: 7, Name: "空规则", MatchType: statGoalMatchEvent, Pattern: "   ", Value: 1, Active: true},
	}

	// g1：会话 s1 命中 1 次、会话 s2 命中 2 次（同会话只计 1 次达成）；
	// g2：会话 s1 内命中 /pricing 与 /pricing/enterprise 多次，仍只计 1 次达成；
	// g3：只认 pageview 且路径命中 /blog/*，自定义事件即便路径相同也不命中。
	p1 := rollupTestEvent(1, d, base, "generate_lead", "s1", "v1", "/pricing")
	p2 := rollupTestEvent(2, d, base.Add(10*time.Second), StatEventPageView, "s1", "v1", "/pricing")
	p3 := rollupTestEvent(3, d, base.Add(20*time.Second), StatEventPageView, "s1", "v1", "/pricing/enterprise")
	p4 := rollupTestEvent(4, d, base.Add(30*time.Second), "generate_lead", "s2", "v2", "/thank-you")
	p5 := rollupTestEvent(5, d, base.Add(40*time.Second), "generate_lead", "s2", "v2", "/thank-you")
	p6 := rollupTestEvent(6, d, base.Add(50*time.Second), "generate_lead_extra", "s2", "v2", "/thank-you")
	p7 := rollupTestEvent(7, d, base.Add(60*time.Second), StatEventPageView, "s3", "v3", "/blog/post-1")
	p8 := rollupTestEvent(8, d, base.Add(70*time.Second), StatEventPageView, "s3", "v3", "/blog/post-2")
	p9 := rollupTestEvent(9, d, base.Add(80*time.Second), "custom_view", "s4", "v4", "/blog/post-3")
	p10 := rollupTestEvent(10, d, base.Add(90*time.Second), StatEventPageView, "s4", "v4", "/blog/post-3")
	p11 := rollupTestEvent(11, d, base.Add(100*time.Second), StatEventPageView, "s5", "v5", "/other")

	// 跨天窗口：次日 00:05 的 pageview + generate_lead、前日 23:55 的 pageview 均不得计入目标达成。
	pNextPV := rollupTestEvent(12, nextDay, nextStart.Add(5*time.Minute), StatEventPageView, "s6", "v6", "/pricing")
	pNextLead := rollupTestEvent(13, nextDay, nextStart.Add(6*time.Minute), "generate_lead", "s6", "v6", "/pricing")
	pPrev := rollupTestEvent(14, prevDay, dayStart.Add(-5*time.Minute), StatEventPageView, "s7", "v7", "/pricing")

	events := []*model.StatEvent{p1, p2, p3, p4, p5, p6, p7, p8, p9, p10, p11, pNextPV, pNextLead, pPrev}
	res := buildStatDayAggregatesWithGoals(d, events, loc, goals)

	if len(res.goalRows) != 3 {
		t.Fatalf("goal rows = %d, want 3（仅启用且达成>0 的目标）: %+v", len(res.goalRows), res.goalRows)
	}
	for i, wantID := range []uint{1, 2, 3} {
		if res.goalRows[i].GoalId != wantID {
			t.Fatalf("goal rows[%d].goal_id = %d, want %d（按 goal_id 升序）", i, res.goalRows[i].GoalId, wantID)
		}
		if res.goalRows[i].DayKey != d {
			t.Fatalf("goal row day_key = %d, want %d", res.goalRows[i].DayKey, d)
		}
	}
	g1 := rollupTestFindGoal(res.goalRows, 1)
	if g1 == nil || g1.Conversions != 2 || g1.Visitors != 2 || g1.ValueSum != 100 {
		t.Fatalf("goal 1 = %+v, want conversions=2 visitors=2 value_sum=100（50*2）", g1)
	}
	g2 := rollupTestFindGoal(res.goalRows, 2)
	if g2 == nil || g2.Conversions != 1 || g2.Visitors != 1 || g2.ValueSum != 10 {
		t.Fatalf("goal 2 = %+v, want conversions=1 visitors=1 value_sum=10（10*1）", g2)
	}
	g3 := rollupTestFindGoal(res.goalRows, 3)
	if g3 == nil || g3.Conversions != 2 || g3.Visitors != 2 || g3.ValueSum != 0 {
		t.Fatalf("goal 3 = %+v, want conversions=2 visitors=2 value_sum=0（0*2）", g3)
	}
	for _, id := range []uint{4, 5, 6, 7} {
		if rollupTestFindGoal(res.goalRows, id) != nil {
			t.Fatalf("goal %d 不应产出达成行: %+v", id, res.goalRows)
		}
	}

	t.Run("空 goals 与未传 goals", func(t *testing.T) {
		if got := buildStatDayAggregates(d, events, loc); got.goalRows == nil || len(got.goalRows) != 0 {
			t.Fatalf("buildStatDayAggregates 应返回空切片 goalRows: %#v", got.goalRows)
		}
		if got := buildStatDayAggregatesWithGoals(d, events, loc, nil); got.goalRows == nil || len(got.goalRows) != 0 {
			t.Fatalf("nil goals 应返回空切片 goalRows: %#v", got.goalRows)
		}
		if got := buildStatDayAggregatesWithGoals(d, events, loc, []model.StatGoal{}); got.goalRows == nil || len(got.goalRows) != 0 {
			t.Fatalf("空 goals 应返回空切片 goalRows: %#v", got.goalRows)
		}
	})

	t.Run("自定义事件不依赖 pageview 也可达成目标", func(t *testing.T) {
		ev := rollupTestEvent(30, d, base, "generate_lead", "s1", "v1", "/x")
		onlyLead := []model.StatGoal{{Id: 9, Name: "线索", MatchType: statGoalMatchEvent, Pattern: "generate_lead", Value: 25, Active: true}}
		got := buildStatDayAggregatesWithGoals(d, []*model.StatEvent{ev}, loc, onlyLead)
		if len(got.deviceRows) != 0 || len(got.geoRows) != 0 {
			t.Fatalf("无 pageview 时设备/地域应为空: device=%d geo=%d", len(got.deviceRows), len(got.geoRows))
		}
		g := rollupTestFindGoal(got.goalRows, 9)
		if g == nil || g.Conversions != 1 || g.Visitors != 1 || g.ValueSum != 25 {
			t.Fatalf("goal 9 = %+v, want conversions=1 visitors=1 value_sum=25", g)
		}
	})

	t.Run("目标按会话去重 conversions、按访客去重 visitors、value_sum=Value*conversions", func(t *testing.T) {
		// 同一访客不同会话各达成一次：conversions=2，visitors=1，value_sum=7*2。
		a := rollupTestEvent(40, d, base, "signup", "sess-a", "same-visitor", "/reg")
		b := rollupTestEvent(41, d, base.Add(10*time.Second), "signup", "sess-b", "same-visitor", "/reg")
		gs := []model.StatGoal{{Id: 11, Name: "注册", MatchType: statGoalMatchEvent, Pattern: "signup", Value: 7, Active: true}}
		got := buildStatDayAggregatesWithGoals(d, []*model.StatEvent{a, b}, loc, gs)
		g := rollupTestFindGoal(got.goalRows, 11)
		if g == nil || g.Conversions != 2 || g.Visitors != 1 || g.ValueSum != 14 {
			t.Fatalf("goal 11 = %+v, want conversions=2 visitors=1 value_sum=14", g)
		}
	})

	t.Run("负价值目标按 Value*conversions 汇总", func(t *testing.T) {
		a := rollupTestEvent(50, d, base, "refund", "sess-r", "vr", "/refund")
		gs := []model.StatGoal{{Id: 12, Name: "退款", MatchType: statGoalMatchEvent, Pattern: "refund", Value: -5, Active: true}}
		got := buildStatDayAggregatesWithGoals(d, []*model.StatEvent{a}, loc, gs)
		g := rollupTestFindGoal(got.goalRows, 12)
		if g == nil || g.Conversions != 1 || g.Visitors != 1 || g.ValueSum != -5 {
			t.Fatalf("goal 12 = %+v, want conversions=1 visitors=1 value_sum=-5", g)
		}
	})
}

// TestStatRollupSelectColumnsIncludeDimensionFields 守卫 rollup 列裁剪清单：
// 采样事件时漏选 device/browser/os/country/region/city/event_value 会让
// 设备/地域聚合退化成一行空串、事件价值恒 0，而纯函数单测（内存事件）抓不到。
func TestStatRollupSelectColumnsIncludeDimensionFields(t *testing.T) {
	cols := map[string]bool{}
	for _, c := range strings.Split(statRollupSelectColumns, ",") {
		cols[strings.TrimSpace(c)] = true
	}
	required := []string{
		"event_name", "event_value",
		"visitor_id", "visitor_hash", "session_id",
		"url_key", "url_path", "page_id", "channel", "referrer_host",
		"device", "browser", "os",
		"country", "region", "city",
		"utm_source", "utm_medium", "utm_campaign", "utm_content", "utm_term",
		"platform", "click_id", "ip", "is_new_visitor", "event_at", "day_key",
	}
	for _, col := range required {
		if !cols[col] {
			t.Errorf("statRollupSelectColumns 缺少列 %q（rollup 会静默丢维度数据）", col)
		}
	}
	// 反向对照：确保解析方式真的能读出列名，而不是因为字符串拼接方式变化而空转。
	if !cols["device"] || !cols["event_value"] || cols["not_a_column"] {
		t.Fatal("列名解析自检失败")
	}
}
