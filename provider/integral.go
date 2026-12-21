package provider

import (
	"errors"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"log"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 积分记账哨兵错误：控制器用 errors.Is 映射成对应文案，避免依赖错误字符串。
var (
	ErrIntegralAmountZero     = errors.New("integral amount cannot be zero")
	ErrIntegralRemarkRequired = errors.New("integral remark is required")
	ErrIntegralUserNotFound   = errors.New("integral user not found")
	ErrIntegralInsufficient   = errors.New("insufficient integral")
	ErrIntegralLimitExceeded  = errors.New("integral limit exceeded")
	ErrIntegralFreezeExceeded = errors.New("integral freeze exceeded")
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
//   - 负向扣减用一条条件更新 `integral = integral + ? WHERE id = ? AND integral - frozen_integral + ? >= 0`
//     同时完成并发超扣防护（冻结部分不可消费）与「用户是否存在 / 积分是否足够」的区分；
//   - 正向增加在配置了积分上限（IntegralMax > 0）且非充值来源时追加
//     `AND integral + ? <= ?` 原子防超限；充值订单到账不受上限约束；
//   - AfterIntegral / AfterFrozenIntegral 必须在事务内重读当前值，不能用更新前的值推算（并发下不准）。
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

	// 积分上限：只限制非充值来源的正数增加（后台调整、注册赠送、订单奖励、系统赠送等）。
	// 积分充值订单到账（Charge）不受上限约束：用户付了钱必须按实到账。
	var maxIntegral int64
	if amount > 0 && logType != config.IntegralLogTypeCharge && w.PluginUser != nil {
		maxIntegral = w.PluginUser.IntegralMax
	}

	var res *gorm.DB
	if amount > 0 {
		if maxIntegral > 0 {
			res = tx.Model(&model.User{}).
				Where(dialect.Q(tx, "`id` = ? AND `integral` + ? <= ?"), userId, amount, maxIntegral).
				UpdateColumn("integral", gorm.Expr(dialect.Q(tx, "`integral` + ?"), amount))
		} else {
			res = tx.Model(&model.User{}).
				Where(dialect.Q(tx, "`id` = ?"), userId).
				UpdateColumn("integral", gorm.Expr(dialect.Q(tx, "`integral` + ?"), amount))
		}
	} else {
		res = tx.Model(&model.User{}).
			Where(dialect.Q(tx, "`id` = ? AND `integral` - `frozen_integral` + ? >= 0"), userId, amount).
			UpdateColumn("integral", gorm.Expr(dialect.Q(tx, "`integral` + ?"), amount))
	}
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		// 条件更新影响 0 行：要么用户不存在，要么扣减后为负（积分不足），
		// 要么正向增加会超过积分上限。
		var count int64
		if err := tx.Model(&model.User{}).Where(dialect.Q(tx, "`id` = ?"), userId).Count(&count).Error; err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, ErrIntegralUserNotFound
		}
		if amount > 0 && maxIntegral > 0 {
			return nil, ErrIntegralLimitExceeded
		}
		return nil, ErrIntegralInsufficient
	}

	// 事务内重读变更后的积分与冻结积分，保证流水 AfterIntegral / AfterFrozenIntegral 与库中最终值一致。
	var afterIntegral, afterFrozen int64
	if err := tx.Model(&model.User{}).
		Select(dialect.Q(tx, "`integral`, `frozen_integral`")).
		Where(dialect.Q(tx, "`id` = ?"), userId).
		Row().Scan(&afterIntegral, &afterFrozen); err != nil {
		return nil, err
	}

	logRow := &model.IntegralLog{
		UserId:              userId,
		Integral:            amount,
		AfterIntegral:       afterIntegral,
		FrozenIntegral:      0,
		AfterFrozenIntegral: afterFrozen,
		OrderId:             orderId,
		Type:                logType,
		Remark:              remark,
		Status:              config.IntegralLogStatusNormal,
	}
	if err := tx.Create(logRow).Error; err != nil {
		return nil, err
	}
	return logRow, nil
}

// SaveUserWithoutIntegral 保存用户资料时跳过积分资产列。
//
// 积分/冻结积分只能由 ChangeUserIntegralTx、FreezeUserIntegralTx 等记账入口
// 通过条件更新修改。改密、第三方登录、订单完成等流程手里的 user 可能是请求开始
// 或外部调用前读出的旧快照；直接整行 Save 会把并发记账结果覆盖回旧值。
// 新建用户时省略这两列也会走数据库 DEFAULT 0。
func SaveUserWithoutIntegral(tx *gorm.DB, user *model.User) *gorm.DB {
	return tx.Omit("integral", "frozen_integral").Save(user)
}

