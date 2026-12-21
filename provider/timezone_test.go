package provider

import (
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
)

type timezoneStateSnapshot struct {
	local       *time.Location
	applied     string
	appliedFlag bool
	hooks       []func(string)
}

func snapshotTimezoneState() timezoneStateSnapshot {
	timezoneMu.RLock()
	defer timezoneMu.RUnlock()
	return timezoneStateSnapshot{
		local:       time.Local,
		applied:     appliedTimezone,
		appliedFlag: timezoneApplied,
		hooks:       append([]func(string){}, timezoneChangeHooks...),
	}
}

func restoreTimezoneState(s timezoneStateSnapshot) {
	timezoneMu.Lock()
	defer timezoneMu.Unlock()
	time.Local = s.local
	appliedTimezone = s.applied
	timezoneApplied = s.appliedFlag
	timezoneChangeHooks = s.hooks
}

// withTestTimezone 在测试内切换全局时区，并在结束时恢复原有 time.Local 与包级状态，
// 避免一个用例的 timezone 污染其它用例。
func withTestTimezone(t *testing.T, tz string) {
	t.Helper()
	snapshot := snapshotTimezoneState()
	t.Cleanup(func() { restoreTimezoneState(snapshot) })
	timezoneMu.Lock()
	appliedTimezone = DefaultTimezone
	timezoneApplied = false
	timezoneChangeHooks = nil
	timezoneMu.Unlock()
	if err := ApplyTimezone(tz); err != nil {
		t.Fatalf("ApplyTimezone(%q) 失败: %v", tz, err)
	}
}

func TestNormalizeTimezone(t *testing.T) {
	got, err := NormalizeTimezone(" Asia/Shanghai ")
	if err != nil || got != "Asia/Shanghai" {
		t.Fatalf("规范化结果不对: got=%q err=%v", got, err)
	}
	got, err = NormalizeTimezone("")
	if err != nil || got != DefaultTimezone {
		t.Fatalf("空值应回落默认时区: got=%q err=%v", got, err)
	}
	for _, bad := range []string{"Mars/Olympus", "Local", " Asia/Nowhere ", "Asia/Shanghai/../UTC"} {
		if _, err := NormalizeTimezone(bad); err == nil {
			t.Errorf("非法时区 %q 应被拒绝", bad)
		}
	}
}

func TestApplyTimezoneChangesGlobalClock(t *testing.T) {
	withTestTimezone(t, "Asia/Shanghai")
	// 2026-01-01 20:00 UTC：上海已是次日 04:00，UTC 还是当天 20:00。
	ts := time.Date(2026, 1, 1, 20, 0, 0, 0, time.UTC).Unix()
	if got := time.Unix(ts, 0).Format("2006-01-02 15:04"); got != "2026-01-02 04:00" {
		t.Fatalf("上海时区格式化不对: %s", got)
	}
	if CurrentTimezone() != "Asia/Shanghai" || CurrentTimezoneOffsetSeconds() != 8*3600 {
		t.Fatalf("当前时区状态不对: name=%q offset=%d", CurrentTimezone(), CurrentTimezoneOffsetSeconds())
	}

	if err := ApplyTimezone("UTC"); err != nil {
		t.Fatalf("ApplyTimezone(UTC) 失败: %v", err)
	}
	if got := time.Unix(ts, 0).Format("2006-01-02 15:04"); got != "2026-01-01 20:00" {
		t.Fatalf("切到 UTC 后格式化不对: %s", got)
	}
	if CurrentTimezoneOffsetSeconds() != 0 {
		t.Fatalf("UTC 偏移应为 0，实际 %d", CurrentTimezoneOffsetSeconds())
	}
}

