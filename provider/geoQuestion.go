package provider

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider/geomonitor"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

const (
	// geoQuestionImportMaxBytes 导入文件大小上限（5MB）。
	geoQuestionImportMaxBytes = 5 << 20
	// geoQuestionImportMaxRows 导入数据行上限（不含表头）。
	geoQuestionImportMaxRows = 5000
	// geoQuestionImportBatch 每批写入的行数（一个事务）。
	geoQuestionImportBatch = 200
	// geoQuestionImportMaxErrors 导入错误列表上限。
	geoQuestionImportMaxErrors = 200
	// geoQuestionExportMaxRows 导出截断行数。
	geoQuestionExportMaxRows = 50000
	// geoCsvExportBatchSize 导出分批大小（FindInBatches 每批行数）。
	geoCsvExportBatchSize = 500
)

// geoQuestionOrderColumns 是问题列表允许的排序白名单；禁止接收任意 SQL 排序串。
var geoQuestionOrderColumns = map[string]string{
	"updated_time": "`updated_time`",
	"created_time": "`created_time`",
	"priority":     "`priority`",
}

// GetGeoQuestionList 查询问题库列表（分页 + 批量聚合，禁止 N+1）。
func (w *Website) GetGeoQuestionList(filter GeoQuestionListFilter) ([]*response.GeoQuestionRow, int64, error) {
	orderBy := filter.OrderBy
	if orderBy == "" {
		orderBy = "updated_time"
	}
	col, ok := geoQuestionOrderColumns[orderBy]
	if !ok {
		return nil, 0, fmt.Errorf("order_by: 非法排序字段 %q", orderBy)
	}
	order := strings.ToLower(filter.Order)
	if order == "" {
		order = "desc"
	}
	if order != "asc" && order != "desc" {
		return nil, 0, fmt.Errorf("order: 仅支持 asc/desc")
	}

	q := w.buildGeoQuestionQuery(filter)

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	current := filter.Current
	if current < 1 {
		current = 1
	}
	pageSize := filter.PageSize
	if pageSize < 1 {
		pageSize = 20
	}
	var rows []*model.GeoQuestion
	if err := q.Order(dialect.Q(q, col+" "+order)).
		Offset((current - 1) * pageSize).
		Limit(pageSize).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}

	rowsOut, err := w.buildGeoQuestionRows(rows)
	return rowsOut, total, err
}

// buildGeoQuestionQuery 按筛选条件拼装问题查询（列表与导出共用）。
func (w *Website) buildGeoQuestionQuery(filter GeoQuestionListFilter) *gorm.DB {
	q := w.DB.Model(&model.GeoQuestion{})
	if filter.Keyword != "" {
		q = q.Where(dialect.Like(w.DB, "`question` LIKE ?"), "%"+geoEscapeLike(filter.Keyword)+"%")
	}
	if filter.Status != nil {
		q = q.Where(dialect.Q(w.DB, "`status` = ?"), *filter.Status)
	}
	if filter.IntentType != "" {
		q = q.Where(dialect.Q(w.DB, "`intent_type` = ?"), filter.IntentType)
	}
	if filter.FunnelStage != "" {
		q = q.Where(dialect.Q(w.DB, "`funnel_stage` = ?"), filter.FunnelStage)
	}
	if filter.Locale != "" {
		q = q.Where(dialect.Q(w.DB, "`locale` = ?"), filter.Locale)
	}
	if filter.PlaceId != nil {
		q = q.Where(dialect.Q(w.DB, "`place_id` = ?"), *filter.PlaceId)
	}
	if filter.BusinessId != nil {
		q = q.Where(dialect.Q(w.DB, "`business_id` = ?"), *filter.BusinessId)
	}
	if filter.Priority != nil {
		q = q.Where(dialect.Q(w.DB, "`priority` = ?"), *filter.Priority)
	}
	if filter.Tag != "" {
		q = q.Where(dialect.Like(w.DB, "`tags` LIKE ?"), "%"+geoEscapeLike(filter.Tag)+"%")
	}
	return q
}

