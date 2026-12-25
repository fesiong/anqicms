package geo

// CheckVersion 是检查口径版本。改了任何 CheckDef 的权重/判据都要提升它：
// 报告里存这个版本号，跨版本的分数不可直接比较。
//
// 口径来源：Q/SWKJ 001—2026《生成式引擎优化（GEO）企业网站建设规范》。
// 仓库里只落过 G-01/G-03/G-06/G-11（否决项）、G-11/G-12/G-18/G-19/G-20/
// G-22/G-24 这些编号的零散引用，标准全文不在代码库内。因此：
//   - 标注「标准」的条目，编号与名称来自代码内已有引用，判据按条文语义实现；
//   - 标注「通用」的条目是通用 GEO 实践补齐，未与标准条款逐字对齐。
//
// 拿到标准全文后只需改这张表 + 提升 CheckVersion，实现层按 ID 分发，不会散落。
const CheckVersion = "2026.12-r2"

// CheckDefs 是全部检查项。权重合计必须为 100（TestCheckCatalogIsConsistent 会校验）。
var CheckDefs = []CheckDef{
	{
		ID: "G-01", Title: "站点可访问且强制 HTTPS", Dimension: DimAccess, Weight: 6, Veto: true,
		Suggestion: "确保首页与核心页在 2 秒内返回 200，http 跳转 https，且不带登录墙/验证码拦截。",
		Basis:      "标准（否决项）",
	},
	{
		ID: "G-02", Title: "robots.txt 允许检索类 AI 爬虫", Dimension: DimMachine, Weight: 5,
		Suggestion: "在 robots.txt 显式 Allow OAI-SearchBot / Claude-SearchBot / PerplexityBot / Googlebot / bingbot / Baiduspider，并确保 HTTP 层不对这些检索类 UA 返回 403；训练类爬虫可单独成组。",
		Basis:      "标准",
	},
	{
		ID: "G-03", Title: "sitemap 可访问且条目有效", Dimension: DimMachine, Weight: 5, Veto: true,
		Suggestion: "生成并提交 sitemap.xml（或 sitemap.txt），确保 robots.txt 里声明 Sitemap，抽检条目均返回 200。",
		Basis:      "标准（否决项）",
	},
	{
		ID: "G-04", Title: "首页 JSON-LD 存在且可解析", Dimension: DimMachine, Weight: 4,
		Suggestion: "在首页输出 Organization/WebSite 结构化数据，JSON 必须完整可解析，不能有尾逗号或注释。",
		Basis:      "标准",
	},
	{
		ID: "G-05", Title: "核心页面类型覆盖", Dimension: DimAccess, Weight: 4,
		Suggestion: "站点至少具备首页、关于、联系、产品/服务、文章详情、列表页六类可抓取页面，且能从首页两跳内到达。",
		Basis:      "通用",
	},
	{
		ID: "G-06", Title: "正文不依赖 JavaScript 渲染", Dimension: DimAccess, Weight: 4, Veto: true,
		Suggestion: "AI 爬虫不执行 JS：正文、标题、结构化数据必须在服务端直出的 HTML 里，不能靠前端请求后再渲染。",
		Basis:      "标准（否决项）",
	},
	{
		ID: "G-07", Title: "每页 H1 唯一且与 title 呼应", Dimension: DimSemantic, Weight: 3,
		Suggestion: "每页保留且仅保留一个 H1，内容与 title 主标题一致；列表页不要用多个 H1 堆关键词。",
		Basis:      "标准",
	},
	{
		ID: "G-08", Title: "语义化结构完整", Dimension: DimSemantic, Weight: 3,
		Suggestion: "使用 header/main/article/nav/footer 等语义标签包裹对应区域，避免整站 div 堆叠。",
		Basis:      "通用",
	},
	{
		ID: "G-09", Title: "结构化呈现（表格/有序列表/定义列表）", Dimension: DimSemantic, Weight: 3,
		Suggestion: "把可枚举的信息（参数、步骤、对比、术语）用 table/ol/dl 表达，模型更易抽取。",
		Basis:      "标准",
	},
	{
		ID: "G-10", Title: "图片 alt 覆盖率", Dimension: DimSemantic, Weight: 3,
		Suggestion: "正文图片补 alt，描述图片承载的事实而不是文件名；装饰图用空 alt。",
		Basis:      "通用",
	},
	{
		ID: "G-11", Title: "llms.txt 存在且不超预算", Dimension: DimMachine, Weight: 5, Veto: true,
		Suggestion: "生成 llms.txt，体积不超过 10KB，条目链接可访问；超限时按分类裁剪并指向 llms-full.txt。",
		Basis:      "标准（否决项，G-11）",
	},
	{
		ID: "G-12", Title: "答案块是结论性的", Dimension: DimSemantic, Weight: 4, Manual: true,
		Suggestion: "每篇核心内容在开头给出一段可独立成立的结论（2-4 句），先回答问题再展开论证。",
		Basis:      "标准（需人工判读）",
	},
	{
		ID: "G-13", Title: "问句标题占比", Dimension: DimSemantic, Weight: 2,
		Suggestion: "把用户真实提问写成 H2/H3（如「XX 怎么选」），占比不低于 20%，比纯名词标题更易被引用。",
		Basis:      "标准",
	},
	{
		ID: "G-14", Title: "段落可提取性", Dimension: DimSemantic, Weight: 2,
		Suggestion: "单段控制在 3-5 句，要点用列表；避免整页一大段连续文本。",
		Basis:      "通用",
	},
	{
		ID: "G-15", Title: "术语与定义可抽取", Dimension: DimSemantic, Weight: 2,
		Suggestion: "对行业术语给出定义句或 dl/dt/dd 结构，便于模型直接引用。",
		Basis:      "通用",
	},
	{
		ID: "G-16", Title: "事实密度（数字/单位/时间）", Dimension: DimSemantic, Weight: 3,
		Suggestion: "补充可核验的数字、单位、时间、规格；空泛形容词不构成事实。",
		Basis:      "通用",
	},
	{
		ID: "G-17", Title: "时效性可见", Dimension: DimTrust, Weight: 3,
		Suggestion: "页面展示发布时间与更新时间，并在 JSON-LD 输出 datePublished/dateModified。",
		Basis:      "标准",
	},
	{
		ID: "G-18", Title: "作者与责任主体可识别", Dimension: DimTrust, Weight: 4,
		Suggestion: "文章署名到人并给作者主页/职务/简介；站点给企业全称。匿名内容在 E-E-A-T 上吃亏。",
		Basis:      "标准（G-18）",
	},
	{
		ID: "G-19", Title: "引用来源是原始发布方", Dimension: DimTrust, Weight: 4, Manual: true,
		Suggestion: "引用标准、法规、论文时指向原始发布方，不要引用二次转载；给出可点击的权威链接。",
		Basis:      "标准（需人工判读，G-19）",
	},
	{
		ID: "G-20", Title: "站内相关链接", Dimension: DimSemantic, Weight: 2,
		Suggestion: "正文内链到相关文章/产品，文末给相关阅读；孤岛页面不利于抓取与权重传递。",
		Basis:      "标准（G-20）",
	},
	{
		ID: "G-21", Title: "面包屑与导航可达", Dimension: DimSemantic, Weight: 2,
		Suggestion: "输出可视面包屑并配 BreadcrumbList 结构化数据，层级与 URL 一致。",
		Basis:      "通用",
	},
	{
		ID: "G-22", Title: "具名引述真实可核", Dimension: DimTrust, Weight: 3, Manual: true,
		Suggestion: "引用专家原话须具名、可回溯到公开发布处；不要编造头衔与语录。",
		Basis:      "标准（需人工判读，G-22）",
	},
	{
		ID: "G-23", Title: "联系方式可验证", Dimension: DimTrust, Weight: 3,
		Suggestion: "联系页给出电话、邮箱、地址（与工商登记一致），并输出 ContactPoint。",
		Basis:      "通用",
	},
	{
		ID: "G-24", Title: "五处载体表述一致", Dimension: DimConsistency, Weight: 5, Manual: true,
		Suggestion: "让 JSON-LD、页脚、联系页、llms.txt、关于页的企业名称/地址/电话/邮箱完全一致，统一读 GEO 实体配置。",
		Basis:      "标准（需人工判读，G-24）",
	},
	{
		ID: "G-25", Title: "实体唯一（工商全称/信用代码/资质）", Dimension: DimConsistency, Weight: 5,
		Suggestion: "配置工商全称、统一社会信用代码、资质与带类型的 sameAs（百科/地图/工商/公众号/GitHub），并在 JSON-LD 输出 legalName/taxID/hasCredential。",
		Basis:      "标准（G-25）",
	},
	{
		ID: "G-26", Title: "Organization 结构化数据完整", Dimension: DimMachine, Weight: 3,
		Suggestion: "Organization 至少包含 name、url、logo、sameAs、address、contactPoint；有实体配置时用 legalName/taxID 强化。",
		Basis:      "标准",
	},
	{
		ID: "G-27", Title: "FAQ/HowTo 结构化数据", Dimension: DimMachine, Weight: 2,
		Suggestion: "有问答/步骤内容时输出 FAQPage/HowTo，问题与答案必须与页面可见文本一致。",
		Basis:      "通用",
	},
	{
		ID: "G-28", Title: "多语言标注", Dimension: DimMachine, Weight: 2,
		Suggestion: "多语言站点输出 hreflang 与对应语言版本链接；单语站点本项不适用。",
		Basis:      "通用（单语记 unknown）",
	},
	{
		ID: "G-29", Title: "响应时间可接受", Dimension: DimPerf, Weight: 2,
		Suggestion: "核心页 TTFB 控制在 800ms 内；启用页面缓存，避免模板层重复查询。",
		Basis:      "通用",
	},
	{
		ID: "G-30", Title: "全站 HTTPS 无混合内容", Dimension: DimPerf, Weight: 2,
		Suggestion: "全站 https，页面内资源不得混用 http，否则部分抓取器会降级处理。",
		Basis:      "通用",
	},
}

// defByID 供实现层按 ID 取定义，避免在 30 个函数里各写一遍权重。
var defByID = func() map[string]CheckDef {
	m := make(map[string]CheckDef, len(CheckDefs))
	for _, d := range CheckDefs {
		m[d.ID] = d
	}
	return m
}()

// Def 返回检查定义；ID 不存在时返回零值（实现层应先由目录保证存在）。
func Def(id string) CheckDef { return defByID[id] }
