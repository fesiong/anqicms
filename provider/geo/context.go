package geo

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// auditContext 是一次审计的运行时上下文：抓到的原始响应与解析结果都挂在这里，
// 30 个检查函数只读它，不再各自发请求（否则 30 条检查会把站点打 30 遍）。
type auditContext struct {
	opts    Options
	fetcher *Fetcher

	home     Fetched
	homeInfo *PageInfo

	samples []Sample
	pages   []*PageInfo
	byKind  map[string][]*PageInfo
	raw     map[string]Fetched

	robots        *Robots
	robotsFetched Fetched

	sitemap        *Sitemap
	sitemapFetched Fetched
	sitemapChecked []SitemapCheck

	llms        Fetched
	llmsLinks   []string
	llmsContent string

	homeLinks []string
	warnings  []string

	// uaProbes 是首页对爬虫 UA 的 HTTP 层探测结果，作为 G-02 的证据。
	uaProbes []UAProbe

	mu sync.Mutex
}

// SitemapCheck 是 sitemap 抽样验证结果。
type SitemapCheck struct {
	URL    string `json:"url"`
	Status int    `json:"status"`
	OK     bool   `json:"ok"`
}

func (c *auditContext) addWarning(format string, args ...interface{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	msg := fmt.Sprintf(format, args...)
	for _, w := range c.warnings {
		if w == msg {
			return
		}
	}
	c.warnings = append(c.warnings, msg)
}

// pagesOfKind 返回某类页面里抓取成功的部分。
func (c *auditContext) pagesOfKind(kind string) []*PageInfo {
	return c.byKind[kind]
}

// articlePages 是内容页（文章/产品），可信度与结构化数据检查主要看它们。
func (c *auditContext) contentPages() []*PageInfo {
	out := append([]*PageInfo{}, c.byKind["article"]...)
	out = append(out, c.byKind["product"]...)
	return out
}

// ratio 返回 num/den；den=0 时返回 0 与 false，调用方据此记 unknown 而不是 pass。
func ratio(num, den int) (float64, bool) {
	if den <= 0 {
		return 0, false
	}
	return float64(num) / float64(den), true
}

// round1 统一保留一位小数，避免报告里出现 83.33333333。
func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

// newResult 按定义构造一条结果，权重/标题/维度/否决标记都从目录取，
// 实现层不再重复写。
func newResult(id string, status Status, evidence ...string) CheckResult {
	def := Def(id)
	return CheckResult{
		ID:         def.ID,
		Title:      def.Title,
		Dimension:  def.Dimension,
		Status:     status,
		Weight:     def.Weight,
		Veto:       def.Veto,
		Manual:     def.Manual,
		Suggestion: def.Suggestion,
		Basis:      def.Basis,
		Evidence:   evidence,
	}
}

// manualResult 生成需要人工判读的结果。
//
// 关键规则：没确认过就是 unknown，status 不由机器填 —— 机器只交 candidate。
// 已确认的结论从 Options.Manual 读，值为 pass/fail。
func (c *auditContext) manualResult(id, candidate string, evidence ...string) CheckResult {
	r := newResult(id, Unknown, evidence...)
	r.Candidate = candidate
	if c.opts.Manual == nil {
		r.Evidence = append(r.Evidence, "待人工确认：机器不代判，未确认记为 unknown")
		return r
	}
	switch strings.ToLower(strings.TrimSpace(c.opts.Manual[id])) {
	case "pass":
		r.Status = Pass
		r.Evidence = append(r.Evidence, "人工已确认：通过")
	case "fail":
		r.Status = Fail
		r.Evidence = append(r.Evidence, "人工已确认：不通过")
	default:
		r.Evidence = append(r.Evidence, "待人工确认：机器不代判，未确认记为 unknown")
	}
	return r
}

// applyScores 把每条结果按状态折算成实得分。
func applyScores(results []CheckResult) {
	for i := range results {
		factor := results[i].Status.ScoreFactor()
		if factor < 0 {
			results[i].Score = 0
			continue
		}
		results[i].Score = round1(float64(results[i].Weight) * factor)
	}
}

// buildDimensionScores 汇总维度分。
func buildDimensionScores(results []CheckResult) []DimensionScore {
	index := map[Dimension]*DimensionScore{}
	for _, dim := range DimensionOrder {
		index[dim] = &DimensionScore{Key: dim, Name: DimensionNames[dim]}
	}
	for _, r := range results {
		ds, ok := index[r.Dimension]
		if !ok {
			ds = &DimensionScore{Key: r.Dimension, Name: string(r.Dimension)}
			index[r.Dimension] = ds
		}
		switch r.Status {
		case Pass:
			ds.Pass++
		case Partial:
			ds.Partial++
		case Fail:
			ds.Fail++
		default:
			ds.Unknown++
		}
		// unknown 不计入维度权重：维度分同样是「已判定项」的归一化结果。
		// 这里按 Status 现算，不依赖调用方先跑 applyScores —— 顺序依赖
		// 会让单测或未来新增的调用点拿到 0 分而不报错。
		if factor := r.Status.ScoreFactor(); factor >= 0 {
			ds.Weight += r.Weight
			ds.Earned += float64(r.Weight) * factor
		}
	}
	out := make([]DimensionScore, 0, len(DimensionOrder))
	for _, dim := range DimensionOrder {
		ds := index[dim]
		if ds.Weight > 0 {
			ds.Score = round1(ds.Earned / float64(ds.Weight) * 100)
		}
		ds.Earned = round1(ds.Earned)
		out = append(out, *ds)
	}
	return out
}

// gradeOf 按分数与否决项定等级。
//
// 规则（与标准的分档对齐）：
//   - 命中任一否决项 fail → F，不看总分；
//   - 否决项有 unknown（没判定）→ 最高 B，不能给 A：「可能不达标」不能算达标；
//   - 其余 A≥90 / B≥80 / C≥70 / D≥60 / E<60。
func gradeOf(score float64, vetoFailed int, vetoUnknown int) string {
	if vetoFailed > 0 {
		return "F"
	}
	grade := "E"
	switch {
	case score >= 90:
		grade = "A"
	case score >= 80:
		grade = "B"
	case score >= 70:
		grade = "C"
	case score >= 60:
		grade = "D"
	}
	if vetoUnknown > 0 && (grade == "A") {
		grade = "B"
	}
	return grade
}

// finalize 计算总分、等级、维度分，并做一致性收尾。
func finalize(results []CheckResult, samples []Sample, warnings []string, version, hash, baseURL string, durationMs int64) *Report {
	applyScores(results)
	dimensions := buildDimensionScores(results)

	var earned, denom float64
	vetoFailed, vetoUnknown, unknownCount := 0, 0, 0
	for _, r := range results {
		if r.Status == Unknown {
			unknownCount++
			if r.Veto {
				vetoUnknown++
			}
			continue
		}
		denom += float64(r.Weight)
		earned += r.Score
		if r.Veto && r.Status == Fail {
			vetoFailed++
		}
	}
	score := 0.0
	if denom > 0 {
		score = round1(earned / denom * 100)
	}
	return &Report{
		Score:        score,
		Grade:        gradeOf(score, vetoFailed, vetoUnknown),
		VetoFailed:   vetoFailed,
		UnknownCount: unknownCount,
		Dimensions:   dimensions,
		Results:      results,
		Samples:      samples,
		CheckVersion: version,
		HtmlHash:     hash,
		DurationMs:   durationMs,
		BaseURL:      baseURL,
		Warnings:     warnings,
	}
}

// collectLinks 汇总页面的站内链接，用于算内链与发现静态页。
func collectLinks(pages []*PageInfo) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range pages {
		for _, l := range p.InternalLinks {
			if l == "" || seen[l] || strings.HasPrefix(l, "#") {
				continue
			}
			seen[l] = true
			out = append(out, l)
		}
	}
	sort.Strings(out)
	return out
}

