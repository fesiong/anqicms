const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const { buildSync } = require('esbuild');

const root = path.join(__dirname, '..', '..', '..');
const read = (relative) => fs.readFileSync(path.join(root, relative), 'utf8');

// Bundle the pure helper module so its functions can be exercised in node
// without a TS runtime (same pattern as src/utils/listData.test.cjs).
const bundle = buildSync({
  entryPoints: [path.join(__dirname, 'runtimeHelpers.ts')],
  bundle: true,
  write: false,
  platform: 'node',
  format: 'cjs',
}).outputFiles[0].text;
const mod = { exports: {} };
new Function('module', 'exports', 'require', bundle)(mod, mod.exports, require);
const helpers = mod.exports;

const PAGE_FILES = [
  'overview.tsx',
  'pages.tsx',
  'sources.tsx',
  'setting.tsx',
  'audience.tsx',
  'events.tsx',
  'realtime.tsx',
  'content.tsx',
  'segments.tsx',
  'funnel.tsx',
  'sites.tsx',
  'privacy.tsx',
];
const pages = {};
for (const name of PAGE_FILES) {
  pages[name] = read(`src/pages/statistic/${name}`);
}
const helperSource = read('src/pages/statistic/runtimeHelpers.ts');
const services = read('src/services/statistic.ts');
const routes = read('config/routes.ts');
const LOCALES = ['zh-CN', 'zh-TW', 'en-US', 'ru-RU'];

test('service functions point at the runtime statistic endpoints', () => {
  const cases = [
    ['getStatisticSetting', '/statistic/setting', 'get'],
    ['saveStatisticSetting', '/statistic/setting', 'post'],
    ['getStatisticGeoIPStatus', '/statistic/geoip/status', 'get'],
    ['downloadStatisticGeoIP', '/statistic/geoip/download', 'post'],
    ['getStatisticOverview', '/statistic/overview', 'get'],
    ['getStatisticPageReport', '/statistic/page', 'get'],
    ['getStatisticSourceReport', '/statistic/source', 'get'],
    ['getStatisticCampaignReport', '/statistic/campaign', 'get'],
    ['getStatisticRealtimeReport', '/statistic/realtime', 'get'],
    ['getStatisticOverviewRealtimeReport', '/statistic/overview/realtime', 'get'],
    ['getStatisticDeviceReport', '/statistic/device', 'get'],
    ['getStatisticGeoReport', '/statistic/geo', 'get'],
    ['getStatisticEventReport', '/statistic/event', 'get'],
    ['getStatisticGoals', '/statistic/goal', 'get'],
    ['saveStatisticGoal', '/statistic/goal/save', 'post'],
    ['deleteStatisticGoal', '/statistic/goal/delete', 'post'],
    ['getStatisticGoalReport', '/statistic/goal/report', 'get'],
    ['getStatisticContentReport', '/statistic/content', 'get'],
    ['getStatisticRealtime', '/statistic/realtime', 'get'],
    ['exportStatisticVisitor', '/statistic/visitor/export', 'post'],
    ['deleteStatisticVisitor', '/statistic/visitor/delete', 'post'],
    ['clearStatisticEvents', '/statistic/events/clear', 'post'],
    ['exportStatisticReport', '/statistic/export', 'post'],
    ['getStatisticSegmentReport', '/statistic/segment/report', 'get'],
    ['getStatisticSegmentOptions', '/statistic/segment/options', 'get'],
    ['getStatisticSegmentPresets', '/statistic/segment/presets', 'get'],
    ['getStatisticFunnelTemplates', '/statistic/funnel/templates', 'get'],
    ['getStatisticFunnel', '/statistic/funnel', 'get'],
    ['getStatisticSites', '/statistic/sites', 'get'],
    ['importStatisticCdnLog', '/statistic/cdn/import', 'post'],
    ['previewStatisticVisitor', '/statistic/visitor/preview', 'post'],
  ];
  for (const [fn, endpoint, method] of cases) {
    const fnRe = new RegExp(`export async function ${fn}\\([\\s\\S]*?\\n\\}`);
    const block = services.match(fnRe);
    assert.ok(block, `services/statistic.ts missing ${fn}`);
    assert.ok(
      block[0].includes(`url: '${endpoint}'`),
      `${fn} should target ${endpoint}`,
    );
    assert.ok(
      new RegExp(`return ${method}\\(`).test(block[0]),
      `${fn} should use ${method}()` ,
    );
  }
});

test('routes.ts registers runtime statistic pages under /statistic', () => {
  const names = [
    'overview',
    'pages',
    'sources',
    'audience',
    'events',
    'realtime',
    'content',
    'segments',
    'funnel',
    'sites',
    'privacy',
  ];
  for (const name of names) {
    const routeRe = new RegExp(
      `path: '/statistic/${name}',\\s*name: '${name}',\\s*component: '@/pages/statistic/${name}'`,
    );
    assert.match(routes, routeRe, `route /statistic/${name} is not registered`);
  }
  // New routes must stay inside the parent '/statistic' block (before /account).
  const statBlock = routes.slice(
    routes.indexOf("path: '/statistic',"),
    routes.indexOf("name: 'account',"),
  );
  for (const name of names) {
    assert.ok(
      statBlock.includes(`path: '/statistic/${name}'`),
      `/statistic/${name} is not nested under /statistic`,
    );
  }
  // 统计设置已移入「设置」分组，页面路径与权限 KEY 均为 /setting/statistic。
  assert.ok(!statBlock.includes("path: '/statistic/setting'"));
  const settingBlock = routes.slice(
    routes.indexOf("path: '/setting',"),
    routes.indexOf("path: '/order',"),
  );
  assert.match(
    settingBlock,
    /path: '\/setting\/statistic',\s*name: 'statistic',\s*component: '@\/pages\/statistic\/setting'/,
    '统计设置应挂在 /setting 菜单分组下',
  );
});

