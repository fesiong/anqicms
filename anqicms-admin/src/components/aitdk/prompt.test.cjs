const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const localesDir = path.resolve(__dirname, '../../locales');
const locales = ['zh-CN', 'en-US', 'zh-TW', 'ru-RU'];

test('TDK prompt 文案不能包含富文本标签', () => {
  for (const locale of locales) {
    const file = path.join(localesDir, locale, 'component.ts');
    const line = fs
      .readFileSync(file, 'utf8')
      .split('\n')
      .find((l) => l.includes("'component.aitdk.prompt'"));
    assert.ok(line, `${locale} 缺少 component.aitdk.prompt`);
    assert.match(
      line,
      /\[content\]\{content\}\[\/content\]/,
      `${locale} prompt 应使用纯文本分隔符`,
    );
    assert.doesNotMatch(
      line,
      /<\/?content>/,
      `${locale} prompt 含 <content> 会被 react-intl 解析成 React 元素`,
    );
  }
});

test('TDK 组件请求前校验 prompt 为非空字符串', () => {
  const source = fs.readFileSync(path.join(__dirname, 'index.tsx'), 'utf8');
  assert.match(source, /const prompt = intl\.formatMessage\(/);
  assert.match(source, /typeof prompt !== 'string' \|\| !prompt\.trim\(\)/);
  assert.match(source, /const body: any = \{\s*prompt\s*\}/);
});
