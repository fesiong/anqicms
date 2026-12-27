package controller

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/go-pay/gopay"
	"github.com/go-pay/gopay/alipay"
	"github.com/go-pay/gopay/paypal"
	"github.com/go-pay/gopay/wechat"
	"github.com/kataras/iris/v12"
	"github.com/skip2/go-qrcode"
	"github.com/stripe/stripe-go/v82"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
	"kandaoni.com/anqicms/response"
)

func ApiGetOrders(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	currentPage := ctx.URLParamIntDefault("current", 1)
	pageSize := ctx.URLParamIntDefault("pageSize", 20)
	status := ctx.URLParam("status")
	orderType := ctx.URLParam("type")

	userId := ctx.Values().GetUintDefault("userId", 0)

	orders, total := currentSite.GetOrderList(func(tx *gorm.DB) *gorm.DB {
		if userId > 0 {
			tx = tx.Where(dialect.Q(tx, "`user_id` = ?"), userId)
		}
		if orderType != "" {
			tx = tx.Where(dialect.Q(tx, "`type` = ?"), orderType)
		}

		return tx
	}, status, currentPage, pageSize)

	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": total,
		"data":  orders,
	})
}

func ApiGetOrdersStatistics(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	// 统计数据，各个数量
	statistic := response.OrderStatistic{
		Total:      0,
		Pending:    0,
		Processing: 0,
		Completed:  0,
		Canceled:   0,
		Refunding:  0,
		Refunded:   0,
		Wishlist:   0,
	}

	userId := ctx.Values().GetUintDefault("userId", 0)

	// 统计当前用户的订单（排除回收站）
	currentSite.DB.Model(&model.Order{}).Where(dialect.Q(currentSite.DB, "user_id = ? AND `recycled_at` = 0"), userId).Count(&statistic.Total)
	currentSite.DB.Model(&model.Order{}).Where(dialect.Q(currentSite.DB, "user_id = ? AND `recycled_at` = 0 AND status = ?"), userId, config.OrderStatusWaiting).Count(&statistic.Pending)
	currentSite.DB.Model(&model.Order{}).Where(dialect.Q(currentSite.DB, "user_id = ? AND `recycled_at` = 0 AND status IN (?)"), userId, []int{config.OrderStatusPaid, config.OrderStatusDelivering}).Count(&statistic.Processing)
	currentSite.DB.Model(&model.Order{}).Where(dialect.Q(currentSite.DB, "user_id = ? AND `recycled_at` = 0 AND status = ?"), userId, config.OrderStatusCompleted).Count(&statistic.Completed)
	currentSite.DB.Model(&model.Order{}).Where(dialect.Q(currentSite.DB, "user_id = ? AND `recycled_at` = 0 AND status = ?"), userId, config.OrderStatusCanceled).Count(&statistic.Canceled)
	currentSite.DB.Model(&model.Order{}).Where(dialect.Q(currentSite.DB, "user_id = ? AND `recycled_at` = 0 AND status = ?"), userId, config.OrderStatusRefunding).Count(&statistic.Refunding)
	currentSite.DB.Model(&model.Order{}).Where(dialect.Q(currentSite.DB, "user_id = ? AND `recycled_at` = 0 AND status = ?"), userId, config.OrderStatusRefunded).Count(&statistic.Refunded)
	currentSite.DB.Model(&model.Wishlist{}).Where("user_id = ?", userId).Count(&statistic.Wishlist)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": statistic,
	})
}

func ApiGetOrderChartData(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)
	showType := ctx.URLParam("type")
	var tmpResult []response.ChartData
	// 最近30天
	startTime := time.Now().AddDate(0, 0, -30).Unix()
	if showType == "" { // total
		currentSite.DB.Model(&model.Order{}).Where("user_id = ? and created_time >= ? and status not in(?)", userId, startTime, []int{config.OrderStatusCanceled, config.OrderStatusWaiting}).Select(dialect.Q(currentSite.DB, provider.ChartDateSQLFor(currentSite.DB, "created_time")+", sum(amount) as `value`, 'total' as `label`")).Group(dialect.Q(currentSite.DB, "`date`")).Order(dialect.Q(currentSite.DB, "`date`")).Scan(&tmpResult)
	} else if showType == "pending" {
		currentSite.DB.Model(&model.Order{}).Where("user_id = ? and created_time >= ? and status = ?", userId, startTime, config.OrderStatusWaiting).Select(dialect.Q(currentSite.DB, provider.ChartDateSQLFor(currentSite.DB, "created_time")+", sum(amount) as `value`, 'pending' as `label`")).Group(dialect.Q(currentSite.DB, "`date`")).Order(dialect.Q(currentSite.DB, "`date`")).Scan(&tmpResult)
	} else if showType == "processing" {
		currentSite.DB.Model(&model.Order{}).Where("user_id = ? and created_time >= ? and status in(?)", userId, startTime, []int{config.OrderStatusPaid, config.OrderStatusDelivering}).Select(dialect.Q(currentSite.DB, provider.ChartDateSQLFor(currentSite.DB, "created_time")+", sum(amount) as `value`, 'processing' as `label`")).Group(dialect.Q(currentSite.DB, "`date`")).Order(dialect.Q(currentSite.DB, "`date`")).Scan(&tmpResult)
	} else if showType == "completed" {
		currentSite.DB.Model(&model.Order{}).Where("user_id = ? and created_time >= ? and status = ?", userId, startTime, config.OrderStatusCompleted).Select(dialect.Q(currentSite.DB, provider.ChartDateSQLFor(currentSite.DB, "created_time")+", sum(amount) as `value`, 'completed' as `label`")).Group(dialect.Q(currentSite.DB, "`date`")).Order(dialect.Q(currentSite.DB, "`date`")).Scan(&tmpResult)
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": tmpResult,
	})
}

func ApiGetOrderServices(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)

	services, total := currentSite.GetOrderServices(func(tx *gorm.DB) *gorm.DB {
		return tx.Where("enabled = ?", true)
	}, 1, 100)

	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"total": total,
		"data":  services,
	})
}

func ApiGetOrderDetail(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	orderId := ctx.URLParam("order_id")
	userId := ctx.Values().GetUintDefault("userId", 0)

	order, err := currentSite.GetOrderInfoByOrderId(orderId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	if order.UserId != userId && currentSite.PluginOrder.NoNeedLogin == false {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("InsufficientPermissions"),
		})
		return
	}

	// 检查是否需要填写表单
	if order.Status == config.OrderStatusPaid {
		var hasOrderFields bool
		for _, v := range order.Details {
			if len(v.OrderFields) > 0 {
				hasOrderFields = true
			}
		}
		if hasOrderFields {
			frontUrl := currentSite.System.BaseUrl
			if currentSite.System.FrontUrl != "" {
				frontUrl = currentSite.System.FrontUrl
			}
			code := library.Md5(order.OrderId + order.PaymentId + strconv.FormatInt(int64(order.Id), 10))
			jumpUrl := frontUrl + "/order/custom_form?order_id=" + order.OrderId + "&code=" + code
			order.CustomFormUrl = jumpUrl
		}
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": order,
	})
}

