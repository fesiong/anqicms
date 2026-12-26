package manageController

import (
	"log"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
)

type onboardingDismissRequest struct {
	Dismissed *bool `json:"dismissed"`
}

// GetOnboarding 获取当前站点的新手任务清单状态。
func GetOnboarding(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	adminId := ctx.Values().GetUintDefault("adminId", 0)
	status, err := currentSite.GetOnboardingStatus(adminId)
	if err != nil {
		log.Println("获取新手任务清单失败：", err)
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": status,
	})
}

// SetOnboardingDismissed 收起/恢复当前管理员的新手任务清单。
func SetOnboardingDismissed(ctx iris.Context) {
	var req onboardingDismissRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	if req.Dismissed == nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  "dismissed is required",
		})
		return
	}
	adminId := ctx.Values().GetUintDefault("adminId", 0)
	if adminId == 0 {
		ctx.JSON(iris.Map{
			"code": config.StatusNoAccess,
			"msg":  "未获取到当前管理员信息",
		})
		return
	}
	currentSite := provider.CurrentSubSite(ctx)
	if err := currentSite.SetOnboardingDismissed(adminId, *req.Dismissed); err != nil {
		log.Println("保存新手任务清单收起状态失败：", err)
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"dismissed": *req.Dismissed,
		},
	})
}