// geoQuestionAgg 是单条问题的批量聚合结果。
type geoQuestionAgg struct {
	Valid       int
	Pending     int
	LastSampled int64
	Plats       map[string]struct{}
	MentionNum  int
	MentionDen  int
}

// buildGeoQuestionRows 按当前页问题 ID 批量查询聚合，组装响应行；不逐行子查询。
func (w *Website) buildGeoQuestionRows(rows []*model.GeoQuestion) ([]*response.GeoQuestionRow, error) {
	out := make([]*response.GeoQuestionRow, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	ids := make([]uint, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.Id)
	}

	aggMap := map[uint]*geoQuestionAgg{}
	getAgg := func(id uint) *geoQuestionAgg {
		a, ok := aggMap[id]
		if !ok {
			a = &geoQuestionAgg{Plats: map[string]struct{}{}}
			aggMap[id] = a
		}
		return a
	}

	// 有效样本：status=1 AND analysis_status=1；待确认：status=1 AND analysis_status=0。
	type qCount struct {
		QuestionId uint
		Cnt        int
	}
	var validCounts, pendingCounts []qCount
	w.DB.Model(&model.GeoAnswerSample{}).
		Where("status = 1 AND analysis_status = 1 AND question_id IN (?)", ids).
		Select("question_id, COUNT(*) AS cnt").
		Group("question_id").
		Scan(&validCounts)
	w.DB.Model(&model.GeoAnswerSample{}).
		Where("status = 1 AND analysis_status = 0 AND question_id IN (?)", ids).
		Select("question_id, COUNT(*) AS cnt").
		Group("question_id").
		Scan(&pendingCounts)
	for _, c := range validCounts {
		getAgg(c.QuestionId).Valid = c.Cnt
	}
	for _, c := range pendingCounts {
		getAgg(c.QuestionId).Pending = c.Cnt
	}

	// 覆盖平台：有效已确认样本涉及的不同 platform，去重排序。
	var platRows []struct {
		QuestionId uint
		Platform   string
	}
	w.DB.Model(&model.GeoAnswerSample{}).
		Where("status = 1 AND analysis_status = 1 AND question_id IN (?) AND platform <> ''", ids).
		Distinct("question_id, platform").
		Scan(&platRows)
	for _, p := range platRows {
		if p.Platform != "" {
			getAgg(p.QuestionId).Plats[p.Platform] = struct{}{}
		}
	}

	// 最近采样时间：有效样本 max(sampled_at)。
	var lastRows []struct {
		QuestionId uint
		LastAt     int64
	}
	w.DB.Model(&model.GeoAnswerSample{}).
		Where("status = 1 AND analysis_status = 1 AND question_id IN (?)", ids).
		Select("question_id, MAX(sampled_at) AS last_at").
		Group("question_id").
		Scan(&lastRows)
	for _, l := range lastRows {
		getAgg(l.QuestionId).LastSampled = l.LastAt
	}

	// 近 30 天品牌提及率：有效样本在窗口内的 brand_mentioned=1 比例。
	since := time.Now().AddDate(0, 0, -30).Unix()
	var mentionRows []struct {
		QuestionId     uint
		BrandMentioned uint
	}
	w.DB.Model(&model.GeoAnswerSample{}).
		Where("status = 1 AND analysis_status = 1 AND question_id IN (?) AND sampled_at >= ?", ids, since).
		Select("question_id, brand_mentioned").
		Scan(&mentionRows)
	for _, m := range mentionRows {
		a := getAgg(m.QuestionId)
		a.MentionDen++
		if m.BrandMentioned == 1 {
			a.MentionNum++
		}
	}

	minSampleN := w.GetGeoMonitorSetting().MinSampleN

	for _, r := range rows {
		row := &response.GeoQuestionRow{
			Id:           r.Id,
			Question:     r.Question,
			IntentType:   r.IntentType,
			FunnelStage:  r.FunnelStage,
			Locale:       r.Locale,
			RegionCode:   r.RegionCode,
			PlaceId:      r.PlaceId,
			BusinessId:   r.BusinessId,
			Priority:     int(r.Priority),
			Status:       int(r.Status),
			Tags:         parseGeoStringArray(r.Tags),
			TargetUrls:   parseGeoStringArray(r.TargetUrls),
			OwnerAdminId: r.OwnerAdminId,
			Notes:        r.Notes,
			CreatedTime:  r.CreatedTime,
			UpdatedTime:  r.UpdatedTime,
		}
		if a := aggMap[r.Id]; a != nil {
			row.ValidSampleCount = a.Valid
			row.PendingSampleCount = a.Pending
			plats := make([]string, 0, len(a.Plats))
			for p := range a.Plats {
				plats = append(plats, p)
			}
			sort.Strings(plats)
			row.Platforms = plats
			row.LastSampledAt = a.LastSampled
			row.RecentMentionRate = &response.GeoMetric{
				Numerator:    a.MentionNum,
				Denominator:  a.MentionDen,
				Rate:         geomonitor.RatePtr(a.MentionNum, a.MentionDen),
				Insufficient: a.MentionDen < minSampleN,
			}
		} else {
			row.Platforms = []string{}
			row.RecentMentionRate = &response.GeoMetric{Insufficient: true}
		}
		out = append(out, row)
	}
	return out, nil
}