// runChecks 按目录顺序跑全部检查。任何一条检查 panic 都收敛成 fail，
// 不允许一条检查把整次审计打挂（30 条里任何一条的脏数据都可能 panic）。
func runChecks(c *auditContext) []CheckResult {
	checkFuncs := map[string]func(*auditContext) CheckResult{
		"G-01": checkG01, "G-02": checkG02, "G-03": checkG03, "G-04": checkG04,
		"G-05": checkG05, "G-06": checkG06, "G-07": checkG07, "G-08": checkG08,
		"G-09": checkG09, "G-10": checkG10, "G-11": checkG11, "G-12": checkG12,
		"G-13": checkG13, "G-14": checkG14, "G-15": checkG15, "G-16": checkG16,
		"G-17": checkG17, "G-18": checkG18, "G-19": checkG19, "G-20": checkG20,
		"G-21": checkG21, "G-22": checkG22, "G-23": checkG23, "G-24": checkG24,
		"G-25": checkG25, "G-26": checkG26, "G-27": checkG27, "G-28": checkG28,
		"G-29": checkG29, "G-30": checkG30,
	}
	results := make([]CheckResult, 0, len(CheckDefs))
	for _, def := range CheckDefs {
		fn, ok := checkFuncs[def.ID]
		if !ok {
			results = append(results, newResult(def.ID, Unknown, "检查项未实现"))
			continue
		}
		results = append(results, safeRun(def.ID, fn, c))
	}
	return results
}

