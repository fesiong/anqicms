package manageController

import (
	"log"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// SettingRobotsPreset 切换 robots 预设档位（R-1001~R-1005）。
//
// 参数说明：
//   - 请求体 "preset": 预设档位，custom（不动）/ geo_open / all_block。
//
// 预设只写 System.BanSpider 与 System.SpiderBanKinds 两个既有开关，
// 落库后同步已保存的自动生成版 robots.txt（用户手写内容不动）。
func SettingRobotsPreset(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.RobotsPresetRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	oldAutoRobots := provider.BuildAutoRobots(currentSite)
	changed, err := provider.ApplyRobotsPreset(currentSite.System, req.Preset)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	if changed {
		if err := currentSite.SaveSettingValue(provider.SystemSettingKey, currentSite.System); err != nil {
			ctx.JSON(iris.Map{
				"code": config.StatusFailed,
				"msg":  err.Error(),
			})
			return
		}
		if provider.BuildAutoRobots(currentSite) != oldAutoRobots {
			if err := currentSite.SyncAutoRobots(oldAutoRobots); err != nil {
				log.Printf("site %d: sync robots after preset change failed: %v", currentSite.Id, err)
			}
		}
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("UpdateSystemConfiguration"))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ConfigurationUpdated"),
		"data": iris.Map{
			"preset":           provider.RobotsPresetOptions,
			"ban_spider":       currentSite.System.BanSpider,
			"spider_ban_kinds": currentSite.System.SpiderBanKinds,
		},
	})
}
