const { test } = require('node:test');
const assert = require('node:assert/strict');
const { buildSync } = require('esbuild');
const path = require('node:path');

const bundle = buildSync({
  entryPoints: [path.join(__dirname, 'menuPermission.ts')],
  bundle: true,
  write: false,
  platform: 'node',
  format: 'cjs',
}).outputFiles[0].text;
const mod = { exports: {} };
new Function('module', 'exports', 'require', bundle)(mod, mod.exports, require);
const { applyMenuPermission, permissionCoversPath } = mod.exports;

// 复刻 app.tsx 修复前的判定：只拿当前节点 path 对权限数组做精确匹配。
// 这是「反向对照」——必须证明这些场景在旧逻辑下会失败（菜单被错误隐藏），
// 否则新逻辑的护栏是空转的。
function legacyExactMatch(node, permissions) {
  return permissions.includes(node.path);
}

// 三层菜单树：/plugin（功能）→ /plugin/seo（分组）→ /plugin/seo/rewrite（叶子）
function pluginTree() {
  return {
    path: '/plugin',
    children: [
      { path: '/plugin/index' },
      {
        path: '/plugin/seo',
        children: [
          { path: '/plugin/seo/rewrite' },
          { path: '/plugin/seo/push' },
          { path: '/plugin/seo/sitemap' },
        ],
      },
      {
        path: '/plugin/system',
        children: [{ path: '/plugin/system/storage' }],
      },
    ],
  };
}

test('叶子 path 授权时，祖先分组应逐级可见', () => {
  const tree = pluginTree();
  const permissions = ['/plugin/seo/rewrite'];
  const seo = tree.children[1];
  const rewrite = seo.children[0];
  const push = seo.children[1];

  // 新逻辑：叶子授权 → seo 分组可见 → 整棵 /plugin 可见
  assert.equal(applyMenuPermission(seo, permissions), true);
  assert.equal(seo.unaccessible, false);
  assert.equal(rewrite.unaccessible, false);
  assert.equal(push.unaccessible, true, '未授权的兄弟叶子应隐藏');

  // 反向对照：旧逻辑拿分组 path 精确匹配，seo 会被判为无权限而整组隐藏
  assert.equal(
    legacyExactMatch(seo, permissions),
    false,
    '反向对照：旧精确匹配逻辑必须判 seo 分组无权限，否则本测试空转',
  );
});

test('叶子授权后，祖先链路的每个分组都被标记为可见', () => {
  const tree = pluginTree();
  const permissions = ['/plugin/seo/rewrite'];

  // 逐个二级节点判定，等价于 app.tsx 的 hasChildren 循环
  let hasChildren = false;
  for (const child of tree.children) {
    if (applyMenuPermission(child, permissions)) {
      hasChildren = true;
    }
  }
  assert.equal(hasChildren, true, '功能菜单应因某个后代授权而显示');
  assert.equal(tree.children[1].unaccessible, false, 'seo 分组可见');
  assert.equal(tree.children[2].unaccessible, true, 'system 分组无授权叶子，隐藏');
});

test('权限项本身就是父 path 时，覆盖整棵子树', () => {
  const tree = pluginTree();
  const seo = tree.children[1];
  const permissions = ['/plugin/seo'];

  assert.equal(applyMenuPermission(seo, permissions), true);
  assert.equal(seo.children[0].unaccessible, false);
  assert.equal(seo.children[1].unaccessible, false);
  assert.equal(seo.children[2].unaccessible, false);
});

test('无任何授权时，整棵子树都不可见', () => {
  const tree = pluginTree();
  let hasChildren = false;
  for (const child of tree.children) {
    if (applyMenuPermission(child, [])) {
      hasChildren = true;
    }
  }
  assert.equal(hasChildren, false);
  assert.equal(tree.children[0].unaccessible, true);
  assert.equal(tree.children[1].unaccessible, true);
});

test('前缀匹配带路径边界，不会误命中相邻分组', () => {
  assert.equal(permissionCoversPath('/plugin/seo', '/plugin/seo/rewrite'), true);
  assert.equal(permissionCoversPath('/plugin', '/plugin/seo/rewrite'), true);
  assert.equal(permissionCoversPath('/plugin/s', '/plugin/seo/rewrite'), false);
  assert.equal(permissionCoversPath('/plugin/seo', '/plugin/system/storage'), false);
  assert.equal(permissionCoversPath('', '/plugin/seo/rewrite'), false);
});

test('两级菜单（setting 型）行为与旧逻辑一致', () => {
  const setting = {
    path: '/setting',
    children: [{ path: '/setting/system' }, { path: '/setting/content' }],
  };
  const permissions = ['/setting/content'];

  assert.equal(applyMenuPermission(setting.children[0], permissions), false);
  assert.equal(applyMenuPermission(setting.children[1], permissions), true);

  // 反向对照：两级菜单里旧逻辑本来就是对的，确保改动没有破坏它
  assert.equal(legacyExactMatch(setting.children[1], permissions), true);
});
