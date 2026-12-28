const assert = require('node:assert/strict');
const fs = require('node:fs');
const Module = require('node:module');
const path = require('node:path');
const test = require('node:test');
const { buildSync } = require('esbuild');

const adminRoot = path.join(__dirname, '..', '..', '..');
const srcRoot = path.join(adminRoot, 'src');
const read = (relative) => fs.readFileSync(path.join(adminRoot, relative), 'utf8');

const loadTs = (file, cwd) => {
  const compiled = buildSync({
    entryPoints: [file],
    bundle: true,
    platform: 'node',
    format: 'cjs',
    write: false,
    absWorkingDir: cwd,
  }).outputFiles[0].text;
  const mod = new Module(file, module);
  mod._compile(compiled, file);
  return mod.exports;
};

// 从路由表取路径，避免与 routes.ts 的真实接线漂移。
const routes = loadTs(path.join(adminRoot, 'config', 'routes.ts'), adminRoot).default;
const findRoute = (routePath) => {
  const walk = (items) => {
    for (const item of items || []) {
      if (item.path === routePath) return item;
      const hit = walk(item.routes);
      if (hit) return hit;
    }
    return null;
  };
  const hit = walk(routes);
  assert.ok(hit && hit.component, `route ${routePath} is missing`);
  return hit.component;
};

const VIP_ROUTES = [
  { route: '/setting/statistic', tip: 'statistic.runtime.setting.vip-tip' },
  { route: '/plugin/seo/geo', tip: 'plugin.geo.vip-tip' },
  { route: '/statistic/attribution', tip: 'statistic.runtime.attribution.vip-tip' },
];

const componentToSource = (component) => {
  const rel = component.replace(/^@\//, 'src/').replace(/^\.\//, 'src/pages/');
  const file = path.join(adminRoot, rel);
  if (fs.existsSync(file)) return file;
  const withExt = path.join(adminRoot, `${rel}.tsx`);
  assert.ok(fs.existsSync(withExt), `missing page source for ${component}`);
  return withExt;
};

const assertVipGated = (source, tipKey) => {
  assert.match(
    source,
    /import\s+VipGate\s+from\s+['"]@\/components\/vipModal\/VipGate['"]/,
    'page must import VipGate',
  );
  assert.match(
    source,
    new RegExp(`<VipGate[\\s\\S]*?<FormattedMessage\\s+id="${tipKey}"`),
    `page must render VipGate with tip ${tipKey}`,
  );
};

test('the three VIP-only routes are wrapped by VipGate', () => {
  for (const entry of VIP_ROUTES) {
    const component = findRoute(entry.route);
    const file = componentToSource(component);
    assertVipGated(read(path.relative(adminRoot, file)), entry.tip);
  }
});

test('VipGate delegates to useVipModal and never mounts children for non-VIP', () => {
  const source = read('src/components/vipModal/VipGate.tsx');
  assert.match(source, /useVipModal\(\)/);
  assert.match(source, /if\s*\(isVip\)\s*\{\s*return\s*<>\s*\{children\}\s*<\/>;\s*\}/);
  assert.match(source, /checkVip\(\(\)\s*=>\s*\{\},\s*tip\)/);
  assert.match(source, /<VipModal\s*\/>/);
});

test('all VIP tips exist in every locale', () => {
  const localesDir = path.join(srcRoot, 'locales');
  const localeNames = ['zh-CN', 'zh-TW', 'en-US', 'ru-RU'];
  for (const locale of localeNames) {
    for (const [file, keys] of [
      ['statistic.ts', ['statistic.runtime.setting.vip-tip', 'statistic.runtime.attribution.vip-tip']],
      ['plugin.ts', ['plugin.geo.vip-tip']],
    ]) {
      const componentMessages = loadTs(
        path.join(localesDir, locale, 'component.ts'),
        adminRoot,
      ).default;
      assert.equal(
        typeof componentMessages['component.right-content.vip-tips'],
        'string',
        `[${locale}] generic VIP text did not load`,
      );
      const messages = loadTs(path.join(localesDir, locale, file), adminRoot).default;
      for (const key of keys) {
        assert.equal(typeof messages[key], 'string', `[${locale}] missing ${key}`);
        assert.ok(messages[key].length > 0, `[${locale}] empty ${key}`);
      }
    }
  }
});

test('negative control: removing VipGate makes the guard fail', () => {
  const file = componentToSource(findRoute('/setting/statistic'));
  const original = read(path.relative(adminRoot, file));
  const stripped = original.replace(/<VipGate[\s\S]*?<\/VipGate>/, '<div />');
  assert.notEqual(stripped, original, 'baseline source must contain a VipGate wrapper');
  assert.throws(
    () => assertVipGated(stripped, 'statistic.runtime.setting.vip-tip'),
    /page must render VipGate/,
  );
});
