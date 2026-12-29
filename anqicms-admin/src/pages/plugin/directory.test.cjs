const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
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

const compiled = buildSync({
  entryPoints: [routesFile],
  bundle: true,
  platform: 'node',
  format: 'cjs',
  write: false,
});
const routesModule = new Module(routesFile, module);
routesModule._compile(compiled.outputFiles[0].text, routesFile);
const routes = routesModule.exports.default;

const { buildPluginDirectory } = loadTs('src/pages/plugin/directory.ts');

const cardPaths = (directory) =>
  directory.cards.map((card) => card.path);

test('parent permission reveals child cards (permissionCoversPath semantics)', () => {
  const directory = buildPluginDirectory(routes, {
    superAdmin: false,
    permissions: ['/plugin/seo'],
  });
  const paths = cardPaths(directory);
  assert.ok(paths.includes('/plugin/seo/rewrite'));
  assert.ok(paths.includes('/plugin/seo/robots'));
  assert.equal(directory.categories.length, 1);
  assert.equal(directory.categories[0].name, 'seo');

  // 反向对照：旧的精确匹配权限判定看不到这张卡片
  assert.equal(['/plugin/seo'].includes('/plugin/seo/rewrite'), false);
});

test('leaf permission only reveals the matching card', () => {
  const directory = buildPluginDirectory(routes, {
    superAdmin: false,
    permissions: ['/plugin/seo/rewrite'],
  });
  assert.deepEqual(cardPaths(directory), ['/plugin/seo/rewrite']);
});

test('feature directory does not hide cards by shop mode', () => {
  const all = buildPluginDirectory(routes, {
    superAdmin: true,
    permissions: [],
  });
  const paths = cardPaths(all);
  assert.ok(paths.includes('/plugin/seo/rewrite'));
  assert.ok(paths.includes('/plugin/channel/sendmail'));
  assert.ok(paths.includes('/plugin/commerce/user'));
  assert.ok(paths.includes('/plugin/commerce/group'));
  assert.ok(paths.includes('/plugin/commerce/order'));
  assert.ok(paths.includes('/plugin/commerce/pay'));
  assert.ok(paths.includes('/plugin/commerce/finance'));
  assert.ok(paths.includes('/plugin/commerce/retailer'));
  assert.ok(paths.includes('/plugin/channel/wechat'));
  assert.ok(paths.includes('/plugin/channel/weapp'));
  // 反向对照：hideInMenu 的入口仍不生成卡片，权限过滤也仍然生效
  assert.ok(!paths.includes('/plugin/index'));
  const limited = buildPluginDirectory(routes, {
    superAdmin: false,
    permissions: ['/plugin/seo/rewrite'],
  });
  assert.deepEqual(cardPaths(limited), ['/plugin/seo/rewrite']);

  // 即使调用方仍传入旧的 shopMode 参数，目录结果也不随模式变化
  assert.deepEqual(
    cardPaths(
      buildPluginDirectory(routes, {
        superAdmin: true,
        permissions: [],
        shopMode: false,
      }),
    ),
    paths,
  );
  assert.deepEqual(
    cardPaths(
      buildPluginDirectory(routes, {
        superAdmin: true,
        permissions: [],
        shopMode: true,
      }),
    ),
    paths,
  );
});

test('buildPluginDirectory does not mutate imported routes', () => {
  const snapshot = JSON.stringify(routes);
  buildPluginDirectory(routes, {
    superAdmin: false,
    permissions: ['/plugin/seo'],
  });
  buildPluginDirectory(routes, {
    superAdmin: true,
    permissions: [],
  });
  assert.equal(JSON.stringify(routes), snapshot);
  assert.ok(!snapshot.includes('unaccessible'));
});

test('no permissions yields empty directory state', () => {
  const empty = buildPluginDirectory(routes, {
    superAdmin: false,
    permissions: [],
  });
  assert.deepEqual(empty.cards, []);
  assert.deepEqual(empty.categories, []);

  const missing = buildPluginDirectory(routes, {
    superAdmin: false,
    permissions: null,
  });
  assert.deepEqual(missing.cards, []);

  const noRoot = buildPluginDirectory([], {
    superAdmin: true,
    permissions: [],
  });
  assert.deepEqual(noRoot.cards, []);
});
