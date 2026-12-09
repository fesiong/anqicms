const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const src = fs.readFileSync(path.join(__dirname, 'index.tsx'), 'utf8');

// 需求 #6：历史订单点「查看」无响应。
// 老订单没有 images 自定义字段的值时，直接 .map 会抛异常让整个弹窗渲染失败。
test('order detail guards missing images extra value', () => {
  const start = src.indexOf("field.type === 'images'");
  assert.ok(start >= 0, '找不到 images 自定义字段分支');
  const end = src.indexOf("item.type === 'file'", start);
  const block = src.slice(start, end > start ? end : undefined);
  assert.match(
    block,
    /Array\.isArray\(/,
    'images 字段必须先判断值是否为数组再 map',
  );
  assert.doesNotMatch(
    block,
    /order_extra\?\.\[field\.field_name\]\.map\(/,
    '不能对可能缺失/非数组的扩展字段直接 .map',
  );
});
