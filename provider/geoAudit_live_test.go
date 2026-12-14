package provider

import (
	"encoding/json"
	"os"
	"testing"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// TestGeoAuditLiveLocalSite 用手边正在跑的服务做一次真实抓取审计。
//
// 默认跳过：它会真的发上百个请求，只适合本地手工验证。
// 跑法：GEO_LIVE_URL=http://127.0.0.1:8099 go test ./provider/ -run TestGeoAuditLiveLocalSite -v
func TestGeoAuditLiveLocalSite(t *testing.T) {
	base := os.Getenv("GEO_LIVE_URL")
	if base == "" {
		t.Skip("未设置 GEO_LIVE_URL，跳过实站审计")
	}
	w := newZeroValueTestSite(t)

	old := w.PluginGeo
	w.PluginGeo = &config.PluginGeoConfig{
		Open:      true,
		Url:       base,
		Name:      w.System.SiteName,
		LegalName: w.System.SiteName,
		Telephone: "0571-88888888",
		Email:     "hi@example.com",
	}
	defer func() { w.PluginGeo = old }()
	t.Logf("pluginGeo=%+v base=%s", w.PluginGeo, w.GeoAuditBaseURL())

	status := &GeoAuditStatus{}
	if !status.begin() {
		t.Fatal("begin 失败")
	}
	if err := w.runGeoAudit(status); err != nil {
		t.Fatalf("审计失败：%v", err)
	}
	snap := status.snapshot()
	if snap.Status != 2 || snap.AuditId == 0 {
		t.Fatalf("状态异常：%+v", snap)
	}

	row, err := w.GetGeoAuditById(snap.AuditId)
	if err != nil {
		t.Fatalf("取报告失败：%v", err)
	}
	t.Logf("score=%.2f grade=%s veto_failed=%d results_len=%d samples_len=%d duration=%dms",
		row.Score, row.Grade, row.VetoFailed, len(row.Results), len(row.Samples), row.DurationMs)
	// 打印结论分布与失败项，人工核对报告是否“看起来像真的审过”。
	var detail struct {
		List []struct {
			URL    string `json:"url"`
			Kind   string `json:"kind"`
			Status int    `json:"status"`
		} `json:"list"`
		Warnings []string `json:"warnings"`
	}
	_ = json.Unmarshal([]byte(row.Samples), &detail)
	okSamples := 0
	for _, s := range detail.List {
		if s.Status == 200 {
			okSamples++
		}
	}
	t.Logf("samples=%d ok=%d warnings=%v", len(detail.List), okSamples, detail.Warnings)

	var results []struct {
		ID       string   `json:"id"`
		Status   string   `json:"status"`
		Score    float64  `json:"score"`
		Weight   int      `json:"weight"`
		Evidence []string `json:"evidence"`
	}
	_ = json.Unmarshal([]byte(row.Results), &results)
	for _, r := range results {
		if r.Status == "fail" {
			t.Logf("FAIL %s %v", r.ID, r.Evidence)
		}
	}
	if len(row.Results) < 100 {
		t.Errorf("逐条结果 JSON 过短，可能没落全：%d", len(row.Results))
	}

	// 清理本次产生的报告，避免污染本地库。
	if err := w.DB.Delete(&model.GeoAudit{}, row.Id).Error; err != nil {
		t.Logf("清理报告失败（不影响结论）：%v", err)
	}
}
