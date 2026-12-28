package provider

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// ── 草稿/正式表搬行回归测试（2026-12-28）────────────────────────────────
//
// 用户反馈：MCP 保存草稿时，有一次文章已经推送了，却还在草稿箱里。
// 根因是 archives ↔ archive_drafts 的搬行不是事务：发布路径删草稿后，并发的
// 草稿保存拿着旧对象执行 Save（主键行不存在时 GORM 会退化成 INSERT），把草稿
// 行复活成「正式表 + 草稿表」双行；Delete 失败被吞也会留下同样的双行。
//
// 这里锁住四件事：
//  1. 同一 ID 的生命周期里两张表任何时刻都至多一行；
//  2. 保存草稿与发布重叠时，旧保存必须报状态变化，不能复活草稿行；
//  3. 发布时删草稿失败（触发器注入）必须整体回滚、不产生正式行、可重试；
//  4. 批量状态切换（撤回/发布）与时间因子自动发布同样保持单行。

func newArchiveMoveTestSite(t *testing.T) (*Website, uint) {
	t.Helper()
	w := newZeroValueTestSite(t)
	if err := w.ensureArchiveProductTable(); err != nil {
		t.Fatalf("建商品侧表失败：%v", err)
	}
	cat := model.Category{
		Title:    fmt.Sprintf("搬行测试分类-%d", time.Now().UnixNano()),
		UrlToken: fmt.Sprintf("rowmove-%d", time.Now().UnixNano()),
		ModuleId: 1,
		Type:     config.CategoryTypeArchive,
		Status:   config.ContentStatusOK,
	}
	if err := w.DB.Create(&cat).Error; err != nil {
		t.Fatalf("创建测试分类失败：%v", err)
	}
	t.Cleanup(func() {
		w.DB.Unscoped().Delete(&model.Category{}, cat.Id)
		w.DeleteCacheCategories()
	})
	w.DeleteCacheCategories()
	return w, cat.Id
}

func cleanupArchiveMoveRows(t *testing.T, w *Website, id int64) {
	t.Helper()
	w.DB.Unscoped().Where("id = ?", id).Delete(&model.ArchiveData{})
	w.DB.Unscoped().Where("archive_id = ?", id).Delete(&model.ArchiveCategory{})
	w.DB.Unscoped().Where("archive_id = ?", id).Delete(&model.ArchiveFlag{})
	w.DB.Unscoped().Where("archive_id = ?", id).Delete(&model.ArchiveProduct{})
	w.DB.Unscoped().Where("id = ?", id).Delete(&model.ArchiveDraft{})
	w.DB.Unscoped().Where("id = ?", id).Delete(&model.Archive{})
}

func archiveRowCounts(t *testing.T, w *Website, id int64) (drafts, archives int64) {
	t.Helper()
	if err := w.DB.Model(&model.ArchiveDraft{}).Where("id = ?", id).Count(&drafts).Error; err != nil {
		t.Fatalf("统计草稿行失败：%v", err)
	}
	if err := w.DB.Model(&model.Archive{}).Where("id = ?", id).Count(&archives).Error; err != nil {
		t.Fatalf("统计正式行失败：%v", err)
	}
	return
}

func assertSingleArchiveRow(t *testing.T, w *Website, id int64, wantDrafts, wantArchives int64, stage string) {
	t.Helper()
	drafts, archives := archiveRowCounts(t, w, id)
	if drafts != wantDrafts || archives != wantArchives {
		t.Fatalf("%s：行分布不对，drafts=%d archives=%d，期望 drafts=%d archives=%d",
			stage, drafts, archives, wantDrafts, wantArchives)
	}
}