func ApiGetOrderCheckout(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.OrderRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	cartToken := ctx.GetCookie("cart")
	if cartToken == "" {
		cartToken = ctx.GetHeader("cart")
	}
	userId := ctx.Values().GetUintDefault("userId", 0)
	user, err := currentSite.GetUserInfoById(userId)
	if err != nil {
		user = nil
	}
	if userId > 0 && cartToken != "" {
		// 更新 购物车
		_ = currentSite.DB.Model(&model.Cart{}).Where("token = ?", cartToken).Update("user_id", req.UserId)
	}

	// order id
	if req.OrderId != "" {
		order, err := currentSite.GetOrderInfoByOrderId(req.OrderId)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		if order.Status != 0 {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("OrderHasBeenProcessed"),
			})
			return
		}
		// if order.UserId != userId {
		// 	ctx.JSON(iris.Map{
		// 		"code": config.StatusFailed,
		// 	})
		// }
		details := []response.OrderDetail{}
		for _, detail := range order.Details {
			item := response.OrderDetail{
				GoodsId:     detail.GoodsId,
				GoodsSkuId:  detail.GoodsSkuId,
				Price:       detail.Price,
				OriginPrice: detail.OriginPrice,
				Amount:      detail.OriginAmount,
				RealAmount:  detail.Amount,
				Quantity:    detail.Quantity,
				OrderExtra:  detail.OrderExtra,
				OrderFields: detail.OrderFields,
				SkuValues:   detail.SkuValues,
			}
			if detail.Goods != nil {
				item.Link = detail.Goods.Link
				item.Title = detail.Goods.Title
				item.Thumb = detail.Goods.Thumb
				item.Logo = detail.Goods.Logo
			}
			if detail.GoodsSku != nil {
				item.SkuTitle = detail.GoodsSku.Title
			}
			details = append(details, item)
		}
		orderResp := response.OrderConfirmResponse{
			CurrencyCode:   currentSite.Currency.Currency,
			CurrencySymbol: currentSite.Currency.Symbol,
			PayWays:        currentSite.GetPaymentWays(),
			OrderId:        order.OrderId,
			Amount:         order.Amount,
			OriginAmount:   order.OriginAmount,
			DiscountAmount: order.DiscountAmount,
			CouponCode:     order.CouponCodeId,
			AddressId:      order.AddressId,
			ServiceFee:     order.ServiceFee,
			Details:        details,
		}

		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  "",
			"data": orderResp,
		})
		return
	}

	// 积分充值订单：必须登录，且后台已配置充值单价与每份积分；不支持优惠券。
	if req.Type == config.OrderTypeIntegral {
		if userId == 0 {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  ctx.Tr("IntegralRechargeRequiresLogin"),
			})
			return
		}
		if currentSite.PluginOrder == nil || currentSite.PluginOrder.IntegralPrice <= 0 || currentSite.PluginOrder.IntegralQuantity <= 0 {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  ctx.Tr("IntegralRechargeNotAvailable"),
			})
			return
		}
		if req.CouponCode != "" || req.CouponCodeId > 0 || req.CouponId > 0 {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  ctx.Tr("CouponCannotBeUsed"),
			})
			return
		}
	}

	var couponCode *model.CouponCode
	// 使用优惠券
	if req.CouponCode != "" {
		couponCode, err = currentSite.GetCouponCodeByCode(req.CouponCode)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
	} else if req.CouponCodeId > 0 {
		couponCode, err = currentSite.GetCouponCodeById(req.CouponCodeId)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
	} else if req.CouponId > 0 {
		// 优惠券
		coupon, err := currentSite.GetCouponById(req.CouponId)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		// 积分兑换券是「先兑换、后使用」：结算接口只读复用用户已兑换的未使用券码，
		// 不能在这里隐式扣积分发券（否则每次打开结算页都会扣一次分）。
		if coupon.Type == config.CouponTypeIntegral {
			couponCode, err = currentSite.GetUserUnusedCouponCode(coupon.Id, int64(userId))
			if err != nil || couponCode == nil {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  ctx.Tr("PleaseExchangeCouponFirst"),
				})
				return
			}
		} else {
			// 生成一个优惠券码
			couponCode, err = currentSite.MakeCouponCode(coupon.Id, int64(userId), 1)
			if couponCode == nil {
				if err == nil {
					err = errors.New("fail to get coupon")
				}
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  err.Error(),
				})
				return
			}
		}
		couponCode.Coupon = coupon
	}

	var amount int64
	var originAmount int64
	var orderResp response.OrderConfirmResponse
	orderResp.CurrencyCode = currentSite.Currency.Currency
	orderResp.CurrencySymbol = currentSite.Currency.Symbol
	orderResp.PayWays = currentSite.GetPaymentWays()

	if len(req.Details) == 0 && req.GoodsId == 0 && req.Type != config.OrderTypeIntegral {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("PleaseSelectTheProduct"),
		})
		return
	}
	if len(req.Details) == 0 {
		req.Details = []request.OrderDetail{{
			GoodsId:          req.GoodsId,
			GoodsSkuId:       req.GoodsSkuId,
			Quantity:         req.Quantity,
			QuantityProvided: req.QuantityProvided,
		}}
	}
	// 数量非法直接拒绝：结算页先给出 -US$0.50 这种金额没有意义，
	// 校验规则与 ApiCreateOrder 保持一致（省略 = 1 件，显式 0/负数 = 非法）。
	for i := range req.Details {
		if req.Details[i].Quantity == 0 && !req.Details[i].QuantityProvided {
			req.Details[i].Quantity = 1
		}
		if req.Details[i].Quantity <= 0 {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  ctx.Tr("InvalidQuantity"),
			})
			return
		}
	}
	if req.Type == config.OrderTypeIntegral && len(req.Details) > 1 {
		var quantity int
		for _, d := range req.Details {
			quantity += d.Quantity
		}
		req.Details = []request.OrderDetail{{Quantity: quantity, QuantityProvided: true}}
	}
	var activity *model.Activity
	if req.ActivityId > 0 {
		// 参加活动，只能购买单个商品
		activity, err = currentSite.GetActivityById(req.ActivityId)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		for _, detail := range req.Details {
			if detail.GoodsId != activity.GoodsId {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  ctx.Tr("PleaseSelectTheProduct"),
				})
				return
			}
		}
		if couponCode != nil && activity.CanUseCoupon == false {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  ctx.Tr("CouponCodeCanNotUse"),
			})
			return
		}
		orderResp.ActivityId = req.ActivityId
	}

	// 如果商品标记了包邮，则不参与计算运费
	var calcQuantity int = 0
	var calcWeight float64 = 0
	var calcVolume float64 = 0

	// VIP优惠
	userDiscount, shippingDiscount := currentSite.GetUserDiscount(userId, user)
	userDiscountAmount := int64(0)

	if req.Type == config.OrderTypeVip {
		group, err := currentSite.GetUserGroupInfo(uint(req.Details[0].GoodsId))
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		//计算价格
		price := group.Price
		originPrice := price
		if activity != nil {
			price = activity.Price
		}
		if userDiscount > 0 {
			price = price * userDiscount / 100
		}
		detailAmount := price * int64(req.Details[0].Quantity)
		originDetailAmount := originPrice * int64(req.Details[0].Quantity)
		userDiscountAmount += originDetailAmount - detailAmount
		amount += detailAmount
		originAmount += originDetailAmount
		orderResp.Details = append(orderResp.Details, response.OrderDetail{
			GoodsId:     req.Details[0].GoodsId,
			GoodsSkuId:  req.Details[0].GoodsSkuId,
			Price:       price,
			OriginPrice: originPrice,
			Amount:      originDetailAmount,
			RealAmount:  detailAmount,
			Quantity:    req.Details[0].Quantity,
			SkuValues:   req.Details[0].SkuValues,
			Title:       group.Title,
			Link:        "",
			Thumb:       "",
			SkuTitle:    "",
		})
	} else if req.Type == config.OrderTypeCommunication {
		communicationOrder, err := currentSite.GetCommunicationOrderById(req.Details[0].GoodsId)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		communicationOrder.GetThumb(currentSite.PluginStorage.StorageUrl, currentSite.Content.DefaultThumb)
		//计算价格
		price := communicationOrder.QuotePrice
		originPrice := price
		if activity != nil {
			price = activity.Price
		}
		if userDiscount > 0 {
			price = price * userDiscount / 100
		}
		detailAmount := price * int64(req.Details[0].Quantity)
		originDetailAmount := originPrice * int64(req.Details[0].Quantity)
		userDiscountAmount += originDetailAmount - detailAmount
		amount += detailAmount
		originAmount += originDetailAmount
		orderResp.Details = append(orderResp.Details, response.OrderDetail{
			GoodsId:     req.Details[0].GoodsId,
			GoodsSkuId:  req.Details[0].GoodsSkuId,
			Price:       price,
			OriginPrice: originPrice,
			Amount:      originDetailAmount,
			RealAmount:  detailAmount,
			SkuValues:   req.Details[0].SkuValues,
			Quantity:    req.Details[0].Quantity,
			Title:       communicationOrder.Title,
			Link:        "",
			Logo:        communicationOrder.Logo,
			Thumb:       communicationOrder.Thumb,
			SkuTitle:    "",
		})
	} else if req.Type == config.OrderTypeIntegral {
		// 积分充值结算预览：与 CreateOrder 同一套报价规则（单价 × 份数，可享用户组折扣）。
		quantity := int64(req.Details[0].Quantity)
		price := currentSite.PluginOrder.IntegralPrice
		originPrice := price
		if userDiscount > 0 {
			price = price * userDiscount / 100
		}
		detailAmount := price * quantity
		originDetailAmount := originPrice * quantity
		integralAmount := quantity * currentSite.PluginOrder.IntegralQuantity
		if detailAmount <= 0 || integralAmount <= 0 {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  ctx.Tr("IntegralRechargeNotAvailable"),
			})
			return
		}
		userDiscountAmount += originDetailAmount - detailAmount
		amount += detailAmount
		originAmount += originDetailAmount
		orderResp.IntegralAmount = integralAmount
		orderResp.Details = append(orderResp.Details, response.OrderDetail{
			GoodsId:     0,
			Price:       price,
			OriginPrice: originPrice,
			Amount:      originDetailAmount,
			RealAmount:  detailAmount,
			Quantity:    req.Details[0].Quantity,
			Title:       currentSite.TplTr("IntegralRecharge"),
			Link:        "",
			Thumb:       "",
			SkuTitle:    "",
		})
	} else {
		for _, v := range req.Details {
			archive, err := currentSite.GetArchiveById(v.GoodsId)
			if err != nil {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  err.Error(),
				})
				return
			}
			archive.Link = currentSite.GetUrl(provider.PatternArchive, archive, 0)
			archive.GetThumb(currentSite.PluginHtmlCache.StorageUrl, currentSite.Content.DefaultThumb)
			if archive.MinQuantity > 0 && v.Quantity < archive.MinQuantity {
				v.Quantity = archive.MinQuantity
			}
			if archive.MaxQuantity > 0 && v.Quantity > archive.MaxQuantity {
				v.Quantity = archive.MaxQuantity
			}
			//计算价格
			price := archive.Price
			originPrice := price
			if activity != nil {
				price = activity.Price
			}
			skuTitle := ""
			// sku_id
			var archiveSku *model.ArchiveSku
			if v.GoodsSkuId > 0 {
				archiveSku, err = currentSite.GetArchiveSkuById(v.GoodsId, v.GoodsSkuId)
				if err != nil {
					ctx.JSON(iris.Map{
						"code": config.StatusFailed,
						"msg":  err.Error(),
					})
					return
				}
				// 如果数量超了，自动修改为剩余库存
				if archive.AllowOversold == false && int(archiveSku.Stock) < v.Quantity {
					v.Quantity = int(archiveSku.Stock)
				}
				skuTitle = archiveSku.Title
				price = archiveSku.Price
				originPrice = archiveSku.Price
				if activity != nil {
					activitySku, err := currentSite.GetActivitySkuBySkuId(activity.Id, v.GoodsSkuId)
					if err == nil {
						price = activitySku.Price
					}
				}
			} else {
				// 如果数量超了，自动修改为剩余库存
				if archive.AllowOversold == false && int(archive.Stock) < v.Quantity {
					v.Quantity = int(archive.Stock)
				}
			}
			if archive.OptionType == config.OptionTypePrice && len(v.SkuValues) > 0 {
				// 加价属性处理
				var optionPrice int64 = 0
				var originOptionPrice int64 = 0
				for _, sv := range v.SkuValues {
					// 如果option是属性，不需要处理库存
					option, err := currentSite.GetArchiveOption(archive.Id, sv.OptionId)
					if err != nil {
						// 不存在属性
						continue
					}
					// 获取optionValue
					optionValue, err := currentSite.GetArchiveOptionValue(archive.Id, sv.Id)
					if err != nil {
						// 不存在属性值
						continue
					}
					if !option.IsAttribute && archive.AllowOversold == false {
						// 需要处理库存
						if int(optionValue.Stock) < v.Quantity {
							v.Quantity = int(optionValue.Stock)
						}
					}
					if optionValue.Price > 0 {
						optionPrice += optionValue.Price
						originOptionPrice += optionValue.Price
					}
				}
				// 更新价格
				price += optionPrice
				originPrice += originOptionPrice
			}
			if v.Quantity == 0 {
				// 跳过无库存的商品
				continue
			}
			// 批发价格设置
			if archive.ProductType == config.ProductTypeWholesale {
				wholesaleRules, _ := currentSite.GetArchiveWholesaleRules(archive.Id)
				var percentage int64 = 100 // 默认没折扣
				for _, rule := range wholesaleRules {
					if v.Quantity >= rule.MinQuantity {
						percentage = int64(rule.DiscountRate)
						archive.WholesaleRule = rule
					}
				}
				if percentage > 0 {
					if userDiscount == 0 {
						userDiscount = percentage
					} else {
						userDiscount = percentage * userDiscount / 100
					}
				}
			}
			if userDiscount > 0 {
				price = price * userDiscount / 100
			}
			detailAmount := price * int64(v.Quantity)
			originDetailAmount := originPrice * int64(v.Quantity)
			userDiscountAmount += originDetailAmount - detailAmount

			// 计算运费，非包邮商品才计算运费
			weight, volume := 0.0, 0.0
			if archive.NeedLogistics && !archive.IsFreeShipping {
				// 计算重量和体积
				tmpVolume, tmpWeight := currentSite.CalculateShippingAttrs(archive, v.Quantity)
				if archiveSku != nil {
					tmpVolume2, tmpWeight2 := currentSite.CalculateSkuShippingAttrs(archiveSku, v.Quantity)
					if tmpVolume2 > 0 {
						tmpVolume = tmpVolume2
					}
					if tmpWeight2 > 0 {
						tmpWeight = tmpWeight2
					}
				}
				weight = tmpWeight
				volume = tmpVolume
				calcWeight += weight
				calcQuantity += v.Quantity
				calcVolume += volume
			}

			amount += detailAmount
			originAmount += originDetailAmount
			orderResp.Details = append(orderResp.Details, response.OrderDetail{
				GoodsId:       v.GoodsId,
				GoodsSkuId:    v.GoodsSkuId,
				Price:         price,
				OriginPrice:   originPrice,
				Amount:        originDetailAmount,
				RealAmount:    detailAmount,
				Quantity:      v.Quantity,
				Weight:        weight,
				Volume:        volume,
				Title:         archive.Title,
				Logo:          archive.Logo,
				Thumb:         archive.Thumb,
				SkuValues:     v.SkuValues,
				SkuTitle:      skuTitle,
				Link:          archive.Link,
				WholesaleRule: archive.WholesaleRule,
				OrderExtra:    v.OrderExtra,
				OrderFields:   archive.OrderFields,
			})
		}
	}
	orderResp.Amount = amount
	orderResp.OriginAmount = originAmount
	// 用户优惠金额
	orderResp.UserDiscount = userDiscountAmount
	if couponCode != nil {
		if couponCode.Status != 0 {
			//ctx.JSON(iris.Map{
			//	"code": config.StatusFailed,
			//	"msg":  ctx.Tr("CouponCodeUsed"),
			//})
			//return
			orderResp.CouponCode = ""
			orderResp.CouponCodeId = 0
			orderResp.CouponId = 0
		} else {
			couponMoney := couponCode.GetMoney(orderResp.Amount)
			orderResp.CouponDiscount = couponMoney
			orderResp.CouponCode = couponCode.Code
			orderResp.CouponCodeId = couponCode.Id
			orderResp.CouponId = couponCode.CouponId
			orderResp.Amount = orderResp.Amount - couponMoney
		}
	}

	if calcQuantity > 0 {
		orderResp.ShippingQuantity = calcQuantity
		orderResp.ShippingWeight = calcWeight
		orderResp.ShippingVolume = calcVolume
		// 计算运费
		var orderAddress *model.OrderAddress
		if req.Address != nil {
			orderAddress = &model.OrderAddress{
				CountryCode:  req.Address.CountryCode,
				Country:      req.Address.Country,
				ProvinceCode: req.Address.ProvinceCode,
				Province:     req.Address.Province,
				City:         req.Address.City,
				Postcode:     req.Address.Postcode,
			}
		} else if req.AddressId > 0 {
			orderAddress, _ = currentSite.GetOrderAddressById(req.AddressId)
		}
		orderResp.ShippingFee = currentSite.CalculateShippingFee(orderAddress, orderResp.Amount, calcQuantity, calcWeight, calcVolume)
		if shippingDiscount > 0 {
			originShippingFee := orderResp.ShippingFee
			orderResp.ShippingFee = int64(float64(originShippingFee) * (float64(shippingDiscount) / 100))
			orderResp.ShippingDiscount = originShippingFee - orderResp.ShippingFee
		}
		// 累计优惠金额
		orderResp.DiscountAmount = orderResp.UserDiscount + orderResp.CouponDiscount + orderResp.ShippingDiscount
		// 更新订单金额
		orderResp.Amount += orderResp.ShippingFee
	}

	// orderService
	if len(req.ServiceIds) > 0 {
		services, _ := currentSite.GetOrderServices(func(tx *gorm.DB) *gorm.DB {
			return tx.Where("id in (?)", req.ServiceIds)
		}, 1, len(req.ServiceIds))
		var serviceFee int64
		for _, service := range services {
			if service.FeeType == config.OrderServiceTypePercentage {
				// 订单金额的百分比
				tmpFee := int64(float64(orderResp.Amount) * (float64(service.Fee) / 100))
				if service.MaxFee > 0 && tmpFee > service.MaxFee {
					tmpFee = service.MaxFee
				}
				serviceFee += tmpFee
			} else {
				serviceFee += service.Fee
			}
		}
		orderResp.ServiceIds = req.ServiceIds
		orderResp.ServiceFee = serviceFee
		orderResp.Amount += serviceFee
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": orderResp,
	})
}

