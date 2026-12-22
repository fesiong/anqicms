package provider

import (
	"bytes"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider/geomonitor"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

// GEO 样本库校验上限（规格 5.3 / 8.3）。
const (
	geoSampleMaxAnswerRunes  = 100000
	geoSampleMaxCitations    = 30
	geoSampleMaxScreenshots  = 5
	geoSampleMaxCompetitors  = 20
	geoSampleCompetitorRunes = 100
	geoSampleMaxNotes        = 1000
	geoSampleMaxModelName    = 64
	geoSampleMaxQueryVariant = 500
	geoSampleMaxExternalKey  = 128
	geoSampleMaxImportBytes  = 20 << 20
	geoSampleMaxImportRows   = 2000
	geoSampleImportBatchSize = 200
	geoSampleConfirmMax      = 200
	geoSampleImportMaxErrors = 200
	geoSampleMaxScreenshotMB = 5 << 20
	geoSampleTimeSkewSeconds = 300
)

var geoSampleSearchModes = map[string]bool{"on": true, "off": true, "unknown": true}

// geoSampleMaxExportRows 导出截断行数；var 以便测试注入小上限验证截断头。
var geoSampleMaxExportRows int64 = 50000

// geoSampleAllowedImageExt 截图附件扩展名白名单（拒绝 SVG/HTML/视频/远程附件）。
var geoSampleAllowedImageExt = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true,
}

// geoMonitorSetting 解析当前生效的监测配置：优先 Worker B 的读取方法，
// 回落到站点副本，最后给默认配置（保证无配置时不panic）。
func geoMonitorSetting(w *Website) *config.GeoMonitorConfig {
	if cfg := w.GetGeoMonitorSetting(); cfg != nil {
		return cfg
	}
	if w.GeoMonitor != nil {
		return w.GeoMonitor
	}
	return config.DefaultGeoMonitorConfig()
}

// geoPlatformByKey 在配置平台列表中按 key 查找（大小写敏感）。
func geoPlatformByKey(cfg *config.GeoMonitorConfig, key string) (config.GeoMonitorPlatform, bool) {
	for _, p := range cfg.Platforms {
		if p.Key == key {
			return p, true
		}
	}
	return config.GeoMonitorPlatform{}, false
}

// geoPlatformLabel 平台展示名：配置 label 优先，缺失时回退原 key。
func geoPlatformLabel(cfg *config.GeoMonitorConfig, key string) string {
	if p, ok := geoPlatformByKey(cfg, key); ok && strings.TrimSpace(p.Label) != "" {
		return p.Label
	}
	return key
}

// geoEscapeLike 转义 LIKE 字面量中的通配符与反斜杠（规格 9.4）。
func geoEscapeLike(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `%`, `\%`)
	s = strings.ReplaceAll(s, `_`, `\_`)
	return s
}

// geoCheckLevelBrand 校验推荐层级与品牌提及的分段一致性（规格 5.3）。
// 待确认组合 brand=2、level=9 必须允许；不能用 level>=1 一刀切。
func geoCheckLevelBrand(level int, brand int) error {
	switch level {
	case 0:
		if brand != 0 {
			return fmt.Errorf("brand_mentioned: 推荐层级 0 必须搭配 brand_mentioned=0")
		}
	case 1, 2, 3, 4:
		if brand != 1 {
			return fmt.Errorf("brand_mentioned: 推荐层级 %d 必须搭配 brand_mentioned=1", level)
		}
	case 9:
		if brand != 2 {
			return fmt.Errorf("brand_mentioned: 推荐层级 9 必须搭配 brand_mentioned=2")
		}
	default:
		return fmt.Errorf("recommendation_level: 非法值 %d", level)
	}
	return nil
}

func geoSentimentOK(v int) bool {
	switch v {
	case 0, 1, 2, 9:
		return true
	}
	return false
}

func geoSampleDate(ts int64, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	return time.Unix(ts, 0).In(loc).Format("2006-01-02")
}

// geoExternalKeyHash 对 trim 后原文（大小写敏感）计算 SHA-256；空串返回 nil。
func geoExternalKeyHash(key string) *string {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(key))
	h := hex.EncodeToString(sum[:])
	return &h
}

// geoValidateScreenshot 校验截图附件：当前站点、非远程、图片、扩展名白名单、≤5MB。
func geoValidateScreenshot(w *Website, id uint) error {
	var att model.Attachment
	if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), id).First(&att).Error; err != nil {
		return fmt.Errorf("screenshot_ids: 附件 %d 不存在", id)
	}
	if att.IsRemote == 1 {
		return fmt.Errorf("screenshot_ids: 附件 %d 为远程附件，不允许", id)
	}
	if att.IsImage != 1 {
		return fmt.Errorf("screenshot_ids: 附件 %d 不是图片", id)
	}
	ext := strings.ToLower(filepath.Ext(att.FileName))
	if ext == "" {
		ext = strings.ToLower(filepath.Ext(att.FileLocation))
	}
	if !geoSampleAllowedImageExt[ext] {
		return fmt.Errorf("screenshot_ids: 附件 %d 类型 %s 不在允许范围（jpg/jpeg/png/webp）", id, ext)
	}
	if att.FileSize > geoSampleMaxScreenshotMB {
		return fmt.Errorf("screenshot_ids: 附件 %d 超过 5MB", id)
	}
	return nil
}

// geoParseUintList 解析 JSON 数组字符串为 uint 列表。
func geoParseUintList(raw string) []uint {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var list []uint
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil
	}
	return list
}

// geoMarshalList 序列化字符串数组；空数组落库为 "[]"。
func geoMarshalList(list []string) string {
	if list == nil {
		list = []string{}
	}
	b, _ := json.Marshal(list)
	return string(b)
}

// ===== 列表 / 详情 =====

// geoSampleOrderCols 样本列表排序白名单（规格 5.3 / 8.3）。
var geoSampleOrderCols = map[string]string{
	"updated_time": "geo_answer_samples.updated_time",
	"sampled_at":   "geo_answer_samples.sampled_at",
	"created_time": "geo_answer_samples.created_time",
}