func TestApplyTimezoneNotifiesHookOnlyWhenChanged(t *testing.T) {
	snapshot := snapshotTimezoneState()
	t.Cleanup(func() { restoreTimezoneState(snapshot) })

	var names []string
	timezoneMu.Lock()
	appliedTimezone = DefaultTimezone
	timezoneApplied = false
	timezoneChangeHooks = []func(string){func(name string) { names = append(names, name) }}
	timezoneMu.Unlock()

	if err := ApplyTimezone("Asia/Tokyo"); err != nil {
		t.Fatalf("ApplyTimezone(Asia/Tokyo) 失败: %v", err)
	}
	if err := ApplyTimezone("Asia/Tokyo"); err != nil {
		t.Fatalf("重复 ApplyTimezone(Asia/Tokyo) 失败: %v", err)
	}
	if err := ApplyTimezone("UTC"); err != nil {
		t.Fatalf("ApplyTimezone(UTC) 失败: %v", err)
	}
	if len(names) != 2 || names[0] != "Asia/Tokyo" || names[1] != "UTC" {
		t.Fatalf("变更回调触发次数/顺序不对: %v", names)
	}
}

func TestTimezoneDateSQLUsesConfiguredOffset(t *testing.T) {
	withTestTimezone(t, "Asia/Shanghai")
	got := TimezoneDateSQL("a.`created_time`", "%Y-%m")
	if !strings.Contains(got, "+ (28800)") {
		t.Fatalf("东八区偏移未写入 SQL: %s", got)
	}
	if strings.Contains(got, "FROM_UNIXTIME") {
		t.Fatalf("日期换算不应依赖 MySQL 会话时区: %s", got)
	}

	// Etc/GMT+5 在 IANA 命名里是 UTC-5，用于覆盖负偏移分支（无夏令时，结果稳定）。
	if err := ApplyTimezone("Etc/GMT+5"); err != nil {
		t.Fatalf("ApplyTimezone(Etc/GMT+5) 失败: %v", err)
	}
	got = TimezoneDateSQL("`created_time`", "%Y-%m-%d")
	if !strings.Contains(got, "+ (-18000)") {
		t.Fatalf("负偏移未写入 SQL: %s", got)
	}
	if CurrentTimezoneOffsetSeconds() != -5*3600 {
		t.Fatalf("Etc/GMT+5 偏移应为 -18000，实际 %d", CurrentTimezoneOffsetSeconds())
	}
}

func TestLoadSystemSettingTimezoneDefaultAndInvalidFallback(t *testing.T) {
	withTestTimezone(t, "Asia/Shanghai")

	w := &Website{Id: 1}
	w.LoadSystemSetting(`{"site_name":"demo"}`)
	if w.System.Timezone != DefaultTimezone {
		t.Fatalf("缺省 timezone 应回落默认值，实际 %q", w.System.Timezone)
	}
	if got := time.Now().Format("Z07:00"); got != "+08:00" {
		t.Fatalf("默认站点初始化未应用默认时区: %s", got)
	}

	// 库里的脏值不能让启动流程失败，也不能让全局停留在一个未定义时区。
	w.LoadSystemSetting(`{"timezone":"Mars/Olympus"}`)
	if w.System.Timezone != DefaultTimezone {
		t.Fatalf("非法时区应回落默认值，实际 %q", w.System.Timezone)
	}
	if CurrentTimezone() != DefaultTimezone {
		t.Fatalf("非法时区回落未应用: %q", CurrentTimezone())
	}

	w.LoadSystemSetting(`{"timezone":"Asia/Tokyo"}`)
	if w.System.Timezone != "Asia/Tokyo" || CurrentTimezone() != "Asia/Tokyo" {
		t.Fatalf("站点时区未加载生效: system=%q global=%q", w.System.Timezone, CurrentTimezone())
	}
}

func TestLoadSystemSettingNonDefaultSiteDoesNotOverrideGlobal(t *testing.T) {
	withTestTimezone(t, "Asia/Shanghai")

	w := &Website{Id: 2}
	w.LoadSystemSetting(`{"timezone":"Asia/Tokyo"}`)
	if w.System.Timezone != "Asia/Tokyo" {
		t.Fatalf("非默认站点自身配置应保留，实际 %q", w.System.Timezone)
	}
	if CurrentTimezone() != "Asia/Shanghai" {
		t.Fatalf("非默认站点初始化不应覆盖进程全局时区，实际 %q", CurrentTimezone())
	}
}

