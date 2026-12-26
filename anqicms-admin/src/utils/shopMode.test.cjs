const { test } = require('node:test');
const assert = require('node:assert/strict');
const path = require('node:path');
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

test('hideShopMenuNodes hides shop routes recursively across three-level menus', () => {
  const menu = buildMenu();
  hideShopMenuNodes(menu);

  for (const p of [
    '/order',
    '/setting/pay',
    '/setting/currency',
    '/plugin/commerce',
    '/plugin/channel/wechat',
    '/plugin/channel/weapp',
  ]) {
    assert.equal(find(menu, p).unaccessible, true, `${p} should be hidden`);
  }
  // 父分组被隐藏后其子卡片随分组隐藏，无需逐个子节点标记
  assert.equal(
    find(menu, '/plugin/commerce').unaccessible,
    true,
    '/plugin/commerce/order is hidden by its parent',
  );
  for (const p of [
    '/setting',
    '/setting/system',
    '/plugin',
    '/plugin/channel',
    '/plugin/channel/sendmail',
    '/plugin/seo/rewrite',
  ]) {
    assert.notEqual(find(menu, p).unaccessible, true, `${p} should stay visible`);
  }
});

test('hideShopMenuNodes does not mutate isShopMenuPath top-level semantics', () => {
  assert.equal(isShopMenuPath('/order', true), true);
  assert.equal(isShopMenuPath('/order/index', true), false);
  assert.equal(isShopMenuPath('/order/index'), true);
  assert.equal(isShopMenuPath('/plugin/channel/wechat'), true);
  assert.equal(isShopMenuPath('/plugin/channel/sendmail'), false);
});