// SaveGeoQuestion 新建（id=0）或编辑（id>0 部分更新）问题。
//
// 唯一作用域 (question_hash, locale, place_id, business_id)，归档问题仍占用；
// 编辑时排除自身 ID；id 限定当前站点库。
func (w *Website) SaveGeoQuestion(req *request.GeoQuestionSave, fields map[string]json.RawMessage, adminId uint) (*response.GeoQuestionRow, error) {
	if req == nil {
		return nil, fmt.Errorf("请求体不能为空")
	}

	var existing *model.GeoQuestion
	if req.Id > 0 {
		var q model.GeoQuestion
		if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), req.Id).First(&q).Error; err != nil {
			return nil, fmt.Errorf("问题不存在")
		}
		existing = &q
	}

	base := existing
	if base == nil {
		base = &model.GeoQuestion{
			IntentType:   "other",
			FunnelStage:  "awareness",
			Locale:       "zh-CN",
			Priority:     2,
			Status:       1,
			OwnerAdminId: adminId,
		}
	}

	if _, ok := fields["question"]; ok {
		q := strings.TrimSpace(req.Question)
		if l := len([]rune(q)); l < 1 || l > 500 {
			return nil, fmt.Errorf("question: 长度必须在 1-500 字符之间")
		}
		base.Question = q
	}
	if _, ok := fields["intent_type"]; ok {
		if !IsGeoIntentType(req.IntentType) {
			return nil, fmt.Errorf("intent_type: 非法枚举 %q", req.IntentType)
		}
		base.IntentType = req.IntentType
	}
	if _, ok := fields["funnel_stage"]; ok {
		if !IsGeoFunnelStage(req.FunnelStage) {
			return nil, fmt.Errorf("funnel_stage: 非法枚举 %q", req.FunnelStage)
		}
		base.FunnelStage = req.FunnelStage
	}
	if _, ok := fields["locale"]; ok {
		loc := strings.TrimSpace(req.Locale)
		if l := len([]rune(loc)); l < 1 || l > 16 {
			return nil, fmt.Errorf("locale: 长度必须在 1-16 之间")
		}
		base.Locale = loc
	}
	if _, ok := fields["region_code"]; ok {
		code := strings.TrimSpace(req.RegionCode)
		if len([]rune(code)) > 32 {
			return nil, fmt.Errorf("region_code: 最长 32 字符")
		}
		if code != "" {
			var cnt int64
			w.DB.Model(&model.GeoRegion{}).Where(dialect.Q(w.DB, "`code` = ?"), code).Count(&cnt)
			if cnt == 0 {
				return nil, fmt.Errorf("region_code: %q 不在区域库中", code)
			}
		}
		base.RegionCode = code
	}
	if _, ok := fields["place_id"]; ok {
		if req.PlaceId > 0 {
			var place model.Place
			if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), req.PlaceId).First(&place).Error; err != nil || place.Status != 1 {
				return nil, fmt.Errorf("place_id: 分站不存在或已停用")
			}
		}
		base.PlaceId = req.PlaceId
	}
	if _, ok := fields["business_id"]; ok {
		if req.BusinessId > 0 {
			var biz model.GeoBusiness
			if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), req.BusinessId).First(&biz).Error; err != nil || biz.Status != 1 {
				return nil, fmt.Errorf("business_id: 业务线不存在或已停用")
			}
		}
		base.BusinessId = req.BusinessId
	}
	if _, ok := fields["priority"]; ok {
		if req.Priority < 1 || req.Priority > 3 {
			return nil, fmt.Errorf("priority: 必须在 1-3 之间")
		}
		base.Priority = uint(req.Priority)
	}
	if _, ok := fields["status"]; ok {
		if req.Status < 0 || req.Status > 2 {
			return nil, fmt.Errorf("status: 仅支持 0/1/2")
		}
		base.Status = uint(req.Status)
	}
	if _, ok := fields["tags"]; ok {
		tags, err := validateGeoTags(req.Tags)
		if err != nil {
			return nil, err
		}
		base.Tags = marshalGeoStringArray(tags)
	}
	if _, ok := fields["target_urls"]; ok {
		urls, err := validateGeoTargetUrls(req.TargetUrls)
		if err != nil {
			return nil, err
		}
		base.TargetUrls = marshalGeoStringArray(urls)
	}
	if _, ok := fields["owner_admin_id"]; ok {
		base.OwnerAdminId = req.OwnerAdminId
	}
	if _, ok := fields["notes"]; ok {
		if l := len([]rune(req.Notes)); l > 1000 {
			return nil, fmt.Errorf("notes: 最长 1000 字符")
		}
		base.Notes = req.Notes
	}

	// 新建时问题原文必填；编辑未传 question 时保留原值。
	if strings.TrimSpace(base.Question) == "" {
		return nil, fmt.Errorf("question: 必填")
	}
	base.QuestionHash = geomonitor.QuestionHash(base.Question)

	// 唯一冲突检查（含归档；编辑排除自身）。
	var dup model.GeoQuestion
	err := w.DB.Where(
		"question_hash = ? AND locale = ? AND place_id = ? AND business_id = ? AND id <> ?",
		base.QuestionHash, base.Locale, base.PlaceId, base.BusinessId, base.Id,
	).First(&dup).Error
	if err == nil {
		return nil, &GeoDuplicateError{Object: "问题", DuplicateId: dup.Id}
	}

	if existing == nil {
		// gorm Create 对「零值 + default:1」的字段会从 INSERT 中省略，并在写回时把内存里的
		// Status 改成默认值 1；必须在 Create 之前记录意图，之后显式补写暂停状态。
		explicitPaused := base.Status == 0
		if err := w.DB.Create(base).Error; err != nil {
			return nil, err
		}
		if explicitPaused {
			if err := w.DB.Model(&model.GeoQuestion{}).Where(dialect.Q(w.DB, "`id` = ?"), base.Id).UpdateColumn("status", 0).Error; err != nil {
				return nil, err
			}
			base.Status = 0
		}
	} else {
		updates := map[string]interface{}{
			"question":       base.Question,
			"question_hash":  base.QuestionHash,
			"intent_type":    base.IntentType,
			"funnel_stage":   base.FunnelStage,
			"locale":         base.Locale,
			"region_code":    base.RegionCode,
			"place_id":       base.PlaceId,
			"business_id":    base.BusinessId,
			"priority":       base.Priority,
			"status":         base.Status,
			"tags":           base.Tags,
			"target_urls":    base.TargetUrls,
			"owner_admin_id": base.OwnerAdminId,
			"notes":          base.Notes,
		}
		if err := w.DB.Model(&model.GeoQuestion{}).Where(dialect.Q(w.DB, "`id` = ?"), base.Id).Updates(updates).Error; err != nil {
			return nil, err
		}
	}

	rows, err := w.buildGeoQuestionRows([]*model.GeoQuestion{base})
	if err != nil {
		return nil, err
	}
	return rows[0], nil
}

