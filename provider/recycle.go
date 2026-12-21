package provider

import (
	"errors"
	"kandaoni.com/anqicms/library/dialect"
	"time"

	"kandaoni.com/anqicms/model"
)

// recycleIDs 去重、去 0，避免空批次和重复删除。
func recycleIDs(ids []uint) []uint {
	var out []uint
	seen := make(map[uint]struct{}, len(ids))
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

// ==================== 订单回收站 ====================

// SoftDeleteOrders 把订单移入回收站。已经删过的不重复更新时间。
func (w *Website) SoftDeleteOrders(ids []uint) (int64, error) {
	ids = recycleIDs(ids)
	if len(ids) == 0 {
		return 0, errors.New("no ids")
	}
	res := w.DB.Model(&model.Order{}).
		Where(dialect.Q(w.DB, "`id` IN ? AND `recycled_at` = 0"), ids).
		UpdateColumn("recycled_at", time.Now().Unix())
	return res.RowsAffected, res.Error
}

// RestoreOrders 从回收站恢复订单。
func (w *Website) RestoreOrders(ids []uint) (int64, error) {
	ids = recycleIDs(ids)
	if len(ids) == 0 {
		return 0, errors.New("no ids")
	}
	res := w.DB.Model(&model.Order{}).
		Where(dialect.Q(w.DB, "`id` IN ? AND `recycled_at` > 0"), ids).
		UpdateColumn("recycled_at", 0)
	return res.RowsAffected, res.Error
}

// GetRecycleOrderList 分页列出回收站里的订单。
func (w *Website) GetRecycleOrderList(page, pageSize int) ([]*model.Order, int64) {
	var orders []*model.Order
	var total int64
	if page < 1 {
		page = 1
	}
	tx := w.DB.Model(&model.Order{}).Where(dialect.Q(w.DB, "`recycled_at` > 0"))
	tx.Count(&total)
	tx.Order("recycled_at desc").Limit(pageSize).Offset((page - 1) * pageSize).Find(&orders)
	for _, order := range orders {
		order.User, _ = w.GetUserInfoById(order.UserId)
	}
	return orders, total
}

// PurgeOrders 彻底删除回收站里的订单及其直接子表数据。
//
// 只删「业务明细」，财务流水一律保留：payments / finances / commissions 是对账依据，
// 删掉就等于抹掉资金记录。order_addresses 属于用户地址簿，也不动。
// 安全约束：只处理 recycled_at > 0 的记录，避免误删正常订单。
func (w *Website) PurgeOrders(ids []uint) (int64, error) {
	ids = recycleIDs(ids)
	if len(ids) == 0 {
		return 0, errors.New("no ids")
	}
	tx := w.DB.Begin()
	if tx.Error != nil {
		return 0, tx.Error
	}
	var orders []*model.Order
	if err := tx.Where(dialect.Q(tx, "`id` IN ? AND `recycled_at` > 0"), ids).Find(&orders).Error; err != nil {
		tx.Rollback()
		return 0, err
	}
	if len(orders) == 0 {
		tx.Rollback()
		return 0, nil
	}
	orderIds := make([]string, 0, len(orders))
	for _, order := range orders {
		orderIds = append(orderIds, order.OrderId)
	}
	var reviewIds []int64
	tx.Model(&model.OrderReview{}).Where(dialect.Q(tx, "`order_id` IN ?"), orderIds).Pluck("id", &reviewIds)

	for _, table := range []string{
		"order_details", "order_option_stocks", "order_refunds",
		"order_service_addons", "order_reviews",
	} {
		if err := tx.Exec(dialect.Q(tx, "DELETE FROM `"+table+"` WHERE `order_id` IN ?"), orderIds).Error; err != nil {
			tx.Rollback()
			return 0, err
		}
	}
	if len(reviewIds) > 0 {
		if err := tx.Exec(dialect.Q(tx, "DELETE FROM `order_review_praises` WHERE `review_id` IN ?"), reviewIds).Error; err != nil {
			tx.Rollback()
			return 0, err
		}
	}
	if err := tx.Where(dialect.Q(tx, "`id` IN ? AND `recycled_at` > 0"), ids).Delete(&model.Order{}).Error; err != nil {
		tx.Rollback()
		return 0, err
	}
	if err := tx.Commit().Error; err != nil {
		return 0, err
	}
	return int64(len(orders)), nil
}

// ==================== 客户回收站 ====================

// SoftDeleteUsers 把客户移入回收站。
func (w *Website) SoftDeleteUsers(ids []uint) (int64, error) {
	ids = recycleIDs(ids)
	if len(ids) == 0 {
		return 0, errors.New("no ids")
	}
	res := w.DB.Model(&model.User{}).
		Where(dialect.Q(w.DB, "`id` IN ? AND `recycled_at` = 0"), ids).
		UpdateColumn("recycled_at", time.Now().Unix())
	return res.RowsAffected, res.Error
}

// RestoreUsers 从回收站恢复客户。
func (w *Website) RestoreUsers(ids []uint) (int64, error) {
	ids = recycleIDs(ids)
	if len(ids) == 0 {
		return 0, errors.New("no ids")
	}
	res := w.DB.Model(&model.User{}).
		Where(dialect.Q(w.DB, "`id` IN ? AND `recycled_at` > 0"), ids).
		UpdateColumn("recycled_at", 0)
	return res.RowsAffected, res.Error
}

// GetRecycleUserList 分页列出回收站里的客户。
func (w *Website) GetRecycleUserList(page, pageSize int) ([]*model.User, int64) {
	var users []*model.User
	var total int64
	if page < 1 {
		page = 1
	}
	tx := w.DB.Model(&model.User{}).Where(dialect.Q(w.DB, "`recycled_at` > 0"))
	tx.Count(&total)
	tx.Order("recycled_at desc").Limit(pageSize).Offset((page - 1) * pageSize).Find(&users)
	for _, user := range users {
		user.GetThumb(w.PluginStorage.StorageUrl)
	}
	return users, total
}

// PurgeUsers 彻底删除回收站里的客户及其直接数据，保留财务流水。
func (w *Website) PurgeUsers(ids []uint) (int64, error) {
	ids = recycleIDs(ids)
	if len(ids) == 0 {
		return 0, errors.New("no ids")
	}
	tx := w.DB.Begin()
	if tx.Error != nil {
		return 0, tx.Error
	}
	var users []*model.User
	if err := tx.Where(dialect.Q(tx, "`id` IN ? AND `recycled_at` > 0"), ids).Find(&users).Error; err != nil {
		tx.Rollback()
		return 0, err
	}
	if len(users) == 0 {
		tx.Rollback()
		return 0, nil
	}
	purgedIds := make([]uint, 0, len(users))
	for _, u := range users {
		purgedIds = append(purgedIds, u.Id)
	}
	for _, table := range []string{"user_wechats", "carts", "archive_favorites"} {
		if err := tx.Exec(dialect.Q(tx, "DELETE FROM `"+table+"` WHERE `user_id` IN ?"), purgedIds).Error; err != nil {
			tx.Rollback()
			return 0, err
		}
	}
	if err := tx.Where(dialect.Q(tx, "`id` IN ? AND `recycled_at` > 0"), purgedIds).Delete(&model.User{}).Error; err != nil {
		tx.Rollback()
		return 0, err
	}
	if err := tx.Commit().Error; err != nil {
		return 0, err
	}
	return int64(len(users)), nil
}
