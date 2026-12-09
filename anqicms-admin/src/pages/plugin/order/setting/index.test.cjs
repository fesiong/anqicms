const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const src = fs.readFileSync(path.join(__dirname, 'index.tsx'), 'utf8');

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