// SetGeoQuestionsStatus 批量修改问题状态（最多 500 个 ID），返回更新条数。
func (w *Website) SetGeoQuestionsStatus(ids []uint, status int) (int64, error) {
	if len(ids) == 0 {
		return 0, fmt.Errorf("ids: 不能为空")
	}
	if len(ids) > 500 {
		return 0, fmt.Errorf("ids: 单次最多 500 个")
	}
	if status < 0 || status > 2 {
		return 0, fmt.Errorf("status: 仅支持 0/1/2")
	}
	res := w.DB.Model(&model.GeoQuestion{}).Where(dialect.Q(w.DB, "`id` IN (?)"), ids).Update("status", status)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// ImportGeoQuestions 从 CSV 导入问题库。
//
// UTF-8（允许 BOM）；5MB / 5000 行上限；tags/target_urls 支持 JSON 数组或 | 分隔；
// 行级错误跳过继续，错误列表最多 200 条；每 200 行一个事务；数据库级错误回滚当前批并立即停止，
// 已提交批次计入 created，回滚批次不计入。Committed 记录已提交的行数。
func (w *Website) ImportGeoQuestions(in io.Reader) (*response.GeoImportResult, error) {
	result := &response.GeoImportResult{Errors: []response.GeoImportError{}}

	data, err := io.ReadAll(io.LimitReader(in, geoQuestionImportMaxBytes+1))
	if err != nil {
		return result, err
	}
	if len(data) > geoQuestionImportMaxBytes {
		return result, fmt.Errorf("导入文件超过 5MB 上限")
	}
	// 剥除 UTF-8 BOM（表头首列名会带 BOM 前缀）。
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))

	reader := csv.NewReader(bytes.NewReader(data))
	reader.FieldsPerRecord = -1
	header, err := reader.Read()
	if err != nil {
		return result, fmt.Errorf("CSV 解析失败：%v", err)
	}
	colIdx := map[string]int{}
	for i, h := range header {
		colIdx[strings.TrimSpace(h)] = i
	}

	// 本批已出现的作用域，避免同一文件内重复插入。
	seenInBatch := map[string]struct{}{}
	var batch []*model.GeoQuestion

	flushBatch := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := w.DB.Transaction(func(tx *gorm.DB) error {
			for _, q := range batch {
				// 同 SaveGeoQuestion：在 Create 之前记录显式 status=0（Create 会把内存值刷成默认 1）。
				importPaused := q.Status == 0
				if err := tx.Create(q).Error; err != nil {
					return err
				}
				if importPaused {
					if err := tx.Model(&model.GeoQuestion{}).Where(dialect.Q(w.DB, "`id` = ?"), q.Id).UpdateColumn("status", 0).Error; err != nil {
						return err
					}
					q.Status = 0
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		result.Created += len(batch)
		result.Committed += len(batch)
		batch = batch[:0]
		return nil
	}

	rowNo := 1
	for {
		record, err := reader.Read()
		if err == io.EOF {
			break
		}
		rowNo++
		if err != nil {
			result.Invalid++
			appendGeoImportError(result, rowNo, "csv", err.Error())
			continue
		}
		if rowNo-1 > geoQuestionImportMaxRows {
			return result, fmt.Errorf("导入行数超过 5000 上限")
		}
		result.Total++

		q, rowErr := w.parseGeoQuestionRow(record, colIdx)
		if rowErr != nil {
			result.Invalid++
			appendGeoImportError(result, rowNo, rowErr.field, rowErr.message)
			continue
		}

		// 重复判断同时查库内唯一作用域与本批已出现记录。
		var dup model.GeoQuestion
		scopeErr := w.DB.Where(
			"question_hash = ? AND locale = ? AND place_id = ? AND business_id = ?",
			q.QuestionHash, q.Locale, q.PlaceId, q.BusinessId,
		).First(&dup).Error
		if scopeErr == nil {
			result.Duplicate++
			continue
		}
		scopeKey := q.QuestionHash + "|" + q.Locale + "|" +
			strconv.FormatUint(uint64(q.PlaceId), 10) + "|" +
			strconv.FormatUint(uint64(q.BusinessId), 10)
		if _, ok := seenInBatch[scopeKey]; ok {
			result.Duplicate++
			continue
		}
		seenInBatch[scopeKey] = struct{}{}
		batch = append(batch, q)

		if len(batch) >= geoQuestionImportBatch {
			if err := flushBatch(); err != nil {
				slog.Error("GEO 问题导入：批次写入失败，停止后续导入", "site_id", w.Id, "error", err)
				return result, fmt.Errorf("数据库错误：%v", err)
			}
		}
	}

	if err := flushBatch(); err != nil {
		slog.Error("GEO 问题导入：批次写入失败，停止后续导入", "site_id", w.Id, "error", err)
		return result, fmt.Errorf("数据库错误：%v", err)
	}

	slog.Info("GEO 问题导入完成",
		"site_id", w.Id, "total", result.Total, "created", result.Created,
		"duplicate", result.Duplicate, "invalid", result.Invalid)
	return result, nil
}

// geoRowFieldErr 是 CSV 单行校验错误（field 定位字段名，message 可读原因）。
type geoRowFieldErr struct {
	field   string
	message string
}

// parseGeoQuestionRow 解析并校验 CSV 一行；返回落库模型或字段错误。
func (w *Website) parseGeoQuestionRow(record []string, colIdx map[string]int) (*model.GeoQuestion, *geoRowFieldErr) {
	get := func(name string) string {
		i, ok := colIdx[name]
		if !ok || i >= len(record) {
			return ""
		}
		return strings.TrimSpace(record[i])
	}

	q := &model.GeoQuestion{
		IntentType:  "other",
		FunnelStage: "awareness",
		Locale:      "zh-CN",
		Priority:    2,
		Status:      1,
	}

	question := get("question")
	if l := len([]rune(question)); l < 1 || l > 500 {
		return nil, &geoRowFieldErr{"question", "长度必须在 1-500 字符之间"}
	}
	q.Question = question
	q.QuestionHash = geomonitor.QuestionHash(question)

	if v := get("intent_type"); v != "" {
		if !IsGeoIntentType(v) {
			return nil, &geoRowFieldErr{"intent_type", "非法枚举: " + v}
		}
		q.IntentType = v
	}
	if v := get("funnel_stage"); v != "" {
		if !IsGeoFunnelStage(v) {
			return nil, &geoRowFieldErr{"funnel_stage", "非法枚举: " + v}
		}
		q.FunnelStage = v
	}
	if v := get("locale"); v != "" {
		if l := len([]rune(v)); l < 1 || l > 16 {
			return nil, &geoRowFieldErr{"locale", "长度必须在 1-16 之间"}
		}
		q.Locale = v
	}
	if v := get("region_code"); v != "" {
		if len([]rune(v)) > 32 {
			return nil, &geoRowFieldErr{"region_code", "最长 32 字符"}
		}
		var cnt int64
		w.DB.Model(&model.GeoRegion{}).Where(dialect.Q(w.DB, "`code` = ?"), v).Count(&cnt)
		if cnt == 0 {
			return nil, &geoRowFieldErr{"region_code", "不在区域库中: " + v}
		}
		q.RegionCode = v
	}
	if v := get("place_id"); v != "" {
		pid, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return nil, &geoRowFieldErr{"place_id", "必须是非负整数"}
		}
		if pid > 0 {
			var place model.Place
			if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), pid).First(&place).Error; err != nil || place.Status != 1 {
				return nil, &geoRowFieldErr{"place_id", "分站不存在或已停用: " + v}
			}
		}
		q.PlaceId = uint(pid)
	}
	if v := get("business_id"); v != "" {
		bid, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return nil, &geoRowFieldErr{"business_id", "必须是非负整数"}
		}
		if bid > 0 {
			var biz model.GeoBusiness
			if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), bid).First(&biz).Error; err != nil || biz.Status != 1 {
				return nil, &geoRowFieldErr{"business_id", "业务线不存在或已停用: " + v}
			}
		}
		q.BusinessId = uint(bid)
	}
	if v := get("priority"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 3 {
			return nil, &geoRowFieldErr{"priority", "必须在 1-3 之间"}
		}
		q.Priority = uint(p)
	}
	if v := get("status"); v != "" {
		s, err := strconv.Atoi(v)
		if err != nil || s < 0 || s > 2 {
			return nil, &geoRowFieldErr{"status", "仅支持 0/1/2"}
		}
		q.Status = uint(s)
	}
	if v := get("tags"); v != "" {
		tags, err := parseGeoTagsCell(v)
		if err != nil {
			return nil, &geoRowFieldErr{"tags", err.Error()}
		}
		tags, err = validateGeoTags(tags)
		if err != nil {
			return nil, &geoRowFieldErr{"tags", err.Error()}
		}
		q.Tags = marshalGeoStringArray(tags)
	}
	if v := get("target_urls"); v != "" {
		urls, err := parseGeoTagsCell(v)
		if err != nil {
			return nil, &geoRowFieldErr{"target_urls", err.Error()}
		}
		urls, err = validateGeoTargetUrls(urls)
		if err != nil {
			return nil, &geoRowFieldErr{"target_urls", err.Error()}
		}
		q.TargetUrls = marshalGeoStringArray(urls)
	}
	if v := get("notes"); v != "" {
		if l := len([]rune(v)); l > 1000 {
			return nil, &geoRowFieldErr{"notes", "最长 1000 字符"}
		}
		q.Notes = v
	}
	return q, nil
}

