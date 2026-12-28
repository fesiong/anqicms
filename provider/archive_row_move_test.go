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

// TestConcurrentPublishDifferentDraftsBothSucceed 锁住 gap 锁死锁的重试：
// REPEATABLE-READ 下，两篇新草稿（ID 都落在 archives 的同一个 supremum gap）
// 同时发布时，各自对缺失的 archives 行 FOR UPDATE 拿到 gap 锁，再各自 INSERT
// 会触发 InnoDB 1213 死锁。搬行事务必须整段重试，最终两篇都成功且两表各一行。
func TestConcurrentPublishDifferentDraftsBothSucceed(t *testing.T) {
	w, catId := newArchiveMoveTestSite(t)
	suffix := time.Now().UnixNano()
	createDraft := func(label string) *model.ArchiveDraft {
		arc, err := w.SaveArchive(&request.Archive{
			Title:       fmt.Sprintf("并发发布-%s-%d", label, suffix),
			CategoryId:  catId,
			CategoryIds: library.Ptr([]uint{catId}),
			Draft:       true,
		})
		if err != nil {
			t.Fatalf("新建草稿 %s 失败：%v", label, err)
		}
		t.Cleanup(func() { cleanupArchiveMoveRows(t, w, arc.Id) })
		draft, err := w.GetArchiveDraftById(arc.Id)
		if err != nil {
			t.Fatalf("读取草稿 %s 失败：%v", label, err)
		}
		return draft
	}
	d1 := createDraft("一")
	d2 := createDraft("二")

	var maxArchiveId int64
	if err := w.DB.Model(&model.Archive{}).Select("COALESCE(MAX(id), 0)").Scan(&maxArchiveId).Error; err != nil {
		t.Fatalf("读取 archives 最大 ID 失败：%v", err)
	}
	if d1.Id <= maxArchiveId || d2.Id <= maxArchiveId {
		t.Fatalf("测试前提不成立：新草稿 ID 应大于 archives 最大 ID（%d），实际 d1=%d d2=%d", maxArchiveId, d1.Id, d2.Id)
	}

	// 调度点：两个事务都拿到行锁（含 archives 同一缺口 gap 锁）后再同时写目标表。
	// 每个 ID 只拦第一次尝试，重试不再等待（否则重试会等不到第二个参与者）。
	var seen sync.Map
	ready := make(chan int64, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once
	closeRelease := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(closeRelease)
	prevHook := archiveRowMoveLockedHook
	archiveRowMoveLockedHook = func(id int64) {
		if id != d1.Id && id != d2.Id {
			return
		}
		if _, loaded := seen.LoadOrStore(id, true); loaded {
			return
		}
		ready <- id
		<-release
	}
	t.Cleanup(func() { archiveRowMoveLockedHook = prevHook })

	errs := make(chan error, 2)
	publish := func(d *model.ArchiveDraft) {
		errs <- w.PublishPlanArchive(d)
	}
	go publish(d1)
	go publish(d2)

	for i := 0; i < 2; i++ {
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			closeRelease()
			t.Fatal("并发发布未走到事务加锁后的调度点")
		}
	}
	closeRelease()
	for i := 0; i < 2; i++ {
		select {
		case err := <-errs:
			if err != nil {
				t.Fatalf("并发发布应通过重试成功，实际 err=%v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("并发发布未返回")
		}
	}
	assertSingleArchiveRow(t, w, d1.Id, 0, 1, "并发发布草稿一")
	assertSingleArchiveRow(t, w, d2.Id, 0, 1, "并发发布草稿二")
}

// TestArchiveMoveRefreshesUpdatedTime 锁住换表写入的 updated_time：
// 旧实现 Save 会走 autoUpdateTime 刷新为当前时间；改用 Create 后 GORM 只在
// 零值补时间，源行携带的旧 updated_time 会原样落库，导致 sitemap lastmod 变旧。
func TestArchiveMoveRefreshesUpdatedTime(t *testing.T) {
	w, catId := newArchiveMoveTestSite(t)
	oldTime := time.Now().AddDate(0, 0, -10).Unix()

	backdateDraft := func(id int64) {
		t.Helper()
		if err := w.DB.Model(&model.ArchiveDraft{}).Where("`id` = ?", id).
			UpdateColumn("updated_time", oldTime).Error; err != nil {
			t.Fatalf("回退草稿 updated_time 失败：%v", err)
		}
	}
	assertRecent := func(label string, archiveId int64, inMemory int64) {
		t.Helper()
		before := time.Now().Add(-5 * time.Second).Unix()
		if inMemory < before {
			t.Fatalf("%s：返回对象 UpdatedTime=%d 未刷新（旧值 %d）", label, inMemory, oldTime)
		}
		var row model.Archive
		if err := w.DB.Where("`id` = ?", archiveId).Take(&row).Error; err != nil {
			t.Fatalf("%s：读取正式行失败：%v", label, err)
		}
		if row.UpdatedTime < before {
			t.Fatalf("%s：archives.updated_time=%d 未刷新（旧值 %d）", label, row.UpdatedTime, oldTime)
		}
	}

	// 路径一：编辑草稿后经 SaveArchive 发布（跨表 Create 写入 archives）
	created, err := w.SaveArchive(&request.Archive{
		Title:       fmt.Sprintf("刷新时间保存发布-%d", time.Now().UnixNano()),
		CategoryId:  catId,
		CategoryIds: library.Ptr([]uint{catId}),
		Draft:       true,
	})
	if err != nil {
		t.Fatalf("新建草稿失败：%v", err)
	}
	t.Cleanup(func() { cleanupArchiveMoveRows(t, w, created.Id) })
	backdateDraft(created.Id)
	published, err := w.SaveArchive(&request.Archive{Id: created.Id, Draft: false})
	if err != nil {
		t.Fatalf("SaveArchive 发布失败：%v", err)
	}
	assertRecent("SaveArchive 发布", created.Id, published.UpdatedTime)

	// 路径二：定时发布 / 后台发布 / 回收站恢复共用的 PublishPlanArchive
	created2, err := w.SaveArchive(&request.Archive{
		Title:       fmt.Sprintf("刷新时间计划发布-%d", time.Now().UnixNano()),
		CategoryId:  catId,
		CategoryIds: library.Ptr([]uint{catId}),
		Draft:       true,
	})
	if err != nil {
		t.Fatalf("新建第二篇草稿失败：%v", err)
	}
	t.Cleanup(func() { cleanupArchiveMoveRows(t, w, created2.Id) })
	backdateDraft(created2.Id)
	loaded, err := w.GetArchiveDraftById(created2.Id)
	if err != nil {
		t.Fatalf("读取第二篇草稿失败：%v", err)
	}
	if err := w.PublishPlanArchive(loaded); err != nil {
		t.Fatalf("PublishPlanArchive 发布失败：%v", err)
	}
	assertRecent("PublishPlanArchive 发布", created2.Id, loaded.UpdatedTime)

	// 路径三：撤回/移入回收站（换表 Create 写入 archive_drafts）同样刷新时间，
	// 避免回收站 30 天清理拿旧时间提前永久删除刚撤回的文章。
	t.Cleanup(func() { cleanupArchiveMoveRows(t, w, created.Id) })
	var archived model.Archive
	if err := w.DB.Where("`id` = ?", created.Id).Take(&archived).Error; err != nil {
		t.Fatalf("读取待删除正式行失败：%v", err)
	}
	w.DB.Model(&model.Archive{}).Where("`id` = ?", created.Id).UpdateColumn("updated_time", oldTime)
	if err := w.DeleteArchive(&archived); err != nil {
		t.Fatalf("DeleteArchive 失败：%v", err)
	}
	var draftRow model.ArchiveDraft
	if err := w.DB.Where("`id` = ?", created.Id).Take(&draftRow).Error; err != nil {
		t.Fatalf("读取回收站草稿失败：%v", err)
	}
	if draftRow.UpdatedTime < time.Now().Add(-5*time.Second).Unix() {
		t.Fatalf("DeleteArchive 后 archive_drafts.updated_time=%d 未刷新（旧值 %d）", draftRow.UpdatedTime, oldTime)
	}
}

func TestTimeReleaseArchivesMovesRowAtomically(t *testing.T) {
	w, catId := newArchiveMoveTestSite(t)
	title := fmt.Sprintf("时间因子发布-%d", time.Now().UnixNano())

	// 隔离候选：TimeReleaseArchives 按 status=0、module_id IN (1)、id asc 取前
	// limit（最多 200）条。开发库里的真实草稿不能被测试误发布，所以：
	// 1) 本测试目标用独立分类，并通过 CategoryIds 排除其它所有分类（含 0）；
	// 2) 预插一条 id 更小、位于被排除分类的草稿作反向对照，确认它保持原状；
	// 3) 若仍有匹配筛选的孤儿行，临时移出候选并在测试结束恢复。
	decoyCat := model.Category{
		Title:    fmt.Sprintf("时间因子隔离分类-%d", time.Now().UnixNano()),
		UrlToken: fmt.Sprintf("trf-decoy-%d", time.Now().UnixNano()),
		ModuleId: 1,
		Type:     config.CategoryTypeArchive,
		Status:   config.ContentStatusOK,
	}
	if err := w.DB.Create(&decoyCat).Error; err != nil {
		t.Fatalf("创建反向对照分类失败：%v", err)
	}
	w.DeleteCacheCategories()
	t.Cleanup(func() {
		w.DB.Unscoped().Delete(&model.Category{}, decoyCat.Id)
		w.DeleteCacheCategories()
	})

	decoy, err := w.SaveArchive(&request.Archive{
		Title:       fmt.Sprintf("时间因子反向对照-%d", time.Now().UnixNano()),
		CategoryId:  decoyCat.Id,
		CategoryIds: library.Ptr([]uint{decoyCat.Id}),
		Draft:       true,
	})
	if err != nil {
		t.Fatalf("新建反向对照草稿失败：%v", err)
	}
	t.Cleanup(func() { cleanupArchiveMoveRows(t, w, decoy.Id) })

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

	var excludedCats []int64
	if err := w.DB.Model(&model.Category{}).Where("`id` <> ?", catId).Pluck("id", &excludedCats).Error; err != nil {
		t.Fatalf("读取待排除分类失败：%v", err)
	}
	excludedCats = append(excludedCats, 0)

	var strays []struct {
		Id     int64 `gorm:"column:id"`
		Status uint  `gorm:"column:status"`
	}
	if err := w.DB.Model(&model.ArchiveDraft{}).
		Select("id", "status").
		Where("`status` = ? and `id` <> ?", config.ContentStatusDraft, created.Id).
		Where("`module_id` IN (?)", []int64{1}).
		Where("`category_id` NOT IN (?)", excludedCats).
		Find(&strays).Error; err != nil {
		t.Fatalf("读取干扰草稿失败：%v", err)
	}
	if len(strays) > 0 {
		strayIds := make([]int64, 0, len(strays))
		for _, s := range strays {
			strayIds = append(strayIds, s.Id)
		}
		if err := w.DB.Model(&model.ArchiveDraft{}).Where("`id` IN (?)", strayIds).
			Update("status", config.ContentStatusPlan).Error; err != nil {
			t.Fatalf("临时移出干扰草稿失败：%v", err)
		}
		t.Cleanup(func() {
			for _, s := range strays {
				w.DB.Model(&model.ArchiveDraft{}).Where("`id` = ?", s.Id).
					UpdateColumn("status", s.Status)
			}
		})
	}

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
		CategoryIds: excludedCats,
		EndTime:     23,
		Random:      false,
	})
	assertSingleArchiveRow(t, w, created.Id, 0, 1, "时间因子自动发布")
	// 反向对照：id 更小但被 CategoryIds 排除的草稿不能被发布，保持原状。
	assertSingleArchiveRow(t, w, decoy.Id, 1, 0, "被排除分类的草稿")
	decoyDraft, err := w.GetArchiveDraftById(decoy.Id)
	if err != nil {
		t.Fatalf("读取被排除草稿失败：%v", err)
	}
	if decoyDraft.Status != config.ContentStatusDraft {
		t.Errorf("被排除草稿 status = %d，期望保持 %d", decoyDraft.Status, config.ContentStatusDraft)
	}
}
