const { test } = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');

const adminRoot = path.resolve(__dirname, '../../../..');
const backendRoot = path.resolve(adminRoot, '..');
const read = (p) => fs.readFileSync(path.resolve(adminRoot, p), 'utf8');
const readBackend = (p) => fs.readFileSync(path.resolve(backendRoot, p), 'utf8');

const page = read('src/pages/content/archive/detail.tsx');
const locales = ['zh-CN', 'zh-TW', 'en-US'];
const contentLocales = {};
locales.forEach((lang) => {
  contentLocales[lang] = read(`src/locales/${lang}/content.ts`);
});

// 1) 编辑器里引用的 content.geo.* 键三语必须齐全，缺一个就会露出原始 id。
test('archive editor geo keys exist in all locales', () => {
  const ids = new Set();
  const re = /['"](content\.geo\.[a-z0-9.]+)['"]/g;
  let m;
  while ((m = re.exec(page)) !== null) {
    ids.add(m[1]);
  }
  assert.ok(ids.size >= 15, `页面里 content.geo.* 键只有 ${ids.size} 个，疑似漏接`);
  locales.forEach((lang) => {
    ids.forEach((id) => {
      assert.ok(
        contentLocales[lang].includes(`'${id}':`),
        `${lang} 缺少 ${id}`,
      );
    });
  });
});

// 2) 前端四个按钮的 kind 必须与后端白名单一致：写错一个，点击就报「不支持」。
test('frontend ai kinds match backend whitelist', () => {
  const geoAi = readBackend('provider/geoAi.go');
  const kinds = ['answer_block', 'key_points', 'faq', 'sources'];
  kinds.forEach((kind) => {
    assert.ok(
      page.includes(`openGeoAi('${kind}')`),
      `编辑器缺少 ${kind} 按钮`,
    );
  });
  const consts = ['GeoAiAnswerBlock = "answer_block"', 'GeoAiKeyPoints   = "key_points"', 'GeoAiFAQ         = "faq"', 'GeoAiSources     = "sources"'];
  consts.forEach((line) => {
    assert.ok(geoAi.includes(line), `后端常量缺失：${line}`);
  });
});

// 3) 保存链路接线守卫：lint 函数写了没人调不会编译报错，只会永远不生效。
test('archive save returns geo warnings', () => {
  const controller = readBackend('controller/manageController/archive.go');
  assert.ok(
    controller.includes('LintArchiveGeo'),
    'archive save 没有调用 LintArchiveGeo',
  );
  assert.ok(
    controller.includes('"geo_warnings"'),
    'archive save 响应里没有 geo_warnings，前端拿不到警告',
  );
  assert.ok(
    controller.includes('req.Draft'),
    '草稿也应跳过检查，否则草稿一保存就弹窗',
  );
  assert.ok(
    controller.includes('shouldLintArchiveGeo'),
    '保存链路缺少站点级 GEO 发布检查开关门控',
  );
});

// 4) AI 端点必须注册，否则编辑器按钮全 404。
test('geo ai route registered', () => {
  const route = readBackend('route/manage.go');
  assert.ok(
    route.includes('geoPlugin.Post("/ai", manageController.PluginGeoAiStructure)'),
    '缺少 POST /plugin/geo/ai 路由',
  );
});

// 5) 词表必须读 GEO 自己的清单，不能误读内容审核敏感词。
test('banned phrases use geo list, not sensitive words', () => {
  const lint = readBackend('provider/geoLint.go');
  const matchFn = lint.slice(lint.indexOf('func (w *Website) MatchGeoBannedPhrases'));
  const body = matchFn.slice(0, matchFn.indexOf('\n}') + 2);
  assert.ok(
    body.includes('GetGeoSetting().BannedPhrases'),
    'MatchGeoBannedPhrases 没有读 PluginGeo 的 BannedPhrases',
  );
  assert.ok(
    !body.includes('SensitiveWords'),
    'GEO 发布检查不能读内容审核敏感词库',
  );
  const cfg = readBackend('config/pluginGeo.go');
  assert.ok(
    cfg.includes('`json:"geo_banned_phrases"`'),
    '配置字段 json key 必须是 geo_banned_phrases',
  );
});

// 6) GEO 发布检查开关：配置、保存白名单、设置页与四语文案必须接通。
test('geo lint switch is wired end to end', () => {
  const cfg = readBackend('config/setting.go');
  const settingHandler = readBackend('controller/manageController/setting.go');
  const settingPage = read('src/pages/setting/content.tsx');
  assert.ok(
    cfg.includes('`json:"geo_lint_open"`'),
    'ContentConfig 缺少 geo_lint_open 字段',
  );
  assert.ok(
    settingHandler.includes('currentSite.Content.GeoLintOpen = req.GeoLintOpen'),
    'SettingContentForm 白名单缺少 GeoLintOpen，保存会被吞',
  );
  assert.ok(
    settingPage.includes('name="geo_lint_open"'),
    '内容设置页缺少 GEO 发布检查开关',
  );
  ['zh-CN', 'zh-TW', 'en-US', 'ru-RU'].forEach((lang) => {
    const settingLocale = read(`src/locales/${lang}/setting.ts`);
    assert.ok(
      settingLocale.includes("'setting.content.geo-lint-open':"),
      `${lang} setting.ts 缺少开关标题`,
    );
    assert.ok(
      settingLocale.includes("'setting.content.geo-lint-open.description':"),
      `${lang} setting.ts 缺少开关说明`,
    );
  });
});