// applyGeoSampleFilter 把筛选条件落到查询构造器上。
func applyGeoSampleFilter(w *Website, q *gorm.DB, filter GeoAnswerSampleListFilter) (*gorm.DB, error) {
	if filter.QuestionId != nil {
		q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`question_id` = ?"), *filter.QuestionId)
	}
	if strings.TrimSpace(filter.Platform) != "" {
		q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`platform` = ?"), strings.TrimSpace(filter.Platform))
	}
	if strings.TrimSpace(filter.SampleMode) != "" {
		q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`sample_mode` = ?"), strings.TrimSpace(filter.SampleMode))
	}
	if filter.Status != nil {
		q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`status` = ?"), *filter.Status)
	}
	if filter.AnalysisStatus != nil {
		q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`analysis_status` = ?"), *filter.AnalysisStatus)
	}
	if strings.TrimSpace(filter.IntentType) != "" {
		q = q.Where(dialect.Q(w.DB, "geo_questions.`intent_type` = ?"), strings.TrimSpace(filter.IntentType))
	}
	if filter.PlaceId != nil {
		q = q.Where(dialect.Q(w.DB, "geo_questions.`place_id` = ?"), *filter.PlaceId)
	}
	if filter.BusinessId != nil {
		q = q.Where(dialect.Q(w.DB, "geo_questions.`business_id` = ?"), *filter.BusinessId)
	}
	if strings.TrimSpace(filter.Locale) != "" {
		q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`locale` = ?"), strings.TrimSpace(filter.Locale))
	}
	if strings.TrimSpace(filter.DateFrom) != "" {
		if _, err := time.Parse("2006-01-02", strings.TrimSpace(filter.DateFrom)); err != nil {
			return nil, fmt.Errorf("date_from: 必须为 YYYY-MM-DD")
		}
		q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`sampled_date` >= ?"), strings.TrimSpace(filter.DateFrom))
	}
	if strings.TrimSpace(filter.DateTo) != "" {
		if _, err := time.Parse("2006-01-02", strings.TrimSpace(filter.DateTo)); err != nil {
			return nil, fmt.Errorf("date_to: 必须为 YYYY-MM-DD")
		}
		q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`sampled_date` <= ?"), strings.TrimSpace(filter.DateTo))
	}
	if kw := strings.TrimSpace(filter.Keyword); kw != "" {
		q = q.Where(dialect.Like(w.DB, "geo_answer_samples.`question_text` LIKE ?"), "%"+geoEscapeLike(kw)+"%")
	}
	if filter.HasOwnCitation != nil {
		sub := func(tx *gorm.DB) *gorm.DB {
			return tx.Model(&model.GeoCitation{}).Where(dialect.Q(w.DB, "`is_own` = 1")).Select(dialect.Q(w.DB, "DISTINCT `sample_id`"))
		}
		if *filter.HasOwnCitation == 1 {
			q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`id` IN (?)"), sub(w.DB))
		} else {
			q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`id` NOT IN (?)"), sub(w.DB))
		}
	}
	if filter.CitationObservable != nil {
		q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`citation_observable` = ?"), *filter.CitationObservable)
	}
	if filter.BrandMentioned != nil {
		q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`brand_mentioned` = ?"), *filter.BrandMentioned)
	}
	if filter.RecommendationLevel != nil {
		q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`recommendation_level` = ?"), *filter.RecommendationLevel)
	}
	if filter.AccuracyStatus != nil {
		q = q.Where(dialect.Q(w.DB, "geo_answer_samples.`accuracy_status` = ?"), *filter.AccuracyStatus)
	}
	return q, nil
}

func geoSampleOrderClause(orderBy, order string) (string, error) {
	col, ok := geoSampleOrderCols[orderBy]
	if !ok {
		col = geoSampleOrderCols["sampled_at"]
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

// GetGeoAnswerSampleList 查询样本列表（不含完整 answer_text，聚合按当前页 ID 批量查询）。
func (w *Website) GetGeoAnswerSampleList(filter GeoAnswerSampleListFilter) ([]*response.GeoAnswerSampleRow, int64, error) {
	if w.DB == nil {
		return nil, 0, fmt.Errorf("站点未初始化")
	}
	q := w.DB.Model(&model.GeoAnswerSample{}).
		Joins(dialect.Q(w.DB, "LEFT JOIN geo_questions ON geo_questions.`id` = geo_answer_samples.`question_id`"))
	var err error
	if q, err = applyGeoSampleFilter(w, q, filter); err != nil {
		return nil, 0, err
	}
	orderBy := strings.TrimSpace(filter.OrderBy)
	if orderBy == "" {
		orderBy = "sampled_at"
	}
	orderClause, err := geoSampleOrderClause(orderBy, filter.Order)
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
	var samples []*model.GeoAnswerSample
	if err := q.Order(orderClause).Limit(pageSize).Offset((current - 1) * pageSize).Find(&samples).Error; err != nil {
		return nil, 0, err
	}

	ids := make([]uint, 0, len(samples))
	for _, s := range samples {
		ids = append(ids, s.Id)
	}
	ownMap := geoBatchOwnCitation(w, ids)
	cfg := geoMonitorSetting(w)

	rows := make([]*response.GeoAnswerSampleRow, 0, len(samples))
	for _, s := range samples {
		row := &response.GeoAnswerSampleRow{
			Id:                  s.Id,
			QuestionId:          s.QuestionId,
			QuestionText:        s.QuestionText,
			Platform:            s.Platform,
			PlatformLabel:       geoPlatformLabel(cfg, s.Platform),
			SampleMode:          s.SampleMode,
			SampledAt:           s.SampledAt,
			SampledDate:         s.SampledDate,
			RecommendationLevel: int(s.RecommendationLevel),
			BrandMentioned:      int(s.BrandMentioned),
			CitationObservable:  s.CitationObservable == 1,
			HasOwnCitation:      ownMap[s.Id],
			AccuracyStatus:      int(s.AccuracyStatus),
			AnalysisStatus:      int(s.AnalysisStatus),
			Status:              int(s.Status),
			ScreenshotCount:     len(geoParseUintList(s.ScreenshotIds)),
			CreatedTime:         s.CreatedTime,
			UpdatedTime:         s.UpdatedTime,
		}
		rows = append(rows, row)
	}
	return rows, total, nil
}

// geoBatchOwnCitation 按当前页样本 ID 批量查询哪些样本存在自有引用（禁止 N+1）。
func geoBatchOwnCitation(w *Website, ids []uint) map[uint]bool {
	ownMap := map[uint]bool{}
	if len(ids) == 0 {
		return ownMap
	}
	var rows []struct {
		SampleId uint
	}
	if err := w.DB.Model(&model.GeoCitation{}).
		Where(dialect.Q(w.DB, "`sample_id` IN (?) AND `is_own` = 1"), ids).
		Distinct(dialect.Q(w.DB, "`sample_id`")).Scan(&rows).Error; err != nil {
		return ownMap
	}
	for _, r := range rows {
		ownMap[r.SampleId] = true
	}
	return ownMap
}

// GetGeoAnswerSampleDetail 取样本详情：完整答案、引用（含信源匹配）、截图 URL。
func (w *Website) GetGeoAnswerSampleDetail(id uint) (*response.GeoAnswerSampleDetail, error) {
	if w.DB == nil {
		return nil, fmt.Errorf("站点未初始化")
	}
	if id == 0 {
		return nil, fmt.Errorf("id 必须为正整数")
	}
	var sample model.GeoAnswerSample
	if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), id).First(&sample).Error; err != nil {
		return nil, fmt.Errorf("样本不存在")
	}
	return w.buildGeoSampleDetail(&sample), nil
}