func ApiCreateOrder(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.OrderRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// check login
	userId := ctx.Values().GetUintDefault("userId", 0)
	if userId == 0 && currentSite.PluginOrder.NoNeedLogin == false {
		ctx.JSON(iris.Map{
			"code": config.StatusNoLogin,
			"msg":  currentSite.TplTr("PleaseLogin"),
		})
		return
	}
	// #11/#19：开关开启时，未验证邮箱的账号禁止下单（默认关闭）。
	if userId > 0 && currentSite.PluginUser.RequireEmailVerify {
		user, err := currentSite.GetUserInfoById(userId)
		if err == nil && user.Email != "" && !user.EmailVerified {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("PleaseVerifyEmail"),
			})
			return
		}
	}

	order, err := currentSite.CreateOrder(userId, &req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 访问统计身份关联（§5.3）：回填订单归因列 + stat_identity + order_submit；
	// helper 自带 no-op 保护，失败不影响下单成功。
	currentSite.RecordStatOrder(order, userId, ctx.GetCookie("_aq_id"), ctx.GetCookie("_aq_ses"), provider.StatEventInput{
		Ip:        provider.ClientIP(ctx, currentSite),
		UserAgent: ctx.Request().UserAgent(),
		SiteHost:  ctx.Host(),
		Now:       time.Now(),
		UserId:    userId,
	})

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": order,
	})
}

