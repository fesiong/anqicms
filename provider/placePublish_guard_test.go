package provider

import (
	"os"
	"strings"
	"testing"
)

// B13 接线护栏：把关键调用点锁在源码里，并证明检查函数不是空转。

func sourceContainsAll(src string, needles ...string) bool {
	for _, needle := range needles {
		if !strings.Contains(src, needle) {
			return false
		}
	}
	return true
}

func readTestSource(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取源码 %s 失败：%v", path, err)
	}
	return string(data)
}

func TestPlacePublishTaskWiring(t *testing.T) {
	dao := readTestSource(t, "dao.go")
	start := strings.Index(dao, "func (w *Website) InitModelData()")
	if start < 0 {
		t.Fatal("未找到 InitModelData")
	}
	initBody := dao[start:]
	if end := strings.Index(initBody[len("func"):], "\nfunc "); end >= 0 {
		initBody = initBody[:end+len("func")]
	}
	if !sourceContainsAll(initBody, "ensurePlacePublishTaskTable(", "ensureAiArticlePlanPlaceColumn(") {
		t.Fatal("InitModelData 未同时调用 ensurePlacePublishTaskTable 与 ensureAiArticlePlanPlaceColumn")
	}
	// 反向对照：把调用从源码里删掉，检查函数必须返回 false。
	broken := strings.ReplaceAll(initBody, "ensurePlacePublishTaskTable(", "ensureRemovedTable(")
	if sourceContainsAll(broken, "ensurePlacePublishTaskTable(", "ensureAiArticlePlanPlaceColumn(") {
		t.Fatal("反向对照失效：移除调用后仍判定包含")
	}

	crondSrc := readTestSource(t, "../crond/crond.go")
	if !strings.Contains(crondSrc, "PlacePublishTasks()") ||
		!strings.Contains(crondSrc, "w2.RunPlacePublishTasks()") {
		t.Fatal("crond 未把定量发布挂到 minutelyTask 的站点级通道")
	}
	brokenCrond := strings.ReplaceAll(crondSrc, "PlacePublishTasks()", "RemovedTasks()")
	if strings.Contains(brokenCrond, "PlacePublishTasks()") {
		t.Fatal("反向对照失效：crond 移除调用后仍匹配")
	}

	publishSrc := readTestSource(t, "placePublishTask.go")
	if !sourceContainsAll(publishSrc, "func (w *Website) publishPlaceDraft(", "BumpPlaceContentVersion(place.Id)") {
		t.Fatal("定量发布绑定分站路径未调用 BumpPlaceContentVersion（R-625②）")
	}

	qualitySrc := readTestSource(t, "placePublishQuality.go")
	if !strings.Contains(qualitySrc, "config.DefaultPlacePublishBannedWords()") {
		t.Fatal("质检禁用词表默认值未从 config 读取（R-820）")
	}
	if strings.Contains(qualitySrc, `"国家级"`) {
		t.Fatal("质检禁用词表被硬编码在 provider，应落在 config（R-820）")
	}
	// 反向对照：硬编码词表必须被同一判定识别。
	fake := `words := []string{"最", "第一", "国家级", "100%"}`
	if !strings.Contains(fake, `"国家级"`) {
		t.Fatal("反向对照失效：硬编码词表检测未生效")
	}
}
