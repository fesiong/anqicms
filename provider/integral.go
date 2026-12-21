package provider

import (
	"errors"
	"fmt"
	"log"
	"strings"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
)

// 积分记账哨兵错误：控制器用 errors.Is 映射成对应文案，避免依赖错误字符串。
var (
	ErrIntegralAmountZero     = errors.New("integral amount cannot be zero")
	ErrIntegralRemarkRequired = errors.New("integral remark is required")
	ErrIntegralUserNotFound   = errors.New("integral user not found")
	ErrIntegralInsufficient   = errors.New("insufficient integral")
)

// ChangeUserIntegral 统一积分记账入口。
//
// amount > 0 增加，amount < 0 扣减；余额不足时整笔拒绝，不允许扣成负积分。
// 积分变更与流水写入在同一个事务内完成，任何一步失败都整体回滚。
func (w *Website) ChangeUserIntegral(userId uint, amount int64, logType int, orderId, remark string) (*model.IntegralLog, error) {
	if w == nil || w.DB == nil {
		return nil, errors.New("database is not initialized")
	}
	var logRow *model.IntegralLog
	err := w.DB.Transaction(func(tx *gorm.DB) error {
		var err error
		logRow, err = w.ChangeUserIntegralTx(tx, userId, amount, logType, orderId, remark)
		return err
	})
	if err != nil {
		return nil, err
	}
	return logRow, nil
}

// ChangeUserIntegralTx 在调用方给定的事务内变更积分并写入流水。
//
// 约定：
//   - 不在内部 Begin/Commit，方便与其它写操作（如发券、改订单状态）同生共死；
//   - 用一条条件更新 `integral = integral + ? WHERE id = ? AND integral + ? >= 0`
//     同时完成并发超扣防护与「用户是否存在 / 积分是否足够」的区分；
//   - AfterIntegral 必须在事务内重读当前值，不能用更新前的值推算（并发下不准）。
func (w *Website) ChangeUserIntegralTx(tx *gorm.DB, userId uint, amount int64, logType int, orderId, remark string) (*model.IntegralLog, error) {
	if tx == nil {
		return nil, errors.New("integral transaction is nil")
	}
	if userId == 0 {
		return nil, ErrIntegralUserNotFound
	}
	if amount == 0 {
		return nil, ErrIntegralAmountZero
	}
	remark = strings.TrimSpace(remark)
	if remark == "" {
		return nil, ErrIntegralRemarkRequired
	}

	res := tx.Model(&model.User{}).
		Where("`id` = ? AND `integral` + ? >= 0", userId, amount).
		UpdateColumn("integral", gorm.Expr("`integral` + ?", amount))
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		// 条件更新影响 0 行：要么用户不存在，要么扣减后为负（积分不足）。
		var count int64
		if err := tx.Model(&model.User{}).Where("`id` = ?", userId).Count(&count).Error; err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, ErrIntegralUserNotFound
		}
		return nil, ErrIntegralInsufficient
	}

	// 事务内重读变更后的积分，保证流水 AfterIntegral 与库中最终值一致。
	var afterIntegral int64
	if err := tx.Model(&model.User{}).Where("`id` = ?", userId).Pluck("integral", &afterIntegral).Error; err != nil {
		return nil, err
	}

	logRow := &model.IntegralLog{
		UserId:        userId,
		Integral:      amount,
		AfterIntegral: afterIntegral,
		OrderId:       orderId,
		Type:          logType,
		Remark:        remark,
		Status:        config.IntegralLogStatusNormal,
	}
	if err := tx.Create(logRow).Error; err != nil {
		return nil, err
	}
	return logRow, nil
}

