# 运行时事件统计：CDN / 反向代理部署清单

对应方案：`doc/自建统计替代Matomo方案.md` §4.2 / §9 / §10-P0。
适用对象：在 AnQiCMS 站点前挂了 CDN（或其它整页/全站缓存）时的部署与排障。

## 1. 采集端点与缓存策略

| 端点 | 方法 | 缓存要求 | 说明 |
|---|---|---|---|
| `/api/stats/collect` | POST | **禁止任何层缓存，必须回源** | 即使 CDN 开了「全站缓存」规则也要排除此路径；POST 不得命中缓存 |
| `/api/stats/pixel.gif` | GET | **不缓存 / 旁路回源** | 被 CDN 缓存会直接丢事件；默认只计显式自定义事件，不计 pageview |
| `/api/stats/tracker.js` | GET | 允许长缓存 | 响应带 `Cache-Control: public, max-age=3600`；脚本内容变更时由页面里的 `?v=` 递增失效（当前 `v=2`） |
| `/api/log` | GET | 不缓存 / 旁路回源 | 旧链路（蜘蛛与旧访问日志）保留，新采集不依赖它 |

- 回源必须保留完整 query string（tracker 的 `v=`、pixel 的事件参数都在 query 里）。
- `collect` / `pixel` 响应都带 `Cache-Control: no-store, no-cache, must-revalidate, max-age=0`，CDN 层不得覆盖该头。
- CDN 回源 Host / `X-Host` 必须能正确映射到 AnQiCMS 站点，保证 `/api/stats/*` 落在当前站点上下文（多站点尤其注意）。
- 站点配置了多个域名或「主站 + 二级目录站点」时，按站点逐一确认上述规则；`_aq_id/_aq_ses` 是 host-only cookie，多域名会拆成多个访客（v1 已接受并在指标说明中注明）。

## 2. 真实客户端 IP 与 `Safe.TrustedProxies`

- 采集端 IP 走 `provider.ClientIP(ctx, currentSite)`，与短信、限流同一口径，尊重 `Safe.TrustedProxies`。
- 在站点安全设置（`safe.trusted_proxies`，见 `config/setting.go`）中填入 CDN / 反向代理的回源出口网段（IP 或 CIDR 列表）。
  未配置时，CDN 回源会把代理 IP 当成访客 IP，导致：IP 掩码/哈希失真、`站点 + IP` 限速误伤同一出口后的所有访客。
- 常见回源头：`X-Forwarded-For`、`X-Real-IP`（以 `provider.ClientIP` 实现为准）；只信任配置了的代理网段，避免客户端伪造头绕过限速。

## 3. 开启/调整统计开关后的生效步骤

1. 后台「统计设置」保存后，服务端会调用 `RemoveHtmlCache()` 清理本站静态 HTML 缓存（`htmlcache` 插件开启时）。
2. **CDN 上的 HTML 页面不会立即更新**：需要在 CDN 控制台刷新全站 HTML 缓存，或等待缓存 TTL 过期。否则已缓存的旧 HTML 里还没有 `<script defer src="/api/stats/tracker.js?v=2" ...>`，这段时间的 PV 不会入库。
3. 确认 `GET /api/stats/tracker.js?v=2` 返回 200 且可被 CDN 缓存；`POST /api/stats/collect` 请求在 CDN 日志中显示「回源 / 未命中缓存」。
4. 打开统计设置页的「极简同意横幅」只影响前台横幅显示；开启 `require_consent` 的站点如果既不开横幅也不接外部 CMP，会出现「零事件」——请先确认同意入口可用。

## 4. 同意与隐私契约（前台/CMP 对接）

- tracker 暴露 `window._aq.consent('granted' | 'denied')`，写入 `_aq_consent` cookie（JSON：`{"v":1,"state":"...","ts":<ms>}`）；外部 CMP 可直接写同名 cookie（兼容旧版纯字符串 `granted`/`denied`）。
- 也提供 `window._aq.push([eventName, value?])` 上报自定义事件（走同一队列与限速）。
- 三种站点模式（`statistic` 设置）：
  - 默认（`require_consent=false, require_cookie_consent=false`）：不阻断采集，`consent_state=granted`；
  - `require_consent=true`（EEA/UK）：未同意前不读不写 `_aq_id/_aq_ses`、不上报任何事件；服务端只接受 `consent_state=granted`，空值/denied/cookie_free 一律丢弃；
  - `require_cookie_consent=true` 且未开 `require_consent`：未同意时走无 Cookie 口径（`consent_state=cookie_free`，不写 cookie，服务端按站点密钥 + IP + UA + 日哈希识别访客）。
- `respect_gpc=true` 时 `navigator.globalPrivacyControl === true` 的浏览器完全不采集、不弹横幅。
- `ip_mode` 默认 `mask`（IPv4 `/24`、IPv6 `/64`）；站点设置里保存有随机 `site_secret`（仅服务端使用，管理端接口不回显），用于 `ip_hash = HMAC-SHA256(site_secret, IP)` 与无 Cookie 访客哈希；**不要**把密钥写进日志或导出到外部配置。

