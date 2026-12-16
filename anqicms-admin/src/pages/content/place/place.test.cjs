const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const Module = require('node:module');
const path = require('node:path');
const { buildSync } = require('esbuild');

const pageDir = __dirname;
const adminRoot = path.join(__dirname, '../../../..');
const backendRoot = path.join(adminRoot, '..');

function compileTs(file) {
  const compiled = buildSync({
    entryPoints: [file],
    bundle: true,
    platform: 'node',
    format: 'cjs',
    write: false,
  });
  const mod = new Module(file, module);
  mod._compile(compiled.outputFiles[0].text, file);
  return mod.exports;
}

const utils = compileTs(path.join(pageDir, 'utils.ts'));
const pageFiles = [
  'batch.tsx',
  'business.tsx',
  'region.tsx',
  'index.tsx',
  'utils.ts',
  'components/setting/index.tsx',
  'components/regionPicker/index.tsx',
  'components/regionSearchSelect/index.tsx',
];
const sourceOf = (name) => fs.readFileSync(path.join(pageDir, name), 'utf8');

test('batch payload helpers keep dry_run, trim theme and omit empty domain_mode', () => {
  const regions = [11, 12];
  const bizIds = [21];
  const preview = utils.buildBatchGeneratePayload({
    regions,
    bizIds,
    theme: '  theme-a  ',
    publish: true,
    dryRun: true,
  });
  assert.deepEqual(preview, {
    regions: [11, 12],
    biz_ids: [21],
    theme: 'theme-a',
    publish: true,
    dry_run: true,
  });
  assert.equal('domain_mode' in preview, false);

  regions.push(99);
  bizIds.push(88);
  assert.deepEqual(preview.regions, [11, 12], 'input arrays must be copied');
  assert.deepEqual(preview.biz_ids, [21], 'input arrays must be copied');

  const execute = utils.buildBatchGeneratePayload({
    regions: [1],
    bizIds: [2],
    theme: '   ',
    publish: false,
    dryRun: false,
    domainMode: ' directory ',
  });
  assert.deepEqual(execute, {
    regions: [1],
    biz_ids: [2],
    theme: '',
    publish: false,
    dry_run: false,
    domain_mode: 'directory',
  });
  assert.deepEqual(
    utils.buildBatchDeletePayload({
      regions: [1],
      bizIds: [2],
      confirm: false,
    }),
    { regions: [1], biz_ids: [2], confirm: false },
  );
});

test('async batch result detection separates queued tasks from sync results', () => {
  assert.equal(
    utils.isAsyncBatchResult({ task_id: 't1', will_create: 120 }),
    true,
  );
  assert.equal(
    utils.isAsyncBatchResult({
      task_id: 't1',
      will_create: 120,
      created: 0,
      deleted: 0,
      failed: [],
    }),
    true,
  );
  assert.equal(
    utils.isAsyncBatchResult({
      task_id: 't1',
      will_create: 2,
      created: 2,
      failed: [],
    }),
    false,
    'sync result with created rows is not async',
  );
  assert.equal(
    utils.isAsyncBatchResult({
      task_id: 't1',
      will_create: 2,
      created: 1,
      failed: [{ region_id: 1 }],
    }),
    false,
    'sync result with failures is not async',
  );
  assert.equal(utils.isAsyncBatchResult({ will_create: 2 }), false);
  assert.equal(
    utils.isAsyncBatchResult({ task_id: 't1', will_create: 0, created: 0 }),
    false,
  );
  assert.equal(
    utils.isAsyncBatchResult({ task_id: 't1', will_create: 2, deleted: 1 }),
    false,
  );
  assert.equal(utils.isAsyncBatchResult(null), false);
});

test('frozen counting and task terminal status helpers', () => {
  assert.equal(
    utils.countFrozenItems([
      { frozen: true },
      { frozen: false },
      { frozen: true },
      null,
    ]),
    2,
  );
  assert.equal(utils.countFrozenItems(undefined), 0);
  assert.equal(utils.isBatchTaskTerminal('done'), true);
  assert.equal(utils.isBatchTaskTerminal('failed'), true);
  assert.equal(utils.isBatchTaskTerminal('pending'), false);
  assert.equal(utils.isBatchTaskTerminal('running'), false);
});

test('place setting merge preserves fetched fields and full form snapshot', () => {
  const setting = {
    fields: [{ field_name: 'phone' }],
    open: true,
    subsite_llms: false,
    expiry_gone: 7,
  };
  const formValues = {
    open: false,
    batch_theme: 'theme-a',
    subsite_json_ld: false,
  };
  const values = {
    open: true,
    fields: [],
  };
  const merged = utils.mergePlaceSettingPayload(setting, formValues, values);
  assert.deepEqual(merged, {
    fields: [],
    open: true,
    subsite_llms: false,
    expiry_gone: 7,
    batch_theme: 'theme-a',
    subsite_json_ld: false,
  });
  assert.deepEqual(setting.fields, [{ field_name: 'phone' }]);
});

