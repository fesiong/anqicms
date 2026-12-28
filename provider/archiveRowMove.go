package provider

import (
	"errors"
	"log"
	"math/rand"
	"time"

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

// archiveRowMoveLockedHook 仅供回归测试在搬行事务「拿到行锁之后、写目标表之前」
// 插入确定性调度点；生产环境恒为 nil。
var archiveRowMoveLockedHook func(id int64)

// 搬行事务遇到可重试的并发冲突（MySQL 1213 死锁 / 1205 锁等待 / 1020 读一致性，
// PG 40P01/55P03/40001）时整段重跑的次数上限。
//
// 根因：REPEATABLE-READ 下「对缺失行 SELECT ... FOR UPDATE」拿到的是 gap 锁，
// 同一缺口里的并发搬行各自持 gap 锁再各自 INSERT，会触发 InnoDB 1213 死锁
// （两篇不同草稿同时发布、两篇已发布文档同时撤回/删除都会命中）。死锁是瞬时
// 冲突，整段事务重跑即可（同 provider/smsRetry.go 的模式）。
const archiveRowMoveMaxAttempts = 3

var archiveRowMoveRetryDelays = [...]time.Duration{20 * time.Millisecond, 60 * time.Millisecond}

func archiveRowMoveBackoff(attempt int) time.Duration {
	base := archiveRowMoveRetryDelays[len(archiveRowMoveRetryDelays)-1]
	if attempt >= 1 && attempt <= len(archiveRowMoveRetryDelays) {
		base = archiveRowMoveRetryDelays[attempt-1]
	}
	return base + time.Duration(rand.Int63n(int64(20*time.Millisecond)))
}

// runArchiveRowMoveTx 执行搬行事务；仅对可重试的数据库并发冲突重跑整段事务。
// fn 每次尝试都必须重置自己的结果变量（如 published/moved），保证重跑后
// 返回值只反映最后一次提交成功的那次尝试。
func runArchiveRowMoveTx(db *gorm.DB, fn func(tx *gorm.DB) error) error {
	var lastErr error
	for attempt := 1; attempt <= archiveRowMoveMaxAttempts; attempt++ {
		lastErr = db.Transaction(fn)
		if lastErr == nil {
			if attempt > 1 {
				log.Printf("文档搬行事务重试成功（第 %d 次尝试）", attempt)
			}
			return nil
		}
		if !dialect.IsRetryableTxError(lastErr) {
			return lastErr
		}
		if attempt == archiveRowMoveMaxAttempts {
			log.Printf("文档搬行事务重试 %d 次仍失败：%v", attempt, lastErr)
			return lastErr
		}
		log.Printf("文档搬行事务遇到可重试错误（第 %d 次尝试），退避后重试：%v", attempt, lastErr)
		time.Sleep(archiveRowMoveBackoff(attempt))
	}
	return lastErr
}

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

// archiveWriteUpdatedTime 决定写入时使用的 updated_time：updatedTime<=0 表示
// 「当前时间」，与旧实现 Save 的 autoUpdateTime 语义一致；时间因子发布需要按
// 间隔错峰时显式传入 curStamp。同时回写内存对象，确保提交后的增量 sitemap 等
// 副作用拿到的是新时间。
//
// ⚠️ exists=false 分支必须显式赋值：GORM 的 Create 只在字段为零值时补时间，
// 搬行时源行带着旧的 updated_time，不赋值会原样落库（sitemap lastmod 变旧）。
func archiveWriteUpdatedTime(archive *model.Archive, updatedTime int64) int64 {
	if updatedTime <= 0 {
		updatedTime = time.Now().Unix()
	}
	archive.UpdatedTime = updatedTime
	return updatedTime
}

// writeArchiveRow 写入正式表：不存在才 Create，存在只 UPDATE。
//
// ⚠️ 不能改用 Save：GORM 的 Save 在主键非零时先 UPDATE，影响 0 行时会补一条
// INSERT ... ON CONFLICT（SkipHooks），正是草稿行/正式行被复活的根源。
func writeArchiveRow(tx *gorm.DB, archive *model.Archive, exists bool, updatedTime int64) error {
	archiveWriteUpdatedTime(archive, updatedTime)
	if !exists {
		return tx.Create(archive).Error
	}
	return tx.Model(archive).Select("*").Updates(archive).Error
}

// writeArchiveDraftRow 写入草稿表：exists=false 用 Create（触发 BeforeCreate
// 分配 ID），exists=true 只 UPDATE（同样避免 Save 的反插）。
func writeArchiveDraftRow(tx *gorm.DB, draft *model.ArchiveDraft, exists bool, updatedTime int64) error {
	archiveWriteUpdatedTime(&draft.Archive, updatedTime)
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
	err := runArchiveRowMoveTx(w.DB, func(tx *gorm.DB) error {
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
			if err := writeArchiveRow(tx, &draft.Archive, state.archiveExists, 0); err != nil {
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
		return writeArchiveDraftRow(tx, draft, state.draftExists, 0)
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
	if archiveRowMoveLockedHook != nil {
		archiveRowMoveLockedHook(draft.Id)
	}
	if !state.draftExists {
		return false, nil
	}
	if err := writeArchiveRow(tx, &draft.Archive, state.archiveExists, 0); err != nil {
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
	err := runArchiveRowMoveTx(w.DB, func(tx *gorm.DB) error {
		// 重试时重新开始：结果只反映最后一次提交成功的尝试。
		moved = false
		state, err := lockArchiveRowState(tx, archive.Id)
		if err != nil {
			return err
		}
		if !state.archiveExists {
			// 已被并发撤回/删除：幂等跳过，不能再凭空造一条草稿
			return nil
		}
		if err := writeArchiveDraftRow(tx, draft, state.draftExists, 0); err != nil {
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
