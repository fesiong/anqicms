package provider

import (
	"fmt"
	"testing"
	"time"

	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// ── 草稿发布默认取当前时间（2026-12-30）────────────────────────────────
//
// 用户反馈：草稿箱里的文档重新打开编辑时，发布时间沿用存草稿那一刻的旧时间，
// 发布时忘记改就会发成草稿创建日期。发布草稿且未显式指定 created_time 时，
// 应默认取当前时间；显式指定的时间、更新已发布文档、继续存草稿都不能被动到。

func newDraftPublishTimeDraft(t *testing.T) (*Website, *model.Archive, int64) {
	t.Helper()
	w, catId := newArchiveMoveTestSite(t)
	title := fmt.Sprintf("草稿发布时间-%d", time.Now().UnixNano())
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
	old := time.Now().Unix() - 2*86400
	if err := w.DB.Model(&model.ArchiveDraft{}).Where("id = ?", created.Id).UpdateColumn("created_time", old).Error; err != nil {
		t.Fatalf("回填草稿旧创建时间失败：%v", err)
	}
	return w, created, old
}

func TestPublishDraftDefaultsCreatedTimeToNow(t *testing.T) {
	w, created, old := newDraftPublishTimeDraft(t)

	before := time.Now().Unix()
	published, err := w.SaveArchive(&request.Archive{Id: created.Id, Draft: false})
	after := time.Now().Unix()
	if err != nil {
		t.Fatalf("发布草稿失败：%v", err)
	}
	if published.CreatedTime == old || published.CreatedTime < before || published.CreatedTime > after {
		t.Fatalf("发布草稿的发布时间 = %d，期望当前时间区间 [%d,%d]（旧值 %d 不得沿用）",
			published.CreatedTime, before, after, old)
	}
	var archive model.Archive
	if err := w.DB.Where("id = ?", created.Id).Take(&archive).Error; err != nil {
		t.Fatalf("读回已发布文档失败：%v", err)
	}
	if archive.CreatedTime < before || archive.CreatedTime > after {
		t.Fatalf("库里发布时间 = %d，期望当前时间区间 [%d,%d]", archive.CreatedTime, before, after)
	}
}

func TestPublishDraftKeepsExplicitCreatedTime(t *testing.T) {
	w, created, _ := newDraftPublishTimeDraft(t)
	explicit := time.Now().Unix() - 3600
	published, err := w.SaveArchive(&request.Archive{Id: created.Id, Draft: false, CreatedTime: explicit})
	if err != nil {
		t.Fatalf("发布草稿失败：%v", err)
	}
	if published.CreatedTime != explicit {
		t.Fatalf("显式指定的发布时间 = %d，期望保留 %d", published.CreatedTime, explicit)
	}
}

func TestPublishDraftResaveDraftKeepsCreatedTime(t *testing.T) {
	w, created, old := newDraftPublishTimeDraft(t)
	if _, err := w.SaveArchive(&request.Archive{Id: created.Id, Title: created.Title + "-v2", Draft: true}); err != nil {
		t.Fatalf("继续存草稿失败：%v", err)
	}
	var draft model.ArchiveDraft
	if err := w.DB.Where("id = ?", created.Id).Take(&draft).Error; err != nil {
		t.Fatalf("读回草稿失败：%v", err)
	}
	if draft.CreatedTime != old {
		t.Fatalf("继续存草稿后发布时间 = %d，期望保持 %d", draft.CreatedTime, old)
	}
}

func TestUpdatePublishedArchiveKeepsCreatedTime(t *testing.T) {
	w, created, _ := newDraftPublishTimeDraft(t)
	explicit := time.Now().Unix() - 3600
	published, err := w.SaveArchive(&request.Archive{Id: created.Id, Draft: false, CreatedTime: explicit})
	if err != nil {
		t.Fatalf("发布草稿失败：%v", err)
	}
	updated, err := w.SaveArchive(&request.Archive{Id: created.Id, Title: published.Title + "-改"})
	if err != nil {
		t.Fatalf("更新已发布文档失败：%v", err)
	}
	if updated.CreatedTime != explicit {
		t.Fatalf("更新已发布文档后发布时间 = %d，期望保持 %d", updated.CreatedTime, explicit)
	}
}