// GetIntegralLogs 分页查询积分流水（id 倒序），支持调用方通过 ops 叠加筛选条件。
//
// current 至少为 1；pageSize 超出 1..100 时回落为 20。
// Count 与 Find 各自从新 builder 开始，避免 Count 的条件/状态污染查询。
func (w *Website) GetIntegralLogs(ops func(tx *gorm.DB) *gorm.DB, current, pageSize int) ([]*model.IntegralLog, int64, error) {
	if w == nil || w.DB == nil {
		return nil, 0, errors.New("database is not initialized")
	}
	if current < 1 {
		current = 1
	}
	if pageSize < 1 || pageSize > 100 {
		pageSize = 20
	}

	var total int64
	countTx := w.DB.Model(&model.IntegralLog{})
	if ops != nil {
		countTx = ops(countTx)
	}
	if err := countTx.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	logs := make([]*model.IntegralLog, 0)
	findTx := w.DB.Model(&model.IntegralLog{})
	if ops != nil {
		findTx = ops(findTx)
	}
	if err := findTx.Order("`id` desc").
		Limit(pageSize).
		Offset((current - 1) * pageSize).
		Find(&logs).Error; err != nil {
		return nil, 0, err
	}

	if len(logs) > 0 {
		userIds := make([]uint, 0, len(logs))
		seen := make(map[uint]struct{}, len(logs))
		for _, row := range logs {
			if row.UserId == 0 {
				continue
			}
			if _, ok := seen[row.UserId]; ok {
				continue
			}
			seen[row.UserId] = struct{}{}
			userIds = append(userIds, row.UserId)
		}
		if len(userIds) > 0 {
			var users []*model.User
			// 用户被移入回收站后流水仍要保留可查：这里不按 recycled_at 过滤，
			// 以便回收站里的用户也能补出用户名用于对账（查不到的用户保持空 UserName）。
			if err := w.DB.Model(&model.User{}).
				Select("`id`, `user_name`").
				Where("`id` IN ?", userIds).
				Find(&users).Error; err != nil {
				return nil, 0, err
			}
			names := make(map[uint]string, len(users))
			for _, u := range users {
				names[u.Id] = u.UserName
			}
			for _, row := range logs {
				if name, ok := names[row.UserId]; ok {
					row.UserName = name
				}
			}
		}
	}

	return logs, total, nil
}

// registerIntegralMarker 注册赠送积分流水的去重标记（写入 integral_logs.order_id）。
func registerIntegralMarker(userId uint) string {
	return fmt.Sprintf("register:%d", userId)
}

// grantRegisterIntegral 为新注册用户发放注册赠送积分（P1-6）。
//
// 幂等：在事务内先锁住用户行，再按 (user_id, type=注册赠送, order_id=注册标记)
// 检查是否已发过，重复调用不会重复发放；配置 <= 0 或账号被禁用时跳过。
// 发放失败只记日志，不影响用户注册本身成功（积分是附加奖励）。
func (w *Website) grantRegisterIntegral(user *model.User) {
	if user == nil || user.Id == 0 || w.PluginUser == nil || w.PluginUser.RegisterIntegral <= 0 {
		return
	}
	if user.Status < 0 {
		// 被禁止/封禁的账号不赠送
		return
	}
	amount := w.PluginUser.RegisterIntegral
	marker := registerIntegralMarker(user.Id)
	err := w.DB.Transaction(func(tx *gorm.DB) error {
		// 锁住该用户行，串行化同一用户的并发补发检查。
		var lockedId uint
		if err := tx.Raw("SELECT `id` FROM `users` WHERE `id` = ? FOR UPDATE", user.Id).Scan(&lockedId).Error; err != nil {
			return err
		}
		if lockedId == 0 {
			return nil
		}
		var count int64
		if err := tx.Model(&model.IntegralLog{}).
			Where("`user_id` = ? AND `type` = ? AND `order_id` = ?", user.Id, config.IntegralLogTypeRegister, marker).
			Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return nil
		}
		_, err := w.ChangeUserIntegralTx(tx, user.Id, amount, config.IntegralLogTypeRegister, marker, w.Tr("RegisterGiftIntegral"))
		return err
	})
	if err != nil {
		log.Printf("发放注册赠送积分失败（user_id=%d）：%v", user.Id, err)
	}
}
