const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const src = fs.readFileSync(path.join(__dirname, 'detail.tsx'), 'utf8');

// 需求 #8：后台文档编辑页可选关联产品分类，提交时数值化。
function checkRelatedCategory(source) {
  const errors = [];
  if (!/name="related_category_id"/.test(source)) {
    errors.push('缺少 related_category_id 表单字段');
  }
  if (!/related_category_id\s*=\s*Number\(/.test(source)) {
    errors.push('提交时必须把 related_category_id 数值化（空值归 0）');
  }
  if (!/getCategories\(\s*\{\s*type:\s*1,\s*module_id:\s*2\s*,?\s*\}\s*\)/s.test(source)) {
    errors.push('产品分类数据源必须请求 getCategories({ type: 1, module_id: 2 })');
  }
  return errors;
}

test('archive detail supports related product category', () => {
  assert.deepEqual(checkRelatedCategory(src), []);
});

// 反向对照：删掉提交时的数值化语句必须报错，证明断言不是空转。
test('guard catches missing numeric submit', () => {
  const broken = src.replace(
    /postData\.related_category_id = Number\(values\.related_category_id \|\| 0\);/,
    '',
  );
  assert.notEqual(broken, src, '测试前提：源码里应存在数值化语句');
  assert.ok(checkRelatedCategory(broken).length > 0);
});
