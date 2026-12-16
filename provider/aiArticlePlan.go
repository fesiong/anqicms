package provider

import (
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"log"
)

func (w *Website) GetAiArticlePlanByReqId(reqId int64) (*model.AiArticlePlan, error) {
	var plan model.AiArticlePlan
	err := w.DB.Where("`req_id` = ?", reqId).Take(&plan).Error

	if err != nil {
		return nil, err
	}

	return &plan, nil
}

func (w *Website) GetAiArticlePlanById(id uint) (*model.AiArticlePlan, error) {
	var plan model.AiArticlePlan
	err := w.DB.Where("`id` = ?", id).Take(&plan).Error

	if err != nil {
		return nil, err
	}

	return &plan, nil
}

// GetAiArticlePlanByKeyword 按 (type, keyword, place_id) 查写作计划（R-801）。
// placeId 省略时按 place_id=0 查（兼容非分站写作计划）。
func (w *Website) GetAiArticlePlanByKeyword(planType int, keyword string, placeId ...uint) (*model.AiArticlePlan, error) {
	var plan model.AiArticlePlan
	pid := uint(0)
	if len(placeId) > 0 {
		pid = placeId[0]
	}
	err := w.DB.Where("`type` = ? and `keyword` = ? and `place_id` = ?", planType, keyword, pid).Take(&plan).Error

	if err != nil {
		return nil, err
	}

	return &plan, nil
}

func (w *Website) SaveAiArticlePlan(resp *AnqiAiResult, useSelf bool, placeId ...uint) (*model.AiArticlePlan, error) {
	if resp.ReqId > 0 {
		plan, err := w.GetAiArticlePlanByReqId(resp.ReqId)
		if err == nil {
			// 已存在
			return plan, nil
		}
	}

	pid := uint(0)
	if len(placeId) > 0 {
		pid = placeId[0]
	}
	plan := &model.AiArticlePlan{
		Type:       resp.Type,
		ReqId:      resp.ReqId,
		Language:   resp.Language,
		ToLanguage: resp.ToLanguage,
		Keyword:    resp.Keyword,
		Demand:     resp.Demand,
		ArticleId:  resp.ArticleId,
		PayCount:   resp.PayCount,
		UseSelf:    useSelf,
		Status:     resp.Status,
		PlaceId:    pid,
	}

	err := w.DB.Save(plan).Error
	if err != nil {
		return nil, err
	}

	return plan, nil
}

// ensureAiArticlePlanPlaceColumn 幂等补建 ai_article_plans.place_id 与唯一键（R-801）。
//
// AutoMigrateDB 只在版本变化时跑，老库必须在这里补列/补索引；索引创建失败
// （例如历史脏数据有重复 type+keyword）只记日志，不阻断启动。
func (w *Website) ensureAiArticlePlanPlaceColumn() error {
	if w.DB == nil || !w.DB.Migrator().HasTable(&model.AiArticlePlan{}) {
		return nil
	}
	if !w.DB.Migrator().HasColumn(&model.AiArticlePlan{}, "place_id") {
		if err := w.DB.Exec("ALTER TABLE `ai_article_plans` ADD COLUMN `place_id` int(10) unsigned NOT NULL DEFAULT 0").
			Error; err != nil {
			log.Printf("添加 ai_article_plans.place_id 列失败：%v", err)
			return err
		}
		log.Println("ai_article_plans.place_id 列已补齐")
	}
	var count int64
	if err := w.DB.Raw(
		"SELECT COUNT(*) FROM information_schema.STATISTICS " +
			"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'ai_article_plans' AND INDEX_NAME = 'uk_ai_plan_type_keyword_place'").
		Row().Scan(&count); err != nil {
		return nil
	}
	if count > 0 {
		return nil
	}
	if err := w.DB.Exec("ALTER TABLE `ai_article_plans` ADD UNIQUE INDEX `uk_ai_plan_type_keyword_place` (`type`, `keyword`, `place_id`)").
		Error; err != nil {
		log.Printf("创建 ai_article_plans 唯一索引失败（可能存在历史重复数据）：%v", err)
		return err
	}
	return nil
}

// SyncAiArticlePlan 从服务器中拉取进行中的任务
func (w *Website) SyncAiArticlePlan() {
	//if !w.AiGenerateConfig.Open {
	//	return
	//}
	var plans []*model.AiArticlePlan
	w.DB.Model(&model.AiArticlePlan{}).Where("`status` = ? and `use_self` = 0", config.AiArticleStatusDoing).Find(&plans)

	if len(plans) == 0 {
		return
	}

	for _, plan := range plans {
		err := w.AnqiSyncAiPlanResult(plan)
		if err != nil {
			log.Println("plan text", plan.Id, err)
		}
	}
}
