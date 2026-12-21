package provider

import (
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"kandaoni.com/anqicms/model"
)

const (
	includeDesktopUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
	includeMobileUA  = "Mozilla/5.0 (iPhone; CPU iPhone OS 15_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/15.0 Mobile/15E148 Safari/604.1"
	includeTimeout   = 8 * time.Second
	includeMaxBody   = 4 << 20
)

// 国内引擎直连；Google / Yandex / Yahoo 走环境变量代理
// （https_proxy / http_proxy / no_proxy）。这样服务进程配了代理来访问 Google 时，
// 不会把百度/搜狗/360/必应也一起绕到代理出口去。
var (
	includeDirectHTTPClient = &http.Client{
		Timeout: includeTimeout,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
	includeProxyHTTPClient = &http.Client{
		Timeout: includeTimeout,
		Transport: &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		},
	}
)

// includeEngine 描述一个收录量引擎：抓取失败（网络错误 / 反爬验证页 / 页面结构变化）
// 时 ok=false，调用方会沿用上一次成功抓到的值，避免把"抓取失败"写成 0。
type includeEngine struct {
	name  string
	fetch func(host string) (count int, ok bool)
	field func(*model.SpiderInclude) *int
}

var includeEngines = []includeEngine{
	{name: "baidu", fetch: fetchBaiduInclude, field: func(v *model.SpiderInclude) *int { return &v.BaiduCount }},
	{name: "sogou", fetch: fetchSogouInclude, field: func(v *model.SpiderInclude) *int { return &v.SogouCount }},
	{name: "360", fetch: fetchSoInclude, field: func(v *model.SpiderInclude) *int { return &v.SoCount }},
	{name: "bing", fetch: fetchBingInclude, field: func(v *model.SpiderInclude) *int { return &v.BingCount }},
	{name: "google", fetch: fetchGoogleInclude, field: func(v *model.SpiderInclude) *int { return &v.GoogleCount }},
	{name: "yandex", fetch: fetchYandexInclude, field: func(v *model.SpiderInclude) *int { return &v.YandexCount }},
	{name: "yahoo", fetch: fetchYahooInclude, field: func(v *model.SpiderInclude) *int { return &v.YahooCount }},
}