// FreezeUserIntegral 冻结/解冻用户积分。
//
// amount > 0 冻结（可用积分转入冻结），amount < 0 解冻（冻结积分转回可用）。
// 冻结与解冻都不改变用户总积分，只改变 users.frozen_integral；与流水写入在同一事务内完成。
func (w *Website) FreezeUserIntegral(userId uint, amount int64, remark string) (*model.IntegralLog, error) {
	if w == nil || w.DB == nil {
		return nil, errors.New("database is not initialized")
	}
	var logRow *model.IntegralLog
	err := w.DB.Transaction(func(tx *gorm.DB) error {
		var err error
		logRow, err = w.FreezeUserIntegralTx(tx, userId, amount, remark)
		return err
	})
	if err != nil {
		return nil, err
	}
	return logRow, nil
}

// FreezeUserIntegralTx 在调用方给定的事务内冻结/解冻积分并写入流水。
//
// 约定：
//   - amount > 0 冻结：条件更新 `frozen_integral = frozen_integral + ? WHERE id = ? AND integral - frozen_integral >= ?`，
//     只能冻结可用积分（integral - frozen_integral）；
//   - amount < 0 解冻（delta = -amount）：条件更新 `frozen_integral = frozen_integral - ? WHERE id = ? AND frozen_integral >= ?`，
//     不能解冻超过当前冻结的部分；
//   - 条件更新影响 0 行时区分「用户不存在」与「超出可冻结/可解冻积分」（ErrIntegralFreezeExceeded）；
//   - 流水 Integral=0（总积分不变）、FrozenIntegral=amount（冻结变动值）、AfterIntegral=当前总积分、
//     AfterFrozenIntegral=变动后冻结积分，Type 为冻结(12)/解冻(13)。
func (w *Website) FreezeUserIntegralTx(tx *gorm.DB, userId uint, amount int64, remark string) (*model.IntegralLog, error) {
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

	var res *gorm.DB
	if amount > 0 {
		res = tx.Model(&model.User{}).
			Where(dialect.Q(tx, "`id` = ? AND `integral` - `frozen_integral` >= ?"), userId, amount).
			UpdateColumn("frozen_integral", gorm.Expr(dialect.Q(tx, "`frozen_integral` + ?"), amount))
	} else {
		delta := -amount
		res = tx.Model(&model.User{}).
			Where(dialect.Q(tx, "`id` = ? AND `frozen_integral` >= ?"), userId, delta).
			UpdateColumn("frozen_integral", gorm.Expr(dialect.Q(tx, "`frozen_integral` - ?"), delta))
	}
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		var count int64
		if err := tx.Model(&model.User{}).Where(dialect.Q(tx, "`id` = ?"), userId).Count(&count).Error; err != nil {
			return nil, err
		}
		if count == 0 {
			return nil, ErrIntegralUserNotFound
		}
		return nil, ErrIntegralFreezeExceeded
	}

	// 事务内重读当前总积分与冻结积分，流水记录库中最终值。
	var afterIntegral, afterFrozen int64
	if err := tx.Model(&model.User{}).
		Select(dialect.Q(tx, "`integral`, `frozen_integral`")).
		Where(dialect.Q(tx, "`id` = ?"), userId).
		Row().Scan(&afterIntegral, &afterFrozen); err != nil {
		return nil, err
	}

	logType := config.IntegralLogTypeFreeze
	if amount < 0 {
		logType = config.IntegralLogTypeUnfreeze
	}
	logRow := &model.IntegralLog{
		UserId:              userId,
		Integral:            0,
		AfterIntegral:       afterIntegral,
		FrozenIntegral:      amount,
		AfterFrozenIntegral: afterFrozen,
		OrderId:             "",
		Type:                logType,
		Remark:              remark,
		Status:              config.IntegralLogStatusNormal,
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
	if err := findTx.Order(dialect.Q(findTx, "`id` desc")).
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
				Select(dialect.Q(w.DB, "`id`, `user_name`")).
				Where(dialect.Q(w.DB, "`id` IN ?"), userIds).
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

// IntegralLogExportBatchSize 导出积分流水时每批查询的条数。
const IntegralLogExportBatchSize = 1000

// integralLogExportBatchSize 实际使用的批次大小，使用变量便于测试覆盖多批游标行为。
var integralLogExportBatchSize = IntegralLogExportBatchSize

// integralLogExportMaxRows 导出积分流水的最大行数上限，防止一次性导出把内存撑爆。
// 使用变量而非常量，便于测试覆盖截断行为。
var integralLogExportMaxRows = 10000

// integralLogTypeName 返回积分流水类型的本地化名称，未知类型回退为数字文本。
func (w *Website) integralLogTypeName(logType int) string {
	switch logType {
	case config.IntegralLogTypeCharge:
		return w.Tr("IntegralRechargeGrant")
	case config.IntegralLogTypeSystem:
		return w.Tr("IntegralLogTypeSystem")
	case config.IntegralLogTypeRegister:
		return w.Tr("RegisterGiftIntegral")
	case config.IntegralLogTypeOrderReward:
		return w.Tr("OrderCompletionReward")
	case config.IntegralLogTypeRefund:
		return w.Tr("IntegralLogTypeRefund")
	case config.IntegralLogTypeAdminAdjust:
		return w.Tr("IntegralLogTypeAdminAdjust")
	case config.IntegralLogTypeExchange:
		return w.Tr("IntegralLogTypeExchange")
	case config.IntegralLogTypeFreeze:
		return w.Tr("IntegralLogTypeFreeze")
	case config.IntegralLogTypeUnfreeze:
		return w.Tr("IntegralLogTypeUnfreeze")
	case config.IntegralLogTypeExpire:
		return w.Tr("IntegralLogTypeExpire")
	default:
		return strconv.Itoa(logType)
	}
}

// ExportIntegralLogs 按筛选条件导出用户积分流水。
//
// 筛选条件与 GetIntegralLogs / 后台列表一致：user_id、type、order_id、created_time 闭区间。
// 结果按 id 升序分批读取（每批 IntegralLogExportBatchSize 条，用 id > lastId 游标推进），
// 最多导出 integralLogExportMaxRows 行；用户名批量补齐，用户不存在时回退为用户 ID 文本。
func (w *Website) ExportIntegralLogs(req *request.IntegralLogExportRequest) (header []string, content [][]interface{}) {
	header = []string{
		w.Tr("Time"),
		w.Tr("IntegralLogUserId"),
		w.Tr("UserName"),
		w.Tr("IntegralLogIntegral"),
		w.Tr("IntegralLogAfterIntegral"),
		w.Tr("IntegralLogType"),
		w.Tr("OrderId"),
		w.Tr("IntegralLogRemark"),
	}
	content = make([][]interface{}, 0)
	if w == nil || w.DB == nil || req == nil {
		return header, content
	}

	applyFilters := func(tx *gorm.DB) *gorm.DB {
		if req.UserId > 0 {
			tx = tx.Where(dialect.Q(tx, "`user_id` = ?"), req.UserId)
		}
		if req.Type > 0 {
			tx = tx.Where(dialect.Q(tx, "`type` = ?"), req.Type)
		}
		if req.OrderId != "" {
			tx = tx.Where(dialect.Q(tx, "`order_id` = ?"), req.OrderId)
		}
		if req.StartTime > 0 {
			tx = tx.Where(dialect.Q(tx, "`created_time` >= ?"), req.StartTime)
		}
		if req.EndTime > 0 {
			tx = tx.Where(dialect.Q(tx, "`created_time` <= ?"), req.EndTime)
		}
		return tx
	}

	var lastId uint
	for len(content) < integralLogExportMaxRows {
		var logs []*model.IntegralLog
		tx := w.DB.Model(&model.IntegralLog{})
		tx = applyFilters(tx)
		if err := tx.Where(dialect.Q(tx, "`id` > ?"), lastId).
			Order(dialect.Q(tx, "`id` asc")).
			Limit(integralLogExportBatchSize).
			Find(&logs).Error; err != nil {
			break
		}
		if len(logs) == 0 {
			break
		}
		lastId = logs[len(logs)-1].Id

		// 批量补用户名；回收站用户也要能补出来，查不到时回退为用户 ID 文本。
		names := make(map[uint]string, len(logs))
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
			if err := w.DB.Model(&model.User{}).
				Select(dialect.Q(w.DB, "`id`, `user_name`")).
				Where(dialect.Q(w.DB, "`id` IN ?"), userIds).
				Find(&users).Error; err == nil {
				for _, u := range users {
					names[u.Id] = u.UserName
				}
			}
		}

		for _, row := range logs {
			if len(content) >= integralLogExportMaxRows {
				break
			}
			userName := names[row.UserId]
			if userName == "" {
				userName = strconv.FormatUint(uint64(row.UserId), 10)
			}
			content = append(content, []interface{}{
				time.Unix(row.CreatedTime, 0).Format("2006-01-02 15:04:05"),
				row.UserId,
				userName,
				row.Integral,
				row.AfterIntegral,
				w.integralLogTypeName(row.Type),
				row.OrderId,
				row.Remark,
			})
		}
		if len(logs) < integralLogExportBatchSize {
			break
		}
	}
	return header, content
}

