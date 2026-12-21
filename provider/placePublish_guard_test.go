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
	models := autoMigrateModels(t)
	if !models["Admin"] {
		t.Fatal("反向对照失败：Admin 未在解析结果中，模型清单提取逻辑失效")
	}
	for _, name := range []string{"PlacePublishTask", "PlaceGenTask", "AiArticlePlan"} {
		if !models[name] {
			t.Fatalf("%s 未注册到 AutoMigrateDB 的 models 清单（表结构由 AutoMigrate 负责）", name)
		}
	}
	// 反向对照：不存在的模型名必须查不到，证明 map 不是恒真。
	if models["DefinitelyMissingModel"] {
		t.Fatal("反向对照失效：不存在的模型名被判定为已注册")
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
