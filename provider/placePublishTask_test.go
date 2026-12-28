package provider

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// B13 定量发布护栏（R-810/R-811/R-812/R-821）。

type placePublishTestEnv struct {
	w        *Website
	biz      *model.GeoBusiness
	places   []*model.Place
	category *model.Category
	draftIDs []int64
	taskIDs  []uint
}

func (env *placePublishTestEnv) cleanup(t *testing.T) {
	t.Helper()
	w := env.w
	for _, id := range env.draftIDs {
		_ = w.DB.Unscoped().Where("`id` = ?", id).Delete(&model.ArchiveDraft{}).Error
		_ = w.DB.Unscoped().Where("`id` = ?", id).Delete(&model.Archive{}).Error
		_ = w.DB.Unscoped().Where("`id` = ?", id).Delete(&model.ArchiveData{}).Error
		_ = w.DB.Unscoped().Where("`archive_id` = ?", id).Delete(&model.ArchiveCategory{}).Error
	}
	for _, id := range env.taskIDs {
		_ = w.DB.Unscoped().Where("`id` = ?", id).Delete(&model.PlacePublishTask{}).Error
	}
	if env.biz != nil {
		_ = w.DB.Unscoped().Where("`biz_id` = ?", env.biz.Id).Delete(&model.PlacePublishTask{}).Error
		_ = w.DB.Unscoped().Where("`keyword` like ?", fmt.Sprintf("publish-test-%%-%d", env.biz.Id)).Delete(&model.AiArticlePlan{}).Error
	}
	for _, p := range env.places {
		_ = w.DB.Unscoped().Where("`id` = ?", p.Id).Delete(&model.Place{}).Error
	}
	if env.biz != nil {
		_ = w.DB.Unscoped().Where("`id` = ?", env.biz.Id).Delete(&model.GeoBusiness{}).Error
	}
	w.DeleteCachePlaces()
}

func setupPlacePublishTestEnv(t *testing.T, placeCount int) *placePublishTestEnv {
	t.Helper()
	w := newZeroValueTestSite(t)
	if err := w.ensurePlacePublishTaskTable(); err != nil {
		t.Fatalf("建定量发布任务表失败：%v", err)
	}
	if err := w.ensureGeoRegionTables(); err != nil {
		t.Fatalf("建区域库表失败：%v", err)
	}
	if err := w.ensurePlaceColumns(); err != nil {
		t.Fatalf("补 places 列失败：%v", err)
	}
	if err := w.ensureAiArticlePlanPlaceColumn(); err != nil {
		t.Fatalf("补写作计划 place 维度失败：%v", err)
	}

	oldPlace, oldGeo := w.PluginPlace, w.PluginGeo
	oldEditor := ""
	if w.Content != nil {
		oldEditor = w.Content.Editor
		w.Content.Editor = ""
	}
	w.PluginPlace = &config.PluginPlaceConfig{PublishBannedWords: []string{}}
	w.PluginGeo = &config.PluginGeoConfig{}
	t.Cleanup(func() {
		w.PluginPlace, w.PluginGeo = oldPlace, oldGeo
		if w.Content != nil {
			w.Content.Editor = oldEditor
		}
	})

	var category model.Category
	if err := w.DB.Where("`module_id` > 0").Order("`id` asc").Take(&category).Error; err != nil {
		suffix := time.Now().UnixNano() % 1000000
		category = model.Category{
			Title:    fmt.Sprintf("定量发布测试栏目-%d", suffix),
			UrlToken: fmt.Sprintf("pp-cat-%d", suffix),
			ModuleId: 1,
			Type:     config.CategoryTypeArchive,
			Status:   config.ContentStatusOK,
		}
		if err := w.DB.Create(&category).Error; err != nil {
			t.Skipf("测试库无法创建分类，跳过：%v", err)
		}
		t.Cleanup(func() {
			_ = w.DB.Unscoped().Where("`id` = ?", category.Id).Delete(&model.Category{}).Error
			w.DeleteCacheCategories()
		})
		w.DeleteCacheCategories()
	}

	suffix := time.Now().UnixNano() % 1000000
	biz, err := w.SaveGeoBusiness(&request.GeoBusinessRequest{
		Name:       library.Ptr(fmt.Sprintf("定量发布测试业务线-%d", suffix)),
		PinyinCode: library.Ptr(fmt.Sprintf("pp%d", suffix)),
		Keyword:    library.Ptr(fmt.Sprintf("定量发布测试词-%d", suffix)),
	})
	if err != nil {
		t.Fatalf("新建业务线失败：%v", err)
	}
	env := &placePublishTestEnv{w: w, biz: biz, category: &category}
	t.Cleanup(func() { env.cleanup(t) })

	now := time.Now().Unix()
	for i := 0; i < placeCount; i++ {
		place := &model.Place{
			Title:       fmt.Sprintf("定量发布分站%d-%d", i, suffix),
			UrlToken:    fmt.Sprintf("pp-place-%d-%d", i, suffix),
			BizId:       biz.Id,
			Status:      config.ContentStatusOK,
			PublishedAt: now,
			FrozenAt:    123456,
		}
		if err := w.DB.Create(place).Error; err != nil {
			t.Fatalf("创建测试分站失败：%v", err)
		}
		env.places = append(env.places, place)
	}
	w.DeleteCachePlaces()
	return env
}

