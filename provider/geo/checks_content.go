package geo

import (
	"fmt"
	"net/url"
	"strings"
)

// checkG12 答案块是结论性的（人工判读）。
func checkG12(c *auditContext) CheckResult {
	first := ""
	if c.homeInfo != nil && len(c.homeInfo.Paragraphs) > 0 {
		first = c.homeInfo.Paragraphs[0]
	}
	page := "首页"
	for _, p := range c.contentPages() {
		if len(p.Paragraphs) > 0 {
			first = p.Paragraphs[0]
			page = p.URL
			break
		}
	}
	if first == "" {
		return c.manualResult("G-12", "样本页没有可判定的首段", "未取到正文段落")
	}
	candidate := fmt.Sprintf("%s 首段（%d 字）：%s", page, len([]rune(first)), truncate(first, 160))
	evidence := []string{candidate}
	if len([]rune(first)) >= 40 {
		evidence = append(evidence, "首段长度达到「可独立成立」的量级，仍需人工判断是否给出结论")
	} else {
		evidence = append(evidence, "首段偏短，可能只是导语而非结论")
	}
	return c.manualResult("G-12", candidate, evidence...)
}

// checkG13 问句标题占比。
func checkG13(c *auditContext) CheckResult {
	total, question := 0, 0
	for _, p := range c.pages {
		total += p.HeadingTotal
		question += p.QuestionHeading
	}
	rate, ok := ratio(question, total)
	if !ok {
		return newResult("G-13", Unknown, "样本页没有 H2/H3，无法判定")
	}
	evidence := []string{fmt.Sprintf("问句小标题 %d/%d（%.0f%%）", question, total, rate*100)}
	switch {
	case rate >= 0.2:
		return newResult("G-13", Pass, evidence...)
	case rate >= 0.1:
		return newResult("G-13", Partial, evidence...)
	default:
		return newResult("G-13", Fail, append(evidence, "建议把用户真实提问写成 H2/H3")...)
	}
}

// checkG14 段落可提取性。
func checkG14(c *auditContext) CheckResult {
	pages := c.contentPages()
	if len(pages) == 0 {
		pages = c.pages
	}
	var totalRunes, paraCount int
	var longParagraphs int
	for _, p := range pages {
		paraCount += len(p.Paragraphs)
		for _, para := range p.Paragraphs {
			n := len([]rune(para))
			totalRunes += n
			if n > 300 {
				longParagraphs++
			}
		}
	}
	if paraCount == 0 {
		return newResult("G-14", Unknown, "样本页没有可判定的段落")
	}
	avg := totalRunes / paraCount
	evidence := []string{fmt.Sprintf("%d 个段落，平均 %d 字，超长段落 %d 个", paraCount, avg, longParagraphs)}
	switch {
	case avg <= 200 && longParagraphs == 0:
		return newResult("G-14", Pass, evidence...)
	case avg <= 300:
		return newResult("G-14", Partial, evidence...)
	default:
		return newResult("G-14", Fail, append(evidence, "段落过长，建议拆成 3-5 句一段")...)
	}
}

// checkG15 术语与定义可抽取。
func checkG15(c *auditContext) CheckResult {
	dlCount := 0
	var hit string
	for _, p := range c.pages {
		dlCount += p.DlCount
		if hit == "" {
			for _, kw := range []string{"是指", "指的是", "定义为", "也就是", "简称"} {
				if strings.Contains(p.Text, kw) {
					hit = kw
					break
				}
			}
		}
	}
	evidence := []string{fmt.Sprintf("定义列表 %d 个", dlCount)}
	if hit != "" {
		evidence = append(evidence, fmt.Sprintf("文本中出现定义句式「%s」", hit))
	}
	switch {
	case dlCount > 0:
		return newResult("G-15", Pass, evidence...)
	case hit != "":
		return newResult("G-15", Partial, evidence...)
	default:
		return newResult("G-15", Fail, append(evidence, "未发现术语定义结构")...)
	}
}