// TestResolveMultiLangTimezone 覆盖仅主站点模式下每个语言站点独立时区与回落规则。
func TestResolveMultiLangTimezone(t *testing.T) {
	main := &Website{
		Id:     1,
		System: &config.SystemConfig{Language: "zh-CN", Timezone: "Asia/Shanghai"},
		MultiLanguage: &config.PluginMultiLangConfig{
			Open:     true,
			SiteType: config.MultiLangSiteTypeSingle,
			SubSites: []config.MultiLangSite{
				{Language: "en", Timezone: "America/New_York"},
				{Language: "de"},
				{Language: "bad", Timezone: "Mars/Olympus"},
			},
		},
	}

	loc, name := ResolveMultiLangTimezone(main, "en")
	if name != "America/New_York" || loc == nil || loc.String() != "America/New_York" {
		t.Fatalf("英文站点时区解析错误: name=%q loc=%v", name, loc)
	}
	if _, offset := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC).In(loc).Zone(); offset != -5*3600 {
		t.Fatalf("America/New_York 冬季偏移应为 -5h，实际 %d", offset)
	}

	// 未配置时区的语言站点回落到主站点时区。
	if _, name = ResolveMultiLangTimezone(main, "de"); name != "Asia/Shanghai" {
		t.Fatalf("未配置时区应回落主站点时区，实际 %q", name)
	}
	// 非法时区不能阻断渲染，同样回落主站点时区。
	if _, name = ResolveMultiLangTimezone(main, "bad"); name != "Asia/Shanghai" {
		t.Fatalf("非法时区应回落主站点时区，实际 %q", name)
	}
	// 主语言（SubSites 里没有）用主站点时区。
	if _, name = ResolveMultiLangTimezone(main, "zh-CN"); name != "Asia/Shanghai" {
		t.Fatalf("主语言应使用主站点时区，实际 %q", name)
	}
}

func TestWebsiteGetLocationPrefersRequestOverride(t *testing.T) {
	withTestTimezone(t, "Asia/Shanghai")
	w := &Website{Id: 1, System: &config.SystemConfig{Timezone: "Asia/Shanghai"}}
	ny, err := loadTimezoneLocation("America/New_York")
	if err != nil {
		t.Fatalf("加载 America/New_York 失败: %v", err)
	}
	w.requestLocation = ny
	w.requestTimezone = "America/New_York"
	if w.GetTimezone() != "America/New_York" {
		t.Fatalf("请求级时区未生效: %q", w.GetTimezone())
	}
	ts := time.Date(2026, 1, 1, 20, 0, 0, 0, time.UTC).Unix()
	if got := time.Unix(ts, 0).In(w.GetLocation()).Format("2006-01-02 15:04"); got != "2026-01-01 15:00" {
		t.Fatalf("请求级时区格式化不对: %s", got)
	}
	// 没有请求级覆盖时回落到站点系统设置时区，而不是被其它站点的全局时间影响。
	plain := &Website{Id: 2, System: &config.SystemConfig{Timezone: "Europe/Paris"}}
	if plain.GetTimezone() != "Europe/Paris" || plain.GetLocation().String() != "Europe/Paris" {
		t.Fatalf("站点系统时区未生效: tz=%q loc=%v", plain.GetTimezone(), plain.GetLocation())
	}
}

func TestLoadMultiLangSettingNormalizesLanguageTimezones(t *testing.T) {
	w := &Website{Id: 1, System: &config.SystemConfig{Language: "zh-CN"}}
	w.LoadMultiLangSetting(`{"open":true,"site_type":"single","sub_sites":[` +
		`{"language":"en","timezone":" America/New_York "},` +
		`{"language":"de","timezone":"Mars/Olympus"},` +
		`{"language":"fr"}]}`)
	if got := w.MultiLanguage.SubSites[0].Timezone; got != "America/New_York" {
		t.Fatalf("合法时区应规范化落内存，实际 %q", got)
	}
	if got := w.MultiLanguage.SubSites[1].Timezone; got != "" {
		t.Fatalf("非法时区应清空并回落主站点，实际 %q", got)
	}
	if got := w.MultiLanguage.SubSites[2].Timezone; got != "" {
		t.Fatalf("缺省时区应保持为空，实际 %q", got)
	}
}
