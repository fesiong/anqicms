const { test } = require('node:test');
const assert = require('node:assert/strict');
const { buildSync } = require('esbuild');
const path = require('node:path');

const bundle = buildSync({
  entryPoints: [path.join(__dirname, 'listQuery.ts')],
  bundle: true,
  write: false,
  platform: 'node',
  format: 'cjs',
}).outputFiles[0].text;
const mod = { exports: {} };
new Function('module', 'exports', 'require', bundle)(mod, mod.exports, require);
const { readListQuery, buildListQuery } = mod.exports;

const archiveFields = [
  { key: 'module_id', numeric: true, defaultValue: 0 },
  { key: 'category_id', numeric: true, defaultValue: 0 },
  { key: 'status', defaultValue: 'ok' },
  { key: 'flag', defaultValue: '' },
  { key: 'title', defaultValue: '' },
  { key: 'current', numeric: true, defaultValue: 1 },
  { key: 'pageSize', numeric: true, defaultValue: 20 },
  { key: 'sort', defaultValue: '' },
  { key: 'order', defaultValue: '' },
];

test('readListQuery parses draft status and numeric filters from URL', () => {
  const values = readListQuery(
    '?status=draft&module_id=2&category_id=7&current=3&pageSize=50',
    archiveFields,
  );
  assert.equal(values.status, 'draft');
  assert.equal(values.module_id, 2);
  assert.equal(values.category_id, 7);
  assert.equal(values.current, 3);
  assert.equal(values.pageSize, 50);
  assert.equal(values.title, '');
});

test('readListQuery falls back on missing or invalid numeric values', () => {
  const values = readListQuery('?module_id=abc&status=', archiveFields);
  assert.equal(values.module_id, 0);
  assert.equal(values.status, 'ok');
  assert.equal(values.current, 1);
  assert.equal(values.pageSize, 20);
});

test('buildListQuery keeps draft status when returning from editor', () => {
  const query = buildListQuery(
    {
      module_id: 1,
      category_id: 0,
      status: 'draft',
      flag: '',
      title: '',
      current: 2,
      pageSize: 20,
      sort: '',
      order: '',
    },
    archiveFields,
  );
  // 默认值省略，非默认的草稿状态与模块/页码必须保留
  assert.equal(query, '?module_id=1&status=draft&current=2');
  const restored = readListQuery(query, archiveFields);
  assert.equal(restored.status, 'draft');
  assert.equal(restored.module_id, 1);
  assert.equal(restored.category_id, 0);
  assert.equal(restored.current, 2);
});

test('buildListQuery omits default published status and empty filters', () => {
  const query = buildListQuery(
    {
      module_id: 0,
      category_id: 0,
      status: 'ok',
      flag: '',
      title: '',
      current: 1,
      pageSize: 20,
    },
    archiveFields,
  );
  assert.equal(query, '');
});

test('buildListQuery ignores non-numeric strings on numeric fields', () => {
  const query = buildListQuery(
    { module_id: 'abc', status: 'plan', current: '2' },
    archiveFields,
  );
  assert.equal(query, '?status=plan&current=2');
});

test('archive and product list pages wire URL restore/sync', () => {
  const fs = require('node:fs');
  const archive = fs.readFileSync(
    path.join(__dirname, '../pages/content/archive/index.tsx'),
    'utf8',
  );
  const product = fs.readFileSync(
    path.join(__dirname, '../pages/content/product/index.tsx'),
    'utf8',
  );
  for (const [name, source] of [
    ['archive', archive],
    ['product', product],
  ]) {
    assert.ok(
      source.includes('readListQuery(window.location.search'),
      `${name} 列表挂载时必须从 URL 恢复筛选条件`,
    );
    assert.ok(
      source.includes('syncListUrl(params)') ||
        source.includes('syncListUrl(lastParams)'),
      `${name} 列表查询/翻页时必须把筛选条件写回 URL`,
    );
  }
  // 切模型只写 module_id 会把 status=draft 冲掉，返回时就掉回已发布列表
  assert.ok(
    !archive.includes("history.replace('/archive/list?module_id='"),
    '切模型不能覆盖掉 URL 里的其它筛选条件',
  );
});