## 5. 定时任务与数据保留

- 10 分钟任务：只重算「今天」；进程首次 / 跨日后首次任务补算昨天 + 前 3 天一次（吸收迟到事件）；迟到事件落库会标记对应 `day_key`，下一次任务补算并清除标记。
- 日报表读取路径只做 30 秒节流的「今天 + 迟到标记」补算，并带站点级互斥锁，不会因为并发打开多个报表页重复重算整段区间。
- 日任务 `CleanStatistics` 调 `CleanupStatEvents`：按 `retention_days`（默认 90，上限 365）分批删除原始事件（每批 5000，MySQL 5.7 / PostgreSQL 通用）；聚合表永久保留。
- 手动重建聚合走 `RollupStatRange`（跨度上限 370 天），建议低峰执行。

## 6. 上线验收（对应方案 §10-P0）

- [ ] 两个浏览器各产生 PV/会话，概览/页面报表数字与 `stat_event` 表对得上。
- [ ] 关闭统计开关后不再入库（上报请求返回 204 且无新行）。
- [ ] 重复 `event_id` 只计一次；CDN 缓存页两次不同 URL 访问不串 `landing_url`。
- [ ] `require_consent=false` 首访即有数；`require_consent=true` 且无同意时零事件；`window._aq.consent('granted')` 后开始采集。
- [ ] 超过限速返回 429（带 `Retry-After`）、超过 64 KB 返回 413、跨站 `Origin` / `Sec-Fetch-Site: cross-site` 返回 403。
- [ ] `pixel.gif` 不带 `event_name` 或 `event_name=pageview` 时不记 PV。
- [ ] 跨天会话日汇总可相加（sessions 只归首事件日）；MySQL 5.7 与 PostgreSQL 下清理分批都能跑通。
- [ ] 日 2 万 PV 场景下 10 分钟 rollup 耗时 < 60s（超过 20 万行/日会打印告警日志，超过 100 万行/日需改 SQL 聚合或归档/ClickHouse）。

## 7. P1 能力与运维补充（2026-12-27）

- **GeoIP 离线库**：统计设置新增 `geo_ip_backend`（`''` 关闭 / `ip2region` / `geolite2`）与 `geo_ip_path`（可绝对路径，或相对 `config.ExecPath`）：
  - `ip2region`：指向 ip2region v2 IPv4 xdb 文件，默认 `data/ip2region.xdb`；
  - `geolite2`：指向含 `GeoLite2-City-Blocks-IPv4.csv` 与 `GeoLite2-City-Locations-en.csv` 的目录，默认 `data/geolite2`；
  - 文件缺失/损坏自动降级为空（只记一次日志），不影响采集；地域维度在 rollup 时写入 `stat_geo_daily`。设备/浏览器/OS 走 `stat_device_daily`，事件明细走 `stat_event_daily`。
- **转化目标**：后台「事件与目标」页 CRUD 存 `stat_goal`，rollup 时派生 `stat_goal_daily`（按 `session_id` 去重 conversions；匹配类型 `event_match` / `url_match`（`*` 结尾前缀）/ `pageview_event`）；`/statistic/export` 支持 `overview|page|source|campaign|device|geo|event|goal|content` 的 CSV 数据导出（后端返回 `{header, content}`）。
- **身份关联（§5.3）**：登录成功（密码/短信/微信/Google/小程序/注册自动登录/邮箱验证快速登录）、留言提交（API 与模板 POST）、下单（普通订单与咨询报价转订单）都会在成功路径写入 `stat_identity`，并回填 `guestbook`/`order` 的 `visitor_hash/session_id/click_id/landing_url/utm_json/consent_state` 列；留言额外写 `generate_lead`、下单写 `order_submit` 服务端事件（同样受同意门控约束）。归因取会话内**最早**事件作为落地页/入口页，click ID/UTM 取会话内最早带归因事件，与活动报表口径一致。
  - 这些副作用的落库失败只记日志、不改变登录/留言/下单响应；`stat_identity` 可用「内容表现」页按 `page_id` 查看 PV → 留言/订单。
- **隐私请求（§8）**：统计设置页「隐私与数据请求」可清空本站原始事件（保留聚合表）以及按 `visitor_id` / `session_id` / 手机号（映射留言→身份）导出/删除（分批 `WHERE id IN (...)`，兼容 PG/MySQL 5.7）；相关接口 `POST /statistic/events/clear`、`/statistic/visitor/export`、`/statistic/visitor/delete` 已归口 `/statistic/setting` 菜单权限。
- **菜单/权限**：新增 `/statistic/audience`（`/statistic/device` + `/statistic/geo`）、`/statistic/events`（`/statistic/event` + `/statistic/goal*`）、`/statistic/realtime`（`/statistic/realtime`）、`/statistic/content`（`/statistic/content` + `/statistic/export`）。概览页实时区块改调别名 `GET /statistic/overview/realtime`（归属 overview 菜单），避免只有概览权限的非超管 403。
