package provider

import (
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// aftersalesApplyReadHook 仅供回归测试在「读完进行中售后单之后、写库之前」插入调度点；
// 生产环境恒为 nil。用于验证并发申请只有一个能落库。
var aftersalesApplyReadHook func(orderId string)

// aftersalesAuditBeforeUpdateHook / aftersalesCancelBeforeUpdateHook 仅供回归测试
// 在「读完状态、执行条件更新之前」制造确定性并发，生产环境恒为 nil。
var aftersalesAuditBeforeUpdateHook func(id uint)
var aftersalesCancelBeforeUpdateHook func(id uint)

// normalizeAftersalesMedia 清洗并严格校验售后凭证地址（S-06）：
// 1~9 条、单条 <=500 字符、无控制字符、trim 后非空；
// 允许 http(s) 绝对地址（Host 非空）或以单个 "/" 开头的站内路径（不含 ..、空白、反斜杠）。
// 返回去重保序后的列表。
func normalizeAftersalesMedia(media []string) ([]string, error) {
	if len(media) == 0 {
		return nil, errors.New("aftersales media is required")
	}
	if len(media) > 9 {
		return nil, errors.New("too many aftersales media")
	}
	out := make([]string, 0, len(media))
	seen := make(map[string]struct{}, len(media))
	for _, raw := range media {
		item := strings.TrimSpace(raw)
		if item == "" {
			return nil, errors.New("aftersales media item is empty")
		}
		if utf8.RuneCountInString(item) > 500 {
			return nil, errors.New("aftersales media item is too long")
		}
		for _, r := range item {
			if unicode.IsControl(r) {
				return nil, errors.New("aftersales media contains control character")
			}
		}
		if strings.HasPrefix(item, "//") {
			return nil, errors.New("protocol-relative media is not allowed")
		}
		if strings.Contains(item, "\\") {
			return nil, errors.New("invalid media path")
		}
		if strings.ContainsAny(item, " \t\r\n") {
			return nil, errors.New("media contains whitespace")
		}
		if strings.HasPrefix(item, "/") {
			for _, seg := range strings.Split(item, "/") {
				if seg == ".." {
					return nil, errors.New("invalid media path")
				}
			}
		} else {
			u, err := url.Parse(item)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return nil, errors.New("invalid media url")
			}
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	if len(out) == 0 {
		return nil, errors.New("aftersales media is required")
	}
	return out, nil
}

// aftersalesApplyAllowed 是申请的唯一校验入口（纯函数）：
// 订单必须是已发货/已完成，文字说明与至少一个合法图/视频缺一不可。
func aftersalesApplyAllowed(orderStatus int, req *request.AftersalesApplyRequest) bool {
	if orderStatus != config.OrderStatusDelivering && orderStatus != config.OrderStatusCompleted {
		return false
	}
	if req == nil || strings.TrimSpace(req.Reason) == "" {
		return false
	}
	media, err := normalizeAftersalesMedia(req.Media)
	return err == nil && len(media) > 0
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

func (w *Website) getAftersalesForUpdateTx(tx *gorm.DB, id uint) (*model.OrderAftersales, error) {
	var item model.OrderAftersales
	q := lockForUpdate(tx.Model(&model.OrderAftersales{}))
	if err := q.Where(dialect.Q(tx, "`id` = ?"), id).Take(&item).Error; err != nil {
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
	err := w.DB.Where(dialect.Q(w.DB, "`order_id` = ? AND `user_id` = ? AND `status` <> ?"), orderId, userId, config.OrderAftersalesStatusCanceled).
		Order("id desc").Take(&item).Error
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// ApplyAftersales 买家发起退货/换货申请。
// 事务 + 订单行锁串行化：同订单同明细待审核时合并覆盖原单；否则拒绝。
func (w *Website) ApplyAftersales(userId uint, req *request.AftersalesApplyRequest) (*model.OrderAftersales, error) {
	if req == nil || userId == 0 {
		return nil, errors.New(w.Tr("PleaseLogIn"))
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" {
		return nil, errors.New(w.Tr("TheOrderIsNotOperational"))
	}
	media, err := normalizeAftersalesMedia(req.Media)
	if err != nil {
		return nil, errors.New(w.Tr("InvalidAftersalesMedia"))
	}
	reqType := req.Type
	if reqType == "" {
		reqType = config.OrderAftersalesTypeReturn
	}
	if reqType != config.OrderAftersalesTypeReturn && reqType != config.OrderAftersalesTypeExchange {
		return nil, errors.New(w.Tr("TheOrderIsNotOperational"))
	}
	mediaJSON, err := json.Marshal(media)
	if err != nil {
		return nil, err
	}
	var result *model.OrderAftersales
	err = w.DB.Transaction(func(tx *gorm.DB) error {
		order, err := w.getOrderForUpdateTx(tx, req.OrderId)
		if err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New(w.Tr("TheOrderIsNotOperational"))
			}
			return err
		}
		if order.UserId != userId || order.RecycledAt > 0 {
			return errors.New(w.Tr("TheOrderIsNotOperational"))
		}
		if !aftersalesApplyAllowed(order.Status, &request.AftersalesApplyRequest{Reason: reason, Media: media}) {
			return errors.New(w.Tr("TheOrderIsNotOperational"))
		}
		// 校验明细归属（0 表示整单）
		if req.DetailId != 0 {
			var detail model.OrderDetail
			if err := tx.Where(dialect.Q(tx, "`id` = ? AND `order_id` = ?"), req.DetailId, req.OrderId).Take(&detail).Error; err != nil {
				return errors.New(w.Tr("TheOrderIsNotOperational"))
			}
		}
		// 每明细/整单一次成功售后校验（联动 S-03）
		if req.DetailId > 0 {
			done, err := w.detailHasSuccessfulAftersalesTx(tx, order.OrderId, req.DetailId)
			if err != nil {
				return err
			}
			if done {
				return errors.New(w.Tr("AftersalesDetailAlreadyRefunded"))
			}
		} else {
			doneRefund, err := w.orderHasAnySuccessfulRefundTx(tx, order.OrderId)
			if err != nil {
				return err
			}
			doneReturn, err := w.orderHasCompletedReturnAftersalesTx(tx, order.OrderId)
			if err != nil {
				return err
			}
			if doneRefund || doneReturn {
				return errors.New(w.Tr("OrderAftersalesAlreadyCompleted"))
			}
		}
		// 锁内当前读进行中售后单（待审核/已同意/已寄回）
		var existing model.OrderAftersales
		q := lockForUpdate(tx.Model(&model.OrderAftersales{}))
		qErr := q.Where(dialect.Q(tx, "`order_id` = ? AND `status` >= 0 AND `status` < ?"), order.OrderId, config.OrderAftersalesStatusDone).
			Order("id desc").Take(&existing).Error
		if qErr == nil {
			if existing.DetailId == req.DetailId && existing.Status == config.OrderAftersalesStatusWaiting {
				// 待审核合并：不新建，不改 id/order_id/detail_id/status/created_time
				now := time.Now().Unix()
				if aftersalesApplyReadHook != nil {
					aftersalesApplyReadHook(order.OrderId)
				}
				updates := map[string]interface{}{
					"type":         reqType,
					"reason":       reason,
					"media":        string(mediaJSON),
					"updated_time": now,
				}
				// 订单行锁已串行化同订单申请；这里不以 RowsAffected 判断成功，
				// 因为重复提交完全相同的内容时 MySQL 返回 0 行受影响（matched=1）。
				if err := tx.Model(&model.OrderAftersales{}).
					Where(dialect.Q(tx, "`id` = ? AND `status` = ?"), existing.Id, config.OrderAftersalesStatusWaiting).
					Updates(updates).Error; err != nil {
					return err
				}
				existing.Type = reqType
				existing.Reason = reason
				existing.Media = string(mediaJSON)
				existing.UpdatedTime = now
				result = &existing
				return nil
			}
			// 待审核但不同明细，或已同意/已寄回：拒绝且不改写原单
			return errors.New(w.Tr("AftersalesAlreadyInProgress"))
		}
		if !errors.Is(qErr, gorm.ErrRecordNotFound) {
			return qErr
		}
		// S-05 退款流互斥
		if req.DetailId > 0 {
			inFlow, err := w.detailRefundInFlowTx(tx, order.OrderId, req.DetailId, 0)
			if err != nil {
				return err
			}
			if inFlow {
				return errors.New(w.Tr("OrderIsInRefundProcess"))
			}
			whole, err := w.orderWholeRefundInFlowTx(tx, order.OrderId)
			if err != nil {
				return err
			}
			if whole {
				return errors.New(w.Tr("OrderIsInRefundProcess"))
			}
		} else {
			whole, err := w.orderWholeRefundInFlowTx(tx, order.OrderId)
			if err != nil {
				return err
			}
			if whole {
				return errors.New(w.Tr("OrderIsInRefundProcess"))
			}
		}
		if aftersalesApplyReadHook != nil {
			aftersalesApplyReadHook(order.OrderId)
		}
		item := &model.OrderAftersales{
			OrderId:  req.OrderId,
			DetailId: req.DetailId,
			UserId:   userId,
			Type:     reqType,
			Reason:   reason,
			Media:    string(mediaJSON),
			Status:   config.OrderAftersalesStatusWaiting,
		}
		if err = tx.Create(item).Error; err != nil {
			return err
		}
		result = item
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// AuditAftersales 后台审核：同意时把联系方式设置里的退货地址快照进售后单；
// 条件更新 WHERE status=0，并发审核/撤销只有一方成功。
func (w *Website) AuditAftersales(id uint, status int, remark string) (*model.OrderAftersales, error) {
	if status != config.OrderAftersalesStatusApproved && status != config.OrderAftersalesStatusRejected {
		return nil, errors.New("invalid audit status")
	}
	var result *model.OrderAftersales
	err := w.DB.Transaction(func(tx *gorm.DB) error {
		probe, err := w.GetAftersalesById(id)
		if err != nil {
			return err
		}
		order, err := w.getOrderForUpdateTx(tx, probe.OrderId)
		if err != nil {
			return err
		}
		item, err := w.getAftersalesForUpdateTx(tx, id)
		if err != nil {
			return err
		}
		if item.Status != config.OrderAftersalesStatusWaiting {
			return errors.New("aftersales is not waiting for review")
		}
		updates := map[string]interface{}{
			"status":       status,
			"remark":       remark,
			"updated_time": time.Now().Unix(),
		}
		if status == config.OrderAftersalesStatusApproved {
			if order.Status != config.OrderStatusDelivering && order.Status != config.OrderStatusCompleted {
				return errors.New(w.Tr("TheOrderIsNotOperational"))
			}
			whole, err := w.orderWholeRefundInFlowTx(tx, order.OrderId)
			if err != nil {
				return err
			}
			if whole {
				return errors.New(w.Tr("OrderIsInRefundProcess"))
			}
			inFlow, err := w.detailRefundInFlowTx(tx, order.OrderId, item.DetailId, item.Id)
			if err != nil {
				return err
			}
			if inFlow {
				return errors.New(w.Tr("OrderIsInRefundProcess"))
			}
			// S-07：退货地址必须已配置（trim 后非空）
			if w.Contact == nil || strings.TrimSpace(w.Contact.ReturnAddress) == "" {
				return errors.New(w.Tr("AftersalesReturnAddressNotConfigured"))
			}
			returnAddress := strings.TrimSpace(w.Contact.ReturnAddress)
			updates["return_address"] = returnAddress
		}
		if aftersalesAuditBeforeUpdateHook != nil {
			aftersalesAuditBeforeUpdateHook(id)
		}
		res := tx.Model(&model.OrderAftersales{}).
			Where(dialect.Q(tx, "`id` = ? AND `status` = ?"), id, config.OrderAftersalesStatusWaiting).
			Updates(updates)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errors.New("aftersales is not waiting for review")
		}
		item.Status = status
		item.Remark = remark
		if v, ok := updates["return_address"].(string); ok {
			item.ReturnAddress = v
		}
		result = item
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ShipAftersales 买家填写寄回快递公司与单号（仅审核同意后；条件更新 WHERE status=1）。
func (w *Website) ShipAftersales(id, userId uint, req *request.AftersalesShipRequest) (*model.OrderAftersales, error) {
	if req == nil || strings.TrimSpace(req.ExpressCompany) == "" || strings.TrimSpace(req.TrackingNumber) == "" {
		return nil, errors.New("express company and tracking number are required")
	}
	probe, err := w.GetAftersalesById(id)
	if err != nil {
		return nil, err
	}
	if probe.UserId != userId {
		return nil, errors.New(w.Tr("TheOrderIsNotOperational"))
	}
	var result *model.OrderAftersales
	err = w.DB.Transaction(func(tx *gorm.DB) error {
		order, err := w.getOrderForUpdateTx(tx, probe.OrderId)
		if err != nil {
			return err
		}
		item, err := w.getAftersalesForUpdateTx(tx, id)
		if err != nil {
			return err
		}
		if item.UserId != userId {
			return errors.New(w.Tr("TheOrderIsNotOperational"))
		}
		if !aftersalesCanShip(item.Status) {
			return errors.New("aftersales is not approved yet")
		}
		// S-07：历史空地址快照禁止寄回
		if strings.TrimSpace(item.ReturnAddress) == "" {
			return errors.New(w.Tr("AftersalesReturnAddressMissing"))
		}
		whole, err := w.orderWholeRefundInFlowTx(tx, order.OrderId)
		if err != nil {
			return err
		}
		if whole {
			return errors.New(w.Tr("OrderIsInRefundProcess"))
		}
		inFlow, err := w.detailRefundInFlowTx(tx, order.OrderId, item.DetailId, item.Id)
		if err != nil {
			return err
		}
		if inFlow {
			return errors.New(w.Tr("OrderIsInRefundProcess"))
		}
		now := time.Now().Unix()
		company := strings.TrimSpace(req.ExpressCompany)
		tracking := strings.TrimSpace(req.TrackingNumber)
		res := tx.Model(&model.OrderAftersales{}).
			Where(dialect.Q(tx, "`id` = ? AND `status` = ?"), id, config.OrderAftersalesStatusApproved).
			Updates(map[string]interface{}{
				"express_company": company,
				"tracking_number": tracking,
				"shipped_time":    now,
				"status":          config.OrderAftersalesStatusShipped,
				"updated_time":    now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errors.New("aftersales is not approved yet")
		}
		item.ExpressCompany = company
		item.TrackingNumber = tracking
		item.ShippedTime = now
		item.Status = config.OrderAftersalesStatusShipped
		result = item
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// ReceiveAftersales 后台确认收货：换货直接标记完成；退货按明细作用域退款。
//
// 退款分阶段执行（网关调用不再持有订单/售后行锁，见 orderRefund.go）：
//  1. 短事务校验状态与互斥；若本明细退款已 Done（历史中间态）则自愈推进售后单为 Done；
//  2. 调用 setOrderRefundScoped：阶段一提交退款单（RefundId 稳定）→ 事务外网关出金 →
//     持久化网关结果 → Done 时独立事务结算（同一事务内推进已寄回售后单为 Done）；
//  3. 仍保留条件更新兜底（settle 事务若在其它调用方/异步通知路径只结算未推进时补上）。
//
// 网关异步 Pending 时保持「已寄回」，由退款通知/同步结算调用
// advanceShippedReturnAftersalesTx 推进为 Done（成功闸门幂等，只结算一次）。
func (w *Website) ReceiveAftersales(id uint) (*model.OrderAftersales, error) {
	probe, err := w.GetAftersalesById(id)
	if err != nil {
		return nil, err
	}
	// 已完成的售后单幂等返回（例如异步退款通知已把售后单推进为 Done）
	if probe.Status == config.OrderAftersalesStatusDone {
		return probe, nil
	}
	if !aftersalesCanReceive(probe.Status) {
		return nil, errors.New("aftersales is not shipped back yet")
	}

	tx := w.DB.Begin()
	if tx.Error != nil {
		return nil, tx.Error
	}
	rollback := func() {
		if rErr := tx.Rollback().Error; rErr != nil {
			log.Printf("rollback receive aftersales failed: %v", rErr)
		}
	}
	order, err := w.getOrderForUpdateTx(tx, probe.OrderId)
	if err != nil {
		rollback()
		return nil, err
	}
	item, err := w.getAftersalesForUpdateTx(tx, id)
	if err != nil {
		rollback()
		return nil, err
	}
	if item.Status == config.OrderAftersalesStatusDone {
		rollback()
		return item, nil
	}
	if !aftersalesCanReceive(item.Status) {
		rollback()
		return nil, errors.New("aftersales is not shipped back yet")
	}
	if item.Type == config.OrderAftersalesTypeExchange {
		now := time.Now().Unix()
		res := tx.Model(&model.OrderAftersales{}).
			Where(dialect.Q(tx, "`id` = ? AND `status` = ?"), id, config.OrderAftersalesStatusShipped).
			Updates(map[string]interface{}{
				"status":        config.OrderAftersalesStatusDone,
				"finished_time": now,
				"updated_time":  now,
			})
		if res.Error != nil {
			rollback()
			return nil, res.Error
		}
		if res.RowsAffected == 0 {
			rollback()
			return nil, errors.New("aftersales is not shipped back yet")
		}
		if err = tx.Commit().Error; err != nil {
			return nil, err
		}
		item.Status = config.OrderAftersalesStatusDone
		item.FinishedTime = now
		return item, nil
	}
	// S-05：本明细/整单已有成功退款 → 自愈；仅退款进行中（非 Done）才拒绝。
	// 自愈放在整单流判定之前：明细退款全部完成时订单会被置为已退款（9），
	// orderWholeRefundInFlowTx 也会为真，若先判就会把「退款 Done + 售后单已寄回」的历史中间态
	// 永久卡死。
	doneRefund, err := w.detailHasDoneRefundTx(tx, order.OrderId, item.DetailId)
	if err != nil {
		rollback()
		return nil, err
	}
	if doneRefund {
		// 退款已在其它路径结算，但售后单仍停在已寄回（历史两步提交遗留）：幂等推进为 Done
		now := time.Now().Unix()
		res := tx.Model(&model.OrderAftersales{}).
			Where(dialect.Q(tx, "`id` = ? AND `status` = ?"), id, config.OrderAftersalesStatusShipped).
			Updates(map[string]interface{}{
				"status":        config.OrderAftersalesStatusDone,
				"finished_time": now,
				"updated_time":  now,
			})
		if res.Error != nil {
			rollback()
			return nil, res.Error
		}
		if res.RowsAffected == 0 {
			rollback()
			return nil, errors.New("aftersales is not shipped back yet")
		}
		if err = tx.Commit().Error; err != nil {
			return nil, err
		}
		item.Status = config.OrderAftersalesStatusDone
		item.FinishedTime = now
		item.UpdatedTime = now
		return item, nil
	}
	whole, err := w.orderWholeRefundInFlowTx(tx, order.OrderId)
	if err != nil {
		rollback()
		return nil, err
	}
	if whole {
		rollback()
		return nil, errors.New(w.Tr("OrderIsInRefundProcess"))
	}
	// 释放订单/售后行锁后再出金（网关调用在事务外执行）
	if err = tx.Commit().Error; err != nil {
		return nil, err
	}

	settled, refund, err := w.setOrderRefundScoped(order, 1, item.DetailId, true)
	if err != nil {
		// 并发场景：本流程出金/等待期间异步通知可能已结算并把售后单推进为 Done
		if latest, gErr := w.GetAftersalesById(id); gErr == nil && latest.Status == config.OrderAftersalesStatusDone {
			return latest, nil
		}
		return nil, err
	}
	if refund != nil && refund.Status == config.OrderRefundStatusFailed {
		// 网关明确失败：退款单已持久化为 Failed（RefundId 保留供重试），售后单保持已寄回
		return nil, errors.New(w.Tr("RefundFailed"))
	}
	if refund == nil || refund.Status != config.OrderRefundStatusDone {
		// 网关已受理但尚未出结果（异步）：售后单保持已寄回，等通知/重试
		return item, nil
	}

	// 退款已 Done：条件更新售后单为 Done（只允许从已寄回迁移）
	tx2 := w.DB.Begin()
	if tx2.Error != nil {
		return nil, tx2.Error
	}
	now := time.Now().Unix()
	res := tx2.Model(&model.OrderAftersales{}).
		Where(dialect.Q(tx2, "`id` = ? AND `status` = ?"), id, config.OrderAftersalesStatusShipped).
		Updates(map[string]interface{}{
			"status":        config.OrderAftersalesStatusDone,
			"finished_time": now,
			"updated_time":  now,
		})
	if res.Error != nil {
		tx2.Rollback()
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		var latest model.OrderAftersales
		qErr := tx2.Where(dialect.Q(tx2, "`id` = ?"), id).Take(&latest).Error
		tx2.Rollback()
		if qErr != nil {
			return nil, qErr
		}
		if latest.Status == config.OrderAftersalesStatusDone {
			if settled && refund != nil {
				w.sendRefundEmailAfterSettle(order, refund)
			}
			return &latest, nil
		}
		return nil, errors.New("aftersales is not shipped back yet")
	}
	if err = tx2.Commit().Error; err != nil {
		return nil, err
	}
	item.Status = config.OrderAftersalesStatusDone
	item.FinishedTime = now
	if settled && refund != nil {
		w.sendRefundEmailAfterSettle(order, refund)
	}
	return item, nil
}

// CancelAftersales 买家撤销自己的售后申请：仅待审核(0)/已同意待寄回(1)可撤销。
func (w *Website) CancelAftersales(id, userId uint) (*model.OrderAftersales, error) {
	if userId == 0 {
		return nil, errors.New(w.Tr("PleaseLogIn"))
	}
	item, err := w.GetAftersalesById(id)
	if err != nil {
		return nil, errors.New(w.Tr("TheOrderIsNotOperational"))
	}
	if item.UserId != userId {
		return nil, errors.New(w.Tr("TheOrderIsNotOperational"))
	}
	if item.Status != config.OrderAftersalesStatusWaiting && item.Status != config.OrderAftersalesStatusApproved {
		return nil, errors.New(w.Tr("AftersalesCannotCancel"))
	}
	observed := item.Status
	if aftersalesCancelBeforeUpdateHook != nil {
		aftersalesCancelBeforeUpdateHook(id)
	}
	now := time.Now().Unix()
	res := w.DB.Model(&model.OrderAftersales{}).
		Where(dialect.Q(w.DB, "`id` = ? AND `user_id` = ? AND `status` = ?"), id, userId, observed).
		Updates(map[string]interface{}{
			"status":       config.OrderAftersalesStatusCanceled,
			"updated_time": now,
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, errors.New(w.Tr("AftersalesCannotCancel"))
	}
	item.Status = config.OrderAftersalesStatusCanceled
	item.UpdatedTime = now
	return item, nil
}
