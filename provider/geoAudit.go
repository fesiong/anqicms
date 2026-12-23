package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"kandaoni.com/anqicms/library/dialect"
	"net/url"
	"strings"
	"sync"
	"time"

	"kandaoni.com/anqicms/config"
	"kandaoni.com/anqicms/model"
	"kandaoni.com/anqicms/provider/geo"
)

// GeoAuditStatus 是 GEO 就绪度审计的运行时状态。
//
// 与 LLMsBuildStatus 同构：状态由后台协程写、status 端点每秒读，必须加锁，
// 对外只给 snapshot 副本。审计表只存终态，进度不落库 —— 否则进程崩溃会
// 留下永远 status=1 的僵尸报告。
type GeoAuditStatus struct {
	Status  int    `json:"status"`   // 0=未开始 1=进行中 2=已完成 -1=失败
	Stage   string `json:"stage"`    // 当前阶段文案
	Percent int    `json:"percent"`  // 进度百分比
	Current int    `json:"current"`  // 当前进度
	Total   int    `json:"total"`    // 总量
	AuditId uint   `json:"audit_id"` // 完成后的报告 ID
	Msg     string `json:"msg"`      // 失败原因

	mu sync.Mutex
}

func (s *GeoAuditStatus) snapshot() *GeoAuditStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &GeoAuditStatus{
		Status:  s.Status,
		Stage:   s.Stage,
		Percent: s.Percent,
		Current: s.Current,
		Total:   s.Total,
		AuditId: s.AuditId,
		Msg:     s.Msg,
	}
}

// begin 标记开始；已有审计在跑时返回 false，调用方直接返回「进行中」。
func (s *GeoAuditStatus) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Status == 1 {
		return false
	}
	s.Status = 1
	s.Stage = "准备"
	s.Percent = 0
	s.Current = 0
	s.Total = 0
	s.AuditId = 0
	s.Msg = ""
	return true
}

func (s *GeoAuditStatus) isRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Status == 1
}

func (s *GeoAuditStatus) progress(stage string, current, total, percent int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if stage != "" {
		s.Stage = stage
	}
	s.Current = current
	if total > 0 {
		s.Total = total
	}
	if percent >= 0 {
		s.Percent = percent
	}
}

func (s *GeoAuditStatus) finish(auditId uint) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Status = 2
	s.Stage = "完成"
	s.Percent = 100
	s.AuditId = auditId
}

func (s *GeoAuditStatus) fail(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Status = -1
	s.Stage = "失败"
	if err != nil {
		s.Msg = err.Error()
	}
}

// geoAuditStatuses 按站点 id 保存审计状态。
//
// 为什么不用 Website 字段：CurrentSubSite 返回的是请求副本，给副本字段
// 重新赋指针只改副本自身，主实例仍是 nil（LLMs 构建在 2026-11-19 踩过）。
// 包级表不经过副本，天然绕开这一整类问题。
var geoAuditStatuses sync.Map

func (w *Website) geoAuditState() *GeoAuditStatus {
	if w == nil {
		return nil
	}
	if v, ok := geoAuditStatuses.Load(w.Id); ok {
		return v.(*GeoAuditStatus)
	}
	actual, _ := geoAuditStatuses.LoadOrStore(w.Id, &GeoAuditStatus{})
	return actual.(*GeoAuditStatus)
}

// GetGeoAuditStatus 返回状态快照；nil 表示本进程还没跑过审计。
func (w *Website) GetGeoAuditStatus() *GeoAuditStatus {
	if w == nil {
		return nil
	}
	v, ok := geoAuditStatuses.Load(w.Id)
	if !ok {
		return nil
	}
	return v.(*GeoAuditStatus).snapshot()
}