test('pages wire the matching service functions', () => {
  const expectations = {
    'overview.tsx': ['getStatisticOverview', 'getStatisticOverviewRealtimeReport'],
    'pages.tsx': ['getStatisticPageReport'],
    'sources.tsx': ['getStatisticSourceReport', 'getStatisticCampaignReport'],
    'setting.tsx': [
      'getStatisticSetting',
      'saveStatisticSetting',
      'clearStatisticEvents',
      'getStatisticGeoIPStatus',
      'downloadStatisticGeoIP',
      'importStatisticCdnLog',
    ],
    'audience.tsx': ['getStatisticDeviceReport', 'getStatisticGeoReport'],
    'events.tsx': [
      'getStatisticEventReport',
      'getStatisticGoals',
      'saveStatisticGoal',
      'deleteStatisticGoal',
      'getStatisticGoalReport',
    ],
    'realtime.tsx': ['getStatisticRealtime'],
    'content.tsx': ['getStatisticContentReport'],
    'segments.tsx': [
      'getStatisticSegmentReport',
      'getStatisticSegmentOptions',
      'getStatisticSegmentPresets',
    ],
    'funnel.tsx': ['getStatisticFunnel', 'getStatisticFunnelTemplates'],
    'sites.tsx': ['getStatisticSites'],
    'privacy.tsx': [
      'previewStatisticVisitor',
      'exportStatisticVisitor',
      'deleteStatisticVisitor',
    ],
  };
  for (const [file, fns] of Object.entries(expectations)) {
    for (const fn of fns) {
      assert.ok(pages[file].includes(fn), `${file} does not call ${fn}`);
    }
  }
});

test('runtime pages have no hardcoded Chinese text', () => {
  for (const [name, source] of Object.entries(pages)) {
    assert.ok(
      !/[\u4e00-\u9fff]/.test(source),
      `${name} contains hardcoded Chinese text`,
    );
  }
  assert.ok(!/[\u4e00-\u9fff]/.test(helperSource), 'runtimeHelpers.ts has Chinese');
});

