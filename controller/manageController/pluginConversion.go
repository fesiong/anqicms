package manageController

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/kataras/iris/v12"
	"gorm.io/gorm"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/library/dialect"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// 广告转化归因与回传（P2）管理端接口。
// 所有设置端点走部分更新语义：GET 掩码回显 token，POST 掩码/空值沿用真值。

// GetConversionSetting 返回站点转化归因配置（平台 token 掩码回显）。
func GetConversionSetting(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	cfg := config.MaskConversionSecrets(*currentSite.GetConversionSetting())
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": cfg,
	})
}

// mergeConversionConfig 按 json tag 部分更新配置，并逐平台合并，避免只改一个平台时
// 把其它平台的 token/extra 清空；token 哨兵用合并前的真值基底回填。
func mergeConversionConfig(body []byte, base *config.PluginConversionConfig) (config.PluginConversionConfig, config.PluginConversionConfig, error) {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return config.PluginConversionConfig{}, config.PluginConversionConfig{}, err
	}
	target := *base.DeepCopy()
	incoming := *base.DeepCopy()
	incoming.Platforms = map[string]config.ConversionPlatformConfig{}
	rest := make(map[string]json.RawMessage, len(payload))
	for k, v := range payload {
		if k != "platforms" {
			rest[k] = v
		}
	}
	if err := library.MergeJSONPayload(rest, &target); err != nil {
		return config.PluginConversionConfig{}, config.PluginConversionConfig{}, err
	}
	if raw, ok := payload["platforms"]; ok {
		var platforms map[string]json.RawMessage
		if err := json.Unmarshal(raw, &platforms); err != nil {
			return config.PluginConversionConfig{}, config.PluginConversionConfig{}, err
		}
		for name, platformRaw := range platforms {
			if !config.IsConversionPlatform(name) {
				continue
			}
			var reqPC config.ConversionPlatformConfig
			if err := json.Unmarshal(platformRaw, &reqPC); err != nil {
				return config.PluginConversionConfig{}, config.PluginConversionConfig{}, err
			}
			incoming.Platforms[name] = reqPC
			merged := base.Platforms[name]
			var pm map[string]json.RawMessage
			if err := json.Unmarshal(platformRaw, &pm); err != nil {
				return config.PluginConversionConfig{}, config.PluginConversionConfig{}, err
			}
			// extra 是 map：按 key 合并，避免只改一个附加参数时清空其它平台特有条带。
			if extraRaw, ok := pm["extra"]; ok {
				var incomingExtra map[string]string
				if err := json.Unmarshal(extraRaw, &incomingExtra); err != nil {
					return config.PluginConversionConfig{}, config.PluginConversionConfig{}, err
				}
				mergedExtra := make(map[string]string, len(base.Platforms[name].Extra)+len(incomingExtra))
				for k, v := range base.Platforms[name].Extra {
					mergedExtra[k] = v
				}
				for k, v := range incomingExtra {
					k = strings.TrimSpace(strings.ToLower(k))
					if k == "" || v == "" {
						continue
					}
					mergedExtra[k] = v
				}
				delete(pm, "extra")
				merged.Extra = mergedExtra
			}
			if err := library.MergeJSONPayload(pm, &merged); err != nil {
				return config.PluginConversionConfig{}, config.PluginConversionConfig{}, err
			}
			target.Platforms[name] = merged
		}
	}
	target.Normalize()
	config.ApplyConversionSecretSentinels(&target, base, &incoming)
	return target, incoming, nil
}

// SaveConversionSetting 保存站点转化归因配置（部分更新 + token 哨兵回写保护）。
func SaveConversionSetting(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req config.PluginConversionConfig
	// 具名 ReadJSON 供 apicatalog 生成参数 schema；合并使用原始请求体。
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	body, err := ctx.GetBody()
	if err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	base := currentSite.GetConversionSetting().DeepCopy()
	merged, _, err := mergeConversionConfig(body, base)
	if err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	if err := currentSite.SaveConversionSetting(&merged); err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	// 同步注册表站点副本，避免多站点场景下读取到旧配置。
	if w2 := provider.GetWebsite(currentSite.Id); w2 != nil {
		_ = w2.SaveConversionSetting(&merged)
	}
	currentSite.AddAdminLog(ctx, "保存转化归因设置")
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "保存成功",
		"data": config.MaskConversionSecrets(merged),
	})
}

// GetConversionSummary 返回转化归因对账摘要（线索/有效线索/订单/归因/回传）。
func GetConversionSummary(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": currentSite.GetConversionSummary(startDay, endDay),
	})
}

// GetConversionAttributionList 分页查询归因结果。
func GetConversionAttributionList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	startDay, endDay := statisticRangeFromContext(ctx, currentSite)
	rows, total := currentSite.GetConversionAttributionList(
		startDay, endDay,
		ctx.URLParam("platform"), ctx.URLParam("conversion_name"), ctx.URLParam("status"), ctx.URLParam("keyword"),
		ctx.URLParamIntDefault("current", 1), ctx.URLParamIntDefault("pageSize", 20),
	)
	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"data":  rows,
		"total": total,
	})
}

// GetConversionPostbackList 分页查询平台回传账本。
func GetConversionPostbackList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	rows, total := currentSite.GetConversionPostbackList(
		ctx.URLParam("status"), ctx.URLParam("platform"),
		uint(ctx.URLParamIntDefault("lead_id", 0)), uint(ctx.URLParamIntDefault("order_id", 0)),
		ctx.URLParamIntDefault("current", 1), ctx.URLParamIntDefault("pageSize", 20),
	)
	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"data":  rows,
		"total": total,
	})
}

// RetryConversionPostback 重试一条失败/跳过的回传（复用原 event_id）。
func RetryConversionPostback(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ConversionPostbackRetryRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	if err := currentSite.RetryConversionPostback(req.Id); err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	currentSite.AddAdminLog(ctx, "重试转化回传")
	ctx.JSON(iris.Map{"code": config.StatusOK, "msg": "已重新入队"})
}

// MarkConversionLead 后台人工标记留言有效/无效（qualify_lead / disqualify_lead）。
func MarkConversionLead(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.ConversionLeadMarkRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	if req.Id == 0 || currentSite.DB == nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": "留言不存在"})
		return
	}
	var gb model.Guestbook
	if err := currentSite.DB.Where(dialect.Q(currentSite.DB, "`id` = ?"), req.Id).Take(&gb).Error; err != nil {
		msg := "留言不存在"
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			msg = err.Error()
		}
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": msg})
		return
	}
	userId := ctx.Values().GetUintDefault("userId", 0)
	if err := currentSite.MarkConversionLead(&gb, req.Stage, req.Reason, userId, time.Now()); err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	currentSite.AddAdminLog(ctx, "标记线索"+strings.ToUpper(strings.TrimSpace(req.Stage)))
	ctx.JSON(iris.Map{"code": config.StatusOK, "msg": "保存成功"})
}

// GetConversionConsentList 分页查询同意记录账本。
func GetConversionConsentList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	rows, total := currentSite.GetConversionConsentList(
		ctx.URLParam("state"),
		ctx.URLParamIntDefault("current", 1), ctx.URLParamIntDefault("pageSize", 20),
	)
	ctx.JSON(iris.Map{
		"code":  config.StatusOK,
		"msg":   "",
		"data":  rows,
		"total": total,
	})
}
