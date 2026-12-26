const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const Module = require('node:module');
const { buildSync } = require('esbuild');

const adminRoot = path.join(__dirname, '../../../');
const routesFile = path.join(adminRoot, 'config/routes.ts');

function loadTs(relPath) {
  const filename = path.join(adminRoot, relPath);
  const compiled = buildSync({
    entryPoints: [filename],
    bundle: true,
    platform: 'node',
    format: 'cjs',
    write: false,
  });
  const m = new Module(filename, module);
  m.filename = filename;
  m.paths = Module._nodeModulePaths(path.dirname(filename));
  m._compile(compiled.outputFiles[0].text, filename);
  const exp = m.exports;
  const namedKeys = Object.keys(exp).filter(
    (key) => key !== '__esModule' && key !== 'default',
  );
  if (exp.default !== undefined && namedKeys.length === 0) {
    return exp.default;
  }
  return exp;
}

const routes = (() => {
  const compiled = buildSync({
    entryPoints: [routesFile],
    bundle: true,
    platform: 'node',
    format: 'cjs',
    write: false,
  });
  const m = new Module(routesFile, module);
  m._compile(compiled.outputFiles[0].text, routesFile);
  return m.exports.default;
})();

const menuSearch = loadTs('src/components/HeaderSearch/menuSearch.ts');
const searchIndex = loadTs('src/components/HeaderSearch/searchIndex.ts');
const shopMode = loadTs('src/utils/shopMode.ts');
const zhSearch = loadTs('src/locales/zh-CN/search.ts');

const { isShopMenuPath, SHOP_TOP_GROUPS } = shopMode;
const {
  buildSearchEntries,
  filterSearchEntries,
  getRecommendedEntries,
  getRecentEntries,
  matchSearchEntries,
  resolveSearchOption,
  searchAliasKey,
  TASK_ENTRIES,
} = searchIndex;

const items = menuSearch.collectSearchItems(
  routes,
  (names) => names[names.length - 1],
);
const entries = buildSearchEntries({
  items,
  resolveMessage: (id) => zhSearch[id],
});
const allPaths = entries.map((entry) => entry.path);

const collectRouteNodes = (list, out = []) => {
  for (const item of list || []) {
    if (!item) continue;
    if (item.path) out.push(item);
    if (Array.isArray(item.routes)) collectRouteNodes(item.routes, out);
  }
  return out;
};
const routeNodes = collectRouteNodes(routes);
const routePaths = new Set(routeNodes.map((node) => node.path));

test('alias keys map to real routes and task entries exist', () => {
  const aliasKeys = Object.keys(zhSearch).filter((key) =>
    key.startsWith('search.alias.'),
  );
  assert.ok(aliasKeys.length >= 19, 'alias table should be populated');
  for (const key of aliasKeys) {
    const routePath =
      '/' + key.slice('search.alias.'.length).split('.').join('/');
    assert.ok(
      routePaths.has(routePath),
      `别名 ${key} 指向不存在的路由 ${routePath}`,
    );
  }
  for (const task of TASK_ENTRIES) {
    assert.ok(routePaths.has(task.path), `任务入口 ${task.path} 不存在`);
  }
});

test('natural-language task words hit the expected entries', () => {
  assert.equal(matchSearchEntries(entries, '写文章')[0]?.path, '/archive/detail');
  assert.equal(matchSearchEntries(entries, '写文档')[0]?.path, '/archive/detail');
  assert.equal(matchSearchEntries(entries, '网站名称')[0]?.path, '/setting/system');
  assert.equal(matchSearchEntries(entries, '换主题')[0]?.path, '/design/index');
  assert.equal(matchSearchEntries(entries, '首页标题')[0]?.path, '/setting/tdk');
  assert.equal(matchSearchEntries(entries, 'TDK')[0]?.path, '/setting/tdk');
  assert.equal(matchSearchEntries(entries, '').length, 0);
  assert.equal(matchSearchEntries(entries, '绝对不可能存在的功能').length, 0);
});

test('permission filtering hides unauthorized entries before matching', () => {
  // 反向对照：未过滤集合里有这些受限项
  assert.ok(allPaths.includes('/archive/detail'));
  assert.ok(allPaths.includes('/setting/system'));

  const filtered = filterSearchEntries(entries, {
    superAdmin: false,
    permissions: ['/archive/list'],
    shopMode: false,
  });
  const paths = filtered.map((entry) => entry.path);
  assert.ok(paths.includes('/archive/list'));
  assert.ok(!paths.includes('/archive/detail'));
  assert.ok(!paths.includes('/setting/system'));
  assert.equal(matchSearchEntries(filtered, '写文章').length, 0);

  // 父级授权覆盖其下子路径（permissionCoversPath 边界）
  const parentGrant = filterSearchEntries(entries, {
    superAdmin: false,
    permissions: ['/plugin/seo'],
    shopMode: false,
  });
  assert.ok(
    parentGrant.some((entry) => entry.path === '/plugin/seo/rewrite'),
  );

  const superAll = filterSearchEntries(entries, {
    superAdmin: true,
    permissions: [],
    shopMode: false,
  });
  assert.ok(superAll.some((entry) => entry.path === '/setting/system'));
});

test('authOnly entries survive missing permissions and resolveSearchOption is filtered', () => {
  const noPerm = filterSearchEntries(entries, {
    superAdmin: false,
    permissions: [],
    shopMode: false,
  });
  assert.deepEqual(
    noPerm.map((entry) => entry.path),
    ['/plugin/index'],
  );
  const anon = filterSearchEntries(entries, {
    superAdmin: false,
    permissions: null,
    shopMode: false,
  });
  assert.deepEqual(
    anon.map((entry) => entry.path),
    ['/plugin/index'],
  );

  // 未过滤 entries 里能找到 /setting/system；过滤后 resolveSearchOption 不再回退全量集合
  assert.equal(
    resolveSearchOption('/setting/system', entries)?.path,
    '/setting/system',
  );
  assert.equal(resolveSearchOption('/setting/system', noPerm), undefined);
  assert.equal(
    resolveSearchOption('/plugin/index', noPerm)?.path,
    '/plugin/index',
  );
});

