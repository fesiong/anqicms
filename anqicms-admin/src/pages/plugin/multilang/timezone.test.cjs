const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, '../../../..');

test('single-mode multilang site edit exposes timezone selector', () => {
  const src = fs.readFileSync(
    path.join(root, 'src/pages/plugin/multilang/index.tsx'),
    'utf8',
  );
  assert.match(src, /getTimezoneOptions/, '语言站点时区未走后端同款时区选项 helper');
  assert.match(src, /name="timezone"/, '缺少语言站点时区字段');
  assert.match(src, /dataIndex: 'timezone'/, '语言列表缺少时区列');
  assert.match(
    src,
    /plugin\.multilang\.timezone-description/,
    '缺少语言站点时区说明',
  );
  // 时区选择器只在仅主站点模式（single）下出现
  const singleBlock = src.indexOf("name=\"timezone\"");
  const guard = src.lastIndexOf("siteType === 'single'", singleBlock);
  assert.ok(guard > 0 && singleBlock - guard < 600, '时区字段应放在 siteType === single 分支内');
});

test('multilang timezone locale keys exist in all admin locales', () => {
  for (const loc of ['zh-CN', 'zh-TW', 'en-US', 'ru-RU']) {
    const src = fs.readFileSync(
      path.join(root, `src/locales/${loc}/plugin.ts`),
      'utf8',
    );
    assert.match(src, /'plugin\.multilang\.timezone':/, `${loc} 缺少语言站点时区文案`);
    assert.match(
      src,
      /'plugin\.multilang\.timezone-description':/,
      `${loc} 缺少语言站点时区说明文案`,
    );
  }
});
