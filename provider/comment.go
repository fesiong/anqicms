package provider

import (
	"html"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

func (w *Website) SaveComment(req *request.PluginComment) (comment *model.Comment, err error) {
	if req.Id > 0 {
		comment, err = w.GetCommentById(req.Id)
		if err != nil {
			return nil, err
		}
	} else {
		comment = &model.Comment{
			Status:    req.Status,
			ArchiveId: req.ArchiveId,
			UserId:    req.UserId,
			Ip:        req.Ip,
			ParentId:  req.ParentId,
			ToUid:     req.ToUid,
		}
	}
	comment.Status = req.Status
	comment.UserName = req.UserName
	// 防止XSS: HTML转义评论内容
	comment.Content = html.EscapeString(req.Content)
	comment.Email = req.Email

	err = comment.Save(w.DB)
	return
}

func (w *Website) GetCommentList(archiveId int64, userId uint, order string, currentPage int, pageSize int, offset int) ([]*model.Comment, int64, error) {
	var comments []*model.Comment
	if currentPage > 1 {
		offset = (currentPage - 1) * pageSize
	}
	var total int64

	builder := w.DB.Model(&model.Comment{}).WithContext(w.Ctx())
	if archiveId > 0 {
		builder = builder.Where("archive_id = ?", archiveId)
	}
	if userId > 0 {
		builder = builder.Where("user_id = ?", userId)
	}
	if order != "" {
		order = ParseOrderBy(order, "")
	} else {
		// 默认排序规则
		order = "id desc"
	}
	if order != "" {
		builder = builder.Order(dialect.RandOrder(builder, order))
	}
	if err := builder.Count(&total).Limit(pageSize).Offset(offset).Find(&comments).Error; err != nil {
		return nil, 0, err
	}
	for i, v := range comments {
		if v.ParentId > 0 {
			var parent model.Comment
			if err := w.DB.Where("id = ?", v.ParentId).First(&parent).Error; err == nil {
				comments[i].Parent = &parent
			}
		}
	}

	return comments, total, nil
}

func (w *Website) GetCommentById(id uint) (*model.Comment, error) {
	var comment model.Comment
	if err := w.DB.WithContext(w.Ctx()).Where("id = ?", id).First(&comment).Error; err != nil {
		return nil, err
	}
	//获取itemItile
	archive, err := w.GetArchiveById(comment.ArchiveId)
	if err == nil {
		comment.ItemTitle = archive.Title
	}

	//获取parent
	if comment.ParentId > 0 {
		var parent model.Comment
		if err := w.DB.WithContext(w.Ctx()).Where("id = ?", comment.ParentId).First(&parent).Error; err == nil {
			comment.Parent = &parent
		}
	}

	return &comment, nil
}

// ArchiveRating 是文章真实评分的聚合结果。只统计已通过审核且填写了评分的
// 订单评价或评论，避免把点赞数、评论数换算成"评分"这类编造字段。
type ArchiveRating struct {
	ArchiveId int64
	Count     int64
	Average   float64
}

// GetArchiveRatings 批量取多篇文章的真实评分聚合，一次查询避免列表页 N+1。
// 没有评分的文章不会出现在返回的 map 里。
//
// 数据源优先级：
//  1. 商城订单评价（order_reviews，status=1 且有评分）——优先；
//  2. 没有订单评价的文档回退到评论（comments，status=1 且 rating>0）。
//
// 一篇文章只取其中一个来源，两者不混合：同一用户/同一批交易在两边都会出现，
// 合并计数会把评价数重复放大。
func (w *Website) GetArchiveRatings(archiveIds []int64) map[int64]*ArchiveRating {
	result := make(map[int64]*ArchiveRating)
	if len(archiveIds) == 0 {
		return result
	}

	// 1. 订单评价优先
	var orderRows []struct {
		ArchiveId int64
		Cnt       int64
		Avg       float64
	}
	err := w.DB.Model(&model.OrderReview{}).
		Select("archive_id, COUNT(*) AS cnt, AVG(score) AS avg").
		Where("archive_id IN ? AND status = ? AND score > 0", archiveIds, model.StatusOk).
		Group("archive_id").
		Scan(&orderRows).Error
	if err == nil {
		for _, row := range orderRows {
			if row.Cnt <= 0 {
				continue
			}
			result[row.ArchiveId] = &ArchiveRating{
				ArchiveId: row.ArchiveId,
				Count:     row.Cnt,
				Average:   row.Avg,
			}
		}
	}

	// 2. 只有没有订单评价的文档才回退查评论
	fallbackIds := make([]int64, 0, len(archiveIds))
	for _, id := range archiveIds {
		if _, ok := result[id]; !ok {
			fallbackIds = append(fallbackIds, id)
		}
	}
	if len(fallbackIds) == 0 {
		return result
	}

	var commentRows []struct {
		ArchiveId int64
		Cnt       int64
		Avg       float64
	}
	err = w.DB.Model(&model.Comment{}).
		Select("archive_id, COUNT(*) AS cnt, AVG(rating) AS avg").
		Where("archive_id IN ? AND status = ? AND rating > 0", fallbackIds, model.StatusOk).
		Group("archive_id").
		Scan(&commentRows).Error
	if err != nil {
		return result
	}
	for _, row := range commentRows {
		if row.Cnt <= 0 {
			continue
		}
		result[row.ArchiveId] = &ArchiveRating{
			ArchiveId: row.ArchiveId,
			Count:     row.Cnt,
			Average:   row.Avg,
		}
	}

	return result
}

func (w *Website) GetCommentPraise(userId uint, commentId int64) (*model.CommentPraise, error) {
	var praise model.CommentPraise
	if err := w.DB.WithContext(w.Ctx()).Where("user_id = ? and comment_id = ?", userId, commentId).Take(&praise).Error; err != nil {
		return nil, err
	}

	return &praise, nil
}

func (w *Website) AddCommentPraise(userId uint, commentId int64, archiveId int64) (praise *model.CommentPraise, err error) {
	praise, err = w.GetCommentPraise(userId, commentId)
	if err != nil {
		praise = &model.CommentPraise{
			UserId:    userId,
			CommentId: commentId,
			ArchiveId: archiveId,
			Rate:      1,
		}
		if err = w.DB.Create(praise).Error; err != nil {
			return nil, err
		}
	}

	return praise, nil
}
