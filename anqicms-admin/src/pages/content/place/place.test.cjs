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

  // Business lines are optional: an empty list is kept as an empty array so
  // the backend takes the "one site per region without biz line" branch.
  assert.deepEqual(
    utils.buildBatchGeneratePayload({
      regions: [3],
      bizIds: [],
      dryRun: true,
    }),
    { regions: [3], biz_ids: [], theme: '', publish: false, dry_run: true },
  );

  // biz_id=0 renders as "-" in batch preview/delete/failure tables
  assert.equal(utils.formatBatchBizLabel({ biz_id: 0, biz_name: '' }), '-');
  assert.equal(utils.formatBatchBizLabel({ biz_id: 0, biz_name: 'ignored' }), '-');
  assert.equal(utils.formatBatchBizLabel({ biz_id: 0 }), '-');
  assert.equal(utils.formatBatchBizLabel(null), '-');
  assert.equal(utils.formatBatchBizLabel({ biz_id: 5, biz_name: 'Cleaning' }), 'Cleaning');
  assert.equal(utils.formatBatchBizLabel({ biz_id: 5, biz_name: '' }), '#5');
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
    virtual_long_tail: false,
    batch_max_sites: 500,
  };
  const formValues = {
    open: false,
    batch_theme: 'theme-a',
    subsite_json_ld: false,
    virtual_long_tail: true,
    batch_max_sites: 800,
    // antd form store 里残留的旧 fields 快照，不能覆盖表格最新状态
    fields: [{ field_name: 'stale-from-form' }],
  };
  const values = {
    open: true,
    fields: [{ field_name: 'stale-from-submit' }],
  };
  const merged = utils.mergePlaceSettingPayload(setting, formValues, values);
  assert.deepEqual(merged, {
    fields: [{ field_name: 'phone' }],
    open: true,
    subsite_llms: false,
    expiry_gone: 7,
    virtual_long_tail: true,
    batch_max_sites: 800,
    batch_theme: 'theme-a',
    subsite_json_ld: false,
  });
  // 方案 A 字段随全量快照一起保留，且不丢失其它既有字段
  assert.equal(merged.virtual_long_tail, true);
  assert.equal(merged.batch_max_sites, 800);
  assert.equal(merged.subsite_llms, false);
  assert.equal(merged.expiry_gone, 7);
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
  // Business lines are optional: preview must not block on an empty selection.
  expect(!/genBizIds\.length/.test(preview),
    'preview must allow an empty business selection');
  expect(!/business\.required/.test(preview),
    'preview must not warn that a business line is required');
  expect(/content\.place\.batch\.business\.optional/.test(src),
    'business card must show the optional hint');
  expect((src.match(/formatBatchBizLabel\(record\)/g) || []).length >= 2,
    'preview/delete tables must render biz_id=0 as "-"');
  expect(/record\.biz_id \? record\.biz_id : '-'/.test(src),
    'failure table must render biz_id=0 as "-"');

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
  // 反向对照：业务线变为必选 / biz_id=0 回退成 #0 都必须被抓到
  assert.ok(
    checkBatchSource(
      src.replace(
        'setPreviewLoading(true);',
        "if (!genBizIds.length) { return; }\n    setPreviewLoading(true);",
      ),
    ).length > 0,
  );
  assert.ok(
    checkBatchSource(
      src.replace('content.place.batch.business.optional', 'content.place.batch.step.business'),
    ).length > 0,
  );
  assert.ok(
    checkBatchSource(
      src.replace(/formatBatchBizLabel\(record\)/g, 'record.biz_name || `#${record.biz_id}`'),
    ).length > 0,
  );
  assert.ok(
    checkBatchSource(src.replace("record.biz_id ? record.biz_id : '-'", 'record.biz_id')).length > 0,
  );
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
  expect(
    /const \{ fields: _fields, \.\.\.formFields \} = setting;/.test(src) &&
      /setFieldsValue\(formFields\)/.test(src),
    'setting form store must exclude custom fields to avoid stale snapshot',
  );
  expect(/savePlaceSetting\(postData\)/.test(src), 'setting submit must post merged payload');
  for (const field of [
    'batch_theme',
    'subsite_json_ld',
    'subsite_llms',
    'area_sites_page',
    'expiry_noindex',
    'expiry_gone',
    'virtual_long_tail',
    'batch_max_sites',
  ]) {
    expect(new RegExp(`name="${field}"`).test(src), `missing setting field ${field}`);
  }
  expect(
    /virtual_long_tail:\s*false/.test(src),
    'virtual_long_tail must default to false when fetched data misses the key',
  );
  expect(
    /batch_max_sites:\s*500/.test(src),
    'batch_max_sites must default to 500 when fetched data misses the key',
  );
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
  assert.ok(
    checkSettingSource(src.replace('name="virtual_long_tail"', 'name="removed"')).length > 0,
  );
  assert.ok(
    checkSettingSource(src.replace('name="batch_max_sites"', 'name="removed"')).length > 0,
  );
  assert.ok(
    checkSettingSource(src.replace('virtual_long_tail: false', 'virtual_long_tail: true')).length > 0,
  );
  assert.ok(
    checkSettingSource(src.replace('batch_max_sites: 500', 'batch_max_sites: 800')).length > 0,
  );
  assert.ok(
    checkSettingSource(src.replace('setFieldsValue(formFields)', 'setFieldsValue(setting)'))
      .length > 0,
    'reverse control: writing fields into form store must be caught',
  );
});

