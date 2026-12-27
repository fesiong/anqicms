package provider

import "kandaoni.com/anqicms/model"

// SanitizePublicReview 清空公开接口不应返回的隐私字段（就地修改）。
//
// 背景：/api/review/list 等公开接口直接序列化 model.OrderReview，
// 会把评价人的 email / ip 一并返回。前端“没显示”不等于接口没暴露。
// 后台评价管理仍需要这两个字段，因此清空只发生在公开读取路径。
func SanitizePublicReview(review *model.OrderReview) *model.OrderReview {
	if review == nil {
		return nil
	}
	review.Email = ""
	review.Ip = ""
	return review
}

// SanitizePublicReviews 是 SanitizePublicReview 的切片版本。
func SanitizePublicReviews(reviews []*model.OrderReview) []*model.OrderReview {
	for _, review := range reviews {
		SanitizePublicReview(review)
	}
	return reviews
}

// SanitizePublicUser 清空公开接口不应返回的隐私字段（就地修改）。
//
// 背景：GraphQL 的 user 查询可以按 id 读任意会员记录，直接序列化 model.User
// 会把 email / phone / 余额 / 邀请码等一并返回。REST 的 /api/user/detail 只返回
// 当前登录用户，GraphQL 这里必须区分「自己」和「别人」。
//
// 前端没显示 ≠ 接口没暴露：只要字段能被序列化出去，就算前端不画它也是泄漏。
// 所以清空只发生在公开读取路径，后台用户管理仍需要完整字段。
//
// keepPrivate=true  → 调用者读自己的记录：保留业务字段，但令牌永远不返回。
// keepPrivate=false → 公开资料视图：只留下展示类字段，其余一律清空。
func SanitizePublicUser(user *model.User, keepPrivate bool) *model.User {
	if user == nil {
		return nil
	}

	// Token 是会话凭据，任何公开接口都不该返回。
	// GetUserInfoById 走 DB 查询、恰好不会给它赋值，但不能依赖「恰好是空」。
	user.Token = ""
	// 这两个字段是 json:"-"（本来就不会序列化），清空是为了「就地修改后的对象」
	// 不会在别的读取路径上被当成完整记录继续传下去。
	user.Remark = ""
	user.Password = ""

	if keepPrivate {
		return user
	}

	user.Email = ""
	user.EmailVerified = false
	user.Phone = ""
	user.PhoneVerified = false
	user.PhoneCountry = ""
	user.RealName = ""
	user.FirstName = ""
	user.LastName = ""
	user.Birthday = 0
	user.GoogleId = ""
	user.GroupId = 0
	user.Status = 0
	user.IsRetailer = 0
	user.Balance = 0
	user.Integral = 0
	user.FrozenIntegral = 0
	user.TotalReward = 0
	user.InviteCode = ""
	user.LastLogin = 0
	user.ExpireTime = 0
	user.JobTitle = ""
	user.Credentials = ""
	user.SocialProfiles = ""
	user.Subscribed = false
	user.OrderCount = 0
	user.Extra = nil
	user.Group = nil

	return user
}

// SanitizePublicComment 清空公开接口不应返回的隐私字段（就地修改）。
//
// GetCommentList 会把被回复的父评论挂在 Parent 上一起序列化，
// 所以 Parent 的 email / ip 也必须一并清空，否则从父评论仍能读到。
func SanitizePublicComment(comment *model.Comment) *model.Comment {
	if comment == nil {
		return nil
	}
	comment.Email = ""
	comment.Ip = ""
	if comment.Parent != nil {
		comment.Parent.Email = ""
		comment.Parent.Ip = ""
	}
	return comment
}

// SanitizePublicComments 是 SanitizePublicComment 的切片版本。
func SanitizePublicComments(comments []*model.Comment) []*model.Comment {
	for _, comment := range comments {
		SanitizePublicComment(comment)
	}
	return comments
}
