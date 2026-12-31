# 更新日志

## v3.9.2 `AnQiCMS` `2026-12-31`

### ⚠️ 升级与使用须知

- **版本号与自动迁移**：版本号由 `3.9.1` 升至 `3.9.2`。本版**没有新增数据表、列或索引**，`AutoMigrateDB` 无需执行 DDL；唯一配置结构变化是 GEO 设置新增 `seed_choices` / `seed_skipped` 两个可选 JSON 字段（记录首次迁移时的逐字段来源，老站点缺省为空，无需迁移）。
- **管理员分组需重新同步菜单权限**：本版把大量原先未映射菜单权限的后台接口归口到既有菜单权限（文档批量操作 / 分类 / 内容模型、采集、AI 自动写作、旧版统计页、订单沟通 / 运费 / 优惠券 / 活动、客户收藏夹、模板设计、全局 / 内容设置等），并新增「登录即可」白名单（`/admin/menus`、`/admin/logout`、`/admin/detail`、`/statistic/onboarding`、`/statistic/dashboard`、`/statistic/summary`）。此前未映射接口对任意已登录管理员放行，现在一律按菜单权限校验；未重新同步的非超管分组访问新归口接口会 403，请到「管理员 → 分组」重新勾选保存一次。
- **草稿预览链接改为签名令牌**：裸 `?preview=true` 链接不再有效（按 404 处理），后台列表 / 详情 / 保存与 MCP 返回的草稿链接已统一携带令牌；外部脚本若自行拼接预览地址需改用接口返回的链接。
- **模板设计包名与权限收紧**：上传模板包时包名（来自文件名或 `template/config.json` 的 `package`）只允许字母、数字、`-`、`_`，且必须是 `template/` 与 `static/` 的直接子目录；`/design/upload`、`/design/use`、`/design/delete`、`/design/data/restore`、`/design/data/backup`、`/design/save`、`/design/download`、`/design/helpers` 均归口到「模板设计」菜单权限（管理员分组需同步）。
- **默认模板子分类链接改为产品模块**：`template/default/index/index.html` 与 `partial/sidebar.html` 的子分类查询由 `moduleId="1"` 改为 `moduleId="2"`，默认及派生模板升级后子分类链接按产品模块生成；自建模板需自行核对。

### 🔒 安全修复

- **草稿预览页 UA 判断写反 + 未发布草稿可被任意读取（CWE-693 / CWE-284）**：`GET <文章地址>?preview=true` 在正式文档不存在时会回退读取 `archive_drafts` 并正常渲染，而 `controller/archive.go` 里 a6f91b1e 加上的「禁止蜘蛛访问」判断写成了 `!strings.Contains(ua, "spider") && !strings.Contains(ua, "bot")` —— 普通浏览器（后台列表点预览链接）一律 403，反而任何带 `spider` / `bot` 的 UA（或任意自定义 UA）都能读到未发布草稿；预览参数本身也完全不校验身份，只要知道按标题生成的草稿地址即可读取。
  修复：① UA 闸门改走 `isPreviewBlockedUserAgent`（`library.GetSpiderKind` 识别爬虫/蜘蛛与 AI 抓取器，空 UA 同样拒绝），方向与注释一致；② 草稿预览改为**签名令牌**：`provider/archivePreview.go` 用站点 `TokenSecret` 对 `archiveId:urlToken` 做 HMAC-SHA256，令牌绑定具体草稿，换草稿/改地址/换站点密钥均失效；前台草稿回退分支校验 `preview_token` 不通过即按不存在处理（404，不区分 403 避免探测草稿）；③ 后台文章列表、详情与保存（含 MCP 返回的草稿 link）统一经 `BuildArchivePreviewLink` 生成带令牌的预览链接，前端列表不再自行裸拼 `?preview=true`；④ 预览请求跳过公开 HTML 缓存读写，并补 `Referrer-Policy: no-referrer` 防止预览令牌经外链 Referer 泄露。
  护栏：`provider/archivePreview_test.go` 覆盖令牌签发/校验（错 id、错 urlToken、错站点密钥、篡改、空令牌一律拒绝）与链接拼接；`controller/archive_preview_test.go` 用 Chrome / Firefox / Safari / Googlebot / bingbot / Spider / GPTBot / Claude-User / 空 UA 用例锁住 UA 闸门方向并做反向对照，另以源码护栏断言草稿赋值前必须完成令牌校验、旧反条件不得残留；`controller/manageController/archive_preview_link_test.go` 锁住列表与详情入口都附加签名令牌。
- **会员投稿按 id 更新他人文章/草稿的越权（CWE-639）**：`POST /api/archive/publish` 接受请求体里的 `id` 更新已有文档，但 `PublishArchiveAsUser` 只按用户组「可投稿栏目」授权，未校验目标文档归属；会员只需知道任意文章 id（公开顺序）即可在同栏目内改写/撤下他人文章或草稿 —— 默认审核模式下已发布文章被撤回为攻击者名下的草稿，开启免审（`Safe.APIPublish=1` 或用户组 `ContentNoVerify`）时直接原地覆盖正文、标题与作者。
  修复：`PublishArchiveAsUser` 在栏目校验与 `SaveArchive` 之前新增归属校验 `checkMemberArchiveOwnership`（同时检查 `archive_drafts` 与 `archives` 两表，任一行归属非调用方、`userId=0`、id 不存在或查询失败一律拒绝，避免 `SaveArchive` 按请求 id 新建/覆盖），控制器将 `PublishArchiveOwnershipError` 映射为 `StatusNoAccess`；会员更新自己的草稿/文章不受影响。
  护栏：`provider/userGroupPublishOwnership_test.go` 覆盖他人草稿 / 管理员已发布文章 / 不存在 id / 非本人双表冲突 / DB 失败（均拒绝且零写操作）与本人草稿放行（反向对照），并在 `TestPublishArchiveAsUserGuardsSecurityInvariants` 钉住归属校验必须先于栏目汇总与 `SaveArchive`。
- **会员正文清洗的 SVG/MathML rawtext 混淆存储型 XSS**：`SanitizeMemberHTML` 用 `golang.org/x/net/html` tokenizer 逐个过滤 token，但 tokenizer 只按标签名把 `<style>` / `<title>` 切入 rawtext，不跟踪树构建状态；浏览器在 `<svg><style>` 中不把 style 当 HTML rawtext 元素（`<svg><title>` 则是 HTML 集成点），`<img src=x onerror=...>` / `<script>` / `<svg onload=...>` 会被当真实元素解析执行，却能原样通过清洗并入库，在公开文章页（`{{articleContent|safe}}`）与后台回收站预览（`dangerouslySetInnerHTML`）触发。修复：`memberDroppedTags` 增加 `svg` / `math` 整段丢弃（自闭合写法只删标签本身）；并在 token 清洗后用完整 HTML5 解析器按 DOM 复核（拒绝非 HTML 命名空间、被禁元素、危险属性与不安全 iframe），出现解析分歧时退回 DOM 清洗重序列化（也顺带拦住 token 删除后拼接出新标签的情况）。护栏：`provider/userContentSanitize_test.go` 覆盖 SVG style/title、MathML、大小写、自闭合 svg 与拼接注入（反向对照：旧实现下均变红）。
- **邮箱验证码空值绕过与验证码缓存语义缺陷（CWE-287）**：`GET /api/verify/email` 把 `CodeCache.Get(email, ...)` 的返回值与请求 `code` 直接比较，而没有缓存记录时 `Get` 返回空串，于是**传空验证码即可通过并签发会员令牌**；缓存键用原始邮箱而用户查询用归一化邮箱（大小写不一致时查不到），且校验失败也会消费掉待验证的验证码。修复：重写 `library.CodeCache.Verify` —— 空 key / 空 code、无缓存记录一律拒绝，改用常量时间比较，仅在 `clear=true` 且校验成功时消费；`ApiVerifyEmail` 与 `ApiResetUserPassword` 统一走 `Verify` 并使用 `provider.NormalizeEmail` 作为键，发送验证码时同样按归一化邮箱生成，自动注册时也归一化邮箱。护栏：`library/verifyCode_test.go` 行为用例 + `controller/email_verify_guard_test.go`、`password_reset_guard_test.go` 源码护栏（含反向对照）。
- **`GET /api/retailer/info` 未登录即可按 id 遍历会员 PII（CWE-639 / CWE-359）**：该路由未挂 `middleware.UserAuth`，且直接把整条 `model.User` 序列化返回，未登录调用者按顺序 id 遍历即可读取全部会员的邮箱、手机号、余额、邀请码、最近登录与自定义字段；handler 也从未校验目标是否为分销商。修复：路由挂 `middleware.UserAuth`，handler 在 `userId=0` 时 fail closed；仅本人 id 返回完整记录（经 `provider.SanitizePublicUser(user, true)`，令牌永不序列化），查询他人必须是在用且未回收的分销商，并走 `SanitizePublicUser(user, false)`，非分销商返回与不存在一致的 `QueryFailed`。护栏：`route/retailer_guard_test.go` 用 AST 断言 `/retailer/*` 路由全部挂 `UserAuth`，`controller/retailer_info_guard_test.go` 覆盖各拒绝路径（含反向对照）；同步更新 api-dev skill 文档。
- **多站点接口越权：任意管理员可换取超管一次性登录票据（CWE-862 / CWE-269）**：`/website` 路由组原先只挂 `ParseAdminToken`，任意管理员调用 `POST /system/api/website/login {site_id:1}` 即可获取默认站点首个管理员（超管）的一次性登录票据并兑换成超管会话。修复：`/website/save`、`/website/delete`、`/website/login` 逐路由挂 `AdminSuperRequired`（写操作限超管；`/website/list` 与 `/website/info` 因后台普通管理员界面也会调用而保持登录可用），`SaveWebsiteInfo` / `DeleteWebsite` 在 handler 内再校验超管；`LoginSubWebsite` 新增 `canIssueSubSiteLogin`：仅超管可签发，且拒绝目标为当前站点。护栏：`middleware/website_permission_test.go` 按路由逐一断言中间件映射（含读路由对普通管理员放行的反向断言），`controller/manageController/website_sso_guard_test.go` 覆盖 handler 级守卫。
- **模板设计包名路径穿越（任意目录写）+ 设计端点权限缺失**：模板包名来自上传文件名与包内 `template/config.json` 的 `package`，直接拼进 `template/`、`static/` 目录；含 `..` 或路径分隔符的包名可写出目标目录之外。碰撞改名循环原本用 `packagePath` 反复覆盖、`packageName` 未同步更新。同时设计相关端点未全部归口到菜单权限。修复：新增 `IsValidDesignPackageName`（仅允许字母、数字、`-`、`_`）与 `resolveDesignPackageDir`（要求解析结果为 `template/` 或 `static/` 的直接子目录），文件名与 config.json 两处包名均校验；修正碰撞改名循环；`/design/upload`、`/design/use`、`/design/delete`、`/design/data/restore|backup`、`/design/save`、`/design/download`、`/design/helpers` 归口到「模板设计」菜单权限。护栏：`provider/design_upload_traversal_test.go` 覆盖各类越界包名与碰撞场景，`middleware/design_permission_test.go` 锁住设计端点权限映射（含反向对照）。
- **后台接口菜单权限补齐 + 「登录即可」白名单**：大量后台管理接口（文档列表批量操作与导入、分类删除 / 计数、内容模型、旧版统计页、采集、AI 自动写作、订单沟通 / 运费 / 优惠券 / 活动、客户收藏夹、模板设计、全局 / 内容设置、缓存工具等）原先未映射到任何菜单权限，导致权限模型存在盲区（零权限管理员仍可调用）。修复：在 `config/menu.go` 为这些接口补充 `Backend` / `SubBackends`，统一复用既有菜单权限路径；在 `middleware/auth.go` 新增最小化的 `adminLoginOnlyBackends` 白名单（后台菜单 / 退出 / 本人资料、首页仪表盘与建站引导），按路径段边界匹配，避免同前缀兄弟路径误放行。护栏：`config/menu_subbackends_test.go` 锁定 URI 到菜单的映射，`middleware/admin_permission_coverage_test.go` 校验全量后台路由均有归口或白名单。

### ✨ 新增功能

- **GEO 首次迁移确认后保留并展示逐字段来源**：`PluginGeoConfig` 新增 `seed_choices`（字段 → `system|contact|json_ld`）与 `seed_skipped`（选了但来源为空、未写入的字段），`ApplyGeoSeed` 写入并排序落库；`GET /plugin/geo/seed` 返回 `choices` 与 `skipped`，GEO 设置页确认后可回看每个字段当初取自哪份旧配置。护栏：`provider/geoSeed_test.go` / `geoSeed_db_test.go` 覆盖记录与回显。
- **用户列表增加邮箱搜索**：`GET /plugin/user` 新增 `email` 模糊搜索参数，`q` 综合搜索同时匹配用户名、真实姓名、手机号与邮箱；同步更新 MCP `user_list` 的 `email` 参数说明与 `provider/api_catalog.json`。护栏：`controller/manageController/plugin_user_list_email_search_test.go`。
- **草稿发布时发布时间默认取当前时间**：编辑页加载草稿（`status===0`）且原时间不晚于当前时间时，发布时间预填为当前时间（未来时间视为定时发布保留原值）；后端 `SaveArchive` 发布草稿且未显式传 `created_time` 时默认取当前时间，显式时间、更新已发布文档、继续存草稿保持原值。护栏：`provider/archive_draft_publish_time_test.go` 与前端 `content/archive/draftPublishTime.test.cjs`（含反向对照）。

### 🐛 问题修复

- **回收站补齐产品模型，草稿 / 待发布删除移入回收站**：回收站列表不再默认排除产品模型，删除的产品可正常查看与恢复；草稿（`status=0`）与待发布（`status=2`）删除改为移入回收站（`status=99`），不再物理删除，回收站内再次删除才彻底清理。新增 `TrashArchiveDraft`（同事务 + 行锁、幂等、并发已发布不误移）。护栏：`controller/manageController/archive_draft_delete_test.go`、`archive_recycle_module_test.go`、`provider/archive_draft_trash_test.go`。
- **分类与导航标签渲染污染共享缓存**：分类 / 导航标签在渲染时直接改写缓存对象上的 `Link` / `ModuleId` / `IsCurrent`，并发请求会互相串改（如 `categoryDetail` 按 `moduleId` 生成链接时改写了共享对象的 `ModuleId`）；改为在对象副本上渲染与计算链接，不写回缓存。护栏：`tags/cache_pollution_shared_test.go`、`tags/category_link_module_test.go`。
- **用户组筛选误绑 `userId`**：`GET /plugin/user?group_id=N` 的 SQL 条件把 `groupId` 误写为 `userId`（实际按 `id` 过滤），导致按用户组筛选结果错误；已修正为 `group_id = groupId`。护栏：`controller/manageController/plugin_user_list_group_filter_test.go`。

## v3.9.1 `AnQiCMS` `2026-12-29`

### ⚠️ 升级与使用须知

- **版本号与自动迁移**：版本号由 `3.9.0` 升至 `3.9.1`（开发过程中曾短暂推到 `3.10.0` / `3.11.0`，正式发布统一回落到 `3.9.1`）。升级站点启动时 `AutoMigrateDB` 按 `last_run_version != 3.9.1` 自动建表补列，无需手工 DDL；本次新增 `stat_event` / `stat_daily` / `stat_page_daily` / `stat_ref_daily` / `stat_campaign_daily` / `stat_device_daily` / `stat_geo_daily` / `stat_event_daily` / `stat_goal` / `stat_goal_daily` / `stat_identity` 与 `conversion_touch` / `conversion_attribution` / `conversion_postback` / `conversion_consent` 共 15 张表，并幂等放宽 `stat_event` / `guestbooks` / `orders` 的 `click_id` 到 `varchar(1024)`、`statistic_logs.spider_count` 到 `varchar(1000)`。已跑过 dev 构建（库内 `last_run_version` 为 `3.10.0` / `3.11.0`）的站点也会因版本不同再跑一次幂等迁移。
- **新增菜单与权限 KEY 需重新同步管理员分组**：自建统计 P1–P3（设备与地域 / 事件目标 / 实时 / 内容表现 / 预设细分 / 漏斗 / 跨站汇总 / 隐私自助）、转化归因、定时备份与私有 OSS 备份等页面挂在新权限路径上；未重新同步的站点只有 `id=1` 超管可见，其他分组会 403。到「管理员 → 分组」重勾保存一次即可。
- **`/statistic/setting` 权限收窄**：SubBackends 收窄为 `/statistic/events/clear` + `/statistic/cdn/import`，访客导出/删除权限移至 `/statistic/privacy` 菜单；依赖旧映射的自定义管理员分组需重新勾选保存。
- **可信代理网段 `trusted_proxies` 迁移**：配置入口从「插件 → 短信」迁至「安全设置 → 内容安全设置」，启动时 `InitSetting` 会把旧 `sms` 配置里的值一次性迁到 `safe` 并删除旧键，存量站点无需手工搬配置；MCP `channel_sms.setting_save` 不再接受该字段，请改用 `system_config` 的 `setting_safe_form`。未填写 `trusted_proxies` 时保持原有行为，沿用 `iris.WithRemoteAddrHeader` 解析出的转发头取真实客户端 IP（与 IP 封禁同口径），并在确实采信转发头时每小时每站点打一条警告日志提示伪造头风险；填写回源网段后改为严格校验，只采信可信对端的转发头。
- **GraphQL 不兼容变更**：`createReview` 的 `order_id` 实参类型由 `Int` 改为 `String`（订单号本就是字符串），并新增 `archive_id` / `archive_sku_id` 两个可选实参；该字段此前是死桩，无在用调用方。另 `POST /api/graphql` 新增 `CheckApiOpen` 闸门，站点关闭「API接口」后 GraphQL 与 REST 口径一致。
- **远端存储凭据改为掩码回显**：`GET /plugin/storage` 与 `/plugin/htmlcache/config` 不再明文下发密钥，保存时识别哨兵 `******` 沿用真值；备份私有桶 `backup_oss` 与公开资源存储共用同一份掩码规则。直接读取明文的自定义脚本需改用后台配置页或 MCP。
- **v3.9.1 尾段新增列需重跑「更新数据库表结构」**：`archives.related_category_id`、`commissions.refunded_amount`、`users.agreed_terms_at` / `agreed_terms_version` 及 `users.email_key` 生成列 + `uk_users_email_key` 唯一索引是在版本号定为 `3.9.1` 之后并入的；`AutoMigrateDB` 仅在 `last_run_version != 3.9.1` 时执行，已跑过 3.9.1 迁移的站点不会自动补这些列。请到「系统功能 → 更新缓存 → 更新数据库表结构」执行一次（存在重复邮箱时需先清理，否则唯一索引会跳过），否则相关分类、佣金按比例回退、注册协议与邮箱唯一性校验会报缺列。新增配置项（注册协议、邮件订阅验证码、可售国家白名单）默认关闭 / 空列表，不影响存量站点。

### 🔒 安全修复

- **会员投稿远程图片下载 SSRF（#95）**：站点开启 `remote_download=1` 后，`POST /api/archive/publish` 提交的 `images` 列表、正文 `<img src>` 与 Markdown 图片会被 `SaveArchive` 交给 `DownloadRemoteImage` 下载。原实现直接 `gorequest.Get(src)`，既不校验协议也不校验目标网段 —— 普通会员（只需所属用户组拥有任一可投稿栏目）即可让服务器向任意内网地址发起 GET，并把内网返回的图片内容经附件回显到 `/uploads/`；该 sink 还被头像、素材、栏目、分站正文导入与后台「下载远程图片」等共 10 处调用方复用。
  修复：新增 `provider/remoteImageGuard.go`，`DownloadRemoteImage` 统一改走 `fetchRemoteImageBytes`：仅允许 `http`/`https` 并拒绝带账号信息的 URL；拦截 RFC1918、回环、链路本地（含 `169.254.169.254` 云元数据）、CGNAT（含 `100.100.100.200`）、保留 / 文档网段以及 IPv6 ULA、NAT64、6to4、Teredo、IPv4-mapped IPv6；DNS 解析、IP 校验与实际拨号在同一 `DialContext` 内完成并直连已校验的 IP（防止 DNS rebinding），任一解析结果落在内网即整批拒绝（不做「挑公网」妥协）；校验通过后遍历全部公网地址逐个尝试，保留旧实现双栈 / 多 A 记录的地址回退能力；每跳重定向重新做 URL 与 IP 校验（最多 2 次重定向）；不走系统代理，限制响应体 10 MiB 与总超时 15s。
  护栏：`provider/remoteImageGuard_test.go` 覆盖内网 / 元数据 / 非 HTTP 协议经 `DownloadRemoteImage` 被拒且本地内网服务零命中、公网地址拨号地址被钉住为已校验 IP、重定向到内网被拒、DNS 混合返回公私网整批拒绝、超大响应体、多地址回退及静态护栏（sink 不得回到裸 `gorequest`），并带反向对照（同一域名解析为私网拒绝 / 解析为公网放行；混入私网地址零次拨号）。
  ⚠️ 兼容性：后台「下载远程图片」直接引用私有地址的自建对象存储会被拒绝；站点自有 `StorageUrl` 前缀在投稿侧原本就在调用前跳过，不受影响。
- **会员投稿越权、后台 iframe 存储型 XSS 与管理员账号接口权限缺失**：① 会员投稿只校验请求显式声明的栏目，`category_ids: []` 时 `SaveArchive` 仍会使用 `category_id`，更新已有文档时还会沿用文档原栏目，未授权用户可借此把内容写进未授权栏目或原栏目；② 会员正文未做服务端清洗就直接入库，而后台编辑器 / 回收站预览会以管理员页面渲染，可借 `javascript:` iframe、`srcdoc`、`on*` 事件属性等执行存储型 XSS；③ `/admin/delete` 未映射到「管理员列表」权限，普通管理员可直接调用删除账号，`AdminDetail` / `AdminDetailForm` 也不校验账号管理权限，自助修改自己资料时可一并提交 `group_id` / `status` 将自己提权。
  修复：① `PublishArchiveAsUser` 汇总 `category_ids`、`category_id` 与已有文档原栏目做授权校验，空目标直接拒绝，并对每个目标栏目逐一鉴权；② 新增 `provider.SanitizeMemberHTML` 在入库前剔除 `script`、危险 `iframe`、事件属性与危险协议属性；③ 后台编辑器 iframe 扩展在 `parseHTML` 与 NodeView 两处校验 `src`，拒绝 `javascript:` / `data:` 与 `srcdoc`；④ `/admin/delete` 纳入 `/admin/list` 权限，`AdminDetail` / `AdminDetailForm` / `AdminDetailDelete` 校验管理员管理权限，普通账号自助更新时强制回写原 `group_id` 与 `status=1`。
  护栏：`provider/userContentSanitize_test.go`、`controller/manageController/admin_permission_test.go`、`middleware/auth_menu_test.go` 及前端 `iframeExtension.test.cjs` 覆盖上述拒绝路径与提权尝试（反向对照：去掉清洗或权限校验即变红）。
- **会员正文清洗的自闭合 rawtext 绕过与 void 元素吞正文**：自闭合 `<script/>` / `<iframe/>` 未像普通开标签一样进入丢弃状态，rawtext 后续内容会漏出；丢弃 `embed` / `meta` / `link` / `base` 等 void 元素时连带吞掉后续正文。修复：自闭合标签与普通开标签统一进入丢弃状态，void 元素只删除标签本身；补充 `provider/userContentSanitize_test.go` 回归用例。
- **会员正文清洗的 SVG/MathML rawtext 混淆存储型 XSS**：`SanitizeMemberHTML` 用 `golang.org/x/net/html` tokenizer 逐个过滤 token，但 tokenizer 只按标签名把 `<style>` / `<title>` 切入 rawtext，不跟踪树构建状态；浏览器在 `<svg><style>` 中不把 style 当 HTML rawtext 元素（`<svg><title>` 则是 HTML 集成点），`<img src=x onerror=...>` / `<script>` / `<svg onload=...>` 会被当真实元素解析执行，却能原样通过清洗并入库，在公开文章页（`{{articleContent|safe}}`）与后台回收站预览（`dangerouslySetInnerHTML`）触发。修复：`memberDroppedTags` 增加 `svg` / `math` 整段丢弃（自闭合写法只删标签本身）；并在 token 清洗后用完整 HTML5 解析器按 DOM 复核（拒绝非 HTML 命名空间、被禁元素、危险属性与不安全 iframe），出现解析分歧时退回 DOM 清洗重序列化（也顺带拦住 token 删除后拼接出新标签的情况）。护栏：`provider/userContentSanitize_test.go` 覆盖 SVG style/title、MathML、大小写、自闭合 svg 与拼接注入（反向对照：旧实现下均变红）。
- **GraphQL `user` 查询的未授权 PII 泄漏**：GraphQL 端点是公开的（`middleware.ParseUserToken` 只解析登录态、不拦截），而 `user(id:N)` 既不校验登录态也不校验归属，直接返回整条 `model.User` —— 邮箱、手机号、余额、积分、邀请码、会员组、到期时间、后台备注级别的 `extra` 自定义字段全部可读。实测在未认证状态下按 id 遍历即可批量读出会员手机号与邀请码；REST 侧的对应接口 `/api/user/detail` 挂 `middleware.UserAuth` 且只返回当前登录用户，两者口径完全不一致。
  修复：新增 `provider.SanitizePublicUser(user, keepPrivate)`（与既有 `SanitizePublicComments` / `SanitizePublicReviews` 同一套就地脱敏约定）：读**自己**保留业务字段但**令牌永不返回**，读**别人**（含未登录读别人）只保留展示类字段（id / 昵称 / 头像 / 简介），其余一律清空；查不到用户时返回 `null` 而不是抛错，避免把「这个 id 存不存在」也泄露出去。
  护栏：`controller/graphql/user_privacy_test.go` 用假库跑真实 GraphQL 链路，断言未登录读别人 / 已登录读别人时手机号、邮箱、余额、邀请码、令牌、`extra` 全为零值，且**整段响应 JSON 里不出现任何真实 PII 值**（反向对照：抽掉脱敏调用即变红，报的是真的 PII 值而不是编译错误）；另有直接锁住脱敏函数的字段级用例。