// buildGeoSampleDetail 由样本记录组装详情响应（引用、信源、截图、数组字段解析）。
func (w *Website) buildGeoSampleDetail(sample *model.GeoAnswerSample) *response.GeoAnswerSampleDetail {
	cfg := geoMonitorSetting(w)

	var citations []model.GeoCitation
	_ = w.DB.Where(dialect.Q(w.DB, "`sample_id` = ?"), sample.Id).Order(dialect.Q(w.DB, "`id` asc")).Find(&citations).Error

	hashSet := map[string]bool{}
	for _, c := range citations {
		hashSet[c.UrlHash] = true
	}
	sourceByHash := map[string]model.GeoSourceAsset{}
	if len(hashSet) > 0 {
		hashes := make([]string, 0, len(hashSet))
		for h := range hashSet {
			hashes = append(hashes, h)
		}
		var assets []model.GeoSourceAsset
		_ = w.DB.Where(dialect.Q(w.DB, "`url_hash` IN (?)"), hashes).Find(&assets).Error
		for _, a := range assets {
			sourceByHash[a.UrlHash] = a
		}
	}

	citationViews := make([]response.GeoSampleCitationView, 0, len(citations))
	for _, c := range citations {
		view := response.GeoSampleCitationView{
			Id:     c.Id,
			Url:    c.Url,
			Title:  c.Title,
			Domain: c.Domain,
			IsOwn:  c.IsOwn == 1,
		}
		if src, ok := sourceByHash[c.UrlHash]; ok {
			view.SourceId = src.Id
			view.SourceTitle = src.Title
		}
		citationViews = append(citationViews, view)
	}

	// 截图附件：批量加载后解析 URL；PluginStorage 可能为 nil，兜底空串。
	screenshotIds := geoParseUintList(sample.ScreenshotIds)
	screenshots := make([]response.GeoSampleScreenshot, 0, len(screenshotIds))
	if len(screenshotIds) > 0 {
		var atts []model.Attachment
		_ = w.DB.Where(dialect.Q(w.DB, "`id` IN (?)"), screenshotIds).Find(&atts).Error
		attById := map[uint]model.Attachment{}
		for _, a := range atts {
			attById[a.Id] = a
		}
		storageUrl := ""
		if w.PluginStorage != nil {
			storageUrl = w.PluginStorage.StorageUrl
		}
		for _, sid := range screenshotIds {
			att, ok := attById[sid]
			if !ok {
				continue
			}
			att.GetThumb(storageUrl)
			url := att.FilePath
			if strings.TrimSpace(url) == "" {
				url = att.Logo
			}
			screenshots = append(screenshots, response.GeoSampleScreenshot{
				Id:       att.Id,
				FileName: att.FileName,
				Url:      url,
			})
		}
	}

	competitors := geoParseCompetitorsJSON(sample.Competitors)

	detail := &response.GeoAnswerSampleDetail{
		GeoAnswerSampleRow: response.GeoAnswerSampleRow{
			Id:                  sample.Id,
			QuestionId:          sample.QuestionId,
			QuestionText:        sample.QuestionText,
			Platform:            sample.Platform,
			PlatformLabel:       geoPlatformLabel(cfg, sample.Platform),
			SampleMode:          sample.SampleMode,
			SampledAt:           sample.SampledAt,
			SampledDate:         sample.SampledDate,
			RecommendationLevel: int(sample.RecommendationLevel),
			BrandMentioned:      int(sample.BrandMentioned),
			CitationObservable:  sample.CitationObservable == 1,
			HasOwnCitation:      false,
			AccuracyStatus:      int(sample.AccuracyStatus),
			AnalysisStatus:      int(sample.AnalysisStatus),
			Status:              int(sample.Status),
			ScreenshotCount:     len(screenshots),
			CreatedTime:         sample.CreatedTime,
			UpdatedTime:         sample.UpdatedTime,
		},
		ModelName:        sample.ModelName,
		SearchMode:       sample.SearchMode,
		Locale:           sample.Locale,
		Region:           sample.Region,
		QueryVariant:     sample.QueryVariant,
		AnswerText:       sample.AnswerText,
		ScreenshotIds:    screenshotIds,
		Screenshots:      screenshots,
		Citations:        citationViews,
		Sentiment:        int(sample.Sentiment),
		Competitors:      competitors,
		CollectorAdminId: sample.CollectorAdminId,
		Notes:            sample.Notes,
	}
	// 详情里回填自有引用标识。
	for _, c := range citationViews {
		if c.IsOwn {
			detail.HasOwnCitation = true
			break
		}
	}
	return detail
}

// geoParseCompetitorsJSON 解析竞品 JSON 数组；空/非法回退空列表。
func geoParseCompetitorsJSON(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil
	}
	return list
}

