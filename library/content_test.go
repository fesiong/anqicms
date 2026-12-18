package library

import (
	"fmt"
	"log"
	"net/url"
	"strings"
	"testing"
)

func TestParseDescription(t *testing.T) {
	str := "广西玉林市博白县凤山中学一学生因点外卖，被校务人员按倒在地训斥教育，登上网络热搜。3月21日上午，博白县教育局回应记者时表示，有工作人员在调查处理此事，并将适时公布调查情况。网络视频显示，一名男生被一名黑衣男子按倒在地，该黑衣男子大声说道：“点多少次了啊，还这样搞……”随后，记者与广西玉林市博白县凤山中学取得联系，相关负责人称，视频中的男生是因为点外卖被批评，学校对安全管理很严格，外面食品不能带进学校的，另外已针对该校务人员的工作方法进行了批评教育。据央视网报道，3月20日上午，牙冠竞价挂网于在四川成都举行并产生入围结果。口腔牙齿种植的费用大致包括种植体、牙冠和医疗服务费用三部分。其中，种植体集中带量采购已于今年1月开展，中选产品价格平均降至900多元，平均降幅55%；医疗服务方面，此前国家医保局发文要求，三级公立医院单颗常规种植牙医疗服务价格调控目标为4500元，多地已根据要求出台或落实了相关政策；叠加此次牙冠竞价挂网，预计种植一颗牙的整体费用有望降低50%左右。"

	desc := ParseDescription(str, 250)

	log.Println(desc)
}

func TestParseContentTitles(t *testing.T) {
	str := `<h2>H2 title</h2>
<h3>H3 title</h3>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h2>H2 title</h2>
<h3>H3 title</h3>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h3>H3 title</h3>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h3>H3 title</h3>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h2>H2 title</h2>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h2>H2 title</h2>
<h3>H3 title</h3>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h4>H4 title</h4>
<h4>H4 title</h4>
`

	titles, content := ParseContentTitles(str, "list")

	for i, title := range titles {
		fmt.Println("Level1", i, title.Prefix, title.Tag, title.Level, title.Title)
		for j, child := range title.Children {
			fmt.Println("Level2", i, j, child.Prefix, child.Tag, child.Level, child.Title)
			for k, child2 := range child.Children {
				fmt.Println("Level3", i, j, k, child2.Prefix, child2.Tag, child2.Level, child2.Title)
				for l, child3 := range child2.Children {
					fmt.Println("Level4", i, j, k, l, child3.Prefix, child3.Tag, child3.Level, child3.Title)
				}
			}
		}
	}
	log.Println(content)
}

func TestParseURL(t *testing.T) {
	link := "https://www.google.com/search?q=hello+world"
	parsed, err := url.Parse(link)
	if err != nil {
		log.Println(err)
	} else {
		log.Println(parsed.Scheme, parsed.Host, parsed.Path, parsed.RawQuery)
	}
}

