package provider

import (
	"errors"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider/geo"
)

// TestGeoAuditStatusSingleFlightAndSnapshot 锁住状态机的三条规则：
// 1) 已在跑时 begin 返回 false（不重置别人进度）；
// 2) snapshot 是副本，外部改不动内部；
// 3) fail 落原因、finish 落报告 ID。
//
// 反向对照：把 begin 里的 `if s.Status == 1 { return false }` 删掉，
// 第二次 begin 会返回 true，第一条断言变红。
func TestGeoAuditStatusSingleFlightAndSnapshot(t *testing.T) {
	s := &GeoAuditStatus{}
	if !s.begin() {
		t.Fatal("首次 begin 应为 true")
	}
	if s.begin() {
		t.Fatal("进行中时再次 begin 必须为 false")
	}
	s.progress("抓取样本", 10, 30, 60)

	snap := s.snapshot()
	if snap.Percent != 60 || snap.Current != 10 || snap.Total != 30 {
		t.Fatalf("快照字段不对：%+v", snap)
	}
	snap.Percent = 7
	if s.snapshot().Percent != 60 {
		t.Fatal("snapshot 必须是副本，不能改到内部状态")
	}

	s.finish(42)
	done := s.snapshot()
	if done.Status != 2 || done.AuditId != 42 || done.Percent != 100 {
		t.Fatalf("finish 后状态不对：%+v", done)
	}

	// 失败路径：落原因，且可以重新开始。
	s2 := &GeoAuditStatus{}
	s2.begin()
	s2.fail(errors.New("boom"))
	if got := s2.snapshot(); got.Status != -1 || got.Msg != "boom" {
		t.Fatalf("fail 后状态不对：%+v", got)
	}
	if !s2.begin() {
		t.Fatal("失败之后应能重新开始")
	}
}

// TestGeoAuditStatusSharedAcrossSiteCopies 锁住「状态必须按站点全局」。
//
// CurrentSubSite 返回请求副本，状态挂在副本字段上会让 status 端点永远读到 nil
// （LLMs 构建 2026-11-19 踩过同样的坑）。
// 反向对照：把 geoAuditState 改成在 Website 结构体上加字段，本测试变红。
func TestGeoAuditStatusSharedAcrossSiteCopies(t *testing.T) {
	site := &Website{Id: 994411}
	state := site.geoAuditState()
	if state == nil {
		t.Fatal("geoAuditState 不应为 nil")
	}
	state.begin()

	clone := &Website{Id: 994411}
	got := clone.GetGeoAuditStatus()
	if got == nil || got.Status != 1 {
		t.Fatalf("副本实例应读到同一份状态，实际 %+v", got)
	}

	// 清理，避免污染同进程其它用例。
	geoAuditStatuses.Delete(uint(994411))
	if (&Website{Id: 994411}).GetGeoAuditStatus() != nil {
		t.Fatal("清理后应返回 nil")
	}
}

// TestGeoAuditRowKeepsReportShape 验证报告落表的 JSON 形状可被前端直接消费。
func TestGeoAuditRowKeepsReportShape(t *testing.T) {
	report := &geo.Report{
		Score: 88.5, Grade: "B", VetoFailed: 0, UnknownCount: 4,
		CheckVersion: geo.CheckVersion, HtmlHash: "abc123", DurationMs: 1234,
		BaseURL:  "https://example.com",
		Warnings: []string{"样本不足"},
		Results: []geo.CheckResult{
			{ID: "G-01", Status: geo.Pass, Weight: 6, Score: 6},
		},
		Samples: []geo.Sample{
			{URL: "https://example.com/", Kind: "home", Status: 200},
		},
	}
	row := buildGeoAuditRow("https://example.com", report)
	if row.Status != 2 {
		t.Fatalf("完成报告必须落 status=2，实际 %d", row.Status)
	}
	if row.Grade != "B" || row.Score != 88.5 || row.CheckVersion != geo.CheckVersion {
		t.Fatalf("报告字段丢失：%+v", row)
	}
	if row.Results == "" || row.DimensionScores == "" || row.Samples == "" {
		t.Fatal("JSON 列不能为空")
	}
}

// TestGeoEntitySnapshotFlattensCredentialsAndSameAs 验证实体快照拍平。
func TestGeoEntitySnapshotFlattensCredentialsAndSameAs(t *testing.T) {
	setting := &config.PluginGeoConfig{
		Name: "示例公司", LegalName: "示例科技有限公司",
		Credentials: []config.GeoCredential{
			{Name: "营业执照", Issuer: "市场监管局"},
			{Name: " "}, // 空名称必须丢弃
		},
		SameAs: []config.GeoProfile{
			{Type: "baike", Url: "https://baike.example.com/x"},
			{Type: "map", Url: ""}, // 空 URL 必须丢弃
		},
	}
	snap := geoEntitySnapshot(setting)
	if len(snap.Credentials) != 1 || snap.Credentials[0] != "营业执照（市场监管局）" {
		t.Fatalf("资质拍平错误：%v", snap.Credentials)
	}
	if len(snap.SameAs) != 1 || len(snap.SameAsTypes) != 1 || snap.SameAsTypes[0] != "baike" {
		t.Fatalf("sameAs 拍平错误：%v / %v", snap.SameAs, snap.SameAsTypes)
	}
}

// TestClassifyPageKind 验证单页归类不会把普通列表页误判成关于/联系。
func TestClassifyPageKind(t *testing.T) {
	cases := map[string]string{
		"关于我们 about-us": "about",
		"联系我们 contact":  "contact",
		"公司介绍":          "about",
		"新闻中心 news":     "list",
	}
	for input, want := range cases {
		if got := classifyPageKind(input); got != want {
			t.Errorf("classifyPageKind(%q) = %q, want %q", input, got, want)
		}
	}
}