test('all message ids used by the new pages exist in all four locales', () => {
  const dynamicKeys = [
    'statistic.channel.direct',
    'statistic.channel.search',
    'statistic.channel.social',
    'statistic.channel.referral',
    'statistic.channel.campaign',
    'statistic.channel.email',
    'statistic.channel.ai',
    'statistic.runtime.setting.ip-mode.full',
    'statistic.runtime.setting.ip-mode.mask',
    'statistic.runtime.setting.ip-mode.hash_only',
    'statistic.runtime.setting.geo-ip-backend.off',
    'statistic.runtime.setting.geo-ip-backend.ip2region',
    'statistic.runtime.setting.geo-ip-backend.geolite2',
    'statistic.runtime.events.match.event_match',
    'statistic.runtime.events.match.url_match',
    'statistic.runtime.events.match.pageview_event',
    'statistic.runtime.event.pageview',
    'statistic.runtime.event.pageleave',
    'statistic.runtime.event.generate_lead',
    'statistic.runtime.event.order_submit',
    'statistic.runtime.event.qualify_lead',
    'statistic.runtime.event.disqualify_lead',
    'statistic.runtime.event.form_submit',
    'statistic.runtime.event.view_item',
    'statistic.runtime.event.add_to_cart',
    'statistic.runtime.event.begin_checkout',
    'statistic.runtime.event.purchase',
    'statistic.runtime.funnel.template.lead',
    'statistic.runtime.funnel.template.shop',
  ];
  const keys = new Set(dynamicKeys);
  const literalRe = /['"`](statistic\.[A-Za-z0-9_.-]+)['"`]/g;
  for (const name of PAGE_FILES) {
    for (const match of pages[name].matchAll(literalRe)) {
      keys.add(match[1]);
    }
  }
  assert.ok(keys.size > 50, `expected many message ids, got ${keys.size}`);

  for (const locale of LOCALES) {
    const content = read(`src/locales/${locale}/statistic.ts`);
    for (const key of keys) {
      assert.ok(
        content.includes(`'${key}':`),
        `${locale}/statistic.ts is missing ${key}`,
      );
    }
  }
});

test('menu labels exist in all four locales', () => {
  for (const locale of LOCALES) {
    const menu = read(`src/locales/${locale}/menu.ts`);
    for (const key of [
      'menu.statistic.overview',
      'menu.statistic.pages',
      'menu.statistic.sources',
      'menu.setting.statistic',
      'menu.statistic.audience',
      'menu.statistic.events',
      'menu.statistic.realtime',
      'menu.statistic.content',
      'menu.statistic.segments',
      'menu.statistic.funnel',
      'menu.statistic.sites',
      'menu.statistic.privacy',
    ]) {
      assert.ok(menu.includes(`'${key}':`), `${locale}/menu.ts is missing ${key}`);
    }
  }
});

test('overview note mentions legacy traffic source and settings link', () => {
  assert.ok(pages['overview.tsx'].includes("history.push('/setting/statistic')"));
  assert.ok(pages['overview.tsx'].includes('overview.tips'));
  const en = read('src/locales/en-US/statistic.ts');
  assert.match(en, /'statistic\.runtime\.overview\.tips':[\s\S]*?legacy Traffic analytics/);
  const zh = read('src/locales/zh-CN/statistic.ts');
  assert.match(zh, /'statistic\.runtime\.overview\.tips':[\s\S]*?流量分析/);
});

test('overview auto-refreshes realtime every 30s and cleans up', () => {
  const source = pages['overview.tsx'];
  assert.match(source, /REALTIME_INTERVAL_MS\s*=\s*30000/);
  assert.ok(source.includes('setInterval('));
  assert.ok(source.includes('clearInterval(timer)'));
});

test('pages report has server sorting, pagination and CSV header export', () => {
  const source = pages['pages.tsx'];
  const sorterCount = (source.match(/sorter:\s*true/g) || []).length;
  assert.ok(sorterCount >= 5, `expected 5 server-sort columns, got ${sorterCount}`);
  assert.ok(source.includes('buildPageQuery'));
  assert.ok(source.includes('downloadCsv'));
  assert.ok(source.includes('showSizeChanger: true'));
  assert.ok(source.includes("row.title || '-'"));
});

test('sources page renders channels, referrers and campaigns with CSV export', () => {
  const source = pages['sources.tsx'];
  assert.ok(source.includes('getStatisticSourceReport'));
  assert.ok(source.includes('getStatisticCampaignReport'));
  assert.ok(source.includes('referrer_host'));
  assert.ok(source.includes("dataIndex: 'conversions'"));
  const exportCalls = (source.match(/downloadCsv\(/g) || []).length;
  assert.ok(exportCalls >= 3, `expected 3 CSV exports, got ${exportCalls}`);
});

test('setting page submits every field and explains legacy compatibility', () => {
  const source = pages['setting.tsx'];
  for (const field of [
    'open',
    'require_consent',
    'require_cookie_consent',
    'respect_gpc',
    'ip_mode',
    'retention_days',
    'bot_filter',
    'consent_banner',
    'consent_banner_text',
    'geo_ip_backend',
    'geo_ip_path',
  ]) {
    assert.ok(
      source.includes(`name="${field}"`),
      `setting form is missing field ${field}`,
    );
  }
  assert.ok(source.includes('buildStatisticSettingPayload'));
  assert.ok(source.includes('STATISTIC_SETTING_DEFAULTS'));
  assert.ok(source.includes('min={1}'));
  assert.ok(source.includes('max={365}'));
  assert.ok(source.includes('onTabChange={() => loadSetting()}'));
  // consent banner text is bounded and the cache hint is always visible.
  assert.ok(source.includes('maxLength={200}'));
  assert.ok(source.includes('statistic.runtime.setting.html-cache-hint'));
  // Setting page keeps only site-wide raw event cleanup; visitor export/delete
  // belongs to the /statistic/privacy page and its SubBackends grant.
  assert.ok(source.includes('clearStatisticEvents'));
  assert.ok(source.includes('statistic.runtime.setting.data-cleanup'));
  for (const hook of [
    'exportStatisticVisitor',
    'deleteStatisticVisitor',
    'downloadJson',
    'hasVisitorLookup',
    'buildVisitorLookupPayload',
    'visitorForm',
  ]) {
    assert.ok(!source.includes(hook), `setting page still has ${hook}`);
  }
  const privacy = pages['privacy.tsx'];
  for (const hook of [
    'previewStatisticVisitor',
    'exportStatisticVisitor',
    'deleteStatisticVisitor',
    'buildVisitorLookupPayload',
  ]) {
    assert.ok(privacy.includes(hook), `privacy page missing ${hook}`);
  }
  const en = read('src/locales/en-US/statistic.ts');
  assert.match(en, /'statistic\.runtime\.setting\.open-off-warning':[\s\S]*?legacy Traffic analytics/);
});

test('formatDuration renders seconds and 1m 05s style durations', () => {
  const { formatDuration } = helpers;
  assert.equal(formatDuration(0), '0s');
  assert.equal(formatDuration(undefined), '0s');
  assert.equal(formatDuration(null), '0s');
  assert.equal(formatDuration(-3), '0s');
  assert.equal(formatDuration('abc'), '0s');
  assert.equal(formatDuration(5), '5s');
  assert.equal(formatDuration(65), '1m 05s');
  assert.equal(formatDuration(125.4), '2m 05s');
  assert.equal(formatDuration(3599), '59m 59s');
  assert.equal(formatDuration(3600), '1h 00m 00s');
  assert.equal(formatDuration(3661), '1h 01m 01s');
});

test('formatRate converts 0..1 ratios to percentages', () => {
  const { formatRate } = helpers;
  assert.equal(formatRate(0), '0.0%');
  assert.equal(formatRate(null), '0.0%');
  assert.equal(formatRate(undefined), '0.0%');
  assert.equal(formatRate(-0.2), '0.0%');
  assert.equal(formatRate(0.1234), '12.3%');
  assert.equal(formatRate(0.5), '50.0%');
  assert.equal(formatRate(1), '100.0%');
});

test('buildPageQuery normalizes pagination, keyword and sort', () => {
  const { buildPageQuery } = helpers;
  const defaults = buildPageQuery({
    start_date: '2026-01-01',
    end_date: '2026-01-07',
    current: 0,
    pageSize: 999,
    keyword: '   ',
  });
  assert.equal(defaults.start_date, '2026-01-01');
  assert.equal(defaults.end_date, '2026-01-07');
  assert.equal(defaults.current, 1);
  assert.equal(defaults.pageSize, 200);
  assert.equal(defaults.order_by, 'pv');
  assert.equal(defaults.order, 'desc');
  assert.equal('keyword' in defaults, false);

  const sorted = buildPageQuery({
    start_date: '2026-01-01',
    end_date: '2026-01-07',
    current: 3,
    pageSize: 50,
    keyword: ' blog ',
    sort: { visitors: 'ascend' },
  });
  assert.equal(sorted.current, 3);
  assert.equal(sorted.pageSize, 50);
  assert.equal(sorted.keyword, 'blog');
  assert.equal(sorted.order_by, 'visitors');
  assert.equal(sorted.order, 'asc');

  const desc = buildPageQuery({
    start_date: 'a',
    end_date: 'b',
    sort: { duration_sum: 'descend' },
  });
  assert.equal(desc.order_by, 'duration_sum');
  assert.equal(desc.order, 'desc');

  const unsupported = buildPageQuery({
    start_date: 'a',
    end_date: 'b',
    sort: { bounce_rate: 'descend' },
  });
  assert.equal(unsupported.order_by, 'pv');
  assert.equal(unsupported.order, 'desc');
});

test('buildOverviewTrend flattens daily rows into labeled series', () => {
  const { buildOverviewTrend } = helpers;
  const labels = { pv: 'PV', visitors: 'V', sessions: 'S' };
  const rows = buildOverviewTrend(
    [
      { date: '2026-01-01', pv: 10, visitors: 4, sessions: 5 },
      { date: '2026-01-02', pv: 20, visitors: 8, sessions: 9 },
    ],
    labels,
  );
  assert.equal(rows.length, 6);
  assert.deepEqual(rows[0], { date: '2026-01-01', name: 'PV', value: 10 });
  assert.deepEqual(rows[4], { date: '2026-01-02', name: 'V', value: 8 });
  assert.deepEqual(buildOverviewTrend(null, labels), []);
  assert.deepEqual(buildOverviewTrend([{}], labels)[0], {
    date: '',
    name: 'PV',
    value: 0,
  });
});

test('toCsv escapes commas and quotes and joins with CRLF', () => {
  const { toCsv } = helpers;
  const csv = toCsv(['a', 'b'], [
    ['x,y', 'say "hi"'],
    ['1', null],
  ]);
  assert.equal(csv, 'a,b\r\n"x,y","say ""hi"""\r\n1,');
  assert.equal(toCsv(['a'], []), 'a');
});

test('toCsv neutralizes spreadsheet formula prefixes in string cells', () => {
  const { toCsv } = helpers;
  const dangerous = ['=cmd', '+1', '-1', '@SUM', '\t=1', ' =1'];
  const lines = toCsv(
    ['value', 'kind'],
    dangerous.map((value) => [value, 'x']),
  ).split('\r\n').slice(1);
  dangerous.forEach((raw, index) => {
    const cell = lines[index].split(',')[0];
    assert.equal(
      cell,
      `'${raw}`,
      `${JSON.stringify(raw)} should be prefixed with a single quote`,
    );
    // 反向对照：未中和的原始值绝不能等于导出结果（模拟未修复的 csvCell）。
    assert.notEqual(cell, raw, 'reverse control: raw value must not pass through');
  });

  // A string that looks like a negative number is still neutralized when it is
  // a string; a real number stays numeric and is not touched.
  const mixed = toCsv(['s', 'n'], [['-123', -123], ['@x,y', 0], [42, 'a-b']]);
  assert.equal(mixed, "s,n\r\n'-123,-123\r\n\"'@x,y\",0\r\n42,a-b");

  // Escaping still applies after the prefix, and normal text is untouched.
  const quoted = toCsv(['cell'], [['="x"'], ['user@example.com'], ['hello']]);
  assert.equal(quoted, "cell\r\n\"'=\"\"x\"\"\"\r\nuser@example.com\r\nhello");
  // 反向对照：没有加前缀的普通文本不应出现单引号前缀。
  assert.ok(!quoted.includes("'user@example.com"));
  assert.ok(!quoted.includes("'hello"));
});

test('normalizeStatisticSetting mirrors backend defaults and clamps', () => {
  const { normalizeStatisticSetting, STATISTIC_SETTING_DEFAULTS } = helpers;
  assert.equal(STATISTIC_SETTING_DEFAULTS.ip_mode, 'mask');
  assert.equal(STATISTIC_SETTING_DEFAULTS.consent_banner, false);
  assert.equal(STATISTIC_SETTING_DEFAULTS.consent_banner_text, '');
  assert.equal(STATISTIC_SETTING_DEFAULTS.geo_ip_backend, '');
  assert.equal(STATISTIC_SETTING_DEFAULTS.geo_ip_path, '');
  assert.deepEqual(normalizeStatisticSetting(null), STATISTIC_SETTING_DEFAULTS);
  assert.deepEqual(normalizeStatisticSetting(undefined), STATISTIC_SETTING_DEFAULTS);
  const normalized = normalizeStatisticSetting({
    open: false,
    require_consent: 1,
    require_cookie_consent: true,
    respect_gpc: true,
    ip_mode: 'hash_only',
    retention_days: 30,
    bot_filter: false,
    consent_banner: 1,
    consent_banner_text: '  We use cookies.  ',
    geo_ip_backend: ' ip2region ',
    geo_ip_path: '  data/ip2region.xdb  ',
  });
  assert.deepEqual(normalized, {
    open: false,
    require_consent: true,
    require_cookie_consent: true,
    respect_gpc: true,
    ip_mode: 'hash_only',
    retention_days: 30,
    bot_filter: false,
    consent_banner: true,
    consent_banner_text: 'We use cookies.',
    geo_ip_backend: 'ip2region',
    geo_ip_path: 'data/ip2region.xdb',
    consent_banner_title: '',
    consent_banner_accept_text: '',
    consent_banner_deny_text: '',
    consent_banner_policy_url: '',
    consent_banner_policy_text: '',
    consent_banner_position: 'bottom',
    linker_domains: [],
    cookie_domain: '',
    report_mail_enable: false,
    report_mail_weekly: false,
  });
  assert.equal(normalizeStatisticSetting({ geo_ip_backend: 'geolite2' }).geo_ip_backend, 'geolite2');
  assert.equal(normalizeStatisticSetting({ geo_ip_backend: 'maxmind' }).geo_ip_backend, '');
  assert.equal(normalizeStatisticSetting({ geo_ip_backend: 123 }).geo_ip_backend, '');
  assert.equal(normalizeStatisticSetting({ geo_ip_path: 123 }).geo_ip_path, '');
  assert.equal(normalizeStatisticSetting({ geo_ip_path: ' /data/geoip ' }).geo_ip_path, '/data/geoip');
  assert.equal(normalizeStatisticSetting({ ip_mode: 'weird' }).ip_mode, 'mask');
  assert.equal(normalizeStatisticSetting({ ip_mode: 'full' }).ip_mode, 'full');
  assert.equal(normalizeStatisticSetting({ retention_days: 0 }).retention_days, 1);
  assert.equal(normalizeStatisticSetting({ retention_days: 999 }).retention_days, 365);
  assert.equal(normalizeStatisticSetting({ retention_days: 'x' }).retention_days, 90);

  const longText = normalizeStatisticSetting({
    consent_banner_text: `  ${'a'.repeat(250)}  `,
  }).consent_banner_text;
  assert.equal(longText.length, 200);
  // Multibyte characters count as characters, not UTF-16 code units.
  const emoji = normalizeStatisticSetting({
    consent_banner_text: '😀'.repeat(201),
  }).consent_banner_text;
  assert.equal(Array.from(emoji).length, 200);
  // 反向对照：超长原文不会被原样提交。
  assert.notEqual(longText, 'a'.repeat(250));
  assert.equal(
    normalizeStatisticSetting({ consent_banner_text: 123 }).consent_banner_text,
    '',
  );
});

test('buildStatisticSettingPayload always submits all fields and drops secrets', () => {
  const { buildStatisticSettingPayload } = helpers;
  const payload = buildStatisticSettingPayload({
    open: true,
    require_consent: false,
    require_cookie_consent: false,
    respect_gpc: false,
    ip_mode: 'mask',
    retention_days: 14,
    bot_filter: true,
    consent_banner: true,
    consent_banner_text: ' cookies ok ',
    geo_ip_backend: 'geolite2',
    geo_ip_path: ' /data/geoip ',
    consent_banner_title: ' Hi ',
    consent_banner_accept_text: ' OK ',
    consent_banner_deny_text: ' NO ',
    consent_banner_policy_url: ' https://example.com/privacy ',
    consent_banner_policy_text: ' PP ',
    consent_banner_position: 'top',
    linker_domains: ['Shop.Example.com', 'shop.example.com', ''],
    cookie_domain: ' .Example.com ',
    report_mail_enable: 1,
    report_mail_weekly: true,
    extra_unknown: 'ignored',
    site_secret: 'must-never-be-sent',
  });
  assert.deepEqual(Object.keys(payload).sort(), [
    'bot_filter',
    'consent_banner',
    'consent_banner_accept_text',
    'consent_banner_deny_text',
    'consent_banner_policy_text',
    'consent_banner_policy_url',
    'consent_banner_position',
    'consent_banner_text',
    'consent_banner_title',
    'cookie_domain',
    'geo_ip_backend',
    'geo_ip_path',
    'ip_mode',
    'linker_domains',
    'open',
    'report_mail_enable',
    'report_mail_weekly',
    'require_consent',
    'require_cookie_consent',
    'respect_gpc',
    'retention_days',
  ]);
  assert.equal(payload.ip_mode, 'mask');
  assert.equal(payload.retention_days, 14);
  assert.equal(payload.consent_banner, true);
  assert.equal(payload.consent_banner_text, 'cookies ok');
  assert.equal(payload.geo_ip_backend, 'geolite2');
  assert.equal(payload.geo_ip_path, '/data/geoip');
  assert.equal(payload.consent_banner_title, 'Hi');
  assert.equal(payload.consent_banner_accept_text, 'OK');
  assert.equal(payload.consent_banner_position, 'top');
  // 域名归一化：小写 + 去重 + 去空。
  assert.deepEqual(payload.linker_domains, ['shop.example.com']);
  assert.equal(payload.cookie_domain, '.example.com');
  assert.equal(payload.report_mail_enable, true);
  assert.equal(payload.report_mail_weekly, true);
  assert.equal('site_secret' in payload, false);
  assert.equal('extra_unknown' in payload, false);
  // 反向对照：即使调用方把 site_secret 混进表单值，payload 序列化后也不包含它。
  assert.ok(!JSON.stringify(payload).includes('must-never-be-sent'));
});

test('the four statistic locales share the exact same key set with no duplicates', () => {
  const keyRe = /^\s*'(statistic\.[^']+)':/gm;
  const sets = {};
  for (const locale of LOCALES) {
    const content = read(`src/locales/${locale}/statistic.ts`);
    const keys = [...content.matchAll(keyRe)].map((m) => m[1]);
    const duplicates = keys.filter((key, index) => keys.indexOf(key) !== index);
    assert.deepEqual(duplicates, [], `${locale}/statistic.ts has duplicate keys`);
    sets[locale] = new Set(keys);
  }
  const base = [...sets['zh-CN']].sort();
  for (const locale of LOCALES) {
    const current = [...sets[locale]].sort();
    assert.deepEqual(
      current,
      base,
      `${locale}/statistic.ts key set differs from zh-CN`,
    );
  }
  // 反向对照：新增的同意横幅/缓存提示 key 必须真实存在，防止正则失配空转。
  for (const key of [
    'statistic.runtime.setting.consent-banner',
    'statistic.runtime.setting.consent-banner-hint',
    'statistic.runtime.setting.consent-banner-text',
    'statistic.runtime.setting.html-cache-hint',
    'statistic.runtime.setting.geo-ip-backend',
    'statistic.runtime.setting.geo-ip-backend-hint',
    'statistic.runtime.setting.geo-ip-path',
    'statistic.runtime.setting.geo-ip-path-hint',
    'statistic.runtime.setting.data-cleanup',
    'statistic.runtime.setting.visitor-export',
    'statistic.runtime.setting.visitor-delete',
    'statistic.runtime.audience.tips',
    'statistic.runtime.events.match.event_match',
    'statistic.runtime.events.match.url_match',
    'statistic.runtime.events.match.pageview_event',
    'statistic.runtime.event.pageview',
    'statistic.runtime.event.pageleave',
    'statistic.runtime.realtime.pause',
    'statistic.runtime.realtime.ip-mask-note',
    'statistic.runtime.content.page-id',
  ]) {
    assert.ok(sets['zh-CN'].has(key), `zh-CN missing ${key}`);
  }
});