// SaveGeoAnswerSample 新建 / 编辑样本（id=0 新建，id>0 部分更新）。
// 校验 → 计算 sampled_date/external_key_hash/confirm 三态 → 事务内写样本与引用。
func (w *Website) SaveGeoAnswerSample(req *request.GeoAnswerSampleSave, fields map[string]json.RawMessage, adminId uint) (*response.GeoAnswerSampleDetail, error) {
	if w.DB == nil {
		return nil, fmt.Errorf("站点未初始化")
	}
	isNew := req.Id == 0
	var existing model.GeoAnswerSample
	if !isNew {
		if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), req.Id).First(&existing).Error; err != nil {
			return nil, fmt.Errorf("样本不存在")
		}
	}
	sample := existing
	cfg := geoMonitorSetting(w)
	ownedSet := w.GeoOwnedHostSet(cfg)

	_, hasQuestionID := fields["question_id"]
	_, hasPlatform := fields["platform"]
	_, hasModelName := fields["model_name"]
	_, hasSearchMode := fields["search_mode"]
	_, hasLocale := fields["locale"]
	_, hasRegion := fields["region"]
	_, hasSampledAt := fields["sampled_at"]
	_, hasQueryVariant := fields["query_variant"]
	_, hasAnswerText := fields["answer_text"]
	_, hasScreenshots := fields["screenshot_ids"]
	_, hasCitations := fields["citations"]
	_, hasObservable := fields["citation_observable"]
	_, hasCompetitors := fields["competitors"]
	_, hasExternalKey := fields["external_key"]
	_, hasNotes := fields["notes"]

	// 问题：必填，写入问题原文快照。
	if hasQuestionID {
		if req.QuestionId == 0 {
			return nil, fmt.Errorf("question_id: 必填")
		}
		var q model.GeoQuestion
		if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), req.QuestionId).First(&q).Error; err != nil {
			return nil, fmt.Errorf("question_id: 问题不存在")
		}
		sample.QuestionId = q.Id
		sample.QuestionText = q.Question
	} else if isNew {
		return nil, fmt.Errorf("question_id: 必填")
	}

	// 平台：新建必须启用；编辑平台未变更可保留停用 key，切平台必须新平台启用。
	if hasPlatform {
		platformKey := strings.TrimSpace(req.Platform)
		platform, ok := geoPlatformByKey(cfg, platformKey)
		if !ok {
			return nil, fmt.Errorf("platform: 平台不存在")
		}
		if isNew || sample.Platform != platformKey {
			if !platform.Enabled {
				return nil, fmt.Errorf("platform: 平台已停用")
			}
		}
		sample.Platform = platformKey
	} else if isNew {
		return nil, fmt.Errorf("platform: 必填")
	}

	if hasModelName {
		v := strings.TrimSpace(req.ModelName)
		if utf8.RuneCountInString(v) > geoSampleMaxModelName {
			return nil, fmt.Errorf("model_name: 最长 %d 字符", geoSampleMaxModelName)
		}
		sample.ModelName = v
	}

	if hasSearchMode {
		v := strings.TrimSpace(req.SearchMode)
		if v == "" {
			v = "unknown"
		}
		if !geoSampleSearchModes[v] {
			return nil, fmt.Errorf("search_mode: 非法值 %s", v)
		}
		sample.SearchMode = v
	} else if isNew {
		sample.SearchMode = "unknown"
	}

	if hasLocale {
		v := strings.TrimSpace(req.Locale)
		if utf8.RuneCountInString(v) > 16 {
			return nil, fmt.Errorf("locale: 最长 16 字符")
		}
		sample.Locale = v
	} else if isNew {
		sample.Locale = cfg.DefaultLocale
	}

	if hasRegion {
		v := strings.TrimSpace(req.Region)
		if utf8.RuneCountInString(v) > 64 {
			return nil, fmt.Errorf("region: 最长 64 字符")
		}
		sample.Region = v
	} else if isNew {
		sample.Region = cfg.DefaultRegion
	}

	now := time.Now().Unix()
	if hasSampledAt {
		if req.SampledAt <= 0 {
			return nil, fmt.Errorf("sampled_at: 必填")
		}
		if req.SampledAt > now+geoSampleTimeSkewSeconds {
			return nil, fmt.Errorf("sampled_at: 不得晚于当前时间 5 分钟")
		}
		sample.SampledAt = req.SampledAt
	} else if isNew {
		sample.SampledAt = now
	}
	if sample.SampledAt > now+geoSampleTimeSkewSeconds {
		return nil, fmt.Errorf("sampled_at: 不得晚于当前时间 5 分钟")
	}
	// sampled_date 服务端按站点时区生成；编辑 sampled_at 变化必须重算。
	sample.SampledDate = geoSampleDate(sample.SampledAt, w.GetLocation())

	if hasQueryVariant {
		v := strings.TrimSpace(req.QueryVariant)
		if utf8.RuneCountInString(v) > geoSampleMaxQueryVariant {
			return nil, fmt.Errorf("query_variant: 最长 %d 字符", geoSampleMaxQueryVariant)
		}
		sample.QueryVariant = v
	}

	if hasAnswerText {
		v := req.AnswerText
		if strings.TrimSpace(v) == "" {
			return nil, fmt.Errorf("answer_text: 必填")
		}
		if utf8.RuneCountInString(v) > geoSampleMaxAnswerRunes {
			return nil, fmt.Errorf("answer_text: 最长 %d 字符", geoSampleMaxAnswerRunes)
		}
		sample.AnswerText = v
	} else if isNew {
		return nil, fmt.Errorf("answer_text: 必填")
	}

	// 截图：省略保持原值，显式 [] 清空并全量替换。
	var screenshotIds []uint
	if hasScreenshots {
		if len(req.ScreenshotIds) > geoSampleMaxScreenshots {
			return nil, fmt.Errorf("screenshot_ids: 最多 %d 张", geoSampleMaxScreenshots)
		}
		seen := map[uint]bool{}
		for _, id := range req.ScreenshotIds {
			if id == 0 || seen[id] {
				continue
			}
			seen[id] = true
			if err := geoValidateScreenshot(w, id); err != nil {
				return nil, err
			}
			screenshotIds = append(screenshotIds, id)
		}
		sample.ScreenshotIds = geoMarshalUintList(screenshotIds)
	} else if !isNew {
		screenshotIds = geoParseUintList(sample.ScreenshotIds)
	} else {
		sample.ScreenshotIds = "[]"
	}

	// 引用：归一化 + url_hash 去重（保留先出现项，合并非空 title）；is_own 服务端计算。
	var citations []model.GeoCitation
	if hasCitations {
		if len(req.Citations) > geoSampleMaxCitations {
			return nil, fmt.Errorf("citations: 最多 %d 条", geoSampleMaxCitations)
		}
		seen := map[string]bool{}
		for _, ci := range req.Citations {
			normalized, hash, host, err := geomonitor.NormalizeURL(strings.TrimSpace(ci.Url))
			if err != nil {
				return nil, fmt.Errorf("citations: %s", err.Error())
			}
			title := strings.TrimSpace(ci.Title)
			if seen[hash] {
				if title != "" {
					for k := range citations {
						if citations[k].UrlHash == hash && citations[k].Title == "" {
							citations[k].Title = title
						}
					}
				}
				continue
			}
			seen[hash] = true
			citations = append(citations, model.GeoCitation{
				Url:     normalized,
				UrlHash: hash,
				Domain:  host,
				Title:   title,
			})
		}
	}

	// 品牌提及 / 推荐层级 / 情感 / 准确率。
	brand := int(sample.BrandMentioned)
	if req.BrandMentioned != nil {
		brand = *req.BrandMentioned
		if brand < 0 || brand > 2 {
			return nil, fmt.Errorf("brand_mentioned: 非法值 %d", brand)
		}
	} else if isNew {
		brand = 2
	}
	level := int(sample.RecommendationLevel)
	if req.RecommendationLevel != nil {
		level = *req.RecommendationLevel
	} else if isNew {
		level = 9
	}
	if err := geoCheckLevelBrand(level, brand); err != nil {
		return nil, err
	}
	sample.BrandMentioned = uint(brand)
	sample.RecommendationLevel = uint(level)

	sent := int(sample.Sentiment)
	if req.Sentiment != nil {
		sent = *req.Sentiment
		if !geoSentimentOK(sent) {
			return nil, fmt.Errorf("sentiment: 非法值 %d", sent)
		}
	} else if isNew {
		sent = 9
	}
	sample.Sentiment = uint(sent)

	acc := int(sample.AccuracyStatus)
	if req.AccuracyStatus != nil {
		acc = *req.AccuracyStatus
		if acc < 0 || acc > 4 {
			return nil, fmt.Errorf("accuracy_status: 非法值 %d", acc)
		}
	} else if isNew {
		acc = 0
	}
	sample.AccuracyStatus = uint(acc)

	if hasCompetitors {
		if len(req.Competitors) > geoSampleMaxCompetitors {
			return nil, fmt.Errorf("competitors: 最多 %d 个", geoSampleMaxCompetitors)
		}
		list := make([]string, 0, len(req.Competitors))
		for _, c := range req.Competitors {
			c = strings.TrimSpace(c)
			if c == "" {
				continue
			}
			if utf8.RuneCountInString(c) > geoSampleCompetitorRunes {
				return nil, fmt.Errorf("competitors: 单项最长 %d 字符", geoSampleCompetitorRunes)
			}
			list = append(list, c)
		}
		sample.Competitors = geoMarshalList(list)
	} else if isNew {
		sample.Competitors = "[]"
	}

	if hasExternalKey {
		key := strings.TrimSpace(req.ExternalKey)
		if utf8.RuneCountInString(key) > geoSampleMaxExternalKey {
			return nil, fmt.Errorf("external_key: 最长 %d 字符", geoSampleMaxExternalKey)
		}
		sample.ExternalKeyHash = geoExternalKeyHash(key)
	}
	// external_key 站点内唯一冲突（编辑排除自身）。
	if sample.ExternalKeyHash != nil {
		var dup model.GeoAnswerSample
		q := w.DB.Where(dialect.Q(w.DB, "`external_key_hash` = ?"), *sample.ExternalKeyHash)
		if !isNew {
			q = q.Where(dialect.Q(w.DB, "`id` <> ?"), sample.Id)
		}
		if err := q.First(&dup).Error; err == nil {
			return nil, &GeoDuplicateError{Object: "样本", DuplicateId: dup.Id}
		}
	}

	if hasNotes {
		v := strings.TrimSpace(req.Notes)
		if utf8.RuneCountInString(v) > geoSampleMaxNotes {
			return nil, fmt.Errorf("notes: 最长 %d 字符", geoSampleMaxNotes)
		}
		sample.Notes = v
	}

	// confirm 三态：省略→新建待确认/编辑保持；true→已确认；false→退回待确认。
	if req.Confirm != nil {
		if *req.Confirm {
			sample.AnalysisStatus = 1
		} else {
			sample.AnalysisStatus = 0
		}
	} else if isNew {
		sample.AnalysisStatus = 0
	}

	if hasObservable {
		if req.CitationObservable {
			sample.CitationObservable = 1
		} else {
			sample.CitationObservable = 0
		}
	}

	if isNew {
		sample.SampleMode = "manual"
		sample.Status = 1
		sample.CollectorAdminId = adminId
	}

	// 事务：样本与引用原子写入；引用全量替换（先删后插）。
	var zeroDefaultCols []string
	if isNew {
		zeroDefaultCols = geoSampleZeroDefaultColumns(&sample)
	}
	err := w.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(&sample).Error; err != nil {
			return err
		}
		if err := geoSampleApplyZeroDefaults(tx, &sample, zeroDefaultCols); err != nil {
			return err
		}
		if hasCitations {
			if err := tx.Where(dialect.Q(w.DB, "`sample_id` = ?"), sample.Id).Delete(&model.GeoCitation{}).Error; err != nil {
				return err
			}
			for i := range citations {
				citations[i].SampleId = sample.Id
				citations[i].IsOwn = boolToUint(geomonitor.IsOwnDomain(citations[i].Domain, ownedSet))
			}
			if len(citations) > 0 {
				if err := tx.CreateInBatches(citations, 100).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return w.buildGeoSampleDetail(&sample), nil
}

// geoSampleZeroDefaultColumns 返回新建样本中「显式 0 且模型列有非零 default」的列名。
// 必须在写入前调用：gorm Create 会把内存结构体的这些字段刷成库默认值。
func geoSampleZeroDefaultColumns(sample *model.GeoAnswerSample) []string {
	cols := make([]string, 0, 3)
	if sample.BrandMentioned == 0 {
		cols = append(cols, "brand_mentioned")
	}
	if sample.RecommendationLevel == 0 {
		cols = append(cols, "recommendation_level")
	}
	if sample.Sentiment == 0 {
		cols = append(cols, "sentiment")
	}
	return cols
}

// geoSampleApplyZeroDefaults 在新建样本后补写被 gorm default 标签吞掉的显式零值。
//
// gorm Create 对「零值 + default 非零」的字段会从 INSERT 中省略并由库默认值回填：
// brand_mentioned default 2、recommendation_level default 9、sentiment default 9。
// 客户端显式传 0 时必须落成 0；同时把内存结构体里被 gorm 刷成默认值的字段改回 0。
// 编辑走 Save 的 update 分支（Select("*")），无需补写。
func geoSampleApplyZeroDefaults(tx *gorm.DB, sample *model.GeoAnswerSample, cols []string) error {
	if len(cols) == 0 {
		return nil
	}
	zero := make(map[string]interface{}, len(cols))
	for _, c := range cols {
		zero[c] = 0
	}
	if err := tx.Model(&model.GeoAnswerSample{}).Where(dialect.Q(tx, "`id` = ?"), sample.Id).UpdateColumns(zero).Error; err != nil {
		return err
	}
	for _, c := range cols {
		switch c {
		case "brand_mentioned":
			sample.BrandMentioned = 0
		case "recommendation_level":
			sample.RecommendationLevel = 0
		case "sentiment":
			sample.Sentiment = 0
		}
	}
	return nil
}

// geoMarshalUintList 序列化 uint 数组。
func geoMarshalUintList(list []uint) string {
	if list == nil {
		list = []uint{}
	}
	b, _ := json.Marshal(list)
	return string(b)
}

// boolToUint 布尔转 tinyint。
func boolToUint(v bool) uint {
	if v {
		return 1
	}
	return 0
}

// AnalyzeGeoAnswerSample 只读分析：品牌提及 / 竞品 / 引用建议，不写库。
func (w *Website) AnalyzeGeoAnswerSample(req *request.GeoAnswerAnalyze) (*response.GeoAnswerAnalyzeResult, error) {
	if w.DB == nil {
		return nil, fmt.Errorf("站点未初始化")
	}
	cfg := geoMonitorSetting(w)
	ownedSet := w.GeoOwnedHostSet(cfg)

	if req.QuestionId > 0 {
		var q model.GeoQuestion
		if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), req.QuestionId).First(&q).Error; err != nil {
			return nil, fmt.Errorf("question_id: 问题不存在")
		}
	}

	analyzed := geomonitor.Analyze(geomonitor.AnalyzeInput{
		BrandNames:      w.EffectiveGeoBrandNames(cfg),
		CompetitorNames: cfg.CompetitorNames,
		AnswerText:      req.AnswerText,
		OwnedHosts:      ownedSet,
	})

	suggested := make([]response.GeoAnalyzeCitation, 0, len(analyzed.Citations))
	for _, c := range analyzed.Citations {
		suggested = append(suggested, response.GeoAnalyzeCitation{
			Url:           c.URL,
			NormalizedUrl: c.NormalizedURL,
			Domain:        c.Host,
			IsOwn:         c.IsOwn,
		})
	}

	existing := make([]response.GeoAnalyzeCitation, 0, len(req.Citations))
	for _, ci := range req.Citations {
		raw := strings.TrimSpace(ci.Url)
		normalized, _, host, err := geomonitor.NormalizeURL(raw)
		if err != nil {
			continue
		}
		existing = append(existing, response.GeoAnalyzeCitation{
			Url:           raw,
			NormalizedUrl: normalized,
			Domain:        host,
			IsOwn:         geomonitor.IsOwnDomain(host, ownedSet),
		})
	}

	return &response.GeoAnswerAnalyzeResult{
		SuggestedBrandMentioned: analyzed.BrandMentioned,
		SuggestedCompetitors:    analyzed.Competitors,
		SuggestedCitations:      suggested,
		ExistingCitations:       existing,
	}, nil
}

