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

// 同一行的「更改余额 / 修改 / 删除」曾共用 key="edit"，React 会丢弃重复 key，
// 表现为其中一个操作点了没反应。三个操作必须各有唯一 key。
test('row actions use unique react keys', () => {
  assert.equal((src.match(/key="edit"/g) || []).length, 1);
  assert.equal((src.match(/key="balance"/g) || []).length, 1);
  assert.equal((src.match(/key="delete"/g) || []).length, 1);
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
