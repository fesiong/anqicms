package provider

import (
	"strconv"
	"strings"
	"time"
)

// ============================================================================
// P3 定时邮件报表（事件口径）
//
// 复用现有 SendStatisticsMail 的调度（crond daily8HourTask → crond.SendStatisticsMail，
// 表达式 "1 1 8 * * *" 即每天 08:01）与发送链路（w.SendMail + report 邮件模板）：
// 在同一次触发里追加发送事件口径报表，不新建 cron 表达式。开关 ReportMailEnable /
// 节奏 ReportMailWeekly（true=仅站点时区周一那一跳发送）由站点统计配置控制
// （settings key = "statistic"）。
// ============================================================================

// SendStatisticsEventReportMail 发送事件统计口径的定时报表邮件。
//
// 返回是否实际发送；不配置发件人/未开启/weekly 非周一时返回 false（静默跳过，
// 与 SendStatisticsMail 的「不记录错误」行为一致）。
func (w *Website) SendStatisticsEventReportMail() bool {
	if w == nil || w.DB == nil {
		return false
	}
	cfg := w.GetStatisticSetting()
	if cfg == nil || !cfg.ReportMailEnable {
		return false
	}
	if cfg.ReportMailWeekly {
		// 每周节奏：仅周一发送（时区用站点时区）。
		if nowInLoc := time.Now().In(w.statLocation()); nowInLoc.Weekday() != time.Monday {
			return false
		}
	}
	if w.PluginSendmail == nil || w.PluginSendmail.Account == "" {
		return false
	}
	template, exist := w.GetEmailTemplateInfo("report")
	if !exist || !template.Open {
		return false
	}

	loc := w.statLocation()
	nowInLoc := time.Now().In(loc)
	// 报表窗口：周报取前 7 天（不含今天），日报取昨天。
	days := 1
	if cfg.ReportMailWeekly {
		days = 7
	}
	endDay := StatDayKey(nowInLoc.AddDate(0, 0, -1), loc)
	startDay := StatDayKey(nowInLoc.AddDate(0, 0, -days), loc)

	frontUrl := ""
	siteName := ""
	if w.System != nil {
		frontUrl = w.System.BaseUrl
		if w.System.FrontUrl != "" {
			frontUrl = w.System.FrontUrl
		}
		siteName = w.System.SiteName
	}
	subject := "统计报表"
	if cfg.ReportMailWeekly {
		subject = "统计周报"
	}
	subject += " " + nowInLoc.AddDate(0, 0, -1).Format("2006-01-02") + " " + siteName + "(" + frontUrl + ")"

	var b strings.Builder
	b.WriteString(`<html><head><style>
body{text-align:center;width:90%;margin:30px auto}
table{border-collapse:collapse;width:100%;background:#fff;color:#333}
th,td{border:1px solid #ccc;padding:9px 15px;font-size:14px;text-align:left}
thead tr{background:#FAFAFA}
</style></head><body>`)
	b.WriteString("<h1>" + subject + "</h1>\n")

	// 概览
	overview := w.GetStatOverview(startDay, endDay)
	b.WriteString("<h2>访问概览</h2>\n")
	b.WriteString(`<table><thead><tr><th>日期</th><th>PV</th><th>访客</th><th>会话</th><th>跳出率</th><th>平均停留(秒)</th><th>新访客</th></tr></thead><tbody>`)
	for _, row := range overview.List {
		b.WriteString("<tr><td>" + row.Date + "</td><td>" + strconv.FormatInt(row.Pv, 10) +
			"</td><td>" + strconv.FormatInt(row.Visitors, 10) + "</td><td>" + strconv.FormatInt(row.Sessions, 10) +
			"</td><td>" + formatStatMailRate(row.BounceRate) + "</td><td>" + strconv.FormatInt(int64(row.AvgDuration), 10) +
			"</td><td>" + strconv.FormatInt(row.NewVisitors, 10) + "</td></tr>\n")
	}
	b.WriteString("</tbody><tfoot><tr><td>合计</td><td>" + strconv.FormatInt(overview.Summary.Pv, 10) +
		"</td><td>" + strconv.FormatInt(overview.Summary.Visitors, 10) + "</td><td>" + strconv.FormatInt(overview.Summary.Sessions, 10) +
		"</td><td>" + formatStatMailRate(overview.Summary.BounceRate) + "</td><td>" + strconv.FormatInt(int64(overview.Summary.AvgDuration), 10) +
		"</td><td>" + strconv.FormatInt(overview.Summary.NewVisitors, 10) + "</td></tr></tfoot></table>\n")

	// 来源渠道
	sources := w.GetStatSourceReport(startDay, endDay)
	if len(sources.Channels) > 0 {
		b.WriteString("<h2>来源渠道</h2>\n")
		b.WriteString(`<table><thead><tr><th>渠道</th><th>PV</th><th>访客</th><th>会话</th></tr></thead><tbody>`)
		for _, ch := range sources.Channels {
			b.WriteString("<tr><td>" + ch.Channel + "</td><td>" + strconv.FormatInt(ch.Pv, 10) +
				"</td><td>" + strconv.FormatInt(ch.Visitors, 10) + "</td><td>" + strconv.FormatInt(ch.Sessions, 10) + "</td></tr>\n")
		}
		b.WriteString("</tbody></table>\n")
	}

	// 热门页面 TOP 10
	pages, _ := w.GetStatPageReport(startDay, endDay, "", "pv", "desc", 1, 10)
	if len(pages) > 0 {
		b.WriteString("<h2>热门页面</h2>\n")
		b.WriteString(`<table><thead><tr><th>页面</th><th>PV</th><th>访客</th></tr></thead><tbody>`)
		for _, p := range pages {
			b.WriteString("<tr><td>" + statMailEscape(p.UrlPath) + "</td><td>" + strconv.FormatInt(p.Pv, 10) +
				"</td><td>" + strconv.FormatInt(p.Visitors, 10) + "</td></tr>\n")
		}
		b.WriteString("</tbody></table>\n")
	}

	// 转化目标
	goals := w.GetStatGoalReport(startDay, endDay)
	if len(goals) > 0 {
		b.WriteString("<h2>转化目标</h2>\n")
		b.WriteString(`<table><thead><tr><th>目标</th><th>达成</th><th>访客</th><th>价值</th></tr></thead><tbody>`)
		for _, g := range goals {
			b.WriteString("<tr><td>" + statMailEscape(g.Name) + "</td><td>" + strconv.FormatInt(g.Conversions, 10) +
				"</td><td>" + strconv.FormatInt(g.Visitors, 10) + "</td><td>" + strconv.FormatInt(g.ValueSum, 10) + "</td></tr>\n")
		}
		b.WriteString("</tbody></table>\n")
	}

	b.WriteString("</body></html>")
	_ = w.SendMail(subject, b.String(), nil)
	return true
}

// formatStatMailRate 把 0-100 的比率渲染成百分比文本。
func formatStatMailRate(v float64) string {
	return strconv.FormatFloat(v, 'f', 2, 64) + "%"
}

// statMailEscape 转义邮件表格单元格文本（防 HTML 注入）。
func statMailEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
	return r.Replace(s)
}
