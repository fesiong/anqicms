package provider

import (
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// ── 草稿表 ↔ 正式表的搬行护栏 ───────────────────────────────────────────
//
// archives 只放已发布文档，archive_drafts 放草稿/计划/回收站，两表共享同一
// ID。搬行过去是「Save 目标表 → Delete 源表」两条独立语句且错误被吞：
//
//  1. 并发保存草稿与定时发布交错时，保存请求手里拿着旧草稿，GORM 的 Save
//     在主键行已被发布路径删掉后会退化成 INSERT，把草稿行复活 —— 于是
//     archives 和 archive_drafts 同时存在同一篇文档（已推送，却还在草稿箱）。
//  2. Delete 失败被忽略时同样留下两行，下一轮定时任务还会再次选中它重复推送。
//
// 现在所有搬行统一走这里：单个事务、固定顺序行锁（草稿 → 正式）、UPDATE/
// CREATE 分离（绝不反插）、Delete 校验影响行数；推送等副作用只在提交后触发。

// errArchiveRowStateChanged 表示保存/发布期间同一 ID 的行已被并发请求移到
// 另一张表（典型：正在保存草稿时，定时任务刚把它发布）。调用方应提示重试，
// 不能把内存里的旧草稿重新插回草稿表。
var errArchiveRowStateChanged = errors.New("文档状态已发生变化，请刷新后重试")

// archiveSaveReadHook 仅供回归测试在 SaveArchive「读完初始行之后、写库之前」
// 插入确定性调度点；生产环境恒为 nil。
var archiveSaveReadHook func(id int64)

type archiveRowState struct {
	draftExists   bool
	draftStatus   uint
	archiveExists bool
}

// lockArchiveRowState 在事务内锁定同一 ID 的两张表行（先草稿后正式），只取
// 行是否存在与草稿状态。锁顺序必须与所有搬行路径一致，否则会交叉死锁。
func lockArchiveRowState(tx *gorm.DB, id int64) (archiveRowState, error) {
	var state archiveRowState
	if id <= 0 {
		return state, nil
	}
	type draftRow struct {
		Id     int64 `gorm:"column:id"`
		Status uint  `gorm:"column:status"`
	}
	var drafts []draftRow
	if err := tx.Model(&model.ArchiveDraft{}).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id", "status").
		Where(dialect.Q(tx, "`id` = ?"), id).
		Limit(1).Find(&drafts).Error; err != nil {
		return state, err
	}
	if len(drafts) > 0 {
		state.draftExists = true
		state.draftStatus = drafts[0].Status
	}

	var archives []struct {
		Id int64 `gorm:"column:id"`
	}
	if err := tx.Model(&model.Archive{}).
		Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id").
		Where(dialect.Q(tx, "`id` = ?"), id).
		Limit(1).Find(&archives).Error; err != nil {
		return state, err
	}
	state.archiveExists = len(archives) > 0
	return state, nil
}

// writeArchiveRow 写入正式表：不存在才 Create，存在只 UPDATE。
//
// ⚠️ 不能改用 Save：GORM 的 Save 在主键非零时先 UPDATE，影响 0 行时会补一条
// INSERT ... ON CONFLICT（SkipHooks），正是草稿行/正式行被复活的根源。
func writeArchiveRow(tx *gorm.DB, archive *model.Archive, exists bool) error {
	if !exists {
		return tx.Create(archive).Error
	}
	return tx.Model(archive).Select("*").Updates(archive).Error
}

// writeArchiveDraftRow 写入草稿表：exists=false 用 Create（触发 BeforeCreate
// 分配 ID），exists=true 只 UPDATE（同样避免 Save 的反插）。
func writeArchiveDraftRow(tx *gorm.DB, draft *model.ArchiveDraft, exists bool) error {
	if !exists {
		return tx.Create(draft).Error
	}
	return tx.Model(draft).Select("*").Updates(draft).Error
}

func deleteArchiveDraftRow(tx *gorm.DB, id int64) error {
	res := tx.Where(dialect.Q(tx, "`id` = ?"), id).Delete(&model.ArchiveDraft{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errArchiveRowStateChanged
	}
	return nil
}

func deleteArchiveRow(tx *gorm.DB, id int64) error {
	res := tx.Where(dialect.Q(tx, "`id` = ?"), id).Delete(&model.Archive{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return errArchiveRowStateChanged
	}
	return nil
}

// archiveSavePosition 记录 SaveArchive 初始读取时看到的状态。
type archiveSavePosition struct {
	isNewRow             bool // id=0，或 id>0 但两张表都没有
	initialDraftExists   bool
	initialArchiveExists bool
}

// persistArchiveSaveRows 在单个事务内决定/写入最终表，并原子删除另一张表的行。
// 返回最终是否处于已发布状态。
func (w *Website) persistArchiveSaveRows(draft *model.ArchiveDraft, pos archiveSavePosition) (bool, error) {
	publish := draft.Status == config.ContentStatusOK
	err := w.DB.Transaction(func(tx *gorm.DB) error {
		if pos.isNewRow {
			if publish {
				if draft.Id == 0 {
					draft.Id = model.GetNextArchiveId(tx, false)
				}
				return tx.Create(&draft.Archive).Error
			}
			return tx.Create(draft).Error
		}

		state, err := lockArchiveRowState(tx, draft.Id)
		if err != nil {
			return err
		}
		// 初始读到的草稿行在提交前消失 = 期间被并发发布/删除。
		// 不能把草稿插回来，也不能悄悄覆盖刚发布的结果，提示重试。
		if pos.initialDraftExists && !state.draftExists {
			return errArchiveRowStateChanged
		}
		if pos.initialArchiveExists && !state.archiveExists && !state.draftExists {
			return errArchiveRowStateChanged
		}
		if publish {
			if err := writeArchiveRow(tx, &draft.Archive, state.archiveExists); err != nil {
				return err
			}
			if state.draftExists {
				return deleteArchiveDraftRow(tx, draft.Id)
			}
			return nil
		}
		// 目标不是正式稿（草稿/计划/回收站）：先把正式行撤回，再写草稿表
		if state.archiveExists {
			if err := deleteArchiveRow(tx, draft.Id); err != nil {
				return err
			}
		}
		return writeArchiveDraftRow(tx, draft, state.draftExists)
	})
	if err != nil {
		return false, err
	}
	return publish, nil
}

// publishDraftRowTx 在事务内把草稿行搬到正式表，返回是否真的搬了。
// 草稿行已不存在（被并发发布/删除）时返回 false，调用方不得再执行推送等副作用。
func (w *Website) publishDraftRowTx(tx *gorm.DB, draft *model.ArchiveDraft) (bool, error) {
	state, err := lockArchiveRowState(tx, draft.Id)
	if err != nil {
		return false, err
	}
	if !state.draftExists {
		return false, nil
	}
	if err := writeArchiveRow(tx, &draft.Archive, state.archiveExists); err != nil {
		return false, err
	}
	if err := deleteArchiveDraftRow(tx, draft.Id); err != nil {
		return false, err
	}
	return true, nil
}

// persistRetractedArchive 在事务内把正式行撤回成草稿行（含回收站/撤回发布）。
// 返回是否真的搬了。
func (w *Website) persistRetractedArchive(archive *model.Archive, status uint) (bool, error) {
	draft := &model.ArchiveDraft{
		Archive: *archive,
		Status:  status,
	}
	moved := false
	err := w.DB.Transaction(func(tx *gorm.DB) error {
		state, err := lockArchiveRowState(tx, archive.Id)
		if err != nil {
			return err
		}
		if !state.archiveExists {
			// 已被并发撤回/删除：幂等跳过，不能再凭空造一条草稿
			return nil
		}
		if err := writeArchiveDraftRow(tx, draft, state.draftExists); err != nil {
			return err
		}
		if err := deleteArchiveRow(tx, archive.Id); err != nil {
			return err
		}
		moved = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return moved, nil
}