// StartGeoAudit 异步触发一次审计，返回是否成功启动。
func (w *Website) StartGeoAudit() bool {
	status := w.geoAuditState()
	if status == nil || !status.begin() {
		return false
	}
	task := w.Async() // 请求返回后 ctx 会被 cancel，后台任务不能挂在请求上下文上
	go func() {
		// 裸 goroutine 没有 iris 的 per-request recover：任何 panic
		//（脏数据、System 为 nil、JSON-LD 里的怪结构）都会打挂整个进程。
		defer func() {
			if r := recover(); r != nil {
				status.fail(fmt.Errorf("geo audit panic: %v", r))
			}
		}()
		if err := task.runGeoAudit(status); err != nil {
			status.fail(err)
			return
		}
	}()
	return true
}

// GeoAuditBaseURL 返回审计要访问的站点地址。
//
// 优先实体配置里的 url（那是给搜索引擎的正式地址），否则用 System.BaseUrl。
// 都为空时无法审计 —— 没有地址就没有「站」可审。
func (w *Website) GeoAuditBaseURL() string {
	setting := w.GetGeoSetting()
	if strings.TrimSpace(setting.Url) != "" {
		return strings.TrimRight(strings.TrimSpace(setting.Url), "/")
	}
	if w.System != nil && strings.TrimSpace(w.System.BaseUrl) != "" {
		return strings.TrimRight(strings.TrimSpace(w.System.BaseUrl), "/")
	}
	return ""
}