// ConfirmGeoAnswerSamples 批量确认：仅把 analysis_status 置 1，不改分析字段。
func (w *Website) ConfirmGeoAnswerSamples(ids []uint) (int64, error) {
	if w.DB == nil {
		return 0, fmt.Errorf("站点未初始化")
	}
	if len(ids) == 0 {
		return 0, fmt.Errorf("ids: 不能为空")
	}
	if len(ids) > geoSampleConfirmMax {
		return 0, fmt.Errorf("ids: 每次最多 %d 个", geoSampleConfirmMax)
	}
	res := w.DB.Model(&model.GeoAnswerSample{}).
		Where(dialect.Q(w.DB, "`id` IN (?)"), ids).
		Update("analysis_status", 1)
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// SetGeoAnswerSampleStatus 作废 / 恢复样本（status 0 作废 / 1 恢复）。
func (w *Website) SetGeoAnswerSampleStatus(id uint, status int) error {
	if w.DB == nil {
		return fmt.Errorf("站点未初始化")
	}
	if id == 0 {
		return fmt.Errorf("id 必须为正整数")
	}
	if status != 0 && status != 1 {
		return fmt.Errorf("status: 非法值 %d", status)
	}
	var sample model.GeoAnswerSample
	if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), id).First(&sample).Error; err != nil {
		return fmt.Errorf("样本不存在")
	}
	return w.DB.Model(&model.GeoAnswerSample{}).Where(dialect.Q(w.DB, "`id` = ?"), id).
		Update("status", status).Error
}