test('buildStatisticRangeQuery trims date bounds', () => {
  const { buildStatisticRangeQuery } = helpers;
  assert.deepEqual(
    buildStatisticRangeQuery({ start_date: ' 2026-01-01 ', end_date: '2026-01-07' }),
    { start_date: '2026-01-01', end_date: '2026-01-07' },
  );
  assert.deepEqual(buildStatisticRangeQuery(), {
    start_date: '',
    end_date: '',
  });
});

test('displayDash and audience CSV row builders format metric tables', () => {
  const {
    displayDash,
    buildDeviceCsvRows,
    buildGeoCsvRows,
  } = helpers;
  assert.equal(displayDash(null), '-');
  assert.equal(displayDash(undefined), '-');
  assert.equal(displayDash('   '), '-');
  assert.equal(displayDash(0), '0');
  assert.equal(displayDash(' mobile '), 'mobile');

  assert.deepEqual(
    buildDeviceCsvRows(
      [
        { device: 'mobile', pv: 5, visitors: 3 },
        {},
      ],
      'device',
    ),
    [
      ['mobile', 5, 3],
      ['-', 0, 0],
    ],
  );
  assert.deepEqual(
    buildDeviceCsvRows([{ browser: 'Chrome', pv: '9', visitors: 2 }], 'browser'),
    [['Chrome', 9, 2]],
  );
  assert.deepEqual(
    buildDeviceCsvRows([{ os: 'iOS', pv: 4, visitors: null }], 'os'),
    [['iOS', 4, 0]],
  );
  assert.deepEqual(buildDeviceCsvRows(null, 'device'), []);

  const geo = [
    { country: 'CN', region: 'ZJ', city: 'Hangzhou', pv: 8, visitors: 4 },
    { country: 'US', region: '', city: '', pv: 2, visitors: 1 },
  ];
  assert.deepEqual(buildGeoCsvRows(geo, 'country'), [
    ['CN', 8, 4],
    ['US', 2, 1],
  ]);
  assert.deepEqual(buildGeoCsvRows(geo, 'region'), [
    ['ZJ', 8, 4],
    ['-', 2, 1],
  ]);
  assert.deepEqual(buildGeoCsvRows(geo, 'city'), [
    ['Hangzhou', 8, 4],
    ['-', 2, 1],
  ]);
  assert.deepEqual(buildGeoCsvRows(undefined, 'city'), []);
});

