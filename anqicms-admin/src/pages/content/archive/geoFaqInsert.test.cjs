const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

// __dirname = anqicms-admin/src/pages/content/archive
const adminRoot = path.join(__dirname, '../../../../');
const detailSrc = fs.readFileSync(path.join(__dirname, 'detail.tsx'), 'utf8');

const langs = ['zh-CN', 'zh-TW', 'en-US'];
const localeSrc = {};
for (const lang of langs) {
  localeSrc[lang] = fs.readFileSync(
    path.join(adminRoot, 'src/locales', lang, 'content.ts'),
    'utf8',
  );
}
const hasKey = (lang, id) => localeSrc[lang].includes(`'${id}':`);

// FAQ 落点必须同时满足 type=texts 与 schema_role=faq，
// 才与后端 jsonLdNormalizeSchemaRole 的校验一致。
test('faq field detection requires texts type and faq schema role', () => {
  assert.match(
    detailSrc,
    /field\.type === 'texts' && field\.schema_role === 'faq'/,
    '必须同时校验类型与 schema_role，否则会把普通 texts 字段当成 FAQ 字段',
  );
});

// FAQ 写入字段：items 映射成 key=问题、value=答案，与 jsonLdFaqItems 约定一致。
test('faq items map to texts key=question value=answer', () => {
  assert.match(detailSrc, /key: \(item\.question \|\| ''\)\.trim\(\)/);
  assert.match(detailSrc, /value: \(item\.answer \|\| ''\)\.trim\(\)/);
  assert.match(detailSrc, /type: '' as const/, 'FAQ 条目用历史纯文本格式，与 faq UI 一致');
});

// 不能覆盖人工已填的问答，必须追加。
test('faq insert appends to existing field entries', () => {
  const match = detailSrc.match(
    /onChangeExtraTexts\(faqField\.field_name, \[[^)]*\]\)/,
  );
  assert.ok(match, '必须调用 onChangeExtraTexts 写入 faq 字段');
  assert.match(match[0], /\.\.\.existing/, '写入时必须展开已有条目，不能覆盖');
  assert.match(match[0], /\.\.\.items/, '写入时必须拼接新生成的条目');
});

// 无 faq 字段时：弹窗显示警告 + 配置链接，且链接指向模型设置路由。
test('missing faq field warns with a link to model settings', () => {
  assert.match(
    detailSrc,
    /geoAiKind === 'faq' && !this\.geoAiFaqField\(\)/,
    '必须在无 faq 字段时显示降级警告',
  );
  assert.match(
    detailSrc,
    /content\.geo\.ai\.faq\.nofield\.link/,
    '警告里必须有配置链接文案',
  );
  assert.match(
    detailSrc,
    /history\.push\('\/archive\/module'\)/,
    '配置链接必须指向模型设置路由',
  );
  // 降级路径仍在：无字段时 FAQ 走正文插入。
  assert.match(
    detailSrc,
    /const pairs = \(geoAiResult\.items \|\| \[\]\)/,
    '无字段降级插入正文时，必须用编辑后的 items 现构造内容',
  );
});

// FAQ 弹窗所见即所得：问答对可编辑，编辑直接写回 items（写入字段的就是这份）。
test('faq preview edits items in place', () => {
  assert.match(detailSrc, /onChangeGeoAiFaqItem = \(idx: number, field: string/);
  assert.match(
    detailSrc,
    /geoAiKind === 'faq' \? \(/,
    'FAQ 场景必须渲染可编辑问答对，而不是纯 text/html 预览',
  );
});

// texts 多值序列化以 values 为真相：FAQ 答案与要点条目必须同时填充 value 与 values，
// 否则只填 value、values=[] 时序列化结果可能被清空。
test('faq and points items fill values alongside value', () => {
  assert.match(
    detailSrc,
    /values: answer \? \[answer\] : \(\[\] as string\[\]\)/,
    'FAQ 条目必须把答案同步进 values，不能只写 value',
  );
  assert.match(
    detailSrc,
    /values: \[point\]/,
    '要点条目必须把要点同步进 values',
  );
});

// 三语文案齐全，英文 key 不含中文字符。
test('all three locales carry the new FAQ keys', () => {
  const keys = [
    'content.geo.ai.insert.field',
    'content.geo.ai.faq.field',
    'content.geo.ai.faq.nofield',
    'content.geo.ai.faq.nofield.desc',
    'content.geo.ai.faq.nofield.link',
  ];
  for (const lang of langs) {
    for (const id of keys) {
      assert.ok(hasKey(lang, id), `${lang} 缺少 ${id}`);
    }
  }
  assert.doesNotMatch(
    localeSrc['en-US'].match(/'content\.geo\.ai\.faq\.nofield\.desc':.*/)?.[0] || '',
    /[\u4e00-\u9fa5]/,
    '英文文案不应含中文',
  );
});
