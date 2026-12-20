const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

// 优惠券积分兑换（P1-1）前端护栏。
// 契约：type === 6 为积分兑换券，need_integral 单位是积分本身（整数，不是分），
// 后端 /plugin/coupon/detail 以全量更新语义保存优惠券表单。
const formSrc = fs.readFileSync(
  path.join(__dirname, 'components/form.tsx'),
  'utf8',
);
const couponSrc = fs.readFileSync(path.join(__dirname, 'coupon.tsx'), 'utf8');
const couponCodesSrc = fs.readFileSync(
  path.join(__dirname, 'components/couponCodes.tsx'),
  'utf8',
);

// ---------- 表单：need_integral 字段 ----------

// 新增/编辑表单里 need_integral 必须且只能渲染一次，并且被 type === 6 条件包住。
// （ProForm 的 fieldProps.onChange 会截断表单自身的 onChange，所以这里用
//  ProFormDependency 订阅表单值里的 type，而不是给 type 选择框挂 fieldProps.onChange。）
// 反向对照：
//  - 删掉 need_integral 字段 → 「找不到 name="need_integral"」变红；
//  - 去掉 type === 6 条件、无条件渲染 → 条件与字段的距离断言变红，且计数断言（若复制字段）变红；
//  - 把 type === 6 改成 type === 5 / 去掉 ProFormDependency → 断言变红。
test('coupon form renders need_integral once, gated by type === 6', () => {
  const fieldMatches = formSrc.match(/name="need_integral"/g) || [];
  assert.equal(fieldMatches.length, 1, 'need_integral 字段应且仅出现一次');

  assert.match(
    formSrc,
    /<ProFormDependency name=\{\['type'\]\}>/,
    '积分字段必须订阅表单里的 type 值（ProFormDependency）才能随类型切换显隐',
  );

  const fieldPos = formSrc.indexOf('name="need_integral"');
  assert.ok(fieldPos >= 0, '找不到 name="need_integral"');
  // 用 lastIndexOf：提交守卫里也有 `if (coupon.type === 6)`，要取字段之前最近的那处条件。
  const gatePos = formSrc.lastIndexOf('type === 6', fieldPos);
  assert.ok(gatePos >= 0, '缺少 type === 6 条件渲染');
  assert.ok(
    fieldPos - gatePos < 200,
    'need_integral 字段必须紧跟 type === 6 条件（条件渲染），不能无条件渲染',
  );

  // 字段块内必须保持非负整数输入与必填校验；反向对照：把 precision: 0 改成 2 或删掉 rules 即变红。
  const fieldBlock = formSrc.slice(fieldPos, formSrc.indexOf('</ProFormDependency>', fieldPos));
  assert.match(fieldBlock, /min=\{0\}/, '所需积分不能为负数');
  assert.match(fieldBlock, /precision:\s*0/, '所需积分必须是整数');
  assert.match(fieldBlock, /required:\s*true/, '积分兑换券必须要求填写所需积分');
  // 标签/提示/错误文案必须走多语言 key。反向对照：硬编码中文或漏 key 时变红。
  for (const id of [
    'plugin.coupon.need-integral',
    'plugin.coupon.need-integral.required',
    'plugin.coupon.need-integral.tip',
  ]) {
    assert.ok(fieldBlock.includes(id), `need_integral 字段缺少多语言 key ${id}`);
  }
});

// 积分单位就是积分本身：任何含 need_integral 的代码都不得像金额那样 /100 或 *100。
// 反向对照：把 `coupon.need_integral = Number(coupon.need_integral || 0)` 改成
// `/ 100`、或把 need_integral 塞进 useEffect 的金额归一化块（那里全是 /100），本测试变红。
test('need_integral is never passed through the /100 currency conversion', () => {
  const lines = formSrc.split('\n').filter((line) => /need_integral/.test(line));
  assert.ok(lines.length >= 2, `只找到 ${lines.length} 行含 need_integral 的代码，正则可能失效`);
  for (const line of lines) {
    assert.doesNotMatch(
      line,
      /\/\s*100|\*\s*100|toFixed/,
      `need_integral 不得做金额换算：${line.trim()}`,
    );
  }

  // initialValues 预处理（useEffect）里本来只做 money/percent/need_money 的 /100 与 *1000，
  // need_integral 不应进入该块。反向对照：照着 need_money 抄一行除以 100 → 变红。
  const effectStart = formSrc.indexOf('useEffect(() => {');
  assert.ok(effectStart >= 0, '找不到表单 initialValues 预处理 useEffect');
  const effectEnd = formSrc.indexOf('}, []);', effectStart);
  assert.ok(effectEnd > effectStart, 'useEffect 结束标记缺失');
  const effectBlock = formSrc.slice(effectStart, effectEnd);
  assert.doesNotMatch(
    effectBlock,
    /need_integral/,
    'need_integral 不应进入金额换算的 useEffect',
  );
});

