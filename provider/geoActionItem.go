package provider

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

// GEO 整改任务校验上限（规格 5.7 / 7.6）。
const (
	geoActionMaxCheckId    = 16
	geoActionMaxTitle      = 255
	geoActionMaxSuggestion = 1000
	geoActionMaxResultNote = 1000
	geoActionStatusMax     = 500
)

// geoActionSourceManual 是 manual 类型的落库值；manual 任务可以不带任何来源 ID。
const geoActionSourceManual uint8 = 5

// geoActionSourceTypeValues 是整改任务来源的 API 字符串 → 落库值映射。
// 1=audit, 2=question, 3=sample, 4=source, 5=manual。
var geoActionSourceTypeValues = map[string]uint8{
	"audit": 1, "question": 2, "sample": 3, "source": 4, "manual": 5,
}

// geoActionSourceTypeNames 是落库值 → API 字符串映射（返回值统一字符串）。
var geoActionSourceTypeNames = map[uint8]string{
	1: "audit", 2: "question", 3: "sample", 4: "source", 5: "manual",
}

// GeoActionListFilter 是整改任务列表的筛选条件。
type GeoActionListFilter struct {
	Status       *int
	Priority     *int
	SourceType   string
	OwnerAdminId *uint
	AuditId      *uint
	QuestionId   *uint
	SampleId     *uint
	SourceId     *uint
	Due          *int
	Keyword      string
	OrderBy      string
	Order        string
	Current      int
	PageSize     int
}

// geoActionOrderCols 整改任务列表排序白名单；禁止接收任意 SQL 排序串。
var geoActionOrderCols = map[string]string{
	"updated_time": "`updated_time`",
	"created_time": "`created_time`",
	"due_at":       "`due_at`",
	"priority":     "`priority`",
}

func geoActionOrderClause(orderBy, order string) (string, error) {
	col, ok := geoActionOrderCols[orderBy]
	if !ok {
		return "", fmt.Errorf("order_by: 非法排序字段 %q", orderBy)
	}
	dir := strings.ToLower(strings.TrimSpace(order))
	if dir == "" {
		dir = "desc"
	}
	if dir != "asc" && dir != "desc" {
		return "", fmt.Errorf("order: 必须为 asc 或 desc")
	}
	return col + " " + dir, nil
}

// GetGeoActionItemList 查询整改任务列表（分页 + 白名单排序）。
func (w *Website) GetGeoActionItemList(filter GeoActionListFilter) ([]*response.GeoActionItemRow, int64, error) {
	if w.DB == nil {
		return nil, 0, fmt.Errorf("站点未初始化")
	}
	q := w.DB.Model(&model.GeoActionItem{})

	if kw := strings.TrimSpace(filter.Keyword); kw != "" {
		like := "%" + geoEscapeLike(kw) + "%"
		q = q.Where(dialect.Like(w.DB, "`title` LIKE ? OR `detail` LIKE ?"), like, like)
	}
	if strings.TrimSpace(filter.SourceType) != "" {
		v, ok := geoActionSourceTypeValues[strings.TrimSpace(filter.SourceType)]
		if !ok {
			return nil, 0, fmt.Errorf("source_type: 非法值 %q", filter.SourceType)
		}
		q = q.Where(dialect.Q(w.DB, "`source_type` = ?"), v)
	}
	if filter.Status != nil {
		q = q.Where(dialect.Q(w.DB, "`status` = ?"), *filter.Status)
	}
	if filter.Priority != nil {
		q = q.Where(dialect.Q(w.DB, "`priority` = ?"), *filter.Priority)
	}
	if filter.OwnerAdminId != nil {
		q = q.Where(dialect.Q(w.DB, "`owner_admin_id` = ?"), *filter.OwnerAdminId)
	}
	if filter.AuditId != nil {
		q = q.Where(dialect.Q(w.DB, "`audit_id` = ?"), *filter.AuditId)
	}
	if filter.QuestionId != nil {
		q = q.Where(dialect.Q(w.DB, "`question_id` = ?"), *filter.QuestionId)
	}
	if filter.SampleId != nil {
		q = q.Where(dialect.Q(w.DB, "`sample_id` = ?"), *filter.SampleId)
	}
	if filter.SourceId != nil {
		q = q.Where(dialect.Q(w.DB, "`source_id` = ?"), *filter.SourceId)
	}
	if filter.Due != nil {
		now := time.Now().Unix()
		if *filter.Due == 1 {
			// 已到期：设了截止时间且当前时间已过。
			q = q.Where(dialect.Q(w.DB, "`due_at` > 0 AND `due_at` <= ?"), now)
		} else {
			// 未到期：未设截止时间，或截止时间在未来。
			q = q.Where(dialect.Q(w.DB, "`due_at` = 0 OR `due_at` > ?"), now)
		}
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	orderBy := strings.TrimSpace(filter.OrderBy)
	var orderClause string
	if orderBy == "" {
		orderClause = "`updated_time` desc, `id` desc"
	} else {
		clause, err := geoActionOrderClause(orderBy, filter.Order)
		if err != nil {
			return nil, 0, err
		}
		orderClause = clause + ", `id` desc"
	}

	current := filter.Current
	if current < 1 {
		current = 1
	}
	pageSize := filter.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	var rows []model.GeoActionItem
	if err := q.Order(dialect.Q(w.DB, orderClause)).
		Limit(pageSize).
		Offset((current - 1) * pageSize).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}

	out := make([]*response.GeoActionItemRow, 0, len(rows))
	for i := range rows {
		out = append(out, buildGeoActionRow(&rows[i]))
	}
	return out, total, nil
}

