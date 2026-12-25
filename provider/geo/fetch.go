package geo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// DefaultTimeout / DefaultConcurrency 是抓取默认值。
//
// 2 秒的取舍：GEO 审计是「站在外部抓取者视角」看站点，超时太长会把一次审计
// 拖到几分钟（30+ 页 × 慢响应），太短会把正常但偏慢的页面误判成不可访问。
// 2s 与主流 AI 爬虫的单页等待量级接近，且 TTFB 检查本身也有独立阈值。
const (
	DefaultTimeout     = 2 * time.Second
	DefaultConcurrency = 2
	// maxBodyBytes 限制单页读取体积，避免一个超大附件把审计内存打爆。
	maxBodyBytes = 4 << 20
)

// ContentUA 是内容抓取（首页/样本/robots/sitemap/llms）专用的普通浏览器 UA。
//
// 为什么不让内容抓取轮换 AI 爬虫 UA：站点按 geo_open 等策略会主动用 HTTP 403
// 拦训练类爬虫（GPTBot/ClaudeBot），若首页抓取首发命中它们，整次审计连 HTML 都
// 拿不到就直接失败，既出不了报告，也看不到「被拦」这一事实本身。
// 「爬虫是否被拦」由 ProbeUAs 单独探测，结果作为 G-02 的证据。
const ContentUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/122.0 Safari/537.36"

// UAPool 是抓取时轮换的 UA。用不同 UA 是因为部分站点/CDN 对未知 UA
// 直接返回 403 或精简页；只用一个 UA 抓不到真实形态，也测不出「被拦」。
var UAPool = []string{
	"Mozilla/5.0 (compatible; GPTBot/1.1; +https://openai.com/gptbot)",
	"Mozilla/5.0 (compatible; ClaudeBot/1.0; +claudebot@anthropic.com)",
	"Mozilla/5.0 (compatible; PerplexityBot/1.0; +https://perplexity.ai/perplexitybot)",
	"Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)",
	ContentUA,
}

// UAProbeDef 是一次「模拟指定爬虫访问首页」的探测定义。
type UAProbeDef struct {
	Name string
	Kind string // search/train/user，与 CrawlAgents 的类别口径一致
	UA   string
}

// UAProbe 是一次爬虫 UA 探测的结果。
type UAProbe struct {
	Name       string
	Kind       string
	UA         string
	StatusCode int
	OK         bool
	Err        error
}

// ProbeUAs 是首页 HTTP 层探测用的爬虫 UA 清单。
// 类别与 library 的蜘蛛分类、CrawlAgents 的 robots 分组口径对齐：
// 检索类必须放行，训练类/用户触发类被 403 属于站点允许的防训练策略。
var ProbeUAs = []UAProbeDef{
	{"GPTBot", "train", UAPool[0]},
	{"ClaudeBot", "train", UAPool[1]},
	{"OAI-SearchBot", "search", "Mozilla/5.0 (compatible; OAI-SearchBot/1.0; +https://openai.com/searchbot)"},
	{"Claude-SearchBot", "search", "Mozilla/5.0 (compatible; Claude-SearchBot/1.0; +claudebot@anthropic.com)"},
	{"PerplexityBot", "search", UAPool[2]},
	{"Googlebot", "search", UAPool[3]},
}

// Seed 是调用方注入的候选页面（来自站点数据库的栏目/文章/页面）。
//
// geo 包不查库：候选清单由 provider 侧按栏目分层取好再传进来，
// 这样引擎可以脱离数据库单测，也避免 provider ↔ geo 循环依赖。
type Seed struct {
	URL  string `json:"url"`
	Kind string `json:"kind"` // home/about/contact/product/article/list
}

// Options 是一次审计的输入。
type Options struct {
	BaseURL     string        // 站点对外地址，必须以 http(s):// 开头
	Timeout     time.Duration // 单请求超时，默认 2s
	Concurrency int           // 抓取并发，默认 2
	MaxSamples  int           // 采样上限，默认 40（下限 30 由采样器保证）
	Seeds       []Seed        // 调用方注入的候选页面

	// Manual 是已确认的人工判读结论，key = 检查项 ID，value = pass|fail。
	// 没有条目的检查项一律记 unknown，机器不代填。
	Manual map[string]string

	// 实体配置快照（provider 侧从 PluginGeoConfig 拷贝，引擎不依赖 config 包）。
	Entity EntitySnapshot

	RequiredPhrases  []string
	ForbiddenPhrases []string

	// OnProgress 是可选进度回调。审计在后台协程跑，前端靠它把
	// 「抓取中/检查中」推给状态端点；不传就静默跑。
	OnProgress func(stage string, current, total int)
}

// EntitySnapshot 是审计需要的实体字段快照。
type EntitySnapshot struct {
	Name                    string
	LegalName               string
	UnifiedSocialCreditCode string
	Url                     string
	Logo                    string
	Telephone               string
	Email                   string
	StreetAddress           string
	AddressLocality         string
	AddressRegion           string
	PostalCode              string
	AddressCountry          string
	AreaServed              []string
	Credentials             []string // 已拍平成「名称(颁发机构)」
	SameAs                  []string // 已拍平成 URL
	SameAsTypes             []string // 与 SameAs 一一对应的类型
	FoundedDate             string
}

// Fetched 是一次页面抓取的结果。
type Fetched struct {
	URL         string
	FinalURL    string // 跟随跳转后的地址
	StatusCode  int
	ContentType string
	Body        []byte
	Duration    time.Duration
	Err         error
	UA          string
	Location    string // 3xx 响应的 Location 头（不跟随跳转时用于判定跳转目标）
}

// OK 表示拿到了可用于解析的响应。
func (f Fetched) OK() bool {
	return f.Err == nil && f.StatusCode >= 200 && f.StatusCode < 300 && len(f.Body) > 0
}

