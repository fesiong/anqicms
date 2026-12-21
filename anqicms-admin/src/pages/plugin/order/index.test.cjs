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

// ---------- 积分充值 / 积分订单展示（P1-6 / P1-7）----------

const adminRoot = path.join(__dirname, '../../../..');
const orderFormSrc = fs.readFileSync(
  path.join(__dirname, 'components/orderForm/index.tsx'),
  'utf8',
);

// 列表新增「订单类型」列：必须紧跟在订单ID列之后，带 valueEnum 供后端按 type 筛选，
// 且未知/空类型兜底显示商品标签。反向对照：删掉该列、把 integral 从 valueEnum 拿掉、
// 或 render 不再走 orderTypeText 兜底时断言变红。
test('order list adds a type column with integral filter and fallback label', () => {
  const orderIdPos = src.indexOf("dataIndex: 'order_id'");
  const typePos = src.indexOf("dataIndex: 'type'");
  assert.ok(orderIdPos >= 0, '找不到订单ID列');
  assert.ok(typePos > orderIdPos, '订单类型列应排在订单ID列之后');

  const columnStart = src.lastIndexOf('{', typePos);
  assert.ok(columnStart > orderIdPos, '订单类型列起点应在订单ID列之后');
  const renderPos = src.indexOf('render:', typePos);
  assert.ok(renderPos > typePos, '订单类型列缺少 render');
  const block = src.slice(columnStart, renderPos + 60);

  assert.match(block, /plugin\.order\.type/, '订单类型列标题必须走多语言 key');
  assert.match(block, /width:\s*100/, '订单类型列应设置列宽 100');
  assert.match(block, /valueEnum:\s*\{/, '订单类型列必须提供 valueEnum 搜索项');
  assert.match(block, /goods:\s*\{\s*text:/, 'valueEnum 应包含 goods');
  assert.match(block, /vip:\s*\{\s*text:/, 'valueEnum 应包含 vip');
  assert.match(block, /communication:\s*\{\s*text:/, 'valueEnum 应包含 communication');
  assert.match(
    block,
    /integral:\s*\{\s*text:\s*intl\.formatMessage\(\{\s*id:\s*'plugin\.order\.type\.integral'\s*\}\),?\s*\},?/,
    'valueEnum 必须包含 integral，否则无法按积分充值筛选',
  );
  assert.match(
    block,
    /render:\s*\(_, record\) => orderTypeText\(record\.type\)/,
    '单元格必须按 record.type 映射文案',
  );

  const helperStart = src.indexOf('const orderTypeText =');
  assert.ok(helperStart >= 0, '缺少订单类型文案兜底函数 orderTypeText');
  const helperEnd = src.indexOf('const columns', helperStart);
  const helper = src.slice(helperStart, helperEnd);
  assert.match(
    helper,
    /case 'integral':\s*return intl\.formatMessage\(\{\s*id:\s*'plugin\.order\.type\.integral',?\s*\}\)/,
    'orderTypeText 必须处理 integral 类型',
  );
  assert.match(
    helper,
    /default:\s*return intl\.formatMessage\(\{\s*id:\s*'plugin\.order\.type\.goods',?\s*\}\)/,
    '未知/空类型必须兜底显示商品订单标签',
  );
});

// 订单详情：类型标签要识别 integral；详情区新增 integral 分支，展示到账积分与明细。
// 反向对照：去掉类型标签的 integral 分支（会错显示成商品）、删掉详情分支、
// 不再渲染 order.integral_amount 或误删 VIP/商品分支时断言变红。
test('order detail renders integral type label and integral details branch', () => {
  assert.match(
    orderFormSrc,
    /order\.type === 'integral'\s*\?\s*intl\.formatMessage\(\{\s*id:\s*'plugin\.order\.type\.integral'\s*\},?\s*\)/,
    '订单类型标签必须处理 integral',
  );

  const branchStart = orderFormSrc.indexOf("order.type === 'integral' ? (");
  assert.ok(branchStart >= 0, '详情区缺少 integral 分支');
  const branchEnd = orderFormSrc.indexOf(') : (', branchStart);
  assert.ok(branchEnd > branchStart, 'integral 详情分支之后应保留商品分支');
  const block = orderFormSrc.slice(branchStart, branchEnd);

  assert.match(
    block,
    /id="plugin\.order\.type\.integral"/,
    'integral 详情块标题应使用积分充值文案',
  );
  assert.match(
    block,
    /'plugin\.order\.integral-amount'/,
    'integral 详情块必须展示到账积分字段',
  );
  assert.match(
    block,
    /order\.integral_amount \?\? '-'/,
    '到账积分取 order.integral_amount，缺省显示 -',
  );
  assert.match(block, /'plugin\.order\.detail\.title'/, '应展示明细名称');
  assert.match(block, /item\.goods\?\.title/, '名称优先取 item.goods.title');
  assert.match(block, /'plugin\.order\.detail\.price'/, '应展示单价');
  assert.match(block, /item\.price \/ 100/, '单价按分转元展示');
  assert.match(block, /'plugin\.order\.detail\.quantity'/, '应展示订购数量');
  assert.match(block, /item\.quantity/, '数量取 item.quantity');
  assert.match(block, /'plugin\.order\.detail\.amount'/, '应展示总价');
  assert.match(block, /item\.amount \/ 100/, '总价按分转元展示');

  // 既有 VIP / 商品（含沟通订单）渲染不能被积分分支挤掉。
  assert.ok(
    orderFormSrc.indexOf("order.type === 'vip' ? (") >= 0 &&
      orderFormSrc.indexOf("order.type === 'vip' ? (") < branchStart,
    'VIP 详情分支应保留在 integral 分支之前',
  );
  assert.match(
    orderFormSrc,
    /<FormattedMessage id="plugin\.order\.goods" \/>/,
    '商品订单详情分支不能丢失',
  );
  assert.match(
    orderFormSrc,
    /<FormattedMessage id="plugin\.order\.vip" \/>/,
    'VIP 订单详情分支不能丢失',
  );
});
