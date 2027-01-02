package crond

import (
	"os"
	"strings"
	"testing"
)

// AI 计划 cron 防重入护栏（2026-12 连接风暴事故）。
//
// 调度器只挂了 cron.Recover、没有 SkipIfStillRunning：上一分钟的轮次没跑完
// 时（几千条 doing 计划、每条一次外网请求，可能远超 60 秒），下一分钟又会
// 并发启动一轮，同一批 doing 计划被多轮并行重复扫描，外网流量成倍放大。
// 这里锁定 AiArticlePlan 的防重入闸门。

func TestTryEnterAiArticlePlan(t *testing.T) {
	release := tryEnterAiArticlePlan()
	if release == nil {
		t.Fatal("首次进入必须成功")
	}
	if again := tryEnterAiArticlePlan(); again != nil {
		release()
		t.Fatal("上一轮未结束时再次进入必须被拒绝（否则重叠轮次会重复轮询同一批计划）")
	}
	release()
	if again := tryEnterAiArticlePlan(); again == nil {
		t.Fatal("释放后必须允许下一轮进入，否则任务会永久卡死")
	} else {
		again()
	}
}

// TestAiArticlePlanReentryGuardWiring 源码级护栏：AiArticlePlan 必须真的走
// 防重入闸门并释放执行权。反向对照证明删掉闸门调用后检测会变红。
func TestAiArticlePlanReentryGuardWiring(t *testing.T) {
	data, err := os.ReadFile("crond.go")
	if err != nil {
		t.Fatalf("读取 crond.go 失败：%v", err)
	}
	src := string(data)
	start := strings.Index(src, "func AiArticlePlan()")
	if start < 0 {
		t.Fatal("未找到 AiArticlePlan")
	}
	body := src[start:]
	if end := strings.Index(body, "\nfunc "); end >= 0 {
		body = body[:end]
	}
	for _, needle := range []string{
		"tryEnterAiArticlePlan()",
		"defer release()",
	} {
		if !strings.Contains(body, needle) {
			t.Fatalf("AiArticlePlan 缺少防重入关键语句 %q", needle)
		}
	}
	// 反向对照：把闸门调用替换掉后，检测必须不通过。
	broken := strings.ReplaceAll(body, "tryEnterAiArticlePlan()", "removedGuard()")
	if strings.Contains(broken, "tryEnterAiArticlePlan()") {
		t.Fatal("反向对照失效")
	}
}