// Fetcher 负责按 UA 池与并发上限抓取同源页面。
type Fetcher struct {
	client           *http.Client
	noRedirectClient *http.Client
	base             *url.URL
	concurrency      int
	uaPool           []string

	mu      sync.Mutex
	uaIndex int
}

// NewFetcher 构造抓取器。
//
// 只允许抓 BaseURL 同源的地址：审计输入包含「站点自己配置的 URL」，
// 若配置被改成内网地址，放开同源限制就等于给了一个 SSRF 跳板。
func NewFetcher(baseURL string, timeout time.Duration, concurrency int) (*Fetcher, error) {
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("站点地址不可用：%q", baseURL)
	}
	if base.Scheme != "http" && base.Scheme != "https" {
		return nil, fmt.Errorf("站点地址必须以 http(s) 开头：%q", baseURL)
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if concurrency <= 0 {
		concurrency = DefaultConcurrency
	}
	// 不跟随外部跳转：跳转到别的域名时直接停在 3xx，由检查项判定，
	// 避免把审计变成「替站点访问第三方」。
	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("跳转次数过多")
			}
			if req.URL.Host != base.Host {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	// 不跟随任何跳转，供协议判定类检查（如 G-01 探测 http→https 是否 301）使用：
	// 跟随跳转后只看得到最终 200，会把「301 到 https」误判成「直接 200」。
	noRedirectClient := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &Fetcher{client: client, noRedirectClient: noRedirectClient, base: base, concurrency: concurrency, uaPool: UAPool}, nil
}

// nextUA 轮换 UA。并发抓取时各 goroutine 拿到不同 UA，避免整次审计
// 被单一 UA 的频控命中而整体失真。
func (f *Fetcher) nextUA() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	ua := f.uaPool[f.uaIndex%len(f.uaPool)]
	f.uaIndex++
	return ua
}

// Resolve 把相对地址补成绝对地址，并校验同源。返回空串表示不允许抓取。
func (f *Fetcher) Resolve(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if !u.IsAbs() {
		u = f.base.ResolveReference(u)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	if u.Host != f.base.Host {
		return ""
	}
	return u.String()
}

// Get 抓取单个地址，UA 按 UAPool 轮换。
func (f *Fetcher) Get(ctx context.Context, rawURL string) Fetched {
	return f.get(ctx, rawURL, f.client, "")
}

// GetWithUA 用指定 UA 抓取单个地址；ua 为空时回落到 UA 池轮换。
func (f *Fetcher) GetWithUA(ctx context.Context, rawURL, ua string) Fetched {
	return f.get(ctx, rawURL, f.client, ua)
}

// GetNoRedirect 抓取单个地址但不跟随跳转，返回原始 3xx 状态码与 Location。
//
// G-01 必须用这个：同域 http→https 的 301 会被默认客户端直接跟随，
// 最终拿到 https 的 200，从而把「已强制跳转」误判成「未跳转」。
func (f *Fetcher) GetNoRedirect(ctx context.Context, rawURL string) Fetched {
	return f.get(ctx, rawURL, f.noRedirectClient, "")
}

// GetNoRedirectWithUA 用指定 UA 抓取但不跟随跳转。
func (f *Fetcher) GetNoRedirectWithUA(ctx context.Context, rawURL, ua string) Fetched {
	return f.get(ctx, rawURL, f.noRedirectClient, ua)
}

func (f *Fetcher) get(ctx context.Context, rawURL string, client *http.Client, ua string) Fetched {
	target := f.Resolve(rawURL)
	if target == "" {
		return Fetched{URL: rawURL, Err: errors.New("非本站地址，已跳过")}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return Fetched{URL: target, Err: err}
	}
	if ua == "" {
		ua = f.nextUA()
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return Fetched{URL: target, Err: err, Duration: time.Since(started), UA: ua}
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	result := Fetched{
		URL:         target,
		FinalURL:    resp.Request.URL.String(),
		StatusCode:  resp.StatusCode,
		ContentType: resp.Header.Get("Content-Type"),
		Location:    resp.Header.Get("Location"),
		Body:        body,
		Duration:    time.Since(started),
		UA:          ua,
	}
	if readErr != nil {
		result.Err = readErr
	}
	return result
}

// GetMany 按并发上限抓取一批内容地址，统一用 ContentUA，结果以 URL 为键回传。
//
// 并发固定为 Options.Concurrency（默认 2）：审计是打在真实站点上的，
// 一口气发几十个请求既可能触发 WAF，也会让「响应时间」这项失真。
func (f *Fetcher) GetMany(ctx context.Context, urls []string) map[string]Fetched {
	return f.GetManyWithUA(ctx, urls, ContentUA)
}

// GetManyWithUA 用指定 UA 并发抓取一批地址；ua 为空时逐个按 UA 池轮换。
func (f *Fetcher) GetManyWithUA(ctx context.Context, urls []string, ua string) map[string]Fetched {
	out := make(map[string]Fetched, len(urls))
	if len(urls) == 0 {
		return out
	}
	type item struct {
		url string
		res Fetched
	}
	jobs := make(chan string)
	results := make(chan item, f.concurrency)
	var wg sync.WaitGroup

	for i := 0; i < f.concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for u := range jobs {
				results <- item{url: u, res: f.GetWithUA(ctx, u, ua)}
			}
		}()
	}
	go func() {
		for _, u := range urls {
			jobs <- u
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()

	for it := range results {
		out[it.url] = it.res
	}
	return out
}

// htmlHash 计算页面内容指纹（前 16 位十六进制），用于报告里标注
// 「两次审计面对的是否是同一份内容」。
func htmlHash(body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])[:16]
}
