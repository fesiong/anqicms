package provider

import (
	"errors"
	"strings"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
)

// 本文件收口退款/售后共用的作用域判定与互斥 helper。
// 锁序固定：orders 行锁 → order_refunds / order_aftersales 行锁。

// lockForUpdate 在支持行锁的引擎上追加 SELECT ... FOR UPDATE；
// SQLite 等测试驱动不支持时跳过，依赖串行测试。
func lockForUpdate(db *gorm.DB) *gorm.DB {
	if db == nil {
		return db
	}
	if db.Dialector != nil && strings.Contains(strings.ToLower(db.Dialector.Name()), "sqlite") {
		return db
	}
	return db.Clauses(clause.Locking{Strength: "UPDATE"})
}

func (w *Website) getOrderForUpdateTx(tx *gorm.DB, orderId string) (*model.Order, error) {
	var order model.Order
	q := lockForUpdate(tx.Model(&model.Order{}))
	if err := q.Where(dialect.Q(tx, "`order_id` = ?"), orderId).Take(&order).Error; err != nil {
		return nil, err
	}
	return &order, nil
}

// GetOrderRefundByScope 按 (order_id, detail_id) 取最新一条退款单。
func (w *Website) GetOrderRefundByScope(orderId string, detailId uint) (*model.OrderRefund, error) {
	return w.getOrderRefundByScopeTx(w.DB, orderId, detailId)
}

func (w *Website) getOrderRefundByScopeTx(tx *gorm.DB, orderId string, detailId uint) (*model.OrderRefund, error) {
	var refund model.OrderRefund
	err := tx.Model(&model.OrderRefund{}).
		Where(dialect.Q(tx, "`order_id` = ? AND `detail_id` = ?"), orderId, detailId).
		Order("id desc").Take(&refund).Error
	if err != nil {
		return nil, err
	}
	return &refund, nil
}

// GetOrderRefundByRefundId 按本地退款单号定位退款单（微信 out_refund_no / 支付宝 out_biz_no / Waffo refundRequestId）。
func (w *Website) GetOrderRefundByRefundId(refundId string) (*model.OrderRefund, error) {
	if strings.TrimSpace(refundId) == "" {
		return nil, errors.New("refund id is empty")
	}
	var refund model.OrderRefund
	if err := w.DB.Model(&model.OrderRefund{}).Where(dialect.Q(w.DB, "`refund_id` = ?"), refundId).Take(&refund).Error; err != nil {
		return nil, err
	}
	return &refund, nil
}

// GetOrderRefundByTerraceId 按网关侧退款单号定位本地退款单。
func (w *Website) GetOrderRefundByTerraceId(terraceId string) (*model.OrderRefund, error) {
	terraceId = strings.TrimSpace(terraceId)
	if terraceId == "" {
		return nil, gorm.ErrRecordNotFound
	}
	var refund model.OrderRefund
	err := w.DB.Model(&model.OrderRefund{}).
		Where(dialect.Q(w.DB, "`terrace_id` = ?"), terraceId).
		Order("id desc").Take(&refund).Error
	if err != nil {
		return nil, err
	}
	return &refund, nil
}

