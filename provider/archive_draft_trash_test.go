package provider

import (
	"fmt"
	"testing"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 草稿/待发布文档的「删除」必须先进回收站（status=99），保留 archive_data 等内容，
// 只有回收站里的再次删除才物理清理。这里锁住三条：
//  1. status=0（草稿）与 status=2（待发布）移入回收站后行还在、内容还在；
//  2. 重复移入回收站是幂等的，且不刷新 updated_time（不延长 30 天保留期）；
//  3. 行已被并发发布到正式表后，旧对象移入回收站必须返回未命中，不能动正式表行。
func TestTrashArchiveDraftMovesToRecycleAndKeepsData(t *testing.T) {
	w, catId := newArchiveMoveTestSite(t)

	for _, initialStatus := range []uint{config.ContentStatusDraft, config.ContentStatusPlan} {
		t.Run(fmt.Sprintf("status=%d", initialStatus), func(t *testing.T) {
			title := fmt.Sprintf("回收站草稿-%d", time.Now().UnixNano())
			created, err := w.SaveArchive(&request.Archive{
				Title:       title,
				Content:     "回收站保留内容",
				CategoryId:  catId,
				CategoryIds: library.Ptr([]uint{catId}),
				Draft:       true,
			})
			if err != nil {
				t.Fatalf("新建草稿失败：%v", err)
			}
			t.Cleanup(func() { cleanupArchiveMoveRows(t, w, created.Id) })

			if initialStatus != config.ContentStatusDraft {
				if err := w.DB.Model(&model.ArchiveDraft{}).Where("id = ?", created.Id).
					UpdateColumn("status", initialStatus).Error; err != nil {
					t.Fatalf("设置初始状态失败：%v", err)
				}
			}

			draft, err := w.GetArchiveDraftById(created.Id)
			if err != nil {
				t.Fatalf("读取草稿失败：%v", err)
			}
			moved, err := w.TrashArchiveDraft(draft)
			if err != nil {
				t.Fatalf("移入回收站失败：%v", err)
			}
			if !moved {
				t.Fatal("移入回收站应命中草稿行")
			}
			if draft.Status != config.ContentStatusDelete {
				t.Errorf("内存对象 state = %d，期望 %d", draft.Status, config.ContentStatusDelete)
			}

			var row model.ArchiveDraft
			if err := w.DB.Where("id = ?", created.Id).Take(&row).Error; err != nil {
				t.Fatalf("回收站行应保留在 archive_drafts：%v", err)
			}
			if row.Status != config.ContentStatusDelete {
				t.Errorf("库中 status = %d，期望 %d", row.Status, config.ContentStatusDelete)
			}
			var dataCount int64
			w.DB.Model(&model.ArchiveData{}).Where("id = ?", created.Id).Count(&dataCount)
			if dataCount != 1 {
				t.Errorf("移入回收站不应删除 archive_data，实际行数 %d", dataCount)
			}
			assertSingleArchiveRow(t, w, created.Id, 1, 0, "移入回收站后")

			// 幂等：再次移入回收站仍返回命中，且不会刷新 updated_time
			if err := w.DB.Model(&model.ArchiveDraft{}).Where("id = ?", created.Id).
				UpdateColumn("updated_time", int64(1000)).Error; err != nil {
				t.Fatalf("改写 updated_time 失败：%v", err)
			}
			again, err := w.GetArchiveDraftById(created.Id)
			if err != nil {
				t.Fatalf("读取回收站行失败：%v", err)
			}
			moved, err = w.TrashArchiveDraft(again)
			if err != nil || !moved {
				t.Fatalf("重复移入应幂等成功，moved=%v err=%v", moved, err)
			}
			var after model.ArchiveDraft
			if err := w.DB.Where("id = ?", created.Id).Take(&after).Error; err != nil {
				t.Fatalf("读取回收站行失败：%v", err)
			}
			if after.UpdatedTime != 1000 {
				t.Errorf("重复移入回收站不应刷新 updated_time，实际 %d", after.UpdatedTime)
			}

			// 只有彻底删除才清理行与内容
			if err := w.DeleteArchiveDraft(&after); err != nil {
				t.Fatalf("彻底删除失败：%v", err)
			}
			assertSingleArchiveRow(t, w, created.Id, 0, 0, "彻底删除后")
			w.DB.Model(&model.ArchiveData{}).Where("id = ?", created.Id).Count(&dataCount)
			if dataCount != 0 {
				t.Errorf("彻底删除后 archive_data 应清空，实际行数 %d", dataCount)
			}
		})
	}
}

func TestTrashArchiveDraftSkipsRowAlreadyPublishedOrMissing(t *testing.T) {
	w, catId := newArchiveMoveTestSite(t)

	// 并发发布：读取草稿后、删除前被发布到正式表，旧草稿对象不能再把正式文档弄丢
	created, err := w.SaveArchive(&request.Archive{
		Title:       fmt.Sprintf("并发发布回收站-%d", time.Now().UnixNano()),
		CategoryId:  catId,
		CategoryIds: library.Ptr([]uint{catId}),
		Draft:       true,
	})
	if err != nil {
		t.Fatalf("新建草稿失败：%v", err)
	}
	t.Cleanup(func() { cleanupArchiveMoveRows(t, w, created.Id) })
	stale, err := w.GetArchiveDraftById(created.Id)
	if err != nil {
		t.Fatalf("读取草稿失败：%v", err)
	}
	if err := w.PublishPlanArchive(stale); err != nil {
		t.Fatalf("发布失败：%v", err)
	}

	moved, err := w.TrashArchiveDraft(stale)
	if err != nil {
		t.Fatalf("已发布行移入回收站不应报错：%v", err)
	}
	if moved {
		t.Fatal("已发布到正式表的文档不能再被移入回收站")
	}
	assertSingleArchiveRow(t, w, created.Id, 0, 1, "已发布后旧草稿移入回收站")

	// 不存在的行同样返回未命中
	missing := &model.ArchiveDraft{Archive: model.Archive{Id: -1}}
	moved, err = w.TrashArchiveDraft(missing)
	if err != nil {
		t.Fatalf("不存在的行移入回收站不应报错：%v", err)
	}
	if moved {
		t.Fatal("不存在的行应返回未命中")
	}
}