func ApiCancelOrder(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.OrderRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	userId := ctx.Values().GetUintDefault("userId", 0)

	order, err := currentSite.GetOrderInfoByOrderId(req.OrderId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	if order.UserId != userId {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("TheOrderIsNotOperational"),
		})
		return
	}

	err = currentSite.SetOrderCanceled(order)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("OrderCanceled"),
	})
}

func ApiApplyRefundOrder(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.OrderRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	userId := ctx.Values().GetUintDefault("userId", 0)

	order, err := currentSite.GetOrderInfoByOrderId(req.OrderId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	if order.UserId != userId {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("TheOrderIsNotOperational"),
		})
		return
	}

	err = currentSite.ApplyOrderRefund(order)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("RefundApplicationSubmitted"),
	})
}

func ApiFinishedOrder(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.OrderRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	userId := ctx.Values().GetUintDefault("userId", 0)

	order, err := currentSite.GetOrderInfoByOrderId(req.OrderId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	if order.UserId != userId {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("TheOrderIsNotOperational"),
		})
		return
	}

	err = currentSite.SetOrderFinished(order)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("OrderCompleted"),
	})
}

func ApiGetOrderAddresses(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)

	addresses, err := currentSite.GetOrderAddressesByUserId(userId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  nil,
		"data": addresses,
	})
}

func ApiGetOrderAddress(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	userId := ctx.Values().GetUintDefault("userId", 0)

	address, err := currentSite.GetOrderAddressByUserId(userId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  nil,
		"data": address,
	})
}

func ApiSaveOrderAddress(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.OrderAddressRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	userId := ctx.Values().GetUintDefault("userId", 0)

	address, err := currentSite.SaveOrderAddress(currentSite.DB, userId, &req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  nil,
		"data": address,
	})
}