func TestSaveArchiveMovesRowBetweenTablesAtomically(t *testing.T) {
	w, catId := newArchiveMoveTestSite(t)
	title := fmt.Sprintf("搬行闭环-%d", time.Now().UnixNano())

	created, err := w.SaveArchive(&request.Archive{
		Title:       title,
		CategoryId:  catId,
		CategoryIds: library.Ptr([]uint{catId}),
		Draft:       true,
	})
	if err != nil {
		t.Fatalf("新建草稿失败：%v", err)
	}
	t.Cleanup(func() { cleanupArchiveMoveRows(t, w, created.Id) })
	assertSingleArchiveRow(t, w, created.Id, 1, 0, "新建草稿")

	// 草稿二次保存（仍为草稿）：只能更新草稿行
	if _, err := w.SaveArchive(&request.Archive{
		Id:    created.Id,
		Title: title + "-v2",
		Draft: true,
	}); err != nil {
		t.Fatalf("更新草稿失败：%v", err)
	}
	assertSingleArchiveRow(t, w, created.Id, 1, 0, "更新草稿")

	// 发布同一个 ID：搬进正式表并删除草稿行
	published, err := w.SaveArchive(&request.Archive{Id: created.Id, Draft: false})
	if err != nil {
		t.Fatalf("发布草稿失败：%v", err)
	}
	if published.Title != title+"-v2" {
		t.Errorf("发布后标题 = %q，期望 %q", published.Title, title+"-v2")
	}
	assertSingleArchiveRow(t, w, created.Id, 0, 1, "草稿发布")

	// 撤回发布：搬回草稿表并删除正式行
	if _, err := w.SaveArchive(&request.Archive{Id: created.Id, Draft: true}); err != nil {
		t.Fatalf("撤回草稿失败：%v", err)
	}
	assertSingleArchiveRow(t, w, created.Id, 1, 0, "撤回发布")
	var draft model.ArchiveDraft
	if err := w.DB.Where("id = ?", created.Id).Take(&draft).Error; err != nil {
		t.Fatalf("读回草稿失败：%v", err)
	}
	if draft.Status != config.ContentStatusDraft {
		t.Errorf("撤回后草稿 status = %d，期望 %d", draft.Status, config.ContentStatusDraft)
	}
	if draft.Title != title+"-v2" {
		t.Errorf("撤回后草稿标题 = %q，期望 %q", draft.Title, title+"-v2")
	}
}

// TestSaveArchiveDraftDoesNotResurrectAfterConcurrentPublish 复现用户场景：
// 保存草稿读完旧行后被定时发布抢先提交，旧保存恢复执行时不能把草稿行插回来。
func TestSaveArchiveDraftDoesNotResurrectAfterConcurrentPublish(t *testing.T) {
	w, catId := newArchiveMoveTestSite(t)
	title := fmt.Sprintf("并发发布-%d", time.Now().UnixNano())

	created, err := w.SaveArchive(&request.Archive{
		Title:       title,
		CategoryId:  catId,
		CategoryIds: library.Ptr([]uint{catId}),
		Draft:       true,
	})
	if err != nil {
		t.Fatalf("新建草稿失败：%v", err)
	}
	t.Cleanup(func() { cleanupArchiveMoveRows(t, w, created.Id) })

	readDone := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	prevHook := archiveSaveReadHook
	archiveSaveReadHook = func(id int64) {
		if id != created.Id {
			return
		}
		once.Do(func() { close(readDone) })
		<-release
	}
	t.Cleanup(func() { archiveSaveReadHook = prevHook })

	saveResult := make(chan error, 1)
	go func() {
		_, err := w.SaveArchive(&request.Archive{
			Id:    created.Id,
			Title: title + "-stale",
			Draft: true,
		})
		saveResult <- err
	}()

	select {
	case <-readDone:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("SaveArchive 未走到读取后调度点")
	}

	// 保存方还拿着旧草稿时，发布路径抢先发布
	toPublish, err := w.GetArchiveDraftById(created.Id)
	if err != nil {
		close(release)
		t.Fatalf("读取草稿失败：%v", err)
	}
	if err := w.PublishPlanArchive(toPublish); err != nil {
		close(release)
		t.Fatalf("并发发布失败：%v", err)
	}
	assertSingleArchiveRow(t, w, created.Id, 0, 1, "并发发布提交后")

	close(release)
	select {
	case err = <-saveResult:
	case <-time.After(5 * time.Second):
		t.Fatal("SaveArchive 未返回")
	}
	if !errors.Is(err, errArchiveRowStateChanged) {
		t.Fatalf("并发发布后旧保存应返回状态变化错误，实际 err=%v", err)
	}
	// 关键断言：草稿行没有被复活，仍是单行；发布结果也没被旧数据覆盖
	assertSingleArchiveRow(t, w, created.Id, 0, 1, "旧保存返回后")
	var archived model.Archive
	if err := w.DB.Where("id = ?", created.Id).Take(&archived).Error; err != nil {
		t.Fatalf("读回正式行失败：%v", err)
	}
	if archived.Title != title {
		t.Errorf("正式行标题被旧保存覆盖：%q，期望 %q", archived.Title, title)
	}
}