// AI 蜘蛛必须在默认识别表里拥有独立名字，否则会落到 "other"，
// 后台蜘蛛记录就看不到具体是哪家 AI 在抓取。
func TestGetSpiderAICrawlers(t *testing.T) {
	cases := []struct {
		name string
		ua   string
		want string
	}{
		// 搜索引擎（防回归）
		{"googlebot", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", "google"},
		{"bingbot", "Mozilla/5.0 (compatible; bingbot/2.0; +http://www.bing.com/bingbot.htm)", "bing"},
		{"baiduspider", "Mozilla/5.0 (compatible; Baiduspider/2.0; +http://www.baidu.com/search/spider.html)", "baidu"},
		// AI 蜘蛛
		{"gptbot", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; GPTBot/1.0; +https://openai.com/gptbot", "GPTBot"},
		{"oai-searchbot", "Mozilla/5.0 compatible; OAI-SearchBot/1.0; +https://openai.com/searchbot", "GPTBot"},
		{"chatgpt-user", "ChatGPT-User/1.0 (+https://openai.com/bot)", "GPTBot"},
		{"claudebot", "ClaudeBot/1.0 (+https://www.anthropic.com/claudebot)", "ClaudeBot"},
		{"anthropic-ai", "anthropic-ai/1.0", "ClaudeBot"},
		{"claude-web", "Claude-Web/1.0 (+https://www.anthropic.com/claude)", "ClaudeBot"},
		// Claude 的用户触发抓取。官方联系串是 Claude-User@，不含 claudebot 子串，
		// 两种写法都必须命中；只测带 claudebot 的那种会把"蹭到品牌"当成"已覆盖"。
		{"claude-user", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; Claude-User/1.0; +Claude-User@anthropic.com)", "ClaudeBot"},
		{"claude-user-bare", "Claude-User/1.0", "ClaudeBot"},
		{"claude-user-leaky-contact", "Mozilla/5.0 compatible; Claude-User/1.0; +claudebot@anthropic.com", "ClaudeBot"},
		{"perplexitybot", "PerplexityBot/1.0 (+http://www.perplexity.ai/bot)", "PerplexityBot"},
		{"perplexity-user", "Perplexity-User/1.0", "PerplexityBot"},
		{"google-extended", "Mozilla/5.0 (compatible; Google-Extended/1.0)", "GoogleAI"},
		{"applebot-extended", "Applebot-Extended/1.0", "AppleAI"},
		{"meta-externalagent", "meta-externalagent/1.1 (+https://developers.facebook.com/docs/sharing/webmasters/crawler)", "MetaAI"},
		{"amazonbot", "Amazonbot/0.1 (+https://developer.amazon.com/support/amazonbot)", "Amazonbot"},
		{"ccbot", "CCBot/2.0 (https://commoncrawl.org/faq/)", "CCBot"},
		{"cohere-ai", "cohere-ai/1.0", "Cohere"},
		{"youbot", "YouBot/1.0; +https://you.com/youbot", "YouBot"},
		{"mistralai-user", "Mozilla/5.0 (compatible; MistralAI-User/1.0)", "MistralAI"},
		// 国内 AI 蜘蛛
		{"doubaobot", "Mozilla/5.0 (compatible; Doubaobot/1.0; +https://www.doubao.com/bot)", "DoubaoBot"},
		{"doubao-user", "Doubao-User/1.0 (+https://www.doubao.com/)", "DoubaoBot"},
		{"deepseekbot", "Mozilla/5.0 (compatible; DeepSeekBot/1.0; +https://www.deepseek.com/bot)", "DeepSeekBot"},
		{"deepseek-bot", "DeepSeek-Bot/1.0", "DeepSeekBot"},
		{"deepseek-user", "DeepSeek-User/1.0", "DeepSeekBot"},
		{"erniebot", "Mozilla/5.0 (compatible; ERNIEBot/1.0; +https://yiyan.baidu.com/bot)", "ERNIEBot"},
		{"yiyanbot", "Mozilla/5.0 (compatible; YiyanBot/1.0; +https://yiyan.baidu.com)", "ERNIEBot"},
		{"yuanbaobot", "YuanbaoBot/1.0 (+https://yuanbao.tencent.com/)", "YuanbaoBot"},
		{"tencentaispider", "Mozilla/5.0 (compatible; TencentAIspider/1.0)", "YuanbaoBot"},
		{"qwenbot", "Mozilla/5.0 (compatible; QwenBot/1.0)", "QwenBot"},
		{"moonshotbot", "MoonshotBot/1.0 (+https://platform.moonshot.cn/)", "KimiBot"},
		{"kimibot", "KimiBot/1.0", "KimiBot"},
		{"kimi-user", "Kimi-User/1.0", "KimiBot"},
		{"chatglm-spider", "Mozilla/5.0 (compatible; ChatGLM-Spider/1.0; +https://chatglm.cn/)", "ChatGLM"},
		{"chatglm-spider-zhipu", "Mozilla/5.0 (compatible; ChatGLM-Spider/1.0; +https://zhipu.ai/spider)", "ChatGLM"},
		// 线上 access.log 实况确认、旧规则漏网的蜘蛛（UA 原文已从日志抓取核对）
		{"linkupbot", "linkupbot/1.0 (linkupbot for web indexing; https://linkup.so/bot; bot@linkup.so)", "LinkupBot"},
		{"exasearchbot", "Mozilla/5.0 (compatible; exasearchbot/1.0; +https://crawler.exa.ai/)", "ExaBot"},
		{"dataforseobot", "Mozilla/5.0 (compatible; dataforseobot/1.0; +https://dataforseo.com/dataforseo-bot)", "DataForSeoBot"},
		{"elevenlabscrawler", "Mozilla/5.0 (compatible; elevenlabscrawler/1.0; +https://elevenlabs.io/docs/bots)", "ElevenLabs"},
		{"duckassistbot", "duckassistbot/1.2; (+http://duckduckgo.com/duckassistbot.html)", "DuckAssist"},
		{"bravebot", "Mozilla/5.0 applewebkit/537.36 (khtml, like gecko; compatible; bravebot/1.0; +https://search.brave.com/help/brave-search-crawler) chrome/w.x.y.z safari/537.36", "BraveBot"},
		{"grokbot", "Mozilla/5.0 (compatible; grokbot/1.0; +https://x.ai/)", "GrokBot"},
		{"oai-adsbot", "Mozilla/5.0 applewebkit/537.36 (khtml, like gecko); compatible; oai-adsbot/1.0; +https://openai.com/adsbot", "GPTBot"},
		{"azureai-searchbot", "Mozilla/5.0 applewebkit/537.36 (khtml, like gecko); compatible; azureai-searchbot/1.0;", "AzureAI"},
		// Anthropic/Kimi 的新 UA 不含 claudebot/kimibot 子串，必须单独登记
		{"claude-searchbot", "Mozilla/5.0 applewebkit/537.36 (khtml, like gecko; compatible; claude-searchbot/1.0; +claudebot@anthropic.com)", "ClaudeBot"},
		{"claude-searchbot-no-mail", "Mozilla/5.0 (compatible; claude-searchbot/1.0; +https://www.anthropic.com/)", "ClaudeBot"},
		{"kimi-searchbot", "Mozilla/5.0 (compatible; kimi-searchbot/1.0; +https://kimi.ai/)", "KimiBot"},
		// 传统百度搜索不能被 AI 规则抢走
		{"baiduspider-unchanged", "Mozilla/5.0 (compatible; Baiduspider/2.0; +http://www.baidu.com/search/spider.html)", "baidu"},
		// 兜底不能丢：未知 bot 仍是 other，普通浏览器不记录
		{"unknown-bot", "SomeRandomBot/1.0", "other"},
		{"browser", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/120.0", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := GetSpider(tc.ua); got != tc.want {
				t.Fatalf("GetSpider(%q) = %q, want %q", tc.ua, got, tc.want)
			}
		})
	}
}

