const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
const fs = require('node:fs');
const { buildSync } = require('esbuild');

const bundle = buildSync({
  entryPoints: [path.join(__dirname, 'shopMode.ts')],
  bundle: true,
  write: false,
  platform: 'node',
  format: 'cjs',
}).outputFiles[0].text;
const mod = { exports: {} };
new Function('module', 'exports', 'require', bundle)(
  mod,
  mod.exports,
  require,
);
const { hideShopMenuNodes, isShopMenuPath } = mod.exports;

const buildMenu = () => [
  {
    path: '/setting',
    children: [
      { path: '/setting/system' },
      { path: '/setting/pay' },
      { path: '/setting/currency' },
    ],
  },
  {
    path: '/order',
    children: [{ path: '/order/index' }],
  },
  {
    path: '/plugin',
    children: [
      {
        path: '/plugin/commerce',
        children: [{ path: '/plugin/commerce/order' }],
      },
      {
        path: '/plugin/channel',
        children: [
          { path: '/plugin/channel/sendmail' },
          { path: '/plugin/channel/wechat' },
          { path: '/plugin/channel/weapp' },
        ],
      },
      {
        path: '/plugin/seo',
        children: [{ path: '/plugin/seo/rewrite' }],
      },
    ],
  },
];

const find = (nodes, target) => {
  for (const node of nodes || []) {
    if (node.path === target) return node;
    const hit = find(node.children, target);
    if (hit) return hit;
  }
  return null;
};

test('hideShopMenuNodes hides shop routes except the /plugin subtree', () => {
  const menu = buildMenu();
  hideShopMenuNodes(menu);

  for (const p of ['/order', '/setting/pay', '/setting/currency']) {
    assert.equal(find(menu, p).unaccessible, true, `${p} should be hidden`);
  }
  for (const p of [
    '/setting',
    '/setting/system',
    '/plugin',
    '/plugin/commerce',
    '/plugin/commerce/order',
    '/plugin/channel',
    '/plugin/channel/sendmail',
    '/plugin/channel/wechat',
    '/plugin/channel/weapp',
    '/plugin/seo/rewrite',
  ]) {
    assert.notEqual(find(menu, p).unaccessible, true, `${p} should stay visible`);
  }
  // 反向对照：这些路径确实属于商城清单，豁免是显式规则而非清单漏判
  assert.equal(isShopMenuPath('/plugin/commerce/order'), true);
  assert.equal(isShopMenuPath('/plugin/channel/wechat'), true);
  assert.equal(isShopMenuPath('/plugin/channel/weapp'), true);
});

test('isShopMenuPath keeps top-level and descendant semantics', () => {
  assert.equal(isShopMenuPath('/order', true), true);
  assert.equal(isShopMenuPath('/order/index', true), false);
  assert.equal(isShopMenuPath('/order/index'), true);
  assert.equal(isShopMenuPath('/plugin/channel/wechat'), true);
  assert.equal(isShopMenuPath('/plugin/channel/sendmail'), false);
});

test('sidebar menuDataRender still applies mode filter outside /plugin', () => {
  const appSource = fs.readFileSync(
    path.join(__dirname, '../app.tsx'),
    'utf8',
  );
  // 反向对照：锚点必须真实存在，避免断言空转
  assert.ok(appSource.includes('menuDataRender:'), 'app.tsx must have menuDataRender');
  assert.ok(
    appSource.includes('hideShopMenuNodes(menuData)'),
    'sidebar must keep mode filtering for non-plugin menus',
  );
});
