package provider

import (
	"context"
	"kandaoni.com/anqicms/library/dialect"
	"log"
	"math/rand"
	"sync"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

var timeFactorTaskLocks sync.Map

func (w *Website) TryToRunTimeFactor() {
	value, _ := timeFactorTaskLocks.LoadOrStore(w.Id, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	if !mu.TryLock() {
		log.Printf("site %d: skipping overlapping time factor task", w.Id)
		return
	}
	defer mu.Unlock()

	if w.PluginTimeFactor == nil || (!w.PluginTimeFactor.Open && !w.PluginTimeFactor.ReleaseOpen) {
		return
	}

	// 开始尝试执行更新任务
	if len(w.PluginTimeFactor.ModuleIds) == 0 {
		return
	}

	w.TimeRenewArchives(w.PluginTimeFactor)

	w.TimeReleaseArchives(w.PluginTimeFactor)
}

func (w *Website) TimeRenewArchives(setting *config.PluginTimeFactor) {
	if !setting.Open {
		return
	}
	if len(setting.Types) == 0 {
		return
	}
	if setting.StartDay == 0 {
		return
	}
	if setting.UpdateRunning {
		return
	}
	setting.UpdateRunning = true
	defer func() {
		setting.UpdateRunning = false
	}()
	if setting.TodayUpdate > 0 && time.Unix(setting.LastUpdate, 0).Day() != time.Now().Day() {
		setting.TodayUpdate = 0
		// 更新数量
		_ = w.SaveSettingValue(TimeFactorKey, setting)
	}
	// 计算每篇间隔
	if setting.DailyUpdate > 0 && setting.TodayUpdate >= setting.DailyUpdate {
		return
	}
	if setting.EndTime == 0 {
		setting.EndTime = 23
	}
	var diffSecond = 1
	if setting.DailyUpdate > 0 {
		diffSecond = (setting.EndTime + 1 - setting.StartTime) * 3600 / setting.DailyUpdate
	}
	if diffSecond < 1 {
		diffSecond = 1
	}
	nowStamp := time.Now().Unix()
	if setting.DailyUpdate > 0 && setting.LastUpdate > nowStamp+int64(diffSecond) {
		// 间隔未到
		return
	}

	db := w.DB.Model(&model.Archive{}).Limit(100)
	if len(setting.ModuleIds) == 1 {
		db = db.Where("module_id = ?", setting.ModuleIds[0])
	} else {
		db = db.Where("module_id IN (?)", setting.ModuleIds)
	}
	if len(setting.CategoryIds) > 0 {
		db = db.Where("category_id NOT IN (?)", setting.CategoryIds)
	}
	startStamp := time.Now().AddDate(0, 0, -setting.StartDay).Unix()
	for _, field := range setting.Types {
		if field == "created_time" {
			db = db.Where(dialect.Q(db, "`created_time` < ?"), startStamp)
		}
		if field == "updated_time" {
			db = db.Where(dialect.Q(db, "`updated_time` < ?"), startStamp)
		}
	}
	addStamp := time.Now()
	if setting.EndDay > 0 {
		addStamp = addStamp.AddDate(0, 0, -setting.EndDay)
	}
	updateFields := map[string]interface{}{}
	for _, field := range setting.Types {
		if field == "created_time" {
			updateFields["created_time"] = addStamp.Unix()
		}
		if field == "updated_time" {
			updateFields["updated_time"] = addStamp.Unix()
		}
	}
	var archives []*model.Archive
	db.Find(&archives)
	spend := 0
	if len(archives) > 0 {
		for _, archive := range archives {
			// 更新时间
			w.DB.Model(archive).UpdateColumns(updateFields)
			if setting.DoPublish {
				archive.Link = w.GetUrl("archive", archive, 0)
				// 重新推送
				go w.PushArchives([]string{archive.Link})
				// 清除缓存
				w.DeleteArchiveCache(archive.Id, archive.UrlToken, archive.Link)
				w.DeleteArchiveExtraCache(archive.Id)
			}
			// 如果有限制时间，则在这里进行等待，并且小于1分钟，才进行等待
			if setting.DailyUpdate > 0 {
				spend += diffSecond
				if spend > 60 {
					// 超过1分钟，就退出
					return
				}
				if diffSecond < 60 {
					time.Sleep(time.Second * time.Duration(diffSecond))
				}
			}
			// 对下一次更新的文章增加 diffSecond
			addStamp = addStamp.Add(time.Second * time.Duration(diffSecond))
			if _, ok := updateFields["created_time"]; ok {
				updateFields["created_time"] = addStamp.Unix()
			}
			if _, ok := updateFields["updated_time"]; ok {
				updateFields["updated_time"] = addStamp.Unix()
			}
		}
	}
}

func (w *Website) TimeReleaseArchives(setting *config.PluginTimeFactor) {
	if !setting.ReleaseOpen {
		return
	}
	if setting.TodayCount > 0 && time.UnixMilli(setting.LastSent).Day() != time.Now().Day() {
		setting.TodayCount = 0
		// 更新数量
		_ = w.SaveSettingValue(TimeFactorKey, setting)
	}
	if setting.StartTime > 0 && time.Now().Hour() < setting.StartTime {
		return
	}
	if setting.EndTime > 0 && time.Now().Hour() > setting.EndTime {
		return
	}
	// 计算每篇间隔
	if setting.TodayCount >= setting.DailyLimit {
		return
	}
	if setting.EndTime == 0 {
		setting.EndTime = 23
	}

	// 修正数量，比如一天发布10000篇，平均每小时发布417篇，但现在时间已经是中午了，实际已发布可能为0，则接下来的每次发布量需要增加，才能保证当天发完
	now := time.Now()

	// 计算当天剩余的结束时间点（毫秒时间戳）
	endTimeToday := time.Date(now.Year(), now.Month(), now.Day(), setting.EndTime+1, 0, 0, 0, now.Location()).UnixMilli()
	// 计算剩余可用时间（毫秒）
	remainingTimeMillis := endTimeToday - now.UnixMilli()
	if remainingTimeMillis <= 0 {
		return
	}

	// 计算剩余需要发布的数量
	remainingCount := setting.DailyLimit - setting.TodayCount
	if remainingCount <= 0 {
		return
	}

	// 动态计算间隔：剩余时间 / 剩余数量
	diffSecond := remainingTimeMillis / int64(remainingCount)
	if diffSecond < 1 {
		diffSecond = 1
	}
	nowStamp := time.Now().UnixMilli()
	if setting.LastSent > nowStamp+int64(diffSecond) {
		// 间隔未到
		return
	}

	// 读取数量，按1分钟能发布的数量计算
	limit := 65000 / int(diffSecond)
	if limit < 1 {
		limit = 1
	} else if limit > 200 {
		limit = 200
	}

	// 从草稿箱发布
	db := w.DB.Model(&model.ArchiveDraft{}).Where(dialect.Q(w.DB, "`status` = 0"))
	db = db.Where("module_id IN (?)", setting.ModuleIds)
	if len(setting.CategoryIds) > 0 {
		db = db.Where("category_id NOT IN (?)", setting.CategoryIds)
	}
	var err error
	var drafts []model.ArchiveDraft
	if setting.Random {
		// 一次最多读取100个
		var bounds struct {
			MaxId int64 `json:"max_id"`
			MinId int64 `json:"min_id"`
		}
		if err := db.WithContext(context.Background()).Select("max(id) as max_id, min(id) as min_id").Take(&bounds).Error; err != nil {
			log.Printf("site %d: random draft bounds query failed: %v", w.Id, err)
			return
		}
		if bounds.MaxId <= 0 || bounds.MinId <= 0 {
			return
		}
		randId := bounds.MinId
		if bounds.MaxId > bounds.MinId {
			randId = rand.Int63n(bounds.MaxId-bounds.MinId) + bounds.MinId
		}
		err = db.Where("id >= ?", randId).Order("id asc").Limit(limit).Find(&drafts).Error
		if err != nil {
			// 没文章
			return
		}
	} else {
		// 一次最多读取limit个
		err = db.Order("id asc").Limit(limit).Find(&drafts).Error
		if err != nil {
			// 没文章
			return
		}
	}
	if len(drafts) == 0 {
		return
	}
	for i, draft := range drafts {
		hookCtx := &HookContext{
			Point: BeforeArchiveRelease,
			Site:  w,
			Data:  &draft,
		}
		if err = TriggerHook(hookCtx); err != nil {
			return
		}
		archive := &draft.Archive
		curStamp := (nowStamp + diffSecond*int64(i)) / 1000
		archive.CreatedTime = curStamp
		archive.UpdatedTime = curStamp
		// 事务内锁草稿行并搬表：草稿已被并发发布/改状态时跳过，
		// 写正式表或删草稿任一步失败都整体回滚，不留下两表同 ID 的重复行。
		released := false
		txErr := runArchiveRowMoveTx(w.DB, func(tx *gorm.DB) error {
			// 重试时重新开始：结果只反映最后一次提交成功的尝试。
			released = false
			state, err := lockArchiveRowState(tx, draft.Id)
			if err != nil {
				return err
			}
			if !state.draftExists || state.draftStatus != config.ContentStatusDraft {
				return nil
			}
			if err := writeArchiveRow(tx, archive, state.archiveExists, curStamp); err != nil {
				return err
			}
			if err := deleteArchiveDraftRow(tx, draft.Id); err != nil {
				return err
			}
			released = true
			return nil
		})
		if txErr != nil {
			log.Printf("site %d: 时间因子发布文档 %d 失败: %v", w.Id, draft.Id, txErr)
			continue
		}
		if !released {
			continue
		}
		// 副作用（推送/缓存/计数）只在事务提交后执行
		archive.Link = w.GetUrl("archive", archive, 0)
		_ = w.SuccessReleaseArchive(archive, true)
		// 清除缓存
		w.DeleteArchiveCache(archive.Id, archive.UrlToken, archive.Link)
		w.DeleteArchiveExtraCache(archive.Id)

		setting.TodayCount++
		setting.LastSent = nowStamp
		_ = w.SaveSettingValue(TimeFactorKey, setting)
	}
}