// integralExpireBatchSize 积分过期清理每批扫描的用户数。
const integralExpireBatchSize = 200

// ExpireUserIntegrals 按站点配置的积分有效期清理过期积分，返回本次实际清零的用户数。
//
// 语义：自最近一次正数流水（获得积分）起算，超过 IntegralExpireDays 天未再获得积分，
// 则未使用积分（可用积分 = integral - frozen_integral）过期清零；冻结部分不参与过期。
// 没有任何正数流水的用户（如历史迁移积分）不自动过期，避免误清历史余额。
// 单用户失败只记日志并继续处理其它用户，最后返回计数与首个错误。
func (w *Website) ExpireUserIntegrals(now int64) (int, error) {
	if w == nil || w.DB == nil {
		return 0, nil
	}
	if w.PluginUser == nil || w.PluginUser.IntegralExpireDays <= 0 {
		return 0, nil
	}
	cutoff := now - w.PluginUser.IntegralExpireDays*86400
	expired := 0
	var firstErr error
	var lastId uint
	for {
		var userIds []uint
		if err := w.DB.Model(&model.User{}).
			Where(dialect.Q(w.DB, "`id` > ? AND `integral` - `frozen_integral` > 0"), lastId).
			Order(dialect.Q(w.DB, "`id` asc")).
			Limit(integralExpireBatchSize).
			Pluck("id", &userIds).Error; err != nil {
			if firstErr == nil {
				firstErr = err
			}
			break
		}
		if len(userIds) == 0 {
			break
		}
		lastId = userIds[len(userIds)-1]
		for _, userId := range userIds {
			did, err := w.expireUserIntegral(userId, cutoff)
			if err != nil {
				log.Printf("积分过期清理失败（user_id=%d）：%v", userId, err)
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			if did {
				expired++
			}
		}
		if len(userIds) < integralExpireBatchSize {
			break
		}
	}
	return expired, firstErr
}

// expireUserIntegral 在独立事务内检查并清零单个用户的过期可用积分。
//
// 返回 true 表示确实执行了清零（写入了过期流水）。
// 事务内用 SELECT ... FOR UPDATE 锁住用户行，避免与并发积分变动/冻结交叉。
func (w *Website) expireUserIntegral(userId uint, cutoff int64) (bool, error) {
	did := false
	err := w.DB.Transaction(func(tx *gorm.DB) error {
		var user model.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select(dialect.Q(tx, "`id`, `integral`, `frozen_integral`")).
			Where(dialect.Q(tx, "`id` = ?"), userId).
			Take(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		available := user.Integral - user.FrozenIntegral
		if available <= 0 {
			return nil
		}
		var lastTime int64
		if err := tx.Raw(
			dialect.Q(tx, "SELECT COALESCE(MAX(`created_time`), 0) FROM `integral_logs` WHERE `user_id` = ? AND `integral` > 0"), userId).
			Scan(&lastTime).Error; err != nil {
			return err
		}
		// 无正数流水（如历史迁移积分）不自动过期；最近一次获得积分未超过有效期也不处理。
		if lastTime == 0 || lastTime > cutoff {
			return nil
		}
		// 只清零可用部分：冻结部分保留（例如 integral=100 frozen=40 → 扣 -60 后 40/40）。
		if _, err := w.ChangeUserIntegralTx(tx, userId, -available, config.IntegralLogTypeExpire, "", w.Tr("IntegralExpired")); err != nil {
			return err
		}
		did = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return did, nil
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
		if err := tx.Raw(dialect.Q(tx, "SELECT `id` FROM `users` WHERE `id` = ? FOR UPDATE"), user.Id).Scan(&lockedId).Error; err != nil {
			return err
		}
		if lockedId == 0 {
			return nil
		}
		var count int64
		if err := tx.Model(&model.IntegralLog{}).
			Where(dialect.Q(tx, "`user_id` = ? AND `type` = ? AND `order_id` = ?"), user.Id, config.IntegralLogTypeRegister, marker).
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