// geoActionRefExists 校验引用记录存在于当前站点库；id=0 视为不引用，直接通过。
func (w *Website) geoActionRefExists(table interface{}, id uint) bool {
	if id == 0 {
		return true
	}
	var cnt int64
	w.DB.Model(table).Where(dialect.Q(w.DB, "`id` = ?"), id).Count(&cnt)
	return cnt > 0
}

// SaveGeoActionItem 新建（id=0）或编辑（id>0 部分更新）整改任务。
//
// 部分更新语义：未出现在 fields 中的字段保持原值；显式传空按请求写入。
// 非 manual 任务创建与编辑合并后都必须至少关联一个来源（审计 / 问题 / 样本 / 信源）。
func (w *Website) SaveGeoActionItem(req *request.GeoActionSave, fields map[string]json.RawMessage, adminId uint) (*response.GeoActionItemRow, error) {
	if w.DB == nil {
		return nil, fmt.Errorf("站点未初始化")
	}
	if req == nil {
		return nil, fmt.Errorf("请求体不能为空")
	}

	isNew := req.Id == 0
	var existing model.GeoActionItem
	if !isNew {
		if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), req.Id).First(&existing).Error; err != nil {
			return nil, fmt.Errorf("整改任务不存在")
		}
	}
	base := existing

	_, hasSourceType := fields["source_type"]
	_, hasAuditId := fields["audit_id"]
	_, hasCheckId := fields["check_id"]
	_, hasQuestionId := fields["question_id"]
	_, hasSampleId := fields["sample_id"]
	_, hasSourceId := fields["source_id"]
	_, hasTitle := fields["title"]
	_, hasDetail := fields["detail"]
	_, hasSuggestion := fields["suggestion"]
	_, hasPriority := fields["priority"]
	_, hasStatus := fields["status"]
	_, hasOwnerAdminId := fields["owner_admin_id"]
	_, hasDueAt := fields["due_at"]
	_, hasDoneAt := fields["done_at"]
	_, hasResultNote := fields["result_note"]

	if hasSourceType {
		st := strings.TrimSpace(req.SourceType)
		v, ok := geoActionSourceTypeValues[st]
		if !ok {
			return nil, fmt.Errorf("source_type: 非法值 %q", req.SourceType)
		}
		base.SourceType = v
	} else if isNew {
		base.SourceType = geoActionSourceManual
	}

	if hasAuditId {
		if req.AuditId > 0 && !w.geoActionRefExists(&model.GeoAudit{}, req.AuditId) {
			return nil, fmt.Errorf("audit_id: 审计报告不存在")
		}
		base.AuditId = req.AuditId
	}
	if hasQuestionId {
		if req.QuestionId > 0 && !w.geoActionRefExists(&model.GeoQuestion{}, req.QuestionId) {
			return nil, fmt.Errorf("question_id: 问题不存在")
		}
		base.QuestionId = req.QuestionId
	}
	if hasSampleId {
		if req.SampleId > 0 && !w.geoActionRefExists(&model.GeoAnswerSample{}, req.SampleId) {
			return nil, fmt.Errorf("sample_id: 样本不存在")
		}
		base.SampleId = req.SampleId
	}
	if hasSourceId {
		if req.SourceId > 0 && !w.geoActionRefExists(&model.GeoSourceAsset{}, req.SourceId) {
			return nil, fmt.Errorf("source_id: 信源不存在")
		}
		base.SourceId = req.SourceId
	}
	if hasCheckId {
		if utf8.RuneCountInString(req.CheckId) > geoActionMaxCheckId {
			return nil, fmt.Errorf("check_id: 最长 %d 字符", geoActionMaxCheckId)
		}
		base.CheckId = req.CheckId
	}
	if hasTitle {
		title := strings.TrimSpace(req.Title)
		if l := utf8.RuneCountInString(title); l < 1 || l > geoActionMaxTitle {
			return nil, fmt.Errorf("title: 长度必须在 1-%d 字符之间", geoActionMaxTitle)
		}
		base.Title = title
	} else if isNew {
		return nil, fmt.Errorf("title: 必填")
	}
	if hasDetail {
		base.Detail = req.Detail
	}
	if hasSuggestion {
		if utf8.RuneCountInString(req.Suggestion) > geoActionMaxSuggestion {
			return nil, fmt.Errorf("suggestion: 最长 %d 字符", geoActionMaxSuggestion)
		}
		base.Suggestion = req.Suggestion
	}
	if hasPriority {
		if req.Priority < 1 || req.Priority > 3 {
			return nil, fmt.Errorf("priority: 必须在 1-3 之间")
		}
		base.Priority = uint8(req.Priority)
	} else if isNew {
		base.Priority = 2
	}
	if hasStatus {
		if req.Status < 0 || req.Status > 3 {
			return nil, fmt.Errorf("status: 仅支持 0/1/2/3")
		}
		base.Status = uint8(req.Status)
	} else if isNew {
		base.Status = 0
	}
	if hasOwnerAdminId {
		base.OwnerAdminId = req.OwnerAdminId
	} else if isNew {
		base.OwnerAdminId = adminId
	}
	if hasDueAt {
		if req.DueAt < 0 {
			return nil, fmt.Errorf("due_at: 非法值")
		}
		base.DueAt = req.DueAt
	}
	if hasDoneAt {
		if req.DoneAt < 0 {
			return nil, fmt.Errorf("done_at: 非法值")
		}
		base.DoneAt = req.DoneAt
	}
	if hasResultNote {
		if utf8.RuneCountInString(req.ResultNote) > geoActionMaxResultNote {
			return nil, fmt.Errorf("result_note: 最长 %d 字符", geoActionMaxResultNote)
		}
		base.ResultNote = req.ResultNote
	}

	// 来源约束：非 manual 任务必须至少一个来源 ID 非 0（创建与编辑合并后都校验）。
	if base.SourceType != geoActionSourceManual &&
		base.AuditId == 0 && base.QuestionId == 0 && base.SampleId == 0 && base.SourceId == 0 {
		return nil, fmt.Errorf("来源: 非 manual 整改任务必须至少关联一个审计 / 问题 / 样本 / 信源")
	}

	if isNew {
		if err := w.DB.Create(&base).Error; err != nil {
			return nil, err
		}
	} else {
		updates := map[string]interface{}{
			"source_type":    base.SourceType,
			"audit_id":       base.AuditId,
			"check_id":       base.CheckId,
			"question_id":    base.QuestionId,
			"sample_id":      base.SampleId,
			"source_id":      base.SourceId,
			"title":          base.Title,
			"detail":         base.Detail,
			"suggestion":     base.Suggestion,
			"priority":       base.Priority,
			"status":         base.Status,
			"owner_admin_id": base.OwnerAdminId,
			"due_at":         base.DueAt,
			"done_at":        base.DoneAt,
			"result_note":    base.ResultNote,
		}
		if err := w.DB.Model(&model.GeoActionItem{}).Where(dialect.Q(w.DB, "`id` = ?"), base.Id).Updates(updates).Error; err != nil {
			return nil, err
		}
	}
	return buildGeoActionRow(&base), nil
}