// ===== CSV 导入 / 导出 =====

// geoSampleImportColumns 导入表头顺序（规格 5.3）。
var geoSampleImportColumns = []string{
	"question_id", "question_text", "platform", "model_name", "search_mode",
	"locale", "region", "sampled_at", "answer_text", "citations_json",
	"citation_observable", "brand_mentioned", "recommendation_level", "sentiment",
	"accuracy_status", "competitors", "external_key", "notes",
}

// geoParseCitationsJSON 解析 citations_json：JSON 数组，元素为字符串 URL 或 {url,title}。
func geoParseCitationsJSON(raw string) ([]request.GeoCitationInput, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	var arr []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &arr); err != nil {
		return nil, err
	}
	out := make([]request.GeoCitationInput, 0, len(arr))
	for _, item := range arr {
		trimmed := strings.TrimSpace(string(item))
		if trimmed == "" {
			continue
		}
		if trimmed[0] == '{' {
			var ci request.GeoCitationInput
			if err := json.Unmarshal(item, &ci); err != nil {
				return nil, err
			}
			out = append(out, ci)
		} else {
			var u string
			if err := json.Unmarshal(item, &u); err != nil {
				return nil, err
			}
			out = append(out, request.GeoCitationInput{Url: u})
		}
	}
	return out, nil
}

// geoParseCompetitorsCSV 解析 competitors：| 分隔或 JSON 数组。
func geoParseCompetitorsCSV(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if strings.HasPrefix(raw, "[") {
		var arr []string
		if err := json.Unmarshal([]byte(raw), &arr); err != nil {
			return nil, err
		}
		return arr, nil
	}
	parts := strings.Split(raw, "|")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	return out, nil
}

// geoParseImportTime 解析导入时间：数字 Unix 秒，或站点时区 "YYYY-MM-DD HH:mm:ss" / "YYYY-MM-DD"。
func geoParseImportTime(s string, loc *time.Location) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("sampled_at: 必填")
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, nil
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, loc); err == nil {
			return t.Unix(), nil
		}
	}
	return 0, fmt.Errorf("sampled_at: 无法解析 %q", s)
}

// geoSampleImportRow 一批待入库的样本与其引用。
type geoSampleImportRow struct {
	Sample    model.GeoAnswerSample
	Citations []model.GeoCitation
}

