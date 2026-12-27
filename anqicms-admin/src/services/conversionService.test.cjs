const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const adminRoot = path.resolve(__dirname, '../..');
const repoRoot = path.resolve(adminRoot, '..');
const serviceSrc = fs.readFileSync(path.join(__dirname, 'statistic.ts'), 'utf8');
const routesSrc = fs.readFileSync(path.join(adminRoot, 'config/routes.ts'), 'utf8');
const catalog = JSON.parse(
  fs.readFileSync(path.join(repoRoot, 'provider/api_catalog.json'), 'utf8'),
);

const EXPECTED = [
  ['get', '/conversion/setting'],
  ['post', '/conversion/setting'],
  ['get', '/conversion/summary'],
  ['get', '/conversion/attribution'],
  ['get', '/conversion/postback'],
  ['post', '/conversion/postback/retry'],
  ['post', '/conversion/lead/mark'],
  ['get', '/conversion/consent'],
];

function assertConversionContract(service, routes, catalogText) {
  for (const [verb, url] of EXPECTED) {
    const pattern = new RegExp(
      `${verb}\\(\\{[\\s\\S]{0,120}url:\\s*'${url.replace('/', '\\/')}'`,
    );
    assert.equal(pattern.test(service), true, `service 缺少 ${verb.toUpperCase()} ${url}`);
    const catalogPath = `/system/api${url}`;
    assert.equal(
      catalogText.includes(`"path":"${catalogPath}"`),
      true,
      `api_catalog 缺少 ${catalogPath}`,
    );
  }
  assert.equal(
    routes.includes("path: '/statistic/attribution'") &&
      routes.includes("component: '@/pages/statistic/attribution'"),
    true,
    'routes.ts 缺少 /statistic/attribution 页面路由',
  );
}

test('conversion attribution frontend/backend contract stays aligned', () => {
  const catalogText = fs.readFileSync(
    path.join(repoRoot, 'provider/api_catalog.json'),
    'utf8',
  );
  assertConversionContract(serviceSrc, routesSrc, catalogText);
  assert.equal(catalog.endpoints.length > 0, true);
});

test('negative control: contract guard fails when an endpoint is removed', () => {
  assert.throws(
    () => assertConversionContract(serviceSrc.replace("'/conversion/postback/retry'", "'/conversion/removed'"), routesSrc,
      fs.readFileSync(path.join(repoRoot, 'provider/api_catalog.json'), 'utf8')),
    /service 缺少 POST \/conversion\/postback\/retry/,
  );
});