func (env *placePublishTestEnv) createDraft(t *testing.T, title, content string) *model.ArchiveDraft {
	t.Helper()
	arc, err := env.w.SaveArchive(&request.Archive{
		Title:       title,
		CategoryId:  env.category.Id,
		CategoryIds: library.Ptr([]uint{env.category.Id}),
		Content:     content,
		Draft:       true,
		OriginId:    library.Ptr(config.ArchiveFromAi),
	})
	if err != nil {
		t.Fatalf("创建测试草稿失败：%v", err)
	}
	env.draftIDs = append(env.draftIDs, arc.Id)
	draft, err := env.w.GetArchiveDraftById(arc.Id)
	if err != nil {
		t.Fatalf("读取测试草稿失败：%v", err)
	}
	if draft.Status != config.ContentStatusDraft {
		t.Fatalf("草稿状态应为 %d，实际 %d", config.ContentStatusDraft, draft.Status)
	}
	return draft
}

func (env *placePublishTestEnv) createTask(t *testing.T, req *request.PlacePublishTaskRequest) *model.PlacePublishTask {
	t.Helper()
	if req.BizId == nil {
		req.BizId = library.Ptr(env.biz.Id)
	}
	task, err := env.w.SavePlacePublishTask(req)
	if err != nil {
		t.Fatalf("保存定量发布任务失败：%v", err)
	}
	env.taskIDs = append(env.taskIDs, task.Id)
	return task
}

