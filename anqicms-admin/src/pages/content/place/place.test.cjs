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
const regionTree = compileTs(
  path.join(pageDir, 'components/regionPicker/treeUtils.ts'),
);
const pageFiles = [
  'batch.tsx',
  'business.tsx',
  'region.tsx',
  'index.tsx',
  'detail.tsx',
  'publishTask.tsx',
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

test('single delete payload and frozen confirm detection follow R-323', () => {
  assert.deepEqual(utils.buildDeletePlacePayload(7, false), {
    id: 7,
    confirm: false,
  });
  assert.deepEqual(utils.buildDeletePlacePayload(7, true), {
    id: 7,
    confirm: true,
  });
  assert.equal(
    utils.isFrozenDeleteRequiresConfirm({
      code: 1,
      data: { require_confirm: true, frozen_count: 1 },
    }),
    true,
  );
  assert.equal(
    utils.isFrozenDeleteRequiresConfirm({ code: 1, data: { frozen_count: 2 } }),
    true,
  );
  assert.equal(
    utils.isFrozenDeleteRequiresConfirm({ code: 0, data: null }),
    false,
    'successful delete is never a frozen confirmation',
  );
  assert.equal(
    utils.isFrozenDeleteRequiresConfirm({
      code: 1,
      msg: 'not found',
      data: null,
    }),
    false,
    'plain errors must not be treated as frozen confirmation',
  );
  assert.equal(utils.isFrozenDeleteRequiresConfirm(null), false);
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
  expect(/deletePlace\(/.test(src), 'place list must call deletePlace');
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
  const remove = extractArrowFn(src, 'handleRemove');
  expect(
    /buildDeletePlacePayload\(item,\s*false\)/.test(remove),
    'single delete must first try confirm=false',
  );
  expect(
    /isFrozenDeleteRequiresConfirm\(res\)/.test(remove),
    'single delete must detect frozen confirm response',
  );
  expect(
    /content\.place\.delete\.frozen-confirm/.test(remove),
    'frozen delete must show a second confirmation',
  );
  expect(
    /buildDeletePlacePayload\(item,\s*true\)/.test(remove),
    'frozen delete must resend confirm=true after confirmation',
  );
  expect(
    (remove.match(/deletePlace\(/g) || []).length >= 2,
    'single delete must call deletePlace again with confirm=true',
  );
  expect(
    (remove.match(/Modal\.confirm\(/g) || []).length >= 2,
    'single delete must ask the user to confirm frozen deletion again',
  );
  return failures;
}

test('place list filters station columns, navigates to sub pages and deletes places', () => {
  const src = sourceOf('index.tsx');
  assert.deepEqual(checkPlaceIndexSource(src), []);

  assert.ok(
    checkPlaceIndexSource(src.replace(/deletePlace\(/g, 'deleteCategory(')).length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(src.replace("dataIndex: 'published'", "dataIndex: 'publish'"))
      .length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(src.replace("history.push('/archive/place/batch')", 'noop()'))
      .length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(
      src.replace(/buildDeletePlacePayload\(item,\s*false\)/g, 'buildDeletePlacePayload(item, true)'),
    ).length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(
      src.replace(/buildDeletePlacePayload\(item,\s*true\)/g, 'buildDeletePlacePayload(item, false)'),
    ).length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(src.replace('isFrozenDeleteRequiresConfirm(res)', 'false')).length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(
      src.replace(/content\.place\.delete\.frozen-confirm/g, 'content.place.batch.delete.frozen-confirm'),
    ).length > 0,
  );
});

function checkPlaceDetailSource(src) {
  const failures = [];
  const expect = (cond, msg) => {
    if (!cond) failures.push(msg);
  };
  for (const field of [
    'biz_id',
    'region_id',
    'theme',
    'published_moment',
    'expire_moment',
  ]) {
    expect(
      new RegExp(`name="${field}"`).test(src),
      `missing place detail station field ${field}`,
    );
  }
  expect(/getGeoBusinessList\(/.test(src), 'detail must load geo businesses');
  expect(/RegionSearchSelect/.test(src), 'detail must use RegionSearchSelect for region_id');
  expect(/status=\{1\}/.test(src), 'region select must only allow enabled regions');
  expect(/place\.level/.test(src), 'detail must display derived level');
  expect(
    /published_at:\s*value\s*\?\s*dayjs\(value\)\.unix\(\)\s*:\s*0/.test(src),
    'published_at transform must convert moment to unix timestamp',
  );
  expect(
    /expire_at:\s*value\s*\?\s*dayjs\(value\)\.unix\(\)\s*:\s*0/.test(src),
    'expire_at transform must convert moment to unix timestamp',
  );
  expect(/dayjs\(Number\(placeData\.published_at\) \* 1000\)/.test(src), 'detail must init published_moment');
  expect(/dayjs\(Number\(placeData\.expire_at\) \* 1000\)/.test(src), 'detail must init expire_moment');
  return failures;
}

test('place detail form exposes station fields and timestamp transforms', () => {
  const src = sourceOf('detail.tsx');
  assert.deepEqual(checkPlaceDetailSource(src), []);

  assert.ok(checkPlaceDetailSource(src.replace('name="biz_id"', 'name="removed"')).length > 0);
  assert.ok(checkPlaceDetailSource(src.replace('name="region_id"', 'name="removed"')).length > 0);
  assert.ok(checkPlaceDetailSource(src.replace('name="theme"', 'name="removed"')).length > 0);
  assert.ok(
    checkPlaceDetailSource(src.replace('name="published_moment"', 'name="removed"')).length > 0,
  );
  assert.ok(
    checkPlaceDetailSource(src.replace('name="expire_moment"', 'name="removed"')).length > 0,
  );
  assert.ok(
    checkPlaceDetailSource(src.replace('status={1}', 'status={0}')).length > 0,
  );
  assert.ok(
    checkPlaceDetailSource(src.replace('published_at: value ? dayjs(value).unix() : 0', 'published_at: 0'))
      .length > 0,
  );
  assert.ok(
    checkPlaceDetailSource(src.replace('expire_at: value ? dayjs(value).unix() : 0', 'expire_at: 0'))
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

test('region picker cascades parent/child selection and supports select-all/invert', () => {
  const regions = [
    { id: 1, parent_id: 0, name: 'Province A' },
    { id: 2, parent_id: 1, name: 'City A1' },
    { id: 3, parent_id: 2, name: 'District A1a' },
    { id: 4, parent_id: 2, name: 'District A1b' },
    { id: 5, parent_id: 1, name: 'City A2' },
    { id: 6, parent_id: 5, name: 'District A2a' },
  ];
  const idx = regionTree.buildRegionIndex(regions);
  const sortIds = (list) => [...list].sort((a, b) => a - b);

  // 勾选上级：全部后代一起选中，父级保留在选中集合里。
  assert.deepEqual(
    sortIds(regionTree.cascadeToggleRegion(idx, [], 1, true)),
    [1, 2, 3, 4, 5, 6],
  );
  // 只勾选两个子级未齐时，市/省只是半选态，不进入 selected。
  assert.deepEqual(sortIds(regionTree.cascadeToggleRegion(idx, [], 2, true)), [2, 3, 4]);
  // 两个子级都齐后继续向上归一并把省也补选上。
  assert.deepEqual(
    sortIds(regionTree.cascadeToggleRegion(idx, [3, 4], 5, true)),
    [1, 2, 3, 4, 5, 6],
  );
  // 子级补齐后自动把父级补选上。
  assert.deepEqual(
    sortIds(regionTree.cascadeToggleRegion(idx, [3], 4, true)),
    [2, 3, 4],
  );
  // 取消一个区县：所属市/省一起回退，兄弟城市保持不变。
  assert.deepEqual(
    sortIds(regionTree.cascadeToggleRegion(idx, [1, 2, 3, 4, 5, 6], 3, false)),
    [4, 5, 6],
  );

  // 全选与反选。
  assert.deepEqual(sortIds(regionTree.selectAllRegions(idx)), [1, 2, 3, 4, 5, 6]);
  assert.deepEqual(
    sortIds(regionTree.selectRegions(idx, [], [5])),
    [5, 6],
  );
  assert.deepEqual(
    sortIds(regionTree.invertRegions(idx, [1, 2, 3, 4], [1, 2, 3, 4, 5, 6])),
    [5, 6],
  );
  // 部分选中场景反选：未选中的兄弟城市整棵选中，已选中的区县取消且父级回退。
  assert.deepEqual(
    sortIds(regionTree.invertRegions(idx, [3], [1, 2, 3, 4, 5, 6])),
    [4, 5, 6],
  );
  assert.deepEqual(
    sortIds(regionTree.invertRegions(idx, [], [1, 2, 3, 4, 5, 6])),
    [1, 2, 3, 4, 5, 6],
  );
});

test('region picker loads full region list and wires cascade/select-all/invert buttons', () => {
  const src = sourceOf('components/regionPicker/index.tsx');
  assert.ok(!/checkStrictly/.test(src), 'tree must cascade parent/child selection');
  assert.ok(/all:\s*1/.test(src), 'picker must load the full region list via all=1');
  assert.ok(/cascadeToggleRegion\(/.test(src), 'picker must cascade toggles');
  assert.ok(/handleSelectAll/.test(src) && /handleInvert/.test(src) && /handleClear/.test(src));
  assert.ok(/checkedKeys=\{selectedKeys\}/.test(src), 'tree must be controlled by selectedKeys');
});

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
    path: '/archive/place/list',
    name: 'list',
    component: '@/pages/content/place/index',
    menuKey: 'menu.archive.place.list',
    menuPath: '/archive/place',
    backend: '/plugin/place',
  },
  {
    path: '/archive/place/region',
    name: 'region',
    component: '@/pages/content/place/region',
    menuKey: 'menu.archive.place.region',
  },
  {
    path: '/archive/place/business',
    name: 'business',
    component: '@/pages/content/place/business',
    menuKey: 'menu.archive.place.business',
  },
  {
    path: '/archive/place/batch',
    name: 'batch',
    component: '@/pages/content/place/batch',
    menuKey: 'menu.archive.place.batch',
  },
  {
    path: '/archive/place/publish',
    name: 'publish',
    component: '@/pages/content/place/publishTask',
    menuKey: 'menu.archive.place.publish',
    backend: '/plugin/place/publish-task',
  },
];

function checkRoutesAndMenu(routes, routeModuleDefault, menuSrc, menuLocaleMap) {
  const failures = [];
  const expect = (cond, msg) => {
    if (!cond) failures.push(msg);
  };
  void routeModuleDefault;
  const flat = flattenRoutes(routes);
  const archive = routes.find((r) => r.path === '/archive');
  const placeGroup = archive?.routes?.find(
    (r) => r.path === '/archive/place' && r.name === 'place',
  );
  expect(!!placeGroup, 'missing /archive/place menu group');
  expect(
    Array.isArray(placeGroup?.routes),
    '/archive/place must contain child routes',
  );
  const legacyRedirect = archive?.routes?.find(
    (r) => r.path === '/archive/place' && r.redirect,
  );
  expect(
    legacyRedirect?.redirect === '/archive/place/list',
    'legacy /archive/place must redirect to /archive/place/list',
  );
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
      !!placeGroup?.routes?.some((r) => r.path === item.path),
      `${item.path} must be nested under /archive/place, not a direct child of /archive`,
    );
    const menuPath = item.menuPath || item.path;
    expect(
      new RegExp(`Path:\\s*"${menuPath}"`).test(menuSrc),
      `config/menu.go missing Path ${menuPath}`,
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
      const menuPath = item.menuPath || item.path;
      if (menuPath === '/archive/place') {
        continue; // 分站列表复用城市分站管理自身的权限 KEY
      }
      const match = new RegExp(`Path:\\s*"${menuPath}"`).exec(menuSrc);
      expect(
        !!match && match.index < parentMatch.index,
        `${menuPath} must be declared before /archive/place`,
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
    'en-US': { ...menuLocales['en-US'], 'menu.archive.place.batch': undefined },
  };
  assert.ok(
    checkRoutesAndMenu(routeModule.default, routeModule.default, menuGoSrc, missingLocale)
      .length > 0,
  );
});
