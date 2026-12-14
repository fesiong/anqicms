package manageController

import (
	"encoding/json"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
)

// PluginGetGeoSetting 获取 GEO 实体配置。
func PluginGetGeoSetting(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	setting := currentSite.GetGeoSetting()

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": setting,
	})
}

// PluginSaveGeoSetting 保存 GEO 实体配置。
//
// 部分更新语义：未传的字段保持现值。实体配置字段多、前端分块，
// 整包覆盖会让「只想改电话」的一次保存把资质与人工判读结论清空。
func PluginSaveGeoSetting(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req config.PluginGeoConfig
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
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
	base := currentSite.GetGeoSetting()
	req = *base
	if err := library.MergeJSONPayload(payload, &req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	// 人工判读结论要带确认时间：报告是快照，复测时得能看出「这条是谁什么时候
	// 确认的」。前端不传时间，这里统一补，避免各页面各写一遍。
	now := time.Now().Unix()
	for id, review := range req.Manual {
		if review.Verdict == "" {
			continue
		}
		review.UpdatedAt = now
		req.Manual[id] = review
	}
	// 该站只有一个实体配置；即便原来没开启，保存一次就视为已配置。
	w2 := provider.GetWebsite(currentSite.Id)
	w2.PluginGeo = &req
	if err := currentSite.SaveSettingValue(provider.GeoSettingKey, w2.PluginGeo); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	currentSite.AddAdminLog(ctx, "更新 GEO 实体配置")

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ConfigurationUpdated"),
		"data": req,
	})
}

// PluginGeoAudit 触发一次 GEO 就绪度审计（异步）。
func PluginGeoAudit(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	if currentSite.GeoAuditBaseURL() == "" {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  "站点地址为空：请先在系统设置或 GEO 实体配置里填写网站地址",
		})
		return
	}
	if !currentSite.StartGeoAudit() {
		// 已在跑：不重复启动，也不重置进度，仍按成功返回并提示进行中。
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  "审计进行中",
			"data": iris.Map{"building": true},
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "审计已开始",
		"data": iris.Map{"building": true},
	})
}

// PluginGetGeoAuditStatus 获取审计状态。
func PluginGetGeoAuditStatus(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	status := currentSite.GetGeoAuditStatus()
	if status == nil {
		// 本进程还没跑过：返回「没有进行中的任务」，而不是报错。
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  "",
			"data": iris.Map{"status": 0, "percent": 0, "building": false},
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"status":   status.Status,
			"stage":    status.Stage,
			"percent":  status.Percent,
			"current":  status.Current,
			"total":    status.Total,
			"audit_id": status.AuditId,
			"msg":      status.Msg,
			"building": status.Status == 1,
		},
	})
}

// PluginGeoAuditLatest 返回最近一次审计报告；没有记录时返回空数据而不是错误，
// 前端首屏要靠它决定显示「还没跑过」还是报告详情。
func PluginGeoAuditLatest(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	row, err := currentSite.LatestGeoAudit()
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  "",
			"data": nil,
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": geoAuditView(row),
	})
}

// PluginGeoAuditReport 按 ID 返回历史报告。
func PluginGeoAuditReport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	id := ctx.Params().GetUintDefault("id", 0)
	row, err := currentSite.GetGeoAuditById(id)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  "报告不存在",
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": geoAuditView(row),
	})
}

// geoAuditView 把表记录展开成前端可直接消费的结构。
//
// JSON 列在这里解析一次：前端拿到的是数组而不是字符串，
// 避免每个页面各写一遍 JSON.parse（写错就是整页白屏）。
func geoAuditView(row *model.GeoAudit) iris.Map {
	var dimensions, results, samples interface{}
	if row.DimensionScores != "" {
		if err := json.Unmarshal([]byte(row.DimensionScores), &dimensions); err != nil {
			dimensions = []interface{}{}
		}
	}
	if row.Results != "" {
		if err := json.Unmarshal([]byte(row.Results), &results); err != nil {
			results = []interface{}{}
		}
	}
	if row.Samples != "" {
		if err := json.Unmarshal([]byte(row.Samples), &samples); err != nil {
			samples = map[string]interface{}{}
		}
	}
	return iris.Map{
		"id":            row.Id,
		"created_time":  row.CreatedTime,
		"score":         row.Score,
		"grade":         row.Grade,
		"veto_failed":   row.VetoFailed,
		"dimensions":    dimensions,
		"results":       results,
		"samples":       samples,
		"check_version": row.CheckVersion,
		"html_hash":     row.HtmlHash,
		"duration_ms":   row.DurationMs,
		"base_url":      row.BaseUrl,
		"status":        row.Status,
		"fail_reason":   row.FailReason,
	}
}
