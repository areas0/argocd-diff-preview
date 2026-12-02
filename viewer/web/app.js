/* =====================================================================
   Renders what the blob holds, no interpretation: the app-of-apps tree and raw diffs of diff.json (adapt.js maps it to the
   model below). Stateless: every view is fetched from /blob/* (nginx adds the read SAS), the route lives in the URL hash,
   and only the theme and expand preference are kept in localStorage.
   ===================================================================== */
const REPOS = ['padoa/live-apps'];
const sumN = o => o.added + o.modified + o.deleted;
const plural = (n, w) => `${n} ${w}${n === 1 ? '' : 's'}`;
const MAX_PER_KIND = 5;

const GLYPH = { added: '+', modified: '~', deleted: '−' };
const ICON = {
  chev: '<path d="m9 6 6 6-6 6" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>',
  sun: '<circle cx="12" cy="12" r="4" fill="none" stroke="currentColor" stroke-width="2"/><path d="M12 3v2M12 19v2M3 12h2M19 12h2M5.6 5.6 7 7M17 17l1.4 1.4M5.6 18.4 7 17M17 7l1.4-1.4" stroke="currentColor" stroke-width="2" stroke-linecap="round"/>'
};
const ico = (n, s = 16) => `<svg width="${s}" height="${s}" viewBox="0 0 24 24" aria-hidden="true">${ICON[n]}</svg>`;
const esc = s => String(s).replace(/[&<>"]/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));

const st = { page: null, open: new Map() };
try { const t = localStorage.getItem('lad-theme'); if (t) document.documentElement.dataset.theme = t; } catch (e) {}
/* Per-viewer expand preference: the last Expand all / Collapse all click is remembered in this browser and becomes the default for every row. */
let expandPref = null;
try { expandPref = localStorage.getItem('lad-expand'); } catch (e) {}
const isOpen = (id, def = false) => st.open.has(id) ? st.open.get(id) : expandPref ? expandPref === 'open' : def;

const envBadge = env => `<span class="env-badge" style="--env-color:var(--env-${env});--env-soft:var(--env-${env}-soft)">${esc(env)}</span>`;
const parseTitle = t => { const m = t.match(/^(\w+)\(([^)]*)\):\s*(.*?)(?:\s+#(SRE-\d+))?$/); return m ? m[3] : t; };
const val = (cls, v) => `<span class="v ${cls}${v === '—' || v === 'removed' ? ' none' : ''}">${esc(v)}</span>`;
const fromTo = (f, t) => `${val('from', f)}<span class="arrow">→</span>${val('to', t)}`;
const delta = o => ['added', 'modified', 'deleted'].map((k, i) => `<span class="${o[k] ? 'amd'[i] : 'z'}">${'+~−'[i]}${o[k]}</span>`).join('');
const kindsText = ks => ks.slice(0, 4).map(k => `${k.kind} ${[k.added && '+' + k.added, k.modified && '~' + k.modified, k.deleted && '−' + k.deleted].filter(Boolean).join(' ')}`).join(' · ') + (ks.length > 4 ? ` · +${ks.length - 4} kinds` : '');
const diffHTML = s => `<pre class="diff">${s.split('\n').map(l => `<div class="${l[0] === '+' ? 'l-a' : l[0] === '-' ? 'l-d' : l[0] === '@' ? 'l-h' : 'l-c'}">${esc(l) || ' '}</div>`).join('')}</pre>`;

function item(r, id, where, label) {
  const diff = r.diff || '', open = isOpen(id, diff.split('\n').length <= 8);
  const ln = r.lines || {};
  const body = diff ? `<div class="body"${open ? '' : ' inert'}><div class="inner"><div class="ib">${diffHTML(diff)}</div></div></div>` : '';
  return `<div class="it${diff ? ' has' : ''}${open && diff ? ' open' : ''}">
    <div class="ih" ${diff ? `role="button" tabindex="0" aria-expanded="${open}" data-toggle="${id}"` : ''}>
      <span class="glyph ${r.status}">${GLYPH[r.status]}</span><span class="k">${esc(label || r.kind)}</span>
      <span class="n">${esc(r.name)}</span>
      <span class="where">${esc(where || '')}</span>
      <span class="ln num">${ln.add ? `<span class="a">+${ln.add}</span>` : ''}${ln.del ? `<span class="d">−${ln.del}</span>` : ''}</span>
      ${diff ? `<span class="chev">${ico('chev', 14)}</span>` : '<span class="nodiff" title="diff.json lists this resource as changed but has no diff text for it">no diff text</span>'}
    </div>${body}</div>`;
}

/* App-of-apps navigation: apps nest under the app that spawns them (heading `parent`). A child's own
   Application resource in the parent is the cause of its change, so it moves into the child node. */
/* Kinds summed over the app and all its descendants, so a parent's header lists what actually changes underneath it (not just the child Application objects). */
const rollupKinds = (a, kids) => { const m = new Map(); (function add(x) { x.kinds.forEach(k => { const t = m.get(k.kind) || { kind: k.kind, added: 0, modified: 0, deleted: 0 }; t.added += k.added; t.modified += k.modified; t.deleted += k.deleted; m.set(k.kind, t); }); (kids.get(x.name) || []).forEach(add); })(a); return [...m.values()].sort((x, y) => sumN(y) - sumN(x)); };
const rollup = (a, kids) => { const t = { added: 0, modified: 0, deleted: 0 }; (function add(x) { x.kinds.forEach(k => { t.added += k.added; t.modified += k.modified; t.deleted += k.deleted; }); (kids.get(x.name) || []).forEach(add); })(a); return t; };

/* Resources the PR comment lists as changed but gives no diff body for: one compact line per app instead of a full row each. */
const MAX_NODIFF = 8;
function noDiffLine(list, id) {
  if (!list.length) return '';
  const sorted = [...list].sort((x, y) => (y.status !== 'modified') - (x.status !== 'modified') || x.kind.localeCompare(y.kind));
  const chips = sorted.map(r => `<span class="chip"><span class="glyph ${r.status}">${GLYPH[r.status]}</span><b>${esc(r.kind)}</b>${esc(r.name)}</span>`);
  const rest = chips.slice(MAX_NODIFF), mid = `more:${id}:nodiff`, label = `+${rest.length} more`, on = isOpen(mid);
  return `<div class="ndl"><span class="lbl" title="These resources appear in the PR's diff-preview comment as changed, but the comment has no diff text for them">${plural(list.length, 'more change')}, no diff in the PR comment:</span>${chips.slice(0, MAX_NODIFF).join('')}${rest.length ? `<button class="morebtn" data-more="${esc(mid)}" data-label="${esc(label)}">${on ? 'Show fewer' : esc(label)}</button><div class="rest${on ? ' show' : ''}">${rest.join('')}</div>` : ''}</div>`;
}

/* First MAX_PER_KIND rows per kind are shown, the rest sit behind a button. Added and deleted come first. */
function ownRows(all, id) {
  const list = all.filter(r => r.diff), byKind = new Map();
  list.forEach(r => { if (!byKind.has(r.kind)) byKind.set(r.kind, []); byKind.get(r.kind).push(r); });
  let n = 0;
  return [...byKind].map(([kind, l]) => {
    const sorted = [...l].sort((x, y) => (y.status !== 'modified') - (x.status !== 'modified'));
    const rows = sorted.map(r => item(r, `${id}:${n++}`));
    const rest = rows.slice(MAX_PER_KIND);
    if (!rest.length) return rows.join('');
    const mid = `more:${id}:${kind}`, label = `+${rest.length} more ${kind}`, on = isOpen(mid);
    return rows.slice(0, MAX_PER_KIND).join('') + `<button class="morebtn" data-more="${esc(mid)}" data-label="${esc(label)}">${on ? 'Show fewer' : esc(label)}</button><div class="rest${on ? ' show' : ''}">${rest.join('')}</div>`;
  }).join('') + noDiffLine(all.filter(r => !r.diff), id);
}

function node(a, kids, depth, spec, id) {
  const open = isOpen(id, true);
  const children = kids.get(a.name) || [];
  const taken = new Map();
  children.forEach(c => { const r = a.resources.find(x => x.kind === 'Application' && x.name === c.name && ![...taken.values()].includes(x)); if (r) taken.set(c.name, r); });
  const own = a.resources.filter(r => !r.more && ![...taken.values()].includes(r));
  const ru = rollup(a, kids);
  return `<div class="nd${open ? ' open' : ''}">
    <div class="nh" role="button" tabindex="0" aria-expanded="${open}" data-toggle="${id}">
      <span class="chev">${ico('chev', 14)}</span><span class="glyph ${a.status}">${GLYPH[a.status]}</span>
      <span class="n">${esc(a.name)}</span>${children.length ? `<span class="where">${plural(children.length, 'child app')}</span>` : ''}
      <span class="where grow" title="${children.length ? 'Resource kinds changed in this app and its child apps' : 'Resource kinds changed in this app'}">${esc(kindsText(rollupKinds(a, kids)))}</span><span class="delta num">${delta(ru)}</span></div>
    <div class="body"${open ? '' : ' inert'}><div class="inner"><div class="nb">
      ${spec ? `<div class="spec">${item(spec, id + ':spec', '', 'app spec')}</div>` : ''}${ownRows(own, id)}
      ${children.map((c, i) => node(c, kids, depth + 1, taken.get(c.name), `${id}/${i}`)).join('')}
    </div></div></div></div>`;
}

function clusterBlock(cl, i) {
  const om = cl.omitted || [], names = new Set(cl.tree.map(a => a.name)), kids = new Map(), roots = [];
  cl.tree.forEach(a => { if (names.has(a.parent) && a.parent !== a.name) { if (!kids.has(a.parent)) kids.set(a.parent, []); kids.get(a.parent).push(a); } else roots.push(a); });
  return `<div class="cl"><div class="ch"><span class="mono">${esc(cl.name)}</span>${envBadge(cl.env)}
      <span class="delta num">${delta(cl.resources)}</span><span class="where">${plural(sumN(cl.apps), 'app')}</span></div>
    <div class="roots">${roots.map((a, j) => node(a, kids, 0, null, `cl${i}:${j}`)).join('')}</div>
    ${(cl.warnings || []).map(w => `<div class="more warn" style="padding:6px 14px">Render warning, ${esc(w.appName)}: ${esc(w.message)}</div>`).join('')}
    ${om.length ? `<div class="more" style="padding:6px 14px">Not in the diff output: ${om.map(esc).join(', ')}</div>` : ''}</div>`;
}

const topbar = () => `<header class="topbar"><a class="logo" href="#/">argo<span class="accent">-diff</span></a><span class="grow"></span>
  <button class="icon-btn" data-theme-toggle aria-label="Toggle theme">${ico('sun', 18)}</button></header>`;
const shell = inner => topbar() + `<main>${inner}</main>`;
const ago = iso => { const m = Math.max(0, Math.round((Date.now() - Date.parse(iso)) / 60000)); return !Date.parse(iso) ? '' : m < 60 ? `${m} min ago` : m < 1440 ? `${Math.round(m / 60)} h ago` : `${Math.round(m / 1440)} d ago`; };
const prHref = (repo, n, sha) => `#/pr/${repo}/${n}${sha ? '/' + sha : ''}`;

/* PR list: newest first, one row per PR with the cluster roots of its latest head sha. */
function listHTML(prs) {
  if (!prs.length) return '<div class="more">No diff in the last 15 days.</div>';
  return `<section><div class="sh"><h2>Pull requests</h2><span>${REPOS.map(esc).join(', ')} · diffs are kept 15 days</span></div>
    <div class="list">${prs.map(p => `<a class="prrow" href="${esc(prHref(p.repo, p.number))}">
      <span class="n">#${p.number}</span><code>${esc(p.shas[0].sha.slice(0, 8))}</code>
      <span class="roots-l">${p.shas[0].roots.map(r => `${esc(r)} ${envBadge(Adapt.envOf(r))}`).join(' ')}</span>
      <span class="where">${esc(ago(p.modified))}</span></a>`).join('')}</div></section>`;
}

/* PR view: the mockup's layout. Title, author and the Summary box are placeholders until the blob carries them (meta.json, summary.json). */
function prHTML(s, shas, sha) {
  const d = s.data, p = d.pr, t = d.totals;
  const envs = [...new Set(d.clusters.map(c => c.env))];
  const picker = shas.length > 1 ? shas.map(x => `<a class="${x.sha.startsWith(sha) ? 'cur' : ''}" href="${esc(prHref(p.repo, p.number, x.sha))}"><code>${esc(x.sha.slice(0, 8))}</code></a>`).join(' ') : `<code>${esc(p.head)}</code>`;
  return `<div class="title"><a href="${esc(p.url)}" target="_blank" rel="noopener">#${p.number}</a><h1>${esc(parseTitle(p.title) || p.repo)}</h1>${envs.map(envBadge).join(' ')}</div>
    <div class="sub">${p.author ? `<span>${esc(p.author)}</span>` : ''}${picker}<span>${plural(sumN(t.apps), 'app')}</span><span class="delta num">${delta(t.resources)}</span></div>
    ${s.summary.length ? `<section class="sum"><div class="sh"><h2>Summary</h2><span>Opéra</span></div><ul>${s.summary.map(x => `<li>${esc(x)}</li>`).join('')}</ul></section>` : ''}
    <section id="res"><div class="sh"><h2>Resources</h2><span class="bar"><button class="btn" data-all="open">Expand all</button><button class="btn" data-all="close">Collapse all</button></span></div>
      <div class="list">${d.clusters.map(clusterBlock).join('')}</div></section>`;
}

function render() {
  const root = document.getElementById('app'), pg = st.page || { kind: 'loading' };
  const inner = pg.kind === 'list' ? listHTML(pg.prs) : pg.kind === 'pr' ? prHTML(pg.view, pg.shas, pg.sha)
    : pg.kind === 'error' ? `<div class="more">${esc(pg.message)}</div>` : '<div class="more">Loading…</div>';
  root.innerHTML = shell(inner);
}

/* Data: /blob/list and /blob/get are nginx routes that add the read SAS; nothing else reaches storage. */
async function listBlobs(repo) {
  const blobs = []; let marker = '';
  do {
    const r = await fetch(`blob/list?prefix=${encodeURIComponent(repo + '/')}${marker ? '&marker=' + encodeURIComponent(marker) : ''}`);
    if (!r.ok) throw new Error(`Listing the diffs failed (HTTP ${r.status}).`);
    const page = Adapt.parseBlobList(await r.text());
    blobs.push(...page.blobs); marker = page.next;
  } while (marker);
  return blobs;
}
async function loadRoute() {
  st.open.clear(); st.page = null; render();
  const m = /^#\/pr\/([^/]+\/[^/]+)\/(\d+)(?:\/([0-9a-f]+))?$/.exec(location.hash);
  try {
    if (!m) {
      const prs = Adapt.indexPRs((await Promise.all(REPOS.map(listBlobs))).flat());
      st.page = { kind: 'list', prs };
    } else {
      const [, repo, n, want] = m;
      const pr = Adapt.indexPRs(await listBlobs(repo)).find(x => x.repo === repo && x.number === +n);
      if (!pr) throw new Error(`No diff found for #${n}. Diffs are deleted after 15 days.`);
      const sha = want ? pr.shas.find(x => x.sha.startsWith(want)) : pr.shas[0];
      if (!sha) throw new Error(`No diff found for #${n} at ${want}.`);
      const clusters = await Promise.all(sha.roots.map(async root => {
        const r = await fetch(`blob/get/${repo}/pr-${n}/${sha.sha}/${root}/diff.json`);
        if (!r.ok) throw new Error(`${root}: diff.json could not be loaded (HTTP ${r.status}).`);
        return Adapt.toCluster(root, await r.json());
      }));
      st.page = { kind: 'pr', view: Adapt.toView(repo, +n, sha.sha, clusters), shas: pr.shas, sha: sha.sha };
    }
  } catch (e) { st.page = { kind: 'error', message: e.message }; }
  render();
}

function setOpen(id, v) {
  st.open.set(id, v);
  const el = document.querySelector(`[data-toggle="${CSS.escape(id)}"]`);
  if (!el) return;
  const host = el.closest('.it, .nd');
  host.classList.toggle('open', v);
  el.setAttribute('aria-expanded', v);
  const body = host.querySelector(':scope > .body');
  if (body) body.inert = !v;
}
function setMore(btn, v) {
  st.open.set(btn.dataset.more, v);
  btn.nextElementSibling.classList.toggle('show', v);
  btn.textContent = v ? 'Show fewer' : btn.dataset.label;
}
document.addEventListener('click', e => {
  const t = e.target.closest('[data-toggle],[data-all],[data-theme-toggle],[data-more]');
  if (!t) return;
  if (t.dataset.more) { setMore(t, !isOpen(t.dataset.more)); return; }
  if (t.dataset.toggle) { setOpen(t.dataset.toggle, !isOpen(t.dataset.toggle, t.getAttribute('aria-expanded') === 'true')); return; }
  if (t.dataset.all) { const on = t.dataset.all === 'open'; expandPref = t.dataset.all; try { localStorage.setItem('lad-expand', expandPref); } catch (er) {}document.querySelectorAll('#res [data-more]').forEach(x => setMore(x, on)); document.querySelectorAll('#res [data-toggle]').forEach(x => setOpen(x.dataset.toggle, on)); return; }
  const root = document.documentElement, dark = root.dataset.theme ? root.dataset.theme === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches;
  root.dataset.theme = dark ? 'light' : 'dark';
  try { localStorage.setItem('lad-theme', root.dataset.theme); } catch (er) {}
});
document.addEventListener('keydown', e => {
  if ((e.key === 'Enter' || e.key === ' ') && e.target.matches('[role="button"][data-toggle]')) { e.preventDefault(); e.target.click(); }
});
addEventListener('hashchange', loadRoute);
loadRoute();
