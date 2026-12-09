const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const src = fs.readFileSync(path.join(__dirname, 'index.tsx'), 'utf8');

// 需求 #1：邮件订阅列表要能多选并批量删除。
test('subscription table supports row selection and batch delete', () => {
  assert.match(src, /rowSelection=\{\{/, '订阅表必须开启 rowSelection');
  assert.match(
    src,
    /handleDelete\(selectedRowKeys\)/,
    '工具栏批量删除按钮必须调用同一个删除处理函数',
  );
  assert.match(
    src,
    /ids:\s*selectedRowKeys/,
    '批量删除必须把选中项作为 ids 一次性提交，不能循环单删',
  );
});

// 反向对照：确认读到的确实是订阅列表页。
test('subscription page is the one under test', () => {
  assert.match(src, /pluginGetSubscribers/, '找不到订阅列表请求，断言会空转');
});
