package provider

import (
	"encoding/json"
	"errors"
	"kandaoni.com/anqicms/library/dialect"
	"log"
	"log/slog"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

var placePublishTimeRe = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

// PlacePublishRunResult 是一次定量发布任务的执行结果（供日志/测试/状态观察）。
type PlacePublishRunResult struct {
	TaskId             uint            `json:"task_id"`
	Published          int             `json:"published"`
	Checked            int             `json:"checked"`
	Rejected           int             `json:"rejected"`
	ReasonDistribution map[string]uint `json:"reason_distribution"`
	SkippedReason      string          `json:"skipped_reason"`
	Paused             bool            `json:"paused"`
}

// ensurePlacePublishTaskTable 幂等补建定量发布任务表（R-810）。
// AutoMigrateDB 只在版本变化时跑，老站升级后第一次启动必须补表。
func (w *Website) ensurePlacePublishTaskTable() error {
	if w.DB == nil {
		return nil
	}
	if w.DB.Migrator().HasTable(&model.PlacePublishTask{}) {
		return nil
	}
	if err := w.DB.Set("gorm:table_options", "DEFAULT CHARSET=utf8mb4").
		AutoMigrate(&model.PlacePublishTask{}); err != nil {
		log.Println("创建定量发布任务表失败：", err)
		return err
	}
	return nil
}

func hydratePlacePublishTask(task *model.PlacePublishTask) {
	if task == nil {
		return
	}
	task.ReasonDistribution = map[string]uint{}
	if strings.TrimSpace(task.RejectReasons) != "" {
		var m map[string]uint
		if err := json.Unmarshal([]byte(task.RejectReasons), &m); err == nil && m != nil {
			task.ReasonDistribution = m
		}
	}
	task.RejectRate = 0
	if task.QualityChecked > 0 {
		task.RejectRate = float64(task.QualityRejected) / float64(task.QualityChecked) * 100
	}
}

// GetPlacePublishTasks 查询全部定量发布任务（按 id 升序），并填充原因分布/失败率。
func (w *Website) GetPlacePublishTasks() []*model.PlacePublishTask {
	if w == nil || w.DB == nil {
		return nil
	}
	if err := w.ensurePlacePublishTaskTable(); err != nil {
		return nil
	}
	var list []*model.PlacePublishTask
	if err := w.DB.Model(&model.PlacePublishTask{}).Order(dialect.Q(w.DB, "`id` asc")).Find(&list).Error; err != nil {
		return nil
	}
	for _, task := range list {
		hydratePlacePublishTask(task)
	}
	return list
}

// GetPlacePublishTaskById 按 id 取定量发布任务。
func (w *Website) GetPlacePublishTaskById(id uint) *model.PlacePublishTask {
	if w == nil || w.DB == nil || id == 0 {
		return nil
	}
	if err := w.ensurePlacePublishTaskTable(); err != nil {
		return nil
	}
	var task model.PlacePublishTask
	if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), id).First(&task).Error; err != nil {
		return nil
	}
	hydratePlacePublishTask(&task)
	return &task
}

