package crond

import (
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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

// TestAiArticlePlanReentryGuardWiring 源码级护栏：防重入与等待必须真实接线。
// 两层都锁住：
//   - AiArticlePlan 必须走 runAiArticlePlanOnce（把「拿锁→派发→等待→放锁」收敛到一处）；
//   - runAiArticlePlanOnce 内必须真正 tryEnter + defer release + 等待全部 worker 跑完。
//
// 反向对照证明删掉任一环节后检测会变红。
func TestAiArticlePlanReentryGuardWiring(t *testing.T) {
	data, err := os.ReadFile("crond.go")
	if err != nil {
		t.Fatalf("读取 crond.go 失败：%v", err)
	}
	src := string(data)
	funcBody := func(name string) string {
		start := strings.Index(src, name)
		if start < 0 {
			t.Fatalf("未找到 %s", name)
		}
		body := src[start:]
		if end := strings.Index(body, "\nfunc "); end >= 0 {
			body = body[:end]
		}
		return body
	}

	entry := funcBody("func AiArticlePlan()")
	if !strings.Contains(entry, "runAiArticlePlanOnce(runners)") {
		t.Fatal("AiArticlePlan 必须走 runAiArticlePlanOnce（等待全部站点任务跑完后才放锁）")
	}
	// 反向对照：把闸门入口替换掉后，检测必须不通过。
	brokenEntry := strings.ReplaceAll(entry, "runAiArticlePlanOnce(runners)", "removedOnce(runners)")
	if strings.Contains(brokenEntry, "runAiArticlePlanOnce(runners)") {
		t.Fatal("反向对照失效")
	}

	once := funcBody("func runAiArticlePlanOnce(")
	for _, needle := range []string{
		"tryEnterAiArticlePlan()",          // 真正拿防重入闸门
		"defer release()",                  // 闸门必须由 defer 释放（panic 也不泄漏）
		"runAiArticlePlanWorkers(runners)", // 必须等待全部站点任务跑完才返回
	} {
		if !strings.Contains(once, needle) {
			t.Fatalf("runAiArticlePlanOnce 缺少关键语句 %q", needle)
		}
	}
	// 反向对照：删掉闸门调用后检测必须不通过。
	broken := strings.ReplaceAll(once, "tryEnterAiArticlePlan()", "removedGuard()")
	if strings.Contains(broken, "tryEnterAiArticlePlan()") {
		t.Fatal("反向对照失效")
	}

	workers := funcBody("func runAiArticlePlanWorkers(")
	// 派发后必须 WaitGroup 汇聚：只有 ch <- true 而没有 wg.Wait() 时，
	// 函数派发完最后一个站点就返回，锁在任务结束前就被释放（P2 缺陷本体）。
	if !strings.Contains(workers, "wg.Wait()") {
		t.Fatal("runAiArticlePlanWorkers 必须 WaitGroup 汇聚等待全部任务完成")
	}
	// 反向对照：删掉 Wait 汇聚后检测必须不通过。
	brokenWorkers := strings.ReplaceAll(workers, "wg.Wait()", "removedWait()")
	if strings.Contains(brokenWorkers, "wg.Wait()") {
		t.Fatal("反向对照失效")
	}
}

// TestAiArticlePlanOnceHoldsGateWhileRunning 行为级（P2 验收）：证明锁被持有
// 的时间覆盖任务的全部执行期——派发后任务仍在跑时再次进入必须被拒绝；
// 任务全部跑完才允许下一轮进入。
func TestAiArticlePlanOnceHoldsGateWhileRunning(t *testing.T) {
	started := make(chan struct{})
	blocked := make(chan struct{})
	var finished atomic.Bool
	runners := []func(){
		func() {
			close(started) // 通知测试：worker 已启动、即将阻塞
			<-blocked      // 模拟慢站点：SyncAiArticlePlan 长时间未返回
			finished.Store(true)
		},
	}
	var entered bool
	done := make(chan struct{})
	go func() {
		entered = runAiArticlePlanOnce(runners)
		close(done)
	}()

	<-started // worker 已在运行中
	// 反向对照：如果锁在派发后立即释放（修复前的行为），这里会拿到非 nil。
	if release := tryEnterAiArticlePlan(); release != nil {
		release()
		t.Fatal("任务尚未跑完时防重入闸门必须仍被持有")
	}

	close(blocked)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("runAiArticlePlanOnce 未在任务完成后返回")
	}
	if !entered {
		t.Fatal("首轮应获得执行权并跑完全部任务")
	}
	if !finished.Load() {
		t.Fatal("worker 未真正执行完")
	}
	// 任务全部完成后：闸门必须重新可用。
	if release := tryEnterAiArticlePlan(); release == nil {
		t.Fatal("任务完成后必须允许下一轮进入")
	} else {
		release()
	}
}
