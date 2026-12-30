package manageController

import (
	"encoding/json"
	"time"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/library"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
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

// PluginGeoSeedCandidates 返回三份旧配置对每个实体字段的说法，供逐字段选择。
//
// 只读，不改任何配置：迁移是不可逆地改写站点对外事实，必须由管理员显式提交。
func PluginGeoSeedCandidates(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	setting := currentSite.GetGeoSetting()
	choices := setting.SeedChoices
	if choices == nil {
		choices = map[string]string{}
	}
	skipped := setting.SeedSkipped
	if skipped == nil {
		skipped = []string{}
	}

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": iris.Map{
			"resolved":    setting.SeedsResolved,
			"resolved_at": setting.SeedsResolvedAt,
			"seed_source": setting.SeedSource,
			"choices":     choices,
			"skipped":     skipped,
			"fields":      currentSite.GeoSeedCandidates(),
		},
	})
}

// PluginApplyGeoSeed 按前端逐字段的选择写入实体配置，并标记迁移已确认。
func PluginApplyGeoSeed(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req struct {
		Choices map[string]string `json:"choices"`
	}
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	w2 := provider.GetWebsite(currentSite.Id)
	skipped, err := w2.ApplyGeoSeed(req.Choices, time.Now().Unix())
	if err != nil {
		// 把「哪些字段选的来源是空的」一起回给前端：只说失败，管理员不知道该改哪一列。
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
			"data": iris.Map{"skipped": skipped},
		})
		return
	}
	// 迁移即启用：管理员确认过逐字段取值，说明这份实体就是要用的那份。
	if w2.PluginGeo != nil {
		w2.PluginGeo.Open = true
	}
	if err := currentSite.SaveSettingValue(provider.GeoSettingKey, w2.PluginGeo); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}

	currentSite.AddAdminLog(ctx, "完成 GEO 实体配置首次迁移")

	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("ConfigurationUpdated"),
		"data": iris.Map{
			"skipped":  skipped,
			"resolved": true,
		},
	})
}

// PluginGeoAiStructure 用现有 AI 引擎生成可插入正文的结构片段。
//
// 只生成、不保存：结果由用户在编辑器里核对并确认后，走正常的文档保存
// 流程落库。这样「AI 生成」永远不绕过人工确认，来源也不会被自动当成已核实。
func PluginGeoAiStructure(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoAiRequest
	if err := ctx.ReadJSON(&req); err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	result, err := currentSite.GenerateGeoStructure(req.Kind, req.Title, req.Content)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusFailed,
			"msg":  err.Error(),
		})
		return
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "已生成，请核对后插入正文",
		"data": result,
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

// PluginGeoAuditReports 返回近期审计历史摘要，详情按 id 再取 /report/:id。
func PluginGeoAuditReports(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	limit := ctx.URLParamIntDefault("limit", 20)
	rows, err := currentSite.ListGeoAudits(limit)
	if err != nil {
		ctx.JSON(iris.Map{
			"code": config.StatusOK,
			"msg":  "",
			"data": []iris.Map{},
		})
		return
	}
	list := make([]iris.Map, 0, len(rows))
	for i := range rows {
		row := rows[i]
		list = append(list, iris.Map{
			"id":            row.Id,
			"created_time":  row.CreatedTime,
			"score":         row.Score,
			"grade":         row.Grade,
			"veto_failed":   row.VetoFailed,
			"check_version": row.CheckVersion,
			"duration_ms":   row.DurationMs,
			"base_url":      row.BaseUrl,
			"status":        row.Status,
			"fail_reason":   row.FailReason,
		})
	}
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  "",
		"data": list,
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