test('goal payload normalization and report merge follow the API contract', () => {
  const {
    GOAL_MATCH_TYPES,
    normalizeGoalMatchType,
    buildGoalSavePayload,
    mergeGoalReport,
  } = helpers;
  assert.deepEqual(GOAL_MATCH_TYPES, [
    'event_match',
    'url_match',
    'pageview_event',
  ]);
  assert.equal(normalizeGoalMatchType('url_match'), 'url_match');
  assert.equal(normalizeGoalMatchType('pageview_event'), 'pageview_event');
  assert.equal(normalizeGoalMatchType('weird'), 'event_match');
  assert.equal(normalizeGoalMatchType(undefined), 'event_match');

  const create = buildGoalSavePayload({
    name: '  Lead  ',
    match_type: 'url_match',
    pattern: ' /docs/* ',
    value: '12.9',
    active: false,
    id: 0,
  });
  assert.deepEqual(create, {
    name: 'Lead',
    match_type: 'url_match',
    pattern: '/docs/*',
    value: 12,
    active: false,
  });
  assert.equal('id' in create, false);

  const update = buildGoalSavePayload({
    id: '7',
    name: 'Goal',
    match_type: 'weird',
    pattern: 'generate_lead',
    value: -3,
  });
  assert.equal(update.id, 7);
  assert.equal(update.match_type, 'event_match');
  assert.equal(update.value, 0);
  assert.equal(update.active, true);

  const merged = mergeGoalReport(
    [
      { id: 1, name: 'A', match_type: 'event_match', pattern: 'x', value: 5, active: true },
      { id: 2, name: 'B', match_type: 'url_match', pattern: '/b', value: 0, active: false },
    ],
    [
      {
        goal_id: 1,
        name: 'A',
        match_type: 'event_match',
        pattern: 'x',
        active: true,
        conversions: 3,
        visitors: 2,
        value_sum: 15,
      },
      {
        goal_id: 9,
        name: 'Orphan',
        match_type: 'weird',
        pattern: '/x',
        active: false,
        conversions: 1,
        visitors: 1,
        value_sum: 0,
      },
    ],
  );
  assert.equal(merged.length, 3);
  assert.equal(merged[0].conversions, 3);
  assert.equal(merged[0].visitors, 2);
  assert.equal(merged[0].value_sum, 15);
  assert.equal(merged[1].conversions, 0);
  assert.equal(merged[1].value_sum, 0);
  assert.equal(merged[2].id, 9);
  assert.equal(merged[2].name, 'Orphan');
  assert.equal(merged[2].match_type, 'event_match');
  assert.equal(merged[2].active, false);
  assert.equal(merged[2].conversions, 1);
  assert.deepEqual(mergeGoalReport(null, null), []);
});

