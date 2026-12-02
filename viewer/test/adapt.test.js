// Run: node --test viewer/test/adapt.test.js   (fixtures: the diff.json goldens of the Go tests, no real PR data)
const test = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');
const A = require('../web/adapt.js');

const golden = n => JSON.parse(fs.readFileSync(path.join(__dirname, '../../pkg/diff/testdata/json', `${n}.golden.json`), 'utf8'));

test('envOf maps cluster roots, unknown prefixes fall back to meta', () => {
  assert.equal(A.envOf('prod-stateless-aks'), 'prod');
  assert.equal(A.envOf('staging-stateless-aks'), 'staging');
  assert.equal(A.envOf('dev-argocd-aks'), 'dev');
  assert.equal(A.envOf('meta-03-meta-aks'), 'meta');
  assert.equal(A.envOf('whatever'), 'meta');
});

test('parseBlobList reads names, dates, marker and unescapes XML', () => {
  const xml = `<EnumerationResults><Blobs>
    <Blob><Name>padoa/live-apps/pr-1/abc123/dev-stateless-aks/diff.json</Name><Properties><Last-Modified>Tue, 01 Dec 2026 17:00:00 GMT</Last-Modified></Properties></Blob>
    <Blob><Name>a&amp;b</Name><Properties></Properties></Blob>
  </Blobs><NextMarker>m1</NextMarker></EnumerationResults>`;
  const r = A.parseBlobList(xml);
  assert.equal(r.blobs.length, 2);
  assert.equal(r.blobs[1].name, 'a&b');
  assert.equal(r.next, 'm1');
  assert.equal(A.parseBlobList('<EnumerationResults><NextMarker /></EnumerationResults>').next, '');
});

test('indexPRs groups by PR then sha, newest first, ignores diff.md and foreign names', () => {
  const b = (n, m) => ({ name: n, modified: m });
  const p = 'padoa/live-apps';
  const prs = A.indexPRs([
    b(`${p}/pr-1/aaaa/dev-stateless-aks/diff.json`, 'Mon, 30 Nov 2026 10:00:00 GMT'),
    b(`${p}/pr-1/aaaa/dev-stateless-aks/diff.md`, 'Mon, 30 Nov 2026 10:00:00 GMT'),
    b(`${p}/pr-1/bbbb/dev-stateless-aks/diff.json`, 'Tue, 01 Dec 2026 10:00:00 GMT'),
    b(`${p}/pr-1/bbbb/prod-stateless-aks/diff.json`, 'Tue, 01 Dec 2026 10:01:00 GMT'),
    b(`${p}/pr-2/cccc/dev-stateless-aks/diff.json`, 'Wed, 02 Dec 2026 10:00:00 GMT'),
    b('stray/file.txt', ''),
  ]);
  assert.deepEqual(prs.map(x => x.number), [2, 1]);
  assert.deepEqual(prs[1].shas.map(s => s.sha), ['bbbb', 'aaaa']);
  assert.deepEqual(prs[1].shas[0].roots, ['dev-stateless-aks', 'prod-stateless-aks']);
});

test('toCluster keeps the app-of-apps parents and maps namespace to ns', () => {
  const j = golden('app_of_apps_child');
  const c = A.toCluster('prod-stateless-aks', j);
  assert.equal(c.env, 'prod');
  assert.deepEqual(c.apps, j.totals.apps);
  assert.equal(c.tree.length, j.apps.length);
  const child = c.tree.find(a => a.parent);
  assert.ok(child, 'golden has a child app');
  assert.ok(c.tree.some(a => a.name === child.parent), 'parent is in the tree');
  for (const a of c.tree) for (const r of a.resources) assert.equal(r.ns, r.namespace);
});

test('toView sums totals over clusters and builds the placeholder header', () => {
  const cs = ['modified_app', 'added_app'].map(n => A.toCluster('dev-stateless-aks', golden(n)));
  const v = A.toView('padoa/live-apps', 12696, '599b31fc1234', cs);
  assert.equal(v.data.pr.url, 'https://github.com/padoa/live-apps/pull/12696');
  assert.equal(v.data.pr.head, '599b31fc');
  assert.equal(v.data.totals.apps.added, cs[0].apps.added + cs[1].apps.added);
  assert.equal(v.summary.length, 0);
});