// safeRun 给单条检查加 panic 兜底。
func safeRun(id string, fn func(*auditContext) CheckResult, c *auditContext) (result CheckResult) {
	defer func() {
		if r := recover(); r != nil {
			result = newResult(id, Fail, fmt.Sprintf("检查执行异常：%v", r))
			c.addWarning("检查项 %s 执行异常：%v", id, r)
		}
	}()
	return fn(c)
}

// Run 是引擎入口：抓取 → 采样 → 解析 → 检查 → 评分。
//
// 返回 error 只表示「整次审计没法开始」（如 BaseUrl 非法、首页取不到）；
// 单页超时、sitemap 解析失败等会落进 warnings 与对应检查项的 fail，
// 而不是整体报错 —— 否则站点只要首页慢一点就永远拿不到报告。
func Run(ctx context.Context, opts Options) (*Report, error) {
	fetcher, err := NewFetcher(opts.BaseURL, opts.Timeout, opts.Concurrency)
	if err != nil {
		return nil, err
	}
	if opts.MaxSamples <= 0 {
		opts.MaxSamples = 40
	}
	c := &auditContext{
		opts:    opts,
		fetcher: fetcher,
		byKind:  map[string][]*PageInfo{},
		raw:     map[string]Fetched{},
	}
	started := time.Now()
	progress := func(stage string, current, total int) {
		if opts.OnProgress != nil {
			opts.OnProgress(stage, current, total)
		}
	}
	progress("抓取首页", 0, 0)

	// 1) 首页：内容抓取统一用普通浏览器 UA，避免站点按策略 403 训练类爬虫时
	//    连首页 HTML 都取不到。真正要判「某爬虫是否被拦」由下面的 uaProbes 负责。
	home := fetcher.GetWithUA(ctx, opts.BaseURL, ContentUA)
	c.home = home
	c.homeLinks = extractHrefs(home.Body)
	if !home.OK() {
		return nil, fmt.Errorf("首页不可访问（状态 %d）：%v", home.StatusCode, home.Err)
	}
	c.homeInfo = ParsePage(home)
	c.pages = append(c.pages, c.homeInfo)
	c.byKind["home"] = []*PageInfo{c.homeInfo}
	c.raw[home.URL] = home

	// 1.5) 单独用爬虫 UA 探测首页：403 不致命，作为 G-02 的 HTTP 层证据。
	c.probeCrawlerUAs(ctx)

	// 2) robots：G-02/G-03 都要用，先取。
	for _, candidate := range RobotsCandidates(opts.BaseURL) {
		f := fetcher.GetWithUA(ctx, candidate, ContentUA)
		if f.StatusCode == 200 && len(f.Body) > 0 {
			c.robotsFetched = f
			c.robots = ParseRobots(string(f.Body))
			c.robots.StatusCode = f.StatusCode
			break
		}
		if c.robotsFetched.URL == "" {
			c.robotsFetched = f
		}
	}
	if c.robots == nil {
		c.robots = &Robots{StatusCode: c.robotsFetched.StatusCode, Unavailable: c.robotsFetched.Err != nil}
	}

	// 3) sitemap：先取。一是 G-03 要用，二是 sitemap 条目是「已发布页面」最可靠
	//    的来源，提前拿来做候选能显著提高采样有效率（库里取的内容可能含草稿）。
	progress("解析 sitemap", 0, 0)
	c.loadSitemap(ctx)

	// 4) 采样：调用方注入的候选 + 首页链接里补出的关于/联系 + sitemap 条目。
	seeds := append([]Seed{}, opts.Seeds...)
	seeds = append(seeds, discoverKindsFromLinks(opts.BaseURL, c.homeLinks)...)
	if c.sitemap != nil {
		for i, u := range c.sitemap.URLs {
			if i >= 80 {
				break
			}
			seeds = append(seeds, Seed{URL: u, Kind: classifySampleKind(u)})
		}
	}
	plan, sampleWarnings := BuildSamplePlan(opts.BaseURL, seeds, opts.MaxSamples)
	for _, w := range sampleWarnings {
		c.addWarning("%s", w)
	}

	// 5) 抓样本（并发 2），解析成 PageInfo。
	progress("抓取样本", 0, len(plan))
	urls := make([]string, 0, len(plan))
	for _, s := range plan {
		urls = append(urls, s.URL)
	}
	results := fetcher.GetMany(ctx, urls)
	c.samples = make([]Sample, 0, len(plan))
	for _, s := range plan {
		f, ok := results[s.URL]
		if !ok {
			f = Fetched{URL: s.URL, Err: fmt.Errorf("未抓取")}
		}
		if f.URL == "" {
			f.URL = s.URL
		}
		c.raw[s.URL] = f
		sample := Sample{
			URL:    s.URL,
			Kind:   s.Kind,
			Status: f.StatusCode,
			Bytes:  len(f.Body),
		}
		if !f.OK() {
			if s.Kind != "home" {
				c.addWarning("样本不可访问：%s（状态 %d）", s.URL, f.StatusCode)
			}
			c.samples = append(c.samples, sample)
			continue
		}
		info := ParsePage(f)
		sample.Title = info.Title
		// 首页重复抓取时复用第一次的解析结果，避免两份特征不一致。
		if s.Kind == "home" && c.homeInfo != nil {
			info = c.homeInfo
			sample.Title = c.homeInfo.Title
		} else {
			c.pages = append(c.pages, info)
		}
		c.byKind[s.Kind] = append(c.byKind[s.Kind], info)
		c.samples = append(c.samples, sample)
	}

	// 6) llms.txt：G-11。
	progress("解析 llms.txt", len(plan), len(plan))
	c.loadLlms(ctx)

	// 7) 检查 + 评分。
	progress("执行检查", 0, len(CheckDefs))
	checks := runChecks(c)
	report := finalize(checks, c.samples, c.warnings, CheckVersion, htmlHash(home.Body), opts.BaseURL, sinceMs(started))
	return report, nil
}

