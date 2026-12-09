const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const src = fs.readFileSync(path.join(__dirname, 'index.tsx'), 'utf8');

// 2026-12-08 现场：产品列表点「查询 / 重置」后，archive/list 丢了 module_id=2。
// 后端在 module_id=0 时会排除产品（WHERE module_id != 2），于是列表刷出文章。
// 产品列表的查询、重置、翻页都必须显式带上产品模型。
test('product list query always sends module_id=2', () => {
  assert.match(
    src,
    /const\s+PRODUCT_MODULE_ID\s*=\s*2\b/,
    '产品模型 ID 必须集中定义为一个常量',
  );

  const requestStart = src.indexOf('request={async (params, sort) => {');
  assert.ok(requestStart >= 0, '找不到产品列表的 request 回调');

  const requestEnd = src.indexOf('columns={', requestStart);
  const requestBlock = src.slice(
    requestStart,
    requestEnd > requestStart ? requestEnd : undefined,
  );

  assert.match(
    requestBlock,
    /params\.module_id\s*=\s*PRODUCT_MODULE_ID\s*;/,
    '翻页/查询必须强制带上 module_id=2，否则会回退查文章模型',
  );
});
