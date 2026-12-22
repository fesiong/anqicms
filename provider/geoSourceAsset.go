package provider

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider/geomonitor"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

// GEO 信源库校验上限（规格 5.4 / 8.3）。
const (
	geoSourceMaxTitleRunes  = 255
	geoSourceMaxUrlRunes    = 1000
	geoSourceMaxPublisher   = 128
	geoSourceMaxNotes       = 1000
	geoSourceMaxQuestionIds = 100
	geoSourceStatusMax      = 500
	geoSourceTimeSkew       = 300
)

// GEO 信源 CSV 导入导出上限（规格 5.6 / 8.3）。
const (
	geoSourceImportMaxBytes  = 5 << 20
	geoSourceImportMaxRows   = 5000
	geoSourceImportBatch     = 200
	geoSourceImportMaxErrors = 200
	geoSourceExportMaxRows   = 50000
	geoSourceMinPublishedAt  = 0 // 1970-01-01 UTC
)

// geoSourceOrderCols 信源列表排序白名单（规格 5.4）。
var geoSourceOrderCols = map[string]string{
	"updated_time":   "geo_source_assets.updated_time",
	"created_time":   "geo_source_assets.created_time",
	"next_review_at": "geo_source_assets.next_review_at",
}

func geoSourceOrderClause(orderBy, order string) (string, error) {
	col, ok := geoSourceOrderCols[orderBy]
	if !ok {
		col = geoSourceOrderCols["updated_time"]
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

// applyGeoSourceFilter 把信源筛选条件落到查询构造器上。
func applyGeoSourceFilter(w *Website, q *gorm.DB, filter GeoSourceListFilter) (*gorm.DB, error) {
	if kw := strings.TrimSpace(filter.Keyword); kw != "" {
		like := "%" + geoEscapeLike(kw) + "%"
		q = q.Where(dialect.Like(w.DB, "`title` LIKE ? OR `url` LIKE ?"), like, like)
	}
	if strings.TrimSpace(filter.SourceType) != "" {
		q = q.Where(dialect.Q(w.DB, "`source_type` = ?"), strings.TrimSpace(filter.SourceType))
	}
	if filter.PublishStatus != nil {
		q = q.Where(dialect.Q(w.DB, "`publish_status` = ?"), *filter.PublishStatus)
	}
	if filter.Status != nil {
		q = q.Where(dialect.Q(w.DB, "`status` = ?"), *filter.Status)
	}
	if filter.QuestionId != nil {
		sub := w.DB.Model(&model.GeoSourceQuestion{}).
			Where(dialect.Q(w.DB, "`question_id` = ?"), *filter.QuestionId).
			Select(dialect.Q(w.DB, "`source_id`"))
		q = q.Where(dialect.Q(w.DB, "`id` IN (?)"), sub)
	}
	if filter.Cited != nil {
		sub := w.DB.Model(&model.GeoCitation{}).
			Joins(dialect.Q(w.DB, "JOIN geo_answer_samples ON geo_answer_samples.`id` = geo_citations.`sample_id`")).
			Where(dialect.Q(w.DB, "geo_answer_samples.`status` = 1 AND geo_answer_samples.`analysis_status` = 1")).
			Select(dialect.Q(w.DB, "DISTINCT geo_citations.`url_hash`"))
		if *filter.Cited == 1 {
			q = q.Where(dialect.Q(w.DB, "`url_hash` IN (?)"), sub)
		} else {
			q = q.Where(dialect.Q(w.DB, "`url_hash` NOT IN (?)"), sub)
		}
	}
	if filter.Due != nil {
		now := time.Now().Unix()
		if *filter.Due == 1 {
			q = q.Where(dialect.Q(w.DB, "`next_review_at` > 0 AND `next_review_at` <= ?"), now)
		} else {
			q = q.Where(dialect.Q(w.DB, "`next_review_at` = 0 OR `next_review_at` > ?"), now)
		}
	}
	return q, nil
}

// geoSourceAggregation 批量聚合信源引用与关联问题计数（禁止 N+1）。
type geoSourceAggregation struct {
	linkedQuestionCount int64
	citedSampleCount    int64
	citedQuestionCount  int64
	lastCitedAt         int64
	questionIds         []uint
}

// geoBatchSourceAggregate 按当前页信源 ID 一次性聚合：
//   - linked_question_count：关联且存在于 geo_questions 的不同问题数（含归档）；
//   - cited_sample_count：有效已确认样本引用该 url_hash 的去重样本数（同一回答多次引用只计 1）；
//   - cited_question_count：被引用样本关联的不同问题数；
//   - last_cited_at：这些样本 max(sampled_at)，无则 0。
func geoBatchSourceAggregate(w *Website, assets []model.GeoSourceAsset) map[uint]geoSourceAggregation {
	result := map[uint]geoSourceAggregation{}
	if len(assets) == 0 {
		return result
	}
	ids := make([]uint, 0, len(assets))
	hashById := map[uint]string{}
	for _, a := range assets {
		ids = append(ids, a.Id)
		hashById[a.Id] = a.UrlHash
		result[a.Id] = geoSourceAggregation{}
	}

	// 关联问题计数（JOIN 问题表，只统计存在的问题；归档问题仍计入）。
	var linkedRows []struct {
		SourceId uint
		Cnt      int64
	}
	_ = w.DB.Model(&model.GeoSourceQuestion{}).
		Joins(dialect.Q(w.DB, "JOIN geo_questions ON geo_questions.`id` = geo_source_questions.`question_id`")).
		Where(dialect.Q(w.DB, "geo_source_questions.`source_id` IN (?)"), ids).
		Group(dialect.Q(w.DB, "geo_source_questions.`source_id`")).
		Select(dialect.Q(w.DB, "geo_source_questions.`source_id` AS source_id, COUNT(DISTINCT geo_source_questions.`question_id`) AS cnt")).
		Scan(&linkedRows).Error
	for _, r := range linkedRows {
		agg := result[r.SourceId]
		agg.linkedQuestionCount = r.Cnt
		result[r.SourceId] = agg
	}

	// 信源 ↔ 问题 ID 回显。
	var relRows []model.GeoSourceQuestion
	_ = w.DB.Where(dialect.Q(w.DB, "`source_id` IN (?)"), ids).Find(&relRows).Error
	idsBySource := map[uint][]uint{}
	for _, r := range relRows {
		idsBySource[r.SourceId] = append(idsBySource[r.SourceId], r.QuestionId)
	}
	for sid, qids := range idsBySource {
		agg := result[sid]
		agg.questionIds = qids
		result[sid] = agg
	}

	// 引用聚合：仅有效已确认样本（status=1 AND analysis_status=1）。
	hashes := make([]string, 0, len(assets))
	for _, a := range assets {
		if a.UrlHash != "" {
			hashes = append(hashes, a.UrlHash)
		}
	}
	if len(hashes) > 0 {
		var citedRows []struct {
			UrlHash   string
			Samples   int64
			Questions int64
			LastCited int64
		}
		_ = w.DB.Model(&model.GeoCitation{}).
			Joins(dialect.Q(w.DB, "JOIN geo_answer_samples ON geo_answer_samples.`id` = geo_citations.`sample_id`")).
			Where(dialect.Q(w.DB, "geo_answer_samples.`status` = 1 AND geo_answer_samples.`analysis_status` = 1")).
			Where(dialect.Q(w.DB, "geo_citations.`url_hash` IN (?)"), hashes).
			Group(dialect.Q(w.DB, "geo_citations.`url_hash`")).
			Select(dialect.Q(w.DB, "geo_citations.`url_hash` AS url_hash, COUNT(DISTINCT geo_citations.`sample_id`) AS samples, COUNT(DISTINCT geo_answer_samples.`question_id`) AS questions, MAX(geo_answer_samples.`sampled_at`) AS last_cited")).
			Scan(&citedRows).Error
		hashToId := map[string]uint{}
		for _, a := range assets {
			hashToId[a.UrlHash] = a.Id
		}
		for _, r := range citedRows {
			sid, ok := hashToId[r.UrlHash]
			if !ok {
				continue
			}
			agg := result[sid]
			agg.citedSampleCount = r.Samples
			agg.citedQuestionCount = r.Questions
			agg.lastCitedAt = r.LastCited
			result[sid] = agg
		}
	}
	return result
}

// buildGeoSourceRow 组装信源列表行（含聚合与关联问题 ID）。
func buildGeoSourceRow(w *Website, asset *model.GeoSourceAsset, agg geoSourceAggregation) *response.GeoSourceAssetRow {
	return &response.GeoSourceAssetRow{
		Id:                  asset.Id,
		Title:               asset.Title,
		Url:                 asset.Url,
		UrlHash:             asset.UrlHash,
		SourceType:          asset.SourceType,
		Publisher:           asset.Publisher,
		PublishedAt:         asset.PublishedAt,
		PublishStatus:       int(asset.PublishStatus),
		VerifiedAt:          asset.VerifiedAt,
		NextReviewAt:        asset.NextReviewAt,
		OwnerAdminId:        asset.OwnerAdminId,
		Notes:               asset.Notes,
		Status:              int(asset.Status),
		CreatedTime:         asset.CreatedTime,
		UpdatedTime:         asset.UpdatedTime,
		LinkedQuestionCount: agg.linkedQuestionCount,
		CitedSampleCount:    agg.citedSampleCount,
		CitedQuestionCount:  agg.citedQuestionCount,
		LastCitedAt:         agg.lastCitedAt,
		QuestionIds:         agg.questionIds,
	}
}

// GetGeoSourceAssetList 查询信源台账列表（聚合按当前页 ID 批量查询）。
func (w *Website) GetGeoSourceAssetList(filter GeoSourceListFilter) ([]*response.GeoSourceAssetRow, int64, error) {
	if w.DB == nil {
		return nil, 0, fmt.Errorf("站点未初始化")
	}
	q := w.DB.Model(&model.GeoSourceAsset{})
	var err error
	if q, err = applyGeoSourceFilter(w, q, filter); err != nil {
		return nil, 0, err
	}
	orderBy := strings.TrimSpace(filter.OrderBy)
	if orderBy == "" {
		orderBy = "updated_time"
	}
	orderClause, err := geoSourceOrderClause(orderBy, filter.Order)
	if err != nil {
		return nil, 0, err
	}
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
	var assets []model.GeoSourceAsset
	if err := q.Order(orderClause).Limit(pageSize).Offset((current - 1) * pageSize).Find(&assets).Error; err != nil {
		return nil, 0, err
	}

	aggMap := geoBatchSourceAggregate(w, assets)
	rows := make([]*response.GeoSourceAssetRow, 0, len(assets))
	for i := range assets {
		rows = append(rows, buildGeoSourceRow(w, &assets[i], aggMap[assets[i].Id]))
	}
	return rows, total, nil
}

// SaveGeoSourceAsset 新建 / 编辑信源（id=0 新建，id>0 部分更新）。
func (w *Website) SaveGeoSourceAsset(req *request.GeoSourceSave, fields map[string]json.RawMessage, adminId uint) (*response.GeoSourceAssetRow, error) {
	if w.DB == nil {
		return nil, fmt.Errorf("站点未初始化")
	}
	isNew := req.Id == 0
	var existing model.GeoSourceAsset
	if !isNew {
		if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), req.Id).First(&existing).Error; err != nil {
			return nil, fmt.Errorf("信源不存在")
		}
	}
	asset := existing

	_, hasTitle := fields["title"]
	_, hasUrl := fields["url"]
	_, hasSourceType := fields["source_type"]
	_, hasPublisher := fields["publisher"]
	_, hasPublishedAt := fields["published_at"]
	_, hasPublishStatus := fields["publish_status"]
	_, hasNextReviewAt := fields["next_review_at"]
	_, hasOwnerAdminId := fields["owner_admin_id"]
	_, hasNotes := fields["notes"]
	_, hasQuestionIds := fields["question_ids"]
	_, hasStatus := fields["status"]

	if hasTitle {
		title := strings.TrimSpace(req.Title)
		if utf8.RuneCountInString(title) == 0 {
			return nil, fmt.Errorf("title: 必填")
		}
		if utf8.RuneCountInString(title) > geoSourceMaxTitleRunes {
			return nil, fmt.Errorf("title: 最长 %d 字符", geoSourceMaxTitleRunes)
		}
		asset.Title = title
	} else if isNew {
		return nil, fmt.Errorf("title: 必填")
	}

	if hasUrl {
		raw := strings.TrimSpace(req.Url)
		if raw == "" {
			return nil, fmt.Errorf("url: 必填")
		}
		if utf8.RuneCountInString(raw) > geoSourceMaxUrlRunes {
			return nil, fmt.Errorf("url: 最长 %d 字符", geoSourceMaxUrlRunes)
		}
		normalized, hash, _, err := geomonitor.NormalizeURL(raw)
		if err != nil {
			return nil, fmt.Errorf("url: %s", err.Error())
		}
		asset.Url = normalized
		asset.UrlHash = hash
	} else if isNew {
		return nil, fmt.Errorf("url: 必填")
	}

	if hasSourceType {
		st := strings.TrimSpace(req.SourceType)
		if st == "" {
			st = "other"
		}
		if !IsGeoSourceType(st) {
			return nil, fmt.Errorf("source_type: 非法值 %s", st)
		}
		asset.SourceType = st
	} else if isNew {
		asset.SourceType = "other"
	}

	if hasPublisher {
		publisher := strings.TrimSpace(req.Publisher)
		if utf8.RuneCountInString(publisher) > geoSourceMaxPublisher {
			return nil, fmt.Errorf("publisher: 最长 %d 字符", geoSourceMaxPublisher)
		}
		asset.Publisher = publisher
	}

	if hasPublishedAt {
		if req.PublishedAt < 0 {
			return nil, fmt.Errorf("published_at: 非法值")
		}
		if req.PublishedAt > 0 {
			if req.PublishedAt > time.Now().Unix()+geoSourceTimeSkew {
				return nil, fmt.Errorf("published_at: 不得晚于当前时间 5 分钟")
			}
			if req.PublishedAt < time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC).Unix() {
				return nil, fmt.Errorf("published_at: 超出合理范围")
			}
		}
		asset.PublishedAt = req.PublishedAt
	}

	if hasPublishStatus {
		if req.PublishStatus < 0 || req.PublishStatus > 4 {
			return nil, fmt.Errorf("publish_status: 非法值 %d", req.PublishStatus)
		}
		asset.PublishStatus = uint(req.PublishStatus)
	} else if isNew {
		asset.PublishStatus = 0
	}

	if hasNextReviewAt {
		if req.NextReviewAt < 0 {
			return nil, fmt.Errorf("next_review_at: 非法值")
		}
		asset.NextReviewAt = req.NextReviewAt
	}

	if hasOwnerAdminId {
		asset.OwnerAdminId = req.OwnerAdminId
	} else if isNew {
		asset.OwnerAdminId = adminId
	}

	if hasNotes {
		notes := strings.TrimSpace(req.Notes)
		if utf8.RuneCountInString(notes) > geoSourceMaxNotes {
			return nil, fmt.Errorf("notes: 最长 %d 字符", geoSourceMaxNotes)
		}
		asset.Notes = notes
	}

	if hasStatus {
		var status int
		if err := json.Unmarshal(fields["status"], &status); err != nil {
			return nil, fmt.Errorf("status: 非法值")
		}
		if status != 1 && status != 2 {
			return nil, fmt.Errorf("status: 非法值 %d", status)
		}
		asset.Status = uint(status)
	} else if isNew {
		asset.Status = 1
	}

	// url_hash 站点内唯一冲突（编辑排除自身）。
	if asset.UrlHash != "" {
		var dup model.GeoSourceAsset
		q := w.DB.Where(dialect.Q(w.DB, "`url_hash` = ?"), asset.UrlHash)
		if !isNew {
			q = q.Where(dialect.Q(w.DB, "`id` <> ?"), asset.Id)
		}
		if err := q.First(&dup).Error; err == nil {
			return nil, &GeoDuplicateError{Object: "信源", DuplicateId: dup.Id}
		}
	}

	// question_ids：省略保持、[] 清空、非空全量替换（事务内）。
	var questionIds []uint
	if hasQuestionIds {
		if len(req.QuestionIds) > geoSourceMaxQuestionIds {
			return nil, fmt.Errorf("question_ids: 最多 %d 个", geoSourceMaxQuestionIds)
		}
		questionIds = req.QuestionIds
		seen := map[uint]bool{}
		for _, qid := range questionIds {
			if qid == 0 || seen[qid] {
				continue
			}
			seen[qid] = true
			var question model.GeoQuestion
			if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), qid).First(&question).Error; err != nil {
				return nil, fmt.Errorf("question_ids: 问题 %d 不存在", qid)
			}
		}
	}

	err := w.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&asset).Error; err != nil {
			return err
		}
		if hasQuestionIds {
			if err := tx.Where(dialect.Q(w.DB, "`source_id` = ?"), asset.Id).Delete(&model.GeoSourceQuestion{}).Error; err != nil {
				return err
			}
			if len(questionIds) > 0 {
				seen := map[uint]bool{}
				relations := make([]model.GeoSourceQuestion, 0, len(questionIds))
				for _, qid := range questionIds {
					if qid == 0 || seen[qid] {
						continue
					}
					seen[qid] = true
					relations = append(relations, model.GeoSourceQuestion{SourceId: asset.Id, QuestionId: qid})
				}
				if len(relations) > 0 {
					if err := tx.CreateInBatches(relations, 100).Error; err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	aggMap := geoBatchSourceAggregate(w, []model.GeoSourceAsset{asset})
	return buildGeoSourceRow(w, &asset, aggMap[asset.Id]), nil
}

// SetGeoSourceAssetsStatus 批量归档 / 恢复信源（status 1 启用 / 2 归档）。
func (w *Website) SetGeoSourceAssetsStatus(ids []uint, status int) (int64, error) {
	if w.DB == nil {
		return 0, fmt.Errorf("站点未初始化")
	}
	if len(ids) == 0 {
		return 0, fmt.Errorf("ids: 不能为空")
	}
	if len(ids) > geoSourceStatusMax {
		return 0, fmt.Errorf("ids: 每次最多 %d 个", geoSourceStatusMax)
	}
	if status != 1 && status != 2 {
		return 0, fmt.Errorf("status: 非法值 %d", status)
	}
	res := w.DB.Model(&model.GeoSourceAsset{}).
		Where(dialect.Q(w.DB, "`id` IN (?)"), ids).
		Update("status", status)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// VerifyGeoSourceAsset 核验信源：写 verified_at=now；publish_status 仅显式传入时校验更新。
func (w *Website) VerifyGeoSourceAsset(id uint, publishStatus *int) (*response.GeoSourceAssetRow, error) {
	if w.DB == nil {
		return nil, fmt.Errorf("站点未初始化")
	}
	if id == 0 {
		return nil, fmt.Errorf("id 必须为正整数")
	}
	var asset model.GeoSourceAsset
	if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), id).First(&asset).Error; err != nil {
		return nil, fmt.Errorf("信源不存在")
	}
	updates := map[string]any{
		"verified_at": time.Now().Unix(),
	}
	if publishStatus != nil {
		if *publishStatus < 0 || *publishStatus > 4 {
			return nil, fmt.Errorf("publish_status: 非法值 %d", *publishStatus)
		}
		updates["publish_status"] = *publishStatus
		asset.PublishStatus = uint(*publishStatus)
	}
	if err := w.DB.Model(&model.GeoSourceAsset{}).Where(dialect.Q(w.DB, "`id` = ?"), id).Updates(updates).Error; err != nil {
		return nil, err
	}
	asset.VerifiedAt = updates["verified_at"].(int64)

	aggMap := geoBatchSourceAggregate(w, []model.GeoSourceAsset{asset})
	return buildGeoSourceRow(w, &asset, aggMap[asset.Id]), nil
}

// ── CSV 导入导出（规格 5.6 / 8.3）───────────────────────────────────────────

// geoSourceExportColumns 导出表头顺序。
var geoSourceExportColumns = []string{
	"id", "title", "url", "source_type", "publisher", "published_at",
	"publish_status", "verified_at", "next_review_at", "status", "notes", "question_ids",
}

// ExportGeoSourcesCSV 按筛选流式导出信源 CSV；超 50000 行按稳定排序截断。
//
// FindInBatches 分批边查边写，不把全量信源 / 关联问题载入内存；每批按 source_id
// 批量查关联问题；UTF-8 BOM；所有字符串单元格经 SanitizeCSVCell 防公式注入。
func (w *Website) ExportGeoSourcesCSV(out io.Writer, filter GeoSourceListFilter, onMeta func(total int64, truncated bool)) error {
	if w.DB == nil {
		return fmt.Errorf("站点未初始化")
	}
	q := w.DB.Model(&model.GeoSourceAsset{})
	var err error
	if q, err = applyGeoSourceFilter(w, q, filter); err != nil {
		return err
	}
	orderClause, err := geoSourceOrderClause(filter.OrderBy, filter.Order)
	if err != nil {
		return err
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return err
	}
	truncated := total > geoSourceExportMaxRows
	if onMeta != nil {
		onMeta(total, truncated)
	}

	if _, err := out.Write([]byte("\xEF\xBB\xBF")); err != nil {
		return err
	}
	writer := csv.NewWriter(out)
	if err := writer.Write(geoSourceExportColumns); err != nil {
		return err
	}

	listQ := q.Order(orderClause).Order(dialect.Q(w.DB, "`id` desc"))
	if truncated {
		listQ = listQ.Limit(geoSourceExportMaxRows)
	}

	var assets []model.GeoSourceAsset
	res := listQ.FindInBatches(&assets, geoCsvExportBatchSize, func(tx *gorm.DB, batch int) error {
		ids := make([]uint, 0, len(assets))
		for _, a := range assets {
			ids = append(ids, a.Id)
		}
		idsBySource := map[uint][]uint{}
		if len(ids) > 0 {
			var rels []model.GeoSourceQuestion
			if err := tx.Where(dialect.Q(w.DB, "`source_id` IN (?)"), ids).Order(dialect.Q(w.DB, "`source_id` asc, `question_id` asc")).Find(&rels).Error; err != nil {
				return err
			}
			for _, r := range rels {
				idsBySource[r.SourceId] = append(idsBySource[r.SourceId], r.QuestionId)
			}
		}
		for _, a := range assets {
			qids := idsBySource[a.Id]
			qidJSON, _ := json.Marshal(qids)
			record := []string{
				strconv.FormatUint(uint64(a.Id), 10),
				geomonitor.SanitizeCSVCell(a.Title),
				geomonitor.SanitizeCSVCell(a.Url),
				geomonitor.SanitizeCSVCell(a.SourceType),
				geomonitor.SanitizeCSVCell(a.Publisher),
				strconv.FormatInt(a.PublishedAt, 10),
				strconv.FormatUint(uint64(a.PublishStatus), 10),
				strconv.FormatInt(a.VerifiedAt, 10),
				strconv.FormatInt(a.NextReviewAt, 10),
				strconv.FormatUint(uint64(a.Status), 10),
				geomonitor.SanitizeCSVCell(a.Notes),
				geomonitor.SanitizeCSVCell(string(qidJSON)),
			}
			if err := writer.Write(record); err != nil {
				return err
			}
		}
		assets = assets[:0]
		return nil
	})
	if res.Error != nil {
		return res.Error
	}
	writer.Flush()
	return writer.Error()
}

// geoSourceImportRow 一批待入库信源与其关联问题。
type geoSourceImportRow struct {
	Asset       model.GeoSourceAsset
	QuestionIds []uint
}

// ImportGeoSourcesCSV 从 CSV 导入信源：行级错误跳过，每 200 行一个事务；
// 数据库级错误回滚当前批并立即停止，返回已提交统计。单行 CSV 语法错误记录物理
// 行号后继续，不因一行解析失败整文件中止。
func (w *Website) ImportGeoSourcesCSV(in io.Reader) (*response.GeoImportResult, error) {
	result := &response.GeoImportResult{Errors: []response.GeoImportError{}}
	if w.DB == nil {
		return result, fmt.Errorf("站点未初始化")
	}

	body, err := io.ReadAll(io.LimitReader(in, geoSourceImportMaxBytes+1))
	if err != nil {
		slog.Error("GEO 信源导入读取失败", "site_id", w.Id, "err", err)
		return result, err
	}
	if len(body) > geoSourceImportMaxBytes {
		return result, fmt.Errorf("文件超过 5MB 上限")
	}
	body = bytes.TrimPrefix(body, []byte("\ufeff"))

	r := csv.NewReader(bytes.NewReader(body))
	r.FieldsPerRecord = -1
	header, err := r.Read()
	if err != nil {
		slog.Error("GEO 信源 CSV 表头解析失败", "site_id", w.Id, "err", err)
		return result, fmt.Errorf("CSV 解析失败：%s", err.Error())
	}
	colIndex := map[string]int{}
	for i, h := range header {
		colIndex[strings.TrimSpace(h)] = i
	}
	get := func(row []string, name string) string {
		if i, ok := colIndex[name]; ok && i < len(row) {
			return strings.TrimSpace(row[i])
		}
		return ""
	}

	now := time.Now().Unix()
	var validRows []geoSourceImportRow
	committed := 0
	inBatchKeys := map[string]bool{}
	addError := func(row int, field, message string) {
		if len(result.Errors) < geoSourceImportMaxErrors {
			result.Errors = append(result.Errors, response.GeoImportError{Row: row, Field: field, Message: message})
		}
	}

	// 表头第 1 行；数据行从第 2 行起，逐行读取。
	physicalRow := 1
	for {
		row, readErr := r.Read()
		if readErr == io.EOF {
			break
		}
		physicalRow++
		if readErr != nil {
			result.Total++
			result.Invalid++
			addError(physicalRow, "csv", readErr.Error())
			continue
		}
		if physicalRow-1 > geoSourceImportMaxRows {
			addError(physicalRow, "file", fmt.Sprintf("超过 %d 行上限", geoSourceImportMaxRows))
			result.Total++
			result.Invalid++
			continue
		}
		result.Total++

		title := get(row, "title")
		if l := utf8.RuneCountInString(title); l < 1 || l > geoSourceMaxTitleRunes {
			addError(physicalRow, "title", "长度必须在 1-255 字符之间")
			result.Invalid++
			continue
		}

		rawURL := get(row, "url")
		if rawURL == "" {
			addError(physicalRow, "url", "必填")
			result.Invalid++
			continue
		}
		if utf8.RuneCountInString(rawURL) > geoSourceMaxUrlRunes {
			addError(physicalRow, "url", "最长 1000 字符")
			result.Invalid++
			continue
		}
		normalized, urlHash, _, urlErr := geomonitor.NormalizeURL(rawURL)
		if urlErr != nil {
			addError(physicalRow, "url", urlErr.Error())
			result.Invalid++
			continue
		}

		sourceType := get(row, "source_type")
		if sourceType == "" {
			sourceType = "other"
		}
		if !IsGeoSourceType(sourceType) {
			addError(physicalRow, "source_type", "非法枚举: "+sourceType)
			result.Invalid++
			continue
		}

		publisher := get(row, "publisher")
		if utf8.RuneCountInString(publisher) > geoSourceMaxPublisher {
			addError(physicalRow, "publisher", "最长 128 字符")
			result.Invalid++
			continue
		}

		publishedAt, ok := parseGeoSourceTimestamp(get(row, "published_at"))
		if !ok {
			addError(physicalRow, "published_at", "必须是非负整数秒")
			result.Invalid++
			continue
		}
		if publishedAt > 0 {
			if publishedAt > now+geoSourceTimeSkew {
				addError(physicalRow, "published_at", "不得晚于当前时间 5 分钟")
				result.Invalid++
				continue
			}
			if publishedAt < geoSourceMinPublishedAt {
				addError(physicalRow, "published_at", "超出合理范围")
				result.Invalid++
				continue
			}
		}

		publishStatus, ok := parseGeoSourceEnumInt(get(row, "publish_status"), 0, 4)
		if !ok {
			addError(physicalRow, "publish_status", "非法值")
			result.Invalid++
			continue
		}

		verifiedAt, ok := parseGeoSourceTimestamp(get(row, "verified_at"))
		if !ok {
			addError(physicalRow, "verified_at", "必须是非负整数秒")
			result.Invalid++
			continue
		}

		nextReviewAt, ok := parseGeoSourceTimestamp(get(row, "next_review_at"))
		if !ok {
			addError(physicalRow, "next_review_at", "必须是非负整数秒")
			result.Invalid++
			continue
		}

		status, ok := parseGeoSourceStatus(get(row, "status"))
		if !ok {
			addError(physicalRow, "status", "仅支持 1/2")
			result.Invalid++
			continue
		}

		notes := get(row, "notes")
		if utf8.RuneCountInString(notes) > geoSourceMaxNotes {
			addError(physicalRow, "notes", "最长 1000 字符")
			result.Invalid++
			continue
		}

		questionIds, qidsErr := parseGeoSourceQuestionIDs(get(row, "question_ids"))
		if qidsErr != nil {
			addError(physicalRow, "question_ids", qidsErr.Error())
			result.Invalid++
			continue
		}
		if len(questionIds) > geoSourceMaxQuestionIds {
			addError(physicalRow, "question_ids", "最多 100 个")
			result.Invalid++
			continue
		}
		if len(questionIds) > 0 {
			var found []uint
			if err := w.DB.Model(&model.GeoQuestion{}).Where(dialect.Q(w.DB, "`id` IN (?)"), questionIds).Pluck("id", &found).Error; err != nil {
				slog.Error("GEO 信源导入：校验问题存在性失败", "site_id", w.Id, "err", err)
				return result, fmt.Errorf("数据库错误：%s", err.Error())
			}
			if len(found) != len(questionIds) {
				addError(physicalRow, "question_ids", "问题不存在")
				result.Invalid++
				continue
			}
		}

		// 重复：库内 + 本批。inBatchKeys 只在整行校验通过后登记，非法行不占用幂等键。
		var dup model.GeoSourceAsset
		if err := w.DB.Where(dialect.Q(w.DB, "`url_hash` = ?"), urlHash).First(&dup).Error; err == nil {
			result.Duplicate++
			continue
		}
		if inBatchKeys[urlHash] {
			result.Duplicate++
			continue
		}

		asset := model.GeoSourceAsset{
			Title:         title,
			Url:           normalized,
			UrlHash:       urlHash,
			SourceType:    sourceType,
			Publisher:     publisher,
			PublishedAt:   publishedAt,
			PublishStatus: uint(publishStatus),
			VerifiedAt:    verifiedAt,
			NextReviewAt:  nextReviewAt,
			Status:        uint(status),
			Notes:         notes,
		}
		inBatchKeys[urlHash] = true
		validRows = append(validRows, geoSourceImportRow{Asset: asset, QuestionIds: questionIds})
	}

	flushBatch := func(rows []geoSourceImportRow) (int, error) {
		inserted := 0
		txErr := w.DB.Transaction(func(tx *gorm.DB) error {
			for i := range rows {
				if err := tx.Save(&rows[i].Asset).Error; err != nil {
					return err
				}
				if len(rows[i].QuestionIds) > 0 {
					rels := make([]model.GeoSourceQuestion, 0, len(rows[i].QuestionIds))
					for _, qid := range rows[i].QuestionIds {
						rels = append(rels, model.GeoSourceQuestion{SourceId: rows[i].Asset.Id, QuestionId: qid})
					}
					if err := tx.CreateInBatches(rels, 100).Error; err != nil {
						return err
					}
				}
				inserted++
			}
			return nil
		})
		return inserted, txErr
	}

	for start := 0; start < len(validRows); start += geoSourceImportBatch {
		end := start + geoSourceImportBatch
		if end > len(validRows) {
			end = len(validRows)
		}
		inserted, txErr := flushBatch(validRows[start:end])
		if txErr != nil {
			result.Committed = committed
			slog.Error("GEO 信源导入数据库错误，停止后续批次",
				"site_id", w.Id, "committed", committed,
				"created", result.Created, "duplicate", result.Duplicate, "invalid", result.Invalid,
				"err", txErr)
			return result, fmt.Errorf("数据库错误：%s", txErr.Error())
		}
		committed += inserted
		result.Created += inserted
	}

	slog.Info("GEO 信源导入完成",
		"site_id", w.Id, "total", result.Total, "created", result.Created,
		"duplicate", result.Duplicate, "invalid", result.Invalid, "committed", committed)
	return result, nil
}

// parseGeoSourceTimestamp 解析 Unix 秒时间戳；空串返回 0, true；非法返回 false。
func parseGeoSourceTimestamp(s string) (int64, bool) {
	if s == "" {
		return 0, true
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// parseGeoSourceEnumInt 解析枚举整数；空串返回 min；越界 / 非法返回 false。
func parseGeoSourceEnumInt(s string, min, max int) (int, bool) {
	if s == "" {
		return min, true
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < min || n > max {
		return 0, false
	}
	return n, true
}

// parseGeoSourceStatus 解析信源状态；空串默认 1（启用）；仅支持 1/2。
func parseGeoSourceStatus(s string) (int, bool) {
	if s == "" {
		return 1, true
	}
	n, err := strconv.Atoi(s)
	if err != nil || (n != 1 && n != 2) {
		return 0, false
	}
	return n, true
}

// parseGeoSourceQuestionIDs 解析 question_ids：JSON 数组优先，否则按 | 分隔。
func parseGeoSourceQuestionIDs(cell string) ([]uint, error) {
	cell = strings.TrimSpace(cell)
	if cell == "" {
		return nil, nil
	}
	if strings.HasPrefix(cell, "[") {
		var arr []uint
		if err := json.Unmarshal([]byte(cell), &arr); err != nil {
			return nil, err
		}
		return arr, nil
	}
	parts := strings.Split(cell, "|")
	out := make([]uint, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		id, err := strconv.ParseUint(p, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("question_ids: 非法问题 ID %q", p)
		}
		out = append(out, uint(id))
	}
	return out, nil
}
