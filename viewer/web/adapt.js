/* Pure helpers, no DOM: blob listing -> PR index, and diff.json -> the cluster model app.js renders.
   Loaded as a plain script in the browser (global `Adapt`) and with require() in the node test. */
(function (root, factory) {
  if (typeof module === 'object' && module.exports) module.exports = factory();
  else root.Adapt = factory();
})(this, function () {
  const ENVS = ['prod', 'staging', 'dev', 'meta'];
  // Cluster roots are named <env>-<kind>-aks. Anything else gets the neutral "meta" colour.
  const envOf = name => ENVS.find(e => name.startsWith(e + '-')) || 'meta';

  const unescapeXml = s => s.replace(/&(lt|gt|quot|apos|amp);/g, (_, c) => ({ lt: '<', gt: '>', quot: '"', apos: "'", amp: '&' }[c]));

  /* Azure "List Blobs" XML -> { blobs: [{name, modified}], next }. Regex on purpose: no DOMParser in node, the format is flat. */
  function parseBlobList(xml) {
    const blobs = [...xml.matchAll(/<Blob>([\s\S]*?)<\/Blob>/g)].map(m => ({
      name: unescapeXml(/<Name>([\s\S]*?)<\/Name>/.exec(m[1])[1]),
      modified: (/<Last-Modified>([\s\S]*?)<\/Last-Modified>/.exec(m[1]) || [])[1] || '',
    }));
    const next = /<NextMarker>([\s\S]+?)<\/NextMarker>/.exec(xml);
    return { blobs, next: next ? unescapeXml(next[1]) : '' };
  }

  /* Blobs are <owner>/<repo>/pr-<n>/<sha>/<root>/diff.json. Returns PRs newest first; each lists its head shas newest first
     (a push to the PR adds a sha), each sha lists the cluster roots that have a diff.json. */
  const NAME = /^(.+?\/[^/]+)\/pr-(\d+)\/([0-9a-f]+)\/([^/]+)\/diff\.json$/;
  function indexPRs(blobs) {
    const prs = new Map();
    for (const b of blobs) {
      const m = NAME.exec(b.name);
      if (!m) continue;
      const [, repo, n, sha, rootName] = m, key = `${repo}#${n}`;
      if (!prs.has(key)) prs.set(key, { repo, number: +n, shas: new Map() });
      const shas = prs.get(key).shas;
      if (!shas.has(sha)) shas.set(sha, { sha, modified: '', roots: [] });
      const s = shas.get(sha);
      s.roots.push(rootName);
      if (b.modified > s.modified || !s.modified) s.modified = b.modified;
    }
    const ts = x => Date.parse(x) || 0;
    return [...prs.values()].map(p => {
      const shas = [...p.shas.values()].sort((a, b) => ts(b.modified) - ts(a.modified));
      shas.forEach(s => s.roots.sort());
      return { repo: p.repo, number: p.number, modified: shas[0].modified, shas };
    }).sort((a, b) => ts(b.modified) - ts(a.modified));
  }

  const sumCounts = list => list.reduce((t, c) => ({ added: t.added + c.added, modified: t.modified + c.modified, deleted: t.deleted + c.deleted }), { added: 0, modified: 0, deleted: 0 });

  /* diff.json (schema argocd-diff-preview/v1) -> one cluster of the render model.
     The mockup's `ns` is `namespace` here; `omitted` and per-field `changes` are not in the schema and not used by the renderer. */
  const toCluster = (rootName, j) => ({
    name: rootName, env: envOf(rootName), apps: j.totals.apps, resources: j.totals.resources,
    warnings: j.warnings || [], stats: j.stats, generatedAt: j.generatedAt, omitted: [],
    tree: j.apps.map(a => ({ ...a, resources: a.resources.map(r => ({ ...r, ns: r.namespace })) })),
  });

  /* Placeholder PR header (POC): number, sha and link come from the blob path; title, author and summary are not in the blob yet. */
  const toView = (repo, number, sha, clusters) => ({
    summary: [],
    data: {
      pr: { number, url: `https://github.com/${repo}/pull/${number}`, title: '', author: '', head: sha.slice(0, 8), repo },
      totals: { apps: sumCounts(clusters.map(c => c.apps)), resources: sumCounts(clusters.map(c => c.resources)) },
      clusters,
    },
  });

  return { envOf, parseBlobList, indexPRs, toCluster, toView, sumCounts };
});