// checkG16 事实密度（数字/单位/时间）。
func checkG16(c *auditContext) CheckResult {
	facts, words := 0, 0
	for _, p := range c.contentPages() {
		facts += p.NumberMentions
		words += p.WordCount
	}
	if words == 0 {
		return newResult("G-16", Unknown, "内容页没有可统计的正文")
	}
	density := float64(facts) / float64(words) * 1000
	evidence := []string{fmt.Sprintf("%d 个事实点 / %d 字，密度 %.1f‰", facts, words, density)}
	switch {
	case density >= 5:
		return newResult("G-16", Pass, evidence...)
	case density >= 2:
		return newResult("G-16", Partial, evidence...)
	default:
		return newResult("G-16", Fail, append(evidence, "缺少可核验的数字/单位/时间")...)
	}
}

// checkG17 时效性可见。
func checkG17(c *auditContext) CheckResult {
	pages := c.contentPages()
	if len(pages) == 0 {
		return newResult("G-17", Unknown, "没有内容页可判定时效")
	}
	withTime := 0
	var missing []string
	for _, p := range pages {
		if p.PublishedAt != "" || p.UpdatedAt != "" {
			withTime++
			continue
		}
		if len(missing) < 3 {
			missing = append(missing, p.URL)
		}
	}
	rate := float64(withTime) / float64(len(pages))
	evidence := []string{fmt.Sprintf("%d/%d 内容页可见时间（%.0f%%）", withTime, len(pages), rate*100)}
	if len(missing) > 0 {
		evidence = append(evidence, "缺时间："+strings.Join(missing, "、"))
	}
	switch {
	case rate >= 0.9:
		return newResult("G-17", Pass, evidence...)
	case rate >= 0.5:
		return newResult("G-17", Partial, evidence...)
	default:
		return newResult("G-17", Fail, evidence...)
	}
}

// checkG18 作者与责任主体可识别。
func checkG18(c *auditContext) CheckResult {
	pages := c.contentPages()
	if len(pages) == 0 {
		return newResult("G-18", Unknown, "没有内容页可判定作者")
	}
	withAuthor := 0
	for _, p := range pages {
		if p.AuthorText != "" {
			withAuthor++
			continue
		}
		for _, e := range p.JsonLd {
			if hasType(e, "Article") && !isEmptyJsonLdValue(e.Data["author"]) {
				withAuthor++
				break
			}
		}
	}
	rate := float64(withAuthor) / float64(len(pages))
	evidence := []string{fmt.Sprintf("%d/%d 内容页有作者（%.0f%%）", withAuthor, len(pages), rate*100)}
	if c.opts.Entity.LegalName != "" {
		evidence = append(evidence, "站点已配置工商全称 "+c.opts.Entity.LegalName)
	}
	switch {
	case rate >= 0.8:
		return newResult("G-18", Pass, evidence...)
	case rate >= 0.5:
		return newResult("G-18", Partial, evidence...)
	default:
		return newResult("G-18", Fail, append(evidence, "建议文章署名到人并给作者主页")...)
	}
}

// checkG19 引用来源是原始发布方（人工判读）。
func checkG19(c *auditContext) CheckResult {
	authority := 0
	var samples []string
	for _, p := range c.contentPages() {
		for _, link := range p.ExternalLinks {
			if !isAuthorityDomain(link) {
				continue
			}
			authority++
			if len(samples) < 3 {
				samples = append(samples, link)
			}
		}
	}
	candidate := fmt.Sprintf("内容页共发现 %d 条权威域名外链", authority)
	if len(samples) > 0 {
		candidate += "，例如：" + strings.Join(samples, "、")
	}
	evidence := []string{candidate}
	if authority == 0 {
		evidence = append(evidence, "没有指向权威来源的外链，引用可信度需人工判断")
	}
	return c.manualResult("G-19", candidate, evidence...)
}