var (
	baiduIncludeBlocked  = []string{"安全验证", "bioc-static.cdn.bcebos.com/pages/ds_svcp", "wappass.baidu.com/static/captcha"}
	baiduIncludeEmpty    = []string{"抱歉，没有找到", "未找到相关结果", "没有找到与"}
	baiduIncludePatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)"all"\s*:\s*(\d+)`),
		regexp.MustCompile(`百度为您找到相关结果约?\s*([\d,]+)\s*个`),
		regexp.MustCompile(`找到相关结果约?\s*([\d,]+)\s*个`),
		regexp.MustCompile(`相关结果约?\s*([\d,]+)\s*个`),
		regexp.MustCompile(`约\s*([\d,]+)\s*个(?:网页|结果)`),
	}

	sogouIncludeBlocked  = []string{"sourceverifycode", "请输入验证码", "验证码用于确认", "/captcha/", "antip="}
	sogouIncludeEmpty    = []string{"没有找到相关结果", "抱歉，没有找到", "暂无搜索结果"}
	sogouIncludePatterns = []*regexp.Regexp{
		regexp.MustCompile(`找到约?\s*([\d,]+)\s*条结果`),
		regexp.MustCompile(`搜狗已为您找到约?\s*([\d,]+)\s*条`),
		regexp.MustCompile(`约\s*([\d,]+)\s*条(?:相关)?结果`),
		regexp.MustCompile(`(?i)'rn'\s*:\s*'(\d+)'`),
		regexp.MustCompile(`(?i)"rn"\s*:\s*"(\d+)"`),
	}

	soIncludeBlocked  = []string{"请输入验证码", "安全验证", "访问过于频繁", "antispider"}
	soIncludeEmpty    = []string{"抱歉，没有找到", "没有找到与", "未找到相关结果"}
	soIncludePatterns = []*regexp.Regexp{
		regexp.MustCompile(`该网站约\s*([\d,]+)\s*个网页被360搜索收录`),
		regexp.MustCompile(`找到相关结果约?\s*([\d,]+)\s*个`),
		regexp.MustCompile(`相关结果约?\s*([\d,]+)\s*个`),
		regexp.MustCompile(`约?\s*([\d,]+)\s*个网页被360搜索收录`),
	}

	bingIncludeBlocked  = []string{"输入验证码", "verify you are human"}
	bingIncludeEmpty    = []string{"没有与此相关的结果", "找不到与此相关的结果", "there are no results for", "did not match any documents"}
	bingIncludePatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)class=["']sb_count["'][^>]*>\s*(?:约\s*)?([\d,]+)`),
		regexp.MustCompile(`约?\s*([\d,]+)\s*条结果`),
		regexp.MustCompile(`(?i)About\s+([\d,]+)\s+results`),
		regexp.MustCompile(`(?i)([\d,]+)\s+results\b`),
	}

	googleIncludeBlocked  = []string{"httpservice/retry/enablejs", "unusual traffic", "/sorry/index", "consent.google.com", "captcha-form", "update your browser"}
	googleIncludeEmpty    = []string{"did not match any documents", "找不到和您查询的", "没有找到相关结果"}
	googleIncludePatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)id=["']result-stats["'][^>]*>[^0-9]{0,30}([\d,]+)`),
		regexp.MustCompile(`(?i)About\s+([\d,]+)\s+results`),
		regexp.MustCompile(`约\s*([\d,]+)\s*条结果`),
		regexp.MustCompile(`找到约?\s*([\d,]+)\s*条`),
		regexp.MustCompile(`(?i)([\d,]+)\s+results\b`),
	}

	yandexIncludeBlocked  = []string{"showcaptcha", "checkboxcaptcha", "smartcaptcha", "верификация", "verification", "jsdisabled", "/challenge"}
	yandexIncludeEmpty    = []string{"ничего не найдено", "ничего не нашлось", "no results found", "emptysearchresults"}
	yandexIncludePatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(?:нашлось|найдено|нашёл|нашел)[^0-9]{0,20}([\d\s\x{00a0}.,]+?\s*(?:тыс\.?|млн\.?|млрд\.?)?)\s*(?:результат|результата|результатов)`),
		regexp.MustCompile(`(?i)serp-adv__found[^>]*>[^0-9]{0,20}([\d\s\x{00a0}.,]+?\s*(?:тыс\.?|млн\.?|млрд\.?)?)`),
		regexp.MustCompile(`(?i)found\s+([\d,]+)\s+results`),
	}

	yahooIncludeBlocked  = []string{"captcha", "unusual traffic", "verify you are human"}
	yahooIncludeEmpty    = []string{"we did not find results", "没有找到", "did not match any"}
	yahooIncludePatterns = []*regexp.Regexp{
		regexp.MustCompile(`(?is)compPagination.{0,400}?([\d,]+)\s*results`),
		regexp.MustCompile(`(?i)About\s+([\d,]+)\s+results`),
		regexp.MustCompile(`(?i)of\s+([\d,]+)\s+results`),
		regexp.MustCompile(`约\s*([\d,]+)\s*条结果`),
		regexp.MustCompile(`找到约?\s*([\d,]+)\s*条`),
		regexp.MustCompile(`(?i)([\d,]+)\s+results\b`),
	}
)

// QuerySpiderInclude 记录网站的收录情况。
// 各引擎并发抓取；任一引擎失败时沿用上一次成功值，避免把反爬页/超时记成 0。
func (w *Website) QuerySpiderInclude() {
	if w.DB == nil || w.System == nil {
		return
	}
	frontUrl := w.System.BaseUrl
	if w.System.FrontUrl != "" {
		frontUrl = w.System.FrontUrl
	}
	link, err := url.Parse(frontUrl)
	if err != nil || link.Host == "" {
		return
	}
	host := link.Host

	var last model.SpiderInclude
	_ = w.DB.Model(&model.SpiderInclude{}).Order("id desc").Take(&last).Error

	type fetchResult struct {
		count int
		ok    bool
	}
	results := make([]fetchResult, len(includeEngines))
	var wg sync.WaitGroup
	for i := range includeEngines {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					log.Printf("[spider-include] %s 抓取 panic: %v", includeEngines[i].name, r)
					results[i] = fetchResult{}
				}
			}()
			count, ok := includeEngines[i].fetch(host)
			results[i] = fetchResult{count: count, ok: ok}
		}(i)
	}
	wg.Wait()

	var includeLog model.SpiderInclude
	for i, engine := range includeEngines {
		if results[i].ok {
			*engine.field(&includeLog) = results[i].count
			continue
		}
		previous := *engine.field(&last)
		*engine.field(&includeLog) = previous
		log.Printf("[spider-include] %s 抓取失败，沿用上次值 %d", engine.name, previous)
	}
	if err := w.DB.Create(&includeLog).Error; err != nil {
		log.Printf("[spider-include] 保存收录记录失败：%v", err)
	}
}

// ---- 兼容旧调用：只返回数值，失败时为 0 ----

func (w *Website) GetBaiduInclude(serverHost string) int {
	n, _ := fetchBaiduInclude(serverHost)
	return n
}

func (w *Website) GetSogouInclude(serverHost string) int {
	n, _ := fetchSogouInclude(serverHost)
	return n
}

func (w *Website) GetSoInclude(serverHost string) int {
	n, _ := fetchSoInclude(serverHost)
	return n
}

func (w *Website) GetBingInclude(serverHost string) int {
	n, _ := fetchBingInclude(serverHost)
	return n
}

func (w *Website) GetGoogleInclude(serverHost string) int {
	n, _ := fetchGoogleInclude(serverHost)
	return n
}

func (w *Website) GetYandexInclude(serverHost string) int {
	n, _ := fetchYandexInclude(serverHost)
	return n
}

func (w *Website) GetYahooInclude(serverHost string) int {
	n, _ := fetchYahooInclude(serverHost)
	return n
}

// ---- 各引擎抓取 ----

func fetchBaiduInclude(host string) (int, bool) {
	link := fmt.Sprintf("https://www.baidu.com/s?wd=site%%3A%s&tn=json&rn=10", url.QueryEscape(host))
	body, ok := fetchIncludeBody(link, includeDesktopUA, "zh-CN,zh;q=0.9", false)
	if !ok {
		return 0, false
	}
	return matchIncludeCount(body, baiduIncludeBlocked, baiduIncludeEmpty, baiduIncludePatterns)
}

func fetchSogouInclude(host string) (int, bool) {
	// PC 入口现在基本直接跳验证码，移动端结果页仍能返回并展示"找到约 N 条结果"。
	link := fmt.Sprintf("https://m.sogou.com/web/searchList.jsp?keyword=site%%3A%s", url.QueryEscape(host))
	body, ok := fetchIncludeBody(link, includeMobileUA, "zh-CN,zh;q=0.9", false)
	if !ok {
		return 0, false
	}
	return matchIncludeCount(body, sogouIncludeBlocked, sogouIncludeEmpty, sogouIncludePatterns)
}

func fetchSoInclude(host string) (int, bool) {
	link := fmt.Sprintf("https://www.so.com/s?q=site%%3A%s", url.QueryEscape(host))
	body, ok := fetchIncludeBody(link, includeDesktopUA, "zh-CN,zh;q=0.9", false)
	if !ok {
		return 0, false
	}
	return matchIncludeCount(body, soIncludeBlocked, soIncludeEmpty, soIncludePatterns)
}

func fetchBingInclude(host string) (int, bool) {
	link := fmt.Sprintf("https://www.bing.com/search?q=site%%3A%s", url.QueryEscape(host))
	body, ok := fetchIncludeBody(link, includeDesktopUA, "en-US,en;q=0.9,zh-CN;q=0.8", false)
	if !ok {
		return 0, false
	}
	return matchIncludeCount(body, bingIncludeBlocked, bingIncludeEmpty, bingIncludePatterns)
}

func fetchGoogleInclude(host string) (int, bool) {
	link := fmt.Sprintf("https://www.google.com/search?q=site%%3A%s&hl=en&num=10", url.QueryEscape(host))
	body, ok := fetchIncludeBody(link, includeDesktopUA, "en-US,en;q=0.9", true)
	if !ok {
		return 0, false
	}
	return matchIncludeCount(body, googleIncludeBlocked, googleIncludeEmpty, googleIncludePatterns)
}

func fetchYandexInclude(host string) (int, bool) {
	link := fmt.Sprintf("https://yandex.com/search/?text=site%%3A%s", url.QueryEscape(host))
	body, ok := fetchIncludeBody(link, includeDesktopUA, "ru-RU,ru;q=0.9,en-US;q=0.8", true)
	if !ok {
		return 0, false
	}
	return matchIncludeCount(body, yandexIncludeBlocked, yandexIncludeEmpty, yandexIncludePatterns)
}

func fetchYahooInclude(host string) (int, bool) {
	link := fmt.Sprintf("https://search.yahoo.com/search?p=site%%3A%s&ei=UTF-8", url.QueryEscape(host))
	body, ok := fetchIncludeBody(link, includeDesktopUA, "en-US,en;q=0.9", true)
	if !ok {
		return 0, false
	}
	return matchIncludeCount(body, yahooIncludeBlocked, yahooIncludeEmpty, yahooIncludePatterns)
}

// ---- 抓取与解析工具 ----

func fetchIncludeBody(targetURL, userAgent, acceptLanguage string, useProxy bool) (string, bool) {
	req, err := http.NewRequest(http.MethodGet, targetURL, nil)
	if err != nil {
		return "", false
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	if acceptLanguage != "" {
		req.Header.Set("Accept-Language", acceptLanguage)
	}
	client := includeDirectHTTPClient
	if useProxy {
		client = includeProxyHTTPClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, includeMaxBody))
	if err != nil || len(body) == 0 {
		return "", false
	}
	return string(body), true
}

// matchIncludeCount 先识别反爬/验证页，再按顺序匹配计数文案；都没有命中时
// 只有命中"无结果"文案才返回 0，否则视为抓取失败。
func matchIncludeCount(body string, blocked, empty []string, patterns []*regexp.Regexp) (int, bool) {
	if strings.TrimSpace(body) == "" || isIncludeBlocked(body, blocked) {
		return 0, false
	}
	for _, re := range patterns {
		matches := re.FindStringSubmatch(body)
		if len(matches) < 2 {
			continue
		}
		if count, ok := parseIncludeNumber(matches[1]); ok {
			return count, true
		}
	}
	if containsAnyFold(body, empty) {
		return 0, true
	}
	return 0, false
}

func isIncludeBlocked(body string, blocked []string) bool {
	return containsAnyFold(body, blocked)
}

func containsAnyFold(body string, keywords []string) bool {
	lower := strings.ToLower(body)
	for _, keyword := range keywords {
		if keyword != "" && strings.Contains(lower, strings.ToLower(keyword)) {
			return true
		}
	}
	return false
}

// parseIncludeNumber 解析抓到的数字文本：支持千分位逗号/空格/不换行空格、
// 小数点千分位，以及"тыс./млн./млрд./万/亿"等近似单位。
func parseIncludeNumber(raw string) (int, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimSpace(strings.TrimSuffix(s, "."))
	if s == "" {
		return 0, false
	}
	multiplier := 1
	lower := strings.ToLower(s)
	for _, suffix := range []struct {
		key string
		mul int
	}{
		{"тыс", 1000},
		{"thousand", 1000},
		{"млн", 1000000},
		{"million", 1000000},
		{"млрд", 1000000000},
		{"billion", 1000000000},
		{"万", 10000},
		{"亿", 100000000},
	} {
		if strings.HasSuffix(lower, suffix.key) {
			multiplier = suffix.mul
			s = strings.TrimSpace(s[:len(s)-len(suffix.key)])
			s = strings.TrimSpace(strings.TrimSuffix(s, "."))
			break
		}
	}
	clean := strings.NewReplacer(" ", "", "\u00a0", "", "\u202f", "", "\u2009", "", "'", "").Replace(strings.TrimSpace(s))
	if clean == "" {
		return 0, false
	}
	const maxIncludeCount = int64(9223372036854775807)
	if multiplier > 1 && multiplier != 10000 && multiplier != 100000000 {
		clean = strings.ReplaceAll(clean, ",", ".")
		value, err := strconv.ParseFloat(clean, 64)
		if err != nil || value < 0 {
			return 0, false
		}
		if value > float64(maxIncludeCount)/float64(multiplier) {
			return int(maxIncludeCount), true
		}
		return int(value * float64(multiplier)), true
	}
	clean = strings.NewReplacer(",", "", ".", "").Replace(clean)
	for _, r := range clean {
		if !unicode.IsDigit(r) {
			return 0, false
		}
	}
	if clean == "" {
		return 0, false
	}
	value, err := strconv.ParseInt(clean, 10, 64)
	if err != nil || value < 0 {
		return 0, false
	}
	if value > maxIncludeCount/int64(multiplier) {
		return int(maxIncludeCount), true
	}
	return int(value) * multiplier, true
}
