package provider

import (
	"strings"
	"testing"

	"kandaoni.com/anqicms/config"
)

// withGeoAiStub 用给定函数替换 AI 调用，测试结束后还原。
func withGeoAiStub(t *testing.T, replies ...string) *int {
	t.Helper()
	old := geoAiCompleteFn
	calls := 0
	geoAiCompleteFn = func(_ *Website, _ string) (string, error) {
		if calls >= len(replies) {
			return replies[len(replies)-1], nil
		}
		reply := replies[calls]
		calls++
		return reply, nil
	}
	t.Cleanup(func() { geoAiCompleteFn = old })
	return &calls
}

func aiSite() *Website {
	return &Website{System: &config.SystemConfig{Language: "zh-CN"}}
}

func TestGenerateGeoStructureRetryRemovesFabricatedFacts(t *testing.T) {
	calls := withGeoAiStub(t,
		"效率提升 87%。",
		"效率明显提升，部署周期缩短。",
	)
	res, err := aiSite().GenerateGeoStructure(GeoAiAnswerBlock, "标题", "<p>文章说效率提升，但没有给出数字。</p>")
	if err != nil {
		t.Fatalf("重试后应成功，实际：%v", err)
	}
	if *calls != 2 {
		t.Fatalf("编造数字应触发一次重试，实际调用 %d 次", *calls)
	}
	if strings.Contains(res.Text, "87") {
		t.Fatalf("重试结果不应保留编造数字：%s", res.Text)
	}
	if res.Verified {
		t.Fatal("AI 结果默认必须 verified=false，等人工确认")
	}
	if res.HTML == "" {
		t.Fatal("HTML 为空：富文本编辑器会插不进去")
	}
}

func TestGenerateGeoStructureRejectsFabricatedFactsAfterRetry(t *testing.T) {
	withGeoAiStub(t,
		"效率提升 87%，2024-06-01 上线。",
		"效率提升 87%，2024-06-01 上线。",
	)
	_, err := aiSite().GenerateGeoStructure(GeoAiAnswerBlock, "标题", "<p>文章只说效率提升，没有数字。</p>")
	if err == nil {
		t.Fatal("两次都编造数字时必须报错，不能把数据交给编辑器")
	}
	for _, want := range []string{"87", "2024-06-01"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误信息应点出编造的数据 %q，实际：%v", want, err)
		}
	}
}

func TestGenerateGeoStructureSourcesStripsLinks(t *testing.T) {
	withGeoAiStub(t, "- [待核验] 某国家标准｜国家标准委｜2024\n- 行业报告 https://fake.example.com/report")
	res, err := aiSite().GenerateGeoStructure(GeoAiSources, "标题", "<p>正文。</p>")
	if err != nil {
		t.Fatalf("来源生成失败：%v", err)
	}
	if strings.Contains(res.Text, "http") {
		t.Fatalf("来源占位不得包含链接：%s", res.Text)
	}
	if len(res.Warnings) == 0 {
		t.Fatal("移除链接后必须提示，否则编辑不知道 AI 编过链接")
	}
	if len(res.Items) != 2 {
		t.Fatalf("应解析出 2 条来源占位，实际 %#v", res.Items)
	}
	for _, item := range res.Items {
		if item.Status != "待核验" {
			t.Fatalf("来源必须标待核验，实际 %#v", item)
		}
		if !strings.Contains(res.Text, "待核验") {
			t.Fatalf("插入正文的文本也要带待核验标记：%s", res.Text)
		}
	}
}

func TestGenerateGeoStructureFAQItems(t *testing.T) {
	withGeoAiStub(t, "Q: 多少钱？\nA: 按年付费。\nQ: 怎么选？\nA: 看栏目数量。")
	res, err := aiSite().GenerateGeoStructure(GeoAiFAQ, "标题", "<p>按年付费，按栏目数量选择。</p>")
	if err != nil {
		t.Fatalf("FAQ 生成失败：%v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("应解析出 2 组问答，实际 %#v", res.Items)
	}
	if res.Items[0].Question != "多少钱？" || res.Items[0].Answer != "按年付费。" {
		t.Fatalf("问答解析错误：%#v", res.Items[0])
	}
}

func TestParseKeyPointItemsStripsBulletsAndIgnoresBlanks(t *testing.T) {
	// 反向对照：不去符号会把 "- 部署周期缩短" 整条当成要点；不忽略空行就会产出空条目。
	text := "- 部署周期缩短\n* 运维成本下降\n\n  - 可读性提升\n- \n"
	items := parseKeyPointItems(text)
	if len(items) != 3 {
		t.Fatalf("应解析出 3 条要点，实际 %#v", items)
	}
	want := []string{"部署周期缩短", "运维成本下降", "可读性提升"}
	for i, item := range items {
		if item.Text != want[i] {
			t.Fatalf("items[%d] = %q, want %q", i, item.Text, want[i])
		}
		if strings.Contains(item.Text, "-") || strings.Contains(item.Text, "*") {
			t.Fatalf("要点仍带列表符号: %q", item.Text)
		}
	}
}

func TestParseKeyPointItemsEmptyInput(t *testing.T) {
	if items := parseKeyPointItems("   \n \n"); len(items) != 0 {
		t.Fatalf("空白输入不应产出条目，实际 %#v", items)
	}
}

func TestGenerateGeoStructureKeyPointsItems(t *testing.T) {
	withGeoAiStub(t, "- 部署周期缩短\n* 运维成本下降")
	res, err := aiSite().GenerateGeoStructure(GeoAiKeyPoints, "标题", "<p>正文。</p>")
	if err != nil {
		t.Fatalf("要点生成失败：%v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("key_points 应带 2 条结构化要点，实际 %#v", res.Items)
	}
	if res.Items[0].Text != "部署周期缩短" || res.Items[1].Text != "运维成本下降" {
		t.Fatalf("要点解析错误：%#v", res.Items)
	}
	// Text / HTML 保持完整 Markdown，兼容正文降级路径。
	if !strings.Contains(res.Text, "- 部署周期缩短") {
		t.Fatalf("Text 应保留原始 Markdown 列表：%s", res.Text)
	}
	if res.HTML == "" {
		t.Fatal("HTML 为空：富文本编辑器会插不进去")
	}
}

func TestGenerateGeoStructureRejectsUnknownKind(t *testing.T) {
	withGeoAiStub(t, "whatever")
	if _, err := aiSite().GenerateGeoStructure("rm -rf", "标题", "<p>正文。</p>"); err == nil {
		t.Fatal("未知 kind 必须拒绝，不能把它拼进 prompt")
	}
}