test('mode filter removes shop-only entries in content mode and keeps them in shop mode', () => {
  const shopOnlyFixtures = [
    '/setting/pay',
    '/order/index',
    '/product/index',
    '/plugin/commerce/order',
    '/plugin/channel/wechat',
  ];
  for (const p of shopOnlyFixtures) {
    assert.ok(allPaths.includes(p), `fixture must contain ${p}`);
  }

  const normal = filterSearchEntries(entries, {
    superAdmin: true,
    permissions: [],
    shopMode: false,
  }).map((entry) => entry.path);
  for (const p of shopOnlyFixtures) {
    assert.ok(!normal.includes(p), `${p} must be hidden in content mode`);
  }
  assert.ok(normal.includes('/setting/system'));
  assert.ok(normal.includes('/plugin/seo/rewrite'));
  assert.ok(normal.includes('/plugin/index'));

  const shop = filterSearchEntries(entries, {
    superAdmin: true,
    permissions: [],
    shopMode: true,
  }).map((entry) => entry.path);
  for (const p of shopOnlyFixtures) {
    assert.ok(shop.includes(p), `${p} must be visible in shop mode`);
  }
});

test('isShopMenuPath covers all shop top-group descendants and type:shop routes', () => {
  const topGroupNodes = routeNodes.filter((node) =>
    SHOP_TOP_GROUPS.some(
      (group) =>
        node.path === group || node.path.startsWith(group + '/'),
    ),
  );
  assert.ok(topGroupNodes.length > 0);
  for (const node of topGroupNodes) {
    assert.equal(
      isShopMenuPath(node.path),
      true,
      `${node.path} under shop top group should be shop path`,
    );
  }

  const shopTyped = routeNodes.filter((node) => node.type === 'shop');
  assert.ok(shopTyped.length > 0, 'routes should include type:shop entries');
  for (const node of shopTyped) {
    assert.equal(isShopMenuPath(node.path), true, `${node.path} type:shop`);
  }

  for (const node of routeNodes.filter(
    (item) =>
      item.path === '/plugin/commerce' ||
      (item.path || '').startsWith('/plugin/commerce/'),
  )) {
    assert.equal(isShopMenuPath(node.path), true, `${node.path} commerce`);
  }

  // 反例：非商城分组与共享页不能被误伤
  assert.equal(isShopMenuPath('/plugin/channel/sendmail'), false);
  assert.equal(isShopMenuPath('/plugin/seo/rewrite'), false);
  assert.equal(isShopMenuPath('/setting/system'), false);
  assert.equal(isShopMenuPath('/setting/pay?tab=1'), true);
  // 顶级调用保持现状：只精确命中顶级分组
  assert.equal(isShopMenuPath('/order', true), true);
  assert.equal(isShopMenuPath('/order/index', true), false);
});

test('recommended and recent entries respect permission and mode filters', () => {
  const normalContext = {
    superAdmin: false,
    permissions: ['/setting/system'],
    shopMode: false,
  };
  const recommended = getRecommendedEntries(entries, normalContext);
  const recommendedPaths = recommended.map((entry) => entry.path);
  // /plugin/index 是 authOnly，仍可见；/setting/tdk、/archive/detail 无权限被过滤
  assert.deepEqual(recommendedPaths, ['/setting/system', '/plugin/index']);

  const shopRecommended = getRecommendedEntries(entries, {
    superAdmin: true,
    permissions: [],
    shopMode: true,
  });
  assert.deepEqual(shopRecommended, []);

  const recent = getRecentEntries(
    ['/setting/system', '/setting/tdk', '/unknown/path', '/plugin/index'],
    entries,
    normalContext,
  );
  assert.deepEqual(
    recent.map((entry) => entry.path),
    ['/setting/system', '/plugin/index'],
  );
});

test('searchAliasKey maps route paths to locale keys', () => {
  assert.equal(searchAliasKey('/setting/system'), 'search.alias.setting.system');
  assert.equal(
    searchAliasKey('/plugin/seo/rewrite'),
    'search.alias.plugin.seo.rewrite',
  );
});

test('all four locales provide the same search alias keys', () => {
  const baseKeys = Object.keys(zhSearch).sort();
  assert.ok(baseKeys.length > 0);
  for (const lang of ['zh-TW', 'en-US', 'ru-RU']) {
    const localeMap = loadTs(`src/locales/${lang}/search.ts`);
    const keys = Object.keys(localeMap).sort();
    assert.deepEqual(keys, baseKeys, `${lang} search keys differ from zh-CN`);
    for (const key of keys) {
      assert.ok(
        typeof localeMap[key] === 'string' && localeMap[key].trim().length > 0,
        `${lang} ${key} is empty`,
      );
    }
  }
});

test('missing aliases fall back to title/path matching without crashing', () => {
  const entriesWithoutAliases = buildSearchEntries({
    items: [
      { path: '/setting/system', title: '全局设置', parents: [] },
      { path: '/plugin/index', title: '功能列表', parents: [] },
    ],
    resolveMessage: () => undefined,
  });
  assert.equal(matchSearchEntries(entriesWithoutAliases, '全局')[0].path, '/setting/system');
  assert.equal(matchSearchEntries(entriesWithoutAliases, '设置')[0].path, '/setting/system');
  assert.equal(matchSearchEntries(entriesWithoutAliases, '网站名称').length, 0);
});
