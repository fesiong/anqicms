const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

// __dirname = anqicms-admin/src/pages/dashboard/components
const adminRoot = path.join(__dirname, '../../../../');
const guideSrc = fs.readFileSync(path.join(__dirname, 'guide.tsx'), 'utf8');
const geoPageSrc = fs.readFileSync(
  path.join(adminRoot, 'src/pages/plugin/geo/index.tsx'),
  'utf8',
);
const routesSrc = fs.readFileSync(
  path.join(adminRoot, 'config/routes.ts'),
  'utf8',
);

const langs = ['zh-CN', 'zh-TW', 'en-US'];
const localeSrc = {};
for (const lang of langs) {
  localeSrc[lang] = fs.readFileSync(
    path.join(adminRoot, 'src/locales', lang, 'dashboard.ts'),
    'utf8',
  );
}
const hasKey = (lang, id) => localeSrc[lang].includes(`'${id}':`);

// 五步顺序即引导顺序，路径与 labelId 写死在这里做锚点：
// 改任一路径或顺序都要先改这里，防止悄悄跳到错误页面。
const expectedSteps = [
  ['/plugin/seo/geo?tab=setting', 'dashboard.guide.geo.step.entity'],
  ['/plugin/seo/robots', 'dashboard.guide.geo.step.robots'],
  ['/plugin/seo/jsonld', 'dashboard.guide.geo.step.jsonld'],
  ['/plugin/seo/llms', 'dashboard.guide.geo.step.llms'],
  ['/plugin/seo/geo?tab=audit', 'dashboard.guide.geo.step.audit'],
];

// 1) 两个向导版本都渲染 GEO 基线区块，且只定义一份组件（不要复制两份路径表）。
test('both guide variants render the shared geo baseline block', () => {
  assert.equal(
    (guideSrc.match(/<GeoBaselineSteps onJump=\{onJump\} \/>/g) || []).length,
    2,
    '普通版与商城版都应挂 GEO 基线五步',
  );
  assert.equal(
    (guideSrc.match(/const geoBaselineSteps = \[/g) || []).length,
    1,
    '路径表只能有一份，否则两版会不同步',
  );
});

// 2) 路径表逐条对齐预期：顺序、路径、i18n key 三者都不能错。
test('geo baseline steps match the expected order and targets', () => {
  const block = guideSrc.slice(
    guideSrc.indexOf('const geoBaselineSteps = ['),
    guideSrc.indexOf('const GeoBaselineSteps'),
  );
  const pairs = [
    ...block.matchAll(/path: '([^']+)',\s*labelId: '([^']+)'/g),
  ].map((m) => [m[1], m[2]]);
  assert.deepEqual(
    pairs,
    expectedSteps,
    '五步的路径/顺序/文案键被改动，请确认是否跳到了正确页面',
  );
});

// 3) 每一步的目标路由都必须真实存在（query 部分去掉后比对路由表）。
test('every step path resolves to a registered route', () => {
  for (const [p] of expectedSteps) {
    const routePath = p.split('?')[0];
    assert.ok(
      routesSrc.includes(`path: '${routePath}'`),
      `路由表缺少 ${routePath}`,
    );
  }
});

// 4) 实体与首次审计落到 geo 页的 deep-link tab，geo 页必须支持对应定位。
test('geo page supports tab deep links used by the baseline steps', () => {
  const deepLinks = expectedSteps
    .map(([p]) => p)
    .filter((p) => p.includes('?tab='))
    .map((p) => new URLSearchParams(p.split('?')[1]).get('tab'));
  assert.deepEqual(deepLinks, ['setting', 'audit']);
  assert.ok(
    geoPageSrc.includes("useSearchParams"),
    'geo 页未引入 useSearchParams，向导的 ?tab= 定位会失效',
  );
  for (const tab of deepLinks) {
    assert.ok(
      geoPageSrc.includes(`'${tab}'`),
      `geo 页未识别 tab=${tab}`,
    );
  }
  // geo 页用 Card 的 tabs（activeTabKey/onTabChange），不是 antd Tabs 的 activeKey；
  // 两者都能实现受控定位，断言按实际组件写法校验，避免功能正常却测试误报。
  assert.ok(
    /activeTabKey=\{activeTab\}/.test(geoPageSrc) &&
      /onTabChange=\{setActiveTab\}/.test(geoPageSrc),
    '页签未受控（activeTabKey + onTabChange），?tab= 参数不会生效',
  );
});

// 5) 标题、说明与五步文案三语齐全，英文包不留中文。
test('geo baseline copy exists in all three locales', () => {
  const ids = [
    'dashboard.guide.geo.title',
    'dashboard.guide.geo.hint',
    ...expectedSteps.map(([, id]) => id),
  ];
  for (const id of ids) {
    for (const lang of langs) {
      assert.ok(hasKey(lang, id), `${lang} 缺少键 ${id}`);
    }
  }
  const enHits = localeSrc['en-US']
    .split('\n')
    .filter((line) =>
      ids.some((id) => line.includes(`'${id}':`)),
    )
    .join('\n')
    .match(/[\u4e00-\u9fff]/g);
  assert.equal(enHits, null, 'en-US 的 GEO 基线文案仍有汉字');
});
