package config

type MenuGroup struct {
	Key   string  `json:"key"`
	Name  string  `json:"name"`
	Menus []*Menu `json:"menus"`
}

type Menu struct {
	GroupKey string `json:"group_key"`
	Name     string `json:"name"`
	Path     string `json:"path"` // 前端路由，同时是管理员分组权限 KEY
	Backend  string `json:"-"`    // 后端路由
	// SubBackends 是归属于同一菜单/权限项、但不单独暴露为权限项的后端接口前缀。
	// 典型场景：同一个前端页面里的 tab 各自有后端接口（如财务页里的提现、佣金），
	// 菜单只有一个页面权限 KEY，这些接口的 URI 也必须映射到该 KEY，否则非超管
	// 勾了页面权限也调不通 tab 接口。AdminMenuPathForURI 会依次按 Backend、
	// SubBackends 做前缀匹配。
	SubBackends []string `json:"-"`
}

var DefaultMenuGroups = []*MenuGroup{
	{
		Key:  "setting",
		Name: "后台设置",
		Menus: []*Menu{
			{
				Path:     "/setting/system",
				GroupKey: "setting",
				Name:     "全局设置",
				Backend:  "/setting/system",
				SubBackends: []string{
					// 网站图标上传/删除在全局设置页内。
					"/setting/favicon",
					// 币种设置页（/setting/currency）是商城专属页面，尚未在菜单清单里
					// 单独建权限项；先归口全局设置权限，步骤 3 补齐页面权限项后再迁出。
					"/setting/currency",
				},
			},
			{
				Path:     "/setting/content",
				GroupKey: "setting",
				Name:     "内容设置",
				Backend:  "/setting/content",
				SubBackends: []string{
					// 内容设置页的缩略图重建与 WebP 转换按钮。
					"/setting/thumb/rebuild",
					"/setting/convert/webp",
				},
			},
			{
				Path:     "/setting/safe",
				GroupKey: "setting",
				Name:     "内容安全设置",
				Backend:  "/setting/safe",
			},
			{
				Path:     "/setting/sensitive",
				GroupKey: "setting",
				Name:     "敏感词设置",
				Backend:  "/setting/sensitive",
			},
			{
				Path:     "/setting/contact",
				GroupKey: "setting",
				Name:     "联系方式设置",
				Backend:  "/setting/contact",
			},
			{
				Path:     "/setting/tdk",
				GroupKey: "setting",
				Name:     "首页TDK设置",
				Backend:  "/setting/index",
			},
			{
				Path:     "/setting/banner",
				GroupKey: "setting",
				Name:     "首页幻灯片",
				Backend:  "/setting/banner",
			},
			{
				Path:     "/setting/nav",
				GroupKey: "setting",
				Name:     "导航设置",
				Backend:  "/setting/nav",
			},
			{
				Path:     "/setting/ai",
				GroupKey: "setting",
				Name:     "AI统一配置",
				Backend:  "/setting/ai",
			},
			{
				// 统计设置归口到「后台设置」分组；设置页只保留清空事件与 CDN
				// 日志导入，访客导出/删除已归口到「隐私请求」页（P3 自助请求权），
				// 避免两个菜单抢同一批 SubBackend。
				Path:     "/setting/statistic",
				GroupKey: "setting",
				Name:     "统计设置",
				Backend:  "/statistic/setting",
				SubBackends: []string{
					"/statistic/events/clear",
					"/statistic/cdn/import",
				},
			},
		},
	},
	{
		Key:  "archive",
		Name: "内容管理",
		Menus: []*Menu{
			{
				Path:     "/archive/list",
				GroupKey: "archive",
				Name:     "文档列表",
				Backend:  "/archive/list",
				SubBackends: []string{
					// 文档列表页的批量操作与导入接口（删除/恢复/发布/推荐/状态/
					// 时间/排序/父级/发布计划/改分类/导入/改标签/补图片alt）。
					"/archive/delete",
					"/archive/recover",
					"/archive/release",
					"/archive/recommend",
					"/archive/status",
					"/archive/time",
					"/archive/sort",
					"/archive/parent",
					"/archive/plan",
					"/archive/category",
					"/archive/import",
					"/archive/tags",
					"/archive/fill-img-alt",
				},
			},
			{
				Path:     "/archive/recycle",
				GroupKey: "archive",
				Name:     "文档回收站",
				Backend:  "/archive/list",
			},
			{
				Path:     "/archive/detail",
				GroupKey: "archive",
				Name:     "文档编辑",
				Backend:  "/archive/detail",
			},
			{
				Path:     "/archive/category",
				GroupKey: "archive",
				Name:     "文档分类",
				Backend:  "/category/list",
				SubBackends: []string{
					// 分类删除与文档数统计刷新。
					"/category/delete",
					"/category/count",
				},
			},
			{
				Path:     "/archive/category/detail",
				GroupKey: "archive",
				Name:     "文档分类详情",
				Backend:  "/category/detail",
			},
			{
				Path:     "/archive/tag",
				GroupKey: "archive",
				Name:     "文档标签",
				Backend:  "/plugin/tag",
			},
			{
				Path:     "/archive/page",
				GroupKey: "archive",
				Name:     "单页面管理",
				Backend:  "/category/list",
			},
			{
				Path:     "/archive/page/detail",
				GroupKey: "archive",
				Name:     "单页面详情",
				Backend:  "/category/detail",
			},
			{
				Path:     "/archive/module",
				GroupKey: "archive",
				Name:     "内容模型",
				Backend:  "/module/detail",
				SubBackends: []string{
					"/module/list",
					"/module/delete",
					"/module/field/delete",
					"/module/geo-fields/ensure",
				},
			},
			{
				Path:     "/archive/attachment",
				GroupKey: "archive",
				Name:     "图片资源管理",
				Backend:  "/attachment",
			},
			// 分站站群子页面：Path 同时是管理员分组权限 KEY。
			// Backend 必须比通用 /plugin/place 更具体且排在它前面，
			// 否则 AdminMenuPathForURI 按前缀先命中 /archive/place，
			// 新页面就永远拿不到独立的权限项（既有分组的 /archive/place
			// 权限仍按前缀覆盖这些子路径）。
			{
				Path:     "/archive/place/region",
				GroupKey: "archive",
				Name:     "区域库管理",
				Backend:  "/plugin/place/region",
			},
			{
				Path:     "/archive/place/business",
				GroupKey: "archive",
				Name:     "业务线管理",
				Backend:  "/plugin/place/business",
			},
			{
				Path:     "/archive/place/batch",
				GroupKey: "archive",
				Name:     "批量建站",
				Backend:  "/plugin/place/batch",
			},
			{
				Path:     "/archive/place/publish",
				GroupKey: "archive",
				Name:     "定量发布",
				Backend:  "/plugin/place/publish-task",
			},
			{
				Path:     "/archive/place",
				GroupKey: "archive",
				Name:     "城市分站管理",
				Backend:  "/plugin/place",
			},
		},
	},
	{
		Key:  "plugin",
		Name: "功能资源",
		Menus: []*Menu{
			// 回收站页面单独作为权限 KEY：放在通用订单/用户菜单之前，
			// 否则 AdminMenuPathForURI 会被 "/plugin/order" 前缀先匹配走。
			{
				Path:     "/plugin/commerce/order/aftersales",
				GroupKey: "plugin",
				Name:     "退换货审核",
				Backend:  "/plugin/order/aftersales",
			},
			{
				Path:     "/plugin/commerce/order/recycle",
				GroupKey: "plugin",
				Name:     "订单回收站",
				Backend:  "/plugin/order/recycle",
			},
			{
				Path:     "/plugin/commerce/user/recycle",
				GroupKey: "plugin",
				Name:     "客户回收站",
				Backend:  "/plugin/user/recycle",
			},
			// 积分记录页（前端 /plugin/commerce/user/integral）同时是管理员分组权限 KEY。
			// 必须排在通用 /plugin/user（用户管理）之前，否则 AdminMenuPathForURI
			// 会按前缀先命中 /plugin/commerce/user，新权限项永远勾不上。
			{
				Path:     "/plugin/commerce/user/integral",
				GroupKey: "plugin",
				Name:     "积分记录",
				Backend:  "/plugin/user/integral",
			},
			{
				Path:     "/plugin/index",
				GroupKey: "plugin",
				Name:     "功能列表",
				Backend:  "/plugin/index",
			},
			{
				Path:     "/plugin/seo/rewrite",
				GroupKey: "plugin",
				Name:     "伪静态规则管理",
				Backend:  "/plugin/rewrite",
			},
			{
				Path:     "/plugin/seo/push",
				GroupKey: "plugin",
				Name:     "链接推送管理",
				Backend:  "/plugin/push",
			},
			{
				Path:     "/plugin/seo/sitemap",
				GroupKey: "plugin",
				Name:     "Sitemap管理",
				Backend:  "/plugin/sitemap",
			},
			{
				Path:        "/plugin/seo/robots",
				GroupKey:    "plugin",
				Name:        "Robots管理",
				Backend:     "/plugin/robots",
				SubBackends: []string{"/setting/robots-preset"},
			},
			{
				Path:     "/plugin/system/friendlink",
				GroupKey: "plugin",
				Name:     "友情链接管理",
				Backend:  "/plugin/link",
			},
			{
				Path:     "/plugin/interaction/comment",
				GroupKey: "plugin",
				Name:     "内容评论管理",
				Backend:  "/plugin/comment",
			},
			{
				Path:     "/plugin/contentops/anchor",
				GroupKey: "plugin",
				Name:     "锚文本管理",
				Backend:  "/plugin/anchor",
			},
			{
				Path:     "/plugin/interaction/guestbook",
				GroupKey: "plugin",
				Name:     "网站留言管理",
				Backend:  "/plugin/guestbook",
			},
			{
				Path:     "/plugin/contentops/keyword",
				GroupKey: "plugin",
				Name:     "关键词库管理",
				Backend:  "/plugin/keyword",
			},
			{
				Path:     "/plugin/contentops/material",
				GroupKey: "plugin",
				Name:     "内容素材管理",
				Backend:  "/plugin/material",
			},
			{
				Path:     "/plugin/system/fileupload",
				GroupKey: "plugin",
				Name:     "验证文件上传",
				Backend:  "/plugin/fileupload",
			},
			{
				Path:     "/plugin/channel/sendmail",
				GroupKey: "plugin",
				Name:     "邮件提醒",
				Backend:  "/plugin/sendmail",
			},
			{
				Path:     "/plugin/channel/sms",
				GroupKey: "plugin",
				Name:     "短信服务",
				Backend:  "/plugin/sms",
			},
			{
				// 订阅页前端路由是 /plugin/channel/subscription，后台接口前缀是
				// /plugin/subscriber（不是公开 API 的 /subscription）。
				Path:     "/plugin/channel/subscription",
				GroupKey: "plugin",
				Name:     "邮件订阅",
				Backend:  "/plugin/subscriber",
			},
			{
				// 企业 IM 渠道（飞书长连接 / 钉钉 Stream）的连接配置与策略。
				// Backend 指向 /channels：middleware.AdminPermissionRequired 用它做
				// 「URI → 菜单权限」映射，未映射一律拒绝（渠道端点不沿用后台的默认放行）。
				Path:     "/plugin/channel/channels",
				GroupKey: "plugin",
				Name:     "消息渠道",
				Backend:  "/channels",
			},
			{
				Path:     "/plugin/contentops/collector",
				GroupKey: "plugin",
				Name:     "内容采集管理",
				Backend:  "/collector",
			},
			{
				Path:     "/plugin/contentops/importapi",
				GroupKey: "plugin",
				Name:     "内容导入接口",
				Backend:  "/plugin/import",
			},
			{
				Path:     "/plugin/system/redirect",
				GroupKey: "plugin",
				Name:     "301跳转管理",
				Backend:  "/plugin/redirect",
			},
			{
				Path:     "/plugin/contentops/transfer",
				GroupKey: "plugin",
				Name:     "网站内容迁移",
				Backend:  "/plugin/transfer",
			},
			{
				Path:     "/plugin/system/storage",
				GroupKey: "plugin",
				Name:     "资源存储配置",
				Backend:  "/plugin/storage",
			},
			{
				// 必须排在通用 /plugin/user 之前：AdminMenuPathForURI 按前缀
				// 顺序匹配，否则 /plugin/user/group/* 会永远落到「用户管理」。
				Path:     "/plugin/commerce/group",
				GroupKey: "plugin",
				Name:     "用户组VIP",
				Backend:  "/plugin/user/group",
			},
			{
				Path:     "/plugin/commerce/user",
				GroupKey: "plugin",
				Name:     "用户管理",
				Backend:  "/plugin/user",
				SubBackends: []string{
					// 客户收藏夹查看页同属客户数据，归口用户管理权限。
					"/plugin/wishlist",
				},
			},
			{
				Path:     "/plugin/channel/wechat",
				GroupKey: "plugin",
				Name:     "微信公众号",
				Backend:  "/plugin/wechat",
			},
			{
				Path:     "/plugin/channel/weapp",
				GroupKey: "plugin",
				Name:     "小程序配置",
				Backend:  "/plugin/weapp",
			},
			{
				Path:     "/plugin/commerce/order",
				GroupKey: "plugin",
				Name:     "订单管理",
				Backend:  "/plugin/order",
				SubBackends: []string{
					// 订单沟通、运费设置、优惠券与活动管理暂未在前端菜单清单中单独建
					// 权限项，先归口到订单管理权限，避免零权限管理员仍可调用。
					"/plugin/communication",
					"/plugin/shipping",
					"/plugin/coupon",
					"/plugin/activity",
				},
			},
			{
				Path:     "/plugin/commerce/pay",
				GroupKey: "plugin",
				Name:     "支付配置",
				Backend:  "/plugin/pay",
			},
			{
				// 提现管理、佣金管理已并入财务页 tab，不再有独立前端路由。
				// 两个 tab 的后端接口归口到财务管理权限。
				Path:        "/plugin/commerce/finance",
				GroupKey:    "plugin",
				Name:        "财务管理",
				Backend:     "/plugin/finance",
				SubBackends: []string{"/plugin/withdraw", "/plugin/commission"},
			},
			{
				Path:     "/plugin/commerce/retailer",
				GroupKey: "plugin",
				Name:     "分销管理",
				Backend:  "/plugin/retailer",
			},
			{
				Path:     "/plugin/system/fulltext",
				GroupKey: "plugin",
				Name:     "全文搜索",
				Backend:  "/plugin/fulltext",
			},
			{
				Path:     "/plugin/system/backup",
				GroupKey: "plugin",
				Name:     "备份与恢复",
				Backend:  "/plugin/backup",
			},
			{
				Path:     "/plugin/system/replace",
				GroupKey: "plugin",
				Name:     "全站替换",
				Backend:  "/plugin/replace",
			},
			{
				Path:     "/plugin/contentops/titleimage",
				GroupKey: "plugin",
				Name:     "标题自动配图",
				Backend:  "/plugin/titleimage",
			},
			{
				Path:     "/plugin/system/htmlcache",
				GroupKey: "plugin",
				Name:     "静态页面缓存",
				Backend:  "/plugin/htmlcache",
			},
			{
				Path:        "/plugin/contentops/aigenerate",
				GroupKey:    "plugin",
				Name:        "AI自动写作",
				Backend:     "/plugin/aigenerate",
				SubBackends: []string{"/aigenerate"},
			},
			{
				Path:     "/plugin/contentops/timefactor",
				GroupKey: "plugin",
				Name:     "时间因子-定时发布",
				Backend:  "/plugin/timefactor",
			},
			{
				Path:     "/plugin/system/interference",
				GroupKey: "plugin",
				Name:     "防采集干扰码",
				Backend:  "/plugin/interference",
			},
			{
				Path:     "/plugin/system/watermark",
				GroupKey: "plugin",
				Name:     "水印管理",
				Backend:  "/plugin/watermark",
			},
			{
				Path:     "/plugin/system/limiter",
				GroupKey: "plugin",
				Name:     "限流器",
				Backend:  "/plugin/limiter",
			},
			{
				Path:     "/plugin/system/translate",
				GroupKey: "plugin",
				Name:     "翻译功能",
				Backend:  "/plugin/translate",
			},
			{
				Path:     "/plugin/seo/jsonld",
				GroupKey: "plugin",
				Name:     "结构化数据标记",
				Backend:  "/plugin/jsonld",
			},
			{
				Path:     "/plugin/channel/akismet",
				GroupKey: "plugin",
				Name:     "Akismet/reCAPTCHA",
				Backend:  "/plugin/akismet",
			},
			{
				Path:     "/plugin/channel/google",
				GroupKey: "plugin",
				Name:     "谷歌授权",
				Backend:  "/plugin/google",
			},
			{
				Path:     "/plugin/seo/llms",
				GroupKey: "plugin",
				Name:     "LLMs 配置",
				Backend:  "/plugin/llms",
			},
			{
				Path:     "/plugin/seo/geo",
				GroupKey: "plugin",
				Name:     "GEO 就绪度",
				Backend:  "/plugin/geo",
			},
		},
	},
	{
		Key:  "design",
		Name: "模板设计",
		Menus: []*Menu{
			{
				Path:        "/design/index",
				GroupKey:    "design",
				Name:        "我的模板",
				Backend:     "/design/list",
				SubBackends: []string{"/design/upload", "/design/use", "/design/delete", "/design/data/restore"},
			},
			{
				Path:        "/design/editor",
				GroupKey:    "design",
				Name:        "修改代码",
				Backend:     "/design/file",
				SubBackends: []string{"/design/helpers"},
			},
			{
				Path:        "/design/detail",
				GroupKey:    "design",
				Name:        "模板管理",
				Backend:     "/design/info",
				SubBackends: []string{"/design/save", "/design/download", "/design/data/backup"},
			},
			{
				Path:     "/design/doc",
				GroupKey: "design",
				Name:     "开发文档",
				Backend:  "/design/docs",
			},
			{
				Path:     "/design/market",
				GroupKey: "design",
				Name:     "设计市场",
				Backend:  "/design/market",
			},
			{
				// 「自定义字段」页面实际挂在模板设计组（/design/diyfield），
				// 接口仍是 /setting/diyfield；权限 KEY 必须跟前端路由一致。
				Path:     "/design/diyfield",
				GroupKey: "design",
				Name:     "自定义字段",
				Backend:  "/setting/diyfield",
			},
		},
	},
	{
		Key:  "statistic",
		Name: "数据统计",
		Menus: []*Menu{
			{
				Path:     "/statistic/archive",
				GroupKey: "statistic",
				Name:     "数据统计",
				Backend:  "/statistic/archive",
				SubBackends: []string{
					// 旧版商城统计页（实时/转化/优惠券/客户/商品/搜索/订单）在前端
					// 菜单清单里没有独立权限项，先归口到「数据统计」权限。
					"/statistic/live",
					"/statistic/conversion",
					"/statistic/coupon",
					"/statistic/customer",
					"/statistic/product",
					"/statistic/search",
					"/statistic/order",
				},
			},
			{
				Path:     "/statistic/spider",
				GroupKey: "statistic",
				Name:     "蜘蛛统计",
				Backend:  "/statistic/spider",
			},
			{
				Path:     "/statistic/traffic",
				GroupKey: "statistic",
				Name:     "流量统计",
				Backend:  "/statistic/traffic",
			},
			{
				Path:     "/statistic/detail",
				GroupKey: "statistic",
				Name:     "访问详细记录",
				Backend:  "/statistic/detail",
				SubBackends: []string{
					// 访问详细记录页的日期范围选项。
					"/statistic/dates",
				},
			},
			{
				Path:     "/statistic/includes",
				GroupKey: "statistic",
				Name:     "收录统计",
				Backend:  "/statistic/include",
			},
			{
				Path:     "/statistic/include/detail",
				GroupKey: "statistic",
				Name:     "收录详细记录",
			},
			// 运行时事件统计页面。旧统计接口已在上方登记 Backend/SubBackends；
			// 新页面显式登记 Backend，让非超管必须勾选对应页面权限才能访问
			// /system/api/statistic/{overview,realtime,page,source,campaign,setting}。
			// Backend 相对 /system/api（与 /setting/system 等既有样例一致）。
			{
				Path:     "/statistic/overview",
				GroupKey: "statistic",
				Name:     "运行概览",
				Backend:  "/statistic/overview",
			},
			{
				Path:     "/statistic/pages",
				GroupKey: "statistic",
				Name:     "页面分析",
				Backend:  "/statistic/page",
			},
			{
				Path:        "/statistic/sources",
				GroupKey:    "statistic",
				Name:        "来源与活动",
				Backend:     "/statistic/source",
				SubBackends: []string{"/statistic/campaign"},
			},
			{
				Path:        "/statistic/audience",
				GroupKey:    "statistic",
				Name:        "设备与地域",
				Backend:     "/statistic/device",
				SubBackends: []string{"/statistic/geo"},
			},
			{
				Path:     "/statistic/events",
				GroupKey: "statistic",
				Name:     "事件与目标",
				Backend:  "/statistic/event",
				SubBackends: []string{
					"/statistic/goal",
					"/statistic/goal/save",
					"/statistic/goal/delete",
					"/statistic/goal/report",
				},
			},
			{
				Path:     "/statistic/realtime",
				GroupKey: "statistic",
				Name:     "实时日志",
				Backend:  "/statistic/realtime",
			},
			{
				Path:        "/statistic/content",
				GroupKey:    "statistic",
				Name:        "内容表现",
				Backend:     "/statistic/content",
				SubBackends: []string{"/statistic/export"},
			},
			{
				Path:        "/statistic/attribution",
				GroupKey:    "statistic",
				Name:        "转化归因",
				Backend:     "/conversion/setting",
				SubBackends: []string{"/conversion/summary", "/conversion/attribution", "/conversion/postback", "/conversion/lead/mark", "/conversion/consent"},
			},
			// P3：预设细分、固定模板漏斗、跨站汇总、自助请求权页面。
			{
				Path:        "/statistic/segments",
				GroupKey:    "statistic",
				Name:        "细分分析",
				Backend:     "/statistic/segment/report",
				SubBackends: []string{"/statistic/segment/options", "/statistic/segment/presets"},
			},
			{
				Path:        "/statistic/funnel",
				GroupKey:    "statistic",
				Name:        "漏斗分析",
				Backend:     "/statistic/funnel",
				SubBackends: []string{"/statistic/funnel/templates"},
			},
			{
				Path:     "/statistic/sites",
				GroupKey: "statistic",
				Name:     "跨站汇总",
				Backend:  "/statistic/sites",
			},
			{
				Path:        "/statistic/privacy",
				GroupKey:    "statistic",
				Name:        "隐私请求",
				Backend:     "/statistic/visitor/preview",
				SubBackends: []string{"/statistic/visitor/export", "/statistic/visitor/delete"},
			},
		},
	},
	{
		Key:  "account",
		Name: "管理员",
		Menus: []*Menu{
			{
				Path:     "/account/list",
				GroupKey: "account",
				Name:     "管理员列表",
				Backend:  "/admin/list",
				// 删除账号与列表同属管理员管理权限（详情另见 AdminDetailForm 的本人分流：
				// 普通管理员仍可读取/更新自己的资料，但不能越权创建或修改其它账号）。
				SubBackends: []string{"/admin/delete"},
			},
			{
				// 分组详情/保存/删除都在分组列表页的弹窗里完成，没有独立路由，
				// 其接口统一归口到分组列表权限。
				Path:        "/account/group/list",
				GroupKey:    "account",
				Name:        "管理员分组列表",
				Backend:     "/admin/group/list",
				SubBackends: []string{"/admin/group/detail", "/admin/group/delete"},
			},
			{
				Path:     "/account/logs/login",
				GroupKey: "account",
				Name:     "登录记录",
				Backend:  "/admin/logs/login",
			},
			{
				Path:     "/account/logs/action",
				GroupKey: "account",
				Name:     "操作记录",
				Backend:  "/admin/logs/action",
			},
		},
	},
	{
		Key:  "website",
		Name: "多站点",
		Menus: []*Menu{
			{
				Path:     "/website/list",
				GroupKey: "tool",
				Name:     "多站点管理",
				Backend:  "/website/list",
			},
			{
				Path:     "/website/multilang",
				GroupKey: "tool",
				Name:     "多语言站点",
				Backend:  "/plugin/multilang",
			},
		},
	},
	{
		Key:  "tool",
		Name: "系统功能",
		Menus: []*Menu{
			{
				Path:     "/tool/upgrade",
				GroupKey: "tool",
				Name:     "系统升级",
				Backend:  "/version/upgrade",
			},
			{
				Path:        "/tool/cache",
				GroupKey:    "tool",
				Name:        "更新缓存",
				Backend:     "/setting/cache",
				SubBackends: []string{"/setting/migratedb"},
			},
		},
	},
}