// SetGeoActionItemsStatus 批量修改整改任务状态（单个 id 或 ids 列表，合并去重最多 500）。
//
// 置为完成（status=2）且原本 done_at=0 的行自动补完成时间；其余状态不改动 done_at。
// 不存在的 ID 不计入更新数，返回实际更新条数。
func (w *Website) SetGeoActionItemsStatus(id uint, ids []uint, status int) (int64, error) {
	if w.DB == nil {
		return 0, fmt.Errorf("站点未初始化")
	}
	unique := map[uint]struct{}{}
	if id > 0 {
		unique[id] = struct{}{}
	}
	for _, v := range ids {
		if v > 0 {
			unique[v] = struct{}{}
		}
	}
	if len(unique) == 0 {
		return 0, fmt.Errorf("id: 不能为空")
	}
	if len(unique) > geoActionStatusMax {
		return 0, fmt.Errorf("ids: 单次最多 %d 个", geoActionStatusMax)
	}
	if status < 0 || status > 3 {
		return 0, fmt.Errorf("status: 仅支持 0/1/2/3")
	}

	idList := make([]uint, 0, len(unique))
	for v := range unique {
		idList = append(idList, v)
	}

	var rows []model.GeoActionItem
	if err := w.DB.Where(dialect.Q(w.DB, "`id` IN (?)"), idList).Find(&rows).Error; err != nil {
		return 0, err
	}
	if len(rows) == 0 {
		return 0, nil
	}
	matched := make([]uint, 0, len(rows))
	for _, r := range rows {
		matched = append(matched, r.Id)
	}

	res := w.DB.Model(&model.GeoActionItem{}).Where(dialect.Q(w.DB, "`id` IN (?)"), matched).Update("status", status)
	if res.Error != nil {
		return 0, res.Error
	}

	if status == 2 {
		fill := make([]uint, 0, len(rows))
		for _, r := range rows {
			if r.DoneAt == 0 {
				fill = append(fill, r.Id)
			}
		}
		if len(fill) > 0 {
			now := time.Now().Unix()
			if err := w.DB.Model(&model.GeoActionItem{}).Where(dialect.Q(w.DB, "`id` IN (?)"), fill).Update("done_at", now).Error; err != nil {
				return 0, err
			}
		}
	}
	return res.RowsAffected, nil
}

// buildGeoActionRow 组装整改任务响应行；source_type 落库值转 API 字符串。
func buildGeoActionRow(item *model.GeoActionItem) *response.GeoActionItemRow {
	return &response.GeoActionItemRow{
		Id:           item.Id,
		SourceType:   geoActionSourceTypeNames[item.SourceType],
		AuditId:      item.AuditId,
		QuestionId:   item.QuestionId,
		SampleId:     item.SampleId,
		SourceId:     item.SourceId,
		CheckId:      item.CheckId,
		Title:        item.Title,
		Detail:       item.Detail,
		Suggestion:   item.Suggestion,
		Priority:     int(item.Priority),
		Status:       int(item.Status),
		OwnerAdminId: item.OwnerAdminId,
		DueAt:        item.DueAt,
		DoneAt:       item.DoneAt,
		ResultNote:   item.ResultNote,
		CreatedTime:  item.CreatedTime,
		UpdatedTime:  item.UpdatedTime,
	}
}
