package manageController

import (
	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
)

// PluginTestTranslateConfig 用请求体里当前填写的翻译配置试译一句文本。
// 不落库、不写翻译缓存；请求体就是表单当前值，未保存也能测。
func PluginTestTranslateConfig(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req config.PluginTranslateConfig
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}

	var aiCfg *config.AiGenerateConfig
	if currentSite != nil && currentSite.AiGenerateConfig != nil {
		// 值拷贝：试调不得改动站点运行时对象（如把 key 标记成 invalid）。
		copied := *currentSite.AiGenerateConfig
		aiCfg = &copied
	}

	result, err := provider.TestTranslateConfig(req, aiCfg)
	if err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "连接成功",
		"data": iris.Map{"result": result},
	})
}

// SettingAiTest 用请求体里当前填写的 AI 接口配置发一次最小请求。
// 与保存端点解耦：测试失败不会改 ApiValid，也不会把填写的 key 标记失效。
func SettingAiTest(ctx iris.Context) {
	var req struct {
		Write *config.AiGenerateConfig `json:"write"`
	}
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}
	if req.Write == nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": "请填写 AI 接口配置"})
		return
	}

	result, err := provider.TestAiGenerateConfig(*req.Write)
	if err != nil {
		ctx.JSON(iris.Map{"code": config.StatusFailed, "msg": err.Error()})
		return
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "连接成功",
		"data": iris.Map{"result": result},
	})
}