// 提交时 type === 6 必须把 need_integral 归一为整数，并且仍然调用 pluginSaveCoupon。
// 反向对照：删掉 if (coupon.type === 6) 守卫、删掉 Number(... || 0)、
// 或把 pluginSaveCoupon(coupon) 换成别的 service，本测试变红。
test('submit normalizes need_integral for type 6 and still calls pluginSaveCoupon', () => {
  assert.match(
    formSrc,
    /import\s*\{\s*pluginSaveCoupon\s*\}\s*from\s*['"]@\/services['"]/,
    '必须复用 @/services 导出的 pluginSaveCoupon',
  );
  assert.match(
    formSrc,
    /await pluginSaveCoupon\(coupon\)/,
    '提交必须调用 pluginSaveCoupon(coupon)',
  );

  const assignPos = formSrc.indexOf('Object.assign(props.coupon, values)');
  const guardMatch = formSrc.match(
    /if\s*\(\s*coupon\.type === 6\s*\)\s*\{\s*coupon\.need_integral = Number\(\s*coupon\.need_integral \|\| 0\s*\);\s*\}/,
  );
  const savePos = formSrc.indexOf('pluginSaveCoupon(coupon)');
  assert.ok(assignPos >= 0, '找不到 Object.assign(props.coupon, values)');
  assert.ok(guardMatch, '缺少 type === 6 时 need_integral 的整数归一守卫');
  const guardPos = formSrc.indexOf(guardMatch[0]);
  assert.ok(
    guardPos > assignPos && guardPos < savePos,
    'need_integral 守卫必须在 Object.assign(props.coupon, values) 之后、pluginSaveCoupon(coupon) 之前',
  );

  // 原有金额/百分比换算不能被改坏。反向对照：把 money * 100 改成 need_integral 或删掉任一换算 → 变红。
  assert.match(formSrc, /coupon\.money = Number\(\(coupon\.money \* 100\)\.toFixed\(0\)\)/);
  assert.match(formSrc, /coupon\.max_money = Number\(\(coupon\.max_money \* 100\)\.toFixed\(0\)\)/);
  assert.match(formSrc, /coupon\.need_money = Number\(\(coupon\.need_money \* 100\)\.toFixed\(0\)\)/);
  assert.match(formSrc, /if \(coupon\.money_type === 2\) \{\s*coupon\.money = Number\(coupon\.percent\);/);
});

// ---------- 列表：所需积分列 ----------

function couponColumnBlock(dataIndex) {
  const dataPos = couponSrc.indexOf(`dataIndex: '${dataIndex}'`);
  assert.ok(dataPos >= 0, `优惠券列表缺少 dataIndex: '${dataIndex}' 列`);
  // 列定义里 title 在 dataIndex 之前：从本列 title 取到下一列 title。
  const titlePos = couponSrc.lastIndexOf('title:', dataPos);
  const nextTitle = couponSrc.indexOf('title:', dataPos + 1);
  return couponSrc.slice(titlePos, nextTitle > 0 ? nextTitle : undefined);
}

// 优惠券列表在「金额」列之后新增「所需积分」列，仅 type === 6 显示 need_integral，其余显示 '-'。
// 反向对照：
//  - 删掉该列 → 「缺少 dataIndex: 'need_integral' 列」变红；
//  - 去掉 record.type === 6 判断（所有类型都显示 need_integral）→ 条件断言变红；
//  - 列里对 need_integral 做 / 100 或 toFixed → 单位断言变红；
//  - 把列挪到金额列之前/挪出列表 → 顺序断言变红。
test('coupon list shows need_integral column only for type 6', () => {
  const count = (couponSrc.match(/dataIndex:\s*'need_integral'/g) || []).length;
  assert.equal(count, 1, '所需积分列应且仅出现一次');

  const block = couponColumnBlock('need_integral');
  assert.match(block, /plugin\.coupon\.need-integral/, '所需积分列标题必须走多语言 key');
  assert.match(block, /hideInSearch:\s*true/, '所需积分列不参与搜索');
  assert.match(
    block,
    /record\.type === 6\s*\?\s*record\.need_integral\s*:\s*'-'/,
    '仅 type === 6 显示 record.need_integral，其余类型显示 -',
  );
  assert.doesNotMatch(block, /\/\s*100|toFixed/, '所需积分列不得做金额换算');

  const moneyPos = couponSrc.indexOf("dataIndex: 'money'");
  const needPos = couponSrc.indexOf("dataIndex: 'need_integral'");
  const startTimePos = couponSrc.indexOf("dataIndex: 'start_time'");
  assert.ok(
    moneyPos >= 0 && needPos > moneyPos && startTimePos > needPos,
    '所需积分列应位于金额列之后、生效时间列之前',
  );

  // 原有列/行为不变：仍然保留 columnsState 持久化与 pluginGetCoupons 请求。
  assert.match(couponSrc, /persistenceKey:\s*'plugin-coupons-table'/);
  assert.match(couponSrc, /return pluginGetCoupons\(params\)/);
});

// ---------- 优惠码弹窗：type 6 不支持批量生成 ----------

// 积分兑换券由用户自行用积分兑换，后台「生成优惠码」会被后端拒绝，所以 type === 6 时
// 工具栏必须隐藏生成按钮并给出提示；其余（列表、绑定用户、删除）保持不变。
// 反向对照：
//  - 去掉 props.coupon?.type === 6 守卫（始终显示生成按钮）→ type 6 守卫断言变红；
//  - 把提示文案放到 else 分支或生成按钮放到 type 6 分支 → 分支位置断言变红；
//  - 删掉 pluginGetCouponCodes 请求 → 列表保留断言变红。
test('coupon codes modal hides the generate button for type 6', () => {
  const tbStart = couponCodesSrc.indexOf('toolBarRender');
  assert.ok(tbStart >= 0, '找不到优惠码表格的 toolBarRender');
  const tbEnd = couponCodesSrc.indexOf('tableAlertOptionRender', tbStart);
  const tbBlock = couponCodesSrc.slice(tbStart, tbEnd > 0 ? tbEnd : undefined);

  const guardPos = tbBlock.search(/props\.coupon\?\.type === 6/);
  assert.ok(guardPos >= 0, 'toolBarRender 必须按 props.coupon?.type === 6 分支');

  const hintPos = tbBlock.indexOf('plugin.coupon.integral.exchange-only');
  const generatePos = tbBlock.indexOf('plugin.coupon.code.generate');
  assert.ok(hintPos > guardPos, '缺少积分兑换券的提示文案 plugin.coupon.integral.exchange-only');
  assert.ok(
    generatePos > hintPos,
    '生成按钮必须位于 type === 6 判断之后的 else 分支',
  );

  // 提示在 true 分支（不能先出现 else 分隔符），生成按钮在 else 分支。
  assert.doesNotMatch(
    tbBlock.slice(guardPos, hintPos),
    /:\s*\[/,
    '兑换提示必须位于 type === 6 的 true 分支',
  );
  assert.match(
    tbBlock.slice(guardPos, generatePos),
    /:\s*\[/,
    '生成按钮必须位于 type === 6 的 else 分支',
  );

  // 列表查询、绑定、删除等原有能力保留。
  assert.match(couponCodesSrc, /await pluginGetCouponCodes\(params\)/);
  assert.match(couponCodesSrc, /pluginSaveCouponCode\(/);
  assert.match(couponCodesSrc, /pluginDeleteCouponCode\(/);
});

// ---------- 多语言（4 份语言包） ----------

const langs = ['zh-CN', 'zh-TW', 'en-US', 'ru-RU'];
const adminRoot = path.join(__dirname, '../../..');
const requiredLocaleKeys = [
  'plugin.coupon.need-integral',
  'plugin.coupon.need-integral.tip',
  'plugin.coupon.need-integral.required',
  'plugin.coupon.integral.exchange-only',
];

// 4 份语言包都必须补齐优惠券积分相关文案，且每份只声明一次（不重复 key）。
// 反向对照：删掉任意一份语言包里的任一 key，或复制出重复 key，本测试变红。
test('all four locales carry the coupon integral keys exactly once', () => {
  for (const lang of langs) {
    const localeSrc = fs.readFileSync(
      path.join(adminRoot, 'src/locales', lang, 'plugin.ts'),
      'utf8',
    );
    for (const id of requiredLocaleKeys) {
      const occurrences = (
        localeSrc.match(new RegExp(`'${id.replace(/\./g, '\\.')}':`, 'g')) || []
      ).length;
      assert.equal(
        occurrences,
        1,
        `${lang} plugin.ts 中键 ${id} 应出现且仅出现一次（实际 ${occurrences} 次）`,
      );
    }
  }
});
