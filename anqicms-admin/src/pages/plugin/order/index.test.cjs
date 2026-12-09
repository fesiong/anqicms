const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const src = fs.readFileSync(path.join(__dirname, 'index.tsx'), 'utf8');

// 需求 #6：发货弹窗的快递公司要从后台配置读，不能写死国内快递名单。
test('delivery autocomplete is driven by order setting', () => {
  assert.match(
    src,
    /express_companies/,
    '发货下拉必须读取订单配置里的 express_companies',
  );
  assert.match(
    src,
    /pluginGetOrderSetting/,
    '必须先拉取订单配置，否则下拉永远是空',
  );
  assert.doesNotMatch(
    src,
    /plugin\.order\.express-company\.sf/,
    '不能再把顺丰等国内快递写死在代码里',
  );
});

// 操作列太窄时链接被挤成竖排，必须给列宽并允许横向换行。
test('order action column has enough width', () => {
  const optionStart = src.indexOf("dataIndex: 'option'");
  assert.ok(optionStart >= 0, '找不到操作列');
  const block = src.slice(optionStart, optionStart + 260);
  assert.match(block, /width:\s*\d{3,}/, '操作列需要至少三位数的宽度');
  assert.match(src, /<Space[^>]*wrap/, '操作列需要 wrap，避免链接被挤成竖排');
});