// SavePlacePublishTask 新增或修改定量发布任务（PATCH 语义：指针非 nil 才写）。
func (w *Website) SavePlacePublishTask(req *request.PlacePublishTaskRequest) (*model.PlacePublishTask, error) {
	if w == nil || w.DB == nil {
		return nil, errors.New("站点未初始化")
	}
	if req == nil {
		return nil, errors.New("empty request")
	}
	if err := w.ensurePlacePublishTaskTable(); err != nil {
		return nil, err
	}
	task := &model.PlacePublishTask{}
	isNew := true
	if req.Id > 0 {
		found := w.GetPlacePublishTaskById(req.Id)
		if found == nil {
			return nil, errors.New("定量发布任务不存在")
		}
		task = found
		isNew = false
	} else {
		task.PublishTime = "09:00"
		task.DailyCount = 2
		task.Status = 1
	}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return nil, errors.New("任务名称不能为空")
		}
		task.Name = name
	}
	if isNew && task.Name == "" {
		return nil, errors.New("任务名称不能为空")
	}
	if req.BizId != nil {
		task.BizId = *req.BizId
	}
	if req.PublishTime != nil {
		value := strings.TrimSpace(*req.PublishTime)
		if !placePublishTimeRe.MatchString(value) {
			return nil, errors.New("发布时间格式必须为 HH:mm")
		}
		task.PublishTime = value
	}
	if req.DailyCount != nil {
		if *req.DailyCount == 0 {
			return nil, errors.New("每日发布数量必须大于 0")
		}
		task.DailyCount = *req.DailyCount
	}
	if req.Status != nil {
		if *req.Status > 1 {
			return nil, errors.New("状态只能为 1（启用）或 0（暂停）")
		}
		task.Status = *req.Status
	}

	if isNew {
		if err := w.DB.Create(task).Error; err != nil {
			return nil, err
		}
	} else {
		updates := map[string]interface{}{
			"name":              task.Name,
			"biz_id":            task.BizId,
			"publish_time":      task.PublishTime,
			"daily_count":       task.DailyCount,
			"status":            task.Status,
			"last_place_id":     task.LastPlaceId,
			"last_publish_time": task.LastPublishTime,
			"total_published":   task.TotalPublished,
			"error_count":       task.ErrorCount,
			"quality_checked":   task.QualityChecked,
			"quality_rejected":  task.QualityRejected,
			"reject_reasons":    task.RejectReasons,
		}
		if err := w.DB.Model(&model.PlacePublishTask{}).Where(dialect.Q(w.DB, "`id` = ?"), task.Id).Updates(updates).Error; err != nil {
			return nil, err
		}
	}
	hydratePlacePublishTask(task)
	return task, nil
}

// DeletePlacePublishTask 删除定量发布任务。
func (w *Website) DeletePlacePublishTask(id uint) error {
	if w == nil || w.DB == nil || id == 0 {
		return errors.New("定量发布任务不存在")
	}
	if w.GetPlacePublishTaskById(id) == nil {
		return errors.New("定量发布任务不存在")
	}
	return w.DB.Where(dialect.Q(w.DB, "`id` = ?"), id).Delete(&model.PlacePublishTask{}).Error
}

// RunPlacePublishTasks 是 crond 每分钟调用的站点入口（R-811）。
func (w *Website) RunPlacePublishTasks() {
	w.RunPlacePublishTasksAt(time.Now())
}

// RunPlacePublishTasksAt 按本地时间检查到点任务；同一任务每日只执行一次。
func (w *Website) RunPlacePublishTasksAt(now time.Time) {
	if w == nil || w.DB == nil {
		return
	}
	if err := w.ensurePlacePublishTaskTable(); err != nil {
		return
	}
	var tasks []*model.PlacePublishTask
	if err := w.DB.Model(&model.PlacePublishTask{}).
		Where(dialect.Q(w.DB, "`status` = ?"), 1).Order(dialect.Q(w.DB, "`id` asc")).Find(&tasks).Error; err != nil {
		return
	}
	hhmm := now.Format("15:04")
	today := now.Format("2006-01-02")
	for _, task := range tasks {
		if strings.TrimSpace(task.PublishTime) != hhmm {
			continue
		}
		// 每日只执行一次：LastPublishTime 落在同一自然日即跳过。
		if task.LastPublishTime > 0 {
			last := time.Unix(task.LastPublishTime, 0).In(now.Location())
			if last.Format("2006-01-02") == today {
				continue
			}
		}
		w.ExecutePlacePublishTask(task, now)
	}
}

// nextPlacePublishTarget 按 last_place_id 轮转选下一个分站（id 升序，环形）。
func nextPlacePublishTarget(places []*model.Place, lastPlaceId uint) *model.Place {
	if len(places) == 0 {
		return nil
	}
	for _, p := range places {
		if p.Id > lastPlaceId {
			return p
		}
	}
	return places[0]
}

