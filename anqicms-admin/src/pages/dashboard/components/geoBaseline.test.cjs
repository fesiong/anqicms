const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const { buildSync } = require('esbuild');

// __dirname = anqicms-admin/src/pages/dashboard/components
const adminRoot = path.join(__dirname, '../../../../');
const guideSrc = fs.readFileSync(path.join(__dirname, 'guide.tsx'), 'utf8');
const geoBaselineSrc = fs.readFileSync(
  path.join(__dirname, 'geoBaseline.tsx'),
  'utf8',
);
const checklistSrc = fs.readFileSync(
  path.join(__dirname, 'onboardingChecklist.tsx'),
  'utf8',
);
const geoPageSrc = fs.readFileSync(
  path.join(adminRoot, 'src/pages/plugin/geo/index.tsx'),
  'utf8',
);
const routesSrc = fs.readFileSync(
  path.join(adminRoot, 'config/routes.ts'),
  'utf8',
);

const onboardingBundle = buildSync({
  entryPoints: [path.join(adminRoot, 'src/utils/onboarding.ts')],
  bundle: true,
  write: false,
  platform: 'node',
  format: 'cjs',
}).outputFiles[0].text;
const onboardingMod = { exports: {} };
new Function('module', 'exports', 'require', onboardingBundle)(
  onboardingMod,
  onboardingMod.exports,
  require,
);
const { filterGeoBaselineSteps } = onboardingMod.exports;

const langs = ['zh-CN', 'zh-TW', 'en-US', 'ru-RU'];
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

// 1) 路径表只定义在 geoBaseline.tsx 一份：商城引导与建站清单共用。
test('geo baseline steps are defined once in geoBaseline.tsx', () => {
  assert.equal(
    (geoBaselineSrc.match(/const geoBaselineSteps(?::[^=]+)?\s*=\s*\[/g) || [])
      .length,
    1,
    '路径表只能有一份（geoBaseline.tsx）',
  );
  assert.equal(
    (guideSrc.match(/const geoBaselineSteps/g) || []).length,
    0,
    'guide.tsx 不应再自行定义路径表',
  );
  assert.equal(
    (guideSrc.match(/<GeoBaselineSteps onJump=\{onJump\} \/>/g) || []).length,
    1,
    '商城版引导应挂共享 GEO 基线五步',
  );
  assert.ok(guideSrc.includes("from './geoBaseline'"));
  assert.ok(checklistSrc.includes("from './geoBaseline'"));
  assert.ok(
    checklistSrc.includes('filterGeoBaselineSteps'),
    '建站清单的 GEO 折叠区必须按权限过滤步骤',
  );
});

// 2) 路径表逐条对齐预期：顺序、路径、i18n key 三者都不能错。
test('geo baseline steps match the expected order and targets', () => {
  const match = /const geoBaselineSteps(?::[^=]+)?\s*=\s*\[/.exec(
    geoBaselineSrc,
  );
  assert.ok(match, 'geoBaseline.tsx 缺少 geoBaselineSteps 定义');
  const block = geoBaselineSrc.slice(
    match.index,
    geoBaselineSrc.indexOf('const GeoBaselineSteps'),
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
    geoPageSrc.includes('useSearchParams'),
    'geo 页未引入 useSearchParams，向导的 ?tab= 定位会失效',
  );
  for (const tab of deepLinks) {
    assert.ok(
      geoPageSrc.includes(`'${tab}'`),
      `geo 页未识别 tab=${tab}`,
    );
  }
  // geo 页使用 antd Tabs 的受控属性（activeKey/onChange）
  assert.ok(
    /activeKey=\{activeTab\}/.test(geoPageSrc) &&
      /onChange=\{setActiveTab\}/.test(geoPageSrc) &&
      /useSearchParams/.test(geoPageSrc),
    '页签未受控（activeKey + onChange）或未读取 ?tab= 参数',
  );
});

// 5) 标题、说明与五步文案四语齐全，英文包不留中文，俄文包不留中文。
test('geo baseline copy exists in all four locales', () => {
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
  for (const lang of ['en-US', 'ru-RU']) {
    const lines = localeSrc[lang]
      .split('\n')
      .filter((line) =>
        ids.some((id) => line.includes(`'${id}':`)),
      )
      .join('\n');
    assert.equal(
      lines.match(/[\u4e00-\u9fff]/g),
      null,
      `${lang} 的 GEO 基线文案仍有汉字`,
    );
  }
});

// 6) 权限过滤前必须剥离 query：/plugin/seo/geo?tab=setting 按 /plugin/seo/geo 判定。
test('filterGeoBaselineSteps checks permission without query string', () => {
  const steps = expectedSteps.map(([p, labelId]) => ({
    path: p,
    labelId,
  }));
  const geoOnly = filterGeoBaselineSteps(steps, {
    permissions: ['/plugin/seo/geo'],
  });
  assert.deepEqual(
    geoOnly.map((step) => step.path),
    ['/plugin/seo/geo?tab=setting', '/plugin/seo/geo?tab=audit'],
    '授予 /plugin/seo/geo 后应保留带 ?tab= 的两步',
  );
  // 反向对照：不剥离 query 直接比对时这两步不会被保留
  assert.equal(
    '/plugin/seo/geo?tab=setting'.startsWith('/plugin/seo/geo/'),
    false,
  );
  assert.equal(
    filterGeoBaselineSteps(steps, { permissions: ['/setting/system'] }).length,
    0,
  );
  assert.equal(
    filterGeoBaselineSteps(steps, { superAdmin: true }).length,
    expectedSteps.length,
  );
});