// ImportGeoAnswerSamples 从 CSV 导入样本：行级错误跳过，每 200 行一个事务；
// 数据库级错误回滚当前批并立即停止，返回已提交统计。
func (w *Website) ImportGeoAnswerSamples(in io.Reader) (*response.GeoImportResult, error) {
	result := &response.GeoImportResult{Errors: []response.GeoImportError{}}
	if w.DB == nil {
		return result, fmt.Errorf("站点未初始化")
	}

	body, err := io.ReadAll(io.LimitReader(in, geoSampleMaxImportBytes+1))
	if err != nil {
		slog.Error("GEO 样本导入读取失败", "site_id", w.Id, "err", err)
		return result, err
	}
	if len(body) > geoSampleMaxImportBytes {
		return result, fmt.Errorf("文件超过 20MB 上限")
	}
	body = bytes.TrimPrefix(body, []byte("\ufeff"))

	r := csv.NewReader(bytes.NewReader(body))
	r.FieldsPerRecord = -1
	header, err := r.Read()
	if err != nil {
		slog.Error("GEO 样本 CSV 表头解析失败", "site_id", w.Id, "err", err)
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

	cfg := geoMonitorSetting(w)
	ownedSet := w.GeoOwnedHostSet(cfg)
	loc := w.GetLocation()
	now := time.Now().Unix()

	var validRows []geoSampleImportRow
	committed := 0
	inBatchKeys := map[string]bool{}
	addError := func(row int, field, message string) {
		if len(result.Errors) < geoSampleImportMaxErrors {
			result.Errors = append(result.Errors, response.GeoImportError{Row: row, Field: field, Message: message})
		}
	}

	// 表头第 1 行；数据行从第 2 行起，逐行读取。单行 CSV 语法错误记录物理行号后继续，
	// 不因一行解析失败整文件中止。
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
		if physicalRow-1 > geoSampleMaxImportRows {
			addError(physicalRow, "file", fmt.Sprintf("超过 %d 行上限", geoSampleMaxImportRows))
			result.Total++
			result.Invalid++
			continue
		}
		result.Total++

		// 问题：question_id 优先，否则 question_text 与问题库完全一致匹配（不模糊、不自动创建）。
		var question model.GeoQuestion
		if qid := get(row, "question_id"); qid != "" {
			id, err := strconv.ParseUint(qid, 10, 64)
			if err != nil {
				addError(physicalRow, "question_id", "必须为整数")
				result.Invalid++
				continue
			}
			if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), uint(id)).First(&question).Error; err != nil {
				addError(physicalRow, "question_id", "问题不存在")
				result.Invalid++
				continue
			}
		} else if qtext := strings.TrimSpace(get(row, "question_text")); qtext != "" {
			if err := w.DB.Where(dialect.Q(w.DB, "TRIM(`question`) = ?"), qtext).First(&question).Error; err != nil {
				addError(physicalRow, "question_text", "问题不存在")
				result.Invalid++
				continue
			}
		} else {
			addError(physicalRow, "question_id", "question_id / question_text 至少提供一个")
			result.Invalid++
			continue
		}

		// 平台：必须存在且启用。
		platformKey := strings.TrimSpace(get(row, "platform"))
		platform, ok := geoPlatformByKey(cfg, platformKey)
		if !ok {
			addError(physicalRow, "platform", "平台不存在")
			result.Invalid++
			continue
		}
		if !platform.Enabled {
			addError(physicalRow, "platform", "平台已停用")
			result.Invalid++
			continue
		}

		// external_key：trim 后大小写敏感；查重含库内与本批。
		// 注意：inBatchKeys 只在整行校验通过、确认写入批次后登记；非法行不得占用幂等键。
		externalKey := strings.TrimSpace(get(row, "external_key"))
		if utf8.RuneCountInString(externalKey) > geoSampleMaxExternalKey {
			addError(physicalRow, "external_key", "最长 128 字符")
			result.Invalid++
			continue
		}
		var externalHash *string
		if externalKey != "" {
			externalHash = geoExternalKeyHash(externalKey)
			var dup model.GeoAnswerSample
			if err := w.DB.Where(dialect.Q(w.DB, "`external_key_hash` = ?"), *externalHash).First(&dup).Error; err == nil {
				result.Duplicate++
				continue
			}
			if inBatchKeys[*externalHash] {
				result.Duplicate++
				continue
			}
		}

		modelName := strings.TrimSpace(get(row, "model_name"))
		if utf8.RuneCountInString(modelName) > geoSampleMaxModelName {
			addError(physicalRow, "model_name", "最长 64 字符")
			result.Invalid++
			continue
		}
		searchMode := strings.TrimSpace(get(row, "search_mode"))
		if searchMode == "" {
			searchMode = "unknown"
		}
		if !geoSampleSearchModes[searchMode] {
			addError(physicalRow, "search_mode", "非法值 "+searchMode)
			result.Invalid++
			continue
		}
		locale := strings.TrimSpace(get(row, "locale"))
		if locale == "" {
			locale = cfg.DefaultLocale
		}
		if utf8.RuneCountInString(locale) > 16 {
			addError(physicalRow, "locale", "最长 16 字符")
			result.Invalid++
			continue
		}
		region := strings.TrimSpace(get(row, "region"))
		if region == "" {
			region = cfg.DefaultRegion
		}
		if utf8.RuneCountInString(region) > 64 {
			addError(physicalRow, "region", "最长 64 字符")
			result.Invalid++
			continue
		}

		sampledAt, err := geoParseImportTime(get(row, "sampled_at"), loc)
		if err != nil {
			addError(physicalRow, "sampled_at", err.Error())
			result.Invalid++
			continue
		}
		if sampledAt > now+geoSampleTimeSkewSeconds {
			addError(physicalRow, "sampled_at", "不得晚于当前时间 5 分钟")
			result.Invalid++
			continue
		}

		answerText := strings.TrimSpace(get(row, "answer_text"))
		if answerText == "" {
			addError(physicalRow, "answer_text", "必填")
			result.Invalid++
			continue
		}
		if utf8.RuneCountInString(answerText) > geoSampleMaxAnswerRunes {
			addError(physicalRow, "answer_text", "最长 100000 字符")
			result.Invalid++
			continue
		}

		// 引用 JSON。
		ciList, err := geoParseCitationsJSON(get(row, "citations_json"))
		if err != nil {
			addError(physicalRow, "citations_json", "JSON 解析失败："+err.Error())
			result.Invalid++
			continue
		}
		if len(ciList) > geoSampleMaxCitations {
			addError(physicalRow, "citations_json", "最多 30 条")
			result.Invalid++
			continue
		}
		citations := make([]model.GeoCitation, 0, len(ciList))
		seenHash := map[string]bool{}
		citeOK := true
		for _, ci := range ciList {
			normalized, hash, host, err := geomonitor.NormalizeURL(strings.TrimSpace(ci.Url))
			if err != nil {
				addError(physicalRow, "citations_json", "引用 URL 非法："+err.Error())
				citeOK = false
				break
			}
			if seenHash[hash] {
				continue
			}
			seenHash[hash] = true
			citations = append(citations, model.GeoCitation{
				Url:     normalized,
				UrlHash: hash,
				Domain:  host,
				Title:   strings.TrimSpace(ci.Title),
			})
		}
		if !citeOK {
			result.Invalid++
			continue
		}

		observable := geoCSVBool(get(row, "citation_observable"))

		brand := 2
		if v := strings.TrimSpace(get(row, "brand_mentioned")); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 2 {
				addError(physicalRow, "brand_mentioned", "非法值 "+v)
				result.Invalid++
				continue
			}
			brand = n
		}
		level := 9
		if v := strings.TrimSpace(get(row, "recommendation_level")); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				addError(physicalRow, "recommendation_level", "非法值 "+v)
				result.Invalid++
				continue
			}
			level = n
		}
		if err := geoCheckLevelBrand(level, brand); err != nil {
			addError(physicalRow, "recommendation_level", err.Error())
			result.Invalid++
			continue
		}

		sentiment := 9
		if v := strings.TrimSpace(get(row, "sentiment")); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || !geoSentimentOK(n) {
				addError(physicalRow, "sentiment", "非法值 "+v)
				result.Invalid++
				continue
			}
			sentiment = n
		}
		accuracy := 0
		if v := strings.TrimSpace(get(row, "accuracy_status")); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 0 || n > 4 {
				addError(physicalRow, "accuracy_status", "非法值 "+v)
				result.Invalid++
				continue
			}
			accuracy = n
		}

		competitors, err := geoParseCompetitorsCSV(get(row, "competitors"))
		if err != nil {
			addError(physicalRow, "competitors", "解析失败："+err.Error())
			result.Invalid++
			continue
		}
		if len(competitors) > geoSampleMaxCompetitors {
			addError(physicalRow, "competitors", "最多 20 个")
			result.Invalid++
			continue
		}
		for _, c := range competitors {
			if utf8.RuneCountInString(c) > geoSampleCompetitorRunes {
				addError(physicalRow, "competitors", "单项最长 100 字符")
				citeOK = false
				break
			}
		}
		if !citeOK {
			result.Invalid++
			continue
		}

		notes := strings.TrimSpace(get(row, "notes"))
		if utf8.RuneCountInString(notes) > geoSampleMaxNotes {
			addError(physicalRow, "notes", "最长 1000 字符")
			result.Invalid++
			continue
		}

		sample := model.GeoAnswerSample{
			QuestionId:          question.Id,
			QuestionText:        question.Question,
			Platform:            platformKey,
			ModelName:           modelName,
			SearchMode:          searchMode,
			SampleMode:          "csv",
			Locale:              locale,
			Region:              region,
			SampledAt:           sampledAt,
			SampledDate:         geoSampleDate(sampledAt, loc),
			AnswerText:          answerText,
			ScreenshotIds:       "[]",
			CitationObservable:  boolToUint(observable),
			BrandMentioned:      uint(brand),
			RecommendationLevel: uint(level),
			Sentiment:           uint(sentiment),
			AccuracyStatus:      uint(accuracy),
			Competitors:         geoMarshalList(competitors),
			ExternalKeyHash:     externalHash,
			Status:              1,
			AnalysisStatus:      0,
			CollectorAdminId:    0,
			Notes:               notes,
		}
		// 整行校验通过，登记本批幂等键；后续同键行计入 duplicate。
		if externalHash != nil {
			inBatchKeys[*externalHash] = true
		}
		validRows = append(validRows, geoSampleImportRow{Sample: sample, Citations: citations})
	}

	// 每 200 行一个事务；数据库级错误回滚当前批并立即停止。
	flushBatch := func(rows []geoSampleImportRow) (int, error) {
		inserted := 0
		err := w.DB.Transaction(func(tx *gorm.DB) error {
			for _, row := range rows {
				zeroDefaultCols := geoSampleZeroDefaultColumns(&row.Sample)
				if err := tx.Save(&row.Sample).Error; err != nil {
					return err
				}
				if err := geoSampleApplyZeroDefaults(tx, &row.Sample, zeroDefaultCols); err != nil {
					return err
				}
				for i := range row.Citations {
					row.Citations[i].SampleId = row.Sample.Id
					row.Citations[i].IsOwn = boolToUint(geomonitor.IsOwnDomain(row.Citations[i].Domain, ownedSet))
				}
				if len(row.Citations) > 0 {
					if err := tx.CreateInBatches(row.Citations, 100).Error; err != nil {
						return err
					}
				}
				inserted++
			}
			return nil
		})
		return inserted, err
	}

	for start := 0; start < len(validRows); start += geoSampleImportBatchSize {
		end := start + geoSampleImportBatchSize
		if end > len(validRows) {
			end = len(validRows)
		}
		inserted, txErr := flushBatch(validRows[start:end])
		if txErr != nil {
			result.Committed = committed
			slog.Error("GEO 样本导入数据库错误，停止后续批次",
				"site_id", w.Id, "committed", committed,
				"created", result.Created, "duplicate", result.Duplicate, "invalid", result.Invalid,
				"err", txErr)
			return result, fmt.Errorf("数据库错误：%s", txErr.Error())
		}
		committed += inserted
		result.Created += inserted
	}

	slog.Info("GEO 样本导入完成",
		"site_id", w.Id, "total", result.Total, "created", result.Created,
		"duplicate", result.Duplicate, "invalid", result.Invalid, "committed", committed)
	return result, nil
}

