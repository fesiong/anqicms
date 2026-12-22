const { test } = require('node:test');
const assert = require('node:assert/strict');
const { buildSync } = require('esbuild');
const path = require('node:path');

const bundle = buildSync({
  entryPoints: [path.join(__dirname, 'utils.ts')],
  bundle: true,
  write: false,
  platform: 'node',
  format: 'cjs',
}).outputFiles[0].text;

const mod = { exports: {} };
new Function('module', 'exports', 'require', bundle)(mod, mod.exports, require);
const {
  formatGeoRate,
  formatGeoRatio,
  formatGeoCount,
  formatGeoDeltaPP,
  serializeGeoFilters,
  buildGeoExportUrl,
  isSafeHttpUrl,
  platformLabel,
  formatGeoTimestamp,
  defaultGeoDateRange,
  formatSiteTime,
  getSiteDateRange,
  buildDrillParams,
  mergeDrillFilters,
} = mod.exports;

// 筛选参数序列化：undefined / null / 空串剔除；0 / false / 数组保留。
test('serializeGeoFilters drops empty values but keeps falsy numbers', () => {
  const out = serializeGeoFilters({
    keyword: 'ai',
    empty: '',
    nil: null,
    undef: undefined,
    zero: 0,
    flag: false,
    platforms: ['gpt', 'deepseek'],
  });
  assert.deepEqual(out, {
    keyword: 'ai',
    zero: 0,
    flag: false,
    platforms: ['gpt', 'deepseek'],
  });
});

// 比率：分母 0、样本不足、rate 缺失或 metric 为空一律 '-'，绝不显示 0%。
test('formatGeoRate shows dash when denominator is zero or insufficient', () => {
  assert.equal(formatGeoRate(null), '-');
  assert.equal(formatGeoRate(undefined), '-');
  assert.equal(formatGeoRate({ denominator: 0, numerator: 0, rate: 0 }), '-');
  assert.equal(formatGeoRate({ denominator: 5, insufficient: true, rate: 0.8 }), '-');
  assert.equal(formatGeoRate({ denominator: 5, rate: null }), '-');
});

test('formatGeoRate renders a normal percent with one decimal', () => {
  assert.equal(formatGeoRate({ denominator: 120, numerator: 60, rate: 0.5 }), '50.0%');
  assert.equal(formatGeoRate({ denominator: 3, numerator: 1, rate: 0.3333333 }), '33.3%');
});

// 分子/分母展示：分母 0 时 '-'。
test('formatGeoRatio shows dash for zero denominator', () => {
  assert.equal(formatGeoRatio(null), '-');
  assert.equal(formatGeoRatio({ denominator: 0 }), '-');
  assert.equal(formatGeoRatio({ numerator: 60, denominator: 120 }), '60/120');
});

test('formatGeoCount handles null undefined NaN', () => {
  assert.equal(formatGeoCount(null), '-');
  assert.equal(formatGeoCount(undefined), '-');
  assert.equal(formatGeoCount(NaN), '-');
  assert.equal(formatGeoCount(7), '7');
});

test('formatGeoDeltaPP signs positives and keeps negatives plain', () => {
  assert.equal(formatGeoDeltaPP(null), '-');
  assert.equal(formatGeoDeltaPP(1.2), '+1.2');
  assert.equal(formatGeoDeltaPP(-0.8), '-0.8');
  assert.equal(formatGeoDeltaPP(0), '0.0');
});

// CSV 下载 URL：无有效参数时只返回端点；数组逐项展开；空值不进查询串。
test('buildGeoExportUrl builds query string and omits empty values', () => {
  assert.equal(buildGeoExportUrl('/plugin/geo/questions/export', {}), '/plugin/geo/questions/export');
  const url = buildGeoExportUrl('/plugin/geo/questions/export', {
    keyword: '品牌',
    status: '',
    platforms: ['gpt', 'deepseek'],
  });
  const parsed = new URL(url, 'http://x');
  assert.equal(parsed.pathname, '/plugin/geo/questions/export');
  assert.deepEqual(parsed.searchParams.getAll('platforms'), ['gpt', 'deepseek']);
  assert.equal(parsed.searchParams.get('keyword'), '品牌');
  assert.equal(parsed.searchParams.get('status'), null);
});

