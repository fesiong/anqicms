package geo

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

// checkG01 站点可访问且强制 HTTPS。
func checkG01(c *auditContext) CheckResult {
	if c.home.StatusCode < 200 || c.home.StatusCode >= 300 {
		return newResult("G-01", Fail, fmt.Sprintf("首页返回状态 %d", c.home.StatusCode))
	}
	base, _ := url.Parse(c.opts.BaseURL)
	httpsBase := base != nil && strings.EqualFold(base.Scheme, "https")
	if !httpsBase {
		return newResult("G-01", Fail, "站点地址不是 https", "首页可访问，但未强制 HTTPS")
	}

	evidence := []string{fmt.Sprintf("首页 200，耗时 %dms", c.home.Duration.Milliseconds())}
	if base.Host == "" {
		return newResult("G-01", Partial, evidence...)
	}
	// 用 http 再打一次，验证是否 301/308 到 https。同源校验只比 host，scheme 不同仍可抓。
	// 必须不跟随跳转：同域 http→https 的 301 一旦被客户端跟随，最终只会看到 https 的 200，
	// 会把「已强制跳转」误判成「直接返回 200」。
	httpURL := "http://" + base.Host + "/"
	reqCtx, cancel := context.WithTimeout(context.Background(), c.opts.Timeout)
	defer cancel()
	f := c.fetcher.GetNoRedirectWithUA(reqCtx, httpURL, ContentUA)
	switch {
	case f.Err != nil:
		evidence = append(evidence, "HTTP 版本不可达（可能已关闭 80 端口），按已强制 HTTPS 处理")
		return newResult("G-01", Pass, evidence...)
	case f.StatusCode >= 300 && f.StatusCode < 400 && redirectsToHTTPS(httpURL, f.Location):
		evidence = append(evidence, fmt.Sprintf("HTTP 版本 %d 跳转到 HTTPS", f.StatusCode))
		return newResult("G-01", Pass, evidence...)
	case f.StatusCode >= 300 && f.StatusCode < 400:
		evidence = append(evidence, fmt.Sprintf("HTTP 版本 %d 未跳转到 HTTPS（Location: %s）", f.StatusCode, f.Location))
		return newResult("G-01", Partial, evidence...)
	case f.StatusCode == 200:
		evidence = append(evidence, "HTTP 版本直接返回 200，未跳转 HTTPS")
		return newResult("G-01", Partial, evidence...)
	default:
		evidence = append(evidence, fmt.Sprintf("HTTP 版本返回 %d", f.StatusCode))
		return newResult("G-01", Partial, evidence...)
	}
}

