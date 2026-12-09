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