func ApiCreateOrderPayment(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.PaymentRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	userId := ctx.Values().GetUintDefault("userId", 0)
	if userId == 0 && currentSite.PluginOrder.NoNeedLogin == false {
		ctx.JSON(iris.Map{
			"code": config.StatusNoLogin,
			"msg":  currentSite.TplTr("PleaseLogin"),
		})
		return
	}
	//注入userID
	req.UserId = userId
	if req.PayWay == "" {
		payWays := currentSite.GetPaymentWays()
		if len(payWays) > 0 {
			req.PayWay = payWays[0]
		} else {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("UnableToCreatePaymentOrder"),
			})
			return
		}
	}

	order, err := currentSite.GetOrderInfoByOrderId(req.OrderId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// ⚠️ 只有「待支付 + 自己的订单」才能生成付款链接。
	// 客户实测：订单取消后连续调用两次 /api/order/payment 都成功，还生成了两个不同的
	// PayPal 订单（同一 payment 的 terrace_id 被覆盖），买家可能付到一张已取消的单上。
	// 另外这里原本没有归属校验，任何登录用户都能给别人的订单发起支付。
	if order.UserId != userId {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("TheOrderIsNotOperational"),
		})
		return
	}
	if order.Status != config.OrderStatusWaiting || order.PaidTime > 0 {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("TheOrderIsNotOperational"),
		})
		return
	}

	payment, err := currentSite.GeneratePayment(order, &req)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.CreateEvent(provider.EventOrderCheckout, map[string]interface{}{
		"order_id": order.OrderId,
		"amount":   float32(order.Amount) / 100,
		"status":   "pending",
	}, &model.User{Id: uint(req.UserId)})

	if req.PayWay == config.PayWayWechat {
		createWechatPayment(ctx, payment)
	} else if req.PayWay == config.PayWayWeapp {
		createWeappPayment(ctx, payment)
	} else if req.PayWay == config.PayWayAlipay {
		createAlipayPayment(ctx, payment)
	} else if req.PayWay == config.PayWayPaypal {
		createPaypalPayment(ctx, payment, order)
	} else if req.PayWay == config.PayWayStripe {
		createStripePayment(ctx, payment, order)
	} else if req.PayWay == config.PayWayXunhupay {
		createXunhupayPayment(ctx, payment)
	} else if req.PayWay == config.PayWayNowpayment {
		createNowpaymentPayment(ctx, payment)
	} else if req.PayWay == config.PayWayWaffo {
		createWaffoPayment(ctx, payment)
	} else if req.PayWay == config.PayWayBalance {
		createBalancePayment(ctx, payment, order)
	} else {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UnableToCreatePaymentOrder"),
		})
	}
}

func createWechatPayment(ctx iris.Context, payment *model.Payment) {
	currentSite := provider.CurrentSite(ctx)
	//根据订单生成支付信息
	account := currentSite.GetSingleValidPaymentAccount(config.PayWayWechat, payment.Amount)
	if account == nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UnableToCreatePaymentOrder"),
		})
		return
	}
	//生成支付信息
	client := wechat.NewClient(account.PayConfig.AppId, account.PayConfig.Account, account.PayConfig.ApiKey, !account.PayConfig.Sandbox)

	bm := make(gopay.BodyMap)
	bm.Set("body", payment.Remark).
		Set("nonce_str", config.GenerateRandString(32)).
		Set("spbill_create_ip", ctx.RemoteAddr()).
		Set("out_trade_no", payment.PaymentId). // 传的是paymentID，因此notify的时候，需要处理paymentID
		Set("total_fee", payment.Amount).
		Set("trade_type", wechat.TradeType_Native).
		Set("notify_url", currentSite.System.BaseUrl+"/notify/wechat/pay").
		Set("sign_type", wechat.SignType_HMAC_SHA256)

	wxRsp, err := client.UnifiedOrder(context.Background(), bm)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	if wxRsp.ReturnCode != gopay.SUCCESS {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  wxRsp.ReturnMsg,
		})
		return
	}

	if wxRsp.ResultCode != gopay.SUCCESS {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  wxRsp.ErrCodeDes,
		})
		return
	}
	currentSite.DB.Model(payment).UpdateColumn("payment_account_id", account.Id)

	png, _ := qrcode.Encode(wxRsp.CodeUrl, qrcode.Medium, 256)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"pay_way":  config.PayWayWechat,
			"code_url": "data:image/png;base64," + base64.StdEncoding.EncodeToString(png),
		},
	})
	return
}

func createWeappPayment(ctx iris.Context, payment *model.Payment) {
	currentSite := provider.CurrentSite(ctx)
	//根据订单生成支付信息
	account := currentSite.GetSingleValidPaymentAccount(config.PayWayWeapp, payment.Amount)
	if account == nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UnableToCreatePaymentOrder"),
		})
		return
	}
	//生成支付信息
	client := wechat.NewClient(account.PayConfig.AppId, account.PayConfig.Account, account.PayConfig.ApiKey, !account.PayConfig.Sandbox)

	userWechat, err := currentSite.GetUserWechatByUserId(payment.UserId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	bm := make(gopay.BodyMap)
	bm.Set("body", payment.Remark).
		Set("nonce_str", config.GenerateRandString(32)).
		Set("spbill_create_ip", ctx.RemoteAddr()).
		Set("out_trade_no", payment.PaymentId). // 传的是paymentID，因此notify的时候，需要处理paymentID
		Set("total_fee", payment.Amount).
		Set("trade_type", wechat.TradeType_Mini).
		Set("notify_url", currentSite.System.BaseUrl+"/notify/wechat/pay").
		Set("sign_type", wechat.SignType_HMAC_SHA256).
		Set("openid", userWechat.Openid)

	wxRsp, err := client.UnifiedOrder(context.Background(), bm)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	if wxRsp.ReturnCode != gopay.SUCCESS {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  wxRsp.ReturnMsg,
		})
		return
	}

	if wxRsp.ResultCode != gopay.SUCCESS {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  wxRsp.ErrCodeDes,
		})
		return
	}
	currentSite.DB.Model(payment).UpdateColumn("payment_account_id", account.Id)

	// 微信小程序支付需要 paySign
	timeStamp := strconv.FormatInt(time.Now().Unix(), 10)
	packages := "prepay_id=" + wxRsp.PrepayId
	paySign := wechat.GetMiniPaySign(account.PayConfig.AppId, wxRsp.NonceStr, packages, wechat.SignType_MD5, timeStamp, account.PayConfig.ApiKey)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"pay_way":   config.PayWayWeapp,
			"paySign":   paySign,
			"timeStamp": timeStamp,
			"package":   packages,
			"nonceStr":  wxRsp.NonceStr,
			"signType":  wechat.SignType_HMAC_SHA256,
		},
	})
	return
}

func createAlipayPayment(ctx iris.Context, payment *model.Payment) {
	currentSite := provider.CurrentSite(ctx)
	account := currentSite.GetSingleValidPaymentAccount(config.PayWayAlipay, payment.Amount)
	if account == nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UnableToCreatePaymentOrder"),
		})
		return
	}
	client, err := alipay.NewClient(account.PayConfig.AppId, account.PayConfig.AppSecret, !account.PayConfig.Sandbox)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	frontUrl := currentSite.System.BaseUrl
	if currentSite.System.FrontUrl != "" {
		frontUrl = currentSite.System.FrontUrl
	}
	//配置公共参数
	client.SetCharset("utf-8").
		SetSignType(alipay.RSA2).
		SetNotifyUrl(currentSite.System.BaseUrl + "/notify/alipay/pay").
		SetReturnUrl(frontUrl + "/")

	// 自动同步验签（只支持证书模式）
	certPath := currentSite.DataPath + "cert/" + account.PayConfig.CertPath
	rootCertPath := currentSite.DataPath + "cert/" + account.PayConfig.RootCertPath
	publicCertPath := currentSite.DataPath + "cert/" + account.PayConfig.PublicCertPath
	publicKey, err := os.ReadFile(publicCertPath)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	client.AutoVerifySign(publicKey)

	// 传入证书内容
	err = client.SetCertSnByPath(certPath, rootCertPath, publicCertPath)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	//请求参数
	bm := make(gopay.BodyMap)

	bm.Set("subject", payment.Remark)
	bm.Set("out_trade_no", payment.PaymentId)
	bm.Set("total_amount", fmt.Sprintf("%.2f", float64(payment.Amount)/100))

	//创建订单
	payUrl, err := client.TradePagePay(context.Background(), bm)

	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.DB.Model(payment).UpdateColumn("payment_account_id", account.Id)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"pay_way":  config.PayWayAlipay,
			"jump_url": payUrl,
		},
	})
	return
}