// 安全 URL：仅 http/https；javascript:/data:/ftp/空串/非法协议一律拒绝。
test('isSafeHttpUrl accepts only http and https', () => {
  assert.equal(isSafeHttpUrl('https://example.com/a'), true);
  assert.equal(isSafeHttpUrl('http://example.com/a?b=1'), true);
  assert.equal(isSafeHttpUrl('javascript:alert(1)'), false);
  assert.equal(isSafeHttpUrl('data:text/html,<script>'), false);
  assert.equal(isSafeHttpUrl('ftp://example.com'), false);
  assert.equal(isSafeHttpUrl(''), false);
  assert.equal(isSafeHttpUrl(null), false);
  assert.equal(isSafeHttpUrl(undefined), false);
});

test('platformLabel prefers configured label and falls back to key', () => {
  const platforms = [{ key: 'gpt', label: 'ChatGPT' }];
  assert.equal(platformLabel(platforms, 'gpt'), 'ChatGPT');
  assert.equal(platformLabel(platforms, 'deepseek'), 'deepseek');
  assert.equal(platformLabel(undefined, 'gpt'), 'gpt');
});

test('formatGeoTimestamp renders valid epoch and dash for empty', () => {
  assert.equal(formatGeoTimestamp(0), '-');
  assert.equal(formatGeoTimestamp(null), '-');
  const out = formatGeoTimestamp(1700000000);
  assert.match(out, /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}$/);
});

test('defaultGeoDateRange returns inclusive 30-day YYYY-MM-DD range', () => {
  const [from, to] = defaultGeoDateRange();
  assert.match(from, /^\d{4}-\d{2}-\d{2}$/);
  assert.match(to, /^\d{4}-\d{2}-\d{2}$/);
  assert.ok(from <= to);
});

// 1700000000 = 2023-11-14 22:13:20 UTC；不同站点时区落到不同本地日期 / 小时。
test('formatSiteTime renders in the given site timezone, not browser local', () => {
  const ts = 1700000000;
  assert.equal(formatSiteTime(ts, 'UTC'), '2023-11-14 22:13');
  assert.equal(formatSiteTime(ts, 'Asia/Shanghai'), '2023-11-15 06:13');
  assert.equal(formatSiteTime(ts, 'America/New_York'), '2023-11-14 17:13');
  assert.equal(formatSiteTime(ts, 'Asia/Shanghai', 'date'), '2023-11-15');
  assert.equal(formatSiteTime(0, 'UTC'), '-');
  assert.equal(formatSiteTime(null, 'UTC'), '-');
  assert.equal(formatSiteTime(undefined, 'UTC'), '-');
});

test('getSiteDateRange returns inclusive 30-day window aligned to site timezone', () => {
  const [from, to] = getSiteDateRange(1700000000, 'UTC', 30);
  assert.equal(to, '2023-11-14');
  assert.equal(from, '2023-10-16');
  // 站点时区跨日：UTC 晚上对应上海次日，范围右端应取上海本地日期。
  const [shFrom, shTo] = getSiteDateRange(1700000000, 'Asia/Shanghai', 30);
  assert.equal(shTo, '2023-11-15');
  assert.equal(shFrom, '2023-10-17');
  // 单边缺省：now 为空时回退当前时间，仍返回合法闭区间。
  const [fallbackFrom, fallbackTo] = getSiteDateRange(null, undefined, 30);
  assert.match(fallbackFrom, /^\d{4}-\d{2}-\d{2}$/);
  assert.match(fallbackTo, /^\d{4}-\d{2}-\d{2}$/);
  assert.ok(fallbackFrom <= fallbackTo);
});

test('buildDrillParams keeps base filters, range and extra without dropping fields', () => {
  const out = buildDrillParams(
    { platform: 'doubao', locale: 'zh-CN' },
    { date_from: '2026-11-23', date_to: '2026-12-22' },
    { brand_mentioned: 1, locale: '' },
  );
  assert.deepEqual(out, {
    platform: 'doubao',
    locale: 'zh-CN',
    date_from: '2026-11-23',
    date_to: '2026-12-22',
    brand_mentioned: 1,
  });
  // extra 同名键覆盖基础值；空值不写入。
  const overridden = buildDrillParams(
    { place_id: 3 },
    null,
    { place_id: 7, business_id: null, tag: undefined },
  );
  assert.deepEqual(overridden, { place_id: 7 });
});

test('mergeDrillFilters preserves previous non-empty filters and drops empty incoming', () => {
  const merged = mergeDrillFilters({ a: 1, b: '', keep: 0 }, { b: 2, c: null, d: 'x' });
  assert.deepEqual(merged, { a: 1, b: 2, keep: 0, d: 'x' });
});
