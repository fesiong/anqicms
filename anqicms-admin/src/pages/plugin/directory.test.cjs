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
    shopMode: false,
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
    shopMode: false,
  });
  assert.deepEqual(cardPaths(directory), ['/plugin/seo/rewrite']);
});

test('super admin skips permission but not the content-mode filter', () => {
  const normal = buildPluginDirectory(routes, {
    superAdmin: true,
    permissions: [],
    shopMode: false,
  });
  const normalPaths = cardPaths(normal);
  assert.ok(normalPaths.includes('/plugin/seo/rewrite'));
  assert.ok(normalPaths.includes('/plugin/channel/sendmail'));
  assert.ok(!normalPaths.includes('/plugin/commerce/order'));
  assert.ok(!normalPaths.includes('/plugin/commerce/user'));
  assert.ok(!normalPaths.includes('/plugin/channel/wechat'));
  assert.ok(!normalPaths.includes('/plugin/channel/weapp'));
  assert.ok(!normalPaths.includes('/plugin/index'));

  const shop = buildPluginDirectory(routes, {
    superAdmin: true,
    permissions: [],
    shopMode: true,
  });
  const shopPaths = cardPaths(shop);
  assert.ok(shopPaths.includes('/plugin/commerce/order'));
  assert.ok(shopPaths.includes('/plugin/commerce/user'));
  assert.ok(shopPaths.includes('/plugin/channel/wechat'));
  assert.ok(shopPaths.includes('/plugin/channel/weapp'));
});

test('buildPluginDirectory does not mutate imported routes', () => {
  const snapshot = JSON.stringify(routes);
  buildPluginDirectory(routes, {
    superAdmin: false,
    permissions: ['/plugin/seo'],
    shopMode: false,
  });
  buildPluginDirectory(routes, {
    superAdmin: true,
    permissions: [],
    shopMode: false,
  });
  assert.equal(JSON.stringify(routes), snapshot);
  assert.ok(!snapshot.includes('unaccessible'));
});

test('no permissions yields empty directory state', () => {
  const empty = buildPluginDirectory(routes, {
    superAdmin: false,
    permissions: [],
    shopMode: false,
  });
  assert.deepEqual(empty.cards, []);
  assert.deepEqual(empty.categories, []);

  const missing = buildPluginDirectory(routes, {
    superAdmin: false,
    permissions: null,
    shopMode: false,
  });
  assert.deepEqual(missing.cards, []);

  const noRoot = buildPluginDirectory([], {
    superAdmin: true,
    permissions: [],
    shopMode: true,
  });
  assert.deepEqual(noRoot.cards, []);
});
