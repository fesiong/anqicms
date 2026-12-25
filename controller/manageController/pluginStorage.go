package manageController

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/provider"
)

// PluginStorageConfig 获取当前站点的存储插件配置。
// 敏感凭据不回显明文：统一替换为固定哨兵，前端原样回传表示沿用库中真值。
func PluginStorageConfig(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	setting := config.MaskStorageSecrets(currentSite.PluginStorage)

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": setting,
	})
}

// PluginStorageConfigForm 保存存储插件配置并重新初始化存储桶。
func PluginStorageConfigForm(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var raw config.PluginStorageConfig
	if err := ctx.ReadJSON(&raw); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 部分更新：以现值为基底，仅覆盖请求体中显式出现的字段，未传字段保持原配置。
	body, err := ctx.GetBody()
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	w2 := provider.GetWebsite(currentSite.Id)
	if w2 == nil {
		w2 = currentSite
	}
	// base 必须是合并前的真值基底：前端回传的哨兵会在合并时覆盖合并结果里的密钥，
	// 若拿合并结果回写，等于把 ****** 当成真密钥落库（保存成功但之后连不上）。
	base := config.PluginStorageConfig{}
	if w2.PluginStorage != nil {
		base = *w2.PluginStorage
	}
	req := base
	if err := library.MergeJSONPayload(payload, &req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	config.ApplyStorageSecretSentinels(&req, &base, &raw)

	if w2.PluginStorage == nil {
		w2.PluginStorage = &config.PluginStorageConfig{}
	}
	w2.PluginStorage.StorageUrl = strings.TrimRight(req.StorageUrl, "/")
	w2.PluginStorage.StorageType = req.StorageType
	w2.PluginStorage.KeepLocal = req.KeepLocal
	// 凭据整体拷贝（值拷贝 + 路径归一化）：以前这里是 30 多行逐字段赋值，
	// 每加一个厂商字段就要补一行，漏补就是「保存成功但凭据没生效」的静默失效。
	req.PluginStorageCredentials.AssignTo(&w2.PluginStorage.PluginStorageCredentials)

	err = w2.SaveSettingValue(provider.StorageSettingKey, w2.PluginStorage)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("UpdateStorageConfiguration"))
	w2.InitBucket()

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ConfigurationUpdated"),
	})
}

// PluginStorageUploadFile SSH 私钥上传接口，上传 SSH 私钥
//
// 参数说明：
//   - 表单参数 "file": SSH 私钥文件。
func PluginStorageUploadFile(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)

	file, _, err := ctx.FormFile("file")
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	defer file.Close()
	fileName := "ssh_private_key.key"
	filePath := currentSite.DataPath + "cert/" + fileName
	buff, err := io.ReadAll(file)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("ReadFailed"),
		})
		return
	}

	err = os.MkdirAll(filepath.Dir(filePath), os.ModePerm)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("DirectoryCreationFailed"),
		})
		return
	}
	err = os.WriteFile(filePath, buff, 0644)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  ctx.Tr("FileSaveFailed"),
		})
		return
	}
	currentSite.PluginStorage.SSHPrivateKey = fileName

	err = currentSite.SaveSettingValue(provider.StorageSettingKey, currentSite.PluginStorage)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	currentSite.AddAdminLog(ctx, ctx.Tr("UploadSshCertificateFileLog", fileName))

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("FileUploadCompleted"),
		"data": fileName,
	})
}