func createPaypalPayment(ctx iris.Context, payment *model.Payment, order *model.Order) {
	currentSite := provider.CurrentSite(ctx)
	account := currentSite.GetSingleValidPaymentAccount(config.PayWayPaypal, payment.Amount)
	if account == nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UnableToCreatePaymentOrder"),
		})
		return
	}
	client, err := paypal.NewClient(account.PayConfig.AppId, account.PayConfig.AppSecret, !account.PayConfig.Sandbox)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	// ⚠️ 同一笔 payment 已有 PayPal 订单时优先复用：原来每次都新开一单并把
	// payments.terrace_id 覆盖掉，买家用旧链接付款后通知对不上，等于凭空多出一个订单。
	if payment.TerraceId != "" {
		if detailRsp, dErr := client.OrderDetail(ctx, payment.TerraceId, make(gopay.BodyMap)); dErr == nil &&
			detailRsp.Code == paypal.Success && detailRsp.Response != nil &&
			detailRsp.Response.Status != "COMPLETED" && detailRsp.Response.Status != "VOIDED" {
			if jumpUrl := paypalApproveLink(detailRsp.Response.Links); jumpUrl != "" {
				ctx.JSON(iris.Map{
					"code": config.StatusOK,
					"msg":  "",
					"data": iris.Map{
						"pay_way":  config.PayWayPaypal,
						"jump_url": jumpUrl,
					},
				})
				return
			}
		}
	}

	var purchases = []*paypal.PurchaseUnit{
		{
			ReferenceId: payment.PaymentId,
			Amount: &paypal.Amount{
				CurrencyCode: "USD",
				Value:        fmt.Sprintf("%.2f", float64(payment.Amount)/100),
			},
		},
	}
	frontUrl := currentSite.System.BaseUrl
	if currentSite.System.FrontUrl != "" {
		frontUrl = currentSite.System.FrontUrl
	}
	bm := make(gopay.BodyMap)
	bm.Set("intent", "CAPTURE").
		Set("purchase_units", purchases).
		SetBodyMap("payment_source", func(b gopay.BodyMap) {
			b.SetBodyMap("paypal", func(bb gopay.BodyMap) {
				bb.SetBodyMap("experience_context", func(bbb gopay.BodyMap) {
					bbb.Set("brand_name", currentSite.System.SiteName).
						Set("locale", "en-US").
						Set("shipping_preference", "NO_SHIPPING").
						Set("user_action", "PAY_NOW").
						Set("return_url", frontUrl+"/return/paypal/pay").
						Set("cancel_url", frontUrl+"/return/paypal/cancel")
				})
			})
		})

	ppRsp, err := client.CreateOrder(ctx, bm)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	if ppRsp.ErrorResponse != nil {
		// do something
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ppRsp.Error,
		})
		return
	}
	currentSite.DB.Model(payment).UpdateColumn("payment_account_id", account.Id)
	// 更新id
	payment.TerraceId = ppRsp.Response.Id
	currentSite.DB.Save(payment)

	// payer link

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"pay_way":  config.PayWayPaypal,
			"jump_url": ppRsp.Response.Links[1].Href,
		},
	})
}

// paypalApproveLink 从 PayPal 订单的 links 里取买家付款页地址。
// 新版返回 rel=payer-action，旧版是 rel=approve，两种都认。
func paypalApproveLink(links []*paypal.Link) string {
	for _, l := range links {
		if l == nil || l.Href == "" {
			continue
		}
		if l.Rel == "payer-action" || l.Rel == "approve" {
			return l.Href
		}
	}
	return ""
}

func createStripePayment(ctx iris.Context, payment *model.Payment, order *model.Order) {
	currentSite := provider.CurrentSite(ctx)
	account := currentSite.GetSingleValidPaymentAccount(config.PayWayStripe, payment.Amount)
	if account == nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UnableToCreatePaymentOrder"),
		})
		return
	}
	client := stripe.NewClient(account.PayConfig.AppId)

	params := &stripe.PaymentIntentCreateParams{
		Amount:      stripe.Int64(payment.Amount),
		Currency:    stripe.String(string(stripe.CurrencyUSD)),
		Description: stripe.String(payment.Remark),
		AutomaticPaymentMethods: &stripe.PaymentIntentCreateAutomaticPaymentMethodsParams{
			Enabled: stripe.Bool(true),
		},
	}
	params.AddMetadata("payment_id", payment.PaymentId)

	pi, err := client.V1PaymentIntents.Create(ctx, params)
	if err != nil {
		// 处理创建失败
		log.Println("stripe payment intent create error", err.Error())
		return
	}
	// 更新id
	payment.PaymentAccountId = account.Id
	payment.TerraceId = pi.ID
	currentSite.DB.Save(payment)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"pay_way":       config.PayWayStripe,
			"amount":        payment.Amount,
			"client_secret": pi.ClientSecret,
			"public_key":    account.PayConfig.AppSecret,
			"payment_id":    pi.ID,
		},
	})
}

func createBalancePayment(ctx iris.Context, payment *model.Payment, order *model.Order) {
	currentSite := provider.CurrentSite(ctx)
	// ⚠️ 金额闸门：`user.Balance < payment.Amount` 对负数恒 false，
	// `balance - (-N)` 会把扣款变成给攻击者加钱。数量侧虽已在 CreateOrder 堵死负数量，
	// 这里作为最后一道防线：任何非正金额的付款单都不允许进入余额扣款流程。
	// 必须排在余额比较、Begin 事务和任何 UpdateColumn 之前。
	if payment.Amount <= 0 {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UnableToCreatePaymentOrder"),
		})
		return
	}
	// 检查用户余额是否足够
	user, err := currentSite.GetUserInfoById(payment.UserId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UnableToCreatePaymentOrder"),
		})
		return
	}
	if user.Balance < payment.Amount {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("BalanceNotEnough"),
		})
		return
	}
	tx := currentSite.DB.Begin()
	// this is a pay order
	payment.PayWay = config.PayWayBalance
	payment.PaidTime = time.Now().Unix()
	payment.TerraceId = strconv.FormatInt(payment.PaidTime, 10)
	// 用 paid_time = 0 的条件更新抢占这张支付单：用户双击「余额支付」/前端重试会并发打进来，
	// 原来是无条件 Save，两次都会扣一次余额、记一条付款流水。
	res := tx.Model(&model.Payment{}).
		Where(dialect.Q(tx, "`id` = ? AND `paid_time` = 0"), payment.Id).
		Updates(map[string]interface{}{
			"pay_way":    payment.PayWay,
			"paid_time":  payment.PaidTime,
			"terrace_id": payment.TerraceId,
		})
	if res.Error != nil || res.RowsAffected == 0 {
		tx.Rollback()
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("PaymentFailed"),
		})
		return
	}
	if order.PaidTime > 0 || order.Status == config.OrderStatusRefunded {
		// 订单已被另一张支付单付掉/已退款：不能再扣一次余额
		tx.Rollback()
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("PaymentFailed"),
		})
		return
	}
	order.PaymentId = payment.PaymentId
	tx.Save(order)

	//生成用户支付记录
	tx.Model(user).Where("id = ?", user.Id).UpdateColumn("balance", gorm.Expr(dialect.Q(tx, "`balance` - ?"), payment.Amount))
	var userBalance int64
	tx.Model(&model.User{}).Where(dialect.Q(tx, "`id` = ?"), payment.UserId).Pluck("balance", &userBalance)
	//状态更改了，增加一条记录到用户
	finance := model.Finance{
		UserId:      payment.UserId,
		Direction:   config.FinanceOutput,
		Amount:      payment.Amount,
		AfterAmount: userBalance,
		Action:      config.FinanceActionBuy,
		OrderId:     payment.OrderId,
		Status:      1,
	}
	err = tx.Create(&finance).Error
	if err != nil {
		tx.Rollback()
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("PaymentFailed"),
		})
		return
	}
	tx.Commit()

	//支付成功逻辑处理
	err = currentSite.SuccessPaidOrder(order, payment)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("PaymentFailed"),
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("PaymentSuccessful"),
		"data": iris.Map{
			"payment_id": payment.PaymentId,
			"order_id":   order.OrderId,
			"status":     1,
		},
	})
}