test('region tree lazy loads city and district levels', () => {
  const src = sourceOf('region.tsx');
  const check = (code) => {
    const failures = [];
    if (!/setTreeData\(normalizeRegionNodes\(res\.data \|\| \[\]\)\)/.test(code)) {
      failures.push('root regions must be normalized with empty children');
    }
    if (!/return \{ \.\.\.node, children: \[\] \}/.test(code)) {
      failures.push('expandable regions must carry empty children for rc-table');
    }
    if (!/childrenLoaded/.test(code)) {
      failures.push('expanded regions must avoid duplicate loads');
    }
    if (!/Number\(node\?\.level \|\| 0\) < 3/.test(code)) {
      failures.push('district level nodes must stay leaf rows');
    }
    return failures;
  };
  assert.deepEqual(check(src), []);
  assert.ok(
    check(src.replace('return { ...node, children: [] }', 'return node')).length > 0,
  );
  assert.ok(
    check(src.replace('setTreeData(normalizeRegionNodes(res.data || []))', 'setTreeData(res.data || [])'))
      .length > 0,
  );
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
  // Server-side pagination: ProTable params are mapped through the shared
  // request helper and normalized into the ProTable data-source shape.
  expect(/getPlaces\(buildPlaceListRequest\(params, requestExact\)\)/.test(src),
    'request must call getPlaces with the mapped pagination request and exact flag');
  expect(/normalizePlaceListResponse\(res\)/.test(src),
    'request must normalize the backend response into ProTable shape');
  expect(/normalizePlaceListResponse\(res\)\s*;\s*lastParams\.exact = normalized\.exact/.test(src),
    'request must persist the backend exact flag for the count tip');
  expect(/emptyPlaceListResult\(\)/.test(src),
    'request must return an empty success result when the place feature is off');
  expect(!/return getPlaces\(params\)/.test(src),
    'request must not forward raw ProTable params and return the raw array');
  // Estimated vs exact total mirrors archive: estimated totals show a tip that
  // re-queries with exact=true when clicked.
  expect(/lastParams\.exact === false/.test(src),
    'pagination showTotal must show the estimate tip only for non-exact totals');
  expect(/content\.count\.tips\.tooltip/.test(src),
    'estimate tip must reuse content.count.tips.tooltip copy');
  expect(/id="content\.count\.tips"/.test(src),
    'estimate tip must reuse content.count.tips copy');
  expect(/onClick=\{getExactCount\}/.test(src),
    'estimate tip must trigger the exact count reload');
  expect(/const getExactCount = \(\) => \{[\s\S]*?lastParams\.exact = true/.test(src),
    'getExactCount must request exact=true');
  expect(/content\.place\.total/.test(src),
    'pagination showTotal must render the place total copy');
  expect(/pageSizeOptions:\s*\['10',\s*'20',\s*'50',\s*'100'\]/.test(src),
    'pagination options must stay within the backend page-size cap');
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

  // 反向对照：分页接入被回退/改坏后护栏都必须变红
  assert.ok(
    checkPlaceIndexSource(
      src.replace(
        'getPlaces(buildPlaceListRequest(params, requestExact))',
        'getPlaces(params)',
      ),
    ).length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(
      src.replace('normalizePlaceListResponse(res)', 'res'),
    ).length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(
      src.replace('return emptyPlaceListResult()', 'return []'),
    ).length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(
      src.replace('buildPlaceListRequest(params, requestExact)', 'buildPlaceListRequest(params)'),
    ).length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(
      src.replace('lastParams.exact = normalized.exact', ''),
    ).length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(
      src.replace('lastParams.exact === false', 'false'),
    ).length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(
      src.replace('lastParams.exact = true', 'lastParams.exact = false'),
    ).length > 0,
  );
  assert.ok(
    checkPlaceIndexSource(
      src.replace(/onClick=\{getExactCount\}/, ''),
    ).length > 0,
  );
});

test('place list request maps ProTable pagination and normalizes backend response', () => {
  const requestParams = {
    current: 3,
    pageSize: 50,
    title: 'x',
    biz_id: 2,
    region_id: 5,
    level: 1,
    status: 1,
    published: 0,
    parent_id: 9,
  };
  const mapped = utils.buildPlaceListRequest(requestParams);
  assert.deepEqual(mapped, {
    page: 3,
    page_size: 50,
    show_type: 2,
    title: 'x',
    biz_id: 2,
    region_id: 5,
    level: 1,
    status: 1,
    published: 0,
    parent_id: 9,
  });
  // 不混入无关的 undefined / 空值 / ProTable 内部分页字段
  assert.equal('current' in mapped, false);
  assert.equal('pageSize' in mapped, false);

  const dropped = utils.buildPlaceListRequest({
    current: 2,
    pageSize: 20,
    title: '',
    biz_id: undefined,
    region_id: null,
    level: '',
    status: undefined,
    published: null,
    parent_id: undefined,
  });
  assert.deepEqual(dropped, { page: 2, page_size: 20, show_type: 2 });

  // 默认分页参数兜底
  assert.deepEqual(utils.buildPlaceListRequest({}), {
    page: 1,
    page_size: 20,
    show_type: 2,
  });

  // exact=true is forwarded only when explicitly requested
  assert.deepEqual(
    utils.buildPlaceListRequest({ current: 1, pageSize: 20 }, true),
    { page: 1, page_size: 20, show_type: 2, exact: true },
  );
  assert.equal('exact' in utils.buildPlaceListRequest({ current: 1, pageSize: 20 }), false);

  // 响应归一化：data 恒为数组，total 兜底，success 跟后端 code，exact 透传
  assert.deepEqual(
    utils.normalizePlaceListResponse({ code: 0, data: [{ id: 1 }], total: 123 }),
    { data: [{ id: 1 }], total: 123, success: true, exact: false },
  );
  assert.deepEqual(
    utils.normalizePlaceListResponse({ code: 0, data: [{ id: 1 }], total: 123, exact: false }),
    { data: [{ id: 1 }], total: 123, success: true, exact: false },
  );
  assert.deepEqual(
    utils.normalizePlaceListResponse({ code: 0, data: [{ id: 1 }], total: 123, exact: true }),
    { data: [{ id: 1 }], total: 123, success: true, exact: true },
  );
  assert.deepEqual(
    utils.normalizePlaceListResponse({ code: 0, data: null, total: 7 }),
    { data: [], total: 7, success: true, exact: false },
  );
  assert.deepEqual(
    utils.normalizePlaceListResponse({ code: 1, msg: 'boom' }),
    { data: [], total: 0, success: false, exact: false },
  );
  assert.deepEqual(
    utils.normalizePlaceListResponse(null),
    { data: [], total: 0, success: false, exact: false },
  );

  // 未开启分站功能：空的成功结果，避免 ProTable 拿到原始数组
  assert.deepEqual(utils.emptyPlaceListResult(), {
    data: [],
    total: 0,
    success: true,
    exact: true,
  });

  // 入参对象不被改写（避免测试/页面状态污染）
  assert.equal(requestParams.current, 3);
  assert.equal(requestParams.pageSize, 50);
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