// 反向对照：用不含 AI 规则的旧表，AI UA 必须落到 "other"。
// 证明上一条测试的断言确实由新增规则决定，而不是 bot 兜底碰巧命中。
func TestGetSpiderAICrawlersNegativeControl(t *testing.T) {
	legacy := []NameVal{
		{Name: "googlebot", Val: "google"},
		{Name: "bingbot", Val: "bing"},
		{Name: "baiduspider", Val: "baidu"},
		{Name: "360spider", Val: "360"},
		{Name: "yahoo!", Val: "yahoo"},
		{Name: "sogou", Val: "sogou"},
		{Name: "bytespider", Val: "byte"},
		{Name: "yisouspider", Val: "yisou"},
		{Name: "yandexbot", Val: "yandex"},
		{Name: "spider", Val: "other"},
		{Name: "bot", Val: "other"},
	}
	for _, tc := range []struct{ ua, newVal string }{
		{"Mozilla/5.0 compatible; GPTBot/1.0", "GPTBot"},
		{"ClaudeBot/1.0 (+https://www.anthropic.com/claudebot)", "ClaudeBot"},
		{"PerplexityBot/1.0 (+http://www.perplexity.ai/bot)", "PerplexityBot"},
		{"Mozilla/5.0 (compatible; Google-Extended/1.0)", "GoogleAI"},
		{"Mozilla/5.0 compatible; Claude-User/1.0; +Claude-User@anthropic.com", "ClaudeBot"},
		{"Mozilla/5.0 (compatible; MistralAI-User/1.0)", "MistralAI"},
	} {
		if got := resolveSpider(legacy, tc.ua); got == tc.newVal {
			t.Fatalf("旧表下 %q 也命中 %q，反向对照无效", tc.ua, got)
		}
	}
}

