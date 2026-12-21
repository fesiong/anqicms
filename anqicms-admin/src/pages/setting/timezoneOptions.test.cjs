const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, '../../..');

test('system setting exposes a searchable timezone selector', () => {
  const src = fs.readFileSync(
    path.join(root, 'src/pages/setting/system.tsx'),
    'utf8',
  );
  assert.match(src, /name="timezone"/, '缺少时区字段');
  assert.match(src, /getTimezoneOptions/, '时区选项未走 helper');
  assert.match(src, /setting\.system\.timezone-description/, '缺少时区说明');
  // tab 式设置页必须提交全量字段，否则切 tab 保存会清空其它配置
  assert.match(src, /getFieldsValue\(true\)/, '切 tab 会清空其它 tab 的配置');
});

test('timezone locale keys exist in all admin locales', () => {
  for (const loc of ['zh-CN', 'zh-TW', 'en-US', 'ru-RU']) {
    const src = fs.readFileSync(
      path.join(root, `src/locales/${loc}/setting.ts`),
      'utf8',
    );
    assert.match(src, /'setting\.system\.timezone':/, `${loc} 缺少时区名称文案`);
    assert.match(
      src,
      /'setting\.system\.timezone-description':/,
      `${loc} 缺少时区说明文案`,
    );
  }
});