func TestPlacePublishTaskSchedulesRotatesAndBumpsVersion(t *testing.T) {
	env := setupPlacePublishTestEnv(t, 2)
	suffix := time.Now().UnixNano()
	task := env.createTask(t, &request.PlacePublishTaskRequest{
		Name:        library.Ptr("每日定量发布"),
		PublishTime: library.Ptr("09:00"),
		DailyCount:  library.Ptr(uint(2)),
	})
	d1 := env.createDraft(t, fmt.Sprintf("草稿一-%d", suffix),
		"<p>企业官网设计流程包括需求沟通、原型确认、视觉设计与上线验收，适合制造业客户了解建站步骤与交付物。</p>")
	d2 := env.createDraft(t, fmt.Sprintf("草稿二-%d", suffix),
		"<p>工业水处理系统日常运维需要关注滤芯更换周期、压力监测、管路清洗以及巡检记录保存，不同车间场景各不相同。</p>")
	d3 := env.createDraft(t, fmt.Sprintf("草稿三-%d", suffix),
		"<p>仓库物流排程方法从入库验收、货位规划到出库复核逐项展开，并给出常见异常的处理步骤与责任分工。</p>")

	now := time.Date(2026, 12, 16, 9, 0, 5, 0, time.Local)
	// 反向对照：未到 PublishTime 不执行。
	env.w.RunPlacePublishTasksAt(time.Date(2026, 12, 16, 10, 0, 5, 0, time.Local))
	if got := env.w.GetPlacePublishTaskById(task.Id); got.TotalPublished != 0 || got.LastPublishTime != 0 {
		t.Fatalf("未到发布时间不应执行任务：%#v", got)
	}

	env.w.RunPlacePublishTasksAt(now)
	got := env.w.GetPlacePublishTaskById(task.Id)
	if got.Status != 1 {
		t.Fatalf("全部通过质检不应暂停，实际 status=%d", got.Status)
	}
	if got.TotalPublished != 2 || got.LastPlaceId != env.places[1].Id {
		t.Fatalf("应发布 2 篇并轮转到第二个分站，实际 total=%d last_place=%d", got.TotalPublished, got.LastPlaceId)
	}
	if got.LastPublishTime != now.Unix() {
		t.Fatalf("LastPublishTime 应更新为执行时刻 %d，实际 %d", now.Unix(), got.LastPublishTime)
	}
	if got.QualityChecked != 2 || got.QualityRejected != 0 || got.RejectRate != 0 {
		t.Fatalf("质检统计不正确：checked=%d rejected=%d rate=%.2f", got.QualityChecked, got.QualityRejected, got.RejectRate)
	}

	// 绑定 place_id 发布：第一篇 → 分站1，第二篇 → 分站2；草稿行已移除。
	var published []model.Archive
	if err := env.w.DB.Where("`id` in ?", []int64{d1.Id, d2.Id, d3.Id}).Order("`id` asc").Find(&published).Error; err != nil {
		t.Fatalf("读取已发布文章失败：%v", err)
	}
	if len(published) != 2 {
		t.Fatalf("应已有 2 篇进入正式表，实际 %d", len(published))
	}
	if published[0].PlaceId != env.places[0].Id || published[1].PlaceId != env.places[1].Id {
		t.Fatalf("绑定分站轮转不正确：article1=%d article2=%d", published[0].PlaceId, published[1].PlaceId)
	}
	if _, err := env.w.GetArchiveDraftById(d1.Id); err == nil {
		t.Fatal("已发布草稿应已从草稿表移除")
	}
	if _, err := env.w.GetArchiveDataById(d1.Id); err != nil {
		t.Fatalf("发布后正文数据应保留：%v", err)
	}
	if d3still, err := env.w.GetArchiveDraftById(d3.Id); err != nil || d3still == nil {
		t.Fatalf("超出 DailyCount 的草稿应保留在草稿表：%v", err)
	}

	// R-625② + R-811：推进 ContentVersion，不改 FrozenAt。
	for i, p := range env.places {
		var row model.Place
		if err := env.w.DB.Where("`id` = ?", p.Id).Take(&row).Error; err != nil {
			t.Fatalf("读取分站失败：%v", err)
		}
		if i == 0 && row.ContentVersion != 1 {
			t.Fatalf("分站1内容版本应 +1，实际 %d", row.ContentVersion)
		}
		if i == 1 && row.ContentVersion != 1 {
			t.Fatalf("分站2内容版本应 +1，实际 %d", row.ContentVersion)
		}
		if row.FrozenAt != 123456 {
			t.Fatalf("定量发布不得修改 FrozenAt，实际 %d", row.FrozenAt)
		}
	}

	// 同一自然日再次到点不重复执行。
	env.w.RunPlacePublishTasksAt(now.Add(90 * time.Second))
	if again := env.w.GetPlacePublishTaskById(task.Id); again.TotalPublished != 2 || again.LastPublishTime != now.Unix() {
		t.Fatalf("同一天不应重复执行任务：%#v", again)
	}

	// 次日到点继续发布剩余草稿，游标从分站2绕回分站1。
	nextDay := now.AddDate(0, 0, 1)
	env.w.RunPlacePublishTasksAt(nextDay)
	after := env.w.GetPlacePublishTaskById(task.Id)
	if after.TotalPublished != 3 || after.LastPlaceId != env.places[0].Id {
		t.Fatalf("次日应发布剩余 1 篇并绕回分站1，实际 total=%d last=%d", after.TotalPublished, after.LastPlaceId)
	}
	var article3 model.Archive
	if err := env.w.DB.Where("`id` = ?", d3.Id).Take(&article3).Error; err != nil || article3.PlaceId != env.places[0].Id {
		t.Fatalf("第三篇应绑定分站1，err=%v place_id=%d", err, article3.PlaceId)
	}
	var p1 model.Place
	_ = env.w.DB.Where("`id` = ?", env.places[0].Id).Take(&p1).Error
	if p1.ContentVersion != 2 {
		t.Fatalf("分站1累计发布 2 篇后内容版本应为 2，实际 %d", p1.ContentVersion)
	}
}