// createXunhupayPayment 虎皮椒下单：网关返回跳转地址（手机端）与二维码图片地址（PC 端）。
//
// PC 端 `url` 官方已停用，只给 url_qrcode，所以两个都往回调数据里塞：
// 模板有 jump_url 就跳转、没有就拿 code_url 当 <img src>，与微信扫码支付同一套约定。
func createXunhupayPayment(ctx iris.Context, payment *model.Payment) {
	currentSite := provider.CurrentSite(ctx)
	account := currentSite.GetSingleValidPaymentAccount(config.PayWayXunhupay, payment.Amount)
	if account == nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UnableToCreatePaymentOrder"),
		})
		return
	}
	frontUrl := currentSite.System.BaseUrl
	if currentSite.System.FrontUrl != "" {
		frontUrl = currentSite.System.FrontUrl
	}

	payUrl, qrcodeUrl, err := currentSite.CreateXunhupayPayment(payment, account,
		currentSite.System.BaseUrl+"/notify/xunhupay/pay", frontUrl+"/account/index")
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.DB.Model(payment).UpdateColumn("payment_account_id", account.Id)

	data := iris.Map{
		"pay_way": config.PayWayXunhupay,
	}
	if payUrl != "" {
		data["jump_url"] = payUrl
	}
	if qrcodeUrl != "" {
		data["code_url"] = qrcodeUrl
		data["qrcode"] = qrcodeUrl
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": data,
	})
}

// createNowpaymentPayment NOWPayments 下单：创建发票，用户跳到托管页选币种付款。
func createNowpaymentPayment(ctx iris.Context, payment *model.Payment) {
	currentSite := provider.CurrentSite(ctx)
	account := currentSite.GetSingleValidPaymentAccount(config.PayWayNowpayment, payment.Amount)
	if account == nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UnableToCreatePaymentOrder"),
		})
		return
	}
	frontUrl := currentSite.System.BaseUrl
	if currentSite.System.FrontUrl != "" {
		frontUrl = currentSite.System.FrontUrl
	}

	invoice, err := currentSite.CreateNowpaymentInvoice(payment, account,
		currentSite.System.BaseUrl+"/notify/nowpayment/pay", frontUrl+"/account/index", frontUrl+"/account/index")
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.DB.Model(payment).UpdateColumn("payment_account_id", account.Id)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"pay_way":    config.PayWayNowpayment,
			"jump_url":   invoice.InvoiceUrl,
			"payment_id": string(invoice.Id),
			"amount":     payment.Amount,
			"currency":   provider.NowpaymentPriceCurrency(account),
		},
	})
}

// createWaffoPayment Waffo 下单：创建一次性支付订单，返回托管收银台 jump_url。
// paymentRequestId 用本地 payment.PaymentId，回调与主动查单都按它映射；acquiringOrderId 落 terrace_id。
func createWaffoPayment(ctx iris.Context, payment *model.Payment) {
	currentSite := provider.CurrentSite(ctx)
	account := currentSite.GetSingleValidPaymentAccount(config.PayWayWaffo, payment.Amount)
	if account == nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("UnableToCreatePaymentOrder"),
		})
		return
	}
	frontUrl := currentSite.System.BaseUrl
	if currentSite.System.FrontUrl != "" {
		frontUrl = currentSite.System.FrontUrl
	}

	notifyUrl := strings.TrimRight(currentSite.System.BaseUrl, "/") + "/notify/waffo/pay"
	created, err := currentSite.CreateWaffoOrder(payment, account, notifyUrl, frontUrl+"/account/index", frontUrl+"/account/index")
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	jumpUrl, err := created.CheckoutURL()
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	currentSite.DB.Model(payment).UpdateColumn("payment_account_id", account.Id)
	payment.PaymentAccountId = account.Id

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"pay_way":            config.PayWayWaffo,
			"jump_url":           jumpUrl,
			"payment_id":         payment.PaymentId,
			"acquiring_order_id": created.AcquiringOrderId,
			"amount":             payment.Amount,
			"currency":           provider.WaffoCurrency(account),
		},
	})
}

func ApiPaymentCheck(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	orderId := ctx.URLParam("order_id")
	order, err := currentSite.GetOrderInfoByOrderId(orderId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	if order.Status != config.OrderStatusWaiting {
		//支付成功
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  currentSite.TplTr("PaymentSuccessful"),
		})
		return
	}
	// 检查一次订单是否支付成功
	payment, err := currentSite.GetPaymentInfoByOrderId(order.OrderId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	_ = currentSite.TraceQuery(payment)
	if payment.PaidTime > 0 {
		//支付成功
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  currentSite.TplTr("PaymentSuccessful"),
		})
		return
	}

	for i := 0; i < 6; i++ {
		order, _ = currentSite.GetOrderInfoByOrderId(orderId)
		if order.Status != config.OrderStatusWaiting {
			//支付成功
			ctx.JSON(iris.Map{
				"code": config.StatusOK,
				"msg":  currentSite.TplTr("PaymentSuccessful"),
			})
			return
		}
		time.Sleep(1 * time.Second)
	}
	// 5秒内未支付成功，并且订单已经下单1分钟以上，则尝试查询一次接口检查支付情况
	if time.Now().Unix()-payment.CreatedTime > 60 {
		_ = currentSite.TraceQuery(payment)
		if payment.PaidTime > 0 {
			//支付成功
			ctx.JSON(iris.Map{
				"code": config.StatusOK,
				"msg":  currentSite.TplTr("PaymentSuccessful"),
			})
			return
		}
	}

	ctx.JSON(iris.Map{
		"code": config.StatusFailed,
		"msg":  currentSite.TplTr("Unpaid"),
	})
}

func ApiArchiveOrderCheck(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	archiveId := ctx.URLParamInt64Default("id", 0)
	userId := ctx.Values().GetUintDefault("userId", 0)

	archiveDetail, err := currentSite.GetArchiveById(archiveId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  "",
			"data": false,
		})
	}
	userGroup, _ := ctx.Values().Get("userGroup").(*model.UserGroup)
	archiveDetail = currentSite.CheckArchiveHasOrder(userId, archiveDetail, userGroup)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": archiveDetail.HasOrdered,
	})
	return
}

