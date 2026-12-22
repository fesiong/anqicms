package provider

import (
	"fmt"
	"strings"

	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

// geoActionBriefWarning 是 brief 接口固定返回的数据发送提示：
// 标题与正文会发送到站点配置的 AI 引擎，结果不落库，必须人工核对后使用。
const geoActionBriefWarning = "该请求会将问题标题与内容发送到站点配置的 AI 引擎，请勿包含敏感信息；结果未保存，请人工核对后使用。"

// geoActionBriefMaxAnswerRunes 拼装正文时单条回答摘录的截断长度；
// 总量由 GenerateGeoStructure 再按 geoAiMaxInputRunes(8000) 截断。
const geoActionBriefMaxAnswerRunes = 800

// GenerateGeoQuestionBrief 基于问题生成内容片段（只生成不保存）。
//
// 流程：校验问题存在 → kind 白名单 → 标题 / 正文缺省拼装（关联有效已确认样本，
// status=1 AND analysis_status=1，按 sampled_at desc 最多 3 条）→ 调现有
// GenerateGeoStructure，不写任何表。AI 输出的事实校验、来源链接剥离等逻辑
// 全部复用 GenerateGeoStructure，不新增独立 LLM 调用通道。
func (w *Website) GenerateGeoQuestionBrief(req *request.GeoQuestionBrief) (*response.GeoQuestionBriefResult, error) {
	if w.DB == nil {
		return nil, fmt.Errorf("站点未初始化")
	}
	if req == nil {
		return nil, fmt.Errorf("请求体不能为空")
	}
	if req.QuestionId == 0 {
		return nil, fmt.Errorf("question_id: 必填")
	}

	var question model.GeoQuestion
	if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), req.QuestionId).First(&question).Error; err != nil {
		return nil, fmt.Errorf("问题不存在")
	}
	if _, ok := geoAiKinds[req.Kind]; !ok {
		return nil, fmt.Errorf("kind: 不支持的生成类型 %q", req.Kind)
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = truncateRunes(question.Question, 250)
	}
	content := strings.TrimSpace(req.Content)
	if content == "" {
		content = w.assembleGeoQuestionBriefContent(&question)
	}

	result, err := w.GenerateGeoStructure(req.Kind, title, content)
	if err != nil {
		return nil, err
	}
	return mapGeoBriefResult(result), nil
}

// assembleGeoQuestionBriefContent 从关联有效已确认样本拼装送进 AI 的正文；
// 没有样本时回落到问题原文 + 意图 / 阶段描述。
func (w *Website) assembleGeoQuestionBriefContent(question *model.GeoQuestion) string {
	var samples []model.GeoAnswerSample
	w.DB.Model(&model.GeoAnswerSample{}).
		Where("status = 1 AND analysis_status = 1 AND question_id = ?", question.Id).
		Order("sampled_at desc").
		Limit(3).
		Find(&samples)

	var sb strings.Builder
	sb.WriteString("问题：" + question.Question + "\n")
	if urls := parseGeoStringArray(question.TargetUrls); len(urls) > 0 {
		sb.WriteString("目标 URL：" + strings.Join(urls, ", ") + "\n")
	}
	if len(samples) == 0 {
		// 没有有效已确认样本：至少带上意图与阶段描述，避免模型凭空补充事实。
		sb.WriteString("意图：" + question.IntentType + "；阶段：" + question.FunnelStage + "\n")
		return sb.String()
	}
	sb.WriteString("回答摘录：\n")
	for _, s := range samples {
		sb.WriteString("- " + truncateRunes(s.AnswerText, geoActionBriefMaxAnswerRunes) + "\n")
	}
	return sb.String()
}

// mapGeoBriefResult 把 provider 内部 GeoAiResult 映射为响应 DTO；Warning 固定填充。
func mapGeoBriefResult(result *GeoAiResult) *response.GeoQuestionBriefResult {
	items := make([]response.GeoBriefItem, 0, len(result.Items))
	for _, it := range result.Items {
		items = append(items, response.GeoBriefItem{
			Question: it.Question,
			Answer:   it.Answer,
			Text:     it.Text,
			Status:   it.Status,
		})
	}
	return &response.GeoQuestionBriefResult{
		Kind:     result.Kind,
		Text:     result.Text,
		HTML:     result.HTML,
		Items:    items,
		Verified: result.Verified,
		Warnings: result.Warnings,
		Warning:  geoActionBriefWarning,
	}
}
