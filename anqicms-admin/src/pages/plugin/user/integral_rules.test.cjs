const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

// P2-3 积分规则扩展（上限 / 冻结 / 过期）前端护栏。
//
// 反向对照：
//   - 设置页删掉 integral_max / integral_expire_days，或改回直接改 setting 对象导致保存被吞 → 第 1 条变红；
//   - 调整积分弹窗删掉 freeze/unfreeze 分支，或冻结/解冻不传带符号的 amount → 第 2 条变红；
//   - service 把 URL 写成别的路径或把 post 改成 get → 第 3 条变红；
//   - 流水类型枚举漏掉 12/13/14 → 第 4 条变红；
//   - 用户编辑弹窗不展示冻结/可用积分或做了除以 100 换算 → 第 5 条变红；
//   - 任一语言包漏掉新 key → 第 6 条变红。

const adminRoot = path.join(__dirname, '../../../..');
const settingSrc = fs.readFileSync(
  path.join(__dirname, 'components/setting/index.tsx'),
  'utf8',
);
const integralFormSrc = fs.readFileSync(
  path.join(__dirname, 'components/integralForm/index.tsx'),
  'utf8',
);
const userFormSrc = fs.readFileSync(
  path.join(__dirname, 'components/userForm/index.tsx'),
  'utf8',
);
const logsSrc = fs.readFileSync(
  path.join(__dirname, 'components/integralLogs/index.tsx'),
  'utf8',
);
const serviceSrc = fs.readFileSync(
  path.join(adminRoot, 'src/services/plugin/user.ts'),
  'utf8',
);

const langs = ['zh-CN', 'zh-TW', 'en-US', 'ru-RU'];
const localeSrc = {};
for (const lang of langs) {
  localeSrc[lang] = fs.readFileSync(
    path.join(adminRoot, 'src/locales', lang, 'plugin.ts'),
    'utf8',
  );
}