// probeCrawlerUAs 逐个用爬虫 UA 请求首页，把「被拦」记成证据交给 G-02。
//
// 串行而不并发：探测数量少（6 个），且并发打同一入口更容易触发站点频控，
// 把「限流」误判成「策略拦截」。
func (c *auditContext) probeCrawlerUAs(ctx context.Context) {
	for _, def := range ProbeUAs {
		f := c.fetcher.GetWithUA(ctx, c.opts.BaseURL, def.UA)
		c.uaProbes = append(c.uaProbes, UAProbe{
			Name:       def.Name,
			Kind:       def.Kind,
			UA:         def.UA,
			StatusCode: f.StatusCode,
			OK:         f.OK(),
			Err:        f.Err,
		})
	}
}

// loadSitemap 抓取并抽样验证 sitemap。
func (c *auditContext) loadSitemap(ctx context.Context) {
	for _, candidate := range SitemapCandidates(c.opts.BaseURL, c.robots) {
		f := c.fetcher.GetWithUA(ctx, candidate, ContentUA)
		if f.StatusCode != 200 || len(f.Body) == 0 {
			if c.sitemapFetched.URL == "" {
				c.sitemapFetched = f
			}
			continue
		}
		doc, err := ParseSitemap(f.Body)
		if err != nil {
			c.addWarning("sitemap 解析失败：%s（%v）", candidate, err)
			if c.sitemapFetched.URL == "" {
				c.sitemapFetched = f
			}
			continue
		}
		doc.Tried = append(doc.Tried, candidate)
		doc.URL = candidate
		c.sitemap = doc
		c.sitemapFetched = f

		// 索引文件先抓第一个子 sitemap 取条目（只展开一层）。
		if doc.IsIndex && len(doc.Children) > 0 {
			child := c.fetcher.GetWithUA(ctx, doc.Children[0], ContentUA)
			if child.StatusCode == 200 {
				if sub, err := ParseSitemap(child.Body); err == nil && !sub.IsIndex {
					doc.URLs = sub.URLs
					c.addWarning("sitemap 是索引文件，仅展开首个子 sitemap 抽样")
				}
			}
		}
		c.verifySitemapURLs(ctx, doc.URLs)
		return
	}
}