function extractArrowFn(src, name) {
  const start = src.indexOf(`const ${name} =`);
  if (start < 0) return '';
  const next = src.indexOf('\n  const ', start + 10);
  return src.slice(start, next < 0 ? src.length : next);
}

function checkBatchSource(src) {
  const failures = [];
  const expect = (cond, msg) => {
    if (!cond) failures.push(msg);
  };
  const preview = extractArrowFn(src, 'handlePreviewGenerate');
  const execute = extractArrowFn(src, 'runExecuteGenerate');
  const polling = extractArrowFn(src, 'startPolling');
  const delPreview = extractArrowFn(src, 'handlePreviewDelete');
  const delExecute = extractArrowFn(src, 'runExecuteDelete');
  const delConfirm = extractArrowFn(src, 'handleConfirmDelete');

  expect(preview.length > 0, 'missing handlePreviewGenerate');
  expect(/dryRun:\s*true/.test(preview), 'preview must pass dryRun true');
  expect(/batchGeneratePlaces\(/.test(preview), 'preview must call batchGeneratePlaces');

  expect(execute.length > 0, 'missing runExecuteGenerate');
  expect(/dryRun:\s*false/.test(execute), 'execute must pass dryRun false');
  expect(/isAsyncBatchResult\(data\)/.test(execute), 'execute must detect async result');
  expect(/startPolling\(/.test(execute), 'execute must poll async tasks');

  expect(/getBatchGenerateStatus\(/.test(polling), 'polling must call getBatchGenerateStatus');
  expect(/1500/.test(polling), 'polling interval must be 1500ms');
  expect(/isBatchTaskTerminal\(/.test(polling), 'polling must stop on terminal status');

  expect(/confirm:\s*false/.test(delPreview), 'delete preview must pass confirm false');
  expect(/confirm:\s*true/.test(delExecute), 'delete execute must pass confirm true');
  expect(/countFrozenItems\(items\)/.test(delConfirm), 'delete confirm must count frozen items');
  expect(/frozen > 0/.test(delConfirm), 'delete confirm must warn before deleting frozen items');
  expect(
    (delConfirm.match(/Modal\.confirm\(/g) || []).length >= 2,
    'delete confirm must require second confirmation',
  );
  return failures;
}

test('batch page previews with DryRun then executes, polls async task and double-confirms delete', () => {
  const src = sourceOf('batch.tsx');
  assert.deepEqual(checkBatchSource(src), []);

  // 反向对照：每处关键流转改坏后护栏都必须变红
  assert.deepEqual(
    checkBatchSource(src.replace('dryRun: true', 'dryRun: false')),
    ['preview must pass dryRun true'],
  );
  assert.ok(
    checkBatchSource(src.replace(/dryRun:\s*false/, 'dryRun: true')).length > 0,
  );
  assert.ok(checkBatchSource(src.replace('isAsyncBatchResult(data)', 'false')).length > 0);
  assert.ok(checkBatchSource(src.replace('getBatchGenerateStatus(', 'noop(')).length > 0);
  assert.ok(checkBatchSource(src.replace('confirm: true', 'confirm: false')).length > 0);
  assert.ok(checkBatchSource(src.replace('countFrozenItems(items)', '0')).length > 0);
  assert.ok(checkBatchSource(src.replace('frozen > 0', 'false')).length > 0);
});

function checkSettingSource(src) {
  const failures = [];
  const expect = (cond, msg) => {
    if (!cond) failures.push(msg);
  };
  expect(
    /formRef\.current\?\.getFieldsValue\(true\)/.test(src),
    'setting submit must read full form snapshot with getFieldsValue(true)',
  );
  expect(
    /mergePlaceSettingPayload\(setting,\s*formValues,\s*values\)/.test(src),
    'setting submit must merge fetched setting with form values',
  );
  expect(/savePlaceSetting\(postData\)/.test(src), 'setting submit must post merged payload');
  for (const field of [
    'batch_theme',
    'subsite_json_ld',
    'subsite_llms',
    'area_sites_page',
    'expiry_noindex',
    'expiry_gone',
  ]) {
    expect(new RegExp(`name="${field}"`).test(src), `missing setting field ${field}`);
  }
  return failures;
}

test('place setting page submits every field and exposes new switches', () => {
  const src = sourceOf('components/setting/index.tsx');
  assert.deepEqual(checkSettingSource(src), []);

  assert.ok(
    checkSettingSource(src.replace('getFieldsValue(true)', 'getFieldsValue()')).length > 0,
  );
  assert.ok(
    checkSettingSource(src.replace('savePlaceSetting(postData)', 'savePlaceSetting(values)'))
      .length > 0,
  );
  assert.ok(checkSettingSource(src.replace('name="expiry_gone"', 'name="removed"')).length > 0);
});

function checkPlaceIndexSource(src) {
  const failures = [];
  const expect = (cond, msg) => {
    if (!cond) failures.push(msg);
  };
  expect(/deletePlace\(\{/.test(src), 'place list must call deletePlace');
  expect(!/deleteCategory/.test(src), 'place list must not call deleteCategory');
  for (const col of ['biz_id', 'region_id', 'level', 'published']) {
    expect(
      new RegExp(`dataIndex:\\s*'${col}'`).test(src),
      `missing place list column ${col}`,
    );
  }
  for (const routePath of [
    '/archive/place/region',
    '/archive/place/business',
    '/archive/place/batch',
  ]) {
    expect(
      src.includes(`history.push('${routePath}')`),
      `missing navigation to ${routePath}`,
    );
  }
  expect(/frozen_at/.test(src), 'published column must show frozen tag');
  return failures;
}

test('place list filters station columns, navigates to sub pages and deletes places', () => {
  const src = sourceOf('index.tsx');
  assert.deepEqual(checkPlaceIndexSource(src), []);

  assert.ok(
    checkPlaceIndexSource(src.replace(/deletePlace\(\{/g, 'deleteCategory({')).length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(src.replace("dataIndex: 'published'", "dataIndex: 'publish'"))
      .length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(src.replace("history.push('/archive/place/batch')", 'noop()'))
      .length > 0,
  );
});

function stripComments(src) {
  return src
    .replace(/\/\*[\s\S]*?\*\//g, '')
    .replace(/(^|[^:])\/\/.*$/gm, '$1');
}

function cjkHits(src) {
  return stripComments(src).match(/[\u4e00-\u9fff]+/g) || [];
}

test('place pages carry no hardcoded CJK text outside comments', () => {
  for (const name of pageFiles) {
    const hits = cjkHits(sourceOf(name));
    assert.equal(hits.length, 0, `${name} has hardcoded CJK: ${hits.slice(0, 3).join(',')}`);
  }
  assert.ok(cjkHits("const label = '中文';").length > 0, 'reverse control');
});

function collectPlaceKeys() {
  const keys = new Set();
  for (const name of pageFiles) {
    const matches = sourceOf(name).match(/content\.place\.[A-Za-z0-9_.-]+/g) || [];
    for (const key of matches) {
      if (!key.endsWith('.')) {
        keys.add(key);
      }
    }
  }
  // 模板拼接的动态键（静态正则抓不到后缀），逐个列全
  for (const key of [
    'content.place.level.0',
    'content.place.level.1',
    'content.place.level.2',
    'content.place.region.level.0',
    'content.place.region.level.1',
    'content.place.region.level.2',
    'content.place.region.level.3',
  ]) {
    keys.add(key);
  }
  return [...keys].sort();
}

const contentLocales = {};
const menuLocales = {};
for (const lang of ['zh-CN', 'zh-TW', 'en-US']) {
  const contentMod = compileTs(path.join(adminRoot, 'src/locales', lang, 'content.ts'));
  contentLocales[lang] = contentMod.default;
  const menuMod = compileTs(path.join(adminRoot, 'src/locales', lang, 'menu.ts'));
  menuLocales[lang] = menuMod.default;
}

function checkContentLocales(localeMap, keys) {
  const failures = [];
  for (const lang of ['zh-CN', 'zh-TW', 'en-US']) {
    const messages = localeMap[lang] || {};
    for (const key of keys) {
      const value = messages[key];
      if (typeof value !== 'string' || value.length === 0) {
        failures.push(`[${lang}] missing content key ${key}`);
        continue;
      }
      if (lang === 'en-US' && /[\u4e00-\u9fff]/.test(value)) {
        failures.push(`[${lang}] untranslated CJK for ${key}`);
      }
    }
  }
  return failures;
}

test('all static content.place keys exist in three locales and en-US is translated', () => {
  const keys = collectPlaceKeys();
  assert.ok(keys.length > 100, `only found ${keys.length} content.place keys`);
  assert.ok(contentLocales['zh-CN']['content.place.setting'], 'locale anchor missing');
  assert.deepEqual(checkContentLocales(contentLocales, keys), []);

  const missingEn = { ...contentLocales['en-US'] };
  delete missingEn[keys[0]];
  assert.ok(
    checkContentLocales({ ...contentLocales, 'en-US': missingEn }, keys).length > 0,
  );
  const cjkEn = { ...contentLocales['en-US'], [keys[0]]: '中文' };
  assert.ok(
    checkContentLocales({ ...contentLocales, 'en-US': cjkEn }, keys).length > 0,
  );
});

function flattenRoutes(list, out = []) {
  for (const route of list || []) {
    out.push(route);
    if (Array.isArray(route.routes)) {
      flattenRoutes(route.routes, out);
    }
  }
  return out;
}

const routeModule = compileTs(path.join(adminRoot, 'config/routes.ts'));
const allRoutes = flattenRoutes(routeModule.default);
const placeRoutes = [
  {
    path: '/archive/place/region',
    name: 'placeRegion',
    component: '@/pages/content/place/region',
    menuKey: 'menu.archive.placeRegion',
  },
  {
    path: '/archive/place/business',
    name: 'placeBusiness',
    component: '@/pages/content/place/business',
    menuKey: 'menu.archive.placeBusiness',
  },
  {
    path: '/archive/place/batch',
    name: 'placeBatch',
    component: '@/pages/content/place/batch',
    menuKey: 'menu.archive.placeBatch',
  },
];

function checkRoutesAndMenu(routes, routeModuleDefault, menuSrc, menuLocaleMap) {
  const failures = [];
  const expect = (cond, msg) => {
    if (!cond) failures.push(msg);
  };
  void routeModuleDefault;
  const flat = flattenRoutes(routes);
  for (const item of placeRoutes) {
    const route = flat.find((r) => r.path === item.path);
    expect(!!route, `missing route ${item.path}`);
    if (route) {
      expect(route.name === item.name, `${item.path} name mismatch`);
      expect(route.component === item.component, `${item.path} component mismatch`);
      expect(!route.hideInMenu, `${item.path} must be visible in menu`);
      const file = path.join(adminRoot, 'src', route.component.replace(/^@\//, '')) + '.tsx';
      expect(fs.existsSync(file), `missing page file for ${item.path}: ${file}`);
    }
    expect(
      new RegExp(`Path:\\s*"${item.path}"`).test(menuSrc),
      `config/menu.go missing Path ${item.path}`,
    );
    expect(
      new RegExp(`Backend:\\s*"${item.backend || `/plugin${item.path.replace('/archive', '')}`}"`).test(menuSrc),
      `config/menu.go missing Backend for ${item.path}`,
    );
    for (const lang of ['zh-CN', 'zh-TW', 'en-US']) {
      const messages = menuLocaleMap[lang] || {};
      expect(
        typeof messages[item.menuKey] === 'string' && messages[item.menuKey].length > 0,
        `[${lang}] missing ${item.menuKey}`,
      );
    }
  }
  const parentMatch = /Path:\s*"\/archive\/place"/.exec(menuSrc);
  expect(!!parentMatch, 'config/menu.go missing /archive/place');
  if (parentMatch) {
    for (const item of placeRoutes) {
      const match = new RegExp(`Path:\\s*"${item.path}"`).exec(menuSrc);
      expect(
        !!match && match.index < parentMatch.index,
        `${item.path} must be declared before /archive/place`,
      );
    }
  }
  return failures;
}

const menuGoSrc = fs.readFileSync(path.join(backendRoot, 'config/menu.go'), 'utf8');

test('new place routes, menu permission keys and menu locales stay aligned', () => {
  assert.ok(
    menuLocales['zh-CN']['menu.archive.place'],
    'menu locale anchor missing',
  );
  assert.deepEqual(
    checkRoutesAndMenu(routeModule.default, routeModule.default, menuGoSrc, menuLocales),
    [],
  );

  // 反向对照：删菜单 Path、调换顺序、删菜单文案都必须变红
  const missingPath = menuGoSrc
    .split('\n')
    .filter((line) => !line.includes('Path:     "/archive/place/region"'))
    .join('\n');
  assert.ok(
    checkRoutesAndMenu(routeModule.default, routeModule.default, missingPath, menuLocales)
      .length > 0,
  );
  const blockMatch = /\{\s*Path:\s*"\/archive\/place\/region"[\s\S]*?\},\n/.exec(menuGoSrc);
  assert.ok(blockMatch, 'cannot locate region menu block');
  const movedToEnd = menuGoSrc.replace(blockMatch[0], '') + blockMatch[0];
  assert.ok(
    checkRoutesAndMenu(routeModule.default, routeModule.default, movedToEnd, menuLocales)
      .length > 0,
  );
  const missingLocale = {
    ...menuLocales,
    'en-US': { ...menuLocales['en-US'], 'menu.archive.placeBatch': undefined },
  };
  assert.ok(
    checkRoutesAndMenu(routeModule.default, routeModule.default, menuGoSrc, missingLocale)
      .length > 0,
  );
});