- **GraphQL 绕过站点「API接口」开关 + `createReview` 谎报成功**：① `POST /api/graphql` 没有挂 `controller.CheckApiOpen`，而站内其它只读公开接口（`/api/archive/list` 等）都挂了 —— 站点管理员在「内容安全设置」里关掉 API 接口后，GraphQL 仍能照常返回全量数据（实测同一时刻 REST 返回「API接口功能未开放」、GraphQL 返回 `code:0` + 完整列表）。② `createReview` 是个 `// todo` 桩，直接 `return nil, nil`，接口回 `{"code":0,"data":{"createReview":null}}` —— **报告成功、实际什么都没写库**，第三方集成会以为评价已发布。
  修复：① 路由改为 `api.Post("/graphql", controller.CheckApiOpen, GraphQLHandler)`，GraphQL 与其它公开接口同一口径；`CheckApiOpen` 同时补上 `Safe == nil` 的空指针保护（半初始化站点按「未开放」处理，fail closed）。② `createReview` 按 REST 的 `POST /api/review/publish` 语义实现：必须登录、必须商城模式、评价人以登录用户为准（忽略客户端传的 `user_name` / `email`）、订单必须属于自己且未评价过、`score` 缺省按 5 分且限 1~5、必须指明 `archive_id` 或 `order_id`（避免写出 `archive_id=0` 的孤儿评价，也避免更新时把原 `archive_id` 覆盖成 0）；回执统一走 `provider.SanitizePublicReview`，不外吐评价人的邮箱与 IP。
  ⚠️ **不兼容变更**：`createReview` 的 `order_id` 实参类型由 `Int` 改为 `String`（订单号形如 `200601021504050001`，本就是字符串，原来的 `Int` 是错的）；并新增 `archive_id` / `archive_sku_id` 两个可选实参。该字段此前是死桩、没有任何客户端能真正使用，因此不存在需要迁移的在用调用方。
  护栏：`controller/graphql/review_mutation_test.go` 覆盖未登录 / 越权订单 / 已评价订单 / 非商城模式 / 分数越界 五种拒绝路径（断言**一条 INSERT 都没有发生**）、正常发布确实写库且返回带 id 的评价、客户端传入的 `user_name` / `email` 没进 SQL；`TestGraphQLEndpointRequiresApiOpen` 走真实路由断言闸门关闭时响应里**一个数据字段都没有**（反向对照：摘掉 `CheckApiOpen` 即变红）。