// isAuthorityDomain 判断外链是否来自常见权威域（政府/教育/标准组织/百科）。
func isAuthorityDomain(link string) bool {
	u, err := url.Parse(link)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Host)
	for _, suffix := range []string{".gov.cn", ".gov", ".edu.cn", ".edu", ".org", "wikipedia.org", "iso.org", "ietf.org", "w3.org"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// checkG20 站内相关链接。
func checkG20(c *auditContext) CheckResult {
	pages := c.contentPages()
	if len(pages) == 0 {
		return newResult("G-20", Unknown, "没有内容页可判定内链")
	}
	total, withLinks := 0, 0
	for _, p := range pages {
		total++
		if len(p.InternalLinks) >= 3 {
			withLinks++
		}
	}
	rate := float64(withLinks) / float64(total)
	evidence := []string{fmt.Sprintf("%d/%d 内容页内链 ≥3 条（%.0f%%）", withLinks, total, rate*100)}
	switch {
	case rate >= 0.8:
		return newResult("G-20", Pass, evidence...)
	case rate >= 0.5:
		return newResult("G-20", Partial, evidence...)
	default:
		return newResult("G-20", Fail, append(evidence, "孤岛页面不利于抓取")...)
	}
}

// checkG21 面包屑与导航可达。
func checkG21(c *auditContext) CheckResult {
	total, withCrumb := 0, 0
	for _, p := range c.pages {
		total++
		if p.HasBreadcrumb {
			withCrumb++
		}
	}
	if total == 0 {
		return newResult("G-21", Unknown, "没有样本页")
	}
	rate := float64(withCrumb) / float64(total)
	evidence := []string{fmt.Sprintf("%d/%d 页有面包屑（%.0f%%）", withCrumb, total, rate*100)}
	switch {
	case rate >= 0.5:
		return newResult("G-21", Pass, evidence...)
	case rate > 0:
		return newResult("G-21", Partial, evidence...)
	default:
		return newResult("G-21", Fail, evidence...)
	}
}

// checkG22 具名引述真实可核（人工判读）。
func checkG22(c *auditContext) CheckResult {
	quotes := 0
	var sample string
	for _, p := range c.contentPages() {
		for _, para := range p.Paragraphs {
			if strings.Contains(para, "“") || strings.Contains(para, "「") {
				if strings.Contains(para, "表示") || strings.Contains(para, "指出") || strings.Contains(para, "称") {
					quotes++
					if sample == "" {
						sample = truncate(para, 120)
					}
				}
			}
		}
	}
	candidate := fmt.Sprintf("检测到 %d 处疑似具名引述", quotes)
	if sample != "" {
		candidate += "，例如：" + sample
	}
	return c.manualResult("G-22", candidate, candidate)
}

// checkG23 联系方式可验证。
func checkG23(c *auditContext) CheckResult {
	contacts := c.pagesOfKind("contact")
	if len(contacts) == 0 {
		return newResult("G-23", Fail, "没有联系页样本")
	}
	entity := c.opts.Entity
	var found []string
	for _, p := range contacts {
		text := p.Text
		if entity.Telephone != "" && strings.Contains(text, entity.Telephone) {
			found = append(found, "电话")
		}
		if entity.Email != "" && strings.Contains(strings.ToLower(text), strings.ToLower(entity.Email)) {
			found = append(found, "邮箱")
		}
		if entity.StreetAddress != "" && strings.Contains(text, entity.StreetAddress) {
			found = append(found, "地址")
		}
		if strings.Contains(text, "tel:") || strings.Contains(text, "mailto:") {
			found = append(found, "可点击联系方式")
		}
	}
	found = uniqueStrings(found)
	evidence := []string{fmt.Sprintf("联系页 %d 个，命中 %s", len(contacts), strings.Join(found, "、"))}
	switch {
	case len(found) >= 2:
		return newResult("G-23", Pass, evidence...)
	case len(found) == 1:
		return newResult("G-23", Partial, evidence...)
	default:
		return newResult("G-23", Fail, append(evidence, "联系页未出现与实体配置一致的联系方式")...)
	}
}

// checkG24 五处载体表述一致（人工判读）。
//
// 机器能做的只有「把五处取值并排列出来」，判断是否算一致必须人工：
// 名称缩写、地址详略都可能合理，机器硬判会把正常差异报成错误。
func checkG24(c *auditContext) CheckResult {
	entity := c.opts.Entity
	var diffs []string

	// 1) JSON-LD Organization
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
	jsonLdName, jsonLdPhone := "", ""
	if org != nil {
		jsonLdName = jsonLdString(org, "name")
		jsonLdPhone = jsonLdString(org, "telephone")
		if cp, ok := org["contactPoint"].(map[string]interface{}); ok && jsonLdPhone == "" {
			jsonLdPhone = jsonLdString(cp, "telephone")
		}
	}
	if entity.Name != "" && jsonLdName != "" && jsonLdName != entity.Name {
		diffs = append(diffs, fmt.Sprintf("JSON-LD 名称「%s」≠ 实体配置「%s」", jsonLdName, entity.Name))
	}
	if entity.Telephone != "" && jsonLdPhone != "" && normalizePhone(jsonLdPhone) != normalizePhone(entity.Telephone) {
		diffs = append(diffs, fmt.Sprintf("JSON-LD 电话「%s」≠ 实体配置「%s」", jsonLdPhone, entity.Telephone))
	}

	// 2) 首页页脚文本
	if entity.Telephone != "" && c.homeInfo != nil {
		if strings.Contains(c.homeInfo.Text, entity.Telephone) {
			diffs = append(diffs, "首页已出现实体电话（一致）")
		}
	}

	// 3) 联系页
	if entity.Telephone != "" {
		hit := false
		for _, p := range c.pagesOfKind("contact") {
			if strings.Contains(p.Text, entity.Telephone) {
				hit = true
			}
		}
		if !hit {
			diffs = append(diffs, "联系页未出现实体配置的电话")
		}
	}

	// 4) llms.txt
	if c.llmsContent != "" && entity.Name != "" && !strings.Contains(c.llmsContent, entity.Name) {
		diffs = append(diffs, "llms.txt 未出现实体名称")
	}

	// 5) 关于页
	if entity.Name != "" && len(c.pagesOfKind("about")) > 0 {
		hit := false
		for _, p := range c.pagesOfKind("about") {
			if strings.Contains(p.Text, entity.Name) || (entity.LegalName != "" && strings.Contains(p.Text, entity.LegalName)) {
				hit = true
			}
		}
		if !hit {
			diffs = append(diffs, "关于页未出现实体名称或工商全称")
		}
	}

	if len(diffs) == 0 {
		diffs = append(diffs, "五处载体未发现明显差异（仍需人工确认）")
	}
	candidate := strings.Join(diffs, "；")
	return c.manualResult("G-24", candidate, diffs...)
}

func normalizePhone(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// checkG25 实体唯一（工商全称/信用代码/资质）。
func checkG25(c *auditContext) CheckResult {
	entity := c.opts.Entity
	var have []string
	var missing []string
	check := func(name, value string) {
		if strings.TrimSpace(value) != "" {
			have = append(have, name)
			return
		}
		missing = append(missing, name)
	}
	check("工商全称", entity.LegalName)
	check("统一社会信用代码", entity.UnifiedSocialCreditCode)
	if len(entity.Credentials) > 0 {
		have = append(have, "资质")
	} else {
		missing = append(missing, "资质")
	}
	if len(entity.SameAs) >= 2 {
		have = append(have, "sameAs")
	} else {
		missing = append(missing, "sameAs(≥2)")
	}

	// JSON-LD 是否真的输出了 legalName/taxID/hasCredential。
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
	var outputMissing []string
	if org != nil {
		for _, key := range []string{"legalName", "taxID", "hasCredential"} {
			if isEmptyJsonLdValue(org[key]) {
				outputMissing = append(outputMissing, key)
			}
		}
	} else {
		outputMissing = append(outputMissing, "Organization 实体")
	}

	evidence := []string{"已具备：" + strings.Join(have, "、")}
	if len(missing) > 0 {
		evidence = append(evidence, "缺失："+strings.Join(missing, "、"))
	}
	if len(outputMissing) > 0 {
		evidence = append(evidence, "JSON-LD 未输出："+strings.Join(outputMissing, "、"))
	}
	switch {
	case len(missing) == 0 && len(outputMissing) == 0:
		return newResult("G-25", Pass, evidence...)
	case len(missing) <= 1:
		return newResult("G-25", Partial, evidence...)
	default:
		return newResult("G-25", Fail, evidence...)
	}
}
