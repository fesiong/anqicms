const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const src = fs.readFileSync(path.join(__dirname, 'subscription.tsx'), 'utf8');

// 需求 #9.1：营销订阅页与插件订阅页对齐，支持勾选后一次性批量删除。
test('promotion subscription supports row selection and batch delete', () => {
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
  assert.doesNotMatch(
    src,
    /for\s*\(\s*let\s+item\s+of\s+selectedRowKeys\s*\)/,
    '不得再循环逐条调用删除接口',
  );
});

// 页面身份断言：防止读到别的文件导致断言空转。
test('promotion subscription page is the one under test', () => {
  assert.match(src, /pluginGetSubscribers/, '找不到订阅列表请求，断言会空转');
  assert.match(src, /menu\.promotion\.subscription/, '页面标识不匹配');
});