func ApiCheckArchivePassword(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.ArchivePasswordRequest
	var err error
	if err = ctx.ReadJSON(&req); err != nil {
		req.Id = ctx.PostValueInt64Default("id", 0)
		req.Password = ctx.PostValueTrim("password")
		if req.Id == 0 || len(req.Password) == 0 {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
	}

	archiveDetail, err := currentSite.GetArchiveById(req.Id)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	if len(archiveDetail.Password) == 0 || archiveDetail.Password == req.Password {
		var content string
		archiveData, err := currentSite.GetArchiveDataById(archiveDetail.Id)
		if err == nil {
			content = archiveData.Content
			// render
			if currentSite.Content.Editor == "markdown" {
				frontUrl := currentSite.System.BaseUrl
				if currentSite.System.FrontUrl != "" {
					frontUrl = currentSite.System.FrontUrl
				}
				content = library.MarkdownToHTML(archiveData.Content, frontUrl, currentSite.Content.FilterOutlink)
			}
		}
		detail := library.StructToMap(archiveDetail)
		detail["content"] = content
		detail["status"] = true
		delete(detail, "password")
		// extra
		archiveParams := currentSite.GetArchiveExtra(archiveDetail.ModuleId, archiveDetail.Id, true)
		for i := range archiveParams {
			if (archiveParams[i].Value == nil || archiveParams[i].Value == "") &&
				archiveParams[i].Type != config.CustomFieldTypeRadio &&
				archiveParams[i].Type != config.CustomFieldTypeCheckbox &&
				archiveParams[i].Type != config.CustomFieldTypeSelect {
				archiveParams[i].Value = archiveParams[i].Default
			}
			if archiveParams[i].FollowLevel && !archiveDetail.HasOrdered {
				delete(archiveParams, i)
			}
		}
		detail["extra"] = archiveParams
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  "",
			"data": detail,
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"status":  false,
			"content": "",
		},
	})
}

func ApiReviewPublish(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.OrderReviewRequest
	var err error
	if err = ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	userId := ctx.Values().GetUintDefault("userId", 0)
	var user *model.User
	if userId > 0 {
		user, err = currentSite.GetUserInfoById(userId)
		if err == nil {
			req.UserName = user.RealName
			req.Email = user.Email
		}
	}
	var order *model.Order
	if req.OrderId != "" {
		order, err = currentSite.GetOrderInfoByOrderId(req.OrderId)
		if err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		if order.UserId != userId {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("NoPermission"),
			})
			return
		}
		if order.HasReview == 1 {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("OrderStatusError"),
			})
			return
		}
	}

	if req.Score == 0 {
		req.Score = 5
	}

	review := request.OrderReviewRequest{
		UserId:       userId,
		OrderId:      req.OrderId,
		ArchiveId:    req.ArchiveId,
		ArchiveSkuId: req.ArchiveSkuId,
		Ip:           ctx.RemoteAddr(),
		UserName:     req.UserName,
		Email:        req.Email,
		Score:        req.Score,
		Content:      req.Content,
		Images:       req.Images,
		Status:       0,
	}
	if userId > 0 {
		review.Status = 1
	}

	if order != nil {
		for _, v := range order.Details {
			newItem := review
			newItem.ArchiveId = v.GoodsId
			newItem.ArchiveSkuId = v.GoodsSkuId
			_, err = currentSite.SaveOrderReview(&newItem)
			if err != nil {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  err.Error(),
				})
				return
			}
		}
	} else {
		_, err = currentSite.SaveOrderReview(&review)
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "OK",
	})
}

func ApiReviewPraise(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.OrderReviewRequest
	var err error
	if err = ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	userId := ctx.Values().GetIntDefault("userId", 0)
	review, err := currentSite.GetOrderReview(uint(req.Id))
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	review = provider.SanitizePublicReview(review)
	// 检查是否点赞过
	_, err = currentSite.AddReviewPraise(uint(userId), int64(review.Id), review.ArchiveId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	review.VoteCount += 1
	review.Active = true

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("LikeSuccessfully"),
		"data": review,
	})
}

func ApiGetShippingInfo(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.Shipping,
	})
}

// ApiGetOrderCustomForm 获取订单自定义表单，表单已经在订单详情中，因此返回整个订单
func ApiGetOrderCustomForm(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	orderId := ctx.URLParam("order_id")
	code := ctx.URLParam("code")
	if orderId == "" {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("OrderIdRequired"),
		})
		return
	}

	order, err := currentSite.GetOrderInfoByOrderId(orderId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("OrderDoesNotExist"),
		})
		return
	}

	// 订单支付了才可以提交
	if order.Status != config.OrderStatusPaid {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("OrderStatusError"),
		})
		return
	}
	// 验证code
	verifyCode := library.Md5(order.OrderId + order.PaymentId + strconv.FormatInt(int64(order.Id), 10))
	if code != verifyCode {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("InvalidCode"),
		})
		return
	}

	user, err := currentSite.GetUserInfoById(order.UserId)
	if err != nil {
		user = &model.User{}
	}

	type CustomFormItem struct {
		Id          int64                `json:"id"`
		Title       string               `json:"title"`
		OrderFields []config.CustomField `json:"order_fields"`
	}

	type CustomForm struct {
		Details       []CustomFormItem `json:"details"`
		OrderId       string           `json:"order_id"`
		User          *model.User      `json:"user"`
		ResetPassword bool             `json:"reset_password"` // 要求用户重置密码
	}

	var customForm = CustomForm{
		OrderId:       orderId,
		User:          user,
		ResetPassword: user.ResetPassword,
	}
	var idMap = map[int64]bool{}
	for _, v := range order.Details {
		if _, ok := idMap[v.GoodsId]; ok {
			continue
		}
		idMap[v.GoodsId] = true
		if len(v.OrderFields) > 0 {
			detail := CustomFormItem{
				Id:          int64(v.Id),
				OrderFields: v.OrderFields,
			}
			if v.Goods != nil {
				detail.Title = v.Goods.Title
			}
			customForm.Details = append(customForm.Details, detail)
		}
	}

	if len(customForm.Details) == 0 {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("OrderDoesNotHaveCustomForm"),
		})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": customForm,
	})
}

func ApiSaveOrderCustomForm(ctx iris.Context) {
	currentSite := provider.CurrentSite(ctx)
	var req request.OrderRequest
	var err error
	if err = ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 更新订单自定义表单
	order, err := currentSite.GetOrderInfoByOrderId(req.OrderId)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("OrderDoesNotExist"),
		})
		return
	}
	// 订单支付了才可以提交
	if order.Status != config.OrderStatusPaid {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("OrderStatusError"),
		})
		return
	}

	// 验证code
	verifyCode := library.Md5(order.OrderId + order.PaymentId + strconv.FormatInt(int64(order.Id), 10))
	if req.Code != verifyCode {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  currentSite.TplTr("InvalidCode"),
		})
		return
	}

	user, err := currentSite.GetUserInfoById(order.UserId)
	if err != nil {
		user = &model.User{}
	}

	if user.ResetPassword && req.Password != "" {
		req.Password = strings.TrimSpace(req.Password)
		if len(req.Password) < 6 {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  currentSite.TplTr("PasswordTooShort"),
			})
			return
		}
		// 更新密码
		_ = user.EncryptPassword(req.Password)
		user.ResetPassword = false
		provider.SaveUserWithoutIntegral(currentSite.DB, user)
	}

	for _, val := range req.Details {
		if val.OrderExtra != nil {
			var detail model.OrderDetail
			err = currentSite.DB.Where(dialect.Q(currentSite.DB, "`order_id` = ? AND id = ?"), order.OrderId, val.Id).Take(&detail).Error
			if err != nil {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  currentSite.TplTr("OrderUpdateFailed"),
				})
				return
			}
			// 开始更新
			detail.OrderExtra = val.OrderExtra
			err = currentSite.DB.Model(&detail).Update("order_extra", detail.OrderExtra).Error
			if err != nil {
				ctx.JSON(iris.Map{
					"code": config.StatusFailed,
					"msg":  currentSite.TplTr("OrderUpdateFailed"),
				})
				return
			}
		}
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  currentSite.TplTr("UpdateSuccessfully"),
	})
}