// redirectsToHTTPS 判断 3xx 的 Location 是否指向 https（支持相对地址）。
func redirectsToHTTPS(baseURL, location string) bool {
	location = strings.TrimSpace(location)
	if location == "" {
		return false
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	target, err := base.Parse(location)
	if err != nil {
		return false
	}
	return strings.EqualFold(target.Scheme, "https")
}

// checkG02 robots.txt 与 HTTP 层是否允许检索类 AI 爬虫。
//
// robots 分组与 HTTP 403 探测共用同一套类别口径（检索类必须放行；训练类/用户触发类
// 被拦属于站点允许的防训练策略）。任一层面的检索类被拦都判 Fail，训练/用户触发类
// 被拦判 Partial，证据里保留具体 UA 与状态码。
func checkG02(c *auditContext) CheckResult {
	var evidence []string
	robotsOK := c.robots != nil && c.robots.StatusCode == 200
	if !robotsOK {
		status := c.robotsFetched.StatusCode
		if status == 0 {
			status = 404
		}
		evidence = append(evidence,
			fmt.Sprintf("未取到 robots.txt（状态 %d）", status),
			"没有 robots.txt 等于「全允许」，但没有显式声明检索类 AI 爬虫")
	}

	var blockedSearch, blockedTrain, blockedUser []string
	if robotsOK {
		for _, agent := range CrawlAgents {
			if c.robots.Allowed(agent.Name, "/") {
				continue
			}
			switch agent.Kind {
			case "search":
				blockedSearch = append(blockedSearch, agent.Name)
			case "train":
				blockedTrain = append(blockedTrain, agent.Name)
			case "user":
				blockedUser = append(blockedUser, agent.Name)
			}
		}
		evidence = append(evidence, fmt.Sprintf("robots.txt 分组 %d 个，规则 %d 条", len(c.robots.Groups), countRules(c.robots)))
	}

	// HTTP 层探测结果：403 不致命，只作为「被拦」的证据。
	var httpBlockedSearch, httpBlockedOther []string
	httpOK := 0
	for _, p := range c.uaProbes {
		if p.OK {
			httpOK++
			continue
		}
		label := fmt.Sprintf("%s(网络错误)", p.Name)
		if p.StatusCode != 0 {
			label = fmt.Sprintf("%s(%d)", p.Name, p.StatusCode)
		}
		if p.Kind == "search" {
			httpBlockedSearch = append(httpBlockedSearch, label)
		} else {
			httpBlockedOther = append(httpBlockedOther, label)
		}
	}
	if len(c.uaProbes) > 0 {
		evidence = append(evidence, fmt.Sprintf("HTTP 首页爬虫探测 %d 个 UA，可访问 %d 个", len(c.uaProbes), httpOK))
	}
	if len(httpBlockedSearch) > 0 {
		evidence = append(evidence, "HTTP 层拦截检索类爬虫："+strings.Join(httpBlockedSearch, "、"))
	}
	if len(httpBlockedOther) > 0 {
		evidence = append(evidence, "HTTP 层拦截训练/用户触发类爬虫（允许）："+strings.Join(httpBlockedOther, "、"))
	}
	if len(blockedSearch) > 0 {
		evidence = append(evidence, "检索类爬虫被 robots.txt 全站禁止："+strings.Join(blockedSearch, "、"))
	}
	if len(blockedSearch) > 0 || len(httpBlockedSearch) > 0 {
		return newResult("G-02", Fail, evidence...)
	}
	if !robotsOK || len(blockedTrain) > 0 || len(blockedUser) > 0 || len(httpBlockedOther) > 0 {
		if len(blockedTrain) > 0 {
			evidence = append(evidence, "训练类被禁止（允许）："+strings.Join(blockedTrain, "、"))
		}
		if len(blockedUser) > 0 {
			evidence = append(evidence, "用户触发类被禁止："+strings.Join(blockedUser, "、"))
		}
		return newResult("G-02", Partial, evidence...)
	}
	evidence = append(evidence, "检索类/训练类/用户触发类爬虫均未被全站禁止")
	return newResult("G-02", Pass, evidence...)
}

func countRules(r *Robots) int {
	n := 0
	for _, g := range r.Groups {
		n += len(g.Rules)
	}
	return n
}

// checkG03 sitemap 可访问且条目有效。
func checkG03(c *auditContext) CheckResult {
	if c.sitemap == nil {
		why := "未找到可解析的 sitemap"
		if c.sitemapFetched.URL != "" {
			why = fmt.Sprintf("sitemap 不可用（%s 状态 %d）", c.sitemapFetched.URL, c.sitemapFetched.StatusCode)
		}
		return newResult("G-03", Fail, why)
	}
	evidence := []string{fmt.Sprintf("sitemap：%s，声明 %d 条", c.sitemap.URL, c.sitemap.Count)}
	if len(c.robots.Sitemaps) > 0 {
		evidence = append(evidence, fmt.Sprintf("robots.txt 声明了 %d 个 Sitemap", len(c.robots.Sitemaps)))
	} else {
		evidence = append(evidence, "robots.txt 未声明 Sitemap")
	}
	if len(c.sitemapChecked) == 0 {
		return newResult("G-03", Partial, append(evidence, "sitemap 条目未抽样验证")...)
	}
	okCount := 0
	var bad []string
	for _, item := range c.sitemapChecked {
		if item.OK {
			okCount++
			continue
		}
		if len(bad) < 5 {
			bad = append(bad, fmt.Sprintf("%s(%d)", item.URL, item.Status))
		}
	}
	rate := float64(okCount) / float64(len(c.sitemapChecked))
	evidence = append(evidence, fmt.Sprintf("抽样 %d 条，可访问 %d 条（%.0f%%）", len(c.sitemapChecked), okCount, rate*100))
	if len(bad) > 0 {
		evidence = append(evidence, "异常样本："+strings.Join(bad, "、"))
	}
	switch {
	case rate >= 0.9:
		return newResult("G-03", Pass, evidence...)
	case rate >= 0.6:
		return newResult("G-03", Partial, evidence...)
	default:
		return newResult("G-03", Fail, evidence...)
	}
}

// checkG04 首页 JSON-LD 存在且可解析。
func checkG04(c *auditContext) CheckResult {
	if c.homeInfo == nil || len(c.homeInfo.JsonLd) == 0 {
		if len(c.homeInfo.JsonLdIssues) > 0 {
			return newResult("G-04", Fail, "首页 JSON-LD 存在但不可解析："+c.homeInfo.JsonLdIssues[0].Message)
		}
		return newResult("G-04", Fail, "首页没有 application/ld+json")
	}
	var types []string
	for _, e := range c.homeInfo.JsonLd {
		types = append(types, e.Types...)
	}
	evidence := []string{fmt.Sprintf("首页 %d 个 JSON-LD 实体：%s", len(c.homeInfo.JsonLd), strings.Join(uniqueStrings(types), "、"))}
	if len(c.homeInfo.JsonLdIssues) > 0 {
		evidence = append(evidence, "存在解析问题："+c.homeInfo.JsonLdIssues[0].Message)
		return newResult("G-04", Partial, evidence...)
	}
	return newResult("G-04", Pass, evidence...)
}

// checkG05 核心页面类型覆盖。
func checkG05(c *auditContext) CheckResult {
	wants := []struct {
		kind string
		name string
	}{
		{"home", "首页"}, {"about", "关于"}, {"contact", "联系"},
		{"product", "产品"}, {"article", "文章"}, {"list", "列表"},
	}
	var missing []string
	var present []string
	for _, w := range wants {
		if len(c.pagesOfKind(w.kind)) > 0 {
			present = append(present, w.name)
			continue
		}
		missing = append(missing, w.name)
	}
	evidence := []string{"已覆盖：" + strings.Join(present, "、")}
	if len(missing) > 0 {
		evidence = append(evidence, "缺失："+strings.Join(missing, "、"))
	}
	switch {
	case len(missing) == 0:
		return newResult("G-05", Pass, evidence...)
	case len(missing) <= 2:
		return newResult("G-05", Partial, evidence...)
	default:
		return newResult("G-05", Fail, evidence...)
	}
}

// checkG06 正文不依赖 JavaScript 渲染。
//
// 机器判据是「直出 HTML 里有多少正文」：AI 爬虫不执行 JS，若首屏只有
// 挂载点和 script，内容对它们等于不存在。这类站点通常还能看到
// <div id="app"> 或 <div id="root">，作为辅助证据。
func checkG06(c *auditContext) CheckResult {
	info := c.homeInfo
	if info == nil {
		return newResult("G-06", Fail, "首页无法解析")
	}
	body := string(c.home.Body)
	evidence := []string{fmt.Sprintf("首页直出正文约 %d 字，H1 %d 个", info.WordCount, len(info.H1))}
	// SPA 特征：挂载点 + 大量 script。命中并不必然是 SPA，但配合「直出正文过少」
	// 就足以判 fail —— 这两条同时成立时，爬虫看到的确实只有空壳。
	spaMarker := strings.Contains(body, `id="app"`) ||
		strings.Contains(body, `id="root"`) ||
		strings.Contains(body, "__NEXT_DATA__") ||
		strings.Count(body, "<script") > 12
	switch {
	case info.WordCount >= 200 && len(info.H1) > 0:
		return newResult("G-06", Pass, evidence...)
	case info.WordCount < 100 && spaMarker:
		evidence = append(evidence, "直出正文过少且含前端挂载点，疑似依赖 JS 渲染")
		return newResult("G-06", Fail, evidence...)
	default:
		evidence = append(evidence, "直出正文偏少，建议人工复核")
		return newResult("G-06", Partial, evidence...)
	}
}

// checkG07 每页 H1 唯一且与 title 呼应。
func checkG07(c *auditContext) CheckResult {
	total, single := 0, 0
	var bad []string
	for _, p := range c.pages {
		if p.URL == "" {
			continue
		}
		total++
		if len(p.H1) == 1 {
			single++
			continue
		}
		if len(bad) < 5 {
			bad = append(bad, fmt.Sprintf("%s(H1×%d)", p.URL, len(p.H1)))
		}
	}
	rate, ok := ratio(single, total)
	if !ok {
		return newResult("G-07", Unknown, "没有可判定的页面")
	}
	evidence := []string{fmt.Sprintf("%d/%d 页 H1 恰好一个（%.0f%%）", single, total, rate*100)}
	if len(bad) > 0 {
		evidence = append(evidence, "异常："+strings.Join(bad, "、"))
	}
	switch {
	case rate >= 0.9:
		return newResult("G-07", Pass, evidence...)
	case rate >= 0.7:
		return newResult("G-07", Partial, evidence...)
	default:
		return newResult("G-07", Fail, evidence...)
	}
}

// checkG08 语义化结构完整。
func checkG08(c *auditContext) CheckResult {
	tags := c.homeInfo.SemanticTags
	var found []string
	for _, tag := range []string{"header", "nav", "main", "article", "footer"} {
		if tags[tag] > 0 {
			found = append(found, tag)
		}
	}
	evidence := []string{fmt.Sprintf("首页语义标签：%s", strings.Join(found, "、"))}
	switch {
	case len(found) >= 4:
		return newResult("G-08", Pass, evidence...)
	case len(found) >= 2:
		return newResult("G-08", Partial, evidence...)
	default:
		return newResult("G-08", Fail, append(evidence, "几乎只有 div，建议改用语义标签")...)
	}
}

// checkG09 结构化呈现（表格/有序列表/定义列表）。
func checkG09(c *auditContext) CheckResult {
	var tables, ols, dls, uls int
	for _, p := range c.pages {
		tables += p.TableCount
		ols += p.OrderedListCount
		dls += p.DlCount
		uls += p.ListCount
	}
	evidence := []string{fmt.Sprintf("表格 %d、有序列表 %d、定义列表 %d", tables, ols, dls)}
	switch {
	case tables+ols+dls > 0:
		return newResult("G-09", Pass, evidence...)
	case uls > 0:
		return newResult("G-09", Partial, append(evidence, "只有无序列表，缺少可枚举结构")...)
	default:
		return newResult("G-09", Fail, evidence...)
	}
}

// checkG10 图片 alt 覆盖率。
func checkG10(c *auditContext) CheckResult {
	total, withAlt := 0, 0
	for _, p := range c.pages {
		total += p.ImgTotal
		withAlt += p.ImgWithAlt
	}
	rate, ok := ratio(withAlt, total)
	if !ok {
		return newResult("G-10", Unknown, "样本页没有图片，本项不适用")
	}
	evidence := []string{fmt.Sprintf("%d/%d 张图片有 alt（%.0f%%）", withAlt, total, rate*100)}
	switch {
	case rate >= 0.8:
		return newResult("G-10", Pass, evidence...)
	case rate >= 0.5:
		return newResult("G-10", Partial, evidence...)
	default:
		return newResult("G-10", Fail, evidence...)
	}
}

// checkG11 llms.txt 存在且不超预算。
func checkG11(c *auditContext) CheckResult {
	if !c.llms.OK() {
		return newResult("G-11", Fail, fmt.Sprintf("llms.txt 不可访问（状态 %d）", c.llms.StatusCode))
	}
	size := len(c.llms.Body)
	evidence := []string{fmt.Sprintf("llms.txt %d 字节，链接 %d 条", size, len(c.llmsLinks))}
	if size > 10*1024 {
		evidence = append(evidence, "体积超过 10KB 预算（G-11 否决项）")
		return newResult("G-11", Fail, evidence...)
	}
	if len(c.llmsLinks) < 3 {
		evidence = append(evidence, "有效链接少于 3 条，索引价值有限")
		return newResult("G-11", Partial, evidence...)
	}
	// 抽 3 条验可达，避免「有索引但链接全 404」。
	pick := c.llmsLinks
	if len(pick) > 3 {
		pick = pick[:3]
	}
	bad := 0
	for _, u := range pick {
		if f := c.fetcher.GetWithUA(context.Background(), u, ContentUA); !f.OK() {
			bad++
		}
	}
	if bad > 0 {
		evidence = append(evidence, fmt.Sprintf("抽查 %d 条链接，%d 条不可访问", len(pick), bad))
		if bad == len(pick) {
			return newResult("G-11", Fail, evidence...)
		}
		return newResult("G-11", Partial, evidence...)
	}
	return newResult("G-11", Pass, evidence...)
}

// checkG26 Organization 结构化数据完整。
func checkG26(c *auditContext) CheckResult {
	var org map[string]interface{}
	for _, p := range c.pages {
		for _, e := range p.JsonLd {
			if hasType(e, "Organization") || hasType(e, "LocalBusiness") {
				org = e.Data
				break
			}
		}
		if org != nil {
			break
		}
	}
	if org == nil {
		return newResult("G-26", Fail, "未找到 Organization 结构化数据")
	}
	required := []string{"name", "url", "logo"}
	recommended := []string{"sameAs", "address", "contactPoint"}
	var missingRequired, missingRecommended []string
	for _, key := range required {
		if isEmptyJsonLdValue(org[key]) {
			missingRequired = append(missingRequired, key)
		}
	}
	for _, key := range recommended {
		if isEmptyJsonLdValue(org[key]) {
			missingRecommended = append(missingRecommended, key)
		}
	}
	evidence := []string{fmt.Sprintf("Organization 字段：%s", strings.Join(sortedKeys(org), "、"))}
	if len(missingRequired) > 0 {
		evidence = append(evidence, "缺少必填："+strings.Join(missingRequired, "、"))
		return newResult("G-26", Fail, evidence...)
	}
	if len(missingRecommended) > 0 {
		evidence = append(evidence, "缺少推荐："+strings.Join(missingRecommended, "、"))
		return newResult("G-26", Partial, evidence...)
	}
	return newResult("G-26", Pass, evidence...)
}

// checkG27 FAQ/HowTo 结构化数据。
func checkG27(c *auditContext) CheckResult {
	faq, howto := 0, 0
	for _, p := range c.pages {
		if p.HasFaq {
			faq++
		}
		if p.HasHowTo {
			howto++
		}
	}
	if faq+howto == 0 {
		// 站点可能确实没有问答/步骤内容，不能判 fail。
		return newResult("G-27", Unknown, "样本页没有 FAQ/HowTo 内容，本项不适用")
	}
	return newResult("G-27", Pass, fmt.Sprintf("FAQPage %d 页、HowTo %d 页", faq, howto))
}

// checkG28 多语言标注。
func checkG28(c *auditContext) CheckResult {
	var langs []string
	for _, p := range c.pages {
		langs = append(langs, p.Hreflang...)
	}
	langs = uniqueStrings(langs)
	if len(langs) == 0 {
		return newResult("G-28", Unknown, "未发现 hreflang；若站点为单语则本项不适用")
	}
	return newResult("G-28", Pass, "发现 hreflang："+strings.Join(langs, "、"))
}

// checkG29 响应时间可接受。
func checkG29(c *auditContext) CheckResult {
	ms := c.home.Duration.Milliseconds()
	evidence := []string{fmt.Sprintf("首页响应 %dms", ms)}
	switch {
	case ms <= 800:
		return newResult("G-29", Pass, evidence...)
	case ms <= 2000:
		return newResult("G-29", Partial, evidence...)
	default:
		return newResult("G-29", Fail, evidence...)
	}
}

// checkG30 全站 HTTPS 无混合内容。
func checkG30(c *auditContext) CheckResult {
	base, _ := url.Parse(c.opts.BaseURL)
	if base == nil || !strings.EqualFold(base.Scheme, "https") {
		return newResult("G-30", Fail, "站点地址不是 https")
	}
	mixed := 0
	var page string
	for _, p := range c.pages {
		if p.MixedContent > 0 && page == "" {
			page = p.URL
		}
		mixed += p.MixedContent
	}
	if mixed == 0 {
		return newResult("G-30", Pass, "站点为 HTTPS，样本页未发现 http:// 资源")
	}
	return newResult("G-30", Partial, fmt.Sprintf("样本页共 %d 处 http:// 资源（如 %s）", mixed, page))
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func sortedKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		if strings.HasPrefix(k, "@") {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
