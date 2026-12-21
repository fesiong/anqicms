const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

// __dirname = anqicms-admin/src/pages/plugin/order/setting
const adminRoot = path.join(__dirname, '../../../../..');
const src = fs.readFileSync(path.join(__dirname, 'index.tsx'), 'utf8');
const userSettingSrc = fs.readFileSync(
  path.join(adminRoot, 'src/pages/plugin/user/components/setting/index.tsx'),
  'utf8',
);

// 需求 #6：海外快递公司要能在后台维护，表单必须真的提交这个字段。
test('order setting form edits express companies', () => {
  assert.match(
    src,
    /name="express_companies"/,
    '订单设置表单缺少 express_companies 字段',
  );
  assert.match(
    src,
    /mode:\s*['"]tags['"]/,
    '快递公司必须支持自定义新增/删除（tags 模式）',
  );
  assert.match(src, /pluginSaveOrderSetting/, '反向对照：找不到保存函数');
});

// 取指定 name 的 ProFormDigit 整段源码（从 <ProFormDigit 到其闭合 "/>"）。
// 锚点找不到或 name 落在别的标签后时直接抛错，避免断言落在空串/别的字段上假通过。
// 反向对照：删掉字段、改 name 或把 ProFormDigit 换成别的组件时此函数抛错变红。
function digitBlock(source, name) {
  const nameStart = source.indexOf(`name="${name}"`);
  assert.ok(nameStart >= 0, `找不到字段 ${name}`);
  const tagStart = source.lastIndexOf('<ProFormDigit', nameStart);
  assert.ok(tagStart >= 0, `${name} 必须用 ProFormDigit 渲染`);
  assert.ok(
    !source.slice(tagStart, nameStart).includes('/>'),
    `${name} 的锚点落在了已闭合的标签之后`,
  );
  const tagEnd = source.indexOf('/>', nameStart);
  assert.ok(tagEnd > nameStart, `${name} 字段缺少闭合标签`);
  return source.slice(tagStart, tagEnd + 2);
}

// 订单设置新增 3 个积分字段：单价按元可填两位小数（后端存分），其余为整数、最小 0，且文案走约定 key。
// 反向对照：去掉任一字段、precision 不符合预期（单价 2 位小数，份数/赠送积分为 0）、min 不为 0 或把 key 写错时对应断言变红。
test('order setting form exposes three non-negative integral fields', () => {
  const fields = [
    ['integral_price', 'plugin.order.setting.integral-price', 2],
    ['integral_quantity', 'plugin.order.setting.integral-quantity', 0],
    ['finish_integral', 'plugin.order.setting.finish-integral', 0],
  ];
  for (const [name, key, precision] of fields) {
    const block = digitBlock(src, name);
    assert.ok(block.includes(`'${key}'`), `${name} 的 label 必须使用 ${key}`);
    assert.ok(
      block.includes(`'${key}.description'`),
      `${name} 必须展示 ${key}.description 说明`,
    );
    assert.match(
      block,
      new RegExp(`precision:\\s*${precision}`),
      `${name} 的 precision 应为 ${precision}`,
    );
    assert.match(block, /min:\s*0/, `${name} 不能为负数`);
  }
  // 单价单位是元，用 ¥ 后缀；份数/赠送积分是积分数，不应带金额后缀。
  assert.match(
    digitBlock(src, 'integral_price'),
    /addonAfter:\s*['"]¥['"]/,
    'integral_price 应带金额单位后缀（¥）',
  );
  for (const name of ['integral_quantity', 'finish_integral']) {
    assert.doesNotMatch(
      digitBlock(src, name),
      /addonAfter/,
      `${name} 是积分数不是金额，不应带金额后缀`,
    );
  }
});

// 后端存分、表单显示元：request 必须 /100，onFinish 必须 *100 后交给 handleSaveSetting。
// 反向对照：去掉 request 的 /100（显示成 100 倍）、去掉 onFinish 的 *100（提交 1/100）、
// 或 onFinish 仍把原始 values 传给 handleSaveSetting 时断言变红。
test('order setting converts integral_price between yuan and cents', () => {
  const requestStart = src.indexOf('request={async () => {');
  assert.ok(requestStart >= 0, '找不到 ModalForm 的 request');
  const requestEnd = src.indexOf('}}', requestStart);
  const requestBlock = src.slice(requestStart, requestEnd);
  assert.match(requestBlock, /\.\.\.data/, 'request 必须保留后端其它字段');
  assert.match(
    requestBlock,
    /integral_price:\s*\(Number\(data\.integral_price\)\s*\|\|\s*0\)\s*\/\s*100/,
    '加载时 integral_price 必须从分换算为元（/100）',
  );

  const finishStart = src.indexOf('onFinish={async (values) => {');
  assert.ok(finishStart >= 0, '找不到 ModalForm 的 onFinish');
  const onFinishEnd = src.indexOf('\n      >', finishStart);
  assert.ok(onFinishEnd > finishStart, 'onFinish 锚点异常');
  const onFinishBlock = src.slice(finishStart, onFinishEnd);
  assert.match(
    onFinishBlock,
    /integral_price:\s*Math\.round\(\s*Number\(values\.integral_price\s*\|\|\s*0\)\s*\*\s*100,?\s*\)/,
    '提交前必须把元换算回分（*100 并取整）',
  );
  assert.match(
    onFinishBlock,
    /await handleSaveSetting\(payload\)/,
    'onFinish 必须把换算后的 payload 交给 handleSaveSetting',
  );
  assert.match(
    src,
    /pluginSaveOrderSetting\(values\)/,
    'handleSaveSetting 必须调用 pluginSaveOrderSetting',
  );
});

// 用户设置弹窗新增 register_integral：受控数字框（整数、最小 0），
// 通过不可变 setSetting 更新，保存时整包 setting 提交。
// 反向对照：删掉字段、去掉 onChange、改成直接改 setting.xxx（不产生新对象）
// 或 handleSaveSetting 不再提交 setting 时断言变红。
test('user setting modal renders register_integral and updates setting immutably', () => {
  const block = digitBlock(userSettingSrc, 'register_integral');
  assert.ok(
    block.includes("'plugin.user.register_integral'"),
    '必须使用 plugin.user.register_integral 文案',
  );
  assert.ok(
    block.includes("'plugin.user.register_integral.description'"),
    '必须展示 register_integral 说明',
  );
  assert.match(block, /precision:\s*0/, 'register_integral 必须是整数');
  assert.match(block, /min:\s*0/, 'register_integral 不能为负数');
  assert.match(
    block,
    /value:\s*setting\.register_integral\s*\?\?\s*0/,
    '输入框必须受控读取 setting.register_integral',
  );
  assert.match(
    block,
    /onChange:\s*handleSetRegisterIntegral/,
    '输入变化必须交给 handleSetRegisterIntegral',
  );
  assert.match(
    userSettingSrc,
    /const handleSetRegisterIntegral = \(value: number\) => \{\s*setSetting\(\(prev: any\) => \(\{\s*\.\.\.prev,\s*register_integral:\s*Number\(value\)\s*\|\|\s*0,\s*\}\)\);\s*\};/,
    'handleSetRegisterIntegral 必须用不可变展开更新 setting.register_integral',
  );
  assert.match(
    userSettingSrc,
    /pluginSaveUserFieldsSetting\(setting\)/,
    'handleSaveSetting 必须提交包含新字段的 setting 状态',
  );
});

const newLocaleKeys = [
  'plugin.user.register_integral',
  'plugin.user.register_integral.description',
  'plugin.user.integral-type.register',
  'plugin.user.integral-type.order-reward',
  'plugin.order.type.integral',
  'plugin.order.integral-amount',
  'plugin.order.setting.integral-price',
  'plugin.order.setting.integral-price.description',
  'plugin.order.setting.integral-quantity',
  'plugin.order.setting.integral-quantity.description',
  'plugin.order.setting.finish-integral',
  'plugin.order.setting.finish-integral.description',
];
const langs = ['zh-CN', 'zh-TW', 'en-US', 'ru-RU'];

// 4 份语言包都必须有且仅有一条每个新 key，避免漏翻或重复 key 覆盖。
// 反向对照：删掉任一语言文件里的任一 key、或复制成两条时该语言断言变红。
test('all four locales define every new integral key exactly once', () => {
  for (const lang of langs) {
    const localeSrc = fs.readFileSync(
      path.join(adminRoot, 'src/locales', lang, 'plugin.ts'),
      'utf8',
    );
    for (const id of newLocaleKeys) {
      const escaped = id.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
      const count = (
        localeSrc.match(new RegExp(`'${escaped}':`, 'g')) || []
      ).length;
      assert.equal(
        count,
        1,
        `${lang} plugin.ts 中 '${id}': 应出现且仅出现一次，实际 ${count} 次`,
      );
    }
  }
});