- **站点迁移静态导入的 Zip Slip（任意文件写）**：站点迁移（`plugin/transfer`）会把「来源站点」返回的 zip 条目直接写到 `PublicPath` 下，而**条目名完全由来源站点控制**（老站点被入侵，或来源地址是 `http` 被中间人篡改），含 `../` 时就写到 `public/` 之外 —— 可覆盖 `config.json`、模板、甚至主程序，构成站点接管乃至代码执行。**同一仓库里当时还有两处同样没校验的解压点**：版本升级（`controller/manageController/common.go` `VersionUpgrade`，升级包来自网络下载，越界条目能覆盖主程序本身）与设计包上传（`provider/design.go` `UploadDesignFile`，只比前缀不加分隔符，挡不住「同前缀的兄弟目录」如 `../pkg-evil/`）。
  修复：新增统一判定 `library.SafeArchivePath(root, rel)`——条目名归一化（`\` → `/`）后拼到根目录，**越界条目一律拒绝并跳过**（不做「纠正改名」，否则调用方会误以为文件已按原名导入）；判定用「根目录 + 路径分隔符」做前缀比较，同前缀的兄弟目录（`../public-evil/`）同样被拒，根目录自身（空条目名 / `.`）也被拒。三处解压点全部改走该判定，设计包上传原本的报错语义保持不变。
  护栏：① 行为级用例 `provider/transfer_zipslip_test.go` 走真实链路（假迁移来源站点 → 下载 → 解压），断言正常条目照常导入、5 种越界条目（`../`、`../../`、`uploads/../../`、`../public-evil/`、反斜杠写法）一个都没落到 `public` 之外（反向对照：抽掉校验即变红，且报的是「真的写出了越界文件」而不是编译错误）；② 仓库级静态护栏 `provider/zip_extraction_guard_test.go` 扫描全仓库的解压循环，「条目名落盘却没有越界校验」即报错，并把已知的 5 个解压点登记为必须扫到（防空转）；③ `library/archive_test.go` 锁死判定语义。
- **GraphQL 公开端点的未授权 DoS（第二形态，「逐层放大」）**：v3.8.6 的守卫挡住了「单个片段里塞几万个同名字段」这一形态，但**三个上限（深度 5 / 根级字段 50 / 单 set 字段 50）都只统计一层**，挡不住「逐层放大」——片段在**每个引用处**各展开一次，规模按层数**乘法**增长；相邻两层只要共用同一个 response name（加个别名即可），`graphql-go` 的 `OverlappingFieldsCanBeMergedRule` 就会在「集合 vs 片段」「片段 vs 片段」之间反复交叉比较，每层把上一层的比较数乘一遍。实测一条 **754 字节**的未认证 `POST /api/graphql` 可占用一个 CPU 核 **18.1 秒**（1,090 字节的一条跑满 10 分钟仍未返回），而旧守卫全部放行；代价在验证期与执行期同时发生（错误响应回来之前 CPU 已经烧掉了）。
  修复：`controller/graphql/query_guard.go` 新增**展开规模闸门** `maxExpandedFields`（1000）——按「片段在每个引用处各展开一次」统计整个文档完全展开后的字段实例数，超限直接拒绝（`Query expands to too many fields`）。没有片段乘法时展开规模等于 AST 字段节点数（本就受 500 上限约束），因此**不会误伤正常查询**。同机前后对照：754 字节的逐层放大查询从 **18.1s** 降到 **0.002s**（直接拒绝）；随机形状搜索（500+ 例、跨类型链）中最贵的放行查询为 **34ms**（此前 63s+）。公开访问的设计不变，只是查询规模被限制。
- **GraphQL 公开端点的未授权 DoS（第三形态，「深层嵌套字面量」）**：上一条修的是「选择集」层面的放大，但守卫的三个上限**只统计选择集，不统计实参里的值** —— 一条 `archives(filter:{a:{a:…}})` 的查询，选择集只有 1 个字段、深度 2，**旧的三层上限全部放行**，却把 `graphql-go` v0.8.1 拖进 O(D²) 的深水区：类型不匹配时 `coerceString` 会用 `fmt.Sprint` 把整棵子树在**每一层**重新打印一遍（打印结果还会被塞进错误消息 → 响应同步放大），类型匹配时 `ValidateDocument` 的 visitor 每层都要 `json.Marshal` + `json.Unmarshal` 一遍。
  实测（修复前，未认证、公开端点）：**4 KB** 的嵌套 1000 层查询占用一个 CPU 核 **87.1 秒**；8 KB / 2000 层 **跑满 180 秒仍未返回**；64 KB（正好是 `maxQueryBytes` 上限）仍要 **30~46 秒** —— 一条几 KB 的请求就能长时间占住一个核，且**完全绕过了只统计选择集的旧上限**。
  修复：`controller/graphql/query_guard.go` 新增**值节点口径**的准入 —— `maxLiteralDepth`（实参值最大嵌套深度 32）与 `maxLiteralNodes`（整个查询的值节点总数上限 5000），与选择集口径**分开统计**（字段 / 内联片段 / 片段定义 / 指令 / 变量默认值里的实参值全部计入）；`controller/graphql/scalar.go` 的 `parseLiteral` 递归加同一条深度闸门（纵深防御，防绕过守卫直接调 `graphql.Do`）；`controller/graphql/graphql.go` 在 `graphql.Do` 之前加变量深度闸门（`maxVariableDepth` 64）。错误提示**不回显用户输入**，避免把整棵子树塞回响应里。
  同机前后对照：同一批请求（深度 100 / 1000 / 4000 / 16000）从 87 秒级降到 **0.4~6.4 毫秒**即被拒（`{"code":-1,"msg":"Query literal nests too deeply"}`）。
  补充封堵两条能绕开「值节点口径」的形态：① **type-system 定义（SDL）**——`graphql-go` 的 `parser.Parse` 接受 `input` / `type` 等定义，它们不是操作/片段，旧守卫不计其中的默认值字面量（实测 `input X { a: String = {a:…} }` 16 KB / 4000 层校验 0.94 秒、64 KB / 16000 层 **18.6 秒**），现在 `analyzeQuery` 遇到任何非操作/片段定义直接拒绝（`Query contains unsupported definition`）；② **变量类型嵌套**——`[[[…Int…]]]` 这类类型包装不是值节点，但 graphql-go 校验它同样是 O(D²)（实测 14 KB / 7000 层 278 毫秒、60 KB / 30000 层 **6.46 秒**），新增 `maxTypeNesting`（32，`Query type nests too deeply`）。两类请求修复后均在**毫秒级**被拒。
  护栏：`controller/graphql/literal_guard_test.go` 覆盖守卫层（深度闸门、节点总数闸门、指令里的实参、类型不匹配路径、SDL 定义拒绝、变量类型嵌套边界不多不少）、`parseLiteral` 深度闸门、变量深度闸门三道，每道都做了**反向对照**：把对应分支改坏后用例立刻变红 —— 守卫层改坏时，端到端用例从毫秒级变成 **518 秒**才返回，且响应里回显了整棵嵌套子树。
  ⚠️ 此前内部评审对 CVE-2026-80051「类型混淆那一半」的结论是「未找到可利用路径」，该结论**有误**：字面量路径是真实可利用的（上表的 87 秒即由此测得），此处予以更正。
- **前端依赖安全告警清零**：两轮整改传递依赖 26 条与剩余 12 条告警，`yarn audit` 归零。通过 `resolutions`（含 3 条作用域写法，避免多版本共存时全局钉错）、`npm:` 别名指向补丁 fork、移除无上游修复的直依赖 `quill` 等方式处理；`yarn.lock` 随主仓版本控制并同步更新。

### ✨ 新增功能

- **自建统计 P1/P2（运行时事件统计与转化归因）**：采集侧改用运行时事件统计替代渲染期 `/api/log` 信标，补同源 `Origin` / `Sec-Fetch-Site` 校验、64KB 读体上限、站点+IP 限速、IP 掩码与站点密钥 HMAC 加盐哈希、无 Cookie 会话窗口与同意门控；P1 补设备 / 浏览器 / OS、GeoIP（ip2region xdb / GeoLite2 CSV）、事件明细、`stat_goal` 目标与达成报表、`stat_identity` 身份关联及按访客导出 / 删除；P2 转化归因覆盖触点捕获、同意账本、留言 / 订单确定性 `event_id` 幂等物化、5 个海外 + 3 个国内平台回传适配器、crond 每 30 秒退避重试与死信脱敏，并新增 8 条 `/system/api/conversion/*` 端点与 `/statistic/attribution` 五 tab 页面。
- **定时备份规则与私有 OSS 备份**：支持按日 / 周 / 月 / Cron 设置执行时刻与自动备份保留策略，执行前预估空间并保留至少 1GB、写盘途中按字节复查；备份状态按站点隔离，自动备份通过 trigger 标识并纳入 `siteops_backup`。新增独立的 `backup_oss` 配置（对齐 9 种后端、`keep_local` 默认保留本地副本），对象 key 按 `<prefix><siteId>/` 隔离、不配置公开访问地址、不生成公开 URL，只经后台鉴权端点访问；支持上传、合并列表、仅远端恢复（按需流式下载）、删除、保留清理与连接测试。
- **sitemap 增量 / 延时 / 定时三条更新路径**：新增 `provider/sitemapScheduler.go`，刚发布的 URL 立刻增量追加，草稿转发布 / 撤回发布 / 改名 / 删文章走默认 60s 的合并延时重建（连续标脏多次只重建一次），另有每小时 `:07` 的定时兜底重建；按站点 id 加锁、受 `AutoBuild` 门控、cron 并发上限 2，环境变量 `ANQI_SITEMAP_REBUILD_DELAY` / `_MIN_INTERVAL` / `ANQI_SITEMAP_MAX_AGE` 可调。顺带修掉增量路径 4 处丢数据问题（换分片 off-by-one、tag 分片用 0 号等）。
- **后台建站引导与全局搜索**：新增内容站建站引导与后台全局搜索能力。
- **ip2region 自动下载并兼容新版 xdb 格式**：GeoIP 库自动下载，兼容新版 xdb 数据格式。
- **自建统计 P3（Matomo 替代）增强**：预设细分（来源/设备/页面组，**不提供任意 Segment SQL 构建器**）、固定模板漏斗（lead/shop）、事件口径定时邮件报表（复用现有报表邮件调度）、CDN 日志导入（缓存命中页 PV 回填，分钟桶幂等）、跨域名 linker + cookie `Domain` 作用域（tracker `?v=4`）、完整同意横幅管理与自助请求权页面（预览/导出/删除）、跨站汇总看板。**⚠️ 权限变更**：`/statistic/setting` 菜单的 SubBackends 收窄为 `/statistic/events/clear` + `/statistic/cdn/import`，访客导出/删除权限移至 `/statistic/privacy` 菜单；依赖旧映射的自定义管理员分组需到「管理员 → 分组」重新勾选保存。边界与细节见 `doc/自建统计替代Matomo方案.md` §10 P3。
- **站点级 GEO 发布检查开关**：内容设置新增站点级 GEO 发布检查开关（默认关闭），开启后在文章 / 产品发布环节按 GEO 就绪度给出检查提示；不改变既有发布流程。
- **电商 3.9.0 后端需求（Gleamcolor 退款 / 售后与商品、用户、邮件）**：
  - 退款 / 售后：按明细作用域退款、每作用域一次成功退款、退款流互斥与撤销（`OrderAftersalesStatusCanceled = -2`）；出金与本地结算解耦（prepare → dispatch → apply → settle），退款单 / `RefundId` 稳定复用；`Done` 状态回写统一带 `status <> Done` 防并发降级；结算事务内推进已寄回退货售后单，历史「退款 Done + 售后单已寄回」可自愈；虎皮椒通知 `Failed` 后重放幂等；佣金按退款比例累计回退（`commissions.refunded_amount`）。
  - 商品与配送：新增关联产品分类 `related_category_id` 字段与校验；新增可售国家 / 地区白名单 `Shipping.SaleCountries`（空列表 = 不限制，非空仅允许列表内国家保存地址与下单，前台国家列表按白名单过滤、后台运费页仍取全量避免自锁）。
  - 用户与邮件：注册协议配置（绑定单页 + 版本号 + 提交时必勾，同意时间与版本落库，默认关闭）；已填邮箱仅支持换绑、不可清空并做唯一性校验（`users.email_key` 生成列兜底）；邮件订阅图形验证码开关（默认关闭，兼容旧主题）；修复邮件死循环与旧默认「购物车召回」模板迁移。
  - 配套管理页、模板、9 语言后端文案与 4 语言前端文案、API 目录及售后 / 退款回归与各模块护栏测试同步更新。

### ⚡ 功能优化

- **可信代理网段（`trusted_proxies`）迁至「内容安全设置」**：原先只在「插件 → 短信」里配置，但访问日志 `/api/log` 的客户端 IP 与短信 IP 限额共用这份网段，未开通短信的 CDN 站点无处配置。现在统一在后台 **「安全设置 → 内容安全设置 → 可信代理网段」**（`POST /system/api/setting/safe` 的 `trusted_proxies`）设置，四语文案与前端校验同步迁移；`/api/log` 的 `LogAccess` 与短信限额均改走 `provider.ClientIP`。**未填写 `trusted_proxies` 时保持原有行为**：沿用 `iris.WithRemoteAddrHeader` 解析出的转发头取真实客户端 IP（与 IP 封禁同口径，避免 CDN 下封禁误伤回源节点），并在确实采信转发头时每小时每站点打一条警告日志提示伪造头风险；填写回源网段后改为严格校验，只采信可信对端的转发头。启动时 `InitSetting` 会把旧 `sms` 配置里的 `trusted_proxies` 一次性迁到 `safe` 并从 `sms` JSON 删除旧键，存量 CDN 站点无需手工搬配置；MCP `channel_sms.setting_save` 不再接受该字段，请改用 `system_config` 的 `setting_safe_form`。
- **三处 OSS 凭据实现收敛**：`config.PluginStorageCredentials` 抽出 33 个厂商凭据字段，由公开资源存储 / 静态缓存 / 备份私有桶匿名嵌入复用并保持 JSON 扁平；`library.MergeJSONPayload` 与 `provider/api_catalog.go` 支持递归展开匿名嵌入结构体；`AssignTo` 值拷贝替代两段 44 行的逐字段赋值白名单。修复静态缓存页保存的存储凭据被静默丢弃（此前 `err=nil`）、`/plugin/htmlcache/config` 参数表缺 33 项凭据的问题；密钥掩码与哨兵回写统一走 `config.StorageSecretJSONNames` / `MaskStorageSecrets` / `ApplyStorageSecretSentinels`，修复备份 OSS 把 `******` 当真密钥落库的缺陷。
- **MCP 意图参数覆盖与按 action 收窄透传**：`content_article` 参数由 19 补到 78，对齐 `archive/list` / `detail` / `status` / `delete` 端点字段；新增 `switchComposeScoped` 按 action 白名单收窄 `content_manage` / `structure` 参数，避免跨动作字段被端点静默丢弃；`publish` 状态仅接受 `ok` / `draft`（含 `1` / `0`），`save` 非空 `status` 直接报错并提示改用 `draft`，不再静默下架。
- **后台统计界面调整**：统计设置移入设置菜单并改用 `/setting/statistic` 路径；实时与明细事件名映射为可读名称；来源分析与设备与地域页导出按钮移至标题栏右侧；统一仪表盘 AI 观测卡与其余三张指标卡的格式；补齐各页 tab 栏与内容的间距。
- **统计设置 / GEO 就绪度 / 转化归因改为整页 VIP 门禁**：三个页面由局部按钮拦截改为整页门禁提示，未开通对应 VIP 权限时整页展示解锁说明，避免进入页面后操作到一半才被拒。
- **功能目录与侧栏不再按站点模式隐藏 `/plugin` 子树**：功能目录（`pages/plugin/directory`）与侧栏 / 顶部导航统一口径，普通内容模式下仍按权限展示「功能」下的用户 / 交易 / 微信等全部卡片，不再因 `shop_mode` 隐藏；侧栏过滤仅对 `/plugin` 整棵子树放行，其余商城入口维持原模式规则。

### 🐛 问题修复

- **GraphQL 的实参静默失效（传了等于没传）**：GraphQL 层有一批实参在 schema 里声明了、resolver 却从不读，或读了但类型断言恒假，**全部表现为「不报错、筛选不生效」**，第三方集成无从察觉：
  - 列表实参被断言成 `[]int` —— `graphql-go` v0.8.1 无论字面量还是变量路径，列表实参一律物化成 `[]interface{}`（元素为 `int`），`p.Args["category_ids"].([]int)` 恒假 → `archives.category_ids` / `archives.exclude_category_ids` / `tags.category_ids` 三个筛选全部失效（实测传一个不存在的分类，仍原样返回全部结果）。
  - `archives.tag_ids` / `archives.product_type` 只在 schema 里声明，resolver 从不读取 → 筛选静默为空操作。
  - `page` 是哑弹：provider 只在 `type == "page"` 时才处理 `Page`（否则会把 `req.Page` 清零），所以 `page:1/2/3` 返回的是同一批数据。
  - `tags` 查询的实参在 schema 里叫 `type`，resolver 读的是 `list_type` → 永远读不到，`tags` 永远不分页。
  - `price` / `filter.*` / 模块自定义字段筛选不可达：这些实参根本没在 schema 里声明，GraphQL 校验阶段就以 `Unknown argument "price"` 拒绝请求，resolver 里那段拼 `extraFields` 的代码是**永远走不到的死代码**。
  修复：新增 `controller/graphql/args.go` 统一解析实参（列表 / 单值 / 字符串列表，兼容字面量与变量两条物化路径）；`tag_ids` / `product_type` 真正写入请求；`page` / `limit` 在客户端未显式指定 `type` 时自动切到分页模式（客户端显式传了 `type` 则尊重它）；`tags` 改读 `type`；动态筛选统一走新增的 `filter: JSON` 实参（key 沿用 REST 的 query 参数命名：`price`、模块字段名、`filter.v.availability`、`filter.option.<选项名>`）。
  ⚠️ GraphQL 的对象字面量不允许带引号的字段名，因此 `filter.v.availability` 这类带点的 key **只能通过 variables 传入**（`query($f: JSON){ archives(filter:$f) }`），不带点的 key（`price`、模块字段名）可直接写字面量 —— 这一点已写进 schema 的实参描述。
  护栏：`controller/graphql/archives_filter_test.go` 用「会按 SQL 里的条件真实过滤行、并真的按 LIMIT/OFFSET 截断」的假驱动跑端到端：不存在的分类必须返回空列表、排除分类必须真的排除、`page:2` 的内容必须与 `page:1` 不同、`price` 区间必须真的进到 SQL、`tag_ids` / `product_type` 的值必须出现在 SQL 参数里、带点的筛选键走 variables 必须生效（反向对照：把实参解析改回 `[]int` 断言或删掉分页切换，本组用例立刻变红，报的是「条件没进 SQL / 两页内容相同」）。
- **GraphQL 列表查询的 `total` 语义不统一、`limit` 缺省与封顶缺失、共享缓存被就地改写**：三件事一起修。
  - **`total` 语义**：客户端**未显式传 `type`**（或传 `type: "page"`）时一律走分页模式（provider 只在 `Type == "page"` 时做真实 COUNT），`total` 为「**匹配该筛选条件的记录总数**」；显式传其它 `type`（如 `"list"` / `"related"`）时保留原不分页语义、不做 COUNT，`total` 为「本次返回的条数」（`ArchiveList.total` / `TagList.total` 的字段描述已按两种模式分别写明）。此前客户端没显式传 `type` 时走的是不分页分支 → `total` 冷缓存时是 0、热缓存时是 `len(items)`（**同一个查询冷热两次返回不同的 total**）；且 `archives` 不带实参时 `limit` 为 0 → SQL 渲染成 `LIMIT 0` → **一条都返回不了**（列表恒为空）。现在未显式传 `type` 时一律走分页模式（显式传了 `type` 则尊重它），provider 侧再把 `total` 归一为「不少于本次返回的条数」，抹平冷热差异。
  - **`limit` 缺省与封顶**：`archives.limit` 缺省取站点的 `Content.MaxLimit`（未配置时兜底 100，与 REST 侧 `controller/apiTag.go` 同一口径），客户端传的值也**封顶**到同一个数 —— 此前 GraphQL 层既不设缺省也不封顶，`limit: 99999` 会原样进 SQL。`tags.limit` 缺省 10、同样封顶到 `Content.MaxLimit`（此前只有缺省、没有封顶）。
  - **共享缓存污染**：`GetCategoriesFromCache` / `GetCategoryFromCache` / `GetArchiveList` 返回的是**共享缓存里的指针**（`library/memoryCache.go` 的 `Get` 只复制切片头，元素指针是共享的），而 `ApiGetCategory` / `ApiGetCategories` / `ApiGetArchives` / `resolvePages` 拿到指针后就地改写 `Content`（渲染成 HTML）、`Thumb`、`Link`、`Password`、`Extra`、`Options`…… **一次查询就把缓存里的对象改成了「已渲染 / 密码标记已清空」的样子**，之后所有别的消费者（REST 接口、模板标签、其它 GraphQL 查询）读到的都是被污染过的对象。现在新增 `provider.CloneCategory`（连 `Images` 切片一起复制）与 `provider.cloneArchives`，**先拷贝再改**。
  - `page` 实参此前永远是 `null`（schema 声明了却没填），现在如实返回请求的页码；`total` / `page` 的字段描述同步补全（`total` 按分页 / 不分页两种模式分别写明，`page` 注明仅分页模式生效）。
  护栏：`controller/graphql/total_semantics_test.go`（默认分页模式 `total` 为匹配总数且冷热一致、两页 `total` 相同、缺省 `limit` 不为 0、封顶生效、显式传非 `page` 的 `type` 时 `total` 为本页条数且冷热一致、显式 `type` 仍被尊重）与 `controller/graphql/cache_pollution_test.go` / `archive_cache_test.go`（栏目 / 单页 / 文章三条路径都不得改写共享缓存里的对象，并带「第二个入口确实命中缓存」的反向对照前提）。
- **sitemap 调度器审查收口**：`rebuildSitemapNow` 自行 recover 并复位 `building` / `pending`，避免一次 panic 卡死该站点所有自动重建（cron 的 `force=true` 也绕不过）；自动重建统一受 `AutoBuild` 门控，手动模式下只有管理员点「生成」才写 sitemap；`SitemapCronBuild` 信号量限并发 2、单站点 panic 只记日志不中断其它站点；`ExcludeTag=true` 时 `AddonSitemap("tag")` 直接返回；消除 `pending==0` 时的空转重建与手动生成成功不刷新 `lastBuild` 的问题。
- **统计边界与漏斗口径**：修正漏斗转化率前后端比例单位不一致；移除统计设置页重复的访客导出 / 删除入口（仅授 `/setting/statistic` 的非超管此前会 403）；修复同意账本失真、转化 `extra` 删除与 linker 域名匹配；修复模板留言表单未透传转化隐藏字段。
- **定时备份统计与并发竞争**：用 `counter.written` 更新 `LastBackupSize`；进度写入统一走带锁 setter、配置读写用 `RWMutex` 返回副本；拒绝 `@every` 描述符避免配置通过却永不触发；改为先备份成功再清理旧自动备份（仅空间预判不足时预清理）；恢复接口异步 goroutine 不再复用已结束请求的 iris.Context。
- **GEO 与测试**：审计内容抓取改用放行 UA，爬虫 403 单独探测并记入 `G-02` 证据；修复分站 sitemap 护栏测试在 PostgreSQL 库上的 fixture 与统计 SQL；Zip Slip 护栏路径归一化修复 Windows 误红。
- **API 目录与 CI**：重新生成 API 目录并同步 `conversion/setting` 的 `require_ad_consent` 参数描述；移除 CI 与示例配置中的硬编码数据库口令。
- **草稿 / 正式表搬行事务化**：文章 / 产品在草稿表与正式表之间的搬行改为同一事务内完成，防止并发下已发布内容被草稿覆盖或「已发布草稿被复活」；搬行死锁时自动重试并刷新 `updated_time`，同时修正定量发布任务对已搬行内容的误计数。
- **后台列表筛选同步到 URL**：文章 / 产品列表的筛选、分页与排序写入 URL 查询参数，编辑草稿后返回列表仍保持原筛选状态，不再掉回已发布列表。
- **用户组到期时间二次换算**：修复后台用户组到期时间被二次换算的问题，以及 Unix 秒 `0` 值被错误显示为 `1970-01-01` 的问题。
- **3.9.0 代码审查整改**：统计事件入库对非重复键的数据库错误不再静默丢弃，改为记录日志并计入失败计数；站点统计配置改由站点级 `RWMutex` 保护，读取返回副本、读-改-写与站点密钥生成在同一临界区完成并单次落库；转化回传队列恢复 / 超时的数据库错误改为记录日志，查询失败不再继续后续步骤；去除转化配置保存时多余的二次整包写库；原生 S3 + HTTPS 下 `PutFile` 使用 `UNSIGNED-PAYLOAD` 避免整文件预读，并修复 `Get` / `Move` 先关闭响应体再读错误信息导致错误详情为空的问题。
- **分站自定义字段与正文在模板中取值为空**：`GetCachePlaces` 为降低内存占用省略了 `content` / `extra`，分站详情页、`placeDetail` 标签与 `ApiGetPlace` 直接读取共享缓存对象，导致 `Extra` 恒为 `nil`、`Content` 恒为空串。新增 `Website.HydratePlaceDetail` 按需补查 `content` / `extra` 并返回副本（三处入口接入），同时 `categoryDetail` / `pageDetail` 写 `Link` 前先拷贝，避免并发写共享缓存；补充分站补齐与分类 / 标签字段缓存护栏测试。
- **网关权威成功通知无法恢复本地 Failed 退款**：出金结果不确定时本地会把退款单标为 `Failed`，随后到达的微信 / 支付宝 / Waffo 权威成功通知被结算闸门拒绝，订单与财务状态停留在失败态。修复：`applyRefundGatewayStateTx` 的 `Done` 路径以条件更新将 `Failed` 恢复为 `Waiting` 后再结算，`successRefundOrderTx` 移除 `Failed` 拒绝、改由非权威调用方在入口拒绝；新增 `TestS03AuthoritativeSuccessNotifyOverridesFailed` 覆盖三网关成功 / 失败通知与幂等。

## v3.9.0 `AnQiCMS` `2026-12-23`

### ⚠️ 升级与使用须知

- **数据库支持矩阵**：安装页与后台建站现在可选择 MySQL 或 PostgreSQL；支持 **MySQL 5.7+（默认）** 与 **PostgreSQL 12+（推荐 14+，不依赖任何扩展）**。MySQL 5.6.51 虽超出安装页声明范围，但已在真实容器完成全新安装、v3.5.6 / v3.6.7 跨版本升级与带存量数据升级复核，0 ERROR；长期仍建议 MySQL 8.0 或 PostgreSQL 14+。
- **MySQL 零漂移，但跨引擎备份不可互恢复**：双引擎改造对 MySQL SQL / DDL 保持字节级不变（`cmd/schemadump` + `scripts/verify_mysql_schema_diff.sh` 校验零漂移）。两个引擎各自使用本引擎的 SQL 格式，MySQL 备份不能在 PostgreSQL 上恢复，反之亦然；本版本**不提供 MySQL → PostgreSQL 存量数据迁移工具**。PostgreSQL 恢复完成后自动执行全库 `ANALYZE` 刷新统计信息。
- **表结构统一由 `AutoMigrateDB` 负责**：`InitModelData` 不再补表补列，只做数据初始化与回填；`AutoMigrateDB` 仅在 `last_run_version != 3.9.0` 时执行，老站升级无需手工 DDL。若目标库该值已是 `3.9.0` 却缺少新表或索引（如 `idx_category_id_id`、`idx_module_category_created_time`），不会被自动补建，需手工补建或触发强制迁移。
- **低峰窗口与 MySQL 5.7 性能注意**：3.8.0 的 23 列删除为单条多列 `ALTER`，十万行以上仍会锁表，需安排在低峰并预留窗口；5.7 无反向索引扫描，需确保 `idx_category_id_id(category_id, id)` 与 `idx_module_category_created_time(module_id, category_id, created_time)` 存在，否则详情页邻居查询与列表分页可能退化。本次在 5.7.44（严格 `sql_mode`）与 5.6.51（`innodb_large_prefix=0`、COMPACT 行格式）实测：全新安装 + 全端点 / MCP 冒烟、v3.6.7 → 3.9.0（5–6s，68→125 表）、v3.5.6 → 3.9.0（8s，57→126 表）以及带草稿 / flag / 手机号验证 / 多分类存量数据的升级全部通过，升级后 `apilive -mode all` 15/15 域 0 fails、`cache/error.log` 0 ERROR。
- **新增菜单与权限 KEY 需重新同步管理员分组**：GEO 可见度监测与整改任务、用户积分、Waffo 支付、访问明细导出等页面挂在新权限路径上；未重新同步的站点只有 `id=1` 超管可见，其他分组会 403。到「管理员 → 分组」重勾保存一次即可。
- **系统时区与统计口径**：系统设置新增 IANA 时区（默认 `Asia/Shanghai`），保存后进程级生效并重建 cron 调度，日期统计、JSON-LD 与模板日期统一跟随站点时区；仅主站点多语言模式下每个语言站点可单独设置时区。搜索引擎收录新增 `yandex_count` / `yahoo_count` 两列并升级为 `bigint(20)`，抓取失败沿用上次成功值、不再记 0。
- **PostgreSQL 连接池与环境变量**：PG 的 `max_connections` 是实例级共享，默认按可用连接与站点数计算每站上限（4–50），可用 `server.pg_max_open_conns` 覆盖；站点数超过约 30 个建议前置 PgBouncer（transaction pooling）。环境变量保留 `MYSQL_*`，新增 `DATABASE_DRIVER` / `DATABASE_URL` / `PG_*`；`docker-compose.yml` 提供可选 `postgres` profile 与 `.env.example`。

### ✨ 新增功能

- **PostgreSQL 双引擎（P0–P5）**：同一份二进制通过 `driver` / `sslmode` 或环境变量选择 MySQL（默认）与 PostgreSQL；新增 `library/dialect` 方言层统一类型翻译、DDL 与元数据、标识符引用、`LIKE→ILIKE`、`DISTINCT ON` / `RAND()` / `IFNULL→COALESCE`、Upsert 冲突键、错误分类与连接池预算；ORM SQL 中的反引号统一走 `dialect.Q`（MySQL 原样返回）。落地双引擎 CI 矩阵（`dual-engine.yml`）、真实 install → `/__startup` → `apilive -mode all` / `-wire` 冒烟、R1 零漂移校验、`cmd/perfbench` 性能基线与 30 站点连接池压测；完整 `AutoMigrateDB(force=true)` + `InitModelData()` 在 PG16 零 ERROR 通过。
- **跨引擎备份恢复 v2**：新增 `provider/backup_v2.go` 与双引擎备份实现（PG zip 内含 `database.sql` 与模板文件，恢复时修正序列并 `ANALYZE`），支持 MySQL / PostgreSQL 新格式备份与恢复；后台备份页补跨引擎说明。
- **用户积分体系**：新增用户积分与流水存储、`users.frozen_integral`，后台积分操作、流水筛选 / 导出（上限 10000 行）、用户详情与财务页积分视角；打通积分充值订单、订单完成赠积分、注册赠积分、积分兑换券（`type=6`）与前台积分日志；支持积分上限、冻结 / 解冻、按最近正数流水滑动的过期清理（crond 每日任务）及积分单价两位小数；新增 `user_integral` / `user_integral_logs` 两个默认关闭的 MCP 意图。
- **Waffo 支付渠道**：支持托管收银台下单、支付回调验签、金额币种校验与主动查单；退款发起、异步通知、状态回查统一收敛到现有退款状态机。
- **搜索引擎收录重写**：7 家引擎（百度 / 搜狗 / 360 / 必应 / Google / Yandex / Yahoo）并发抓取，统一 UA、超时与反爬页识别；国内引擎直连，Google / Yandex / Yahoo 走 `https_proxy` 等代理环境变量；修复 360 收录卡片、必应中英文与 Google `result-stats` 解析，搜狗改移动端入口；明细表、工作台卡片、日报邮件与多语言文案同步补齐。
- **系统时区**：系统设置支持 IANA 时区并按语言站点覆盖；时区变更清理对应翻译缓存与 HTML 缓存，非主语言内部渲染不写主站 HTML 缓存。
- **GEO AI 字段与内置字段服务**：文章编辑页 GEO AI 结果支持落库，模型管理补齐内置 GEO 字段与系统字段保护入口；就绪度审计改为页内展示并新增历史审计列表。
- **访问明细导出**：新增按日期与蜘蛛 / 流量类型导出访问记录，上限 10000 条并校验日志日期，避免路径穿越与大日志内存膨胀。
- **城市分站与区域库增强**：新增长尾虚拟分站页面解析与缓存隔离，列表调用按子分站聚合内容并统一分页，服务端分页并按规模降级搜索计数；区域库支持经纬度与时区并接入分站坐标继承，批量建站区域选择支持父子级联与全选反选。
- **后台易用性与依赖**：仪表盘返回并展示数据库类型；用户管理增加备注、VIP 过期时间展示与区号编辑 / 验证状态，行操作改为「编辑 + 更多」下拉；texts 添加值入口调整；前端升级 `@umijs/max` 4.7.22、`antd` 5.29.3，并将 `yarn.lock` 纳入版本控制。
- **GEO 可见度监测（P0）**：新增「监测配置 / 问题库 / AI 答案样本库 / 信源库 / 可见度看板」完整闭环，后台 `/system/api/plugin/geo/*` 新增 20 个端点（监测设置读取与保存、看板总览、问题列表/保存/批量状态/导入导出、样本列表/详情/保存/自动识别/批量确认/状态/导入导出、信源列表/保存/状态/核验）。
- **监测配置**：品牌别名、竞品、自有域名、监测平台、默认语言/地区、最小样本量（1-100）支持部分更新；自有域名归一化后与配置保存在同一事务内重算历史引用 `is_own`（精确 host 匹配，`evil-example.com` 不会被误判）；已被样本引用的平台 key 禁止删除（可停用）。
- **问题库**：问题原文、意图类型（10 类）、采购阶段、语言/区域/分站/业务线、优先级与标签管理；唯一作用域 `(question_hash, locale, place_id, business_id)`（归档问题仍占用，编辑排除自身）；列表按页批量聚合有效/待确认样本、覆盖平台与近 30 天提及率；CSV 导入逐行报错（物理行号/字段/原因，上限 200 条）、导出带 BOM 与公式注入防护、超 50,000 行截断并标记 `X-Geo-Truncated`。
- **AI 答案样本库**：支持多平台、模型、联网搜索、采样时间、回答原文、截图（最多 5 张、白名单格式与大小校验）、引用（最多 30 条、归一化去重、`is_own` 服务端精确匹配自有域名/子域名分站）；推荐层级与品牌提及分段一致性校验（支持 9+2 待确认组合）；`confirm` 三态确认、待确认样本不进入看板分母；作废样本保留详情但排除指标；CSV 导入支持带引号/换行的回答、`citations_json`、`external_key`（trim 后大小写敏感幂等）与逐行错误；自动识别只读不入库。
- **信源库**：信源标题/URL 归一化查重、来源类型、发布状态、核验时间与复核时间；关联问题（全量替换语义）；列表按有效已确认样本聚合关联问题数、被引样本/问题数与最近引用时间，支持已引用/待复核/按关联问题筛选。
- **可见度看板**：日期范围默认最近 30 天（站点时区）、等长环比；summary 汇总提及率、候选率、推荐率、自有引用率、事实准确率、待确认样本等指标（分母不足标记 `insufficient`，`delta_pp` 仅两端样本量达标时返回百分点）；平台对比（启用平台补零行、停用平台保留历史）、10 类意图固定行、趋势（≤62 天按日、63–366 天按 ISO 周并补齐零样本点）、问题覆盖、最近审计与 7 天抓取统计；缺表容错返回零值。
- **数据表与迁移**：新增 `geo_questions`、`geo_answer_samples`、`geo_citations`、`geo_source_assets`、`geo_source_questions` 五张表，统一注册到 `AutoMigrateDB`（版本号升至 3.9.0 触发升级站点建表），不新增任何 `ensure*` 旁路建表。
- **后台前端**：GEO 页面新增 4 个页签（可见度看板 / 问题库 / 样本库 / 信源库）与监测设置抽屉，看板指标卡可下钻样本库；补齐 zh-CN / zh-TW / en-US / ru-RU 四语文案与 i18n 护栏测试。
- **整改任务（P1）**：新增 `geo_action_items` 表与列表 / 保存 / 批量状态 3 个端点（GEO 端点合计 26 个）；支持来源（审计检查项 / 问题 / 样本 / 信源 / 手工）、关联引用校验、状态流转（待办 / 进行中 / 完成 / 忽略）、负责人、截止时间与到期筛选；前端新增「整改任务」页签与表单抽屉，审计检查项、问题、样本、信源均可显式生成整改任务。
- **内容联动（P1）**：新增问题 brief 端点，复用 `GenerateGeoStructure` 按 `answer_block` / `key_points` / `faq` / `sources` 生成内容片段，只返回结果不自动保存；界面明确提示数据会发送到站点配置的 AI 引擎，并提示 FAQ 需写入 `schema_role=faq` 字段才能生成 FAQPage。
- **信源 CSV 导入导出（P1）**：信源库支持按当前筛选流式导出与批量导入（5MB / 5000 行、200 行/事务、逐行物理行号报错、URL 归一化查重、请求内重复判定、BOM、公式注入防护与截断标记）。
- **MCP `seo_geo`（P1）**：默认开放的 SEO 域意图工具，覆盖概览、监测配置读写、问题 / 样本 / 信源列表与保存、样本自动识别与批量确认共 11 个动作；支持 filters / values 展平、`page/page_size` 与 `current/pageSize` 换算，列表返回 `{list,total,page,page_size}`；默认工具面仍满足 3000 token 预算。

### ⚡ 功能优化

- **看板时区与交互（P0 补齐）**：日期范围按站点时区解析，修复 DST 与单边日期边界；趋势图改用 `@ant-design/plots` 折线；看板下钻携带当前筛选与日期范围；问题 / 样本 / 信源筛选补齐 locale、分站、业务线等条件；监测总开关关闭时隐藏 GEO 业务页签并提示未启用。
- **大数据量导出导入（P0 补齐）**：问题 / 样本 / 信源 CSV 导出改为分批查询流式落盘（500 行/批、超过 50,000 行截断），所有字符串单元格统一公式注入防护；样本导入改为逐行解析，语法错误行按物理行号上报并继续，`external_key` 仅在整行校验通过后登记。
- **迁移职责收口**：`InitModelData` 移除全部 `ensure*` 幂等 DDL，表结构完全交给 `AutoMigrateDB`；`users.phone_verified` 建列后一次性回填，迁移后回填 `modules.kind`，`ArchiveProduct` / `GeoAudit` / `GeoCrawlDaily` 纳入迁移模型清单。
- **后台界面**：仪表盘收录卡片适配七引擎排版；GEO 监测设置改为页内表单、语言字段复用预设选择，人工判读与就绪度审计改用后端真实接口；备份页补充跨引擎备份 / 恢复边界说明。

### 🐛 问题修复

- **样本导入统计失真**：修正回滚批次重复计入 `created`、`errors` 为 null、数据库错误时丢失 `committed` 的问题，失败响应返回准确的 created / duplicate / invalid 统计。
- **整改任务优先级口径**：统一为 `1=低 / 2=普通 / 3=高`，与问题库及前端展示保持一致。
- **启动与迁移可靠性**：全部站点初始化失败不再误报就绪，修复半初始化站点空指针 panic；恢复默认模板演示数据后同步 PostgreSQL 序列；AI 写作计划唯一索引改用关键词摘要列，兼容 MyISAM / InnoDB 索引长度上限。
- **城市分站与区域库**：修复区域库树形列表无法展开市级与区县级、城市分站设置新增字段保存丢失；后台分站选择统一改为分页远程搜索。
- **积分与订单边界**：`SuccessPaidOrder` 对已付款 / 配送中 / 已完成订单幂等返回，未完成的积分充值单补跑 `SetOrderFinished` 愈合；积分充值订单禁用优惠券；防止用户保存覆盖积分资产。
- **GEO 与统计**：修复 `G-01` 强制 HTTPS 检查对 HTTP 直接 200 的误报；就绪度审计采样清单按 `GetUrl` 取全归档列生成链接；修复 AI 来源日期选择与刷新、texts 自定义字段标签缺失及 GEO 任务来源类型的多语言文案。

### 已知限制

- 不提供 MySQL → PostgreSQL 存量数据迁移工具；MySQL 与 PostgreSQL 的备份不能跨引擎恢复。
- PostgreSQL 站点超过约 30 个建议前置 PgBouncer（transaction pooling）；PG 备份不重建外键（当前模型未定义外键）。
- 性能基线（`cmd/perfbench`）的权威 20% 结论需在对称专用环境复核，Docker 与宿主机混跑的绝对耗时不能直接横向比较。
- MySQL 5.7 无反向索引扫描、5.6 大表 `ALTER` 锁表窗口与 EOL 风险仍在，长期使用建议升级到 MySQL 8.0 或 PostgreSQL 14+；GEO 报告的 `evidence` / 修复建议目前仍是中文，机器无法判定的检查项未人工确认一律 `unknown` 不进分母。

## v3.8.8 `AnQiCMS` `2026-12-18`

### ⚠️ 破坏性变更

- **订单 / 客户删除改为软删并进入回收站**：`orders` / `users` 新增 `recycled_at`，原删除入口不再物理删除；软删客户禁止登录，但用户名 / 邮箱仍占用，不能「删掉再注册」。彻底删除只清业务明细，`payments` / `finances` / `commissions` 财务流水保留。需要真正清空数据的站点必须走回收站「彻底删除」。
- **蜘蛛拦截从 UA 子串改为分类开关**：新增 `spider_ban_kinds`（`search` / `train` / `user` / `other`），同一厂商不同用途可分别放行 / 拦截（如 GPTBot=训练、OAI-SearchBot=检索、ChatGPT-User=用户触发）；`ban_spider=1` 保留为「拦截全部」。旧实现按 `bot` / `spider` 子串兜底，依赖该行为的自定义规则需要改为分类勾选。`robots.txt` 自动生成同步改为按类别输出。
- **页面缓存加入 host 维度**：子域名分站与主站同路径（如 `/`）不再共用同一个缓存文件；主域与移动主域仍沿用历史路径，存量缓存不失效，其它 host 落到「清洗名-短哈希」目录。依赖手工清理固定缓存路径的部署脚本需要改为按 host 目录处理。

### ⚠️ 升级与使用须知

- **新表 / 新列在启动时幂等补齐，不依赖版本号**：区域库、业务线、`places` 扩展列、`order_aftersales`、`attachment_folders`、`json_ld`、`users.job_title`、`spider_ban_kinds` 等由 `InitModelData` 无条件补；`geo_crawl_daily` 因老站可能跳过 `InitModelData`，改在始终执行的 `InitStatistic` 建表。老站升级无需手工 DDL。
- **新增菜单与权限 KEY 需重新同步管理员分组**：GEO、区域库 / 业务线、分站站群、回收站、售后、附件文件夹、AI 抓取统计等页面挂在新权限路径上；未重新同步的站点只有 `id=1` 超管可见，其他分组会 403。到「管理员 → 分组」重勾保存一次即可。
- **`robots.txt` 生成优先级**：文件存在时直接使用手写内容；不存在时按蜘蛛类别开关生成并声明 `Sitemap`。`robots.txt` / `llms.txt` / `sitemap` 全部改为原子写，目录不可写时保留旧文件字节不变。
- **模板演示数据包 `data.db` 扩容**：纳入业务线、区域引用子集（含父链）与定量发布任务配置，恢复侧同步对称处理；备份条数上限对齐到 500。
- **默认 AI 模型统一为 `deepseek-flash`**，旧 `deepseek-v4-flash` / `deepseek-chat` 退役但保留按 Flash 价计费；前端 `@umijs/max` 升到 4.7.22，Go 侧 sonic 升到 1.15.5 并移除本地 loader `replace`。

### ✨ 新增功能

- **城市分站站群与区域库**：内置 GB/T 2260 省市县种子（3338 条，随代码走，多音字拼音单独校准）、`geo_businesses` 业务线（业务码进子域名，有分站时禁止删除）、`places` 扩展字段与模板档位（`place/theme/{theme}.html`），模板优先级链统一到 `provider.ResolvePlaceTemplate`。
- **分站批量建站 / 删站与定量发布**：叉乘清单、幂等键、拼音重名升级、异步任务与 MCP action；补充分站批量 llms/sitemap 同步、区域与业务线缓存、标题池、菜单权限映射，以及区域库 / 业务线 / 批量建站 / 定量发布的前端页面与四语（zh-CN / zh-TW / en-US / ru-RU）文案。
- **分站 SEO 与互链**：分站 `llms.txt`（七段固定顺序 + 防幻觉段 + 10KB 预算裁剪，默认关闭）、独立 `sitemap-place-N.{type}` 分片（仅 directory 模式）、分站 JSON-LD 与 `max-snippet`、ETag + 缓存元数据 + `content_version` 推进、`PlaceSiblings` 与 `/cities` 枢纽页互链；模板演示数据包纳入草稿分站。
- **GEO 就绪度审计**：`provider/geo` + `/plugin/geo/*` 提供 30 项检查、真实抓取（多 UA、2s 超时、并发 2、同源校验）、robots RFC 9309 分组、sitemap 三形态解析、JSON-LD `@graph` 摊平与必填校验、HTML 答案块 / 问句 / 事实密度检查；`geo_audits` 只插不改，复测生成新记录，否决项命中即 F。
- **GEO 实体配置与发布检查**：`config.PluginGeoConfig` 单一事实源（工商全称、统一社会信用代码、资质、带类型 `sameAs`、必用 / 禁用表述），编辑器保存时给出答案块、问句占比、来源、作者、事实密度等警告（只提示不拦截）；`POST /plugin/geo/ai` 可生成答案块 / 3 条要点 / 5 条 FAQ / 来源占位，事实校验失败即拒绝，来源强制标「待核验」。
- **AI 抓取与引荐观测**：`library.AICrawlers` / `library.AIReferrers` 统一识别名单，`geo_crawl_daily` 按 10 分钟重算请求数、字节数、状态码与 Top20 路径；新增 `/statistic/ai` 页面（抓取 / 引荐列表 + 路径明细抽屉），访问记录页补路径、来源、字节三列。
- **结构化数据扩展**：自定义 JSON-LD（文章 / 单页 / 分类，变量白名单、32KB 上限、拒绝 `</script>`、失败回落自动生成）；`schema_role` 标记（`property` / `faq` / `howto_steps`，类型不匹配 fail closed），HowTo 步骤读 `schema_role=howto_steps` 的 timeline 字段，FAQ 读 `faq` texts 字段；作者节点补真实 `job_title` / `url` / `description`，空壳类型回落 `Article` / `WebPage`；订单评价优先于评论进入 JSON-LD。
- **模板字段 role 扩展**：新增 `SchemaRolePoints`（`points`）作为模板专用角色，`archiveDetail` 支持 `schemaRole` 过滤并稳定输出切片；后台字段下拉与四语文案同步。
- **电商与会员**：订单 / 客户回收站（列表 / 软删 / 恢复 / 彻底删除 + 权限绑定），售后申请 / 审核 / 寄回全流程（`order_aftersales` 状态机、联系方式新增退货地址 tab、`shop` 模板入口），附件文件夹管理（新建 / 重命名 / 删除 / 移动，删除文件夹不删资源），新品发布邮件订阅通知，订单评价后台新增 / 编辑。
- **后台易用性**：导航与 Banner 支持上移 / 下移排序（按整组完整顺序提交，拒绝不重不漏之外的请求）；AI 配置试调端点（未保存也能验连通性）；翻译配置迁到「设置 → AI 统一配置」；建站向导接入 GEO 基线五步并调整为建站初期显示。

### ⚡ 功能优化

- 页面缓存加入 host 维度后，内部自请求 `GetHtmlDataByLocal` 不再丢失绝对 URL 的 host，子域名分站静态缓存不再错存主站首页。
- 静态缓存生成改用 `context.WithoutCancel` 重置请求上下文，分页计数与 `firstLink` 不再被 PC 循环改写；渲染错误写日志不再吞掉。
- `sitemap` 的 hreflang 先复制再保存，不再因 `alternates[:0]` 复用底层数组而把全站 hreflang 改成最后一条。
- 随机源收敛：17 处 `rand.New(time.Now())` 改为包级 `rand.Intn`；验证码与券码改用 `crypto/rand`，验证码撞码重试并补锁，券码失败中止整批不再降级成可预测值；全仓 AST 护栏禁止再出现 `rand.New` / `rand.Seed`。
- 多语言补齐：新增俄语包，GEO 三语各补 129 键，分站模块四语同步，并修复英文中文残留、繁中简体混用与存量占位符缺失。
- 上传未处理的 WebP 时直接保留原始字节，避免缩放 / 水印 / 转换不需要时重复有损编码；需要处理的场景仍走统一编码路径。

### 🔒 安全修复

- **软删客户旧 JWT 仍可续签访问**：`ParseUserToken` 拦截 `RecycledAt > 0` 的用户，回收站彻底清理只按筛选后的 `purgedIds` 执行，不再误删正常客户数据。
- **用户可自封 JSON-LD 资质**：前台 `ApiUpdateUserDetail` 与分销商自助接口显式丢弃 `job_title`，写入前统一 `TrimSpace`；职务只能由后台写入，防止任意登录用户把自己标成「首席专家 / 主任医师」。
- **验证码 / 券码可预测**：时间种子的 `math/rand` 与时间 MD5 券码改为 `crypto/rand`，撞码不再把登录解析到他人账号，券码不再可推导。
- **售后与结账边界越权**：售后申请校验订单明细归属，同一订单只允许一条进行中售后单；结账城市参数按 `place` 的 `country_name` / `state_name` 对齐，无城市数据时回退可手填，避免必填下拉阻断下单。

### 🐛 问题修复

- **蜘蛛识别漏掉 `Claude-User` / `MistralAI-User`**：`Claude-User` 的 UA 既无 `bot` 也无 `spider`，旧表无法归类；显式补登记并把列宽守卫改成反射读取真实 gorm tag。
- **`spider_ban_kinds` 勾选后不生效**：`SettingSystemForm` 手写赋值白名单漏了该字段，API 回「已更新」但库中仍是旧值；补赋值并新增按 `SystemConfig` 全部 json 字段穷举的 AST 护栏。
- **GEO 生成的 FAQ 只进正文不进 FAQPage**：改为写入 `schema_role=faq` 的 texts 字段，弹窗可编辑问答对；无 faq 字段时显式警告并降级插正文。
- **分站上级查找漏掉同批新建的市级站**：区县分站不再按「启用状态」过滤上级，能挂到同批新建的市级分站下。
- **分站文件与路径加固**：`llms.txt` / `sitemap` / ETag 缓存路径统一越界校验，sitemap 文件类型收口，ETag 改 sha256；删除 / 停用时整体重建受影响分片并清理多余文件，index 读改写加锁。
- **分类自定义 JSON-LD 漏读、前台投稿可注入**：`archiveList` 分支补读 `category.JsonLd`，`PublishArchiveAsUser` 清空 `JsonLd`。
- **删除评价误删文章**：`/product/review` 删除改调用 `pluginDeleteOrderReview`，不再误调 `deleteArchive`。
- **导航排序误报成功**：按响应 `code` 判断失败，不再只看 HTTP 状态。
- **订单导出与前台统计带进回收站数据**：统一过滤 `recycled_at = 0`。
- **后台前端缺口**：售后审核意见 `remark` 真正随请求落库；llms/robots 页补足 10KB 裁剪与自动生成说明；订阅批量删除的繁中 / 英文文案补齐。
- **详情标签取全部自定义字段时值为空**：`placeDetail` / `categoryDetail` / `tagDetail` 在 `name="Extra"` 时误把 `Extra` 当字段名传给 `ProcessExtra`，导致所有字段被过滤；统一走 `extraFieldFilterName` 归一化。
- **模板演示数据漏掉草稿分站**：`data.db` 恢复时同步纳入分站批量任务配置。

### 已知限制

- GEO 报告中的 `evidence` / 修复建议由后端按实测值生成，目前仍是中文；需要全英文报告须在 Go 侧补齐本地化。
- GEO 检查里机器判不了的项（`G-12` / `G-19` / `G-22` / `G-24`）只给候选，未人工确认一律 `unknown`，不进分母，也不会默认通过。
- 分站 `llms.txt` 有 10KB 预算，超限时按「互链 → 产品 → 核心页」整段丢弃；默认 `SubsiteLLMs` 开关关闭。
- 分站 sitemap 分片只在 `directory` 模式产出；`subdomain` 模式下分站 URL 属其它 host，不进主域 sitemap。
- 回收站「彻底删除」保留财务流水，仅清业务明细；需要连流水一起清除的场景本版本不支持。

## v3.8.6 `AnQiCMS` `2026-11-27`

### ⚠️ 破坏性变更

- **视频自动转码默认开启，上传成功后附件地址会被转码产物替换**：内容设置新增 `Video` 配置，默认 `enabled=1`、MP4、`480p/720p/1080p/original` 四档、自动生成封面。转码成功后 `attachments.file_location` 改为 `video/<站点>/<附件>/<任务>/…`，`logo` 改为封面地址；**若从清晰度中去掉 `original`，原上传文件会在转码成功后被删除**（默认包含 `original`，不会删）。视频上传也不再同步抽第 1 秒封面，封面改由异步任务生成。需要保留原片或原播放地址的站点，请到「内容设置 → 视频处理」勾选「原始清晰度」或关闭自动转码。
- **公开评论 / 评价接口不再返回 `email` 与 `ip`**：`/api/comment/list`、`/api/review/list`、两处点赞接口以及 GraphQL 的 `comments` / `reviews` 统一清空 `email` / `ip`，被回复的父评论也一并清空。后台管理接口仍保留这两个字段；依赖公开接口返回这两个字段做展示或拉黑的脚本会读到空串。
- **GraphQL 查询增加硬上限**：`/api/graphql` 仍然是公开无认证端点，但语句超过 64KB、请求体超过 256KB、深度 >5、根级字段 >50、单个 selection set 展开片段后 >50、全文展开后 >500 字段，或片段存在循环引用，都会被直接拒绝。依赖超大查询的客户端需要拆分请求或改用片段复用。

### ⚠️ 升级与使用须知

- **视频转码依赖 `ffmpeg` + `ffprobe`，两者都探测到才算就绪**：Linux 服务器可在「内容设置 → 视频处理 → ffmpeg」点「安装 ffmpeg」，通过 SSE 实时看安装日志；自动安装需要 root 或免密 sudo，且只有站点超管（`adminId=1`）能调用安装端点。macOS / Windows 需自行安装后点「重新检测」。未就绪时新上传的视频仍可入库，但任务重试耗尽后会进入失败状态、没有封面；不打算转码的站点请先关闭自动转码。
- **`video_tasks` 表由启动迁移自动补齐，无需手工建表**：新表含任务状态、进度、重试次数、错误、播放列表、制品清单、租约等字段；`MigrateSiteSchema` 即使在版本号未变化的路径也会调用 `ensureVideoTaskTable`，老库已有的 `DATETIME` 时间列会分批回填后转成 bigint 秒级时间戳，并补齐三个索引。迁移失败会阻止该站点被标记为可用。
- **新增两个复合索引，随版本升级由 AutoMigrate 创建**：`archives` / `archive_drafts` 增加 `idx_module_category_created_time(module_id, category_id, created_time)`，列表分页不再回表过滤 `module_id`；`archives` 的 `idx_category_id_id(category_id, id)` 是上一篇 / 下一篇 `MAX(id)` / `MIN(id)` 优化的前提。索引只在版本号变化触发的 `AutoMigrateDB` 中创建，**代码中没有同版本幂等兜底**：若站点已带上新版本号但库里缺索引，需手工执行 `ALTER TABLE archives ADD INDEX idx_module_category_created_time (module_id, category_id, created_time);`（草稿表同理）与 `ALTER TABLE archives ADD INDEX idx_category_id_id (category_id, id);`。
- **`/setting/video/*` 的五个端点复用「内容设置」菜单权限**：非超管管理员需要拥有 `/setting/content` 权限才能查看任务、重试、批量处理历史视频；安装 ffmpeg 额外限定超管。权限映射来自代码常量，无需重新同步数据库里的管理员分组。

### ✨ 新增功能

- **视频编码 / 转码管线**：新增 `video_tasks` 状态机与后台 Worker，支持 MP4 / HLS、480p / 720p / 1080p / 原画多档输出、封面截取、失败退避重试（指数退避，上限 5 分钟）、租约抢占与过期任务回收、单站点并发与全局 ffmpeg 槽位限制。转码制品统一落在 `video/<站点>/<附件>/<任务>/`，成功后回写附件的播放地址、封面与宽高；可识别 `.mp4 .webm .mov .avi .mkv .flv .wmv .m4v`。
- **ffmpeg 安装与任务中心**：新增五个后台端点——ffmpeg 探测 / 安装、任务列表（`status` + 分页）、单任务重试、批量处理历史视频（`created/retried/skipped` 汇总）。后台「视频处理」tab 展示参数配置、任务进度与错误，支持在线预览、单任务重试和历史视频批量补转；安装过程以 SSE 逐条推送阶段、命令与输出。编码器 / 格式 / 画质 / 并发 / 超时等参数均有白名单归一，编码器名只允许安全字符以防命令注入。
- **编辑器与附件集成**：新增通用 `VideoPlayer`（`.m3u8` 动态加载 hls.js，失败回退原生 `<video>`）；附件选择器按图片 / 视频分类过滤，视频缩略图用播放地址与封面展示；aieditor、markdown、简易编辑器与商品详情插入视频统一走 `<video src="…" controls controlslist="nodownload" poster="…">`，`src` 优先取转码后的 `play_url`。前端新增依赖 `hls.js ^1.6.13`。
- **后台地区级联路由与发货地必填校验**：补上 `/system/api/plugin/place/countries`、`/country/states`、`/country/cities` 三条后台路由（此前 `PlaceCascader` 在后台选择器里直接 404），并生成端点参数说明；`PlaceCascader` 的必填判定改为按 `country_code`，清空选择时不再被 antd 当成有值；自定义运费保存时强制要求发货地，包邮时可为空，三语文案同步补齐。

### ⚡ 功能优化

- **API 目录生成器同时扫描前台与后台 handler**：`apicatalog` 过去只解析 `manageController`，同名 handler 取不到前台实现、未被后台路由引用的结构体也会混进 schema；现在先扫 `controller` 再扫 `manageController`（同名以后者为准），且只解析真正被路由引用的结构体。地区级联端点的 URLParam 注释因此能正确生成参数说明。
- **后台空列表统一返回 `[]`**：文档列表空结果不再序列化成 `data:null`，前端响应拦截器对「带数字 `total` 的列表信封」统一兜底成空数组；此前 ProTable 会读 `null.length` 抛错，`total` 停留在上一次的值不刷新。
- **订单详情展示快递公司与运单号**：后台订单表单补上 `express_company` / `tracking_number` 两个只读字段，缺失时显示 `-`；修复「更改余额」弹窗缺少 `BalanceForm` 导入导致的 `ReferenceError`。
- **升级等待页刷新间隔从 10 秒调整为 5 秒**，迁移进度更及时。
- **AI 助手单次对话轮次上限 20 → 60，IM 渠道与主对话同值**：`DefaultMaxRounds` 提到 60，工具调用总上限同步 50 → 180（按每轮约 3 个工具对齐）；IM 渠道（飞书 / 钉钉等）改为只读 `ChatTuning.MaxRounds`，不再被绑定 Agent 更小的 `max_rounds` 二次压低；定时 Agent 未配置时回落到同一默认值，并删除从未引用的 `defaultChatMaxRounds`。重复调用熔断、空转提示与上下文压缩保持不变。**已有 Agent 的 `max_rounds` 是显式值，不会自动变成 60**；需要统一时改库或把该字段置 0 走默认值。

### 🔒 安全修复

- **GraphQL 公开端点的未授权 DoS**：原守卫只统计最后一个 operation 的根级字段且不展开片段，攻击者可用未被引用的大型 fragment 撑大 `OverlappingFieldsCanBeMergedRule` 的同名 field 两两比较（O(k²)），在解析器执行前吃满 CPU。新守卫 `controller/graphql/query_guard.go` 覆盖**整篇文档**，片段完全展开后统计深度 / 根级字段 / 单 set 字段 / 全文总字段，片段统计做记忆化，循环引用与解析失败一律拒绝；handler 另加 256KB 请求体上限。同机前后对照：64KB fragment 查询从 **38.24s** 降到 **0.006s**（直接拒绝）。注意公开访问的设计不变，只是查询规模被限制。
- **公开评价 / 评论泄露邮箱与 IP**：全链路收口到 `provider.SanitizePublicReview(s)` / `SanitizePublicComment(s)`，父评论一并清洗；后台管理路径不受影响。

### 🐛 问题修复

- **详情页上一篇 / 下一篇慢查询引发磁盘读风暴、整机被硬复位**：旧写法 `WHERE category_id=? AND id<? ORDER BY id DESC LIMIT 1` 在 MySQL 5.7 上无法反向索引扫描，单次扫描 17 万行完整行、约 100MB 磁盘读，几十个并发即可打满 2 核 1.6G 机器。现合并为一条标量子查询 `WHERE id = (SELECT MAX/MIN(id) …)`，依赖 `(category_id, id)` 复合索引，实测从 0.5s / 17 万行降到 0.2ms / 1 行；详情页 SQL 由 7 条降到 5 条。配套 SQL 形状与调用链护栏测试均带反向对照。
- **唯一索引已存在时 1061 中断站点迁移**：gorm mysql 驱动 v1.6.0 在 `COLUMN_KEY != UNI` 时跳过 `HasConstraint` 直接 `ADD CONSTRAINT`，并发迁移或元数据滞后会撞 `1061 Duplicate key name`。现在仅当报错索引名等于某模型 unique 字段的 `uni_<表>_<列>`、且库中该索引确实唯一且单列同列时视为目标已达成并记日志，其它 1061 照常失败。
- **支付成功通知发送两封**：`SuccessPaidOrder` 尾部重复调用了一次 `SendPayOrderEmail`，现在只保留支付成功时的那一处，发货 / 完成路径仍按原逻辑发信。
- **邮箱大小写与空格可绕过查重、造成重复账号**：`normalizeEmail`（去首尾空格 + 转小写）统一用于注册查重与落库、资料修改、Google 登录、订阅者与批量发信、匿名下单建号。此前 ` A@x.com ` 与 `a@x.com` 会落成两个账号，同一邮箱的不同写法也会绕过唯一性判断。
- **注册验证邮件误发给管理员**：`ApiRegister` 在用户未验证时又渲染一次注册模板并 `SendMail(..., nil)`，注册记录里多出一封与用户无关的邮件；现在该分支只返回「请验证邮箱」，发信统一由 `RegisterUser` 完成。
- **未开启短信的站点注册被手机号验证码卡死**：v3.8.5 起带 `phone` 注册会强制校验 `register` 场景短信码，但后台未配置短信渠道时根本发不出码。现在归一化照常执行，仅在渠道已配置时校验验证码；不传手机号的行为不变。
- **半初始化站点与兜底站点的缓存为 nil，调用即 panic**：`Website.Cache` 是 `library.Cache` 接口，原先只有 `InitWebsite` 末尾的 `InitCache()` 才赋值，于是两类站点在运行期必然拿到 nil——① `Initialed=false` 分支（库连不上 / 迁移失败 / 站点停用 / 路径异常）走不到 `InitCache()`；② `CurrentSite` 在注册表为空时兜底的 `createDefaultWebsite`。下游「只判 `w.DB == nil` 就调 `w.Cache.Xxx`」共 54 处，`GetCacheModules` / `GetCacheNavs` / `GetCacheCategories` / `ResolveTemplateFromURL` / `LoadCachedHtml` 等都会直接 panic。现在两个构造点统一用新增的 `library.InitTransientCache()` 填非 nil 占位：它不启动后台 GC（避免兜底站点每次请求新建时累积永不退出的 goroutine），读写语义与内存缓存一致，初始化完成后由 `InitCache()` 整体替换；`GetCacheModules` 仍保留 nil 判空，防御直接 `&Website{}` 拼出的站点。配套 4 条护栏与 3 条反向对照。

### 已知限制

- **HLS（`.m3u8`）在正文里仍用原生 `<video src>`**，Chrome / Firefox 无法直接播放（Safari 可以）；后台任务预览与附件缩略图走 hls.js，正文播放未改造。需要跨浏览器播放请选 MP4。
- **源视频分辨率低于所选的所有清晰度且未勾选 `original` 时任务会失败**，并提示改选原画；封面连续两次生成失败后会放弃封面但继续转码，任务仍记为成功（只是没有封面）。
- **ffmpeg 自动安装仅支持 Linux + root / 免密 sudo**，依赖系统包管理器（apt-get / dnf / yum / apk / pacman / zypper）与软件源可用；安装中断时前端会停止等待，需重新检测。Worker 只在正常服务启动流程（`Serve()`）里运行，离线 CLI / 迁移工具不会处理积压任务。
- **两个新索引没有同版本幂等补建**，见「升级与使用须知」；MySQL 5.7 对列表页 `ORDER BY created_time DESC` 仍会 filesort，新索引解决的是扫描行数与回表，深分页本身仍需游标分页或边缘限流才能根治。
- **GraphQL 上限是硬编码常量**，不提供按站点配置；超出限制的合法查询需要拆成多次请求。

## v3.8.5 `AnQiCMS` `2026-11-19`

### ⚠️ 破坏性变更

- **订单状态流转全面收紧，多处越权路径被堵**：已付款 / 已发货订单不能再调用取消接口，需走退款流程；未付款订单不能再标记完成或申请退款（此前会给没付过钱的订单记佣金 / 加余额 / 退真金白银）；已取消订单不能再生成付款链接。三处状态白名单统一为「可取消 = 待支付、可完成 = 已支付 / 已发货、可退款 = 已支付 / 已发货 / 已完成」，并用条件更新 + `RowsAffected` 做闸门。**依赖越权状态流转的脚本会失败**；重复取消 / 完成 / 退款现在幂等返回，不再重复分账或回补库存。
- **实物订单缺有效收货地址时下单直接失败**：`address_id` 必须存在且属于下单人，内联地址要求姓名 + 电话 + 详细地址；虚拟 / 服务 / 订阅商品、VIP 订单与关闭交易流程的店铺不受此限。此前省略地址、传 `0`、传不存在的 ID 或其他买家的地址都会建单并扣库存。
- **购买数量显式传 0 或负数一律拒绝**：省略 `quantity` 仍按 1 件，但显式 `quantity=0` / 负数现在整单拒绝（此前 `0` 被静默改成 1 件、`-1` 会生成负金额订单、库存反向 +1、`sold_count` 报 `Out of range` 但接口仍返回成功）。结算页使用同一套规则。
- **编辑资料端点不再允许直接修改手机号**：手机号已是登录身份（短信登录按 `(区号, 号码)` 查用户），`POST /api/user/detail` 现在只接受两种写法——原样回传当前号码（值不变）或传空串解绑；传其它号码一律返回保存失败。换绑必须走短信绑定流程 `POST /api/sms/phone/bind`（旧号 + 新号双验证码），否则登录用户可以把手机号改成别人尚未注册的号码，号码真实主人日后走短信登录会登进攻击者的账号。**依赖「在资料页直接改手机号」的前端/脚本需要改为调用绑定接口。**

### ⚠️ 升级与使用须知

- **升级期间站点初始化改为后台异步，启动初期会短暂返回 503**：服务先监听端口，站点迁移在后台执行，未就绪的请求统一返回 `503 + Retry-After`，`GET /__startup` 是唯一放行的探活端点（四态 idle / running / ready / failed）。部署脚本的健康检查需识别 `Retry-After`，不要因启动初期的 503 判定失败重启。
- **多站点升级按并发闸门执行，可通过环境变量调节**：统一迁移入口 `MigrateSiteSchema`（默认并发 2，`ANQI_MIGRATE_CONCURRENCY` 可调，空转 ALTER 兜底），站点 1 先串行、父子站点等待父站完成。新增离线迁移参数 `-migrate-only` / `-dry-run` / `-sites` / `-from` / `-limit` / `-concurrency`，便于大批量站点预检。数据库连接 DSN 必须带 `timeout=10s`。
- **分词词典改为全进程共享**：此前每个站点各自加载官方词典（约 5.3MB / 350700 词，单次加载 0.7s、约 +124MB 内存），多站点部署会线性放大内存；现在全站唯一 `segmenter.Shared()`（`sync.Once`，可能返回 nil，调用方需判空）。运行时不再调用 `sego.Close()`。
- **站点挂了 CDN / 反向代理的，必须配置 `trusted_proxies`（否则 IP 限额形同全站共享）**：短信设置新增 `trusted_proxies`（可信回源网段数组，IP 或 CIDR）。CDN 回源时源站看到的 TCP 对端只能是 CDN 节点，真实客户端地址只能靠 `X-Forwarded-For` 传递；不登记回源网段时系统一律按 TCP 对端计限额，于是**全站用户共用一个 IP 桶**——每小时 10 次 / 每天 30 次的额度被少数人用完后，全站都发不出验证码。请填入 CDN 的官方回源段（Cloudflare 用其公布的 IPv4/IPv6 回源列表，阿里云/腾讯云 CDN 用控制台给出的回源 IP 段），直连公网的站点留空即可（留空 = 不信任任何代理，这是默认也是最安全的一档）。配置方式：后台 **「插件 → 短信 → 基础设置 → 反向代理 / CDN」** 的「可信代理网段」输入框（输入 IP 或 CIDR 后回车，支持整段粘贴），也可通过 MCP `channel_sms` 的 `setting_save` 传 `values.trusted_proxies`，或直接写 `settings` 表里 `sms` 键的 JSON。保存后立即生效，无需重启。（**后续版本已迁至「内容安全设置 → 可信代理网段」**，旧位置的配置会自动迁移；且留空不再忽略转发头，而是保持原有行为并打警告日志，详见文首「未发布」说明。）
- **`CDN → 本机 nginx → 源站` 这种两层架构要额外处理（否则仍会按 CDN 节点计限额）**：此时应用看到的 TCP 对端是 `127.0.0.1`（天然可信），但 nginx 默认的 `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for` 追加的是它自己看到的 `$remote_addr`——也就是 **CDN 回源节点**，于是系统取到的仍是 CDN 节点。两条修正路径，任选一条：
  1. **（推荐）让 nginx 先归一化**：用 `ngx_http_realip_module` 把 `$remote_addr` 改写成真实客户端，之后 `$proxy_add_x_forwarded_for` 的最右一项就是真实地址，应用层不需要配 `trusted_proxies`：
     ```nginx
     # 段请换成 CDN 官方回源列表；Cloudflare 用 CF-Connecting-IP，阿里云/腾讯云 CDN 用 X-Forwarded-For
     set_real_ip_from 173.245.48.0/20;
     set_real_ip_from 103.21.244.0/22;
     real_ip_header CF-Connecting-IP;
     real_ip_recursive on;

     location / {
         proxy_set_header X-Real-IP $remote_addr;
         proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
         proxy_pass http://127.0.0.1:8001;
     }
     ```
  2. **不改 nginx，把 CDN 回源段填进 `trusted_proxies`**：应用层从右往左剥离时会跳过 CDN 节点，落到真实客户端。
  **安全前提**：源站必须只允许 CDN 回源段访问（安全组 / 防火墙白名单）。若客户端能绕过 CDN 直连 nginx，它就能自己伪造 `X-Forwarded-For`，第 1 条会失效。判断当前属于哪种情况：看服务端告警日志里有没有「X-Forwarded-For 里有多跳未登记的代理」。
- **短信登录自动创建的账号，用户名是随机串，不能用用户名登录**：手机号首次验证码登录会在 `RegisterUser` 里自动建号，`user_name` 用 `crypto/rand` 生成 12 位随机字母数字（不取手机号，避免号码在部分模板里被当作昵称公开显示），密码是 32 位随机串、用户不可知。这类账号只能用「手机号 + 验证码」登录；需要常规用户名时，到前台资料页补全即可。
- **`DefaultMenuGroups` 只在首次安装／重建菜单时写库，已运行站点需触发菜单重新同步**：后台菜单结构由代码常量给出，但管理员分组的权限集合（`admin_groups.setting.permissions`）是建站时写进库的，升级不会自动追加新路径 `/plugin/channel/sms`。而短信四个端点挂在严格鉴权 `AdminPermissionRequired` 上——URI 映射不到菜单时一律拒绝。**未重新同步的站点上，只有 `id=1` 的超级管理员能进短信配置页**，其余分组会直接 403（表现为「新页面进不去」）。到「管理员 → 分组」重新勾选一次并保存即可。
- **手机号查重依赖 REPEATABLE READ**：同一号码并发注册靠「事务内先按 `(区号, 号码)` 查重、查不到才插入」保证唯一（`createUserWithPhoneGuard`），该保证只在 REPEATABLE READ 下成立。**上线前必须核对生产库 `SELECT @@transaction_isolation`**：若返回 READ COMMITTED，两个并发请求都可能查不到对方未提交的行，最终落下两条同号用户记录，本版本不提供该场景的兜底。开发库实测为 `REPEATABLE-READ`（MariaDB 11.7.2），**生产库的隔离级别未验证**。
- **默认前台模板 `template/default/login.html` 没有手机号登录入口**：该文件目前只有一个 Google 登录链接，没有手机号 + 验证码表单。后端接口已就绪（`POST /api/sms/send` 发码，`POST /api/login` 传 `phone_country` / `phone` / `code` 走短信登录），**站长需自行修改模板**接入，系统不会自动改模板。
- **短信表与列会在启动时自动补齐**：`ensureSmsSchema` 每次初始化都幂等执行（不依赖版本号），会自动创建 `sms_codes` / `sms_logs` 并补 `users.phone_country`；`ensureSmsLogTemplateColumn` 会把 `sms_logs.template_id` 从 64 / 500 幂等加宽到 2000。**无需手工迁移**。
- **存量用户号的区号一律回填 `86`**：加 `phone_country` 列时，库里已有的非空号码全部回填 `86`（中国区号）。**若库里已有国际号码，站长需自行订正区号**，否则这些账号会按国内通道解析、收不到国际短信。回填只发生在加列那一次，后续新增号码按注册时传入的区号写入。

### ✨ 新增功能

- **多站点迁移与启动架构改造**：106 站点升级事故后的架构改造——启动闸门 + 后台并行迁移 + 状态探活端点（见升级须知）；统一迁移入口 `MigrateSiteSchema`（并发闸门 + 空转 ALTER 兜底）、有序站点列表按 id 排序、同容量并行初始化；新增离线迁移工具（`-migrate-only` / `-dry-run` / `-sites` / `-from` / `-limit` / `-concurrency`），可在正式升级前预检。配套护栏测试 20+（迁移 / 启动闸门 / 词典单例 / 金额 / 查询 / 渲染等），全部含反向对照。
- **前台路由全面支持 HEAD 请求**：此前 iris 对未注册方法直接返回 404，导致探活与 CDN 回源拿不到页面响应头。首页、列表、详情、留言、登录、注册等前台路由改为 `HandleMany("GET HEAD", ...)` 注册，HEAD 与 GET 返回一致的 `Content-Length`，可直接用于探活。
- **仪表盘首页引导按站点模式分流**：普通内容模式此前误用商城版引导，出现 `/setting/pay`、`/order/shipping` 等隐藏不可达链接。新建 `components/guide.tsx` 按 `shopMode` 分流普通版 / 商城版两份引导，普通版链接换成当前有效路由（发布入口统一走 `contentEditPath()`），12 个静态链接全部命中路由表校验。
- **短信渠道：三家厂商、两个区域**：阿里云（国内 / 国际）、腾讯云（国内 / 国际）、Twilio（仅国际，`+86` 会被明确拒绝而不是发出去再失败）。同一时刻只有一家厂商生效，厂商对象之间互不干扰；区域解析按区号自动选择国内或国际 profile，缺凭据 / 缺签名 / 缺场景模板分别给出可翻译的具体原因，未开启的场景一律拒发（`test` 场景例外，复用 `login` 模板，但流水里仍记为 `test`，不会污染登录场景统计）。
- **验证码只存摘要，防刷分五层**：验证码用 `HMAC-SHA256(站点 TokenSecret, code)` 存 64 位 hex 摘要，不存明文、不进日志、不进接口响应，校验通过即一次性消费（`consumed_at`），过期时间独立记录。五层防刷：① IP 双窗口（小时 + 日，`RateLimiter` 单例按 `(站点, 限额)` 分桶，与邮箱枚举探测预算完全隔离，不互相吃额度）；② 号码日限（跨场景合计，读 `sms_logs` 当日起点，不是进程内计数，多实例部署仍有效）；③ 重发间隔；④ 单码验证错误上限（超限锁定，需重新获取）；⑤ 场景白名单。
- **两张新表**：`sms_codes`（验证码状态机：摘要、尝试次数、上限、过期、消费时间、厂商 / 区域 / 流水号）与 `sms_logs`（发送流水：号码、场景、厂商、模板、签名、平台流水号、状态、错误码 / 错误片段、耗时、IP、用户）。两表都按 `site_id` 做多站点隔离，流水列表恒带站点基底，六个筛选只能叠加、不能绕过。
- **后台配置页与发送记录**：四个端点——`GET /plugin/sms/setting`、`POST /plugin/sms/setting`、`POST /plugin/sms/test`、`GET /plugin/sms/logs`。设置页六个 tab（基础设置 / 阿里云 / 腾讯云 / Twilio / 发送测试 / 发送记录），配置类 tab 共用一个表单实例且切 tab 不卸载，保存时取全量值；12 个凭据字段读回一律是 `********`，原样写回表示「未改动」，不会把掩码写进库。日志页按场景、厂商、状态、号码、起止时间筛选。基础设置里另有「可信代理网段」（`trusted_proxies`，见升级须知）：标签式录入，支持粘贴多行，格式与 `/0` 在提交前就会拦下——后端对非法项是静默跳过的，不在前端拦会让这类错误变成「限额莫名失效」。
- **MCP 新增 `channel_sms` 意图**（四个 action：`setting_get` / `setting_save` / `test` / `logs`）：**默认关闭**，需在 MCP 设置里显式暴露——短信配置含三家厂商凭据，且 `test` 会对任意号码真实付费发送。意图描述里写清三件事：`setting_save` 是深合并（顶层与嵌套对象都只覆盖出现的叶子，未出现的键保留；`templates` / `texts` 这类数组/映射字段一旦出现就整段替换，`null` 会清空 map）、读回的 `********` 表示未改动可原样写回、同一时刻只有一家厂商生效且 Twilio 不支持 `+86`。
- **前台三条链路**：① 短信登录，未注册号码自动建号（验证码校验在建号之前，错码不会触发注册）；② 短信找回密码（`POST /api/sms/password/reset`），重置成功后用新密码走既有密码登录；③ 登录态下换绑手机号（`POST /api/sms/phone/bind`，新旧号码各验证一次、同一事务内完成）。密码注册时若填了手机号，会先做格式化校验并回填规范化后的区号 / 号码，伪造区号在入口就被拒。
- **`sms_logs.template_id` 列宽 2000**：Twilio 的这一槽承载的是**整段未渲染文案**（含 `{{code}}` 占位符），其 `Body` 上限是 1600 字符；`varchar(64)` 乃至 `varchar(500)` 都会让接近上限的模板在落库时直接报 `1406 Data too long`，整条发码链路失败。新库按 2000 建列；老库（64 或 500）由启动时的 `ensureSmsLogTemplateColumn` 依 `information_schema` 判定宽度幂等加宽（只 `MODIFY COLUMN`，失败只记日志、不 panic、不删列）。
- **文本列表自定义字段（`texts`）的每个条目可以有自己的类型**：`config.CustomFieldTexts` 新增 `type`，取值与 `CustomField.type` 对齐（`text|number|textarea|radio|checkbox|select|image|images|file|date|time|datetime|color`），由类型决定该条目的**处理、校验与展示**——`number` 归一成规范数字写法、`date/time/datetime` 归一成固定格式、`color` 归一成小写 `#rrggbb`、`image/file` 走存储路径与访问 URL 的双向替换、`images`（组图）用 `values` 承载多张图并逐个替换 URL、`radio/select/checkbox` 按字段配置里「一行一个」的选项校验并多值展示。读写逻辑收敛到 `provider/customFieldTexts.go`（`ParseCustomFieldTexts` / `FormatCustomFieldTexts` / `ValidateCustomFieldTexts` / `StringifyCustomFieldTexts`），后端 10 处读写点全部改走这套函数，不再各页复制一份解析。**历史数据完全兼容**：没有 `type` 的条目按纯文本处理，回写时也不会新增 `type` 字段。

### ⚡ 功能优化

- **下单链路金额与实例取值加固**：余额支付在生成支付单处加金额闸门拦截非正数，堵住负数扣款变加钱；`archive_products` 回调改为按当前站点实例取值，避免多站点并发时复用到旧的 `ShopMode`。
- **Sitemap 的 hreflang 不再被后续条目覆写**：`AddLoc` 此前直接保存传入的 `alternates` 切片头，而构建方为省分配用 `alternates[:0]` 复位后复用底层数组，导致同一份 sitemap 里所有 URL 的 hreflang 都变成最后一条的地址（大量文章指向同一个英文地址）。现在 `AddLoc` 内先复制再保存，空入参仍返回 nil 以免 `omitempty` 失效。
- **短信错误出口统一为「可翻译文案 + 内部错误只进日志」**：前台与后台各自一个出口函数，判定顺序一致——先看 `*WaitError` / `*AttemptsError` 两个类型，再按 `errors.Is` 匹配短信哨兵，然后用「`TplTr(原文) != 原文`」判定它是不是一个真实语言键（白名单由字典自己维护，不再手抄，避免漏键后吞掉业务提示），其余（JSON 解析失败、数据库错误等）一律归约为「短信发送失败」并在服务端留一行原始错误。含 `%` 的错误串在字典判定之前短路归约——`TplTr` 的 `fmt.Sprintf` 兜底会把 `%` 改写成 `%!c(...)`，不短路会把解析器原文当成「可翻译键」放出门。
- **后台发送记录的筛选参数显式校验**：`status` 只接受 `""` / `0` / `1` / `-1`（用「是否出现」区分未传与传 0），`start_time` / `end_time` 只接受空或正整数秒且 `start <= end`，非法一律回「请求参数格式不正确」。此前非法值会被静默当成「未传」，把结果集放大成整表。
- **凭据掩码与哨兵回写**：`auth_token` / `account_sid` / `api_key_sid` 三个精确名加入掩码表，后缀补 `_auth_token`；刻意**不加**宽泛的 `_token`——那会把 `url_token` / `link_token` 这类非凭据的 URL 别名也打成掩码，读回再写回会直接把链接写坏。`api_key_secret` 由既有 `_secret` 后缀覆盖，并单独断言锁住「不要为它加宽后缀」。
- **新增 17 条短信文案，只覆盖三语**：zh-CN / zh-TW / en-US 各 17 条 `Sms*` 键（服务未启用、场景未开、号码非法、区域不支持、凭据 / 签名 / 模板缺失 / 模板缺占位符、IP 限流、号码日限、重发过快、码不存在 / 过期 / 错误 / 锁定、发送失败、参数非法等），并补 `UserNotActive`（账号未激活或已禁用）。`UserNotActive` 是既有缺陷：密码登录与短信登录都在用它，但此前 9 个语言包里一条都没有，前台会直接吐键名。
- **阿里云 endpoint 入站归一化**：站长按最常见填法写 `https://dysmsapi.aliyuncs.com`，而适配器裸拼 `https://` + endpoint，拼出 `https://https//…` 的畸形 URL，要到发请求才炸（被当成平台抖动、可重试）。现在保存时与解析时各归一化一次（剥 scheme、剥尾斜杠、剥空白，**不剥路径**），库里既有的脏值也会被解析侧的防御性归一化覆盖。
- **Twilio 文案必须含验证码占位符**：Twilio 没有模板 ID，短信正文就是站长自己写的那段文案。原文案漏写 `{{code}}` 时，系统会发出**一条不含验证码的普通短信**并记「发送成功」（用户收短信却收不到码）。现在缺占位符的场景在发送前就被拒（明确回「该场景的短信模板缺少验证码占位符」）。

### 🐛 问题修复

- **PayPal 付款通知一律 404、退款通知定位不到支付单**：客户实测真实付款通知验签路径写错（用了 PayPal 不存在的 `/v1/notify-webhook/verify-webhook-signature`），一律 404；退款事件 `PAYMENT.CAPTURE.REFUNDED` 的 `resource` 是 refund 对象，ID 既不是订单 ID 也不是 capture ID，三种查法全部落空，报 `record not found` 并被无限重试。现在验签路径改为官方 `/v1/notifications/verify-webhook-signature`，定位顺序追加「`links[rel=up]` 里的 capture ID」与「按退款单 `terrace_id` 反查订单」，退款金额取 `refund.amount.total`，退款单号回写 `terrace_id` 供回查。
- **重复取消同一订单会重复回补库存**：客户实测库存 98、下单 2 件变 96、首次取消回到 98、再次取消变成 100，接口每次都返回成功。根因是取消动作无条件改状态、无条件回补库存且两者不在同一事务。现在用状态条件更新（仅待支付 / 已支付 / 已发货 / 退款中可取消）做闸门，只有真正把订单推到「已取消」的那次才回补，且状态更新与库存回补同一事务；已取消幂等返回，已完成 / 已退款拒绝取消。顺带修付款成功回调的空指针：`GetOrderAddressById(0)` 返回 `(nil, nil)`，旧代码只判 err 就解引用，会在用户不存在 / 已删除时 panic 成 500、被 PayPal 无限重投。
- **0 与负数购买数量能下单并反向加库存**：`quantity=0` 被静默改成 1 件、`quantity=-1` 生成负金额订单、明细数量 -1、库存反向 +1、数据库报 `sold_count` 越界但接口仍返回成功。现在请求结构自定义反序列化区分「未传」与「显式传 0」（`QuantityProvided`），算金额 / 写明细 / 扣库存前统一校验，显式 ≤0 整单拒绝，多商品任一非法即拒；库存与销量的 `UpdateColumn(s)` 逐条检查 Error 并回滚，扣减记录 / 优惠券核销 / 报价单回写改走下单事务，并加 AST 护栏防止再写裸调用。
- **订单状态机存在五类越权流转**：已取消订单仍能生成付款链接（且重复调用会让一笔 payment 对应多个 PayPal 订单）、已付款 / 已发货订单可直接取消（只回补库存不退款）、未付款订单可标记完成 / 申请退款（凭空造钱）、实物订单接受缺失 / 无效 / 他人地址。现在状态白名单集中成三个变量并用条件更新 + `RowsAffected` 做闸门，完成的分账与状态更新放进同一事务；生成付款链接增加归属与状态校验，旧单可复用 PayPal 订单的 approve 链接；下单在扣库存前校验地址，运费按内联 + 已有地址合并计算。
- **已付款未发货的实物订单可以提前确认收货**：旧完成白名单把「已支付」也算可完成，未发货就确认收货并把待发货订单显示成已完成、提前给卖家结算。现在实物订单完成闸门收窄为「仅已发货」，虚拟 / 服务 / 订阅商品与关闭交易流程的店铺仍可付款即完成（支付回调走这条）。另修结账页同时提交 `address_id` 与地址对象时报「收件地址不正确」：地址判定改为「已有地址优先」，`SaveOrderAddress` 补存 `province_code` / `country_code`（此前按区域代码配置的运费规则永远匹配不上）；下单前先补齐商品 `url_token`，避免生成 url_token 的非事务连接打断下单事务报 errno 1020。
- **半初始化站点的详情接口与模板路径 panic 成 500**：`InitWebsite` 先注册站点再初始化设置，设置初始化在数据库连不上时直接返回，注册表里留下 `System == nil` 的半初始化站点；列表接口已判空，但详情接口 `GetDBWebsiteInfo` 仍裸取 `System.*`、`GetTemplateDir` 在 `System == nil` 时 panic（备份 / 模板 / 缓存清理的调用方多无 recover）。现在详情与列表共用同一个响应构造函数并统一判空，站点初始化失败补错误日志，造一条连不上库的站点实测旧代码 500、新代码 200。
- **短信表 `phone_country` 列定义在新装与升级两条路径不一致**：补列写 `varchar(10) DEFAULT ''`，而模型 tag 是 `varchar(8) DEFAULT '86'`，导致按列类型 / 默认值判定的逻辑二义。现统一到 `varchar(8) NOT NULL DEFAULT '86'`（空串与 `'86'` 业务等价，均归一成中国区号）。
- **llms.txt 构建进度永远显示 `undefined / undefined (undefined%)`**：两个原因叠加——① 构建状态原先挂在 `Website.llmsBuildStatus` 字段上，而后台 handler 拿到的是 `CurrentSubSite` 返回的**请求副本**，副本里 `w.llmsBuildStatus = &LLMsBuildStatus{}` 只改副本自身，主实例始终是 nil，于是 `GET /plugin/llms/status` 永远返回「没有进行中的构建」标记 `{finished:true,building:false}`（不含 `percent/current/total`）；② 前端把该标记直接当进度对象塞进 `Progress`，且三个停止条件都不成立，于是「undefined」常驻 + 每秒轮询不止。现在构建状态改存按站点 id 的包级表（不经副本），状态读写加锁并对外只给快照副本；前端只在 `percent` 是数字时才渲染计数，并用 `finished/building/status` 判断停止轮询。同时 `POST /plugin/llms/build` 改为**异步**触发（同步占位 `status=1` 后立即返回），进度条才真正能看到 1%→100%：原先同步执行，响应回来时构建早已结束。后台 goroutine 自带 `recover`，构建过程中的 panic 落成 `status=-1` + 原因（不再有机会打挂进程或永远卡在「进行中」）。
- **llms.txt 进度分母不准（写完才 15%）**：分母原先是「全站文章数」（`GetExplainCount` 估算），而循环里每个分类最多只写 `max_post_per_type` 篇、还有页面/模块/分类排除，实测 521 个条目对 3494 的分母，进度条走到十几%就直接跳 100%。现在先按同一份清单（`llmsBuildJobs`，排除项只在这里过滤一次）算总条目，再用一条 `GROUP BY category_id` 的分组查询按 `limit` 截断累加，分母等于实际写入条数（实测 521/521）。生成结果逐字节不变（`llms.txt` / `llms-full.txt` sha256 与改动前一致）。
- **前台页面响应头没有 `Content-Length`（全部走 `Transfer-Encoding: chunked`）**：两条原因叠加——① 页面为了写 HTML 缓存先 `ctx.Recorder()`，而 iris 的 `ResponseRecorder.FlushResponse` 是「先 `WriteHeader` 再写 body」，响应头一旦发出 net/http 就无法再按长度回填；② body 普遍 10k~25k，超过 net/http 的 2048 字节缓冲阈值，即使不录制也会自动转 chunked。现在前台渲染统一走 `controller.renderView`（按已录制的 body 长度回填）、缓存命中走 `controller.writeCachedHTML`（按文件长度回填），覆盖首页 / 列表 / 详情 / 单页 / 标签 / 城市站 / 搜索 / 留言 / 登录注册 / 会员 / 订单 / 404 / 500 / 闭站页。实测 `/manual-other/3669.html` 从 chunked 变为 `Content-Length: 24655`，body 逐字节不变；HEAD 请求同样带上长度（探活与 CDN 回源可直接取）。
- **列表页静态缓存除第一页外一页都不生成、手机端第一页存成末页内容**：后台缓存构建把请求 ctx 带进 goroutine，handler 返回后请求 context 被 cancel，模板引擎首行检查到就返回、一个字都不渲染；分页数靠渲染副作用得到于是恒为 0，分页循环整段跳过，错误还被吞掉（零日志）。现在克隆 context 后用 `context.WithoutCancel` 重置并换 buffer writer，module / category / place / tagIndex / tag 五处全部替换，渲染错误写日志不再吞。另一个 bug 是分页链接是函数级变量、被 PC 循环改写成末页，mobile 分支第一页因此缓存了末页内容——四处带分页列表在循环前固存 `firstLink`。实测站点 26：修复前 mobile 缓存 25 个文件、news 与 zixun 第一页缺失，修复后 27 个且分页顺序与 PC 一致。
- **登录用户可免验证码直接改手机号（安全问题）**：`POST /api/user/detail` 原先允许登录用户把手机号直写成任意未被占用的号码；该号码的真实主人日后走短信登录时，验证码发到他自己手机上却会登进攻击者的账号，号码的注册也被攻击者永久占用。现在编辑资料只接受原样回传或空串解绑，换绑必须走双验证码绑定流程。
- **匿名下单的号码未归一化导致重复账号**：匿名下单建号时直接使用提交的原始号码，格式字符、区号前导 `+` / `00` 的差异会让同一个号码创建出多个用户。现在与短信链路共用 `sms.NormalizePhone` 归一化，查重与建号同口径；非法号码不落库。
- **并发发码大面积 1213 死锁**：同一号码并发发码时，「事务内查重 + `FOR UPDATE` + 插入」会互相等锁，实测 8 并发只有 1 个成功、其余 7 个报 `Error 1213`。发码事务改为有界重试（1213 / 1205 / 1020，退避 20ms / 60ms + 抖动，整段事务重跑并清零跨事务变量）；`createUserWithPhoneGuard` 同样接入。
- **短信 IP 限额既不可伪造、也不会在 CDN 下全站共用一个桶**：旧实现直接用 `ctx.RemoteAddr()`，而它启用了 `iris.WithRemoteAddrHeader`、优先采信 `X-Real-IP`，直连公网时客户端自带一个头就能换一个「IP」继续发码。现在 `provider.SmsClientIP` 按「对端是否可信」分两支：对端落在**可信代理网段**（新增配置 `trusted_proxies`，IP 或 CIDR）或是环回/私有地址时，才从 `X-Forwarded-For` **最右往左**剥离、取第一个既不可信也不私有的地址；对端是公网且未登记时，忽略一切转发头、直接用 TCP 对端。**只按「公网对端就忽略头」是不够的**：站点挂 CDN 后对端永远是 CDN 回源节点，那样会把全站用户算成同一个 IP，额度被少数人吃光后全站发不出码——所以必须能配置可信回源网段。未登记 `trusted_proxies` 而请求又带了指向别处的转发头时，服务端每小时打一条告警日志提示补配置。
- **后台错误出口判据被 OEM 品牌替换污染**：后台短信端点原先用 `Tr(原文) != 原文` 判断「是否可翻译文案」，OEM 的 `Brandize` 会改写不存在的键，导致普通错误被误判成可翻译文案。现在前后台统一 `provider.SmsBusinessMessage`（固定 `TplTr`）。
- **密码重置落库失败被误报为「短信发送失败」**：`EncryptPassword` / `DB.Save` 失败时错误被短信错误出口归约成发送失败，掩盖了真正的根因。现在这两步失败回「保存失败」。
- **旧站升级不建短信表 / 列**：`AutoMigrateDB` 只在版本变化时执行，跑过 3.8.4 的站点升级后不会建 `sms_codes` / `sms_logs`，也不会补 `users.phone_country`（发码报 1146、注册报 1054）。现在 `InitModelData` 每次启动都幂等执行 `ensureSmsSchema`。
- **MCP 掩码原样写回不再报错**：短信 / 发信这类端点的 GET 自己就会脱敏，回查到的现值也是 `********`；旧逻辑把它当成「拿不到现值」直接报错，导致「读全量 → 改一个 → 整包写回」的标准流程必然失败。现在现值为掩码时从参数中删除该键（等价于未改动），键被删空的子对象一并删除；只有现值缺失或为空串才继续拒绝。
- **GCP 服务账号 JSON 等凭据纳入掩码**：`google_credentials_json`（内含 `private_key`）、`recaptcha_private_key`、`refresh_token` 此前不在 MCP 出口掩码名单里，`siteops_maintain` 的 `cache_get` / `storage_get` 可原样读出含私钥的完整 JSON。三者已按精确字段名加入，未加宽泛的 `_token` 后缀（`url_token` / `link_token` 是非凭据 URL 别名，掩码后写回会毁链接）。
- **Twilio 长文案发码必然失败**：`sms_logs.template_id` 原为 `varchar(64)`，而 Twilio 分支存的是含 `{{code}}` 的整段模板文本，严格模式（`STRICT_TRANS_TABLES`）下超长直接 `DataError (1406)`，`SendSmsCode` 事务回滚、用户收不到码；该错误文本还会被错误出口原样回显。列宽加宽到 2000（覆盖 Twilio 的 1600 字符上限）并补老库幂等加宽逻辑，同时补「103 字符文案发码成功且回读逐字相等」与「1200 字符落库成功」的真库回归。
- **短信发送链路的 `ReadJSON` 失败不再回显解析器原文**：后台测试端点与日志端点的解析失败统一走短信错误出口，回「请求参数格式不正确」而不是 `json: cannot unmarshal ...`；原始错误只写服务端日志。配置保存端点的五个失败分支同样收口（解析失败回「请求参数格式不正确」、落库失败回「保存失败」）。
- **网络错误不再把整条 URL 写进发送流水**：平台请求失败时 Go 的 `*url.Error` 文本里含完整 URL——阿里云的**验证码就在 query 的 `TemplateParam` 里**、Twilio 的 `AccountSid` 在路径里。这段文本会随 `sms_logs.err_msg` 落库（200 字节截断救不了：验证码正好落在窗口内）。现在三家适配器只保留内层原因（DNS 失败、超时、连接被拒），URL 与凭据一律不出现在错误文本里。
- **导入第三方模板包不再覆盖本站短信凭据**：模板包「恢复数据」路径对设置行做 `OnConflict{UpdateAll:true}` 写入，此前只排除了存储与导入 API 三个键，短信配置没排——第三方包只要带一条 `sms` 行，就会把本站的 AK/SK/签名/场景模板整体覆盖（把站长的验证码引到别人的账号）。现在导入侧与导出侧对称跳过 `sms` 设置键。

### 已知限制

- **换绑组合路径下，`SceneBindNew` 的错误次数会随外层事务回滚**：换绑在同一个事务里消费 `bind_old` 码、校验 `bind_new` 码、改手机号，为保住两个码 `consumed_at` 的原子性，`bind_new` 的 `attempts++` 仍在外层事务内，失败回滚时计数不落库。即攻击者拿不到「锁定计数累加」这层保护，但该路径需要登录态 + 一个有效的 `bind_old` 码，且每次失败都要先真发一条短信，爆破无收益。**这是有意的原子性权衡，不是已解决。**
- **`POST /api/sms/password/reset` 未挂 `AccountProbeGuard`**：它对「号码未注册」与「验证码错误」返回同一文案，本身不构成枚举 oracle；发码侧 `POST /api/sms/send` 另有 IP 双窗口与号码日限。该端点与三个邮箱探针共用预算会互相污染，故不挂守卫，最终审查可复议。
- **短信相关文案仅覆盖 zh-CN / zh-TW / en-US 三语**：其余 6 个语言包（ja-JP / ru-RU / pt-BR / id-ID / fa-IR / bn-BD）没有这 17 条 `Sms*` 键，按项目既有缺键行为回落到默认文案。
- **并发同号注册 / 发码的 1213 死锁已有界重试，但重试耗尽后仍返回原始错误**：同一号码并发时 InnoDB 间隙锁会互等；现在发码事务与 `createUserWithPhoneGuard` 都走 `smsRunTxWithRetry`（1213 / 1205 / 1020，20ms / 60ms + 抖动，整段重跑），实测 8 并发从 1/8 成功提升到 8/8。重试是**有界**的：耗尽后失败方拿到的仍是 `Error 1213` 原文，而不是「该手机号已注册」这类友好文案。
- **并发同号发码时，日限 / 重发间隔是事务内快照读**：同一号码的多笔并发请求在各自事务里读到的「当日已发条数 / 上次发送时间」可能是同一份快照，极端并发下会超发。超发量级为并发数，且仍受 IP 与号码两层限额约束；本版本不引入串行化锁。**这是已知限制，不是已解决。**
- **`UserNotActive` 等少数文案仍只覆盖 zh-CN / zh-TW / en-US 三语**：其余 6 个语言包缺失时按项目既有缺键行为回落到默认文案。补齐需要同步 9 个语言包，另批处理。
- **不支持 PROXY protocol**：iris 的 listener 不解析 PROXY protocol，只能靠 HTTP 头传递真实地址。若 CDN/负载均衡只提供 PROXY protocol（不开 `X-Forwarded-For`），IP 限额只能按回源节点计，需在前面再套一层支持它的反代（如 nginx `proxy_protocol`）。
- **`trusted_proxies` 配得过宽等于回到「可伪造」**：填 `0.0.0.0/0` 或公网大网段会让任意来源都被当成可信代理，客户端自己塞 `X-Forwarded-For` 即可绕限。只填 CDN / 反代的**真实回源出口**。前端表单会拦下格式非法的项（与 Go `netip` 同口径：拒绝前导零、`/33`、非法 IPv6）与 `/0`，但**后端不做白名单校验**——通过 MCP `setting_save` 或直接改库写入的非法项会被静默跳过（不报错、不落日志），写入过宽网段也照样生效。
- **`template_id` 超过 2000 字符仍会失败**：2000 是上限而非无上限；不过它已大于 Twilio 的 1600 字符 `Body` 限制，实践中不可达。
- **端到端覆盖是「provider 层端到端 + handler 结构护栏」，handler 本身没有行为级覆盖**：`provider` 不能 import `controller`，`manageController` 的测试又不连库，这是既有架构约束。四条完整旅程（登录 / 换绑 / 找回 / 场景交叉重放）都在 provider 层用假 sender 跑真库；handler 层只有源码结构护栏与纯函数表驱动。**不要据此认为 handler 已被行为测试覆盖。**
- **`sms_logs.template_id` 对 Twilio 存的是未渲染模板文本**：该列对阿里云 / 腾讯云是模板 ID，对 Twilio 是含 `{{code}}` 的文案原文。展示时不得把它当作「已渲染正文」，它也不含验证码明文（占位符保持原样）。
- **以下四项未能验证，不得视为已通过**：① 真实平台发送成功（没有可用凭据，端到端全部使用假 sender，不触网）；② 模板审核通过率（三家厂商的模板都由站长自行申请）；③ 国际号码到达率；④ 生产库事务隔离级别（仅开发库实测为 REPEATABLE-READ）。

## v3.8.1 `AnQiCMS` `2026-11-10`

### ⚠️ 破坏性变更

- **`archives` / `archive_drafts` 删除 29 个历史列**。两类列：① 23 个商城专用列（`brand` `video_url` `need_logistics` `is_free_shipping` `sold_count` `review_count` `average_score` `option_type` `weight` `weight_unit` `length` `width` `height` `volume` `length_unit` `allow_oversold` `order_fields` `min_quantity` `max_quantity` `step_quantity` `product_type` `origin_price` `cost_price`）；② 6 个全仓零引用的死列（`deleted_time` `logo` `sku_type` `rating_count` `is_wholesale` `has_order_fields`）。`price` 与 `stock` 保留在主表——`stock` 有一整套原子表达式写（下单扣减、退单回补、SKU 汇总重算），拆表就无法用一条 UPDATE 完成；`price` 同时承担商品售价与付费阅读门槛两种含义。
- **商品属性迁到 `archive_products` 侧表**：`archive_id` 为主键，与正式稿/草稿共用同一套 ID，发布或撤回只在主表之间搬行，侧表不用跟着搬。只给"配过属性"的商品建行，文章不留空记录。读取由 GORM 的 `Query().After` 回调一次 IN 查询批量补全，写入由 `Archive.AfterSave` 落侧表，`Archive` 结构体上的字段名与 json tag 全部保留，前端与模板契约不变。
- **升级顺序有硬约束**：先回填、再删列；回填失败则不删列（标记不写，下次启动重试）。同一次启动完成，不需要分版本灰度。
- **依赖旧列的裸 SQL 会失效**：`WHERE product_type = ?` 这类条件已改为 `LEFT JOIN archive_products` + `IFNULL(...,1)`（保住"普通商品没有侧表行"的情况）。若自行开发过插件直查这些列，需一并调整。
- **附件上传改为扩展名白名单，默认拒绝**：白名单含图片、视频、音频、文档、压缩包与字体（`.ttf` 是标题配图的硬依赖），`.psd` `.ai` `.apk` 等此前能上传的后缀现在会被拒。判定统一走 `normalizeExt`（去空格、转小写、补前导点），`.PHP5`、`php5`、`"php5 "` 按同一规则拒绝。受影响的入口是附件上传、模板设计导入、水印与标题图插件；需要额外后缀请按需补表。详见「安全修复」。
- **用户组「可投稿栏目」升级后为空，即升级后不能投稿**：授权为空一律 fail closed，没有「空即全部」的兜底，父子栏目也不继承。「全选」由前端勾满所有节点表达。此前能投稿的用户升级后会立即收到权限错误，需在「用户组 → 可投稿栏目」重新勾选后才能继续投稿。
- **商城功能默认关闭**：`system.shop_mode` 默认 `0`（普通内容模式），38 条商城前台路由在该模式下统一返回 404，后台仍可管理商城数据（仅菜单隐藏）。要在内容站上开启商城，需在系统设置里切换模式并保存。

### ✨ 新增功能

- **商城能力整体并入主干**：新增 24 个数据模型（SKU、购物车、愿望清单、优惠券、营销活动、批发规则、订单服务、物流运费、询盘沟通订单、商品同步、积分、汇率等，11 个 model 文件 / 13 个 provider 文件 / 12 个 controller 文件）。订单结算补上优惠券、运费、会员价、活动价、分销、发票与物流追踪；配套多币种、Google Places、Google Merchant 商品同步、Brevo 邮件服务商、15 套商城邮件模板（订单/发货/完成/退款/发票/弃单召回/沟通订单等）与一套商城模板。模板标签新增 `archiveSku`、`review`，前台接口与 GraphQL 全面支持商城语义。主干 v3.6.7 的 AI 体系、Partial 语义、SQL 注入加固、支付账户体系全部保留。
- **普通 / 商城模式切换**：新增 `shop_mode` 配置（0 普通内容站 / 1 商城）。普通模式下商城前台路由由 `ShopModeGuard` 统一挡成 404，管理后台不拦截；模板标签在普通模式下不渲染商城元素。守卫清单由源码级测试双向锁定，挂漏与误删都会变红。
- **商城端点接入 MCP**：新增四个交易域意图——`commerce_marketing`（优惠券 + 营销活动，15 端点）、`commerce_fulfillment`（运费规则 + 询盘/站内消息，12 端点）、`commerce_review`（评价 + 增值服务，8 端点）、`seo_merchant`（Google Merchant 商品同步，9 端点），共 44 个 action。四个意图全部默认关闭（交易动真金白银，需站点显式开放），并同步登记两份并列名单。
- **消息渠道：飞书 / 钉钉接入**：企业 IM 走长连接（飞书 oapi-sdk / 钉钉 Stream 模式），不需要公网回调地址，也不需要开放入站端口。做两件事：① 网站产生留言、订单等事件时按通知规则推送到指定群或已绑定管理员的私聊；② 管理员在私聊或获授权的群里直接对话管理站点。包含渠道连接管理、一次性 Token 身份绑定、会话目标与通知规则、运行记录、模板化通知正文。
- **渠道交互细节**：收到消息先回表情确认（飞书 OnIt 表情、钉钉表情回复），减少等模型与工具时的静默感，且只在会被执行的消息上回执；模型回复在飞书/钉钉按 Markdown 渲染（分段兼容 CRLF，钉钉标题跳过代码围栏并按 CommonMark 剥标记）；组织标识改为调平台接口自动获取并支持首条事件锚定，不再要求站长手填平台后台看不到的值，手工配置始终优先。
- **新增两个支付渠道**：虎皮椒（MD5 签名按官方 V3 文档实现，回调校验签名 + appid 归属 + `status=OD` + `total_fee` 元→分四舍五入，退款仅支持整单，网关地址可配以便主站故障时切备用域名）、NOWPayments（加密货币，发票模式，`order_id` 固定传 `payment.PaymentId`，IPN 用 HMAC-SHA512 验签，只认 finished/confirmed/sending，无退款 API 时显式报错而不是假装退款成功）。两个渠道均覆盖下单、异步回调、主动查单、退款四条链路。
- **用户组可投稿栏目授权**：新增关系表 `user_group_categories`（多对多落关系表而非塞进 `user_groups.setting` 的 JSON，否则删除栏目时无法清理授权、也无法按栏目反查），用户组编辑弹窗增加栏目多选（全选/半选状态由 value 推导，不另存 state）。前台投稿按栏目鉴权，未授权整单拒绝并点名栏目；更新已有文档且未传栏目时按库内现有栏目校验，堵住「先投到授权栏目、再原地改内容」绕过后来被撤销的授权。
- **编辑器与内容录入**：链接对话框支持填写站内相对路径（`input[type=url]` 的浏览器原生校验只认绝对地址，`/about.html`、`../tag/seo` 直接提交不了，改成 text 后 `setLink` 仍会校验协议，不会放进 `javascript:`）；关联文档改用统一选择器（受控组件，支持模块筛选、跨页多选保留、已选按 id 批量回显），六个调用点统一，不再一换页就丢已选。
- **全文检索增强**：状态接口返回引擎内实际索引文档数（此前只有「重建进度 current/total」，中断、写入被拒、索引被外部清空表现成同一个样子），Elasticsearch / Meilisearch / Zinc / 悟空四个引擎各自实现计数；关键词关联文档优先走全文索引（先按索引取 ID，再用栏目、模块、排除条件回表，按索引排名重排，被过滤太多时继续翻索引页），LIKE 降级路径额外去重、文档量超 10 万改前缀匹配。

### ⚡ 功能优化

- **零值保存改指针语义**：保存类端点普遍用 `if req.X > 0` / `!= ""` 判断「要不要写这个字段」，造成两类静默失效——一是零值写不进去（库存改 0 表示售罄、价格改 0 表示免费、会员状态改待审核或禁用、清空 SEO 标题，接口回 ok 但库里没变）；二是局部更新反向清空（AI/MCP 只传一个字段时其余被零值覆盖，实测只改会员用户名，status 从 1 变 0、手机号与邀请码一并被清空）。`Archive`、`Category`、`ModuleRequest`、`NavConfig`、`PluginTag`、`UserRequest`、`UserGroupRequest` 的零值敏感字段全部改为指针（nil = 未传保持原值，非 nil = 显式写入含 0/false/空串），新增 `library.Assign` 统一「全量覆盖 / 局部更新」，清空相册、标签、关联统一用「传空数组」表达并删掉四个隐式推断字段。顺带修掉一批硬编码导致的不可达状态：标签与导航永远无法隐藏、改用户组名会清空等级与价格并把停用组强制启用、改模型关键词永不生效。
- **索引补齐与列长收缩**：给标签双向关联与标题查询补索引；`utf8mb4` 下单列索引前缀上限 767 字节，`varchar(250)` 建索引会直接失败（`Specified key was too long`），带索引的字符串列统一收缩到仓库既有约定 190 字符，`coupon_code.code` 收到 128（足够放兑换码）。
- **列表性能**：标签列表 `list` 模式跳过 `count(*)`——16 万行的 `tags` 表上，慢日志 974 条里 950 条是同一句全表扫描（0.6~2.0s，并发下 CPU 打满），而 4 个调用方里 3 个从头到尾没读过 total；count 改走 300 秒进程缓存加估算，行数 ≥10 万不再真扫全表。商品批量加载调整回调顺序消除逐条补查，空 AI 配置进缓存并同步失效，避免重复查库与并发回填旧值。
- **城市站路由与模板兜底收口**：`place` 的 `/{filename}` 规则不再当通用兜底（此前任何未命中的 URL 都被判成城市站详情页，分类页、列表页整站 404），子域名解析不再拿空 token 查库；城市站页面模板缺失时按 404 处理，不再渲染错误页然后把错误页写进缓存（切到商城模板后访问城市站页面的现场问题）。两条都补了护栏。
- **后端写端点统一入参护栏**：抽出 `payload_guard.go`，对空载荷（`""` / `{}` / `null`）、缺目标、目标不存在统一拒绝并回明确文案，替掉 50 多处重复的 `if` 判断；删除与更新命中 0 行不再静默成功（`RowsAffected` 为 0 报 `ErrRecordNotFound`，但 update 需回查一次，否则「重复设置成同一个值」会被误判成不存在）。
- **邮件链路**：管理员通知改走 `SendMail` 自动判定格式（此前把已渲染的 HTML 硬编码成纯文本发送，收件箱里全是 `<p>`、`<br>`）；附件不再被丢弃，发票与定时邮件可正常送达；模板注入 `priceFormat`、`stampToDate`，语法错误返回 error 而不是 panic；多收件人错误用 `errors.Join` 聚合，前面收件人的失败不再被后面覆盖；弃单召回邮件改到实际存在的 `/order/checkout` 付款链接。
- **前端并入主仓**：`anqicms-admin/` 随主仓跟踪（508 个源文件，不含依赖与构建产物），前后端仍只通过 HTTP 契约耦合。新增 `make admin` 目标，`yarn build` 后自动把 `dist` 同步到 `system/`——此前只能靠人手工拷贝，对 OEM 是致命的静默错误（界面照常工作，只有客户截图时才发现品牌没换）。交叉编译时构建期工具显式用宿主平台运行：`make build GOOS=...` 的命令行变量会被 make 自动导出到 recipe 环境，`go run ./cmd/oemgen` 会编出目标平台的可执行文件而在本机执行报 `exec format error`。
- **依赖升级**：Go 1.26.0 → 1.26.10；eino 0.9.23、MCP go-sdk 1.8.0、goquery 1.13、gopay 1.5.123、meilisearch-go 0.36.3、gomarkdown 等同步升级；随商城与渠道功能引入飞书 oapi-sdk、钉钉 stream-sdk、Brevo SDK 与 google/uuid；mysql 驱动转为直接依赖；清理全仓已无引用的 `go-nowpayments` 与 `eris`（NOWPayments 改为自行实现 IPN 验签，不再依赖第三方 SDK）。
- **杂项**：重新生成 API 目录（后台端点 482 条，`apicatalog -check` 与源码一致）；补齐 25 个商城写端点摘要与 59 个 URLParam 参数说明（端点表当时 458 条全部有描述）；菜单去掉 `google`、`llms` 的旧顶级入口（两页已分别归入 `/plugin/channel/google` 与 `/plugin/seo/llms`）；后台帮助与模板标签链接迁到 `docs.anqicms.com`；新增 `AGENTS.md` 协作规范与 `.graphifyignore`。
- **`archives` 清理 4 个冗余索引**：`idx_articles_url_token`（与 `idx_archives_url_token` 同列）、`idx_fixed_link`（与 `idx_archives_fixed_link` 同列）、`idx_category_id`（被 `idx_category_archive_id` 的最左前缀覆盖）、`idx_updated_time`（索引错的列是 `created_time`，与 `idx_created_time` 完全重复）。最后一个不只是删：删掉后在 `updated_time` 列上重建同名索引，因为草稿定时清理与 `timefactor` 都按 `updated_time` 过滤。判断依据是实际索引列而非索引名——`archive_drafts` 的 `idx_updated_time` 索引的正是 `updated_time`，不能一起删。
- **`apicatalog` 生成器识别取参包装函数**：`readJSONPayload(ctx, &req)` 这类包级函数此前不被识别（只认 `ctx.Xxx()` 形式），重新生成端点清单会把 53 个端点的参数 schema 静默清空，而 MCP 的 `api_invoke` 与意图层参数门禁都读这份数据。

### 🔒 安全修复

- **四个支付渠道的异步回调此前全部静默失效**：微信以为 `VerifySign` 首参是 appId（实际是商户 apiKey），且验签算法写死 MD5，而通知报文不带 `sign_type`、下单用的是 HMAC-SHA256——所有微信支付通知都验签不过；Stripe 用 `evt_` 事件 ID 去查 `payment_id`，必然查不到后直接 return，Iris 默认 200 空响应让 Stripe 认为投递成功不再重试；PayPal 处理函数要求 `?token=`（那是同步 `return_url` 的参数），而注册的 webhook 地址不带参数，回调全被挡在门口；支付宝验签本身正常，但完全不校验 `trade_status`，`WAIT_BUYER_PAY` 也会把订单标成已支付。四条均按根因修复（Stripe 改按 `terrace_id` 定位、`metadata.payment_id` 兜底；PayPal 改由 `VerifyWebhookSignature` 鉴权、验签失败返 400；支付宝补 `trade_status` / `app_id` / `total_amount` 校验），并修掉解析错误被忽略（伪装成 payment-not-found）、`result_code` 非 SUCCESS 仍改单、`total_fee` 与订单金额不一致、`pay_way` 被一律改写成 wechat 等问题。
- **支付记账加并发闸门**：抽出 `Website.MarkPaymentPaid`（已支付落库 + 财务流水 + 推进订单），用 `paid_time = 0` 的条件更新做闸门——通知重试与模板轮询 `/api/payment/check` 会并发进来，不设闸门就重复记财务流水。
- **找回密码可被邮箱劫持**：重置凭据原由 `Md5(email + password)` 派生，空密码账号（Google / 公众号 / 验证码注册）会退化成 `Md5(email)`，知道邮箱即可改密登录。改为用站点 `TokenSecret` 共同派生，且发信端与校验端必须调用同一函数（否则正常用户的重置会失败）；同时修掉 `state=reset` 提前清空验证码导致跳转后提交必然失败的问题。
- **邮箱枚举可轮换绕过限流**：注册、`GET/POST verify/email` 三个端点都能探测「某邮箱是否已注册」，原先各自无限流，攻击者轮换探针即可绕过。三个探针统一挂 `AccountProbeGuard`（20 次 / 10 分钟 / IP，超限 429，9 个语言包同步补文案）；`state=exist` 不再回 `{id, email}`（id 可拼 `/api/comment/list` 反查匿名评论者），只回 `{"exist": true}`，`code` 语义保持不变以免模板分支失效。
- **附件上传可落地脚本木马**：线上 `public/uploads` 出现 `shell.php5`、`s2.phtml`，根因是只拦 `.php` 与 `.jsp`，而 filetype 认不出的内容还会回落到用户文件名，其余可执行后缀原样落盘。改为默认拒绝的扩展名白名单；水印与标题图上传不再取用户文件名后缀，改由 `image.Decode` 结果决定（挡掉「合法 GIF 尾部追加 PHP 代码、按原名存成 .phtml」这条落地路径）；模板包导入的 `static/` 目录走独立白名单，并修掉整包导入的 Zip Slip（zip 内 `static/../../x.phtml` 不再能写到 `public/` 之外）。
- **`/aigenerate` 缺鉴权中间件**：`manage` 子组本身只挂了 `ParseAdminUrl`，整组 7 个端点不带 token 即可读取 AI 配置、触发批量生成（实测回「AI生成任务已触发」但计划表、日志表均无变化）。补 `ParseAdminToken` + `AdminPermission`，改后不带 token 统一回 `code=1001`。
- **MCP 出口泄露明文凭据**：站点库密码与各类 token 此前可随工具结果返回。出口统一脱敏、站点列表改安全视图；写侧用同路径回查还原真值，还原不到就拒绝写入（否则会把哨兵值真的写进库）。同时给 `page_size` 补上限 200——此前一次能吐 6.7MB。
- **用户名可被串号登录**：`user_name` 同时是「按用户名登录」的凭据，两个同名账号会让人登进别人那里（线上已有 3 条空用户名历史记录）。改为双策略：后台与 AI 创建时空名或重名直接报错（改名撞别人同样拒绝，排除自身）；第三方自动注册（昵称取自平台、用户改不了）走 `uniqueUserName` 加数字后缀，空昵称退化为「用户」并按 rune 截断——拒绝注册等于把第三方登录堵死。
- **根治搜索与文档列表的 SQL 注入漏洞**：GORM 的 ToSQL 会把绑定参数内联成字面量，其对单引号只做双写转义、不处理反斜杠；MySQL 默认以反斜杠为转义符，导致 ' 击穿引号边界，OR 1=1# 逃逸为 SQL 条件。改用参数化查询。

### 🐛 问题修复

- **端点参数 schema 可能被一次性清空**：同上。已补白名单与两条护栏（一条断言具体 handler 解析出结构体，一条扫描控制器源码，凡"首参是 ctx、名字带 payload/json/bind 却未登记"的调用直接报错）。
- **锚文本批量更新几乎全部失败**：`CurrentSite` 返回的是摘了请求 ctx 的副本，而 `go currentSite.ReplaceAnchor(nil)` 把这个副本带进了 goroutine，handler 一返回请求 ctx 立刻被 cancel，之后每篇文章都返回 `context canceled`，错误又被 `ReplaceContent` 直接吞掉。实测 3557 篇文章失败 3557 篇（287ms「跑完」），表现为「点了批量更新，只有极少数文章有变化」。新增 `Website.Async()`（摘掉请求 ctx）后 0 失败（3.065 秒），并补「处理 / 失败 / 耗时」汇总日志，任务失败不再是静默的。
- **锚文本另外三处「设了却没效果」**：新建锚文本后不清 1 小时缓存（预热缓存后新增再发布，正文里没有链接）；密度上限用预填了正文原有 `<a>` 与 markdown 链接文本的 map 计数，链接多的文章配额先被吃光，整篇一个锚文本都加不上；markdown 正文替换后靠 `data-anchor` 正则回填，而 markdown 分支生成的是 `[词](链接)`，导致「替换次数」长期为空。另修默认密度与设置页、配置注释不一致（`<20→200` vs 默认 100），以及批量替换把图片地址改写成本地绝对地址。
- **优惠券批量发码吞插入错误**：`userId==0` 分支在循环里完全不看 `Create` 的错误，几十张全部插入失败也照样返回成功，后台拿到回执、刷新列表却是空的；绑定会员的三条分支同样忽略错误，会把从没写进库的券码当成领取成功返回给用户。改为逐张检查、整批走事务（要么全落库、要么一张不留，避免半批孤儿码导致管理员重试时重复发放），`count` 小于 1 按 1 处理。
- **写端点空载荷、缺目标、目标不存在仍回成功**：51 个写端点在请求体为空时照样回「已保存 / 已删除」，24 个在 id 不存在时照样回成功，另有 5 个是 provider 吞了 `RowsAffected`（gorm 删除不存在的行返回的是 nil error）。已按上文入参护栏统一收口。
- **三个 handler 缺响应或漏 return**：`MakeCouponCode` 成功路径完全不写响应体（前端弹空白成功提示，MCP 侧 `endpointFailure("")` 连失败也判成成功）；`SettingCacheForm` 的 `if req.Update` 分支同样不写响应；`CommunicationOrderSaveImages` 的 `ReadJSON` 失败分支漏 return，弹完 `Invalid Params` 还继续用零值 req 去保存。
- **全文检索结果被请求里的 `ids` 覆盖**：`req.Ids` 的判断排在检索结果之前，带 ids 参数（列表页翻页、按 id 批量取）的请求一旦开了全文检索，命中的是请求自带的 id 列表而不是检索结果，排序也被打乱。
- **升级出现「备份再备份」式假成功**：主程序被 rename 成 `xxx.old` 后进程仍跑在旧 inode 上，Linux 会把 `/proc/self/exe` 同步改成 `xxx.old`（备份被删还追加 ` (deleted)`），而旧实现直接拿 `os.Executable()` 当主程序——升级完没重启又点一次升级，就把 `xxx.old` 再备份成 `xxx.old.old`，真正的 `xxx` 一次都没被换，界面却提示成功。新增 `NormalizeExecPath` 折叠 `.old` / `.old.old` / ` (deleted)`，升级前先判定是否跑在备份程序上（是则要求先重启），换主程序失败必返回错误并回滚，前端 `code !== 0` 明确提示失败；升级包里找不到主程序不再静默「成功」。
- **`ModuleId == 2` 判断「是不是产品」会静默错位**：模块 id 是自增的，删了模型重建或迁移站点后 id 未必是 2——商品页照样能打开，但价格区块、SKU 筛选、Product 结构化数据会一起消失且没有任何报错；反过来把 1 号模型改名成「产品」也不生效；统计里的 `module_id = 2` 更直接让「上新」图表恒为 0。改为读 `modules.kind`，并单独维护这份判定缓存（不能复用只含启用栏目的那份）。
- **后台菜单与死路由**：插件菜单迁到三级分组后，仪表盘引导、附件替换、素材入口、关键词、留言邮件设置等处仍指向旧的扁平路径，点击落到无匹配路由的空白页；`google`、`llms` 在 `/plugin` 下留了重复入口。
- **商城端点的两处路由与覆盖缺陷**：`googlemerchant` 的 `account/select` 少了前导斜杠，实际注册成 `/plugin/googlemerchantaccount/select`——清单里能看到该路径，真实调用必然 404；`coupon/detail`、`activity/detail` 的「保存即全量覆盖」补齐保护，避免只改一个字段把其余配置清空。
- **列表失败结果被缓存、后台任务重复查询**：失败缓存会让一次抖动持续生效，后台任务在每次调度时重复查同一批数据。

## v3.6.7 `AnQiCMS` `2026-10-20`

### ✨ 新增功能

- **图片 Alt 自动补全**：按 GEO 要求，图片缺 alt 会直接影响图片类内容的可检索性。正文中的 alt 是插入图片时固化到 HTML 的内联属性，系统没有独立的 alt 库，因此走保存管线固化而非渲染时动态补——`FillContentImgAlt` 挂在 `SaveArchive` 的内容处理链上（与 `ReplaceContentUrl` / `ReplaceSingleSpace` 同级），纯字符串处理、不访问数据库，渲染路径零额外开销。规则为第 1 张用文档标题、后续追加序号以避免 SEO 重复，已有非空 alt 不覆盖（用户显式设置优先），标题做 HTML 转义防止破坏属性引号。开关位于内容设置 `img_alt_auto`，默认关闭。另提供全站回填端点 `POST /archive/fill-img-alt`，把历史文章的缺口一次性补上，同样只补空 alt 并清理相关页面缓存。
- **设置端点支持部分更新**：新增 `library.MergeJSONPayload`，以现值为基底、只覆盖请求体中显式出现的字段——显式传空串 / `0` / `false` / `null` 仍然生效（用于主动清空），未传字段保持原值，按 json tag 匹配，无 tag / `-` / 非导出字段一律跳过。设置类保存端点此前只能靠 `ctx.ReadJSON` 把请求体解进结构体，未出现的字段一律落到零值，导致「只想改一个字段却把同结构里的其它配置静默清空」。已覆盖 26 个同构端点（index / anchor / fulltext / guestbook / interference / order / push / retailer / rewrite / sendmail / sitemap / titleimage / user / watermark / weapp / wechat / storage / htmlcache / akismet / google / limiter / llms / jsonld / place / translate / multilang）；`system_config` 意图的 values 描述同步更新，MCP 侧可放心只传要改的字段，无需先读再全量回写。
- **AI 编辑器支持视频嵌入**：工具栏新增「嵌入视频」按钮（此前只有弹窗入口，工具栏点不到）。提交时按输入类型分派：YouTube 链接或 iframe 走 youtube 节点（保留原链接、可选中编辑删除），其它 iframe 原样插入，http 链接按 video 标签插入，其余按纯文本。
- **顶部搜索支持三级菜单**：菜单从两层变三层后，原「有 routes 就只取第二层」的匹配逻辑会把分组节点当结果，真正的三级功能页永远进不了候选。改为不限深度递归收集，只收叶子页面（跳过分组节点、redirect 与 hideInMenu 子树）；结果带上级标题前缀便于区分归属，候选项 value 改用 path 以免同名功能互相覆盖；上级菜单标题参与匹配，搜「SEO」能列出该分类下的全部功能。

### ⚡ 功能优化

- **切换模板后重载彻底**：`LoadTemplates` 每次重建站点模板 Set——loader fs 在 Set 创建时固化绑定了模板目录，此前切换模板后 `TemplateName` 已变但 Set 不重建，渲染时 `FromFile` 仍读旧目录。同时 `fromCache` 加锁取出 set 引用再调用 pongo2，消除 Set 重建与并发渲染之间的 map 竞争；`UseDesignInfo` 在切换模板后清理 HTML 缓存，避免页面命中旧模板生成的缓存页。
- **MCP 意图层去除 sitemap 假参数**：`POST /plugin/sitemap/build` 既不读也不存请求体后，`seo action=sitemap` 不再下发 `type` / `auto_build`——端点已忽略请求体，再传就是「调用方以为能覆盖、实际静默失效」的假参数。
- **杂项**：重新生成 API 目录（新增 `POST /archive/fill-img-alt`，`/setting/content` 增加 `img_alt_auto`，`/plugin/sitemap/build` 移除全部配置参数，`/setting/{system,content,contact,safe}` 补上部分更新说明）；`apilive` 跟随 `route.Register` 单参数签名恢复编译；忽略 `.env` 避免密钥误提交；新增 `.graphifyignore`。

### 🐛 问题修复

- **设置页切换 tab 会清空其它 tab 的配置**：管理后台设置页是 tab 条件渲染 + 整包保存，只提交当前 tab 字段就会把其它 tab 的配置静默清空，MCP 意图层只想改一个字段时同样会连坐。前端四个设置页（system / content / safe / contact）改用 `formRef.getFieldsValue(true)` 取全量表单值；四个插件页（ai / limiter / multilang / sitemap）改为已访问过的 tab 常驻挂载、仅切换显示，解决切 tab 时表单被卸载导致的输入丢失。
- **sitemap 点一次「生成」清空真实配置**：`POST /plugin/sitemap/build` 原先有一段「先保存一次」，把请求体当作全量配置写库；而前端「手动操作」tab 发出的是设置表单当前值，一旦该表单取不到值，点一次生成就会把真实配置清成默认值（type 回落 txt、auto_build 归零、排除项全部丢失），接口还返回成功，没有任何报错线索。职责边界划清：保存只归 `PluginSitemapForm`，生成一律以已保存配置为准。
- **模板语法错误表现为 404**：`ParseTemplate` 解析失败时改为缓存错误伪模板（文本转义 `{}` 防二次解析失败）并打日志，成功时清除；`fromCache` 编译失败回退错误伪模板（`FromCache` 优先、伪模板兜底），修好文件后不重载也立即生效；`LoadTemplates` walk 单文件读/解析错误不再中断整体加载，汇总首个错误返回，不再静默吞错。
- **对象存储上传含特殊字符的文件名失败**：R2 / S3 存储下部分文件上传报 `SignatureDoesNotMatch`。根因是 `objectURL` 用 `url.PathEscape` 编码整条 object key（把路径分隔符 `/` 也编成 `%2F`），而 `sign()` 签名时用的是解码后的 `req.URL.Path`，两端口径不一致，服务端按收到的 URI 重算签名必然对不上。之所以只有部分文件失败：`url.PathEscape` 只编码 URL 保留字符——`( )`、空格、中文、`%`、`#` 落在失败集，`a&b.zip`、`a+b.zip` 等则正常。现按 path segment 逐段编码、保留 `/` 分隔符（AWS SigV4 规范与 AWS SDK 的做法），objectURL / objectPath / copy-source 与签名 canonical URI 全部同源同口径。
- **验证码可能被缓存回放**：`captcha_id` 是 base64Captcha 的一次性凭据（有 TTL，校验即失效），任何一层缓存回放都会让前端拿到已作废的 id，表现为「点了图片不换」或验证码永远校验失败。管理后台登录与前台/评论是两套独立实现（分别看 `Safe.AdminCaptchaOff` 与 `Safe.Captcha`），此前两边都没有任何缓存头，现均补上 `Cache-Control: no-store`，且写在 `captcha_off` 提前 return 之前——否则「关闭验证码」那条响应仍可被缓存。
- **编辑器正文带无意义的 UUID**：aieditor 内置的 UniqueID 扩展默认给段落、标题、表格、图片等 14 类块级节点各生成一个 UUID，渲染时统一写成 `data-id`。这些 ID 只服务协作编辑的块定位，单机 CMS 用不上，却会随正文存库、进模板、进 AI 抓取结果，徒增体积且没有语义。经核对 aieditor 内部无任何一处读取该属性，改用官方构造参数关闭。
- **菜单三级化后多处跳转失效**：插件菜单迁到三级分组后，仪表盘引导、附件替换、素材入口、关键词、留言邮件设置等处仍指向旧的扁平路径，点击会落到无匹配路由的空白页，已逐一修正。
- **MCP 配置名不可辨识**：一键复制配置里的 server 名固定为 `anqicms`，多站点时难以区分。改为跟随站点名称并做保守清洗（去引号/控制字符、空白折成短横线，空值回退 `anqicms`），页面上同时回显当前名字。
- **修复插件链接错误**。

## v3.6.6 `AnQiCMS` `2026-10-08`

### 🔒 安全修复

- **列表排序参数存在 SQL 注入**：模板与接口的 `order` 排序参数此前允许有限度的 SQL 函数表达式，而参数校验只检查首尾字符是否为引号，可被构造出时间盲注，逐字符拖出数据库内容（含管理员密码哈希）。现改为严格标识符白名单：只接受列名、`表名.列名`（可带反引号）与 `asc`/`desc`，随机排序 `RAND()` 单独保留，其余一律丢弃并回落到默认排序。
- **站点切换登录把密码哈希当作登录密钥**：多站点跳转登录的签名原为「密码哈希 + 调用方自填随机串」，随机串可反复自造、票据永不过期，也不做账号状态与错误次数检查——密码哈希一旦泄露即等于长期免密登录。现改为服务端签发的一次性票据：密钥换成站点自身的 TokenSecret，有效期 120 秒、使用一次即失效、不允许被签发成长期凭证；同时补上账号状态检查、与密码登录共用的 IP 错误锁定，并如实记录登录时间。
- **升级提示**：管理员登录凭证中没有吊销字段，若站点曾被入侵，仅升级不足以清除攻击者已拿到的会话，请一并轮换各站点的 TokenSecret（`websites.token_secret`）并修改全部管理员密码。

### 🐛 问题修复

- **调用被门禁拒绝时看不到原因**：撤下无法满足的结果结构声明（严格客户端会据此整体丢弃结果，宿主只报「调用未完成」），中文的拒绝理由与下一步指引改为随工具结果返回，调用方可直接读到。
- **线上协议冒烟测试跑不起来**：`apilive -wire` 补上后台静态资源，不再因缺少资源目录而启动失败。

## v3.6.5 `AnQiCMS` `2026-10-07`

### ✨ 新增功能

- **MCP 工具层基于意图目录重建**：MCP 工具面由「能力（cap）」重构为「意图（intent）」目录，工具数量与暴露面大幅收敛；配套回合级审批，同一回合内的多个写操作合并为一次确认（tool_confirm_batch）。
- **邮件订阅功能**：新增站点邮件订阅（subscriber）能力，支持订阅者管理与邮件群发。
- **订阅邮件群发进度上报**：批量发送订阅邮件时增加进度反馈。
- **留言列表工具**：新增 guestbook_list，便于查询站点留言。
- **附件标签**：内容/模板支持 attachment 附件标签。
- **MCP 附件上传支持 base64**：attachment_upload 支持 base64 图片直传。
- **订单列表查询增强**：GetOrderList 支持更多查询字段。
- **敏感词关键词替换**：敏感词支持按关键词替换，不再仅限于过滤。
- **备份还原支持静态文件**：站点备份/还原纳入静态文件。
- **模板备份支持更多数据表**：模板备份数据覆盖更多表。
- **json 模板过滤器支持编解码**：`json` 过滤器新增 encode / decode。
- **留言导出字段扩充**：留言导出增加创建时间、IP、来源（Referer）。
- **内置文件搜索支持 `**` 通配**：文件搜索（glob）实现 `**` 递归匹配。
- **开发辅助资料**：新增 MCP 测试方法论指南与批量 API 文档注解脚本。

### ⚡ 功能优化

- **工具暴露面收口**：收敛 MCP 工具暴露面，robots 相关迁移至运维域（siteops）并补上暴露门禁；能力授权范围改为自过期，并明确其为全局作用域。
- **意图/端点契约加固**：重建并内嵌 API 目录、强化路由门禁；api_invoke 结果保留信封级分页字段；统一 StructuredContent 为标准信封结构；对忽略 partial 的端点回填字段；程序化更新支持 PATCH 语义（只覆盖传入字段）。
- **内置技能对齐实际能力**：技能改为调用意图名而非已退役的 cap 名，历史工具名映射到当前意图目录；删除检索前提不成立的 anqicms-ask 技能；补充「行动前先核实存在性声明」等指引。
- **模板加载优化**：优化模板加载逻辑。
- **邮件通知与支付功能更新**：完善邮件通知流程与支付处理。
- **附件分类合并**：移除 attachmentCategory，统一使用 category 作为附件分类。
- **system 标签兼容字段名**：为 system 标签增加兼容字段名。
- **用户组 API 改为公开**：移除用户组 API 的鉴权限制。
- **订阅表 email 字段长度调整**：调整 subscriber 表 email 列长度。
- **杂项**：更新 i18n、依赖、README 与 .gitignore，移除 MCP tool team。

### 🔒 安全修复

- **站点详情接口泄露数据库密码**：修复 site detail 端点回显数据库密码的问题。
- **API 泄露 SMTP 授权码**：修复通过 API 暴露 SMTP 授权码的问题。

### 🐛 问题修复

- **POST 空 body panic**：POST 端点收到空 body 不再 panic（从源头修复）。
- **panic 恢复返回可读内容**：从 panic 恢复时写出可读的响应体。
- **删除不存在记录误报成功**：删除不存在的记录不再返回成功。
- **文档查询/更新静默数据损坏**：修复文档查询与更新路径中的静默数据损坏。
- **HTML 缓存状态空指针**：修复 HTML 缓存状态跟踪中的 nil panic。
- **robots.txt 格式化字符串**：修复 robots.txt 输出中百分号被误解析为格式化符的问题。
- **翻译空输入**：翻译在发起网络请求前先拒绝空输入。
- **MCP 文件工具错误标记**：文件工具失败时正确标记 isError，并补齐无前缀的拒绝文案。
- **标签 url_token 错误**：修复标签 url_token 出错的问题。
- **城市站模板建缓存报错**：修复 place 模板在构建 HTML 缓存时报错的问题。
- **友链结构错误**：修复 friendlink 结构错误。
- **LLMs 排除分类不生效**：修复排除分类在 LLMs 中不生效的问题。
- **archives 表缺 favorite_count 字段**：补齐 archives 表缺失的 favorite_count 字段。
- **敏感词保存后不立即生效**：修复敏感词保存后未即时生效的问题。
- **sep 字段未保存**：修复 sep 字段无法保存的问题。

## v3.6.4 `AnQiCMS` `2026-09-08`

### ✨ 新增功能

- **ZIP 批量导入增强**：压缩包导入文档支持 xlsx 表格文件；zip 内图片自动上传为附件，并将正文中的相对图片引用（如 `../images/foo.jpg`）按文章路径归一化后替换为服务端地址。
- **AI 对话自定义指令**：AI 对话接口支持传入 instructions 自定义系统指令，纯 prompt 模式同步支持。

### ⚡ 功能优化

- **文档列表调用优化**：archiveList 标签及 API 的 moduleId 判断逻辑修正，避免被分类默认模型覆盖；分类页支持按 module 参数获取模型；文档详情模板注入 module 变量。
- **后台文章标题搜索优化**：移除标题搜索中的全文索引依赖，改为数据库模糊查询；文章数超过 500 万时仅匹配标题开头，兼顾准确性与性能。
- **编辑器升级**：升级AiEditor 升级为最新版，Markdown 编辑器增加支持AI助手
- **MCP Server 兼容性**：关闭 StreamableHTTP 的 localhost 保护（DisableLocalhostProtection），便于容器及外部环境接入。

### 🐛 问题修复

- **留言配置获取不完整**：修复留言设置接口仅返回部分配置的问题，现返回完整 PluginGuestbook 配置；推送方式常量值修正（0=邮件、1=站点、2=API 接口）。
- **友情链接 Logo 字段错误**：修复 Link 模型 Logo 字段映射到 title 列的问题，更正为 logo 列。

## v3.6.3 `AnQiCMS` `2026-09-04`

### ✨ 新增功能

- **AI 可视化模板编辑器**：新增 AI 可视化编辑模板功能，通过 AI 辅助直接修改模板代码。
- **MCP Server 支持**：新增 MCP Server 集成，支持与外部 MCP 服务通信。
- **reCAPTCHA 验证码**：新增 reCAPTCHA 支持，增强表单安全防护。
- **AI 自动标签**：创建文章时支持 AI 自动添加标签。
- **模板替换功能**：新增模板内容批量替换功能。
- **模板备份与备注**：模板管理支持备份功能，并可添加备注说明。
- **全局 AI 设置**：新增全局 AI 配置入口，统一管理 AI 相关参数。
- **AI Agent 网络配置优化**：docker-compose 改用容器名相关网络名（anqicms_net），去掉 external 属性。
- **Dockerfile 条件化创建 system 占位文件**：支持后台管理前端文件，提升容器部署灵活性。

### ⚡ 功能优化

- **AI 助手增强**：全面升级 AI 助手能力，使其更加强大。
- **翻译搜索优化**：优化翻译文本的搜索结果。
- **JSON-LD 默认数据**：为 JSON-LD 结构化数据增加默认数据支持。
- **图片旋转修复**：修复上传带有旋转角度的图片后方向不正确的问題。
- **输出格式修复**：使用 WriteString 替代 fmt.Fprintf 输出，避免百分号被错误解析为格式化符。
- **GraphQL 参数校验**：修复 GraphQL 参数未做 comma-ok 断言的问题。

### 🐛 问题修复

- **AI TDK 生成错误**：修复 AI 生成 TDK（Title / Description / Keywords）时的异常。
- **附件字段名错误**：修复附件管理中字段名称不正确的问题。
- **AI 写作每日计数跨天重置缓存**：修复 AI 写作每日计数跨天未重置缓存，导致第二天仅生成 1 篇文章的问题。
- **AI 写作 origin_id 缺失**：修复 AI 写作文章未写入 origin_id，导致容器重启后重复生成文章的 BUG。
- **AI Agent 调度器过期任务**：修复容器重启后 AI Agent 调度器立即执行过期任务的 BUG。
- **AI 自动写作发布数量偏多**：修复 AI 自动写作每日发布数量比设置多 1 的 BUG。
- **定时任务（AI Agent）调度 BUG**：修复 AI Agent 定时任务调度中的多个逻辑问题。
- **JSON-LD organization_url 错误**：修复 JSON-LD 结构化数据中 organization_url 不正确的问题。
- **分享模板分类错误**：修复分享模板时分类信息出错的问题。
- **AI 生成数量错误**：修复 AI 生成文章数量统计不准确的问题。

## v3.6.2 `AnQiCMS` `2026-06-30`

### ✨ 新增功能

- **城市分站全站内容复用**：城市分站支持内容全站复用模式，主站内容自动同步至分站，支持子域名和目录两种 URL 形式。
- **AI 对话系统重构**：多模型切换（anqi-flash / anqi-pro / 自定义模型）、文件附件上传支持、AiSetting 持久化最后使用的模型，对话 session 机制重构。
- **AI Agent 智能体与定时任务**：新增 AiAgent 模型（支持 Cron 表达式、执行策略、次数限制等），AiAgentLog 记录执行状态；集成 robfig/cron 调度器，启动时自动加载并定时执行 Agent 任务。
- **内置 7 个 AI 种子技能**：新增 anqicms-dev、api-dev、batch-operations、content-planner、seo-analyzer、site-health、template-dev 技能文件，开箱即用。
- **多语言翻译支持自定义接口**：多语言翻译功能支持接入自定义翻译 API 接口。
- **对象存储上传 ContentType 设置**：所有云存储（AWS / Google / 腾讯云 / 七牛 / 又拍云）上传时自动设置 HTTP Content-Type。

### ⚡ 功能优化

- **AI 技能系统升级**：支持技能模板语法（$ARGUMENTS 变量、shell 命令注入等），增加 DisableModelInvocation、UserInvocable、AllowedTools 等元数据字段，支持插件命名空间。
- **Sitemap 兼容旧地址**：保持对旧版 Sitemap 路径的兼容，升级平滑过渡。
- **清理冗余前端资源**：移除未使用的 jquery.pjax.js、nprogress.js 等第三方库文件，减小发布包体积。

### 🐛 问题修复

- **图片更名未保存**：修复附件重命名后数据未持久化的问题。
- **Windows 路径识别错误**：修复 Windows 环境下路径分隔符导致的文件操作失败问题。
- **Y2038 兼容性修复**：将所有模型时间字段由 int32 升级为 int64，支持超过 2038 年的日期存储。
- **对象存储上传修复**：修复对象存储上传时缺少 ContentType 导致的浏览器解析异常。

## v3.6.1 `AnQiCMS` `2026-06-22`

### ⚡ 性能优化

- **📦 二进制体积缩减 50%**：通过替换重型 SDK 为原生 HTTP 调用，大幅缩减程序体积（103 MB → 51 MB），降低分发和部署成本。

### 🌐 多语言与 SEO

- **多语言顶级域名支持**：多语言站点支持使用顶级域名作为独立站点域名。
- **Sitemap 优化**：调整 Sitemap 生成逻辑，更符合 Google 对 XML Sitemap 的格式要求。

### 🐛 问题修复

- **路径穿越漏洞修复**：路径穿越黑名单替换为白名单，增强模板操作安全性。
- **AI 配置弹窗**：增加 AI 配置弹窗，方便在 AI 对话中直接切换配置。
- **安全增强**：`GenerateRandString` 逻辑更新，提升随机字符串安全性。

## v3.6.0 `AnQiCMS` `2026-06-16`

### ✨ 新增功能

- **💬 AI Chat 智能对话**：新增 AI Chat 对话功能，支持基于 AI 大模型进行智能问答与内容创作，后台集成独立对话界面。
- **🔧 AI 工具调用（Tool Calling）**：AI 对话支持完整的工具调用链路，AI 可自主调用内置工具完成文档管理、设置修改、数据查询等操作。
- **📦 内置 AI 工具集**：新增 80+ AI 工具，涵盖文件操作、Shell 命令、Web 搜索/抓取、代码智能分析等功能，大幅扩展 AI 能力边界。
- **📄 AI 文档管理**：支持通过 AI 创建、编辑、发布、删除文档，支持分类筛选、关键词搜索、标签绑定等操作。
- **🏷️ AI 标签/分类/模型管理**：支持 AI 对标签、分类、自定义模型进行完整的增删改查操作。
- **⚙️ AI 系统管理**：支持 AI 查看和修改系统设置（站点信息、联系方式、首页TDK、安全设置、内容设置等）。
- **📊 AI 数据统计**：支持 AI 查看站点统计概览、爬虫趋势、流量趋势等数据。
- **🔗 AI SEO 工具**：支持 AI 生成 Sitemap、推送 URL、管理重定向、管理关键词库、管理锚文本。
- **👥 AI 用户与订单**：支持 AI 查看和管理用户、查询订单。
- **💡 AI 技能系统（Skill）**：新增技能管理功能，支持通过 AI 创建、查看、加载自定义技能（Skill），实现可扩展的知识体系。
- **🧩 MCP 协议支持**：集成 Model Context Protocol（MCP）标准协议，支持与外部 MCP 服务通信，为 AI 能力扩展提供标准接口。
- **📢 城市管理**：新增城市分站功能（Place）。
- **💬 留言推送**：支持将新留言推送到站点通知及外部 API 接口。

### ⚡ 功能优化

- **🌍 多语言 SEO 优化**：修复多语言 alternate 标签重复问题，优化搜索引擎对多语言站点的识别。
- **🔍 标签管理优化**：标签列表支持按分类筛选和文档关联查询，提升标签管理效率。
- **📝 AI 对话体验优化**：优化 AI 对话时的流式输出、错误处理和上下文管理。

### 🐛 问题修复

- **🔗 迁移 URL 修复**：修复从其他 CMS 迁移时 URL 转换异常的问题。
- **🏷️ 标签管理修复**：修复多语言标签处理中的若干逻辑问题。
- **📄 文档编辑修复**：修复文档编辑时某些字段未正确保存的问题。

## v3.5.9 `AnQiCMS` `2026-05-22`

### ✨ 新增功能

- **外部图片资源支持**：新增支持添加外部图片资源功能，可以引用外部 URL 图片作为网站资源使用，大幅提升图片管理的灵活性。
- **FAQPage 结构化数据**：`archiveList` 标签新增 `jsonld='faqs'` 参数，支持生成 FAQPage 结构化数据，增强 SEO 效果。

### ⚡ 功能优化

- **分类链接优化**：后台文档列表中的分类链接现可正确生成，提升管理操作体验。
- **缓存键优化**：修复文档、分类、单页、标签详情页因 token 中包含 `-` 导致缓存键不一致的问题，确保缓存正常命中。
- **LLMs 状态提示**：优化 LLMs 状态检测逻辑，状态未启用时提示更加清晰。
- **API 注释完善**：完善邮箱验证相关接口的注释说明，明确支持登录场景。
- **依赖更新**：更新项目依赖库至最新兼容版本。


## v3.5.8 `AnQiCMS` `2026-04-27`

### ✨ 新增功能

- **LLMS 支持**：新增 LLMS（大语言模型服务）集成，提供更强大的 AI 能力。
- **结构化数据支持**：增强网站 SEO 能力，支持生成结构化数据。
- **用户字段扩展**：用户信息增加 FirstName/LastName 字段，完善用户信息管理。
- **网站迁移**：新增支持从迅睿 CMS 迁移数据到 AnQiCMS。
- **文档批量操作**： 支持批量添加文档标签。

### ⚡ 功能优化

- **定时发布优化**：改进定时发布功能，提升发布稳定性和可靠性。
- **时间因子优化**：修复时间因子相关问题，确保时间相关功能正常运行。
- **多语言翻译**：优化翻译逻辑，支持按词进行纠错。
- **全文搜索引擎更新**：更新全文搜索底层引擎，提升搜索性能和准确性。

### 🐛 问题修复

- **全文搜索过滤**：修复全文搜索追加文档时未进行过滤的问题，确保搜索结果准确性。
- **静态缓存闪退**：修复开启静态缓存可能引起的程序闪退问题（[#88](https://github.com/fesiong/anqicms/issues/88)）。
- **浏览量重复计数**：修复文档浏览量重复计数的问题，确保统计准确。

## v3.5.7 `AnQiCMS` `2026-02-26`

### ✨ 新增功能

- **自定义字段扩展**：新增时间、日期、颜色、timeline 四种字段类型，满足更多内容记录需求。
- **模板标签增强**：
  - 新增 `range` 函数，可快速生成连续数据，如 `{% for letter in range(1, 10) %}`， `{% for letter in range('A', 'Z') %}`。
  - 新增 `priceFormat` 过滤器，格式化价格并保留两位小数，如 `{{ item.Price|priceFormat:"%.2f" }}`。
  - 新增 `dateFormat` 过滤器，灵活格式化时间，如 `{{ item.CreatedTime|dateFormat:"2006-01-02" }}`。
  - 新增 `attachment` 标签，获取图片完整信息（路径、文件名、尺寸、大小等），方便模板展示。
- **评论功能**：文档评论新增 `email` 字段，记录评论用户邮箱，便于后续联系。

### ⚡ 功能优化

- **全文搜索**：优化搜索规则，提升匹配准确性和相关性。
- **多语言翻译**：排除非 HTML 页面的翻译请求，减少不必要的翻译操作。
- **robots.txt 处理**：移除自动生成逻辑，用户可自定义 robots.txt 文件，更灵活地控制搜索引擎抓取。

### 🐛 问题修复

- 修复文档列表使用 `showTag=true` 参数时标签列表读取错误的问题。
- 修复文档浏览量重复计数的问题，确保统计准确。
- 修复开启静态缓存可能引起的程序闪退问题（[#88](https://github.com/fesiong/anqicms/issues/88)）。

## v3.5.6 `AnQiCMS` `2026-01-23`

### 🌐 多语言与内容展示

- **优化多语言翻译功能**：提升翻译准确性与流程效率。
- **优化默认缩略图**：现支持调用随机图片，避免重复单调。

### 🔍 搜索与标签优化

- **优化全文搜索逻辑**：改进匹配算法，使搜索结果更精准、相关度更高。
- **优化标签列表功能**： 支持通过 `q=关键词` 参数快速搜索标签。

### ✏️ 编辑器与功能体验

- **优化富文本编辑器**：简化图片上传流程，更新代码编辑模式，操作更加便捷。
- **优化文档预览功能**：提升预览页面的稳定性和显示效果。

### ⚡ 性能与底层优化

- **实施底层系统优化**：有效提升页面加载速度，并降低系统IO资源占用。
- **修复相关文档条数读取错误**：确保关联内容数量显示准确。
- **修复自定义模型伪静态规则**：解决部分规则不生效的问题。

## v3.5.5 `AnQiCMS` `2026-01-05`

### 🚀 AI 能力全面升级

- **AI 编辑器上线**：更换文档编辑器为 AI 编辑器，集成 AI 改写、续写、翻译等智能功能
- **AI 绘画功能**：新增 AI 生成图片功能，为内容创作提供更多视觉支持
- **AI 写作优化**：
  - 修复自定义提示词无效的问题
  - 优化自动翻译逻辑，减少翻译错误

### 🛠️ 搜索与筛选增强

- **全文搜索改进**：
  - 修复无法按内容模型筛选的问题
  - 修复搜索结果分页错误
- **参数筛选升级**：支持多选模式，可通过 `gender=男,女` 或 `gender=男&gender=女` 传参

### 📊 内容管理优化

- **Excel 批量导入**：支持文档更新功能，避免重复创建
- **定时发布增强**：增加随机发布选项，可控制发布时间分布
- **资源上传优化**：大幅降低图片、视频上传时的内存占用

### 🌐 多语言与SEO

- **翻译词库定制**：支持修改特定关键词翻译，方便纠正自动翻译错误
- **伪静态修复**：解决单个内容模型自定义伪静态规则未生效的问题

## v3.5.4 `AnQiCMS` `2025-12-07`

### 🔐 用户认证与安全

- **新增** Google OAuth 第三方授权登录方式。
- **新增** 用户账号注册时的邮箱验证流程。
- **新增** 通过邮箱重置密码的功能。
- **更新** Akismet 反垃圾评论服务，增加独立开关并提供更灵活的配置选项。
- **修复** 留言板验证码设置无效的问题。
- **修复** 已知的 SQL 注入漏洞，提升系统安全性。
- **修复** Options 设置存在的跨域访问安全问题。

### 💳 支付与订单

- **增强** Paypal 支付，新增支持沙盒测试模式。
- **新增** Paypal 支付 Webhook 支持，以更好地处理异步支付通知。
- **优化** 下单流程，支持免登录下单及支付。

### 🤖 内容与AI功能

- **优化** AI写作与文章采集功能，现支持**多站点同时处理**任务。
- **优化** AI写作提示词逻辑，优先采用用户自定义的要求。
- **调整** AI写作与采集文章时，关键词的使用策略改为**随机选取**，以增加内容多样性。
- **修复** AI写作文章数量不按设定值执行的问题。
- **优化** 相关文档获取逻辑，现支持多种匹配模式 `like=`：
  - `keywords`：按文章关键词匹配
  - `tag`：按标签匹配
  - `id`：按指定ID匹配
  - `relation`：按自定义关联文档匹配
  - 默认模式

### 🎨 模板与前端

- **增强** 导航功能，现支持**自定义样式**与**配置多级导航**。
- **新增** 模板标签 `tagDataList` 对 `showFlag` 和 `showContent` 参数的支持。
- **新增** 模板标签 `json` Filter，便于数据格式化输出。
- **修复** 模板标签 `wordwrap` Filter 存在的文本截取错误问题。
- **修复** 首页 Banner 默认类型配置错误的问题。

### ⚡ 性能与缓存

- **重构** 系统缓存逻辑，显著提升整体响应速度与性能。
- **调整** 数据统计触发方式，改为通过前端JS触发，解决因CDN缓存导致的流量统计失真问题。
- **优化** 时间因子文章发布功能，采用随机ID发布策略。

### 🖥️ 客户端

- **增强** Windows 客户端，新增终端窗口显示功能。

### 🔌 API 与接口

- **优化** 并增强 API 接口层。
- **新增** 对 **GraphQL** 查询语言的支持，提供更灵活的数据获取方式。
- **调整** 评论提交接口，支持免登录评论功能。

### 👥 用户管理

- **优化** 用户管理模块，增加多个常用字段，提升管理便利性。

### ❤️ 新增功能

- **新增** 用户收藏夹功能。

### 🐛 问题修复与优化

- **修复** 文章详情页链接未验证内容模型的问题。
- **修复** 已知可能导致程序意外闪退的问题。
- **修复** 锚文本替换逻辑存在的错误。
- **修复** 部分文本的翻译错误。
- **优化** 系统底层若干逻辑，提升代码健壮性。

## v3.5.1 `anqicms` `2025-07-22`

- Fix crash
- Fix anchor's error
- Fix editor's icon
- Fix diyField's display error
- Fix email's format
- Update guestbook's security

## v3.5.0 `anqicms` `2025-07-06`

### ✨ 新功能

- 子站的邮件自动发送到主站
- 实现系统钩子（Hook）扩展机制
- 接入 Akismet 反垃圾服务
- 新增用户 URL Token 标识功能
- 导航支持缩略图及 4 级层级结构
- 内容字段`ContentTitles` 支持扁平模式 (`list`) 和子级模式 (`children`)
- 自定义字段扩展支持文本列表、文档、分类字段类型，文本列表，图片组支持排序
- 重写锚文本替换逻辑，支持渲染时替换和选择加粗
- 文档列表标签功能增强：
  - `archiveList` 支持 `showContent` 和 `showExtra` 布尔参数
  - 支持在 `archiveList` 中使用自定义字段参数筛选文档

### ⚙️ 功能优化

- **模板处理**
  - 文档/分类内容支持模板宏函数解析
  - 手机端模板链接替换时支持 `[data-ignore="true"]` 忽略标记
  - 支持动态更改图片存储路径
- 友情链接导入时，标题和链接均相同才视为重复
- 流量统计仅包含 HTTP 200 状态码请求
- 增强 `stampToDate` 功能，增加支持 format= `diff` 和 `friendly` 选项
- 重写伪静态处理规则，更灵活的配置，支持单个模型自定义规则

### 🐛 问题修复

- 修复用户个人链接生成错误
- 修复并发 Map 写入冲突问题
- 修复上传模板后不自动重载的问题
- 修复请求 Body 未关闭导致的内存泄漏
- 修复 PJAX 分页兼容性问题
- 修复远程图片下载异常
- 修复系统自定义内容字段配置错误

### 🔧 其他改进

- 增加 `cwebp` 可执行权限检查
- 优化自定义字段的默认值逻辑
- 更新 HTML 缓存处理逻辑
- 模板 `set` 指令支持全局配置 `{% set name=value global=true %}`
- 新增 `jump`模板过滤器，跳转指定链接 `{% jump url 302 %}`

## v3.4.11 `anqicms` `2025-04-19`

\[新增] 增加 Cloudflare R2 存储支持
\[新增] system标签增加支持读取Header参数
\[修复] 高并发下闪退的问题
\[修复] 修复星火大模型部分字节处理不当的问题

## v3.4.10 `anqicms` `2025-04-14`

\[新增] 增加Aws S3/Google Cloud 存储支持\
\[新增] 模板新增thumb/render 过滤器\
\[优化] 重写缓存逻辑\
\[修复] 修复备份数据库在某些情况下错误的问题\
\[修复] 列表和单页URI不支持问号问题

## v3.4.9 `anqicms` `2025-03-29`

\[优化]

- json+ld 支持自定义字段

\[修复]

- 修复多语言站点翻译不准确的问题
- 修复后台分类下级搜索没结果的问题
- 修复顶级域名识别错误的问题
- 修复标签页面错误的问题

## v3.4.8 `anqicms` `2025-03-24`

\[新增]

- 自定义字段增加组图标签
- tag 增加自定义字段支持

\[优化]

- 优化页面并发访问逻辑
- 优化多语言页面 header 信息
- 后台批量导入支持通过在标题添加#分类名称#来自定义分类

## v3.4.7 `anqicms` `2025-03-17`

\[新增]

- 文档新增上级/下级文档支持
- 增加Deepl翻译支持
- 多语言功能新增支持整页HTML翻译
- 新增程序最大资源使用限制，避免因内存不足导致程序崩溃

\[优化]

- 优化Docker初始化数据流程
- 改进后台自动登录机制
- 优化多语言功能处理逻辑
- 优化页面并发访问逻辑，增加超时控制

\[修复]

- 修复空推送链接问题
- 修正管理员登录URL错误
- 修复垃圾留言过滤失效问题
- 修复备份数据库在某些情况下错误的问题
- 修复AI写作翻译错误问题

## v3.4.5 `anqicms` `2025-02-08`

- \[新增] 添加对 DeepSeek AI 的支持，支持自定义OpenAI兼容的第三方接口和模型
- \[新增] 支持更多的全文索引引擎(ElasticSearch/ZincSearch/MeiliSearch)
- \[新增] 支持 Excel 批量导入文档
- \[新增] 采集功能增加代理池支持
- \[新增] 标题生成图片支持文字背景和多图片背景
- \[新增] 支持用户头像及个人介绍设置
- \[新增] 提供手动更新 Sitemap 接口
- \[新增] 文档支持设置上下级文档关系
- \[新增] 模型支持关键词和简介设置
- \[新增] 模板上传支持重名检测
- \[新增] 增加 JSON-LD 结构化数据支持
- \[优化] 后台文档搜索支持全文搜索
- \[优化] 改用 libwebp 替代原 webp 处理图片
- \[优化] 调整对多文档比较功能的支持
- \[优化] 图片上传接口增加 token 或登录验证
- \[优化] 评论功能调整为登录后才能评论
- \[优化] 优化后台首页展示数据
- \[优化] 调整 archive id 类型为 int64
- \[优化] 更新 url\_token 逻辑
- \[优化] 完善多语言功能
- \[优化] 批量导入时支持提取缩略图
- \[优化] 优化随机排序算法
- \[优化] 优化加载系统配置方法
- \[优化] 外链过滤中增加 nofollow 属性
- \[优化] 优化账号登录检查逻辑
- \[优化] 文档导入支持忽略重复记录
- \[优化] 分类文章计数调整为包含子分类文章
- \[优化] 优化备份还原功能，过滤 logs 表
- \[优化] 更新 Dockerfile 优化容器构建流程
- \[优化] 分类自定义字段，支持循环读取
- \[修复] 修复草稿无法替换的问题
- \[修复] 修正模板翻译问题
- \[修复] 修复文件缓存问题
- \[修复] 修正 base URL 可能带端口的问题
- \[修复] 修复时间因子，定时发布异常问题
- \[修复] 修复LRU缓存过期时间问题
- \[修复] 修正PC+M 独立模板，移动端 URL 问题
- \[修复] 修复 XSS 安全漏洞
- \[修复] 修复导入接口中缩略图未下载的问题

## v3.4.2 `anqicms` `2024-11-29`

- \[新增] 新增自定义字段设置
- \[新增] 新增关键词提取、描述提取功能
- \[优化] API文档导入支持自动创建分类
- \[修复] 时间因子推送链接错误的问题
- \[修复] 修复多语言站点后台访问错误问题
- \[优化] 相关文档支持根据tag相关关联
- \[修复] 修复批量导入文档入库异常的问题
- \[修复] 部分情况下Markdown解析异常的问题

## v3.4.0 `anqicms` `2024-11-09`

- \[新增] 增加多语言站点功能
- \[新增] 新增支持 PayPal 收款
- \[新增] 后台增加批量快速导入文档功能
- \[新增] 增加网站安全防护功能，支持拉黑IP，自定义限流
- \[优化] 文档分类增加文档数量字段
- \[优化] 文档分类增加支持自定义字段
- \[优化] 文档分类列表支持限定条数
- \[优化] 文档列表增加支持排除指定 flag
- \[优化] 文档列表增加支持指定多分类查询
- \[优化] 文档列表调整为默认排序按 created\_time 倒叙
- \[优化] 文档、分类列表支持批量将标题添加为锚文本
- \[优化] 文档标签增加分类、Logo和内容字段
- \[优化] 文档模型增加名称字段，区别于模型标题
- \[优化] tdk标签 title增加sep和showParent设置
- \[优化] 图片资源上传功能增加gif转webp选项
- \[优化] 图片资源上传文件大于5M的调整为分片上传
- \[优化] 图片资源分类列表调整为按添加时间倒叙排序
- \[优化] 多站点功能支持快速登录子站点
- \[优化] 备份和恢复操作增加进度条显示
- \[优化] 翻译抽离为独立功能，并支持自定义第三方翻译接口
- \[修复] 修复全文索引功能部分部分关键词搜索不到内容的问题
- \[修复] 修复备份数据库因不同版本MySQL导致导入失败的问题
- \[修复] 修复某种情况下301跳转导致程序闪退的问题
- \[修复] 修复时间因子功能自动发布文章无效的问题
- \[修复] 修复翻译功能无法翻译英语外其他语种的问题
- \[修复] 修复多站点功能会出现在子站点的问题
- \[修复] 修复文档编辑界面通过右上角的按钮提交发布时间设置无效的问题

## v3.3.12 `anqicms` `2024-09-05`

本次更新主要针对大文章量进行了文档查询的优化，提高文档查询效率，降低服务器资源消耗，提升网站性能。经测试，在 1亿的文档量下，文档详情、文档列表加载速度均在1秒以内。

提示：当你的网站文档数量超过10万后，建议在后台内容设置中，关闭多分类支持、停用文档排序功能，并关闭全文搜索功能，在模板标签中，千万别使用 like 查询，以避免影响性能。

- \[优化] 数据统计详情改用文件存储，放弃数据库存储
- \[优化] 调整文档索引，改进文档查询方式，列表限制最大 1000 页翻页
- \[优化] 文档统计查询优化，当使用 Explain 分析统计数量超过10万时，不再使用 count 进行精确统计查询
- \[优化] 改进数据库表，移除MyISAM支持，仅支持InnoDB
- \[优化] 文件缓存模式下，每次启动，自动清理缓存文件

## v3.3.10 `anqicms` `2024-08-17`

- \[新增] 增加后台多语言支持
- \[新增] 文档编辑增加自定义相关文档的功能
- \[优化] 用户组支持评论免审核设置 #58
- \[优化] 优化模板编辑助手，增加更多变量支持
- \[修复] 锚文本修复，全文搜索支持分类、标签
- \[修复] 在不支持MyISAM的数据库版本上，自动使用InnoDB
- \[修复] 修复API 文章导入接口，导入草稿无法判断重复的问题
- \[修复] 修复采集功能在链接地址不规范的时候引发闪退的问题

## v3.3.8 `anqicms` `2024-06-28`

- \[优化] Sitemap 的生成支持选择指定模型、栏目、页面
- \[优化] AI写作支持Markdown生成
- \[优化] 后台分类、页面列表中增加模板命名显示
- \[优化] AI写作增加双标题功能
- \[优化] 关键词支持一键清理
- \[优化] 定期优化 MyISAM 表
- \[修复] 修复关键词删除后，无法再添加相同关键词的问题
- \[修复] AI写作插入图片功能无效的问题

## v3.3.6 `anqicms` `2024-06-02`

- \[新增] AI批量写作增加讯飞星火大模型支持
- \[优化] 优化闭站功能，调整默认闭站界面显示内容
- \[优化] 优化文档标签功能，增加批量导入标签操作
- \[修复] 修复文件缓存过期时间失效的问题
- \[修复] 修复后台文档统计数据统计不全的问题
- \[修复] 修复文档删除，Sitemap不自动更新的问题
- \[修复] 修复API发布接口发布到草稿箱无效的问题

## v3.3.5 `anqicms` `2024-05-01`

- \[新增] 网站迁移功能增加帝国CMS，增加可选迁移功能
- \[新增] 增加 图片水印功能
- \[优化] 图片资源管理增加扫描uploads目录
- \[优化] 增加站点关闭状态仅蜘蛛可见
- \[修复] 修复301功能，顶级域名无法识别跳转问题
- \[修复] 修复订单不生效问题
- \[修复] 修复svg图片后台显示错误问题

## v3.3.4 `anqicms` `2024-04-18`

- \[优化] 优化登录密码加密
- \[优化] 后台订单、提现功能优化
- \[优化] 调整后台分类显示
- \[优化] 优化邮件提醒功能，增加邮件发送场景
- \[优化] 优化文章标签，支持自定义参数
- \[修复] 修复内容Markdown转换缺失
- \[修复] 默认模板界面样式修复

## v3.3.3 `anqicms` `2024-03-13`

- \[优化] API接口文档列表和文档详情增加支持待审文档显示
- \[优化] 如果原JPEG图片的质量低于预设值，则使用原质量值
- \[修复] 修复伪静态规则使用多级分类时候内存暴涨的问题
- \[修复] 修复伪静态规则对时间支持不全面的问题
- \[修复] 修复后台蜘蛛统计存在标记错误的问题
- \[修复] 后台界面调整

## v3.3.2 `anqicms` `2024-03-10`

- \[新增] 增加 Google Indexing
- \[优化] 优化 robots.txt, 增加默认的 robots.txt
- \[优化] 优化 在线留言 后台展示，在列表中显示所有字段
- \[修复] 修复文档发布ID在某些版本的数据库下生成不正确的问题
- \[修复] 修复API接口发布文档到草稿箱无法生效的问题
- \[修复] 修复API接口文档列表无法调用自己的文档的问题

## v3.3.0 `anqicms` `2024-02-17`

- \[新增] 代码编辑界面新增代码助手
- \[优化] 底层数据结构优化，更好的支持百万级别文档，提升查询速度
- \[优化] 分离文档表，更好的支持百万级别文档
- \[优化] 更新缓存方式，支持内存缓存和文件缓存
- \[修复] 修复参数筛选功能在某种情况下路径不正确的问题
- \[修复] 修复敏感词替换会导致标签异常的问题
- \[修复] 修复URL别名大小写问题
- \[修复] 修复相关文档调用数量在边界的时候不正确的问题

## v3.2.8 `anqicms` `2023-12-18`

- \[新增] 新增静态服务器功能
- \[新增] 新增默认小程序(百度、微信、QQ、头条、支付宝小程序)
- \[新增] 新增首页TDK API，新增模型API
- \[优化] 优化多站点管理功能，仅主站显示多站点管理
- \[优化] 备份下载文件名增加网站名称前缀
- \[修复] 修复HTML缓存功能
- \[修复] 修复转移分类模型不改变的错误

## v3.2.6 `anqicms` `2023-11-30`

- \[新增] 文档模型自定义字段支持使用编辑器
- \[新增] 定时自动发送网站数据到邮箱
- \[新增] 文档列表标签支持排除栏目 excludeCategoryId
- \[新增] 用户功能支持添加自定义用户字段
- \[新增] 首页幻灯片功能，支持添加分组
- \[新增] 生成文档标题图片功能支持二级标题图片
- \[新增] 分类标签支持获取全部分类
- \[优化] 后台增加微信公众号服务器地址显示
- \[优化] 优化文档列表标签调用逻辑
- \[优化] 生成文档标题图片功能调整为按分词换行
- \[优化] 优化静态网页缓存功能，缓存更合理
- \[修复] 修复全文索引更新不及时问题
- \[修复] 修复分类标签全部调用不能区分单页面的问题
- \[修复] 图片上传功能改为不转换gif图片
- \[修复] 分类标签当获取兄弟分类时，不再包含当前分类

## v3.2.5 `anqicms` `2023-10-24`

- \[新增] 增加定时发布功能，可自动定时发布草稿箱的文档
- \[新增] 增加防采集干扰码功能
- \[新增] 导航新增支持选择文档
- \[新增] 导航新增支持三级导航
- \[新增] 增加分类显示隐藏属性
- \[优化] 优化markdown编辑器，支持插入视频
- \[优化] 后台创建新站点可选择指定模板
- \[修复] 修复后台创建的站点无法删除的问题
- \[修复] 修复文档列表标签无法使用随机排序的错误
- \[修复] 修复删除含备注的模板失败的错误
- \[修复] 修复上传模板无法创新新目录错误
- \[修复] 修复API接口分类调用错误
- \[修复] 修复默认模板一处图片显示异常

## v3.2.4 `anqicms` `2023-10-09`

- \[新增] 修复权限控制问题
- \[新增] 修复自定义伪静态规则错误

## v3.2.3 `anqicms` `2023-10-08`

- \[新增] 增加快速编辑文档支持
- \[新增] 增加后台操作新手指引
- \[新增] 增加支持Markdown编辑器
- \[新增] 图片素材支持上传视频（MP4）
- \[新增] 模板历史增加版本对比功能
- \[新增] 支持文档详情关联另一文档功能
- \[优化] 优化文档列表调用标签
- \[修复] 修复一处默认模板显示错误
- \[修复] 修复上传图片文件名大小写错误问题

## v3.2.2 `anqicms` `2023-09-25`

- \[修复] 版本升级后重启失败的问题
- \[修复] 修复多分类调用错误的问题
- \[修复] 修复内容迁移部分数据处理失败问题
- \[优化] 默认留言表单增加QQ字段
- \[修复] 修复一处默认模板显示错误

## v3.2.1 `anqicms` `2023-09-18`

- \[新增] 新增一键清理网站数据
- \[优化] 支持更多的内置联系方式
- \[修复] 修复文档关键词相关调用错误
- \[修复] 修复多分类未处理旧数据的问题

## v3.2.0 `anqicms` `2023-09-16`

- \[新增] 启用新模板为默认模板
- \[新增] 增加模型标签
- \[新增] 增加支持多语言翻译
- \[新增] 增加支持文档自定义排序
- \[新增] 增加支持文档多分类设置
- \[优化] 增加通过url token 调用文档、分类详情
- \[优化] 优化AI写作功能
- \[优化] 完善敏感词的过滤，前端页面包含敏感词自动替换为\*
- \[修复] 修复分类列表Thumb调用不生效的问题
- \[修复] 修复面包屑标签在详情界面的错误问题
- \[修复] 修复采集过滤问题
- \[修复] 修复部分标签错误

## v3.1.6 `anqicms` `2023-08-08`

- \[新增] 后台登录可关闭验证码显示
- \[优化] 重新调整默认模板，支持首页轮播图调用
- \[优化] 调整面包屑标签功能
- \[修复] 修复列表调用文档标签在翻页后无效的问题
- \[修复] 修复移除翻译错误

## v3.1.5 `anqicms` `2023-07-06`

- \[新增] Windows、MacOS版本下增加状态栏图标和相关操作
- \[新增] 增加对搜索引擎的可见性设置
- \[新增] 增加OpenAI本地配置功能，可以自行配置apiKEY
- \[新增] 增加留言表单自动回复预设邮件功能，允许给客户发送一封预设邮件
- \[优化] 优化文档时间因子功能，允许设置自动按计划更新时间
- \[优化] 优化网站留言垃圾信息检测，更严格的制度
- \[修复] 修复英文文档自动提取管检测错误的问题
- \[修复] 修复标题图片功能文字绘制越界问题，缺少默认英文字体问题
- \[修复] 修复文档Tag标签会区分大小写的问题
- \[修复] 修复相关文档标签，调用数量不足和文档重复的问题
- \[修复] 修复超过2级分类批量创建分类的时候，分类关联出错的问题
- \[修复] 修复图片压缩功能无法适配ARM架构系统的问题

## v3.1.4 `anqicms` `2023-06-17`

- \[新增] 增加文档密码功能
- \[新增] 增加静态页面缓存功能
- \[新增] 增加文档临时缓存，减轻数据库压力
- \[新增] 后台增加功能搜索功能
- \[新增] 搜索页面增加支持自定义文档模型的搜索模板功能
- \[优化] 全文索引支持指定模型和内容
- \[优化] 多站点模式下文档列表支持相关调用
- \[优化] 对于文档和分类，对于不正确的链接入口，自动301到正确的URL地址
- \[修复] 修复API接口文档详情图片显示异常问题
- \[修复] 修复文档判断已购买的逻辑问题

## v3.1.0 `anqicms` `2023-04-12`

- \[新增] 增加OpenAI生成文章功能
- \[新增] 增加违禁词过滤，首页和内容页会自动替换违禁词为星号
- \[新增] 文档列表增加支持按关键词来调用相关内容
- \[新增] 增加批量修改文档分类的功能
- \[优化] 优化文档描述提取方案
- \[优化] 优化采集和内容组合功能
- \[优化] 优化分页的时候，显示分页页码到网站标题
- \[修复] 采集插入图片无效的问题
- \[修复] 修复调用相关文档内容过少出现重复的问题
- \[修复] 修复分类只设置详情模板导致页面加载异常问题
- \[修复] 修复分类编辑内容偶尔丢失的问题
- \[修复] 修复编辑文档时，偶尔出现分类自动改变了的问题
- \[修复] 修复其他已知错误

## v3.0.7 `anqicms` `2023-03-14`

- \[新增] 增加后台上传Favicon图标
- \[新增] 增加忘记后台密码重置功能，支持txt认证和dns认证
- \[新增] 增加首页幻灯片配置和调用
- \[新增] 跨站点数据调用，需要为后台多站点管理模式创建的站点
- \[优化] 优化采集和内容组合功能
- \[修复] 修复已知错误

## v3.0.6 `anqicms` `2023-02-07`

- \[新增] 新增用户页面
- \[新增] 增加用户信息、用户组信息模板标签
- \[新增] 增加文档、评论支持按用户ID筛选
- \[新增] 增加模板标签过滤器：contain、trim、trimLeft、trimRight、replace、list、fields、count、index、replace
- \[新增] 增加 PNG/JPEG 图片压缩器，可以大幅减少图片大小。
- \[新增] 增加生成简单的标题图片功能
- \[修复] 修复安装到二级目录后，登录不正常的问题

## v3.0.5 `anqicms` `2023-01-15`

- \[新增] 文档详情支持图片 lazyload
- \[新增] 支持将AnQiCMS安装到二级目录，部分功能受限
- \[新增] 后台支持对指定文章一键翻译、伪原创操作
- \[界面] 更好功能图标
- \[修复] 修复网站迁移后，root目录不更新的问题

## v3.0.0 `anqicms` `2022-12-05`

- \[新增] 新增支持多站点模式，简化降低安装部署难度
- \[新增] 后台新增feedback提交
- \[优化] 升级功能优化，无需手动替换文件，无需手动重启
- \[新增] 增加后台重启软件应用功能
- \[新增] 新增API调用控制，可以开关API功能，API发布功能
- \[新增] 编辑器支持拖拽图片上传、截图粘贴上传
- \[新增] 新增全站替换功能
- \[修复] 修复文章采集、关键词采集配置问题
- \[修复] 修复收录详情统计异常问题。

## v2.5.4 `anqicms` `2022-11-21`

- \[新增] 优化后台用户体验
- \[新增] 调整文档模板为选择模式
- \[新增] 增加AnqiCMS官方账号登录
- \[新增] 增加模板自助上架功能
- \[新增] 增加模板一键安装功能
- \[新增] 文档自定义字段支持配置阅读权限
- \[修复] 修复演示数据导入链接异常问题
- \[修复] 修复页面文档编辑显示数据异常问题
- \[修复] 修复第三方存储配置异常问题
- \[修复] 修复分类创建在某种情况下没有选择模型的问题

## v2.5.1 `anqicms` `2022-11-13`

- \[新增] 新增支持多种采集模式（文章采集、文章组合）
- \[新增] 支持自动交换友情链接
- \[新增] 支持登录、会员管理
- \[新增] 支持微信公众号管理
- \[新增] 支持VIP管理和商品销售
- \[新增] 支持分销功能
- \[新增] 新增备份和恢复功能
- \[新增] 新增模板演示数据
- \[新增] 新增支持全文索引搜索功能
- \[新增] 还有一些调整等待您的发现

## v2.3.6 `anqicms` `2022-09-10`

- \[新增] 修复了编辑器代码模式不生效的问题
- \[新增] 图片资源管理支持修改文件名(ALT)
- \[新增] 修复dede/wordpress 迁移缩略图和分类不生效问题
- \[新增] 新增支持 pbootcms迁移到anqicms
- \[新增] 优化采集功能，增加分词功能
- \[新增] 新增支持API接口调用数据
- \[修复] 修复模板切换代码适配模式不生效的问题
- \[修复] 修复其他已知若干bug

## v2.2.9 `anqicms` `2022-08-03`

- \[新增] 采用全新的模板。
- \[新增] 支持dedecms、WordPress网站的数据迁移到anqicms。
- \[新增] 增加留言、评论防刷防御逻辑。
- \[新增] 增加支持更丰富的伪静态规则设置。
- \[新增] 支持资源云存储功能。
- \[新增] 表单类型支持文件上传。
- \[新增] 图片资源支持搜索。
- \[新增] 增加更多的文档操作选项。
- \[修复] 修复模板上传问题。
- \[修复] 其他已知问题修复。

## v2.2.5 `anqicms` `2022-07-07`

- \[新增] 首页增加缓存，加快首页展现。
- \[新增] Sitemap增加xml格式。
- \[修复] 编辑器对部分标签的支持异常情况。
- \[修复] 修复自定义URL生成不准确问题。
- \[修复] 采集器采集图片下载异常问题。
- \[修复] 其他已知问题修复。

## v2.1.9 `anqicms` `2022-06-23`

- \[新增] 增加软件自动升级功能。
- \[新增] 增加webp支持。
- \[新增] 导航增加支持自定义导航类别。
- \[新增] 必应主动推送增加 IndexNow API 支持
- \[新增] 支持自定义后台域名功能，增强后台保护。
- \[修复] 英文内容空格处理错误的问题。
- \[修复] 自定义URL在英文标题下生成错误的问题。

## v2.1.1 `anqicms` `2022-06-07`

- \[更换] 重做模板标签，移除原来的article/product标签，新增archive标签
- \[新增] 模型功能，文章、产品都按模型来生成。
- \[新增] 301跳转链接支持。
- \[新增] 默认语言包支持。
- \[新增] 支持API添加友情链接、删除友情链接接口。
- \[新增] 支持自定义后台域名功能，增强后台保护。

## v2.1.0 `anqicms` `2022-05-30`

- \[更名] 更名为 AnqiCMS。
- \[新增] 文章、产品 Tag标签功能。
- \[新增] 文章、产品 参数筛选功能。
- \[新增] 文章、产品 搜索功能。
- \[新增] 文章、产品 导入API接口。
- \[新增] 文章、产品 定时发布功能。
- \[新增] 后台编辑模板功能。
- \[更换] 全新的后台管理界面和功能，使用更方便。

## v2.0.1 `enterprise` `2022-01-20`

- \[新增] 文章内容批量替换功能。
- \[新增] 关键词自动拓词功能。
- \[新增] 文章根据关键词自动采集功能。
- \[新增] 文章内容自动伪原创功能。

## v2.0.0-alpha7 `enterprise` `2021-07-03`

- \[新增] 增加模板标签功能。
- \[新增] 增加自定义分类模板、文章模板、产品模板、页面模板功能。

## v2.0.0-alpha6 `enterprise` `2021-04-01`

- \[修复] 程序安装初始化失败问题。
- \[新增] 文章自定义参数功能。
- \[新增] 产品自定义参数功能。

## v2.0.0-alpha5 `enterprise` `2021-03-29`

- \[新增] 增加支持手机模板，支持自适应、代码适配、电脑+手机三种模板类型，支持绑定手机域名。
- \[新增] 增加蜘蛛、流量统计和配置功能。
- \[新增] 增加计划任务功能。

## v2.0.0-alpha5 `enterprise` `2021-03-23`

- \[修复] 文章详情、产品详情分类引用的bug
- \[修复] 自动锚文本功能针对文章生成应用的bug
- \[修复] interface转成指定类型时，增加错误检查
- \[修复] 修复锚文本导入或自动添加的时候，可能添加空锚文本的情况
- \[新增] 内容素材功能支持
- \[新增] 留言邮件提醒支持功能支持

## v2.0.0-alpha4 `enterprise` `2021-03-20`

- \[修复] 锚文本、在线留言分页不显示的问题
- \[修复] 上传接口地址不正确的问题
- \[修复] 相同锚文本可以重复插入
- \[新增] 关键词库支持
- \[新增] 关键词库批量导入支持
- \[新增] 发布内容快速选择关键词支持
- \[新增] 后台上传验证文件支持

## v2.0.0-alpha3 `enterprise` `2021-03-17`

- \[修复] 锚文本导出功能
- \[新增] 在线留言支持
- \[新增] 自定义留言字段支持
- \[新增] 留言内容导出支持

## v2.0.0-alpha2 `enterprise` `2021-03-02`

- \[新增] 锚文本功能的支持
- \[新增] 自动替换锚文本的支持
- \[新增] 自动提取关键词为锚文本的支持
- \[新增] 调整数据库结构，增加软删除支持
- \[新增] 自动根据标题生成拼音并更新到url\_token字段
- \[修复] 自定义url伪静态规则加载异常的bug

## v2.0.0-alpha `enterprise` `2021-02-16`

- \[新增] 企业站功能支持
- \[新增] 多模板切换功能支持
- \[新增] 后台动态设置前端基础信息
- \[新增] 自定义url伪静态规则
- \[新增] 增加单页面功能支持
- \[新增] 增加产品功能支持
- \[新增] 增加组图展示支持
- \[新增] 增加文章、产品、分类别名支持

## v1.0.0-beta `blog` `2021-01-26`

- \[修复] 安装程序报错的问题
- \[新增] 增加自动添加管理员代码
- \[新增] 安装界面增加默认值

## v1.0.0-alpha `blog` `2021-01-21`

```html
博客完善版，在基础版的基础上，增加了后台管理、seo功能等。
```

- \[新增] 增加管理后台
- \[新增] 自动提取和设置缩略图
- \[新增] sitemap自动生成
- \[新增] robots后台配置
- \[新增] 搜索引擎主动推送
- \[新增] 友情链接后台管理
- \[新增] 增加文章评论和评论管理
- \[新增] 增加闭站功能
- \[新增] 自动过滤外链
- \[新增] 自定义导航配置功能
- \[新增] 优雅的启动和重启博客

## v0.5.0 `simple` `2020-12-01`

```html
重构版本，采用iris框架重写，减少技术栈，改用iris自带的template模板引擎。实现了最基础的博客功能。
```

- \[新增] 博客底层功能
- \[新增] 发布/修改文章
- \[新增] 创建分类
- \[新增] 文章展示
- \[新增] 图片上传
- \[新增] 初始化博客
- \[新增] 页面tdk设置
- \[新增] 管理员登录/权限控制
- \[新增] pc端和移动端自适应适配

## v0.1 `2019-11-19`

```html
Gin版本，前后端分离，后端使用go、gin、gorm，前端使用Next.js。
```

- \[新增] 博客底层功能
- \[新增] 发布/修改文章
- \[新增] 创建分类
- \[新增] 文章展示
- \[新增] 图片上传
- \[新增] 初始化博客
- \[新增] 页面tdk设置
- \[新增] 管理员登录/权限控制
- \[新增] pc端和移动端自适应适配
- \[新增] 前后端分离