// verifySitemapURLs 抽最多 20 条验证可访问性（HEAD 会 405 的站点改用 GET，
// 这里统一 GET 但只读 1KB 以内，够判状态码）。
func (c *auditContext) verifySitemapURLs(ctx context.Context, urls []string) {
	if len(urls) == 0 {
		return
	}
	pick := urls
	if len(pick) > 20 {
		// 等距抽样，避免只测前 20 条（通常是最老的内容）。
		step := len(pick) / 20
		var sampled []string
		for i := 0; i < len(pick) && len(sampled) < 20; i += step {
			sampled = append(sampled, pick[i])
		}
		pick = sampled
	}
	results := c.fetcher.GetMany(ctx, pick)
	for _, u := range pick {
		f := results[u]
		c.sitemapChecked = append(c.sitemapChecked, SitemapCheck{
			URL:    u,
			Status: f.StatusCode,
			OK:     f.OK(),
		})
	}
}

// loadLlms 抓取 llms.txt 并抽出其中的链接。
func (c *auditContext) loadLlms(ctx context.Context) {
	base := strings.TrimRight(c.opts.BaseURL, "/")
	f := c.fetcher.GetWithUA(ctx, base+"/llms.txt", ContentUA)
	c.llms = f
	if !f.OK() {
		return
	}
	c.llmsContent = string(f.Body)
	for _, line := range strings.Split(c.llmsContent, "\n") {
		line = strings.TrimSpace(line)
		// markdown 链接形如 - [标题](https://...)
		if idx := strings.Index(line, "]("); idx > 0 {
			rest := line[idx+2:]
			if end := strings.Index(rest, ")"); end > 0 {
				u := strings.TrimSpace(rest[:end])
				if strings.HasPrefix(u, "http") {
					c.llmsLinks = append(c.llmsLinks, u)
				}
			}
			continue
		}
		if strings.HasPrefix(line, "http://") || strings.HasPrefix(line, "https://") {
			c.llmsLinks = append(c.llmsLinks, line)
		}
	}
}

// extractHrefs 从首页 HTML 里抽出所有 href（保留原始字符串，由调用方归一化）。
func extractHrefs(body []byte) []string {
	var out []string
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return out
	}
	doc.Find("a[href]").Each(func(_ int, s *goquery.Selection) {
		if href, ok := s.Attr("href"); ok && strings.TrimSpace(href) != "" {
			out = append(out, strings.TrimSpace(href))
		}
	})
	return out
}

// sinceMs 返回从 started 到现在的毫秒数（报告里的耗时）。
func sinceMs(started time.Time) int64 {
	return time.Since(started).Milliseconds()
}