// legacyMenuPathAliases 记录历史上写错/已合并的权限 KEY 到现行菜单 Path 的映射。
//
// 管理员分组的权限以 Path 字符串存库；修正菜单 Path 后，存量分组里仍是旧值。
// 读取分组时统一归一化，避免升级后老的非超管账号突然丢菜单/接口权限。
var legacyMenuPathAliases = map[string]string{
	"/setting/diyfield":     "/design/diyfield",
	"/plugin/withdraw":      "/plugin/commerce/finance",
	"/plugin/佣金管理":          "/plugin/commerce/finance",
	"/plugin/subscriber":    "/plugin/channel/subscription",
	"/plugin/subscription":  "/plugin/channel/subscription",
	"/account/group/detail": "/account/group/list",
}

// NormalizeMenuPermissions 把权限列表中的历史 KEY 归一到当前菜单 Path，并去重。
// 没有变化时返回原切片，保留 nil/空语义。
func NormalizeMenuPermissions(perms []string) []string {
	if len(perms) == 0 {
		return perms
	}
	changed := false
	out := make([]string, 0, len(perms))
	seen := make(map[string]struct{}, len(perms))
	for _, p := range perms {
		np := p
		if v, ok := legacyMenuPathAliases[p]; ok {
			np = v
			changed = true
		}
		if _, ok := seen[np]; ok {
			changed = true
			continue
		}
		seen[np] = struct{}{}
		out = append(out, np)
	}
	if !changed {
		return perms
	}
	return out
}

// MenuGroups 返回当前品牌下后台可见的菜单分组。
//
// 设计市场（/design/market）是官方模板市场的入口：它的页面用 iframe 嵌入
// https://www.anqicms.com/design，本身带有官方品牌属性。对 OEM 品牌展示它
// 等于把官方市场漏给客户，所以只在官方品牌（IsOfficial）下出现，其余一律
// 从菜单中剔除。前端路由（anqicms-admin/config/routes.ts）用 hideInMenu
// 做同样的构建期判定，这里负责让后端 AdminMenus 接口与权限映射保持一致。
func MenuGroups() []*MenuGroup {
	if IsOfficial() {
		return DefaultMenuGroups
	}
	out := make([]*MenuGroup, 0, len(DefaultMenuGroups))
	for _, g := range DefaultMenuGroups {
		if g.Key != "design" {
			out = append(out, g)
			continue
		}
		menus := make([]*Menu, 0, len(g.Menus))
		for _, m := range g.Menus {
			if m.Path == "/design/market" {
				continue
			}
			menus = append(menus, m)
		}
		ng := *g
		ng.Menus = menus
		out = append(out, &ng)
	}
	return out
}
