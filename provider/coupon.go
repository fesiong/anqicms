package provider

import (
	"errors"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"strconv"
	"time"

	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/request"
)

// 积分兑换券（type=6）相关的哨兵错误：控制器用 errors.Is 区分文案，不依赖错误字符串。
var (
	ErrCouponIntegralBulkForbidden = errors.New("积分兑换券不支持后台批量生成，需由用户使用积分兑换")
	ErrCouponDisabled              = errors.New("优惠券已停用")
	ErrCouponNotStarted            = errors.New("优惠券尚未开始兑换")
	ErrCouponExpired               = errors.New("优惠券已过期")
	ErrCouponIntegralInvalid       = errors.New("优惠券兑换所需积分配置无效")
	ErrCouponAlreadyOwned          = errors.New("您已拥有未使用的该优惠券")
)

// GetUserUnusedCouponCode 查询指定用户在某张券下未使用的券码（只读，不扣分不发券）。
//
// 供结算/校验/下单等读路径复用用户已经用积分兑换好的券码：积分兑换券的扣分
// 只发生在用户主动兑换（MakeCouponCode）时，查询类端点不得隐式扣分。
// 查不到时返回 gorm.ErrRecordNotFound。
func (w *Website) GetUserUnusedCouponCode(couponId, userId int64) (*model.CouponCode, error) {
	var couponCode model.CouponCode
	err := w.DB.Where(dialect.Q(w.DB, "`coupon_id` = ? AND `user_id` = ? AND `status` = ?"), couponId, userId, config.CouponStatusUnused).
		Order(dialect.Q(w.DB, "`id` desc")).
		First(&couponCode).Error
	if err != nil {
		return nil, err
	}
	if coupon, err := w.GetCouponById(couponId); err == nil && coupon != nil {
		couponCode.Description = coupon.Description
		couponCode.Type = coupon.Type
		couponCode.Coupon = coupon
	}
	return &couponCode, nil
}

func (w *Website) GetCoupons(ops func(tx *gorm.DB) *gorm.DB, order string, page, pageSize int) ([]*model.Coupon, int64) {
	var coupons []*model.Coupon
	var total int64
	offset := (page - 1) * pageSize
	tx := w.DB.Model(&model.Coupon{})
	if ops != nil {
		tx = ops(tx)
	}

	tx.Count(&total)

	tx.Order("id desc").Limit(pageSize).Offset(offset).Find(&coupons)

	return coupons, total
}

func (w *Website) GetCouponById(id int64) (*model.Coupon, error) {
	var coupon model.Coupon
	err := w.DB.Where("id = ?", id).First(&coupon).Error
	if err != nil {
		return nil, err
	}
	return &coupon, nil
}

// SaveCoupon 新建或更新优惠券。
//
// 语义（2026-10-29 指针化）：请求里除 Id 外都是指针。
//   - nil + !UpdateAll（PATCH，AI/MCP 默认）→ 不碰库里原值；
//   - nil + UpdateAll（后台表单全量提交）→ 写零值（表单里没出现 = 用户清空了它）；
//   - 非 nil → 一律写入，包含 0。
//
// 为什么必须区分：优惠券的 0 全是有效业务值 —— status=0 停用、expire=0 跟随
// 固定起止时间、need_money=0 无门槛、need_integral=0 免费兑换、range_type=0
// 全站可用、max_money=0 不封顶。用 `req.X > 0` 判断「要不要写」会让这些值
// 永远写不进去；而逐字段无条件赋值会让「改个标题」把面额清零 —— 面额清零的
// 券仍挂着已发出的券码，核销时按 0 元抵扣，事后无法从券码侧补回。
func (w *Website) SaveCoupon(req *request.CouponRequest) error {
	var coupon model.Coupon
	newPost := false
	if req.Id > 0 {
		if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), req.Id).First(&coupon).Error; err != nil {
			return err
		}
	} else {
		coupon = model.Coupon{}
		newPost = true
	}

	if newPost {
		// 新建的券默认启用。未传 status 时落到 0 会造出一张「建好了但领不到」
		// 的券：领券接口按 status=1 过滤，后台列表却显示它存在。
		coupon.Status = 1
	}

	force := req.UpdateAll
	library.Assign(&coupon.Money, req.Money, force)
	library.Assign(&coupon.StartTime, req.StartTime, force)
	library.Assign(&coupon.EndTime, req.EndTime, force)
	library.Assign(&coupon.Title, req.Title, force)
	library.Assign(&coupon.Description, req.Description, force)
	library.Assign(&coupon.Expire, req.Expire, force)
	library.Assign(&coupon.Status, req.Status, force)
	library.Assign(&coupon.Type, req.Type, force)
	library.Assign(&coupon.MaxMoney, req.MaxMoney, force)
	library.Assign(&coupon.MoneyType, req.MoneyType, force)
	library.Assign(&coupon.NeedIntegral, req.NeedIntegral, force)
	library.Assign(&coupon.NeedMoney, req.NeedMoney, force)
	library.Assign(&coupon.RangeType, req.RangeType, force)

	return w.DB.Save(&coupon).Error
}