// geoCSVBool 解析 CSV 布尔单元格：1/true/yes/是 视为 true。
func geoCSVBool(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "yes", "是":
		return true
	}
	return false
}

// ExportGeoAnswerSamplesCSV 按筛选流式导出样本 CSV；超 50000 行按稳定排序截断。
//
// FindInBatches 分批边查边写，不把全量样本或引用载入内存；每批按 sample_id 批量查引用，
// 避免 N+1；UTF-8 BOM；所有字符串单元格经 SanitizeCSVCell 防公式注入。
func (w *Website) ExportGeoAnswerSamplesCSV(out io.Writer, filter GeoAnswerSampleListFilter, onMeta func(total int64, truncated bool)) error {
	if w.DB == nil {
		return fmt.Errorf("站点未初始化")
	}
	q := w.DB.Model(&model.GeoAnswerSample{}).
		Joins(dialect.Q(w.DB, "LEFT JOIN geo_questions ON geo_questions.`id` = geo_answer_samples.`question_id`"))
	var err error
	if q, err = applyGeoSampleFilter(w, q, filter); err != nil {
		return err
	}
	orderBy := strings.TrimSpace(filter.OrderBy)
	if orderBy == "" {
		orderBy = "sampled_at"
	}
	orderClause, err := geoSampleOrderClause(orderBy, filter.Order)
	if err != nil {
		return err
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return err
	}
	truncated := total > geoSampleMaxExportRows
	if onMeta != nil {
		onMeta(total, truncated)
	}

	// UTF-8 BOM（规格 5.6）。
	if _, err := out.Write([]byte("\ufeff")); err != nil {
		return err
	}
	writer := csv.NewWriter(out)
	header := append([]string{"id"}, geoSampleImportColumns...)
	if err := writer.Write(header); err != nil {
		return err
	}

	listQ := q.Order(orderClause).Order(dialect.Q(w.DB, "`id` asc"))
	if truncated {
		listQ = listQ.Limit(int(geoSampleMaxExportRows))
	}

	var samples []*model.GeoAnswerSample
	res := listQ.FindInBatches(&samples, geoCsvExportBatchSize, func(tx *gorm.DB, batch int) error {
		ids := make([]uint, 0, len(samples))
		for _, s := range samples {
			ids = append(ids, s.Id)
		}
		citationsBySample := map[uint][]model.GeoCitation{}
		if len(ids) > 0 {
			var citations []model.GeoCitation
			if err := tx.Where(dialect.Q(w.DB, "`sample_id` IN (?)"), ids).Order(dialect.Q(w.DB, "`sample_id` asc, `id` asc")).Find(&citations).Error; err != nil {
				return err
			}
			for _, c := range citations {
				citationsBySample[c.SampleId] = append(citationsBySample[c.SampleId], c)
			}
		}
		for _, s := range samples {
			citeList := citationsBySample[s.Id]
			citeOut := make([]map[string]string, 0, len(citeList))
			for _, c := range citeList {
				item := map[string]string{"url": c.Url}
				if c.Title != "" {
					item["title"] = c.Title
				}
				citeOut = append(citeOut, item)
			}
			citeJSON, _ := json.Marshal(citeOut)
			competitors := geoParseCompetitorsJSON(s.Competitors)

			row := []string{
				strconv.FormatUint(uint64(s.Id), 10),
				strconv.FormatUint(uint64(s.QuestionId), 10),
				geomonitor.SanitizeCSVCell(s.QuestionText),
				geomonitor.SanitizeCSVCell(s.Platform),
				geomonitor.SanitizeCSVCell(s.ModelName),
				geomonitor.SanitizeCSVCell(s.SearchMode),
				geomonitor.SanitizeCSVCell(s.Locale),
				geomonitor.SanitizeCSVCell(s.Region),
				strconv.FormatInt(s.SampledAt, 10),
				geomonitor.SanitizeCSVCell(s.AnswerText),
				geomonitor.SanitizeCSVCell(string(citeJSON)),
				strconv.FormatUint(uint64(s.CitationObservable), 10),
				strconv.FormatUint(uint64(s.BrandMentioned), 10),
				strconv.FormatUint(uint64(s.RecommendationLevel), 10),
				strconv.FormatUint(uint64(s.Sentiment), 10),
				strconv.FormatUint(uint64(s.AccuracyStatus), 10),
				geomonitor.SanitizeCSVCell(geoMarshalList(competitors)),
				"", // external_key 原文不落库，导出留空（规格未要求回写幂等键明文）
				geomonitor.SanitizeCSVCell(s.Notes),
			}
			if err := writer.Write(row); err != nil {
				return err
			}
		}
		samples = samples[:0]
		return nil
	})
	if res.Error != nil {
		return res.Error
	}
	writer.Flush()
	return writer.Error()
}