func TestPlacePublishTaskQualityPauseAndReasonDistribution(t *testing.T) {
	env := setupPlacePublishTestEnv(t, 1)
	env.w.PluginPlace.PublishBannedWords = []string{"违禁测试词"}
	suffix := time.Now().UnixNano()
	task := env.createTask(t, &request.PlacePublishTaskRequest{
		Name:        library.Ptr("质检暂停测试"),
		PublishTime: library.Ptr("10:00"),
		DailyCount:  library.Ptr(uint(5)),
	})
	good := env.createDraft(t, fmt.Sprintf("合格稿-%d", suffix),
		"<p>工厂纯水系统安装流程包含预处理、反渗透膜组件、管路连接与电控调试，验收时需核对出水指标与运行日志。</p>")
	bad1 := env.createDraft(t, fmt.Sprintf("违禁稿一-%d", suffix),
		"<p>违禁测试词介绍网站改版中的色彩搭配原则、移动端适配方法与字体层级规范，帮助设计团队建立统一视觉语言。</p>")
	bad2 := env.createDraft(t, fmt.Sprintf("违禁稿二-%d", suffix),
		"<p>违禁测试词说明办公室绿植养护要点，包括光照强度、浇水频率、土壤透气性与病虫害识别处理步骤。</p>")

	now := time.Date(2026, 12, 16, 10, 0, 1, 0, time.Local)
	env.w.RunPlacePublishTasksAt(now)

	got := env.w.GetPlacePublishTaskById(task.Id)
	if got.QualityChecked != 3 || got.QualityRejected != 2 {
		t.Fatalf("质检统计应为 checked=3 rejected=2，实际 checked=%d rejected=%d", got.QualityChecked, got.QualityRejected)
	}
	if got.Status != 0 {
		t.Fatalf("质检失败率 2/3 >30%% 应自动暂停（status=0），实际 %d", got.Status)
	}
	if got.RejectRate <= 30 {
		t.Fatalf("失败率应大于 30，实际 %.2f", got.RejectRate)
	}
	if got.ReasonDistribution[PlacePublishRejectBannedWords] != 2 {
		t.Fatalf("原因分布应记录 banned_words=2，实际 %#v", got.ReasonDistribution)
	}
	if got.ErrorCount < 2 {
		t.Fatalf("质检拒收应累加 ErrorCount，实际 %d", got.ErrorCount)
	}
	if got.TotalPublished != 1 {
		t.Fatalf("仅合格稿应发布，实际 total=%d", got.TotalPublished)
	}
	// 拒收稿件保留在草稿池（等待重写），不得发布。
	if _, err := env.w.GetArchiveById(good.Id); err != nil {
		t.Fatalf("合格稿应已发布：%v", err)
	}
	for _, id := range []int64{bad1.Id, bad2.Id} {
		if arc, err := env.w.GetArchiveById(id); err == nil && arc != nil {
			t.Fatalf("拒收稿 %d 不应进入正式表", id)
		}
		if _, err := env.w.GetArchiveDraftById(id); err != nil {
			t.Fatalf("拒收稿 %d 应保留在草稿池供重写：%v", id, err)
		}
	}
	// 持久化字段（重新从 DB 读取并解析）也应包含原因分布。
	var raw model.PlacePublishTask
	if err := env.w.DB.Where("`id` = ?", task.Id).Take(&raw).Error; err != nil {
		t.Fatalf("读取任务行失败：%v", err)
	}
	var stored map[string]uint
	if err := json.Unmarshal([]byte(raw.RejectReasons), &stored); err != nil || stored[PlacePublishRejectBannedWords] != 2 {
		t.Fatalf("reject_reasons 落库不正确：%q err=%v", raw.RejectReasons, err)
	}
}