// appendGeoImportError 追加一条导入错误，超过 200 条上限后静默丢弃。
func appendGeoImportError(result *response.GeoImportResult, row int, field, message string) {
	if len(result.Errors) >= geoQuestionImportMaxErrors {
		return
	}
	result.Errors = append(result.Errors, response.GeoImportError{Row: row, Field: field, Message: message})
}

// ExportGeoQuestionsCSV 按筛选导出问题库 CSV（忽略分页）。
//
// 先回调 onMeta(total, truncated) 再写表头 / 行；超 50,000 行按稳定排序取前 50,000；
// 分批 FindInBatches 边查边写，不把全量行载入内存；UTF-8 BOM；所有字符串单元格
// 经 SanitizeCSVCell 防公式注入；列与导入兼容。
func (w *Website) ExportGeoQuestionsCSV(out io.Writer, filter GeoQuestionListFilter, onMeta func(total int64, truncated bool)) error {
	q := w.buildGeoQuestionQuery(filter)

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return err
	}
	truncated := total > geoQuestionExportMaxRows
	if onMeta != nil {
		onMeta(total, truncated)
	}

	if _, err := out.Write([]byte("\xEF\xBB\xBF")); err != nil {
		return err
	}
	writer := csv.NewWriter(out)
	header := []string{
		"id", "question", "intent_type", "funnel_stage", "locale", "region_code",
		"place_id", "business_id", "priority", "status", "tags", "target_urls", "notes",
	}
	if err := writer.Write(header); err != nil {
		return err
	}

	listQ := q.Order(dialect.Q(w.DB, "`updated_time` desc, `id` desc"))
	if truncated {
		listQ = listQ.Limit(geoQuestionExportMaxRows)
	}
	var rows []*model.GeoQuestion
	res := listQ.FindInBatches(&rows, geoCsvExportBatchSize, func(tx *gorm.DB, batch int) error {
		for _, r := range rows {
			tags := strings.Join(parseGeoStringArray(r.Tags), "|")
			urls := strings.Join(parseGeoStringArray(r.TargetUrls), "|")
			record := []string{
				strconv.FormatUint(uint64(r.Id), 10),
				geomonitor.SanitizeCSVCell(r.Question),
				geomonitor.SanitizeCSVCell(r.IntentType),
				geomonitor.SanitizeCSVCell(r.FunnelStage),
				geomonitor.SanitizeCSVCell(r.Locale),
				geomonitor.SanitizeCSVCell(r.RegionCode),
				strconv.FormatUint(uint64(r.PlaceId), 10),
				strconv.FormatUint(uint64(r.BusinessId), 10),
				strconv.Itoa(int(r.Priority)),
				strconv.Itoa(int(r.Status)),
				geomonitor.SanitizeCSVCell(tags),
				geomonitor.SanitizeCSVCell(urls),
				geomonitor.SanitizeCSVCell(r.Notes),
			}
			if err := writer.Write(record); err != nil {
				return err
			}
		}
		rows = rows[:0]
		return nil
	})
	if res.Error != nil {
		return res.Error
	}
	writer.Flush()
	return writer.Error()
}

