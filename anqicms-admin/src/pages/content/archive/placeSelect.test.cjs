const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const Module = require('node:module');
const { buildSync } = require('esbuild');

const adminRoot = path.join(__dirname, '../../../..');
const read = (relative) => fs.readFileSync(path.join(adminRoot, relative), 'utf8');
const detail = read('src/pages/content/archive/detail.tsx');
const multi = read('src/pages/content/place/components/multi/index.tsx');
const ai = read('src/pages/statistic/ai.tsx');
const hook = read('src/utils/useRemotePlaceSearch.ts');

function compileTs(file) {
  const compiled = buildSync({
    entryPoints: [file],
    bundle: true,
    platform: 'node',
    format: 'cjs',
    write: false,
  });
  const mod = new Module(file, module);
  mod._compile(compiled.outputFiles[0].text, file);
  return mod.exports;
}

const helpers = compileTs(path.join(adminRoot, 'src/utils/placeSearch.ts'));

test('place search helpers paginate and keep selected option', () => {
  assert.deepEqual(helpers.buildPlaceSearchParams('  长沙 '), {
    page: 1,
    page_size: 50,
    show_type: 2,
    title: '长沙',
  });
  assert.deepEqual(helpers.buildPlaceSearchParams('   '), {
    page: 1,
    page_size: 50,
    show_type: 2,
  });
  assert.deepEqual(helpers.buildPlaceLookupParams(12), {
    id: 12,
    page: 1,
    page_size: 1,
    show_type: 2,
  });
  const selected = { id: 12, title: '长沙市' };
  const merged = helpers.mergeSelectedPlace(
    [{ id: 1, title: '湖南省' }],
    selected,
  );
  assert.equal(merged[0].id, 12, '已选分站应保留在选项里');
  assert.equal(helpers.mergeSelectedPlace(merged, selected), merged);
});

// 所有使用分站下拉的地方都必须走分页 + 远程关键词搜索，不能一次性拉全量。
function checkRemotePlaceSelect(source, opts = {}) {
  const errors = [];
  const required = opts.required || [];
  required.forEach((marker) => {
    if (!source.includes(marker)) {
      errors.push(`缺少实现片段：${marker}`);
    }
  });
  (opts.forbidden || []).forEach((marker) => {
    if (source.includes(marker)) {
      errors.push(`仍存在全量拉取：${marker}`);
    }
  });
  return errors;
}

test('all admin place selectors use paginated remote search', () => {
  const cases = [
    {
      name: 'archive detail',
      source: detail,
      required: [
        'buildPlaceSearchParams(keyword)',
        'buildPlaceLookupParams(placeId)',
        'mergeSelectedPlace(',
        'filterOption: false',
        'onSearch: this.handlePlaceSearch',
        'loading: placeLoading',
      ],
      forbidden: ['const res = await getPlaces();'],
    },
    {
      name: 'place multi add',
      source: multi,
      required: [
        'useRemotePlaceSearch',
        'filterOption: false',
        'onSearch: handlePlaceSearch',
        'loading: placeLoading',
      ],
      forbidden: ['getPlaces()', 'getPlaces('],
    },
    {
      name: 'statistic ai filter',
      source: ai,
      required: [
        'useRemotePlaceSearch',
        'filterOption={false}',
        'onSearch={handlePlaceSearch}',
        'loading={placeLoading}',
        'showSearch',
      ],
      forbidden: ["getPlaces({ show_type: 2 })"],
    },
  ];
  cases.forEach((item) => {
    assert.deepEqual(
      checkRemotePlaceSelect(item.source, item),
      [],
      `${item.name} 未完成远程分页搜索改造`,
    );
  });

  // 反向对照：破坏关键接线必须被抓到。
  const bad = multi.replace('filterOption: false', 'filterOption: true');
  assert.notEqual(bad, multi, '反向对照锚点失效');
  assert.ok(
    checkRemotePlaceSelect(bad, cases[1]).length > 0,
    '破坏远程搜索配置后仍判定合格',
  );

  // hook 本身必须分页、防抖并保留已选分站。
  [
    'buildPlaceSearchParams',
    'buildPlaceLookupParams',
    'mergeSelectedPlace',
    'setTimeout',
    'seqRef',
  ].forEach((marker) => {
    assert.ok(hook.includes(marker), `远程搜索 hook 缺少 ${marker}`);
  });
});