func TestPlacePublishTaskSkipLogAndCRUD(t *testing.T) {
	env := setupPlacePublishTestEnv(t, 1)
	task := env.createTask(t, &request.PlacePublishTaskRequest{
		Name:        library.Ptr("无稿跳过测试"),
		PublishTime: library.Ptr("11:00"),
		DailyCount:  library.Ptr(uint(2)),
	})

	// 无稿可发：记录「任务跳过原因」日志，不累加 ErrorCount。
	var buf bytes.Buffer
	oldOut := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(oldOut)
	now := time.Date(2026, 12, 16, 11, 0, 1, 0, time.Local)
	env.w.RunPlacePublishTasksAt(now)
	out := buf.String()
	if !strings.Contains(out, "定量发布任务跳过") || !strings.Contains(out, "暂无可发布的文章") {
		t.Fatalf("无稿时日志缺少跳过原因，实际日志：%s", out)
	}
	got := env.w.GetPlacePublishTaskById(task.Id)
	if got.LastPublishTime != now.Unix() {
		t.Fatalf("无稿跳过也应标记当日已执行，实际 last_publish_time=%d", got.LastPublishTime)
	}
	if got.ErrorCount != 0 {
		t.Fatalf("无稿跳过不应累加 ErrorCount，实际 %d", got.ErrorCount)
	}

	// PATCH 语义：只改 daily_count，其余字段保持原值。
	updated, err := env.w.SavePlacePublishTask(&request.PlacePublishTaskRequest{
		Id:         task.Id,
		DailyCount: library.Ptr(uint(4)),
	})
	if err != nil {
		t.Fatalf("修改任务失败：%v", err)
	}
	if updated.Name != "无稿跳过测试" || updated.PublishTime != "11:00" || updated.BizId != env.biz.Id ||
		updated.DailyCount != 4 || updated.Status != 1 {
		t.Fatalf("PATCH 未保持未传字段：%#v", updated)
	}
	if _, err := env.w.SavePlacePublishTask(&request.PlacePublishTaskRequest{Id: task.Id, PublishTime: library.Ptr("25:99")}); err == nil {
		t.Fatal("非法 HH:mm 应被拒绝")
	}
	if _, err := env.w.SavePlacePublishTask(&request.PlacePublishTaskRequest{Id: task.Id, Status: library.Ptr(uint(2))}); err == nil {
		t.Fatal("非法 status 应被拒绝")
	}
	if got := env.w.GetPlacePublishTaskById(task.Id); got.DailyCount != 4 || got.PublishTime != "11:00" {
		t.Fatalf("被拒绝的修改不应落库：%#v", got)
	}

	// 无可用分站：记录跳过日志并累加 ErrorCount。
	noPlaceTask := env.createTask(t, &request.PlacePublishTaskRequest{
		Name:        library.Ptr("无分站测试"),
		BizId:       library.Ptr(env.biz.Id + 999999),
		PublishTime: library.Ptr("11:00"),
		DailyCount:  library.Ptr(uint(1)),
	})
	buf.Reset()
	env.w.RunPlacePublishTasksAt(now)
	if !strings.Contains(buf.String(), "该业务线没有可用分站") {
		t.Fatalf("无可用分站日志缺少原因：%s", buf.String())
	}
	if got := env.w.GetPlacePublishTaskById(noPlaceTask.Id); got.ErrorCount != 1 {
		t.Fatalf("无可用分站应累加 ErrorCount，实际 %d", got.ErrorCount)
	}

	if err := env.w.DeletePlacePublishTask(task.Id); err != nil {
		t.Fatalf("删除任务失败：%v", err)
	}
	if got := env.w.GetPlacePublishTaskById(task.Id); got != nil {
		t.Fatalf("删除后不应再查到任务：%#v", got)
	}
}