// parseGeoStringArray 解析 JSON 文本数组；空 / NULL / 非法 → 空数组 []。
func parseGeoStringArray(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" || strings.EqualFold(text, "null") {
		return []string{}
	}
	var arr []string
	if err := json.Unmarshal([]byte(text), &arr); err != nil {
		return []string{}
	}
	if arr == nil {
		return []string{}
	}
	return arr
}

// marshalGeoStringArray 序列化字符串数组；空数组落库为空串（读取层归一为空数组）。
func marshalGeoStringArray(arr []string) string {
	if len(arr) == 0 {
		return ""
	}
	buf, _ := json.Marshal(arr)
	return string(buf)
}

// validateGeoTags 校验标签：最多 10 个，每个最长 32 字符，去空保序去重。
func validateGeoTags(tags []string) ([]string, error) {
	out := make([]string, 0, len(tags))
	seen := map[string]struct{}{}
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if len([]rune(t)) > 32 {
			return nil, fmt.Errorf("tags: 单项最长 32 字符")
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	if len(out) > 10 {
		return nil, fmt.Errorf("tags: 最多 10 个")
	}
	return out, nil
}

// validateGeoTargetUrls 校验目标 URL：最多 5 个，仅 http/https，去空保序去重。
func validateGeoTargetUrls(urls []string) ([]string, error) {
	out := make([]string, 0, len(urls))
	seen := map[string]struct{}{}
	for _, u := range urls {
		u = strings.TrimSpace(u)
		if u == "" {
			continue
		}
		if _, _, _, err := geomonitor.NormalizeURL(u); err != nil {
			return nil, fmt.Errorf("target_urls: %q 非法：%v", u, err)
		}
		if _, ok := seen[u]; ok {
			continue
		}
		seen[u] = struct{}{}
		out = append(out, u)
	}
	if len(out) > 5 {
		return nil, fmt.Errorf("target_urls: 最多 5 个")
	}
	return out, nil
}

// parseGeoTagsCell 解析 tags / target_urls 单元格：JSON 数组优先，否则按 | 分隔。
func parseGeoTagsCell(cell string) ([]string, error) {
	cell = strings.TrimSpace(cell)
	if cell == "" {
		return []string{}, nil
	}
	if strings.HasPrefix(cell, "[") {
		var arr []string
		if err := json.Unmarshal([]byte(cell), &arr); err != nil {
			return nil, err
		}
		return arr, nil
	}
	parts := strings.Split(cell, "|")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out, nil
}