// ExecutePlacePublishTask 执行单个任务：从已生成未发布池按轮转取 DailyCount 篇，
// 质检通过后绑定 place_id 发布并推进该分站 ContentVersion（R-811/R-625②）。
func (w *Website) ExecutePlacePublishTask(task *model.PlacePublishTask, now time.Time) PlacePublishRunResult {
	result := PlacePublishRunResult{ReasonDistribution: map[string]uint{}}
	if w == nil || w.DB == nil || task == nil {
		return result
	}
	result.TaskId = task.Id
	if task.Status != 1 {
		result.SkippedReason = "任务已暂停"
		return result
	}
	if err := w.ensurePlacePublishTaskTable(); err != nil {
		result.SkippedReason = "任务表不可用"
		return result
	}
	task.LastPublishTime = now.Unix()

	var places []*model.Place
	w.DB.Model(&model.Place{}).
		Where(dialect.Q(w.DB, "`biz_id` = ? and `status` = ?"), task.BizId, config.ContentStatusOK).
		Order(dialect.Q(w.DB, "`id` asc")).Find(&places)
	if len(places) == 0 {
		result.SkippedReason = "该业务线没有可用分站"
		task.ErrorCount++
		w.persistPlacePublishTask(task)
		log.Printf("定量发布任务跳过：task_id=%d 原因：%s", task.Id, result.SkippedReason)
		return result
	}

	var drafts []*model.ArchiveDraft
	w.DB.Model(&model.ArchiveDraft{}).
		Where(dialect.Q(w.DB, "`status` = ?"), config.ContentStatusDraft).
		Order(dialect.Q(w.DB, "`id` asc")).Limit(500).Find(&drafts)
	if len(drafts) == 0 {
		result.SkippedReason = "暂无可发布的文章"
		w.persistPlacePublishTask(task)
		log.Printf("定量发布任务跳过：task_id=%d 原因：%s", task.Id, result.SkippedReason)
		return result
	}

	daily := int(task.DailyCount)
	if daily <= 0 {
		daily = 1
	}
	published, checked, rejected := 0, 0, 0
	reasons := make(map[string]uint)
	for _, draft := range drafts {
		if published >= daily {
			break
		}
		checked++
		contentHTML := ""
		if data, err := w.GetArchiveDataById(draft.Id); err == nil && data != nil {
			contentHTML = data.Content
		}
		if w.Content != nil && w.Content.Editor == "markdown" {
			contentHTML = library.MarkdownToHTML(contentHTML)
		}
		place := nextPlacePublishTarget(places, task.LastPlaceId)
		if place == nil {
			break
		}
		if reason := w.CheckPlacePublishQuality(place, draft.Title, contentHTML); reason != "" {
			rejected++
			reasons[reason]++
			task.ErrorCount++
			log.Printf("定量发布质检拒收：task_id=%d draft_id=%d reason=%s", task.Id, draft.Id, reason)
			continue
		}
		moved, err := w.publishPlaceDraft(draft, place)
		if err != nil {
			rejected++
			reasons["publish_error"]++
			task.ErrorCount++
			log.Printf("定量发布失败：task_id=%d draft_id=%d place_id=%d error=%v", task.Id, draft.Id, place.Id, err)
			continue
		}
		if !moved {
			// 草稿行在加载候选列表后被并发发布/删除：本次没有搬行，不占当日配额，
			// 也不能推进轮转分站（否则会把未发布当成已发布）。
			continue
		}
		published++
		task.TotalPublished++
		task.LastPlaceId = place.Id
	}

	task.QualityChecked = uint(checked)
	task.QualityRejected = uint(rejected)
	task.RejectReasons = marshalPlacePublishReasons(reasons)
	if published == 0 {
		result.SkippedReason = "候选文章均未发布"
		log.Printf("定量发布任务跳过：task_id=%d 原因：%s（候选 %d，拒收 %d）",
			task.Id, result.SkippedReason, checked, rejected)
	}
	// R-821：质检失败率 >30% 自动暂停。
	if checked > 0 && rejected*100 > checked*30 {
		task.Status = 0
		result.Paused = true
		log.Printf("定量发布任务质检失败率过高自动暂停：task_id=%d checked=%d rejected=%d",
			task.Id, checked, rejected)
	}
	result.Published = published
	result.Checked = checked
	result.Rejected = rejected
	result.ReasonDistribution = reasons
	w.persistPlacePublishTask(task)
	return result
}

