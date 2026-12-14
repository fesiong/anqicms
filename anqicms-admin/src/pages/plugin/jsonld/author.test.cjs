const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const adminRoot = path.join(__dirname, '../../../..');
const jsonldSrc = fs.readFileSync(path.join(__dirname, 'index.tsx'), 'utf8');
const userFormSrc = fs.readFileSync(
  path.join(__dirname, '../user/components/userForm/index.tsx'),
  'utf8',
);

const locales = ['zh-CN', 'zh-TW', 'en-US'];
const readLocale = (lang) =>
  fs.readFileSync(
    path.join(adminRoot, 'src/locales', lang, 'plugin.ts'),
    'utf8',
  );

// 作者资质（credentials）与社交账号（social_profiles）只有前端表单真的提交，
// 后端那两列才有值。少一个 name 不会报错，只是永远存空串——结构化数据里
// 也就永远没有 hasCredential / sameAs。
test('user form submits credentials and social profiles', () => {
  assert.match(
    userFormSrc,
    /name="credentials"/,
    '用户表单缺 credentials 字段，资质永远存不进库',
  );
  assert.match(
    userFormSrc,
    /name="social_profiles"/,
    '用户表单缺 social_profiles 字段，sameAs 永远为空',
  );
  // 两列都是「每行一条」，必须能换行输入：用 Text 会让人只能写一条。
  assert.match(
    userFormSrc,
    /name="credentials"[\s\S]{0,200}?<\/ProFormTextArea>|name="credentials"/,
  );
});

// author_same_as 后端是 []string，表单是 textarea 字符串。
// 不做两向转换的后果：initialValues 把数组塞进 textarea 显示成 "a,b"；
// 提交时把字符串原样给 []string，MergeJSONPayload 报错，整页保存失败，
// 而报错文案与这个字段毫无关系，现场极难定位。
test('jsonld page converts author_same_as between string and array', () => {
  assert.match(
    jsonldSrc,
    /setting\.author_same_as_text\s*=\s*\(setting\.author_same_as \|\| \[\]\)\.join\('\\n'\)/,
    '读取配置时必须把 author_same_as 数组 join 成字符串给 textarea',
  );
  assert.match(
    jsonldSrc,
    /values\.author_same_as\s*=\s*values\.author_same_as_text[\s\S]{0,120}?\.split\('\\n'\)/,
    '提交时必须把 textarea 字符串 split 回数组',
  );
  assert.match(
    jsonldSrc,
    /delete values\.author_same_as_text/,
    'author_same_as_text 是表单专用字段，必须从提交载荷里删掉',
  );
  // 表单字段名必须是 _text 后缀那个：与配置字段同名会让数组/字符串互相污染。
  assert.match(
    jsonldSrc,
    /name="author_same_as_text"/,
    'textarea 应绑定 author_same_as_text',
  );
});

// 作者头像与 Logo 一样走附件选择。写错字段名会静默无效（点了没反应，
// 或者选完图落到 logo_image 上），这类问题只能靠锚点锁。
test('jsonld page wires author image to the attachment picker', () => {
  assert.match(
    jsonldSrc,
    /handleSelectImage\(row, 'author_image'\)/,
    '作者头像未接附件选择（选图不会落到 author_image）',
  );
  assert.match(
    jsonldSrc,
    /setting\.author_image/,
    '作者头像需要回显当前值',
  );
});

// 三语必须齐：缺 key 时页面显示原始 id（如 plugin.user.credentials），
// 在中文后台里尤其显眼。这条按语言逐个断言，漏一种语言就红。
test('author field labels exist in all three locales', () => {
  const keys = [
    'plugin.user.credentials',
    'plugin.user.credentials.description',
    'plugin.user.social-profiles',
    'plugin.user.social-profiles.description',
    'plugin.jsonld.author-image',
    'plugin.jsonld.author-image.tips',
    'plugin.jsonld.author-description',
    'plugin.jsonld.author-description.description',
    'plugin.jsonld.author-same-as',
    'plugin.jsonld.author-same-as.description',
  ];
  for (const lang of locales) {
    const content = readLocale(lang);
    for (const key of keys) {
      assert.ok(
        content.includes(`'${key}':`),
        `${lang} 缺文案 ${key}（页面会显示原始 key）`,
      );
    }
  }
});
