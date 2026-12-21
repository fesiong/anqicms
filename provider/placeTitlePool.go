package provider

import (
	"errors"
	"kandaoni.com/anqicms/library/dialect"
	"strings"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// splitPlaceTitleCandidates 把业务线 Keyword 拆成候选标题。
// 业务线的 Keyword 允许逗号/换行分隔多个词；单个词原样返回。
func splitPlaceTitleCandidates(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case ',', '，', ';', '；', '\n', '\r', '、':
			return true
		}
		return false
	})
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// GetPlaceTitlePool 生成标题池候选（R-802）：
// 业务线 Keyword + 站点关键词库（keywords 表），按固定顺序去重。
// 业务线列表与关键词列表都按 id 升序，保证结果稳定（禁止 map 迭代序）。
func (w *Website) GetPlaceTitlePool(bizId uint) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0)
	add := func(raw string) {
		title := strings.TrimSpace(raw)
		if title == "" {
			return
		}
		if _, ok := seen[title]; ok {
			return
		}
		seen[title] = struct{}{}
		out = append(out, title)
	}

	if w == nil {
		return out
	}
	if w.DB != nil {
		var businesses []*model.GeoBusiness
		if bizId > 0 {
			if biz := w.GetGeoBusinessById(bizId); biz != nil {
				businesses = append(businesses, biz)
			}
		} else {
			w.DB.Model(&model.GeoBusiness{}).Where(dialect.Q(w.DB, "`status` = ?"), 1).Order(dialect.Q(w.DB, "`id` asc")).Find(&businesses)
		}
		for _, biz := range businesses {
			for _, title := range splitPlaceTitleCandidates(biz.Keyword) {
				add(title)
			}
		}

		var keywords []model.Keyword
		w.DB.Model(&model.Keyword{}).Order(dialect.Q(w.DB, "`id` asc")).Find(&keywords)
		for _, kw := range keywords {
			add(kw.Title)
		}
	}
	return out
}

// GetAvailablePlaceTitles 返回标题池里尚未分配过的标题（R-802：一词一页）。
// 已分配判定：存在同 keyword 的写作计划，或关键词表 last_time 非 0（已被占用）。
func (w *Website) GetAvailablePlaceTitles(bizId uint) []string {
	pool := w.GetPlaceTitlePool(bizId)
	if len(pool) == 0 {
		return pool
	}
	used := make(map[string]struct{})
	if w != nil && w.DB != nil {
		var planKeywords []string
		w.DB.Model(&model.AiArticlePlan{}).
			Where(dialect.Q(w.DB, "`type` = ?"), config.AiArticleTypeGenerate).
			Pluck(dialect.Q(w.DB, "`keyword`"), &planKeywords)
		for _, title := range planKeywords {
			used[title] = struct{}{}
		}
		var occupied []string
		w.DB.Model(&model.Keyword{}).Where(dialect.Q(w.DB, "`last_time` > 0")).Pluck(dialect.Q(w.DB, "`title`"), &occupied)
		for _, title := range occupied {
			used[strings.TrimSpace(title)] = struct{}{}
		}
	}
	out := make([]string, 0, len(pool))
	for _, title := range pool {
		if _, ok := used[title]; ok {
			continue
		}
		out = append(out, title)
	}
	return out
}

// AllocatePlaceTitle 从标题池分配一个标题给指定分站（R-802）。
// 每个标题全站唯一分配（一词一页），重复分配一律拒绝。
func (w *Website) AllocatePlaceTitle(req *request.PlaceTitleAllocateRequest) (*model.AiArticlePlan, error) {
	if w == nil || w.DB == nil {
		return nil, errors.New("站点未初始化")
	}
	if req == nil {
		return nil, errors.New("empty request")
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return nil, errors.New("标题不能为空")
	}
	if req.PlaceId == 0 {
		return nil, errors.New("请选择分站")
	}
	place, err := w.GetPlaceById(req.PlaceId)
	if err != nil {
		return nil, errors.New("分站不存在")
	}
	bizId := req.BizId
	if bizId == 0 {
		bizId = place.BizId
	} else if place.BizId > 0 && place.BizId != bizId {
		return nil, errors.New("业务线与分站不一致")
	}
	pool := w.GetPlaceTitlePool(bizId)
	inPool := false
	for _, candidate := range pool {
		if candidate == title {
			inPool = true
			break
		}
	}
	if !inPool {
		return nil, errors.New("标题不在业务线标题池中")
	}

	// 全站唯一：同 keyword 的写作计划（不分分站）存在即视为已分配。
	var planCount int64
	if err := w.DB.Model(&model.AiArticlePlan{}).
		Where(dialect.Q(w.DB, "`type` = ? and `keyword` = ?"), config.AiArticleTypeGenerate, title).
		Count(&planCount).Error; err != nil {
		return nil, err
	}
	if planCount > 0 {
		return nil, errors.New("该标题已被分配")
	}
	keyword, kwErr := w.GetKeywordByTitle(title)
	if kwErr == nil && keyword.LastTime > 0 {
		return nil, errors.New("该标题已被分配")
	}

	var plan *model.AiArticlePlan
	err = w.DB.Transaction(func(tx *gorm.DB) error {
		now := time.Now().Unix()
		if kwErr != nil {
			keyword = &model.Keyword{Title: title, Status: 1}
			if err := tx.Create(keyword).Error; err != nil {
				// 并发下另一请求先建了同名关键词（title 唯一索引），本次视为已被分配。
				return errors.New("该标题已被分配")
			}
		}
		// 占用权用条件更新抢占（last_time=0 → now）：全站唯一性靠这一条 CAS 闭合，
		// 而不是事务外的 Count 预检——两个请求可能同时通过预检。
		res := tx.Model(&model.Keyword{}).
			Where(dialect.Q(tx, "`id` = ? AND `last_time` = 0"), keyword.Id).
			UpdateColumn("last_time", now)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errors.New("该标题已被分配")
		}
		plan = &model.AiArticlePlan{
			Type:    config.AiArticleTypeGenerate,
			Keyword: title,
			PlaceId: place.Id,
			Status:  0,
		}
		if err := tx.Create(plan).Error; err != nil {
			return errors.New("该标题已被分配")
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	plan.Title = title
	return plan, nil
}