func (w *Website) DeleteCoupon(couponId int64) error {
	var coupon model.Coupon
	err := w.DB.Where("id = ?", couponId).Take(&coupon).Error
	if err != nil {
		return err
	}
	// 删除code
	w.DB.Where("coupon_id = ?", couponId).Delete(&model.CouponCode{})

	return w.DB.Delete(&coupon).Error
}

func (w *Website) DeleteCouponCode(codeIds []int64) error {
	// 一张都没删掉说明这些券码都不存在，不能回"删除成功"。
	res := w.DB.Where("id IN (?)", codeIds).Delete(&model.CouponCode{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}
	return nil
}

// SaveCouponCode 修改一张已存在的券码。
//
// 只有 PATCH 语义：券码没有 GET 详情端点，后台也就没有「全量编辑表单」，
// 人工能做的只有「绑定会员 / 改面额 / 改有效期 / 标记失效」这几种局部动作。
// 因此 nil 一律表示「不碰」，0 一律表示「显式写成 0」——
// 0 元券码与 status=0（失效）都是合法状态，不能被 `> 0` 守卫挡在门外。
func (w *Website) SaveCouponCode(req *request.CouponCodeRequest) error {
	var couponCode model.CouponCode
	err := w.DB.Where("id = ?", req.Id).Take(&couponCode).Error
	if err != nil {
		return err
	}
	if req.UserId != nil {
		couponCode.UserId = *req.UserId
	}
	if req.Code != "" {
		couponCode.Code = req.Code
	}
	if couponCode.GetTime == 0 {
		couponCode.GetTime = time.Now().Unix()
		_ = w.ShopCountLog.Write(&request.LogStatisticRequest{Action: request.LogActionOrder, Type: request.LogTypeCouponGet, Id: couponCode.Id})
	}
	if req.Money != nil {
		couponCode.Money = *req.Money
	}
	if req.StartTime != nil {
		couponCode.StartTime = *req.StartTime
	}
	if req.EndTime != nil {
		couponCode.EndTime = *req.EndTime
	}
	if req.Status != nil {
		couponCode.Status = *req.Status
	}

	return w.DB.Save(&couponCode).Error
}

func (w *Website) GetCouponCodes(ops func(tx *gorm.DB) *gorm.DB, order string, page, pageSize int) ([]*model.CouponCode, int64) {
	var couponCodes []*model.CouponCode
	var total int64
	offset := (page - 1) * pageSize
	tx := w.DB.Model(&model.CouponCode{})
	if ops != nil {
		tx = ops(tx)
	}

	tx.Count(&total)
	tx.Order(dialect.RandOrder(tx, order)).Limit(pageSize).Offset(offset).Find(&couponCodes)
	var userIds []uint
	for i := range couponCodes {
		userIds = append(userIds, uint(couponCodes[i].UserId))
	}
	users := w.GetUsersInfoByIds(userIds)
	for i := range couponCodes {
		for u := range users {
			if uint(couponCodes[i].UserId) == users[u].Id {
				couponCodes[i].UserName = users[u].UserName
				break
			}
		}
	}
	var couponIds []int64
	for i := range couponCodes {
		couponIds = append(couponIds, couponCodes[i].CouponId)
	}
	var coupons []model.Coupon
	w.DB.Where("id in (?)", couponIds).Find(&coupons)
	for i := range couponCodes {
		for c := range coupons {
			if couponCodes[i].CouponId == coupons[c].Id {
				couponCodes[i].Title = coupons[c].Title
				couponCodes[i].Description = coupons[c].Description
				couponCodes[i].Type = coupons[c].Type
				couponCodes[i].Coupon = &coupons[c]
				break
			}
		}
	}

	return couponCodes, total
}

// couponCodeRand 生成券码。券码被猜中就能白拿钱，必须走 crypto/rand；
// 抽成变量是为了能在测试里注入熵源失败，验证失败会中止整批而不是降级。
var couponCodeRand = func() (string, error) {
	return library.CryptoRandHex(16)
}

// createCouponCodes 逐张生成券码并交给 create 落库，共 count 张。
// base 是模板（券 ID、状态、有效期等），每张单独生成 Code。
//
// 抽成函数注入 create 是为了能在不起数据库的情况下验证「某一张插入失败时怎么处理」。
// 任一张失败立即返回错误 —— 一张都没写进去却返回 nil，后台会拿到成功回执、
// 列表却是空的，且没有任何线索可查（2026-10-27 修复）。
func createCouponCodes(base model.CouponCode, coupon *model.Coupon, count int, create func(code *model.CouponCode) error) error {
	for i := 0; i < count; i++ {
		item := base
		item.Id = 0
		item.Money = coupon.GetMoney()
		code, err := couponCodeRand()
		if err != nil {
			return fmt.Errorf("生成第 %d/%d 张券码失败：%w", i+1, count, err)
		}
		item.Code = code
		if err := create(&item); err != nil {
			return fmt.Errorf("生成第 %d/%d 张券码失败：%w", i+1, count, err)
		}
	}

	return nil
}

func (w *Website) MakeCouponCode(couponId, userId int64, count int) (*model.CouponCode, error) {
	if couponId == 0 {
		return nil, errors.New("invalid coupon id")
	}
	// count <= 0 时一张都不会生成，若直接返回 nil 又等于报了一次成功。
	if count < 1 {
		count = 1
	}
	coupon, err := w.GetCouponById(couponId)
	if err != nil {
		return nil, err
	}
	// 积分兑换券必须先于「userId==0 批量生成」分支判断：批量生成不扣积分、也不绑定用户，
	// 与「用积分兑换」的语义冲突，必须直接拒绝而不是生成一批免费券码。
	// 指定用户时走积分兑换（扣分 + 发券同事务）。
	if coupon.Type == config.CouponTypeIntegral {
		if userId == 0 {
			return nil, ErrCouponIntegralBulkForbidden
		}
		return w.exchangeCouponWithIntegral(coupon, userId)
	}
	if userId == 0 {
		// 生成多张未使用的优惠券
		couponCode := model.CouponCode{
			CouponId: coupon.Id,
			//Code:        ,
			StartTime: time.Now().Unix(),
			EndTime:   time.Now().AddDate(0, 0, int(coupon.Expire)).Unix(),
			UserId:    userId,
			GetTime:   0,
			UseTime:   0,
			Status:    0,
			//Money:     coupon.GetMoney(),
			MoneyType: coupon.MoneyType,
			MaxMoney:  coupon.MaxMoney,
		}
		// 整批要么全部落库、要么一张不留：半批孤儿码会让管理员重试时重复发放，
		// 而「回了成功、列表却是空的」更是无迹可查。
		tx := w.DB.Begin()
		err = createCouponCodes(couponCode, coupon, count, func(code *model.CouponCode) error {
			return tx.Create(code).Error
		})
		if err != nil {
			tx.Rollback()
			return nil, err
		}
		if err = tx.Commit().Error; err != nil {
			return nil, err
		}

		return nil, nil
	}
	// 生成指定用户的优惠码
	if coupon.Type == config.CouponTypeRegister || coupon.Type == config.CouponTypeLimit {
		// 先检查是否已经生成过了
		var couponCode model.CouponCode
		w.DB.Where("coupon_id = ? and user_id = ?", coupon.Id, userId).Last(&couponCode)
		// 注册 和限制数量优惠券，只能领取1次。
		if couponCode.Id > 0 {
			return nil, errors.New("您已经领取过该优惠券了。")
		}
		code, err := couponCodeRand()
		if err != nil {
			return nil, fmt.Errorf("生成券码失败：%w", err)
		}
		// 开始生成优惠券
		couponCode = model.CouponCode{
			CouponId:  coupon.Id,
			Code:      code,
			StartTime: time.Now().Unix(),
			EndTime:   time.Now().AddDate(0, 0, int(coupon.Expire)).Unix(),
			UserId:    userId,
			GetTime:   time.Now().Unix(),
			UseTime:   0,
			Status:    0,
			Money:     coupon.GetMoney(),
			MoneyType: coupon.MoneyType,
			MaxMoney:  coupon.MaxMoney,
		}
		// 落库失败必须上报：否则下面会把一个从没写进库的券码当成领取成功返回，
		// 用户拿到的码在核销时必然查不到（2026-10-27 修复）。
		if err = w.DB.Create(&couponCode).Error; err != nil {
			return nil, err
		}

		couponCode.Description = coupon.Description
		couponCode.Type = coupon.Type
		couponCode.Coupon = coupon
		_ = w.ShopCountLog.Write(&request.LogStatisticRequest{Action: request.LogActionOrder, Type: request.LogTypeCouponGet, Id: couponCode.Id})
		return &couponCode, nil
	} else if coupon.Type == config.CouponTypeBuy || coupon.Type == config.CouponTypeFree || coupon.Type == config.CouponTypePromotion {
		//该接口和自由规则接口一样,只能拥有一张未使用的，使用了还可以继续领取。
		// 先检查是否已经生成过了
		var couponCode model.CouponCode
		w.DB.Where("coupon_id = ? and user_id = ? and status = ?", coupon.Id, userId, config.CouponStatusUnused).Last(&couponCode)
		if couponCode.Id > 0 {
			return &couponCode, errors.New("已领取优惠券")
		}
		code, err := couponCodeRand()
		if err != nil {
			return nil, fmt.Errorf("生成券码失败：%w", err)
		}
		// 开始生成优惠券
		couponCode = model.CouponCode{
			CouponId:  coupon.Id,
			Code:      code,
			StartTime: time.Now().Unix(),
			EndTime:   time.Now().AddDate(0, 0, int(coupon.Expire)).Unix(),
			UserId:    userId,
			GetTime:   time.Now().Unix(),
			UseTime:   0,
			Status:    0,
			Money:     coupon.GetMoney(),
			MoneyType: coupon.MoneyType,
			MaxMoney:  coupon.MaxMoney,
		}
		// 落库失败必须上报：否则下面会把一个从没写进库的券码当成领取成功返回，
		// 用户拿到的码在核销时必然查不到（2026-10-27 修复）。
		if err = w.DB.Create(&couponCode).Error; err != nil {
			return nil, err
		}
		_ = w.ShopCountLog.Write(&request.LogStatisticRequest{Action: request.LogActionOrder, Type: request.LogTypeCouponGet, Id: couponCode.Id})

		couponCode.Description = coupon.Description
		couponCode.Type = coupon.Type
		couponCode.Coupon = coupon
		return &couponCode, nil
	} else if coupon.Type == config.CouponTypeActivity {
		// 活动
		code, err := couponCodeRand()
		if err != nil {
			return nil, fmt.Errorf("生成券码失败：%w", err)
		}
		couponCode := model.CouponCode{
			CouponId:  coupon.Id,
			Code:      code,
			StartTime: time.Now().Unix(),
			EndTime:   time.Now().AddDate(0, 0, int(coupon.Expire)).Unix(),
			UserId:    userId,
			GetTime:   time.Now().Unix(),
			UseTime:   0,
			Status:    0,
			Money:     coupon.GetMoney(),
			MoneyType: coupon.MoneyType,
			MaxMoney:  coupon.MaxMoney,
		}
		// 落库失败必须上报：否则下面会把一个从没写进库的券码当成领取成功返回，
		// 用户拿到的码在核销时必然查不到（2026-10-27 修复）。
		if err = w.DB.Create(&couponCode).Error; err != nil {
			return nil, err
		}
		_ = w.ShopCountLog.Write(&request.LogStatisticRequest{Action: request.LogActionOrder, Type: request.LogTypeCouponGet, Id: couponCode.Id})

		couponCode.Description = coupon.Description
		couponCode.Type = coupon.Type
		couponCode.Coupon = coupon
		return &couponCode, nil
	}

	// 兜底不再静默返回 nil, nil：调用方会把「无券码」当假成功（接口回 code=0 却什么都没发）。
	return nil, fmt.Errorf("unsupported coupon type: %d", coupon.Type)
}

// exchangeCouponWithIntegral 用积分兑换一张优惠券（type=6）。
//
// 流程：先校验券状态与时间窗 → 先生成随机券码（熵源失败直接中止，不进入事务、
// 不扣任何积分）→ 单事务内依次加用户行锁、检查是否已持有未使用券、扣积分并写
// 流水、写入券码 → 提交；任何一步失败都回滚，绝不出现「扣了分没发券」或
// 「发了券没扣分」的中间态。
func (w *Website) exchangeCouponWithIntegral(coupon *model.Coupon, userId int64) (*model.CouponCode, error) {
	if coupon == nil {
		return nil, errors.New("invalid coupon")
	}
	if userId <= 0 {
		return nil, ErrIntegralUserNotFound
	}
	if coupon.Status != 1 {
		return nil, ErrCouponDisabled
	}
	now := time.Now().Unix()
	if coupon.StartTime > 0 && now < coupon.StartTime {
		return nil, ErrCouponNotStarted
	}
	if coupon.EndTime > 0 && now > coupon.EndTime {
		return nil, ErrCouponExpired
	}
	if coupon.NeedIntegral < 0 {
		return nil, ErrCouponIntegralInvalid
	}

	// 券码随机源必须在事务开始前生成：熵源失败时还没碰用户积分，直接返回错误即可。
	code, err := couponCodeRand()
	if err != nil {
		return nil, fmt.Errorf("生成券码失败：%w", err)
	}

	tx := w.DB.Begin()
	if tx.Error != nil {
		return nil, tx.Error
	}

	// 锁定用户行：同一用户的并发兑换在事务里串行化，避免两个请求同时通过
	// 「未持有该券」检查而各扣一次分（也避免与其它积分扣减交错）。
	var locked int64
	if err := tx.Raw(dialect.Q(tx, "SELECT `id` FROM `users` WHERE `id` = ? FOR UPDATE"), userId).Scan(&locked).Error; err != nil {
		tx.Rollback()
		return nil, err
	}
	if locked == 0 {
		tx.Rollback()
		return nil, ErrIntegralUserNotFound
	}

	// 已持有未使用券时直接拒绝且不扣分：重复兑换只会白白多扣一次积分。
	// 注意是在用户行锁之后检查，保证并发请求里后到者能看到先到者已提交的券码。
	var existing int64
	if err := tx.Model(&model.CouponCode{}).
		Where(dialect.Q(tx, "`coupon_id` = ? AND `user_id` = ? AND `status` = ?"), coupon.Id, userId, config.CouponStatusUnused).
		Count(&existing).Error; err != nil {
		tx.Rollback()
		return nil, err
	}
	if existing > 0 {
		tx.Rollback()
		return nil, ErrCouponAlreadyOwned
	}

	// NeedIntegral == 0 是免费兑换：不写积分流水（ChangeUserIntegralTx 不接受 0 变动）。
	if coupon.NeedIntegral > 0 {
		if _, err := w.ChangeUserIntegralTx(tx, uint(userId), -coupon.NeedIntegral,
			config.IntegralLogTypeExchange, strconv.FormatInt(coupon.Id, 10),
			fmt.Sprintf("兑换优惠券：%s", coupon.Title)); err != nil {
			tx.Rollback()
			return nil, err
		}
	}

	couponCode := model.CouponCode{
		CouponId:  coupon.Id,
		Code:      code,
		StartTime: now,
		EndTime:   time.Now().AddDate(0, 0, int(coupon.Expire)).Unix(),
		UserId:    userId,
		GetTime:   now,
		UseTime:   0,
		Status:    config.CouponStatusUnused,
		Money:     coupon.GetMoney(),
		MoneyType: coupon.MoneyType,
		MaxMoney:  coupon.MaxMoney,
	}
	if err := tx.Create(&couponCode).Error; err != nil {
		tx.Rollback()
		return nil, err
	}
	if err := tx.Commit().Error; err != nil {
		return nil, err
	}

	couponCode.Description = coupon.Description
	couponCode.Type = coupon.Type
	couponCode.Coupon = coupon
	_ = w.ShopCountLog.Write(&request.LogStatisticRequest{Action: request.LogActionOrder, Type: request.LogTypeCouponGet, Id: couponCode.Id})
	return &couponCode, nil
}

func (w *Website) GetCouponArchives(couponId int64, page, pageSize int) ([]*model.Archive, int64) {
	var archives []*model.Archive
	var total int64
	if page == 0 {
		page = 1
	}
	if pageSize == 0 {
		pageSize = 10
	}
	offset := (page - 1) * pageSize

	tx := w.DB.Model(&model.CouponArchive{}).
		Joins("left join archives on archives.id = coupon_archives.archive_id").
		Where("coupon_archives.coupon_id = ?", couponId).
		Order("archives.id desc")

	tx.Count(&total)

	tx.Limit(pageSize).Offset(offset).Select("archives.*").Find(&archives)

	return archives, total
}

func (w *Website) AddCouponArchives(couponId int64, archiveIds []int64) error {
	var archives []*model.Archive
	w.DB.Where("id in (?)", archiveIds).Find(&archives)
	for _, archive := range archives {
		couponArchive := model.CouponArchive{
			CouponId:  couponId,
			ArchiveId: archive.Id,
		}
		w.DB.Model(&model.CouponArchive{}).Where("coupon_id = ? and archive_id = ?", couponId, archive.Id).FirstOrCreate(&couponArchive)
	}

	return nil
}

func (w *Website) DeleteCouponArchives(couponId int64, archiveIds []int64) error {
	return w.DB.Where("coupon_id = ? and archive_id in (?)", couponId, archiveIds).Delete(&model.CouponArchive{}).Error
}

func (w *Website) CheckCouponCodeExpire() {
	w.DB.Model(&model.CouponCode{}).Where("status = ? and end_time < ?", config.CouponStatusUnused, time.Now().Unix()).UpdateColumn("status", config.CouponStatusExpired)
}

func (w *Website) CheckCouponValidByProductId(coupon *model.Coupon, archiveId int64) bool {
	if coupon.RangeType == config.CouponRangeTypeAll {
		return true
	}
	if archiveId == 0 {
		return false
	}
	var exist int64
	w.DB.Model(&model.CouponArchive{}).Where("coupon_id = ? and archive_id = ?", coupon.Id, archiveId).Count(&exist)
	if coupon.RangeType == config.CouponRangeTypeProduct && exist > 0 {
		return true
	}
	if coupon.RangeType == config.CouponRangeTypeNotProduct && exist == 0 {
		return true
	}

	return false
}

func (w *Website) GetCouponCodeByCode(code string) (*model.CouponCode, error) {
	var couponCode model.CouponCode
	err := w.DB.Where("code = ?", code).Last(&couponCode).Error
	if err != nil {
		return nil, err
	}
	couponCode.Coupon, _ = w.GetCouponById(couponCode.CouponId)

	return &couponCode, nil
}

func (w *Website) GetCouponCodeById(id int64) (*model.CouponCode, error) {
	var couponCode model.CouponCode
	err := w.DB.Where("id = ?", id).First(&couponCode).Error
	if err != nil {
		return nil, err
	}
	couponCode.Coupon, _ = w.GetCouponById(couponCode.CouponId)

	return &couponCode, nil
}

// UseCouponCode 标记优惠券已使用。
//
// tx 传下单事务：优惠券核销必须和订单同生共死，否则订单回滚了券却被吃掉。
func (w *Website) UseCouponCode(tx *gorm.DB, couponCode *model.CouponCode) error {
	couponCode.UseTime = time.Now().Unix()
	couponCode.Status = 2
	if tx == nil {
		tx = w.DB
	}
	if err := tx.Save(couponCode).Error; err != nil {
		return err
	}
	_ = w.ShopCountLog.Write(&request.LogStatisticRequest{Action: request.LogActionOrder, Type: request.LogTypeCouponUse, Id: couponCode.Id})

	return nil
}
