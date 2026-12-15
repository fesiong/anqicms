const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');

const src = fs.readFileSync(path.join(__dirname, 'index.tsx'), 'utf8');

test('清空 robots 保存后用后端回传的默认内容回填表单', () => {
  assert.match(
    src,
    /const savedRobots = res\.data\?\.robots;/,
    '保存接口已回传实际 robots 内容（清空时是默认生成版），页面需读取它',
  );
  assert.match(
    src,
    /formRef\.current\?\.setFieldsValue\(\{\s*robots: savedRobots\s*\}\)/,
    '回填必须写回 ProForm（initialValues 只在挂载时生效）',
  );
  assert.match(src, /<ProForm\s+formRef=\{formRef\}/s, 'ProForm 需绑定 formRef');
});