// rebaseToAuditURL 把候选 URL 的 scheme/host 换成审计基址，保留路径与查询。
//
// 只换 host：站点把内容挂在子目录时，GetUrl 已经带上了子目录前缀，
// 再拼一次会出现 /blog/blog/。
func rebaseToAuditURL(raw, base string) string {
	if raw == "" {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	b, err := url.Parse(base)
	if err != nil || b.Host == "" {
		return raw
	}
	if u.Host == b.Host && u.Scheme == b.Scheme {
		return raw
	}
	u.Scheme = b.Scheme
	u.Host = b.Host
	// 路径补斜杠时容易拼出 //48.html：HTTP 能容忍，但站点路由未必，
	// 实测会把有效页面判成 404（样本有效率掉一半）。
	u.Path = "/" + strings.TrimLeft(u.Path, "/")
	return u.String()
}

// geoSeeds 按栏目分层采集候选页面。
//
// 采样要「首页/关于/联系/产品/文章/列表各覆盖」，所以这里把库里的栏目与内容
// 按类型铺开；具体配额由 geo.BuildSamplePlan 决定，provider 只负责给全候选。
func (w *Website) geoSeeds() []geo.Seed {
	var seeds []geo.Seed
	if w.DB == nil {
		return seeds
	}

	var categories []*model.Category
	w.DB.Where(dialect.Q(w.DB, "`status` = 1")).Order("id asc").Limit(60).Find(&categories)
	for _, c := range categories {
		if c == nil || c.UrlToken == "" {
			continue
		}
		link := w.GetUrl("category", c, 0)
		if link == "" {
			continue
		}
		kind := "list"
		if c.Type == config.CategoryTypePage {
			kind = classifyPageKind(c.Title + " " + c.UrlToken)
		}
		seeds = append(seeds, geo.Seed{URL: link, Kind: kind})
	}

	// 不按 status 过滤：3.8.0 起 archives 是瘦表，发布状态在 archive_flags 里，
	// 直接写 status = 1 在老库会报 1054。抓取阶段本来就会跳过 404/非 200 的页，
	// 多带几篇未发布内容只影响样本有效率，不会让结论失真。
	//
	// 取列必须复用 archiveUrlColumns：GetUrl(PatternArchive) 会读 category_id
	// （{catid}/{catname}）、created_time（年月日）、place_id、fixed_link 等，
	// 只取 id/module_id/url_token/title 会把链接算成 //48.html 之类的错地址。
	var archives []*model.Archive
	w.DB.Select(strings.Join(archiveUrlColumns, ", ")).
		Where(dialect.Q(w.DB, "`url_token` <> ''")).Order("id desc").Limit(60).Find(&archives)
	for _, a := range archives {
		if a == nil || a.UrlToken == "" {
			continue
		}
		link := w.GetUrl("archive", a, 0)
		if link == "" {
			continue
		}
		kind := "article"
		if w.IsProductModule(a.ModuleId) {
			kind = "product"
		}
		seeds = append(seeds, geo.Seed{URL: link, Kind: kind})
	}
	return seeds
}

// classifyPageKind 把单页按标题/别名归到 about/contact，其它按列表页处理。
func classifyPageKind(text string) string {
	lower := strings.ToLower(text)
	for _, kw := range []string{"about", "关于", "公司介绍", "简介"} {
		if strings.Contains(lower, kw) {
			return "about"
		}
	}
	for _, kw := range []string{"contact", "联系"} {
		if strings.Contains(lower, kw) {
			return "contact"
		}
	}
	return "list"
}

// runGeoAudit 执行审计并落不可变报告。
func (w *Website) runGeoAudit(status *GeoAuditStatus) error {
	baseURL := w.GeoAuditBaseURL()
	if baseURL == "" {
		return errors.New("站点地址为空：请先在系统设置或 GEO 实体配置里填写网站地址")
	}
	setting := w.GetGeoSetting()

	status.progress("采集候选页面", 0, 0, 5)
	seeds := w.geoSeeds()
	// 候选 URL 由 w.GetUrl 生成，基准是 System.BaseUrl；而审计访问的是
	// GeoAuditBaseURL（可能配置成正式域名，与系统设置不同）。两者不一致时
	// 抓取层的同源校验会把这些样本全部拒掉，报告就只剩首页一个样本。
	for i := range seeds {
		seeds[i].URL = rebaseToAuditURL(seeds[i].URL, baseURL)
	}

	// 实体快照优先取「已补全的实体」：审计审的是页面上实际输出的那份事实，
	// 不是配置原文（名称可能回落站点名、Logo 已补成绝对地址）。
	entitySnap := geoEntitySnapshot(setting)
	if e := w.GeoEntity(); e != nil {
		entitySnap = e.Snapshot()
	}
	opts := geo.Options{
		BaseURL:          baseURL,
		Timeout:          geo.DefaultTimeout,
		Concurrency:      geo.DefaultConcurrency,
		MaxSamples:       40,
		Seeds:            seeds,
		Manual:           geoManualVerdicts(setting),
		Entity:           entitySnap,
		RequiredPhrases:  setting.RequiredPhrases,
		ForbiddenPhrases: setting.BannedPhrases,
	}
	opts.OnProgress = func(stage string, current, total int) {
		percent := 0
		switch stage {
		case "抓取首页":
			percent = 10
		case "抓取样本":
			percent = 60
		case "解析 sitemap":
			percent = 75
		case "解析 llms.txt":
			percent = 85
		case "执行检查":
			percent = 92
		}
		status.progress(stage, current, total, percent)
	}

	// 整次审计的总时限：30+ 页 × 2s 并发 2 的理论上限约 40s，
	// 给 3 分钟兜底，避免站点整体挂起时状态永远停在「进行中」。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	report, err := geo.Run(ctx, opts)
	if err != nil {
		w.saveFailedGeoAudit(baseURL, err)
		return err
	}

	status.progress("保存报告", 1, 1, 98)
	row := buildGeoAuditRow(baseURL, report)
	if err := w.DB.Create(row).Error; err != nil {
		return fmt.Errorf("保存审计报告失败：%w", err)
	}
	status.finish(row.Id)
	return nil
}

// buildGeoAuditRow 把报告序列化成表记录。
func buildGeoAuditRow(baseURL string, report *geo.Report) *model.GeoAudit {
	dimensions, _ := json.Marshal(report.Dimensions)
	results, _ := json.Marshal(report.Results)
	// 样本与 warnings 一起存：报告要能回答「当时抓了哪些页、哪些页没抓到」，
	// 分开存两列会多一次迁移，而它们只被整体读取。
	samplesPayload, _ := json.Marshal(map[string]interface{}{
		"list":     report.Samples,
		"warnings": report.Warnings,
	})
	return &model.GeoAudit{
		Score:           report.Score,
		Grade:           report.Grade,
		VetoFailed:      report.VetoFailed,
		DimensionScores: string(dimensions),
		Results:         string(results),
		Samples:         string(samplesPayload),
		CheckVersion:    report.CheckVersion,
		HtmlHash:        report.HtmlHash,
		DurationMs:      report.DurationMs,
		BaseUrl:         baseURL,
		Status:          2,
	}
}

// saveFailedGeoAudit 为失败的审计也落一行。
//
// 失败不留痕的话，运维只能看到「没有报告」，分不清是没跑过还是跑挂了。
func (w *Website) saveFailedGeoAudit(baseURL string, cause error) {
	row := &model.GeoAudit{
		Status:       -1,
		BaseUrl:      baseURL,
		CheckVersion: geo.CheckVersion,
		FailReason:   truncateRunesWithEllipsis(cause.Error(), 900),
	}
	_ = w.DB.Create(row).Error
}

func truncateRunesWithEllipsis(s string, n int) string {
	t := truncateRunes(s, n)
	if t == s {
		return s
	}
	return t + "…"
}

// LatestGeoAudit 返回最近一次报告（含失败记录）。
func (w *Website) LatestGeoAudit() (*model.GeoAudit, error) {
	if w.DB == nil {
		return nil, errors.New("数据库未初始化")
	}
	var row model.GeoAudit
	err := w.DB.Order(dialect.Q(w.DB, "`id` desc")).First(&row).Error
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// ListGeoAudits 按时间倒序返回近期审计记录，供后台历史列表使用。
func (w *Website) ListGeoAudits(limit int) ([]model.GeoAudit, error) {
	if w.DB == nil {
		return nil, errors.New("数据库未初始化")
	}
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	var rows []model.GeoAudit
	if err := w.DB.Order(dialect.Q(w.DB, "`id` desc")).Limit(limit).Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// GetGeoAuditById 按 ID 取报告。
func (w *Website) GetGeoAuditById(id uint) (*model.GeoAudit, error) {
	if w.DB == nil || id == 0 {
		return nil, errors.New("报告不存在")
	}
	var row model.GeoAudit
	if err := w.DB.Where(dialect.Q(w.DB, "`id` = ?"), id).First(&row).Error; err != nil {
		return nil, err
	}
	return &row, nil
}

// geoManualVerdicts 把人工判读结论拍平成 map[检查ID]verdict。
func geoManualVerdicts(setting *config.PluginGeoConfig) map[string]string {
	out := map[string]string{}
	if setting == nil {
		return out
	}
	for id, review := range setting.Manual {
		if review.Verdict == "" {
			continue
		}
		out[id] = review.Verdict
	}
	return out
}

// geoEntitySnapshot 把实体配置拍平成引擎可用的快照。
func geoEntitySnapshot(setting *config.PluginGeoConfig) geo.EntitySnapshot {
	if setting == nil {
		return geo.EntitySnapshot{}
	}
	snap := geo.EntitySnapshot{
		Name:                    setting.Name,
		LegalName:               setting.LegalName,
		UnifiedSocialCreditCode: setting.UnifiedSocialCreditCode,
		Url:                     setting.Url,
		Logo:                    setting.Logo,
		Telephone:               setting.Telephone,
		Email:                   setting.Email,
		StreetAddress:           setting.StreetAddress,
		AddressLocality:         setting.AddressLocality,
		AddressRegion:           setting.AddressRegion,
		PostalCode:              setting.PostalCode,
		AddressCountry:          setting.AddressCountry,
		AreaServed:              setting.AreaServed,
		FoundedDate:             setting.FoundingDate,
	}
	for _, c := range setting.Credentials {
		label := c.Name
		if c.Issuer != "" {
			label += "（" + c.Issuer + "）"
		}
		if strings.TrimSpace(label) != "" {
			snap.Credentials = append(snap.Credentials, label)
		}
	}
	for _, p := range setting.SameAs {
		if strings.TrimSpace(p.Url) == "" {
			continue
		}
		snap.SameAs = append(snap.SameAs, p.Url)
		snap.SameAsTypes = append(snap.SameAsTypes, p.Type)
	}
	return snap
}