test('event and goal CSV row builders format report rows', () => {
  const { buildEventCsvRows, buildGoalReportCsvRows } = helpers;
  assert.deepEqual(
    buildEventCsvRows([
      { event_name: 'generate_lead', count: 3, visitors: 2, value_sum: 10 },
      {},
    ]),
    [
      ['generate_lead', 3, 2, 10],
      ['-', 0, 0, 0],
    ],
  );
  assert.deepEqual(buildEventCsvRows(null), []);

  assert.deepEqual(
    buildGoalReportCsvRows([
      {
        name: 'A',
        match_type: 'url_match',
        pattern: '/x',
        active: true,
        conversions: 1,
        visitors: 1,
        value_sum: 5,
      },
      {
        name: '',
        match_type: 'event_match',
        pattern: 'e',
        active: false,
        conversions: 0,
        visitors: 0,
        value_sum: 0,
      },
    ]),
    [
      ['A', 'url_match', '/x', 1, 1, 1, 5],
      ['-', 'event_match', 'e', 0, 0, 0, 0],
    ],
  );
  assert.deepEqual(buildGoalReportCsvRows(undefined), []);
});

test('buildRealtimeQuery restricts windows and clamps the limit', () => {
  const {
    REALTIME_MINUTE_OPTIONS,
    REALTIME_DEFAULT_LIMIT,
    REALTIME_DEFAULT_MINUTES,
    buildRealtimeQuery,
  } = helpers;
  assert.deepEqual(REALTIME_MINUTE_OPTIONS, [5, 15, 30, 60]);
  assert.equal(REALTIME_DEFAULT_MINUTES, 5);
  assert.equal(REALTIME_DEFAULT_LIMIT, 50);
  assert.deepEqual(buildRealtimeQuery(), { minutes: 5, limit: 50 });
  assert.deepEqual(buildRealtimeQuery({ minutes: 60, limit: 80 }), {
    minutes: 60,
    limit: 80,
  });
  assert.deepEqual(buildRealtimeQuery({ minutes: 10, limit: 0 }), {
    minutes: 5,
    limit: 1,
  });
  assert.deepEqual(buildRealtimeQuery({ minutes: 15, limit: 999 }), {
    minutes: 15,
    limit: 200,
  });
  assert.deepEqual(buildRealtimeQuery({ minutes: 'x', limit: 'abc' }), {
    minutes: 5,
    limit: 50,
  });
});

