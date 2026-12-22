package manageController

import (
	"fmt"
	"net/http"

	"github.com/kataras/iris/v12"

	"kandaoni.com/anqicms/provider"
)

// geoSourceImportMaxBytes 信源 CSV 导入上限 5MB（规格 5.6）。
const geoSourceImportMaxBytes = 5 << 20

// PluginGeoSourceExport 按筛选条件导出站外信源台账 CSV。
//
// 参数说明：
//   - 查询参数 keyword: 标题 / URL 关键词
//   - 查询参数 source_type: 信源类型筛选
//   - 查询参数 publish_status: 发布状态筛选
//   - 查询参数 status: 状态筛选（1 启用/2 归档）
//   - 查询参数 cited: 是否被有效已确认样本引用（1/0）
//   - 查询参数 question_id: 关联问题 ID 筛选
//   - 查询参数 due: 设为 1 只返回到期复查的信源
//   - 查询参数 order_by: 排序字段（updated_time/created_time/next_review_at）
//   - 查询参数 order: 排序方向（asc/desc）
func PluginGeoSourceExport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	rawPublishStatus := ctx.URLParam("publish_status")
	rawStatus := ctx.URLParam("status")
	rawCited := ctx.URLParam("cited")
	rawQuestionId := ctx.URLParam("question_id")
	rawDue := ctx.URLParam("due")
	filter := provider.GeoSourceListFilter{
		Keyword:    ctx.URLParam("keyword"),
		SourceType: ctx.URLParam("source_type"),
		OrderBy:    ctx.URLParam("order_by"),
		Order:      ctx.URLParam("order"),
	}
	var err error
	if filter.PublishStatus, err = geoOptInt(rawPublishStatus, "publish_status"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.Status, err = geoOptInt(rawStatus, "status"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.Cited, err = geoOptInt(rawCited, "cited"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.Due, err = geoOptInt(rawDue, "due"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	if filter.QuestionId, err = geoOptUint(rawQuestionId, "question_id"); err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	geoCSVHeaders(ctx, "geo-sources", currentSite.GetLocation())
	w := ctx.ResponseWriter()
	exportErr := currentSite.ExportGeoSourcesCSV(w, filter, func(_ int64, truncated bool) {
		if truncated {
			w.Header().Set("X-Geo-Truncated", "1")
		}
	})
	if exportErr != nil {
		currentSite.AddAdminLog(ctx, fmt.Sprintf("导出 GEO 信源失败：%v", exportErr))
		return
	}
	currentSite.AddAdminLog(ctx, "导出 GEO 信源")
}

// PluginGeoSourceImport 从 CSV 导入站外信源台账。
//
// 参数说明：
//   - 请求体 file: CSV 文件（最大 5MB / 5000 行，UTF-8）
func PluginGeoSourceImport(ctx iris.Context) {
	currentSite := provider.CurrentSubSite(ctx)
	ctx.Request().Body = http.MaxBytesReader(ctx.ResponseWriter(), ctx.Request().Body, geoSourceImportMaxBytes)
	file, _, err := ctx.FormFile("file")
	if err != nil {
		ctx.JSON(geoMonitorFail(err.Error()))
		return
	}
	defer file.Close()
	result, err := currentSite.ImportGeoSourcesCSV(file)
	if err != nil {
		if result != nil {
			ctx.JSON(geoMonitorFailData(err.Error(), result))
		} else {
			ctx.JSON(geoMonitorFail(err.Error()))
		}
		return
	}
	currentSite.AddAdminLog(ctx, fmt.Sprintf("导入 GEO 信源：新增 %d，重复 %d，无效 %d", result.Created, result.Duplicate, result.Invalid))
	ctx.JSON(geoMonitorOK(result))
}