// 反向对照：Claude-User / MistralAI-User 的 UA 里既无 bot 也无 spider，
// 末尾的通用兜底抓不住它们 —— 证明这两条必须显式登记，靠兜底只会一条都记不上。
func TestUserTriggeredAINotCaughtByGenericFallback(t *testing.T) {
	fallbackOnly := []NameVal{{Name: "spider", Val: "other"}, {Name: "bot", Val: "other"}}
	for _, ua := range []string{
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; Claude-User/1.0; +Claude-User@anthropic.com)",
		"Mozilla/5.0 (compatible; MistralAI-User/1.0)",
	} {
		if got := resolveSpider(fallbackOnly, ua); got != "" {
			t.Fatalf("%q 被兜底表命中成 %q，反向对照无效", ua, got)
		}
		if got := GetSpider(ua); got == "" || got == "other" {
			t.Fatalf("%q 在真实规则表下 = %q，说明没有登记成独立品牌", ua, got)
		}
	}
}

// AI 规则必须排在通用 spider/bot 兜底之前，否则会被提前截获成 other。
func TestAISpiderRulesBeforeGenericFallback(t *testing.T) {
	fallback := -1
	for i, v := range SpiderNames {
		if v.Name == "bot" || v.Name == "spider" {
			fallback = i
			break
		}
	}
	if fallback < 0 {
		t.Fatal("SpiderNames 缺少通用 spider/bot 兜底规则")
	}
	aiCount := 0
	for _, v := range SpiderNames[:fallback] {
		if v.Val == "GPTBot" || v.Val == "ClaudeBot" || v.Val == "PerplexityBot" {
			aiCount++
		}
	}
	if aiCount < 3 {
		t.Fatalf("通用兜底之前只有 %d 条 AI 规则，AI 蜘蛛会被归成 other", aiCount)
	}
}

// TestSpiderKindTableIsComplete 穷举 SpiderNames：每条规则都必须带合法类别。
// 类别是「按类别拦截」与自动生成 robots.txt 的唯一依据，漏标一条的后果是
// 该爬虫永远落不进任何分类开关 —— 拦了训练类却照常被抓，而且不报任何错。
func TestSpiderKindTableIsComplete(t *testing.T) {
	allowed := make(map[string]bool, len(SpiderKinds))
	for _, kind := range SpiderKinds {
		allowed[kind] = true
	}
	if len(allowed) != 4 {
		t.Fatalf("类别常量应为 4 个，实际 %d: %v", len(allowed), SpiderKinds)
	}
	for _, rule := range SpiderNames {
		if rule.Kind == "" {
			t.Errorf("规则 %q → %q 未标类别（会被任何分类开关漏掉）", rule.Name, rule.Val)
			continue
		}
		if !allowed[rule.Kind] {
			t.Errorf("规则 %q 的类别 %q 不在枚举内", rule.Name, rule.Kind)
		}
	}
	// 兜底规则必须位于表尾且归 other：否则具体品牌会被截成 other，分类全乱。
	if n := len(SpiderNames); n < 2 || SpiderNames[n-1].Name != "bot" || SpiderNames[n-2].Name != "spider" {
		t.Errorf("兜底规则必须位于表尾，实际最后两条: %+v", SpiderNames[len(SpiderNames)-2:])
	}
}

