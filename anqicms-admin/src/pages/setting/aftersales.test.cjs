const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, '../../..');

// 需求 #30：联系方式设置要开一个退货地址 tab。
test('contact setting has a return-address tab', () => {
  const src = fs.readFileSync(
    path.join(root, 'src/pages/setting/contact.tsx'),
    'utf8',
  );
  assert.match(src, /name="return_address"/, '缺少退货地址字段');
  assert.match(src, /key: 'return'/, '缺少退货地址 tab');
  // AGENTS.md：tab 式设置页必须提交全量字段
  assert.match(src, /getFieldsValue\(true\)/, '切 tab 会清空其它 tab 的配置');
});

// 买家订单详情页要有退货/换货入口（只改仓库内 shop 模板）。
test('shop account template exposes aftersales entry', () => {
  const src = fs.readFileSync(
    path.join(root, '../template/shop/account/index.html'),
    'utf8',
  );
  assert.match(src, /aftersales\/apply/, '缺少申请接口调用');
  assert.match(src, /exchange/, '缺少换货入口');
  assert.match(src, /return/, '缺少退货入口');
});