test('buildContentQuery paginates, filters keywords and sorts content fields', () => {
  const { CONTENT_SORT_FIELDS, buildContentQuery } = helpers;
  assert.deepEqual(CONTENT_SORT_FIELDS, ['pv', 'visitors', 'leads', 'orders']);
  const defaults = buildContentQuery({
    start_date: '2026-01-01',
    end_date: '2026-01-07',
    current: 0,
    pageSize: 999,
    keyword: '   ',
  });
  assert.deepEqual(defaults, {
    start_date: '2026-01-01',
    end_date: '2026-01-07',
    current: 1,
    pageSize: 200,
    order_by: 'pv',
    order: 'desc',
  });
  assert.equal('keyword' in defaults, false);

  const sorted = buildContentQuery({
    start_date: '2026-01-01',
    end_date: '2026-01-07',
    current: 3,
    pageSize: 50,
    keyword: ' docs ',
    sort: { leads: 'ascend' },
  });
  assert.equal(sorted.current, 3);
  assert.equal(sorted.pageSize, 50);
  assert.equal(sorted.keyword, 'docs');
  assert.equal(sorted.order_by, 'leads');
  assert.equal(sorted.order, 'asc');

  const desc = buildContentQuery({
    start_date: 'a',
    end_date: 'b',
    sort: { orders: 'descend' },
  });
  assert.equal(desc.order_by, 'orders');
  assert.equal(desc.order, 'desc');

  const unsupported = buildContentQuery({
    start_date: 'a',
    end_date: 'b',
    sort: { bounce_rate: 'descend' },
  });
  assert.equal(unsupported.order_by, 'pv');
  assert.equal(unsupported.order, 'desc');
});

test('content title fallback and CSV rows include all metrics', () => {
  const { contentDisplayTitle, buildContentCsvRows } = helpers;
  assert.equal(contentDisplayTitle({ title: ' Doc ', url_path: '/doc' }), 'Doc');
  assert.equal(contentDisplayTitle({ title: '  ', url_path: '/doc' }), '/doc');
  assert.equal(contentDisplayTitle({}), '-');
  assert.equal(contentDisplayTitle(null), '-');

  assert.deepEqual(
    buildContentCsvRows([
      { page_id: 3, url_path: '/p', title: '', pv: 10, visitors: 4, leads: 1, orders: 2 },
      null,
    ]),
    [
      ['/p', '/p', 3, 10, 4, 1, 2],
      ['-', '-', 0, 0, 0, 0, 0],
    ],
  );
  assert.deepEqual(buildContentCsvRows(undefined), []);
});

test('visitor lookup payload requires at least one identifier', () => {
  const {
    buildVisitorLookupPayload,
    hasVisitorLookup,
    formatVisitorExportJson,
    downloadJson,
    downloadCsv,
  } = helpers;
  assert.deepEqual(buildVisitorLookupPayload({ visitor_id: 123, session_id: ' s ', phone: ' 138 ', extra: 'x' }), {
    visitor_id: '123',
    visitor_hash: '',
    session_id: 's',
    phone: '138',
  });
  assert.deepEqual(buildVisitorLookupPayload(), {
    visitor_id: '',
    visitor_hash: '',
    session_id: '',
    phone: '',
  });
  assert.equal(hasVisitorLookup({}), false);
  assert.equal(hasVisitorLookup({ phone: '   ' }), false);
  assert.equal(hasVisitorLookup(buildVisitorLookupPayload({ session_id: 's1' })), true);
  assert.equal(hasVisitorLookup(buildVisitorLookupPayload({ visitor_hash: 'h' })), true);
  assert.equal(hasVisitorLookup(buildVisitorLookupPayload({ visitor_id: 9 })), true);

  const json = formatVisitorExportJson({ events: [], total_events: 0 });
  assert.ok(json.includes('\n  "events": []'));
  assert.deepEqual(JSON.parse(json), { events: [], total_events: 0 });
  assert.equal(formatVisitorExportJson(undefined), 'null');
  // 反向对照：Node 环境没有 document/Blob 时下载 helper 必须安全返回 false。
  assert.equal(typeof document, 'undefined');
  assert.equal(downloadJson('visitor.json', { a: 1 }), false);
  assert.equal(downloadCsv('rows.csv', ['a'], [[1]]), false);
});