// TestGetSpiderKind 钉住「同一品牌下不同 token 属于不同类别」这件事。
// GPTBot 品牌下训练/检索/用户触发三类 token 并存，按品牌归类必然出错。
func TestGetSpiderKind(t *testing.T) {
	for _, tt := range []struct {
		name      string
		ua        string
		wantBrand string
		wantKind  string
	}{
		{"Googlebot", "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)", "google", SpiderKindSearch},
		{"Baiduspider", "Mozilla/5.0 (compatible; Baiduspider/2.0; +http://www.baidu.com/search/spider.html)", "baidu", SpiderKindSearch},
		{"GPTBot", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; GPTBot/1.2; +https://openai.com/gptbot", "GPTBot", SpiderKindTrain},
		{"OAI-SearchBot", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; OAI-SearchBot/1.0; +https://openai.com/searchbot", "GPTBot", SpiderKindSearch},
		{"ChatGPT-User", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; ChatGPT-User/1.0; +https://openai.com/bot", "GPTBot", SpiderKindUser},
		{"ClaudeBot", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; ClaudeBot/1.0; +claudebot@anthropic.com)", "ClaudeBot", SpiderKindTrain},
		{"Claude-SearchBot", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; Claude-SearchBot/1.0; +Claude-SearchBot@anthropic.com)", "ClaudeBot", SpiderKindSearch},
		{"Claude-User", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; Claude-User/1.0; +Claude-User@anthropic.com)", "ClaudeBot", SpiderKindUser},
		{"PerplexityBot", "Mozilla/5.0 (compatible; PerplexityBot/1.0; +https://perplexity.ai/perplexitybot)", "PerplexityBot", SpiderKindSearch},
		{"Perplexity-User", "Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; Perplexity-User/1.0; +https://perplexity.ai/perplexity-user)", "PerplexityBot", SpiderKindUser},
		{"CCBot", "CCBot/2.0 (https://commoncrawl.org/faq/)", "CCBot", SpiderKindTrain},
		{"未知机器人", "SomeRandomCrawler/1.0 (spider)", "other", SpiderKindOther},
		{"真人浏览器", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0 Safari/537.36", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := GetSpider(tt.ua); got != tt.wantBrand {
				t.Fatalf("品牌 = %q, want %q", got, tt.wantBrand)
			}
			if got := GetSpiderKind(tt.ua); got != tt.wantKind {
				t.Fatalf("类别 = %q, want %q", got, tt.wantKind)
			}
		})
	}
}

// TestSpiderKindCannotComeFromBrand 是反向对照的一种形态：
// 假设「类别 = 品牌映射」（GPTBot 品牌全归 train、ClaudeBot 全归 train），
// 那么 OAI-SearchBot / ChatGPT-User 都会被算成训练类。这里要求按品牌推导
// 的结果与实际类别不同 —— 如果哪天有人把类别改成按品牌推导，本用例会红。
func TestSpiderKindCannotComeFromBrand(t *testing.T) {
	// 只保留「品牌 → 类别」这一层的朴素映射，故意按主要用途给品牌定类。
	brandKind := map[string]string{
		"google":        SpiderKindSearch,
		"bing":          SpiderKindSearch,
		"baidu":         SpiderKindSearch,
		"GPTBot":        SpiderKindTrain,
		"ClaudeBot":     SpiderKindTrain,
		"PerplexityBot": SpiderKindSearch,
		"other":         SpiderKindOther,
	}
	for _, ua := range []string{
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; OAI-SearchBot/1.0; +https://openai.com/searchbot",
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko; compatible; Claude-SearchBot/1.0; +Claude-SearchBot@anthropic.com)",
		"Mozilla/5.0 AppleWebKit/537.36 (KHTML, like Gecko); compatible; ChatGPT-User/1.0; +https://openai.com/bot",
	} {
		brand := GetSpider(ua)
		if brandKind[brand] == GetSpiderKind(ua) {
			t.Fatalf("%q 的类别与品牌推导结果相同（%q），按品牌归类会误伤，反向对照失效", ua, brandKind[brand])
		}
	}
}

// 普通 Markdown 仍把软换行交给 HTML 空白折叠；邮件专用变体必须补 <br>。
func TestMarkdownToHTMLWithBreaks(t *testing.T) {
	md := "Hello,\n\nUser Name: A\nContact: B\nEmail: C\n\nMessage: D"
	plain := MarkdownToHTML(md)
	if strings.Contains(plain, "<br>") {
		t.Fatalf("普通 Markdown 不应新增 <br>: %s", plain)
	}
	if !strings.Contains(plain, "User Name: A\nContact: B") {
		t.Fatalf("普通 Markdown 软换行行为被改变: %s", plain)
	}
	withBreaks := MarkdownToHTMLWithBreaks(md)
	for _, want := range []string{"User Name: A<br>", "Contact: B<br>", "Email: C", "Message: D"} {
		if !strings.Contains(withBreaks, want) {
			t.Errorf("邮件 Markdown 缺少 %q: %s", want, withBreaks)
		}
	}
	// 代码块里的换行不是软换行，不能插入 <br>。
	code := MarkdownToHTMLWithBreaks("```\nline1\nline2\n```")
	if strings.Contains(code, "<br>") {
		t.Errorf("代码块不应插入 <br>: %s", code)
	}
}