test('setting page exposes integral_max and integral_expire_days without /100', () => {
  assert.match(settingSrc, /name="integral_max"/, '设置页缺少 integral_max');
  assert.match(
    settingSrc,
    /name="integral_expire_days"/,
    '设置页缺少 integral_expire_days',
  );
  assert.match(
    settingSrc,
    /setSetting\(\(prev: any\) => \(\{\s*\.\.\.prev,\s*integral_max:\s*Number\(value\) \|\| 0,/,
    'integral_max 必须用不可变 setSetting(prev => ...) 写入',
  );
  assert.match(
    settingSrc,
    /setSetting\(\(prev: any\) => \(\{\s*\.\.\.prev,\s*integral_expire_days:\s*Number\(value\) \|\| 0,/,
    'integral_expire_days 必须用不可变 setSetting(prev => ...) 写入',
  );
  for (const field of ['integral_max', 'integral_expire_days']) {
    const start = settingSrc.indexOf(`name="${field}"`);
    const end = settingSrc.indexOf('/>', start);
    const block = settingSrc.slice(start, end);
    assert.match(block, /precision:\s*0/, `${field} 必须是整数输入`);
    assert.match(block, /min:\s*0/, `${field} 最小值必须为 0`);
    assert.match(block, /step:\s*1/, `${field} 步长必须为 1`);
  }
  assert.doesNotMatch(settingSrc, /\/\s*100\b/, '设置页不得做除以 100 换算');
});

test('integral form supports adjust/freeze/unfreeze and signs freeze amount', () => {
  assert.match(
    integralFormSrc,
    /import\s*\{\s*pluginAddUserIntegral\s*\}\s*from\s*['"]@\/services['"]/,
    '保留 pluginAddUserIntegral 的独立导入',
  );
  assert.match(
    integralFormSrc,
    /import\s*\{\s*pluginFreezeUserIntegral\s*\}\s*from\s*['"]@\/services['"]/,
    'pluginFreezeUserIntegral 必须单独导入',
  );
  for (const op of ['adjust', 'freeze', 'unfreeze']) {
    assert.match(
      integralFormSrc,
      new RegExp(`value:\\s*'${op}'`),
      `缺少操作类型 ${op}`,
    );
  }
  assert.match(
    integralFormSrc,
    /plugin\.user\.integral-operation/,
    '操作类型选择应走多语言 key',
  );
  // 冻结传正数、解冻传负数。
  assert.match(
    integralFormSrc,
    /pluginFreezeUserIntegral\(\{[\s\S]*?user_id:\s*props\.user\?\.id,\s*amount:\s*Math\.abs\(rawAmount\),\s*remark,/,
    '冻结应传正数 amount',
  );
  assert.match(
    integralFormSrc,
    /pluginFreezeUserIntegral\(\{[\s\S]*?user_id:\s*props\.user\?\.id,\s*amount:\s*-Math\.abs\(rawAmount\),\s*remark,/,
    '解冻应传负数 amount',
  );
  // 展示当前/冻结/可用积分，整数原值不换算。
  assert.match(integralFormSrc, /props\.user\?\.integral \?\? 0/);
  assert.match(integralFormSrc, /props\.user\?\.frozen_integral \?\? 0/);
  assert.match(integralFormSrc, /currentIntegral - frozenIntegral/);
  assert.match(integralFormSrc, /precision:\s*0/);
  assert.match(
    integralFormSrc,
    /min:\s*operation === 'adjust' \? undefined : 1/,
    '冻结/解冻金额最小值应为 1',
  );
  assert.doesNotMatch(integralFormSrc, /\/\s*100\b/, '积分表单不得除以 100');
  assert.doesNotMatch(
    integralFormSrc,
    /Math\.round\(amount\s*\*\s*100\)/,
    '积分提交不得乘以 100',
  );
});

test('user service exposes freeze endpoint with POST /plugin/user/integral/freeze', () => {
  const fn = serviceSrc.match(
    /export async function pluginFreezeUserIntegral\s*\([\s\S]*?\n\}/,
  );
  assert.ok(fn, 'services/plugin/user.ts 缺少 pluginFreezeUserIntegral');
  assert.match(fn[0], /return post\(\{/, '冻结接口必须是 POST');
  assert.match(
    fn[0],
    /url:\s*['"]\/plugin\/user\/integral\/freeze['"]/,
    '冻结接口 URL 必须是 /plugin/user/integral/freeze',
  );
  assert.match(fn[0], /body,/, '冻结接口必须透传请求体');
});

test('integral logs maps type 12/13/14 and shows frozen columns', () => {
  const enumStart = logsSrc.indexOf('valueEnum: {');
  assert.ok(enumStart >= 0, '流水类型缺少 valueEnum');
  const enumEnd = logsSrc.indexOf('title:', enumStart);
  assert.ok(enumEnd > enumStart, '找不到类型列结束位置');
  const enumBlock = logsSrc.slice(enumStart, enumEnd);
  const expected = [
    [12, 'freeze'],
    [13, 'unfreeze'],
    [14, 'expire'],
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
  assert.match(
    logsSrc,
    /dataIndex:\s*'frozen_integral'/,
    '流水页应展示冻结变动列',
  );
  assert.match(
    logsSrc,
    /dataIndex:\s*'after_frozen_integral'/,
    '流水页应展示变动后冻结列',
  );
});

test('user form shows frozen and available integral read-only', () => {
  assert.match(
    userFormSrc,
    /plugin\.user\.integral-frozen/,
    '用户编辑弹窗应展示冻结积分标签',
  );
  assert.match(
    userFormSrc,
    /plugin\.user\.integral-available/,
    '用户编辑弹窗应展示可用积分标签',
  );
  assert.match(userFormSrc, /user\.frozen_integral \?\? 0/, '应展示冻结积分原值');
  assert.match(
    userFormSrc,
    /\(user\.integral \?\? 0\) - \(user\.frozen_integral \?\? 0\)/,
    '可用积分应为总积分减冻结积分',
  );
  assert.doesNotMatch(
    userFormSrc,
    /\/\s*100\b/,
    '用户编辑弹窗积分展示不得除以 100',
  );
});

const requiredLocaleKeys = [
  'plugin.user.integral-operation',
  'plugin.user.integral-operation.adjust',
  'plugin.user.integral-operation.freeze',
  'plugin.user.integral-operation.unfreeze',
  'plugin.user.integral-frozen',
  'plugin.user.integral-available',
  'plugin.user.integral.freeze-amount',
  'plugin.user.integral.freeze.amount.placeholder',
  'plugin.user.integral.freeze.amount.required',
  'plugin.user.integral-type.freeze',
  'plugin.user.integral-type.unfreeze',
  'plugin.user.integral-type.expire',
  'plugin.user.integral-log.frozen-change',
  'plugin.user.integral-log.after-frozen',
  'plugin.user.integral_max',
  'plugin.user.integral_max.description',
  'plugin.user.integral_expire_days',
  'plugin.user.integral_expire_days.description',
];

test('all P2-3 locale keys exist in four language packs', () => {
  for (const lang of langs) {
    for (const key of requiredLocaleKeys) {
      assert.ok(
        localeSrc[lang].includes(`'${key}':`),
        `${lang} plugin.ts 缺少键 ${key}`,
      );
    }
  }
  const sources = [settingSrc, integralFormSrc, userFormSrc, logsSrc].join('\n');
  const referenced = [
    ...new Set(sources.match(/plugin\.[A-Za-z0-9._-]+/g) || []),
  ].filter((id) => id.startsWith('plugin.user.integral'));
  assert.ok(
    referenced.length >= 20,
    `只解析出 ${referenced.length} 个积分键，正则可能失效`,
  );
  for (const id of referenced) {
    for (const lang of langs) {
      assert.ok(
        localeSrc[lang].includes(`'${id}':`),
        `${lang} plugin.ts 缺少页面引用的键 ${id}`,
      );
    }
  }
});
