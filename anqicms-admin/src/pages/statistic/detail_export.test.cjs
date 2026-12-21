const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');

const root = path.join(__dirname, '..', '..', '..');
const read = (relative) => fs.readFileSync(path.join(root, relative), 'utf8');

const page = read('src/pages/statistic/detail.tsx');
const services = read('src/services/statistic.ts');

test('visit detail table exposes export action wired to export endpoint', () => {
  assert.ok(page.includes('exportStatisticDetail'), '页面未调用导出接口');
  assert.ok(page.includes('toolBarRender'), '缺少工具栏导出按钮');
  assert.match(page, /date:\s*selectedDate/);
  assert.match(page, /type[,\s}]/);
  assert.match(services, /url:\s*'\/statistic\/detail\/export'/);
});

test('export messages exist in every admin locale', () => {
  const keys = [
    'statistic.export',
    'statistic.exporting',
    'statistic.export-success',
    'statistic.export-failed',
  ];
  for (const locale of ['zh-CN', 'zh-TW', 'en-US', 'ru-RU']) {
    const content = read(`src/locales/${locale}/statistic.ts`);
    for (const key of keys) {
      assert.ok(content.includes(`'${key}':`), `${locale} 缺少文案键 ${key}`);
    }
  }
});
