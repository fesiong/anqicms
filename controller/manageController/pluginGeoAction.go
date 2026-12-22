package manageController

import (
	"fmt"

	"github.com/kataras/iris/v12"
	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/provider"
	"kandaoni.com/anqicms/request"
)

// PluginGeoActionList 获取 GEO 整改任务列表。
//
// 参数说明：
//   - 查询参数 current: 当前页码，默认 1
//   - 查询参数 pageSize: 每页数量，默认 20，最大 100
//   - 查询参数 status: 状态筛选（0 待办 / 1 进行中 / 2 完成 / 3 忽略），空=全部
//   - 查询参数 priority: 优先级筛选（1 低 / 2 普通 / 3 高），0=全部
//   - 查询参数 source_type: 来源类型筛选（audit/question/sample/source/manual），空=全部
//   - 查询参数 owner_admin_id: 负责人管理员 ID 筛选
//   - 查询参数 audit_id: 关联审计报告 ID 筛选
//   - 查询参数 question_id: 关联问题 ID 筛选
//   - 查询参数 sample_id: 关联样本 ID 筛选
//   - 查询参数 source_id: 关联信源 ID 筛选
//   - 查询参数 due: 到期筛选（1 已到期；0 未到期），空=全部
//   - 查询参数 keyword: 标题 / 说明关键词（LIKE 模糊匹配）
//   - 查询参数 order_by: 排序字段（updated_time/created_time/due_at/priority）
//   - 查询参数 order: 排序方向（asc/desc），默认 updated_time desc, id desc
func PluginGeoActionList(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	rawStatus := ctx.URLParam("status")
	rawPriority := ctx.URLParam("priority")
	rawSourceType := ctx.URLParam("source_type")
	rawOwnerAdminId := ctx.URLParam("owner_admin_id")
	rawAuditId := ctx.URLParam("audit_id")
	rawQuestionId := ctx.URLParam("question_id")
	rawSampleId := ctx.URLParam("sample_id")
	rawSourceId := ctx.URLParam("source_id")
	rawDue := ctx.URLParam("due")
	current, pageSize := geoPage(ctx.URLParamIntDefault("current", 1), ctx.URLParamIntDefault("pageSize", 20))

	filter := provider.GeoActionListFilter{
		Keyword:    ctx.URLParam("keyword"),
		OrderBy:    ctx.URLParam("order_by"),
		Order:      ctx.URLParam("order"),
		Current:    current,
		PageSize:   pageSize,
		SourceType: rawSourceType,
	}
	var err error
	if filter.Status, err = geoOptInt(rawStatus, "status"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.Priority, err = geoOptInt(rawPriority, "priority"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.OwnerAdminId, err = geoOptUint(rawOwnerAdminId, "owner_admin_id"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.AuditId, err = geoOptUint(rawAuditId, "audit_id"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.QuestionId, err = geoOptUint(rawQuestionId, "question_id"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.SampleId, err = geoOptUint(rawSampleId, "sample_id"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.SourceId, err = geoOptUint(rawSourceId, "source_id"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.Due, err = geoOptInt(rawDue, "due"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}

	list, total, err := currentSite.GetGeoActionItemList(filter)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	ctx.JSON(geoMonitorOKTotal(total, list))
}

// PluginGeoActionSave 新建 / 编辑 GEO 整改任务（id=0 新建，id>0 部分更新）。
//
// 参数说明：
//   - 请求体 id: 任务 ID；0 为新建
//   - 请求体 source_type: 来源类型（audit/question/sample/source/manual），新建默认 manual
//   - 请求体 audit_id: 关联审计报告 ID
//   - 请求体 check_id: 审计检查项标识，最长 16 字符
//   - 请求体 question_id: 关联问题 ID
//   - 请求体 sample_id: 关联样本 ID
//   - 请求体 source_id: 关联信源 ID
//   - 请求体 title: 标题，1-255 字符
//   - 请求体 detail: 任务说明（纯文本）
//   - 请求体 suggestion: 处理建议，最长 1000 字符
//   - 请求体 priority: 优先级（1 低 / 2 普通 / 3 高），默认 2
//   - 请求体 status: 状态（0 待办 / 1 进行中 / 2 完成 / 3 忽略），默认 0
//   - 请求体 owner_admin_id: 负责人管理员 ID
//   - 请求体 due_at: 截止时间（Unix 秒），0 表示未设置
//   - 请求体 done_at: 完成时间（Unix 秒），0 表示未完成
//   - 请求体 result_note: 结果备注，最长 1000 字符
func PluginGeoActionSave(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoActionSave
	fields, err := geoRawFields(ctx, &req)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if !readJSONPayload(ctx, &req) {
		return
	}
	adminId := ctx.Values().GetUintDefault("adminId", 0)
	saved, err := currentSite.SaveGeoActionItem(&req, fields, adminId)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	currentSite.AddAdminLog(ctx, fmt.Sprintf("保存 GEO 整改任务 #%d", saved.Id))
	ctx.JSON(iris.Map{
		"code": config.StatusOK,
		"msg":  ctx.Tr("SaveSuccessfully"),
		"data": saved,
	})
}

// PluginGeoActionStatus 批量修改 GEO 整改任务状态（单个 id 或 ids 列表，合并去重）。
//
// 参数说明：
//   - 请求体 id: 单个任务 ID（与 ids 二选一，可同时传）
//   - 请求体 ids: 任务 ID 列表，合并去重后最多 500 个
//   - 请求体 status: 目标状态（0 待办 / 1 进行中 / 2 完成 / 3 忽略）；置为完成且 done_at=0 时自动补完成时间
func PluginGeoActionStatus(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoActionStatus
	if !readJSONPayload(ctx, &req) {
		return
	}
	updated, err := currentSite.SetGeoActionItemsStatus(req.Id, req.Ids, req.Status)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	currentSite.AddAdminLog(ctx, fmt.Sprintf("批量修改 GEO 整改任务状态为 %d，共 %d 条", req.Status, updated))
	ctx.JSON(geoMonitorOK(iris.Map{"updated": updated}))
}

// PluginGeoQuestionBrief 基于问题生成内容片段（只生成不保存）。
//
// 注意：本接口会把问题标题与正文发送到站点配置的 AI 引擎；结果不会自动落库，
// 必须由人工核对后再使用。FAQ 写入页面时请使用 schema_role=faq 的字段，
// 才能被 JSON-LD 生成 FAQPage。
//
// 参数说明：
//   - 请求体 question_id: 关联问题 ID
//   - 请求体 kind: 生成类型（answer_block/key_points/faq/sources）
//   - 请求体 title: 覆盖标题，可空；空则用问题原文
//   - 请求体 content: 覆盖正文，可空；空则用关联有效已确认样本拼装
func PluginGeoQuestionBrief(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	var req request.GeoQuestionBrief
	if !readJSONPayload(ctx, &req) {
		return
	}
	result, err := currentSite.GenerateGeoQuestionBrief(&req)
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	ctx.JSON(geoMonitorOK(result))
}