// TestPublishPlanArchiveDeleteFailureRollsBack 用触发器注入「删草稿失败」：
// 旧实现会吞掉 Delete 错误，留下 archives + archive_drafts 双行并继续推送；
// 现在必须整体回滚、返回错误，且故障解除后可以重新发布成功。
func TestPublishPlanArchiveDeleteFailureRollsBack(t *testing.T) {
	w, catId := newArchiveMoveTestSite(t)
	if dialect.Of(w.DB).Kind() != dialect.MySQL {
		t.Skip("删除失败注入用 MySQL 触发器实现")
	}
	title := fmt.Sprintf("删除失败注入-%d", time.Now().UnixNano())

	created, err := w.SaveArchive(&request.Archive{
		Title:       title,
		CategoryId:  catId,
		CategoryIds: library.Ptr([]uint{catId}),
		Draft:       true,
	})
	if err != nil {
		t.Fatalf("新建草稿失败：%v", err)
	}
	t.Cleanup(func() { cleanupArchiveMoveRows(t, w, created.Id) })

	trigger := fmt.Sprintf("trg_test_block_draft_delete_%d", created.Id)
	dropTrigger := func() {
		_ = w.DB.Exec("DROP TRIGGER IF EXISTS " + trigger).Error
	}
	dropTrigger()
	if err := w.DB.Exec("CREATE TRIGGER " + trigger +
		" BEFORE DELETE ON archive_drafts FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'injected delete failure'").Error; err != nil {
		t.Fatalf("创建删除失败注入触发器失败：%v", err)
	}
	t.Cleanup(dropTrigger)

	draft, err := w.GetArchiveDraftById(created.Id)
	if err != nil {
		t.Fatalf("读取草稿失败：%v", err)
	}
	err = w.PublishPlanArchive(draft)
	dropTrigger()
	if err == nil {
		t.Fatal("删除草稿失败时发布必须返回错误，不能静默成功并推送")
	}
	// 事务回滚：正式表不能留下半截行，草稿行必须原样保留
	assertSingleArchiveRow(t, w, created.Id, 1, 0, "删除失败回滚后")

	// 故障解除后重试应成功，且仍是单行
	draft, err = w.GetArchiveDraftById(created.Id)
	if err != nil {
		t.Fatalf("重试前读取草稿失败：%v", err)
	}
	if err := w.PublishPlanArchive(draft); err != nil {
		t.Fatalf("故障解除后重新发布失败：%v", err)
	}
	assertSingleArchiveRow(t, w, created.Id, 0, 1, "重新发布后")
}

func TestUpdateArchiveStatusMovesRowsAtomically(t *testing.T) {
	w, catId := newArchiveMoveTestSite(t)
	title := fmt.Sprintf("批量状态切换-%d", time.Now().UnixNano())

	created, err := w.SaveArchive(&request.Archive{
		Title:       title,
		CategoryId:  catId,
		CategoryIds: library.Ptr([]uint{catId}),
		Draft:       false,
	})
	if err != nil {
		t.Fatalf("新建正式文档失败：%v", err)
	}
	t.Cleanup(func() { cleanupArchiveMoveRows(t, w, created.Id) })
	assertSingleArchiveRow(t, w, created.Id, 0, 1, "新建正式文档")

	if err := w.UpdateArchiveStatus(&request.ArchiveStatusRequest{
		Ids:    []int64{created.Id},
		Status: config.ContentStatusDraft,
	}); err != nil {
		t.Fatalf("撤回发布失败：%v", err)
	}
	assertSingleArchiveRow(t, w, created.Id, 1, 0, "批量撤回发布")
	// 幂等：重复撤回不会多造行
	if err := w.UpdateArchiveStatus(&request.ArchiveStatusRequest{
		Ids:    []int64{created.Id},
		Status: config.ContentStatusDraft,
	}); err != nil {
		t.Fatalf("重复撤回失败：%v", err)
	}
	assertSingleArchiveRow(t, w, created.Id, 1, 0, "重复撤回发布")

	if err := w.UpdateArchiveStatus(&request.ArchiveStatusRequest{
		Ids:    []int64{created.Id},
		Status: config.ContentStatusOK,
	}); err != nil {
		t.Fatalf("批量发布失败：%v", err)
	}
	assertSingleArchiveRow(t, w, created.Id, 0, 1, "批量发布")
}

func TestTimeReleaseArchivesMovesRowAtomically(t *testing.T) {
	w, catId := newArchiveMoveTestSite(t)
	title := fmt.Sprintf("时间因子发布-%d", time.Now().UnixNano())

	created, err := w.SaveArchive(&request.Archive{
		Title:       title,
		CategoryId:  catId,
		CategoryIds: library.Ptr([]uint{catId}),
		Draft:       true,
	})
	if err != nil {
		t.Fatalf("新建草稿失败：%v", err)
	}
	t.Cleanup(func() { cleanupArchiveMoveRows(t, w, created.Id) })
	var oldSetting model.Setting
	hadSetting := w.DB.Where("`key` = ?", TimeFactorKey).Take(&oldSetting).Error == nil
	t.Cleanup(func() {
		if hadSetting {
			w.DB.Save(&oldSetting)
		} else {
			w.DB.Where("`key` = ?", TimeFactorKey).Delete(&model.Setting{})
		}
	})

	w.TimeReleaseArchives(&config.PluginTimeFactor{
		ReleaseOpen: true,
		DailyLimit:  100,
		ModuleIds:   []int64{1},
		EndTime:     23,
		Random:      false,
	})
	assertSingleArchiveRow(t, w, created.Id, 0, 1, "时间因子自动发布")
}
