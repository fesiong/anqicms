const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const src = fs.readFileSync(path.join(__dirname, 'index.tsx'), 'utf8');

// 2026-11-23 现场：点击“更改余额”报 `BalanceForm is not defined`，
// 原因是页面渲染了 <BalanceForm> 却没有 import。这条护栏锁住两者必须成对出现。
test('plugin user page imports BalanceForm before rendering it', () => {
  assert.match(src, /<BalanceForm\b/, '页面应渲染 BalanceForm');

  assert.match(
    src,
    /import\s+BalanceForm\s+from\s+['"]\.\/components\/balanceForm['"]/,
    'BalanceForm 必须从 ./components/balanceForm 导入，否则点击“更改余额”会 ReferenceError',
  );
});

// 2026-12-08 现场：客户列表表头出现两列「账户余额」。
// 列定义只允许保留一份，重复列会让表头与数据错位。
test('plugin user page declares the balance column once', () => {
  const matches = src.match(/dataIndex:\s*['"]balance['"]/g) || [];
  assert.equal(matches.length, 1, `账户余额列出现了 ${matches.length} 次`);
});

// 同一行的操作曾共用 key="edit"，React 会丢弃重复 key，表现为点其中一个没反应。
// 行操作只保留「编辑」+「更多」下拉，其它操作都收进更多菜单且 key 唯一。
test('row actions use edit plus more dropdown with unique keys', () => {
  assert.equal((src.match(/key="edit"/g) || []).length, 1);
  assert.equal((src.match(/key="more"/g) || []).length, 1);
  for (const key of ['balance', 'integral', 'integral-logs', 'delete']) {
    assert.equal(
      (src.match(new RegExp(`key: '${key}'`, 'g')) || []).length,
      1,
      `更多菜单里的 ${key} key 应唯一`,
    );
  }
  // 编辑必须直接暴露在行操作上，不放进下拉菜单。
  const editIndex = src.indexOf('key="edit"');
  const dropdownIndex = src.indexOf('<Dropdown');
  assert.ok(editIndex >= 0 && dropdownIndex > editIndex, '编辑应在更多下拉之前直接展示');
});

// 余额表单曾经所有字段都带 readonly，金额和备注无法输入，提交等于空表单。
test('balance form keeps amount and remark editable', () => {
  const formSrc = fs.readFileSync(
    path.join(__dirname, 'components/balanceForm/index.tsx'),
    'utf8',
  );
  for (const name of ['amount', 'remark']) {
    const start = formSrc.indexOf(`name="${name}"`);
    assert.ok(start >= 0, `找不到 ${name} 字段`);
    const block = formSrc.slice(start, formSrc.indexOf('>', start));
    assert.doesNotMatch(block, /readonly/, `${name} 字段不能是只读的`);
  }
});

// 后台备注：列表要有 remark 列，编辑表单要有 remark 字段（仅后台显示和编辑）。
test('plugin user page shows remark and has remark form field', () => {
  assert.match(src, /dataIndex:\s*['"]remark['"]/, '用户列表应包含备注列');
  assert.match(src, /plugin\.user\.remark/, '备注列应使用多语言标题');
  const formSrc = fs.readFileSync(
    path.join(__dirname, 'components/userForm/index.tsx'),
    'utf8',
  );
  assert.match(formSrc, /name="remark"/, '用户编辑表单应包含 remark 字段');
});

// 用户组 VIP 过期时间显示在用户组列内，不单独占一列。
test('expire time is rendered inside group column', () => {
  const groupStart = src.indexOf("dataIndex: 'group_id'");
  assert.ok(groupStart >= 0, '找不到用户组列');
  const nextColumn = src.indexOf('title:', groupStart + 1);
  const block = src.slice(groupStart, nextColumn > 0 ? nextColumn : undefined);
  assert.match(block, /expire_time/, '用户组列应渲染 expire_time');
});

// 手机区号要在列表可见、在编辑表单可改。
test('phone country code is shown in list and editable in form', () => {
  assert.match(src, /record\.phone_country/, '手机号列应展示区号');
  const formSrc = fs.readFileSync(
    path.join(__dirname, 'components/userForm/index.tsx'),
    'utf8',
  );
  assert.match(formSrc, /name="phone_country"/, '用户编辑表单应包含 phone_country 字段');
});

// 用户列表支持按邮箱搜索：邮箱列必须参与搜索（不能 hideInSearch），列 dataIndex 保持 email
// 对应后端 PluginUserList 的 email 参数。
// 反向对照：把 hideInSearch: true 加回邮箱列会让本用例变红。
test('email column participates in search', () => {
  const emailIdx = src.indexOf("dataIndex: 'email'");
  assert.ok(emailIdx >= 0, '找不到邮箱列（dataIndex: email）');
  const titleStart = src.lastIndexOf('title:', emailIdx);
  const nextTitle = src.indexOf('title:', emailIdx + 1);
  const block = src.slice(titleStart, nextTitle > 0 ? nextTitle : undefined);
  assert.match(block, /plugin\.user\.email/, '邮箱列应使用多语言标题');
  assert.doesNotMatch(block, /hideInSearch:\s*true/, '邮箱列必须可搜索');
});

// 邮箱/手机号验证状态：列表与编辑弹窗都要展示。
test('email and phone verification status are displayed', () => {
  assert.match(src, /record\.phone_verified/, '用户列表应展示手机号验证状态');
  assert.match(src, /record\.email_verified/, '用户列表应展示邮箱验证状态');
  const formSrc = fs.readFileSync(
    path.join(__dirname, 'components/userForm/index.tsx'),
    'utf8',
  );
  assert.match(formSrc, /phone_verified/, '编辑弹窗应展示手机号验证状态');
  assert.match(formSrc, /email_verified/, '编辑弹窗应展示邮箱验证状态');
});

// 清空用户组过期时间/生日时，提交必须归一为 Unix 秒（0=清空），
// 不能把 user state 里的 dayjs 对象序列化成 ISO 字符串导致后端 int64 解析报错。
test('date fields normalize cleared values to unix seconds', () => {
  const formSrc = fs.readFileSync(
    path.join(__dirname, 'components/userForm/index.tsx'),
    'utf8',
  );
  assert.match(formSrc, /value \? dayjs\(value\)\.unix\(\) : 0/, '日期 transform 清空时应回退 0');
  assert.match(formSrc, /data\.expire_time = toUnixSeconds\(values\.expire_time\)/, '提交时应归一 expire_time');
  assert.match(formSrc, /data\.birthday = toUnixSeconds\(values\.birthday\)/, '提交时应归一 birthday');
  assert.match(formSrc, /Object\.assign\(\{\}, user, values\)/, '不应直接改写 user state 或漏掉覆盖');
});

// 2026-12-28 现场：ProFormDatePicker 的 transform 已经把 dayjs 转成 Unix 秒，
// 提交时的 toUnixSeconds 再 dayjs(秒数) 会把秒当毫秒，写回 1970-01-21，
// 反复保存收敛到 1970-01-01；同时 0 作为 initialValues 会被 DatePicker 解析成 dayjs(0) 显示 1970-01-01。
// 反向对照：把 typeof value === 'number' 分支删掉 / 把 0 直接交给 DatePicker 都会让本用例变红。
test('expire_time avoids epoch display and double unix-second conversion', () => {
  const formSrc = fs.readFileSync(
    path.join(__dirname, 'components/userForm/index.tsx'),
    'utf8',
  );
  const toUnix = formSrc.match(/const toUnixSeconds = \(value: any\): number => \{[\s\S]*?\n  \};/);
  assert.ok(toUnix, '找不到 toUnixSeconds 定义');
  assert.match(toUnix[0], /typeof value === 'number'/, '数字（transform 已转成 Unix 秒）必须单独处理');
  assert.match(toUnix[0], /Math\.trunc\(value\)/, '已是 Unix 秒的数字应原样保留，不得再 dayjs(value)');
  assert.match(formSrc, /if \(data\.expire_time > 0\)/, '只有大于 0 才转 dayjs');
  assert.match(formSrc, /data\.expire_time = undefined/, '0=未设置时 DatePicker 应为空，不能显示 1970-01-01');
  assert.match(formSrc, /if \(data\.birthday > 0\)/, '生日同样按大于 0 判断');
  assert.match(formSrc, /data\.birthday = undefined/, '生日未设置时 DatePicker 应为空');
});

// ---------- 用户积分（P0-7 / P0-8 / P0-9）----------

const adminRoot = path.join(__dirname, '../../../..');
const integralFormSrc = fs.readFileSync(
  path.join(__dirname, 'components/integralForm/index.tsx'),
  'utf8',
);
const integralPageSrc = fs.readFileSync(path.join(__dirname, 'integral.tsx'), 'utf8');
const integralLogsSrc = fs.readFileSync(
  path.join(__dirname, 'components/integralLogs/index.tsx'),
  'utf8',
);
const userServiceSrc = fs.readFileSync(
  path.join(adminRoot, 'src/services/plugin/user.ts'),
  'utf8',
);
const routesSrc = fs.readFileSync(path.join(adminRoot, 'config/routes.ts'), 'utf8');

const langs = ['zh-CN', 'zh-TW', 'en-US', 'ru-RU'];
const pluginLocaleSrc = {};
const menuLocaleSrc = {};
for (const lang of langs) {
  pluginLocaleSrc[lang] = fs.readFileSync(
    path.join(adminRoot, 'src/locales', lang, 'plugin.ts'),
    'utf8',
  );
  menuLocaleSrc[lang] = fs.readFileSync(
    path.join(adminRoot, 'src/locales', lang, 'menu.ts'),
    'utf8',
  );
}

// 取积分列定义块（从 dataIndex: 'integral' 到下一列 title 之前）。
function integralColumnBlock() {
  const start = src.indexOf("dataIndex: 'integral'");
  assert.ok(start >= 0, '列表缺少积分列（dataIndex: integral）');
  const nextColumnTitle = src.indexOf('title:', start + 1);
  return src.slice(start, nextColumnTitle > 0 ? nextColumnTitle : undefined);
}

// 列表要展示积分且只展示一列；弹窗必须 import 与渲染成对出现（复用 balanceForm 的教训）。
// 反向对照：删掉列 → 计数变 0 变红；复制一列 → 计数变 2 变红；只渲染不 import → 第二/三条变红。
test('plugin user page shows one integral column and wires IntegralForm', () => {
  assert.equal(
    (src.match(/dataIndex:\s*['"]integral['"]/g) || []).length,
    1,
    '积分列应且仅出现一次',
  );
  assert.match(src, /plugin\.user\.integral'/, '积分列标题必须走多语言 key');
  const block = integralColumnBlock();
  assert.match(block, /hideInSearch:\s*true/, '积分列不参与搜索');
  assert.match(src, /<IntegralForm\b/, '页面应渲染 IntegralForm');
  assert.match(
    src,
    /import\s+IntegralForm\s+from\s+['"]\.\/components\/integralForm['"]/,
    'IntegralForm 必须从 ./components/integralForm 导入',
  );
});

// 积分是整数，单位就是“积分”：列表和弹窗都不能出现余额那套 /100 或 toFixed(2)。
// 反向对照：把积分列/提交改成 record.integral / 100 或 amount * 100 时这些断言变红。
test('integral value is never divided by 100 or formatted as currency', () => {
  const block = integralColumnBlock();
  assert.doesNotMatch(block, /\/\s*100\b/, '积分列不得除以 100');
  assert.doesNotMatch(block, /toFixed\(2\)/, '积分列不得按金额格式化');
  assert.doesNotMatch(integralFormSrc, /\/\s*100\b/, '积分表单不得除以 100');
  assert.doesNotMatch(
    integralFormSrc,
    /Math\.round\(amount\s*\*\s*100\)/,
    '积分提交不得像余额那样把金额乘以 100',
  );
  assert.match(integralFormSrc, /precision:\s*0/, '积分输入必须是整数');
});

// 行内新增“调整积分”和“积分记录”两个操作，key 不能和已有操作/彼此重复（重复 key 会丢操作）。
// 反向对照：把 key 改成 "edit" 或删掉 integral-logs 的 key，计数/唯一性断言变红。
test('row actions include unique integral and integral-logs keys', () => {
  assert.equal((src.match(/key: 'integral'/g) || []).length, 1);
  assert.equal((src.match(/key: 'integral-logs'/g) || []).length, 1);
  assert.match(
    src,
    /history\.push\(`\/plugin\/commerce\/user\/integral\?user_id=\$\{record\.id\}`\)/,
    '积分记录入口应带 user_id 跳转到 /plugin/commerce/user/integral',
  );
});

// 调整积分必须调用新 service，并原样提交 user_id / amount / remark；正负号是 amount 本身，
// 不做单位换算。反向对照：改传 balance / 改调 pluginAddUserBalance / 不传 remark 时变红。
test('integral form submits user_id, amount and remark to pluginAddUserIntegral', () => {
  assert.match(
    integralFormSrc,
    /import\s*\{\s*pluginAddUserIntegral\s*\}\s*from\s*['"]@\/services['"]/,
    '必须复用 @/services 导出的 pluginAddUserIntegral',
  );
  assert.match(integralFormSrc, /user_id:\s*props\.user\??\.id/, '应传 user_id');
  assert.match(integralFormSrc, /\bamount,/, '应原样传整数 amount');
  assert.match(integralFormSrc, /\bremark,/, '应传 remark');
  assert.match(integralFormSrc, /res\.code === 0/, '应按后端 code 判断成功');
  assert.match(
    integralFormSrc,
    /message\.error\([\s\S]*res\.msg/,
    '后端失败（如积分不足）应展示后端 msg',
  );
});

// service 必须是契约里的两个端点，方法也不能写反。
// 反向对照：把 URL 改成 /plugin/user/balance 或把 post/get 互换时变红。
test('user service exposes integral endpoints with the agreed URLs', () => {
  const addFn = userServiceSrc.match(
    /export async function pluginAddUserIntegral\s*\([\s\S]*?\n\}/,
  );
  assert.ok(addFn, 'services/plugin/user.ts 缺少 pluginAddUserIntegral');
  assert.match(
    addFn[0],
    /return post\(\{[\s\S]*url:\s*['"]\/plugin\/user\/integral['"]/,
    'pluginAddUserIntegral 必须是 POST /plugin/user/integral',
  );

  const logsFn = userServiceSrc.match(
    /export async function pluginGetUserIntegralLogs\s*\([\s\S]*?\n\}/,
  );
  assert.ok(logsFn, 'services/plugin/user.ts 缺少 pluginGetUserIntegralLogs');
  assert.match(
    logsFn[0],
    /return get\(\{[\s\S]*url:\s*['"]\/plugin\/user\/integral\/logs['"]/,
    'pluginGetUserIntegralLogs 必须是 GET /plugin/user/integral/logs',
  );
});

// 积分记录页必须存在并接上新 service，日期筛选要转成 unix 秒的 start_time/end_time。
// 反向对照：页面缺失、改回调 pluginGetFinances、漏掉协议需要的 time 字段都会变红。
test('integral logs page calls pluginGetUserIntegralLogs with time range', () => {
  assert.match(
    integralLogsSrc,
    /pluginGetUserIntegralLogs\(/,
    '积分记录页必须调用 pluginGetUserIntegralLogs',
  );
  assert.match(integralLogsSrc, /res\.code === 0/, 'success 应按后端 code 判定');
  assert.match(integralLogsSrc, /res\.total/, '应返回 total 供分页');
  assert.match(integralLogsSrc, /query\.start_time\s*=/, '开始日期应转为 start_time');
  assert.match(integralLogsSrc, /query\.end_time\s*=/, '结束日期应转为 end_time');
  assert.match(
    integralPageSrc,
    /URLSearchParams\(window\.location\.search\)/,
    '应从 URL query 预填 user_id',
  );
  assert.match(integralLogsSrc, /dayjs\(params\.start_date\)/, '日期应使用 dayjs 转换');
});

// 路由必须挂在 /plugin/commerce 分组下（与 /plugin/commerce/user 一致的新路由），组件指向新页面。
// 反向对照：删掉路由、把 path/component 写错时变红。
test('/plugin/commerce/user/integral route is registered under /plugin/commerce', () => {
  const commerceStart = routesSrc.indexOf("path: '/plugin/commerce'");
  assert.ok(commerceStart >= 0, '找不到 /plugin/commerce 路由组');
  const channelStart = routesSrc.indexOf("path: '/plugin/channel'", commerceStart);
  const block = routesSrc.slice(
    commerceStart,
    channelStart > 0 ? channelStart : undefined,
  );
  assert.match(block, /path:\s*['"]\/plugin\/commerce\/user\/integral['"]/, '缺少 /plugin/commerce/user/integral 路由');
  assert.match(block, /hideInMenu:\s*true/);
  assert.ok(!routesSrc.includes("path: '/customer/integral'"), '旧路由 /customer/integral 仍残留');
  assert.match(
    block,
    /component:\s*['"]@\/pages\/plugin\/user\/integral['"]/,
    '路由组件应指向 @/pages/plugin/user/integral',
  );
});

const requiredIntegralLocaleKeys = [
  'plugin.user.integral',
  'plugin.user.change-integral',
  'plugin.user.integral-logs',
  'plugin.user.integral.tips',
  'plugin.user.integral-current',
  'plugin.user.integral-change',
  'plugin.user.integral-remark',
  'plugin.user.integral-remark.placeholder',
  'plugin.user.integral.amount.placeholder',
  'plugin.user.integral.error',
  'plugin.user.integral.success',
  'plugin.user.integral.amount.required',
  'plugin.user.integral.remark.required',
  'plugin.user.integral-type.charge',
  'plugin.user.integral-type.system',
  'plugin.user.integral-type.refund',
  'plugin.user.integral-type.admin',
  'plugin.user.integral-type.exchange',
  'plugin.user.integral-type.register',
  'plugin.user.integral-type.order-reward',
  'plugin.user.integral-log.user',
  'plugin.user.integral-log.after',
  'plugin.user.integral-log.type',
  'plugin.user.integral-log.order',
  'plugin.user.integral-log.time',
  'plugin.user.integral-log.start-date',
  'plugin.user.integral-log.end-date',
  'plugin.user.integral-log.export',
  'plugin.user.integral-log.exporting',
  'plugin.user.integral-log.export-success',
  'plugin.user.integral-log.export-failed',
  'plugin.user.integral-log.order-placeholder',
  'plugin.user.integral-readonly-tip',
  'plugin.finance.integral-logs',
];

// 4 份语言包都必须补齐积分相关的列名/弹窗/枚举/记录页文案与菜单名。
// 反向对照：删掉任意一份语言包里的任一 key 时变红。
test('all four locales carry the integral keys and menu entry', () => {
  for (const lang of langs) {
    for (const id of requiredIntegralLocaleKeys) {
      assert.ok(
        pluginLocaleSrc[lang].includes(`'${id}':`),
        `${lang} plugin.ts 缺少键 ${id}`,
      );
    }
    assert.ok(
      menuLocaleSrc[lang].includes("'menu.customer.integral':"),
      `${lang} menu.ts 缺少菜单键 menu.customer.integral`,
    );
  }
});

// 积分记录页：类型枚举必须把 3=注册赠送、4=订单完成奖励 映射到新多语言 key，
// 且原有 1/2/7/10/11 不能被挤掉。
// 反向对照：删掉 3/4 分支、把编号写错（如 3 映射到 charge）或删掉旧分支时断言变红。
test('integral logs page maps type 3 and 4 to the new locale keys', () => {
  const enumStart = integralLogsSrc.indexOf('valueEnum: {');
  assert.ok(enumStart >= 0, '积分记录页缺少类型 valueEnum');
  const enumEnd = integralLogsSrc.indexOf('title:', enumStart);
  assert.ok(enumEnd > enumStart, '找不到类型列结束位置');
  const enumBlock = integralLogsSrc.slice(enumStart, enumEnd);
  const expected = [
    [1, 'charge'],
    [2, 'system'],
    [3, 'register'],
    [4, 'order-reward'],
    [7, 'refund'],
    [10, 'admin'],
    [11, 'exchange'],
  ];
  for (const [value, key] of expected) {
    assert.match(
      enumBlock,
      new RegExp(
        `\\b${value}:\\s*\\{\\s*text:\\s*intl\\.formatMessage\\(\\{\\s*id:\\s*'plugin\\.user\\.integral-type\\.${key}'`,
      ),
      `类型 ${value} 必须映射到 plugin.user.integral-type.${key}`,
    );
  }
});

// 页面里动态/静态引用的每个 plugin.user.integral* 键都必须在 4 份语言包中存在。
// 反向对照：在页面新写一个 key 但漏加语言包，此测试会按实际引用集合变红。
test('every plugin.user.integral key referenced by the UI exists in all locales', () => {
  const userFormSrc = fs.readFileSync(
    path.join(__dirname, 'components/userForm/index.tsx'),
    'utf8',
  );
  const financeSrc = fs.readFileSync(
    path.join(__dirname, '../finance/index.tsx'),
    'utf8',
  );
  const sources = [
    src,
    integralFormSrc,
    integralPageSrc,
    integralLogsSrc,
    userFormSrc,
    financeSrc,
  ].join('\n');
  const ids = [
    ...new Set(sources.match(/plugin\.user\.[A-Za-z0-9._-]+/g) || []),
  ].filter((id) => id.startsWith('plugin.user.integral'));
  assert.ok(ids.length >= 20, `只解析出 ${ids.length} 个积分键，正则可能失效`);
  for (const id of ids) {
    for (const lang of langs) {
      assert.ok(
        pluginLocaleSrc[lang].includes(`'${id}':`),
        `${lang} plugin.ts 缺少页面引用的键 ${id}`,
      );
    }
  }
});
