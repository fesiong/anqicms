package provider

import "testing"

// TestBeginHtmlCacheBuildResetsStatusAndLocks 护栏：每次新构建必须重置进度状态并互斥。
//
// 实测踩过（2026-12-15）：连续点「生成栏目页」，HtmlCacheStatus 只在 nil 时才初始化，
// 上一轮的 Total/FinishedCount/ErrorMsg 原样保留，每点一次计数就累加一份
// （18 → 36 → 54），直到上一轮的错误文案一直挂在界面「直到提示错误」；
// 同时两次任务并发写同一批缓存文件。
// 反向对照：下面先塞入一份「上一轮已完成且带错误」的状态，若 BeginHtmlCacheBuild
// 不做重置，字段断言会立刻变红；若不做互斥，第二次调用会返回 true。
func TestBeginHtmlCacheBuildResetsStatusAndLocks(t *testing.T) {
	w := &Website{Id: 987654321}
	w.HtmlCacheStatus = &HtmlCacheStatus{
		StartTime:     1,
		FinishedTime:  2,
		Total:         18,
		FinishedCount: 18,
		ErrorCount:    3,
		ErrorMsg:      "上一轮错误",
		Current:       "旧任务",
	}

	if !w.BeginHtmlCacheBuild() {
		t.Fatal("空闲站点应能开始构建")
	}
	s := w.HtmlCacheStatus
	if s == nil {
		t.Fatal("BeginHtmlCacheBuild 后应分配新的 HtmlCacheStatus")
	}
	if s.Total != 0 || s.FinishedCount != 0 || s.ErrorCount != 0 {
		t.Errorf("上一轮计数未重置：%+v", s)
	}
	if s.ErrorMsg != "" || s.Current != "" || s.FinishedTime != 0 {
		t.Errorf("上一轮错误/完成态未清零：%+v", s)
	}
	if s.StartTime == 0 {
		t.Error("新任务应写入 StartTime")
	}

	// 同一站点正在构建时，第二次必须被拒绝（否则计数并发累加、缓存文件互写）。
	if w.BeginHtmlCacheBuild() {
		t.Fatal("构建任务进行中仍允许再次开始，互斥失败")
	}

	// 另一站点不受影响（锁按站点 id 隔离）。
	other := &Website{Id: 987654322}
	if !other.BeginHtmlCacheBuild() {
		t.Fatal("不同站点的构建锁应互相独立")
	}
	other.EndHtmlCacheBuild()

	w.EndHtmlCacheBuild()
	if !w.BeginHtmlCacheBuild() {
		t.Fatal("EndHtmlCacheBuild 后应能开始下一轮构建")
	}
	w.EndHtmlCacheBuild()

	// nil 接收者不能 panic。
	var nilW *Website
	if nilW.BeginHtmlCacheBuild() {
		t.Error("nil 站点不应开始构建")
	}
	nilW.EndHtmlCacheBuild()
}
