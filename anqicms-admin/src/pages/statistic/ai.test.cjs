const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');

const root = path.join(__dirname, '..', '..', '..');
const read = (relative) => fs.readFileSync(path.join(root, relative), 'utf8');

const page = read('src/pages/statistic/ai.tsx');
const services = read('src/services/statistic.ts');
const routes = read('config/routes.ts');

test('AI observation page is registered under statistics', () => {
  assert.match(routes, /path: '\/statistic\/ai'/);
  assert.match(routes, /component: '@\/pages\/statistic\/ai'/);
});

test('services point at the three observation endpoints', () => {
  for (const endpoint of [
    '/statistic/geo/crawl',
    '/statistic/geo/crawl/detail',
    '/statistic/geo/referrer',
  ]) {
    assert.ok(services.includes(`url: '${endpoint}'`), `缺少 ${endpoint}`);
  }
  for (const fn of ['getGeoCrawlDaily', 'getGeoCrawlDetail', 'getGeoReferrer']) {
    assert.ok(page.includes(fn), `页面没有调用 ${fn}`);
  }
});

// 正文不写死中文：三语都要能切换，和之前的 GEO 页面护栏一致。
test('page body has no hardcoded Chinese', () => {
  assert.ok(!/[\u4e00-\u9fff]/.test(page), 'AI 观测页面出现了硬编码中文');
});

test('visit log also exposes the new observation fields', () => {
  const detail = read('src/pages/statistic/detail.tsx');
  for (const field of ['path', 'referer_source', 'bytes']) {
    assert.ok(
      detail.includes(`dataIndex: '${field}'`),
      `访问记录缺少 ${field} 列`,
    );
  }
});

test('all observation messages exist in every locale', () => {
  const keys = [
    'statistic.ai',
    'statistic.ai.crawl',
    'statistic.ai.crawl.tips',
    'statistic.ai.referrer',
    'statistic.ai.referrer.tips',
    'statistic.ai.date',
    'statistic.ai.place',
    'statistic.ai.place.all',
    'statistic.ai.place.main',
    'statistic.ai.vendor',
    'statistic.ai.kind',
    'statistic.ai.requests',
    'statistic.ai.bytes',
    'statistic.ai.codes',
    'statistic.ai.paths',
    'statistic.ai.path',
    'statistic.ai.source',
    'statistic.ai.hosts',
    'statistic.ai.kind.search',
    'statistic.ai.kind.train',
    'statistic.ai.kind.user',
    'statistic.ai.kind.other',
    'statistic.ai.source.chatgpt',
    'statistic.ai.source.perplexity',
    'statistic.ai.source.doubao',
    'statistic.ai.source.kimi',
    'statistic.ai.source.deepseek',
    'statistic.ai.source.yuanbao',
    'statistic.ai.source.claude',
    'statistic.ai.source.gemini',
    'statistic.ai.source.copilot',
    'statistic.ai.source.you',
    'statistic.ai.source.grok',
    'statistic.ai.source.yiyan',
    'statistic.ai.source.chatglm',
    'menu.statistic.ai',
  ];
  for (const locale of ['zh-CN', 'zh-TW', 'en-US']) {
    const stat = read(`src/locales/${locale}/statistic.ts`);
    const menu = read(`src/locales/${locale}/menu.ts`);
    for (const key of keys) {
      const content = key.startsWith('menu.') ? menu : stat;
      assert.ok(
        content.includes(`'${key}':`),
        `${locale} 缺少文案键 ${key}`,
      );
    }
  }
});

// 页面通过模板 key 取类别/来源文案，缺一个就只显示裸 key。
test('dynamic labels are looked up by key, not hardcoded', () => {
  assert.match(page, /id: `statistic\.ai\.kind\.\$\{kind\}`/);
  assert.match(page, /id: `statistic\.ai\.source\.\$\{source\}`/);
  assert.doesNotMatch(page, /kind === 'train' \?/);
});

// B14：爬虫 tab 支持按分站筛选，下钻抽屉展示分站标题与 link。
test('AI crawl tab supports subsite filtering and drill-down', () => {
  assert.ok(page.includes('useRemotePlaceSearch'), '未接入分站远程搜索');
  assert.ok(page.includes('filterOption={false}'), '未关闭本地过滤');
  assert.ok(page.includes('onSearch={handlePlaceSearch}'), '未接入远程关键词搜索');
  assert.ok(!page.includes("getPlaces({ show_type: 2 })"), '不应一次性拉取全部分站');
  assert.ok(page.includes('place_id'), '未把 place_id 传给后端');
  assert.ok(page.includes('statistic.ai.place.all'), '缺少全部分站筛选项');
  assert.ok(page.includes('row.place_title'), '抽屉未展示分站标题');
  assert.ok(page.includes('detail.place_link'), '抽屉未展示分站链接');
});