func (w *Website) detailHasSuccessfulAftersalesTx(tx *gorm.DB, orderId string, detailId uint) (bool, error) {
	if detailId == 0 {
		return false, nil
	}
	var n int64
	if err := tx.Model(&model.OrderAftersales{}).
		Where(dialect.Q(tx, "`order_id` = ? AND `detail_id` = ? AND `status` = ? AND `type` = ?"),
			orderId, detailId, config.OrderAftersalesStatusDone, config.OrderAftersalesTypeReturn).
		Count(&n).Error; err != nil {
		return false, err
	}
	if n > 0 {
		return true, nil
	}
	if err := tx.Model(&model.OrderRefund{}).
		Where(dialect.Q(tx, "`order_id` = ? AND `detail_id` = ? AND `status` = ?"),
			orderId, detailId, config.OrderRefundStatusDone).
		Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func (w *Website) detailHasSuccessfulAftersales(orderId string, detailId uint) (bool, error) {
	return w.detailHasSuccessfulAftersalesTx(w.DB, orderId, detailId)
}

func (w *Website) detailHasDoneRefundTx(tx *gorm.DB, orderId string, detailId uint) (bool, error) {
	var n int64
	if err := tx.Model(&model.OrderRefund{}).
		Where(dialect.Q(tx, "`order_id` = ? AND `detail_id` = ? AND `status` = ?"),
			orderId, detailId, config.OrderRefundStatusDone).
		Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func (w *Website) orderHasAnySuccessfulRefundTx(tx *gorm.DB, orderId string) (bool, error) {
	var n int64
	if err := tx.Model(&model.OrderRefund{}).
		Where(dialect.Q(tx, "`order_id` = ? AND `status` = ?"), orderId, config.OrderRefundStatusDone).
		Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func (w *Website) orderHasAnySuccessfulRefund(orderId string) (bool, error) {
	return w.orderHasAnySuccessfulRefundTx(w.DB, orderId)
}

func (w *Website) orderHasCompletedReturnAftersalesTx(tx *gorm.DB, orderId string) (bool, error) {
	var n int64
	if err := tx.Model(&model.OrderAftersales{}).
		Where(dialect.Q(tx, "`order_id` = ? AND `status` = ? AND `type` = ?"),
			orderId, config.OrderAftersalesStatusDone, config.OrderAftersalesTypeReturn).
		Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

// sumDoneRefundsTx 统计订单已成功退款合计（所有作用域，含整单）。
func (w *Website) sumDoneRefundsTx(tx *gorm.DB, orderId string) (int64, error) {
	var row struct {
		Total int64
	}
	err := tx.Model(&model.OrderRefund{}).
		Where(dialect.Q(tx, "`order_id` = ? AND `status` = ?"), orderId, config.OrderRefundStatusDone).
		Select(dialect.Q(tx, "COALESCE(SUM(`amount`), 0) as total")).
		Take(&row).Error
	if err != nil {
		return 0, err
	}
	return row.Total, nil
}

func (w *Website) remainingRefundableAmountTx(tx *gorm.DB, orderId string, orderAmount int64) (int64, error) {
	done, err := w.sumDoneRefundsTx(tx, orderId)
	if err != nil {
		return 0, err
	}
	remaining := orderAmount - done
	if remaining < 0 {
		remaining = 0
	}
	return remaining, nil
}

// detailRefundInFlow 判断某明细是否已有进行中/成功的退款记录或未终态的退货售后单。
// excludeAftersalesId 用于 Audit/Ship/Receive 排除售后单自身。
func (w *Website) detailRefundInFlowTx(tx *gorm.DB, orderId string, detailId uint, excludeAftersalesId uint) (bool, error) {
	var n int64
	if err := tx.Model(&model.OrderRefund{}).
		Where(dialect.Q(tx, "`order_id` = ? AND `detail_id` = ? AND `status` IN ?"),
			orderId, detailId, []int{config.OrderRefundStatusWaiting, config.OrderRefundStatusDone}).
		Count(&n).Error; err != nil {
		return false, err
	}
	if n > 0 {
		return true, nil
	}
	aq := tx.Model(&model.OrderAftersales{}).
		Where(dialect.Q(tx, "`order_id` = ? AND `detail_id` = ? AND `type` = ? AND `status` IN ?"),
			orderId, detailId, config.OrderAftersalesTypeReturn,
			[]int{config.OrderAftersalesStatusWaiting, config.OrderAftersalesStatusApproved, config.OrderAftersalesStatusShipped, config.OrderAftersalesStatusDone})
	if excludeAftersalesId > 0 {
		aq = aq.Where(dialect.Q(tx, "`id` <> ?"), excludeAftersalesId)
	}
	if err := aq.Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func (w *Website) detailRefundInFlow(orderId string, detailId uint, excludeAftersalesId uint) (bool, error) {
	return w.detailRefundInFlowTx(w.DB, orderId, detailId, excludeAftersalesId)
}

// orderWholeRefundInFlow 判断整单退款是否进行中/已成功。
func (w *Website) orderWholeRefundInFlowTx(tx *gorm.DB, orderId string) (bool, error) {
	var n int64
	if err := tx.Model(&model.OrderRefund{}).
		Where(dialect.Q(tx, "`order_id` = ? AND `detail_id` = 0 AND `status` IN ?"),
			orderId, []int{config.OrderRefundStatusWaiting, config.OrderRefundStatusDone}).
		Count(&n).Error; err != nil {
		return false, err
	}
	if n > 0 {
		return true, nil
	}
	var order model.Order
	if err := tx.Model(&model.Order{}).Where(dialect.Q(tx, "`order_id` = ?"), orderId).Take(&order).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	if order.Status == config.OrderStatusRefunding || order.Status == config.OrderStatusRefunded ||
		order.RefundStatus == config.OrderStatusRefunding || order.RefundStatus == config.OrderStatusRefunded {
		return true, nil
	}
	return false, nil
}

func (w *Website) orderWholeRefundInFlow(orderId string) (bool, error) {
	return w.orderWholeRefundInFlowTx(w.DB, orderId)
}

// orderHasActiveAftersales 判断订单是否存在进行中（待审核/已同意/已寄回）的售后单。
func (w *Website) orderHasActiveAftersalesTx(tx *gorm.DB, orderId string) (bool, error) {
	var n int64
	if err := tx.Model(&model.OrderAftersales{}).
		Where(dialect.Q(tx, "`order_id` = ? AND `status` IN ?"), orderId,
			[]int{config.OrderAftersalesStatusWaiting, config.OrderAftersalesStatusApproved, config.OrderAftersalesStatusShipped}).
		Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

func (w *Website) orderHasActiveAftersales(orderId string) (bool, error) {
	return w.orderHasActiveAftersalesTx(w.DB, orderId)
}
