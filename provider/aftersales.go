package provider

import (
	"encoding/json"
	"errors"
	"kandaoni.com/anqicms/library/dialect"
	"strings"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// aftersalesApplyAllowed 是申请的唯一校验入口：
// 订单必须是已发货/已完成，且文字说明与至少一个图/视频缺一不可。
func aftersalesApplyAllowed(orderStatus int, req *request.AftersalesApplyRequest) bool {
	if orderStatus != config.OrderStatusDelivering && orderStatus != config.OrderStatusCompleted {
		return false
	}
	if req == nil || strings.TrimSpace(req.Reason) == "" || len(req.Media) == 0 {
		return false
	}
	return true
}

// 只有审核同意后才允许买家填寄回单号；只有已寄回才允许后台确认收货。
func aftersalesCanShip(status int) bool {
	return status == config.OrderAftersalesStatusApproved
}

func aftersalesCanReceive(status int) bool {
	return status == config.OrderAftersalesStatusShipped
}

func (w *Website) GetAftersalesById(id uint) (*model.OrderAftersales, error) {
	var item model.OrderAftersales
	if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), id).Take(&item).Error; err != nil {
		return nil, err
	}
	return &item, nil
}

// GetAftersalesList 后台分页列出售后单。
func (w *Website) GetAftersalesList(status string, page, pageSize int) ([]*model.OrderAftersales, int64) {
	var items []*model.OrderAftersales
	var total int64
	if page < 1 {
		page = 1
	}
	tx := w.DB.Model(&model.OrderAftersales{})
	if status != "" {
		tx = tx.Where(dialect.Q(tx, "`status` = ?"), status)
	}
	tx.Count(&total)
	tx.Order("id desc").Limit(pageSize).Offset((page - 1) * pageSize).Find(&items)
	return items, total
}

// GetUserAftersales 买家查看自己订单的售后单。
func (w *Website) GetUserAftersales(orderId string, userId uint) (*model.OrderAftersales, error) {
	var item model.OrderAftersales
	err := w.DB.Where(dialect.Q(w.DB, "`order_id` = ? AND `user_id` = ?"), orderId, userId).
		Order("id desc").Take(&item).Error
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// ApplyAftersales 买家发起退货/换货申请，进入待审核。
func (w *Website) ApplyAftersales(userId uint, req *request.AftersalesApplyRequest) (*model.OrderAftersales, error) {
	if req == nil || userId == 0 {
		return nil, errors.New(w.Tr("PleaseLogIn"))
	}
	order, err := w.GetOrderInfoByOrderId(req.OrderId)
	if err != nil {
		return nil, err
	}
	if order.UserId != userId || order.RecycledAt > 0 {
		return nil, errors.New(w.Tr("TheOrderIsNotOperational"))
	}
	if !aftersalesApplyAllowed(order.Status, req) {
		return nil, errors.New(w.Tr("TheOrderIsNotOperational"))
	}
	if req.Type == "" {
		req.Type = config.OrderAftersalesTypeReturn
	}
	if req.Type != config.OrderAftersalesTypeReturn && req.Type != config.OrderAftersalesTypeExchange {
		return nil, errors.New(w.Tr("TheOrderIsNotOperational"))
	}
	// 校验明细归属（0 表示整单），防止传任意 detail_id 绕过防重。
	if req.DetailId != 0 {
		var detail model.OrderDetail
		if err := w.DB.Where(dialect.Q(w.DB, "`id` = ? AND `order_id` = ?"), req.DetailId, req.OrderId).Take(&detail).Error; err != nil {
			return nil, errors.New(w.Tr("TheOrderIsNotOperational"))
		}
	}
	// 同一订单只允许一条进行中的售后单，防重复提交/绕过。
	var existing model.OrderAftersales
	err = w.DB.Where(dialect.Q(w.DB, "`order_id` = ? AND `status` >= 0 AND `status` < ?"),
		req.OrderId, config.OrderAftersalesStatusDone).Take(&existing).Error
	if err == nil {
		return nil, errors.New("aftersales application already in progress")
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}
	media, err := json.Marshal(req.Media)
	if err != nil {
		return nil, err
	}
	item := &model.OrderAftersales{
		OrderId:  req.OrderId,
		DetailId: req.DetailId,
		UserId:   userId,
		Type:     req.Type,
		Reason:   strings.TrimSpace(req.Reason),
		Media:    string(media),
		Status:   config.OrderAftersalesStatusWaiting,
	}
	if err = w.DB.Create(item).Error; err != nil {
		return nil, err
	}
	return item, nil
}

// AuditAftersales 后台审核：同意时把联系方式设置里的退货地址快照进售后单，
// 买家此后才能看到地址并填寄回单号。
func (w *Website) AuditAftersales(id uint, status int, remark string) (*model.OrderAftersales, error) {
	item, err := w.GetAftersalesById(id)
	if err != nil {
		return nil, err
	}
	if item.Status != config.OrderAftersalesStatusWaiting {
		return nil, errors.New("aftersales is not waiting for review")
	}
	if status != config.OrderAftersalesStatusApproved && status != config.OrderAftersalesStatusRejected {
		return nil, errors.New("invalid audit status")
	}
	item.Status = status
	item.Remark = remark
	if status == config.OrderAftersalesStatusApproved {
		if w.Contact != nil {
			item.ReturnAddress = w.Contact.ReturnAddress
		}
	}
	if err = w.DB.Save(item).Error; err != nil {
		return nil, err
	}
	return item, nil
}

// ShipAftersales 买家填写寄回快递公司与单号。
func (w *Website) ShipAftersales(id, userId uint, req *request.AftersalesShipRequest) (*model.OrderAftersales, error) {
	item, err := w.GetAftersalesById(id)
	if err != nil {
		return nil, err
	}
	if item.UserId != userId {
		return nil, errors.New(w.Tr("TheOrderIsNotOperational"))
	}
	if !aftersalesCanShip(item.Status) {
		return nil, errors.New("aftersales is not approved yet")
	}
	if strings.TrimSpace(req.ExpressCompany) == "" || strings.TrimSpace(req.TrackingNumber) == "" {
		return nil, errors.New("express company and tracking number are required")
	}
	item.ExpressCompany = req.ExpressCompany
	item.TrackingNumber = req.TrackingNumber
	item.ShippedTime = time.Now().Unix()
	item.Status = config.OrderAftersalesStatusShipped
	if err = w.DB.Save(item).Error; err != nil {
		return nil, err
	}
	return item, nil
}

// ReceiveAftersales 后台确认收货：退货复用现有退款流程，换货只标记重发。
func (w *Website) ReceiveAftersales(id uint) (*model.OrderAftersales, error) {
	item, err := w.GetAftersalesById(id)
	if err != nil {
		return nil, err
	}
	if !aftersalesCanReceive(item.Status) {
		return nil, errors.New("aftersales is not shipped back yet")
	}
	if item.Type == config.OrderAftersalesTypeReturn {
		order, err := w.GetOrderInfoByOrderId(item.OrderId)
		if err != nil {
			return nil, err
		}
		// 状态 1 = 同意退款，走 SetOrderRefund 的网关退款与 SuccessRefundOrder 收尾，
		// 与后台「退款处理」完全同一条资金链路。
		if err = w.SetOrderRefund(order, 1); err != nil {
			return nil, err
		}
	}
	item.Status = config.OrderAftersalesStatusDone
	item.FinishedTime = time.Now().Unix()
	if err = w.DB.Save(item).Error; err != nil {
		return nil, err
	}
	return item, nil
}