// TestPlacePublishTaskSkipsDraftMovedConcurrently 锁住「候选草稿在发布前被
// 并发发布/删除」：publishPlaceDraft 幂等返回未搬行，任务不能把它计成已发布，
// 不能推进 LastPlaceId，也不能占用当日配额。
func TestPlacePublishTaskSkipsDraftMovedConcurrently(t *testing.T) {
	env := setupPlacePublishTestEnv(t, 1)
	suffix := time.Now().UnixNano()
	task := env.createTask(t, &request.PlacePublishTaskRequest{
		Name:        library.Ptr("并发搬走跳过测试"),
		PublishTime: library.Ptr("09:00"),
		DailyCount:  library.Ptr(uint(1)),
	})
	draft := env.createDraft(t, fmt.Sprintf("并发搬走草稿-%d", suffix),
		"<p>企业官网设计流程包括需求沟通、原型确认、视觉设计与上线验收，适合制造业客户了解建站步骤与交付物。</p>")

	// 模拟候选列表加载后、搬行前草稿被并发删除。
	prevHook := placePublishBeforeMoveHook
	placePublishBeforeMoveHook = func(d *model.ArchiveDraft) {
		if d == nil || d.Id != draft.Id {
			return
		}
		_ = env.w.DB.Unscoped().Where("`id` = ?", d.Id).Delete(&model.ArchiveDraft{}).Error
	}
	t.Cleanup(func() { placePublishBeforeMoveHook = prevHook })

	env.w.RunPlacePublishTasksAt(time.Date(2026, 12, 16, 9, 0, 5, 0, time.Local))

	got := env.w.GetPlacePublishTaskById(task.Id)
	if got.TotalPublished != 0 || got.LastPlaceId != 0 || got.ErrorCount != 0 {
		t.Fatalf("未真正搬行不应计发布/推进分站/报错：total=%d last_place=%d error=%d",
			got.TotalPublished, got.LastPlaceId, got.ErrorCount)
	}
	if got.QualityChecked != 1 || got.QualityRejected != 0 {
		t.Fatalf("候选已被检查但未发布：checked=%d rejected=%d", got.QualityChecked, got.QualityRejected)
	}
	var p model.Place
	if err := env.w.DB.Where("`id` = ?", env.places[0].Id).Take(&p).Error; err != nil {
		t.Fatalf("读取分站失败：%v", err)
	}
	if p.ContentVersion != 0 {
		t.Fatalf("未发布不得推进分站 ContentVersion，实际 %d", p.ContentVersion)
	}
	var archives int64
	env.w.DB.Model(&model.Archive{}).Where("`id` = ?", draft.Id).Count(&archives)
	if archives != 0 {
		t.Fatalf("草稿行已消失时不得反插正式行，实际 %d", archives)
	}
}