test('P1 pages expose expected UI wiring and realtime polling cleans up', () => {
  const audience = pages['audience.tsx'];
  assert.ok(audience.includes('getStatisticDeviceReport'));
  assert.ok(audience.includes('getStatisticGeoReport'));
  assert.ok(audience.includes('Tabs'));
  assert.ok(audience.includes('downloadCsv'));
  for (const key of ['devices', 'browsers', 'os', 'countries', 'regions', 'cities']) {
    assert.ok(audience.includes(`key: '${key}'`), `audience missing tab ${key}`);
  }

  const events = pages['events.tsx'];
  for (const field of ['name', 'match_type', 'pattern', 'value', 'active']) {
    assert.ok(
      events.includes(`name="${field}"`),
      `events goal form missing field ${field}`,
    );
  }
  assert.ok(events.includes('buildGoalSavePayload'));
  assert.ok(events.includes('saveStatisticGoal'));
  assert.ok(events.includes('deleteStatisticGoal'));
  assert.ok(events.includes('Modal.confirm'));
  assert.ok(events.includes('downloadCsv'));

  const realtime = pages['realtime.tsx'];
  const intervalMatch = realtime.match(
    /REALTIME_POLL_INTERVAL_MS\s*=\s*(\d+)/,
  );
  assert.ok(intervalMatch, 'realtime poll interval constant missing');
  const intervalMs = Number(intervalMatch[1]);
  assert.ok(
    intervalMs >= 10000 && intervalMs <= 15000,
    `realtime interval should be 10-15s, got ${intervalMs}`,
  );
  assert.ok(realtime.includes('setInterval('));
  assert.ok(realtime.includes('clearInterval(timer)'));
  assert.ok(realtime.includes('REALTIME_MINUTE_OPTIONS'));
  assert.ok(realtime.includes('statistic.runtime.realtime.pause'));
  assert.ok(realtime.includes('statistic.runtime.realtime.ip-mask-note'));

  const content = pages['content.tsx'];
  const contentSorters = (content.match(/sorter:\s*true/g) || []).length;
  assert.ok(contentSorters >= 4, `expected 4 content sorters, got ${contentSorters}`);
  assert.ok(content.includes('ProTable'));
  assert.ok(content.includes('buildContentQuery'));
  assert.ok(content.includes('exportStatisticReport'));
  assert.ok(content.includes('downloadCsv'));
  assert.ok(content.includes('showSizeChanger: true'));
});

test('built-in events map to localized readable labels', () => {
  const {
    STAT_EVENT_LABEL_KEYS,
    statEventLabelKey,
    statEventLabel,
    statEventDisplay,
    buildEventCsvRows,
  } = helpers;
  // 每个内置事件在四种语言里都有非空可读名，且不等于原始事件名。
  const localeContents = {};
  for (const locale of LOCALES) {
    localeContents[locale] = read(`src/locales/${locale}/statistic.ts`);
  }
  for (const [eventName, key] of Object.entries(STAT_EVENT_LABEL_KEYS)) {
    assert.equal(statEventLabelKey(eventName), key);
    for (const locale of LOCALES) {
      const match = localeContents[locale].match(
        new RegExp(`'${key}':\\s*'([^']+)'`),
      );
      assert.ok(match, `${locale} missing label for ${eventName}`);
      assert.notEqual(
        match[1].trim(),
        eventName,
        `${locale} label for ${eventName} must differ from the raw name`,
      );
    }
  }
  const zh = localeContents['zh-CN'];
  const zhLabel = (key, fallback) => {
    const match = zh.match(new RegExp(`'${key}':\\s*'([^']+)'`));
    return match ? match[1] : fallback;
  };
  // pageview / pageleave 不再原样展示（用户截图里的两个事件）。
  assert.equal(statEventLabelKey(' PageLeave '), 'statistic.runtime.event.pageleave');
  assert.equal(statEventLabel('pageview', zhLabel), '页面浏览');
  assert.equal(statEventLabel('pageleave', zhLabel), '页面离开');
  assert.equal(statEventDisplay('pageview', zhLabel), '页面浏览 (pageview)');
  // 自定义事件保留原名。
  assert.equal(statEventLabelKey('signup'), '');
  assert.equal(statEventLabel('signup', zhLabel), 'signup');
  assert.equal(statEventDisplay('signup', zhLabel), 'signup');
  // 空值仍显示 "-"。
  assert.equal(statEventLabel('', zhLabel), '-');
  assert.equal(statEventDisplay(null, zhLabel), '-');
  // 反向对照：未映射的事件名绝不会被翻译成可读名。
  assert.notEqual(statEventLabel('pageview', zhLabel), 'pageview');
  assert.equal(statEventLabel('custom_click', () => 'SHOULD_NOT_APPLY'), 'custom_click');
  // CSV 可按映射输出，默认仍保留原始事件名。
  assert.deepEqual(
    buildEventCsvRows(
      [{ event_name: 'pageview', count: 1, visitors: 1, value_sum: 0 }],
      (value) => statEventDisplay(value, zhLabel),
    ),
    [['页面浏览 (pageview)', 1, 1, 0]],
  );
  // 页面接线：实时表 / 事件明细 / 漏斗均走映射 helper，不再直接渲染原始 event_name。
  assert.ok(pages['overview.tsx'].includes('statEventLabel('));
  assert.ok(pages['realtime.tsx'].includes('statEventLabel('));
  assert.ok(pages['events.tsx'].includes('statEventDisplay('));
  assert.ok(pages['funnel.tsx'].includes('statEventLabel('));
  assert.ok(!pages['realtime.tsx'].includes('displayDash(row?.event_name)'));
  assert.ok(!pages['events.tsx'].includes('displayDash(row?.event_name)'));
});