func marshalPlacePublishReasons(reasons map[string]uint) string {
	if len(reasons) == 0 {
		return ""
	}
	buf, err := json.Marshal(reasons)
	if err != nil {
		return ""
	}
	return string(buf)
}

func (w *Website) persistPlacePublishTask(task *model.PlacePublishTask) {
	if w == nil || w.DB == nil || task == nil || task.Id == 0 {
		return
	}
	updates := map[string]interface{}{
		"last_place_id":     task.LastPlaceId,
		"total_published":   task.TotalPublished,
		"last_publish_time": task.LastPublishTime,
		"error_count":       task.ErrorCount,
		"status":            task.Status,
		"quality_checked":   task.QualityChecked,
		"quality_rejected":  task.QualityRejected,
		"reject_reasons":    task.RejectReasons,
	}
	if err := w.DB.Model(&model.PlacePublishTask{}).Where(dialect.Q(w.DB, "`id` = ?"), task.Id).Updates(updates).Error; err != nil {
		log.Printf("保存定量发布任务状态失败：task_id=%d error=%v", task.Id, err)
	}
}

// placePublishBeforeMoveHook 仅供回归测试在 publishPlaceDraft「读到草稿之后、
// 搬行事务之前」插入确定性调度点；生产环境恒为 nil。
var placePublishBeforeMoveHook func(draft *model.ArchiveDraft)

// publishPlaceDraft 把草稿绑定到分站并发布为正式文档（R-811）。
// 返回是否真的完成了搬行：草稿行已被并发发布/删除时返回 (false, nil)，
// 调用方不得计为已发布，也不得触发后续副作用。
// 发布只推进该分站 ContentVersion（R-625②），不改 FrozenAt。
func (w *Website) publishPlaceDraft(draft *model.ArchiveDraft, place *model.Place) (bool, error) {
	if draft == nil || place == nil {
		return false, errors.New("参数为空")
	}
	hookCtx := &HookContext{
		Point: BeforeArchiveRelease,
		Site:  w,
		Data:  draft,
	}
	if err := TriggerHook(hookCtx); err != nil {
		return false, err
	}
	draft.PlaceId = place.Id
	if placePublishBeforeMoveHook != nil {
		placePublishBeforeMoveHook(draft)
	}
	published := false
	err := runArchiveRowMoveTx(w.DB, func(tx *gorm.DB) error {
		// 重试时重新开始：结果只反映最后一次提交成功的尝试。
		published = false
		ok, err := w.publishDraftRowTx(tx, draft)
		if err != nil {
			return err
		}
		published = ok
		return nil
	})
	if err != nil {
		return false, err
	}
	if !published {
		// 草稿行已被并发发布/删除：幂等返回，不重复推送
		return false, nil
	}
	totalArchive := w.GetExplainCount("SELECT id FROM archives")
	if totalArchive < 1000000 {
		w.UpdateCategoryArchiveCount(draft.CategoryId)
	}
	// R-625②：定量发布绑定文档使分站可见内容变化，推进 ContentVersion（连 ETag 失效）。
	if err := w.BumpPlaceContentVersion(place.Id); err != nil {
		slog.Error("定量发布绑定分站后推进内容版本失败", "place_id", place.Id, "error", err)
	}
	_ = w.SuccessReleaseArchive(&draft.Archive, true)
	return true, nil
}
