const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

// __dirname = anqicms-admin/src/pages/plugin/geo
const adminRoot = path.join(__dirname, '../../../../');
const backendRoot = path.join(adminRoot, '..');

// 扫描目标：页面入口 + components 下全部组件 + 纯函数工具
const componentDir = path.join(__dirname, 'components');
const scanFiles = [
  'index.tsx',
  ...fs
    .readdirSync(componentDir)
    .filter((f) => f.endsWith('.tsx'))
    .map((f) => `components/${f}`),
  'utils.ts',
];

const sources = {};
for (const f of scanFiles) {
  sources[f] = fs.readFileSync(path.join(__dirname, f), 'utf8');
}

const langs = ['zh-CN', 'zh-TW', 'en-US', 'ru-RU'];
// 后端目录/维度/迁移字段的既有护栏只覆盖三语，ru-RU 不参与这几条断言。
const backendLangs = ['zh-CN', 'zh-TW', 'en-US'];
const localeSrc = {};
for (const lang of langs) {
  localeSrc[lang] = fs.readFileSync(
    path.join(adminRoot, 'src/locales', lang, 'plugin.ts'),
    'utf8',
  );
}

const hasKey = (lang, id) => localeSrc[lang].includes(`'${id}':`);

// 去掉块注释与行注释后再扫可见文案，注释里的中文不算硬编码。
const stripComments = (src) =>
  src.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');

// 1) 页面可见文案一律走 i18n：注释以外出现汉字即视为硬编码。
test('geo files carry no hardcoded CJK text', () => {
  for (const [file, src] of Object.entries(sources)) {
    const visible = stripComments(src);
    const hits = visible.match(/[\u4e00-\u9fff]/g) || [];
    assert.equal(
      hits.length,
      0,
      `${file} 仍有 ${hits.length} 处硬编码中文：${hits.slice(0, 5).join('')}`,
    );
  }
});

// 2) 静态字面量 t('plugin.geo.*') 引用的每个键，四语都必须存在。
const literalKeys = new Set();
for (const src of Object.values(sources)) {
  for (const m of src.matchAll(/\bt\(\s*['"](plugin\.geo\.[A-Za-z0-9.-]+)['"]/g)) {
    literalKeys.add(m[1]);
  }
}

test('every static literal plugin.geo key exists in all four locales', () => {
  assert.ok(literalKeys.size > 60, `只找到 ${literalKeys.size} 个静态键，正则可能失效`);
  for (const id of literalKeys) {
    for (const lang of langs) {
      assert.ok(hasKey(lang, id), `${lang} 缺少键 ${id}`);
    }
  }
});

// 3) 检查项标题按编号覆盖，编号来自后端目录：目录新增一条而三语没补键，
//    页面会回落后端中文标题，所以这里按目录逐个校验。
test('every backend check id has a localized title', () => {
  const catalogFile = path.join(backendRoot, 'provider/geo/catalog.go');
  assert.ok(
    fs.existsSync(catalogFile),
    `找不到后端检查目录 ${catalogFile}，无法校验检查项译文`,
  );
  const catalog = fs.readFileSync(catalogFile, 'utf8');
  const ids = [...new Set((catalog.match(/ID:\s*"(G-\d+)"/g) || []))].map(
    (s) => s.match(/"(G-\d+)"/)[1],
  );
  assert.ok(ids.length >= 30, `目录只解析出 ${ids.length} 条检查项`);
  for (const id of ids) {
    for (const lang of backendLangs) {
      assert.ok(hasKey(lang, `plugin.geo.check.${id}`), `${lang} 缺少 ${id} 译文`);
    }
  }
});

// 4) 维度名同理：维度 key 来自后端枚举。
test('every backend dimension key has a localized name', () => {
  const typesFile = path.join(backendRoot, 'provider/geo/types.go');
  assert.ok(fs.existsSync(typesFile), `找不到 ${typesFile}`);
  const types = fs.readFileSync(typesFile, 'utf8');
  const keys = [...new Set((types.match(/Dimension = "([a-z]+)"/g) || []))].map(
    (s) => s.match(/= "([a-z]+)"/)[1],
  );
  assert.ok(keys.length >= 6, `只解析出 ${keys.length} 个维度`);
  for (const key of keys) {
    for (const lang of backendLangs) {
      assert.ok(
        hasKey(lang, `plugin.geo.dimension.${key}`),
        `${lang} 缺少维度 ${key}`,
      );
    }
  }
});

// 5) 英文包不许留中文，否则等于没翻译。
test('en-US geo block contains no CJK', () => {
  const start = localeSrc['en-US'].indexOf("'plugin.geo.");
  const block = localeSrc['en-US'].slice(start);
  const hits = block.match(/[\u4e00-\u9fff]/g) || [];
  assert.equal(hits.length, 0, `en-US 的 geo 文案仍有 ${hits.length} 个汉字`);
});

// 6) 首次迁移表：字段名来自后端 geoSeedFieldOrder，来源是固定三项。
//    后端加字段而三语没补标签时，表格会显示 name/legal_name 这种原始字段名。
test('every migration seed field has a localized label', () => {
  const seedFile = path.join(backendRoot, 'provider/geoSeed.go');
  assert.ok(fs.existsSync(seedFile), `找不到 ${seedFile}`);
  const src = fs.readFileSync(seedFile, 'utf8');
  const block = src.slice(src.indexOf('var geoSeedFieldOrder'));
  const fields = [...block.matchAll(/^\s*"([a-z_]+)",/gm)].map((m) => m[1]);
  assert.ok(fields.length >= 14, `只解析出 ${fields.length} 个迁移字段`);
  for (const field of fields) {
    for (const lang of backendLangs) {
      assert.ok(
        hasKey(lang, `plugin.geo.seed.field.${field}`),
        `${lang} 缺少迁移字段 ${field} 的标签`,
      );
    }
  }
  for (const source of ['system', 'contact', 'json_ld']) {
    for (const lang of backendLangs) {
      assert.ok(
        hasKey(lang, `plugin.geo.seed.source.${source}`),
        `${lang} 缺少来源 ${source} 的标签`,
      );
    }
  }
});
