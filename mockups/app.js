/* Craftarr v2 — maquette interactive. Routage par hash (tout l'état de navigation est dans l'URL),
   rendu par chaînes + hydratation des composants, simulation d'événements serveur (pas de polling d'animation). */
(function (C) {
  'use strict';
  const { M, ic } = C;
  const $ = (s, r = document) => r.querySelector(s);
  const $$ = (s, r = document) => [...r.querySelectorAll(s)];
  const esc = (s) => String(s).replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const n1 = (x, d = 1) => x.toFixed(d).replace('.', ',');
  const BIOME = { jungle: 'Jungle', plains: 'Plaines', desert: 'Désert', nether: 'Nether', ocean: 'Océan', snow: 'Toundra', end: 'End' };
  const SPACES = [
    ['overview', 'Vue d’ensemble', 'overview'], ['console', 'Console', 'console'], ['players', 'Joueurs', 'players'], ['content', 'Contenu', 'content'],
    ['world', 'Monde & sauvegardes', 'world'], ['files', 'Fichiers', 'files'], ['automations', 'Automatisations', 'auto'], ['settings', 'Réglages', 'sliders'],
  ];
  const live = (s) => s.state === 'running';
  const stateOf = (s) => C.STATE[s.state];
  const pill = (s) => `<span class="pill ${stateOf(s).tone}" data-pill="${s.slug}"><i class="sh"></i>${stateOf(s).label}</span>`;
  const cover = (slug, { cls = '', cap = true, tech } = {}) => {
    const s = C.byslug(slug);
    return `<div class="cover ${cls}"><div class="cover-in"><canvas data-cover="${slug}"${tech ? ` data-tech="${tech}"` : ''}></canvas></div>${cap ? `<div class="cover-cap"><span>N°${String(s.n).padStart(2, '0')}</span><span>${BIOME[s.biome]} · ${tech || s.tech}</span></div>` : ''}</div>`;
  };
  const customCover = (seed, biome, tech, cls = '', cap = '') => `<div class="cover ${cls}"><div class="cover-in"><canvas data-cover-custom="${esc(seed)}|${biome}|${tech}"></canvas></div>${cap ? `<div class="cover-cap"><span>${cap}</span></div>` : ''}</div>`;
  const led = (text, { pitch = 3, tone = 'ink', live: lv = '', min = 0 } = {}) => `<span data-c="led" data-text="${esc(text)}" data-pitch="${pitch}" data-tone="${tone}"${min ? ` data-min="${min}"` : ''}${lv ? ` data-live="${lv}"` : ''}></span>`;
  const dotbar = (value, { rows = 3, pitch = 5, tone = 'led', cols = 0, live: lv = '', ind = false, mark = null } = {}) => `<span data-c="dotbar" data-value="${value}" data-rows="${rows}" data-pitch="${pitch}" data-tone="${tone}"${cols ? ` data-cols="${cols}"` : ''}${lv ? ` data-live="${lv}"` : ''}${ind ? ' data-indeterminate' : ''}${mark != null ? ` data-mark="${mark}"` : ''}></span>`;
  const head = (name, cls = 'head') => `<canvas class="${cls}" data-head="${esc(name)}" width="8" height="8"></canvas>`;
  const tpsTone = (t) => (t == null ? 'ink' : t >= 19 ? 'ok' : t >= 15 ? 'warn' : 'err');
  const memTone = (p) => (p > 0.9 ? 'err' : p > 0.8 ? 'warn' : 'led');

  /* ---------------- Routage ---------------- */
  const parse = () => { const h = location.hash.slice(1) || '/'; const [path, qs] = h.split('?'); return { path, parts: path.split('/').filter(Boolean), q: new URLSearchParams(qs || '') }; };
  const setQ = (k, v) => { const r = parse(); if (v == null || v === '' || v === 'all') r.q.delete(k); else r.q.set(k, v); const qs = r.q.toString(); history.replaceState(null, '', '#' + r.path + (qs ? '?' + qs : '')); };
  let cur = {}; let cleanups = [];
  const onCleanup = (f) => cleanups.push(f);
  function cleanup() { cleanups.forEach((f) => f()); cleanups = []; hideSavebar(); }

  function render() {
    const r = parse(); const [a, b, c] = r.parts;
    let page = 'dash';
    if (a === 's' && C.byslug(b)) page = 'ws'; else if (a === 'new') page = 'new'; else if (a === 'activity') page = 'activity'; else if (a === 'settings') page = 'settings'; else if (a === 'lab') page = 'lab';
    renderSide(page, b); renderTop(page, b, c);
    document.body.classList.remove('nav-open');
    if (page === 'ws' && cur.page === 'ws' && cur.slug === b) { switchSpace(c || 'overview'); return; }
    cleanup();
    const view = $('#view'); const first = !cur.page;
    view.innerHTML = VIEWS[page](r);
    after(view);
    if (page === 'ws') { placeIndicator(true); mountSpace(C.byslug(b), c || 'overview'); }
    cur = { page, slug: b, space: c || 'overview' };
    if (!first) { window.scrollTo(0, 0); M.reveal(view); }
  }
  function after(root) {
    $$('canvas[data-cover], canvas[data-cover-custom]', root).forEach((cv) => C.cover.paint(cv));
    $$('canvas[data-head]', root).forEach(paintHead);
    $$('canvas[data-ident]', root).forEach(paintIdent);
    M.hydrate(root);
  }

  /* ---------------- Peintres pixel ---------------- */
  function paintHead(cv) {
    const name = cv.dataset.head; const r = C.rng(C.hash(name)); const g = cv.getContext('2d');
    const skins = ['#f2c9a0', '#e0ac7e', '#c68a5c', '#8d5a3b', '#5e3a24']; const hairs = ['#2b1d12', '#6b3f1d', '#c9a04a', '#1a1a1a', '#a33b20', '#e8e2d0', '#3c4a6b'];
    const skin = skins[Math.floor(r() * skins.length)], hair = hairs[Math.floor(r() * hairs.length)], eye = ['#3b6fd1', '#3a7d44', '#5a3b22', '#6a4fbf'][Math.floor(r() * 4)];
    g.fillStyle = skin; g.fillRect(0, 0, 8, 8); g.fillStyle = hair; g.fillRect(0, 0, 8, 2); g.fillRect(0, 2, 1, 2 + Math.floor(r() * 3)); g.fillRect(7, 2, 1, 2 + Math.floor(r() * 3));
    if (r() > 0.5) g.fillRect(1, 2, 2 + Math.floor(r() * 4), 1);
    g.fillStyle = '#ffffff'; g.fillRect(1, 4, 1, 1); g.fillRect(6, 4, 1, 1); g.fillStyle = eye; g.fillRect(2, 4, 1, 1); g.fillRect(5, 4, 1, 1);
    g.fillStyle = 'rgba(0,0,0,.18)'; g.fillRect(3, 5, 2, 1); g.fillStyle = 'rgba(80,30,20,.5)'; g.fillRect(3, 6, 2, 1);
    if (r() > 0.7) { g.fillStyle = hair; g.fillRect(1, 6, 6, 2); g.fillStyle = 'rgba(80,30,20,.6)'; g.fillRect(3, 6, 2, 1); }
  }
  function paintIdent(cv) {
    const name = cv.dataset.ident; const h = C.hash(name); const r = C.rng(h); const pal = Object.values(C.PAL)[h % 7]; const g = cv.getContext('2d');
    g.fillStyle = pal[0]; g.fillRect(0, 0, 8, 8);
    for (let y = 0; y < 8; y++) for (let x = 0; x < 4; x++) { const v = r(); if (v < 0.42) continue; g.fillStyle = v < 0.78 ? pal[1] : pal[2]; g.fillRect(x, y, 1, 1); g.fillRect(7 - x, y, 1, 1); }
  }

  /* ---------------- Barre latérale & barre du haut ---------------- */
  function renderSide(page, slug) {
    const mark = [1, 1, 1, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1, 1, 1, 0].map((l) => `<b class="${l ? 'l' : ''}"></b>`).join('');
    const nav = [['#/', 'home', 'Serveurs', 'dash', C.SERVERS.length], ['#/new', 'plus', 'Nouveau serveur', 'new'], ['#/activity', 'activity', 'Activité', 'activity'], ['#/settings', 'sliders', 'Réglages', 'settings'], ['#/lab', 'lab', 'Motion Lab', 'lab']];
    const side = $('#side'); M.navMorph(side, ':scope > [aria-current="page"]', () => { side.innerHTML = `
      <div class="brand"><span class="brand-mark"><i>${mark}</i></span><span class="brand-name">Craftarr</span><span class="brand-ver">v2</span></div>
      <button class="nav-item" data-act="palette">${ic('search')}<span>Rechercher</span><kbd>Ctrl K</kbd></button>
      ${nav.map(([h, i, l, p, n]) => `<a class="nav-item" href="${h}"${page === p ? ' aria-current="page"' : ''}>${ic(i)}<span>${l}</span>${n ? `<span class="count">${n}</span>` : ''}</a>`).join('')}
      <div class="nav-sec"><span>Flotte</span><a href="#/new" aria-label="Nouveau serveur">${ic('plus', 'sm')}</a></div>
      ${C.SERVERS.map((s) => `<a class="nav-item srv-item" href="#/s/${s.slug}"${page === 'ws' && slug === s.slug ? ' aria-current="page"' : ''}><span class="thumb"><canvas data-cover="${s.slug}"></canvas></span><span class="nm">${esc(s.name)}</span><i class="dot-state ${stateOf(s).tone}" data-dot="${s.slug}" title="${stateOf(s).label}"></i></a>`).join('')}
      <div class="side-foot">
        <div class="engine" id="engine" title="La boucle d'animation ne tourne que pendant une transition"><i></i><span>rAF · au repos — 0 % CPU</span></div>
        <div class="me"><span class="avatar">${head('alix', '')}</span><div class="col"><b style="font-weight:500">alix</b><span class="faint" style="font-size:11.5px">Administrateur · 2FA</span></div>
        <button class="btn ghost icon sm right" data-act="theme" aria-label="Changer de thème">${ic(document.documentElement.dataset.theme === 'dark' ? 'sun' : 'moon', 'sm')}</button></div>
      </div>`; });
    $$('canvas[data-cover]', $('#side')).forEach((cv) => C.cover.paint(cv)); $$('canvas[data-head]', $('#side')).forEach(paintHead);
    engineUI(M.tasks.size);
  }
  function renderTop(page, slug, space) {
    const s = slug && C.byslug(slug);
    const label = { dash: 'Serveurs', new: 'Nouveau serveur', activity: 'Activité', settings: 'Réglages', lab: 'Motion Lab' }[page];
    let crumbs = `<button class="btn ghost icon sm only-mobile" data-act="nav" aria-label="Menu">${ic('menu', 'sm')}</button>`;
    if (page === 'ws') { const sp = SPACES.find((x) => x[0] === (space || 'overview')); crumbs += `<a href="#/">Serveurs</a><span class="sep">/</span><a href="#/s/${s.slug}">${esc(s.name)}</a><span class="sep">/</span><span class="cur">${sp[1]}</span>`; }
    else crumbs += `<span class="cur">${label}</span>`;
    $('#top').innerHTML = `<nav class="crumbs" aria-label="Fil d’Ariane">${crumbs}</nav>
      <div class="top-actions">
        <button class="search-btn" data-act="palette">${ic('search', 'sm')}<span>Aller à un serveur, lancer une action…</span><kbd>Ctrl K</kbd></button>
        <button class="btn ghost icon" aria-label="Notifications" data-act="toast" data-msg="2 notifications : plantage BMC4, mise à jour Atelier">${ic('bell')}</button>
        <button class="btn ghost icon" data-act="theme" aria-label="Changer de thème">${ic(document.documentElement.dataset.theme === 'dark' ? 'sun' : 'moon')}</button>
      </div>`;
  }
  function engineUI(n) { const e = $('#engine'); if (!e) return; e.classList.toggle('active', n > 0); e.querySelector('span').textContent = n > 0 ? `rAF · animation en cours` : 'rAF · au repos — 0 % CPU'; }
  M.listeners.add(engineUI);

  /* ---------------- Tableau de bord ---------------- */
  function hostStrip() {
    const H = C.HOST;
    return `<section class="host" aria-label="Hôte">
      <div><div class="h-t">${ic('cpu', 'sm')} Processeur hôte <span class="faint">${H.cores} cœurs</span></div><div class="h-v">${led(Math.round(H.cpu * 100) + ' %', { pitch: 3.4, live: 'host-cpu-t' })}</div>${dotbar(H.cpu, { rows: 2, pitch: 4.5, tone: 'ink', live: 'host-cpu' })}</div>
      <div><div class="h-t">${ic('memory', 'sm')} Mémoire <span class="faint">${n1(H.ram.used)} / ${H.ram.max} Go</span></div><div class="h-v">${led(Math.round((H.ram.used / H.ram.max) * 100) + ' %', { pitch: 3.4 })}<small>réservée : 50 Go</small></div>${dotbar(H.ram.used / H.ram.max, { rows: 2, pitch: 4.5, tone: 'ink', mark: 50 / 64 })}</div>
      <div><div class="h-t">${ic('disk', 'sm')} Disque <span class="faint">${H.disk.used} / ${H.disk.max} Go</span></div><div class="h-v">${led(Math.round((H.disk.used / H.disk.max) * 100) + ' %', { pitch: 3.4 })}<small>588 Go libres</small></div>${dotbar(H.disk.used / H.disk.max, { rows: 2, pitch: 4.5, tone: 'ink' })}</div>
      <div><div class="h-t">${ic('layers', 'sm')} Cache partagé <span class="faint">${H.cache.blobs.toLocaleString('fr-FR')} fichiers</span></div><div class="h-v">${led(n1(H.cache.size) + ' Go', { pitch: 3.4 })}<small>${n1(H.cache.saved)} Go économisés</small></div>${dotbar(H.cache.size / (H.cache.size + H.cache.saved), { rows: 2, pitch: 4.5, tone: 'ok' })}</div>
    </section>`;
  }
  function srvCard(s) {
    let body = '';
    if (live(s)) body = `<div class="srv-stats">
        <div class="st"><span>Joueurs</span>${led(`${s.players.on}/${s.players.max}`, { pitch: 2.6, live: 'players-t:' + s.slug })}</div>
        <div class="st"><span>TPS</span>${led(n1(s.tps), { pitch: 2.6, tone: tpsTone(s.tps), live: 'tps-t:' + s.slug })}</div>
        <div class="st grow"><span>Mémoire · ${n1(s.ram.used)} / ${s.ram.max} Go</span>${dotbar(s.ram.used / s.ram.max, { rows: 3, pitch: 4, tone: memTone(s.ram.used / s.ram.max), live: 'ram:' + s.slug })}</div></div>`;
    else if (s.state === 'updating' || s.state === 'starting' || s.state === 'stopping') body = `<div class="srv-stats" style="grid-template-columns:1fr"><div class="st"><span class="row"><span>${esc(s.task ? s.task.phase : stateOf(s).label)}</span><span class="right mono">${s.task ? Math.round(s.task.p * 100) + ' %' : ''}</span></span>${dotbar(s.task ? s.task.p : 0, { rows: 3, pitch: 4, live: 'task:' + s.slug, ind: !s.task })}</div></div>`;
    else if (s.state === 'crashed') body = `<div class="srv-note err">${ic('alert', 'sm')}<span>${esc(s.crash.reason)} · code ${s.crash.code} · ${s.crash.ago}</span></div>`;
    else body = `<div class="srv-note">${ic(s.state === 'sleeping' ? 'moon' : 'stop', 'sm')}<span>${esc(s.since || '')}</span></div>`;
    const quick = live(s) ? `<button class="btn sm icon" data-act="stop" data-slug="${s.slug}" aria-label="Arrêter">${ic('stop', 'sm')}</button>` : ['stopped', 'crashed', 'sleeping'].includes(s.state) ? `<button class="btn sm icon" data-act="start" data-slug="${s.slug}" aria-label="Démarrer">${ic('play', 'sm')}</button>` : '';
    return `<article class="srv" data-srv="${s.slug}">
      <a class="srv-link" href="#/s/${s.slug}" aria-label="Ouvrir ${esc(s.name)}"></a>
      <div class="srv-act">${quick}<a class="btn sm icon" href="#/s/${s.slug}/console" aria-label="Console" style="position:relative;z-index:3">${ic('console', 'sm')}</a></div>
      ${cover(s.slug)}
      <div class="srv-b"><div class="col gap-6"><div class="row"><h2 class="srv-name">${esc(s.name)}</h2></div>
        <div class="srv-meta"><span data-cardpill="${s.slug}">${pill(s)}</span><span>${s.loader} ${s.loaderV}</span><i>·</i><span>MC ${s.mc}</span>${s.update ? `<span class="tag signal">${ic('download', 'xs')} ${s.update.to}</span>` : ''}</div></div>
        <div data-cardbody="${s.slug}">${body}</div></div>
    </article>`;
  }
  function filterFleet(f) { return C.SERVERS.filter((s) => f === 'online' ? live(s) : f === 'off' ? ['stopped', 'sleeping'].includes(s.state) : f === 'attention' ? ['crashed', 'updating'].includes(s.state) || s.update : true); }
  VIEWS_dash = (r) => {
    const f = r.q.get('f') || 'all', layout = r.q.get('v') || 'grid';
    const on = C.SERVERS.filter(live), players = on.reduce((a, s) => a + s.players.on, 0);
    const cnt = { all: C.SERVERS.length, online: filterFleet('online').length, off: filterFleet('off').length, attention: filterFleet('attention').length };
    const feed = C.ACTIVITY[0].items.slice(0, 6).map(feedItem).join('');
    return `<div class="page-h"><div><h1>Serveurs</h1><div class="lede">${C.SERVERS.length} serveurs · <span class="ok-t">${on.length} en ligne</span> · ${players} joueurs connectés · ${cnt.attention} à surveiller</div></div>
      <div class="right"><div class="seg" role="tablist">${[['all', 'Tous'], ['online', 'En ligne'], ['off', 'Arrêtés'], ['attention', 'À surveiller']].map(([k, l]) => `<button class="${f === k ? 'on' : ''}" data-act="fleet-filter" data-f="${k}">${l}<span class="n">${cnt[k]}</span></button>`).join('')}</div>
      <div class="seg">${[['grid', 'grid', 'Grille'], ['list', 'list', 'Liste']].map(([k, i, l]) => `<button class="${layout === k ? 'on' : ''}" data-act="fleet-view" data-v="${k}" aria-label="${l}">${ic(i, 'sm')}</button>`).join('')}</div>
      <a class="btn primary" href="#/new">${ic('plus', 'sm')} Nouveau serveur</a></div></div>
      ${hostStrip()}
      <div class="dash-grid"><section class="fleet ${layout === 'list' ? 'list' : ''}" id="fleet">${filterFleet(f).map(srvCard).join('')}</section>
      <aside class="panel"><div class="panel-h"><h3>Activité récente</h3><a class="right btn ghost sm" href="#/activity">Tout voir ${ic('chevR', 'xs')}</a></div><div class="panel-b feed">${feed}</div></aside></div>`;
  };
  const feedItem = (it) => `<div class="feed-it"><span class="fi ${it.tone}">${ic(it.icon, 'sm')}</span><div><div>${it.text}</div><div class="who">${esc(it.who)}</div></div><time>${it.at}</time></div>`;

  /* ---------------- Workspace ---------------- */
  function actionsHTML(s) {
    if (live(s)) return `<button class="btn" data-act="stop" data-slug="${s.slug}">${ic('stop', 'sm')} Arrêter</button><button class="btn" data-act="restart" data-slug="${s.slug}">${ic('restart', 'sm')} Redémarrer</button><a class="btn ghost" href="#/s/${s.slug}/console">${ic('console', 'sm')} Console</a><span class="faint" style="font-size:12.5px;margin-left:6px">En ligne depuis ${s.uptime || 'quelques secondes'}</span>`;
    if (s.state === 'sleeping') return `<button class="btn primary" data-act="start" data-slug="${s.slug}">${ic('play', 'sm')} Réveiller</button><span class="faint" style="font-size:12.5px">${esc(s.since)}</span>`;
    if (s.state === 'stopped' || s.state === 'crashed') return `<button class="btn primary" data-act="start" data-slug="${s.slug}">${ic('play', 'sm')} Démarrer</button>${s.state === 'crashed' ? `<a class="btn" href="#/s/${s.slug}/console?lvl=err">${ic('console', 'sm')} Voir l’erreur</a>` : ''}`;
    const t = s.task || { phase: stateOf(s).label, p: 0 };
    return `<div class="ws-progress"><div class="wp-t"><span data-live="phase:${s.slug}">${esc(t.label || stateOf(s).label)} · ${esc(t.phase)}</span><span class="r" data-live="eta:${s.slug}">${t.rate ? t.rate + ' · reste ' + t.eta : ''}</span></div>${dotbar(t.p, { rows: 3, pitch: 5, live: 'task:' + s.slug, ind: !s.task })}</div>${s.task ? `<button class="btn ghost sm" data-act="toast" data-msg="Tâche annulée — rien n’a été modifié (plan non appliqué)">${ic('x', 'sm')} Annuler</button>` : ''}`;
  }
  VIEWS_ws = (r) => {
    const s = C.byslug(r.parts[1]); const space = r.parts[2] || 'overview';
    return `<section class="ws-h" id="ws-h">${cover(s.slug, { cap: false })}
      <div><div class="ws-title"><h1>${esc(s.name)}</h1><span data-wspill>${pill(s)}</span></div>
      <div class="ws-meta"><span class="addr">${s.host}<button class="btn ghost sm icon" data-act="copy" data-copy="${s.host}" aria-label="Copier l’adresse">${ic('copy', 'xs')}</button></span><span>${s.loader} ${s.loaderV}</span><span class="faint">·</span><span>Minecraft ${s.mc}</span><span class="faint">·</span><span>${s.source}${s.pack ? ' · v' + s.version : ''}</span><span class="faint">·</span><span>Java ${s.java}</span></div>
      <div class="ws-actions" id="ws-actions">${actionsHTML(s)}</div></div></section>
      <nav class="tabs" id="tabs" aria-label="Espaces du serveur">${SPACES.map(([k, l, i]) => `<a class="tab${k === space ? ' is-active' : ''}" href="#/s/${s.slug}${k === 'overview' ? '' : '/' + k}" data-space="${k}"${k === space ? ' aria-current="page"' : ''}>${ic(i, 'sm')}${l}${k === 'players' && live(s) ? `<span class="badge">${s.players.on}</span>` : k === 'content' && s.update ? `<span class="badge" style="color:var(--signal)">●</span>` : ''}</a>`).join('')}<span class="tab-ind" id="tab-ind"></span></nav>
      <div class="ws-body" id="ws-body">${SPACE[space] ? SPACE[space](s, r) : ''}</div>`;
  };
  let ind = { x: 0, w: 0 }, indStop = null;
  function placeIndicator(instant) {
    const tab = $('#tabs .tab.is-active'), el = $('#tab-ind'); if (!tab || !el) return;
    const to = { x: tab.offsetLeft + 10, w: tab.offsetWidth - 20 };
    if (instant) { ind = to; el.style.transform = `translateX(${to.x}px)`; el.style.width = to.w + 'px'; return; }
    const from = { ...ind }; indStop && indStop();
    indStop = M.spring(0, 1, (k) => { ind = { x: from.x + (to.x - from.x) * k, w: Math.max(8, from.w + (to.w - from.w) * k) }; el.style.transform = `translateX(${ind.x}px)`; el.style.width = ind.w + 'px'; }, 320, 26);
  }
  function switchSpace(space) {
    const s = C.byslug(cur.slug); if (!SPACE[space]) space = 'overview';
    cleanup();
    $$('#tabs .tab').forEach((t) => { const on = t.dataset.space === space; t.classList.toggle('is-active', on); on ? t.setAttribute('aria-current', 'page') : t.removeAttribute('aria-current'); });
    placeIndicator(false);
    const body = $('#ws-body'); const tab = $('#tabs .tab.is-active'); const changed = cur.space !== space; cur.space = space;
    const paint = () => { if (cur.space !== space) return; body.innerHTML = SPACE[space](s, parse()); after(body); mountSpace(s, space); };
    if (!changed || !tab) return paint();
    /* Morphing halftone : le contenu se dissout en trame depuis l’onglet cliqué, bascule à 50 %, puis le nouvel espace se révèle. */
    const br = body.getBoundingClientRect(), rc = tab.getBoundingClientRect();
    /* Espaces lourds (contenu, fichiers) : trame « pending » pendant le chargement, puis révélation halftone. */
    const slow = { content: 'Lecture de 190 mods…', files: 'Lecture de /data…' }[space];
    const onMid = !slow ? paint : () => { if (cur.space !== space) return; body.innerHTML = `<div data-c="pending" data-label="${slow}" style="height:min(520px, calc(100vh - 360px))"></div>`; after(body); setTimeout(() => { if (cur.space !== space) return; paint(); M.reveal(body, 380); }, 700); };
    M.halftone(body, { tone: 'bg', clip: true, origin: [rc.left + rc.width / 2 - br.left, rc.bottom - br.top], dur: 640, cell: 8, band: 90, onMid });
  }

  /* ---- Espaces ---- */
  const SPACE = {};
  SPACE.overview = (s, r) => {
    const m = r.q.get('m') || 'players'; const on = live(s); const P = C.PLAYERS.filter((p) => p.online).slice(0, s.players.on);
    const banners = [];
    if (s.state === 'crashed') banners.push(`<div class="banner err">${'<span class="b-ic">' + ic('alert') + '</span>'}<div><div class="b-t">Arrêt inattendu ${s.crash.ago} · ${esc(s.crash.reason)}</div><div class="b-d">${esc(s.crash.hint)}</div></div><div class="b-a"><a class="btn sm" href="#/s/${s.slug}/console?lvl=err">Voir les logs</a><button class="btn sm primary" data-act="fix-oom" data-slug="${s.slug}">Passer à 10 Go et démarrer</button></div></div>`);
    if (s.pending) banners.push(`<div class="banner warn"><span class="b-ic">${ic('restart')}</span><div><div class="b-t">Modifications en attente</div><div class="b-d">${s.pending} réglage(s) enregistré(s) s’appliqueront au prochain redémarrage.</div></div><div class="b-a"><button class="btn sm" data-act="restart" data-slug="${s.slug}">Redémarrer maintenant</button></div></div>`);
    if (s.update) banners.push(`<div class="banner"><span class="b-ic" style="color:var(--signal);background:color-mix(in srgb,var(--signal) 10%,transparent)">${ic('download')}</span><div><div class="b-t">${esc(s.pack)} ${s.update.to} est disponible</div><div class="b-d">Mise à jour différentielle : ${s.update.add + s.update.replace + s.update.remove} fichiers modifiés · ${n1(s.update.mb)} Mo à télécharger · le monde n’est pas copié</div></div><div class="b-a"><button class="btn sm" data-act="update-plan" data-slug="${s.slug}">Voir le plan</button></div></div>`);
    const dash = (lab) => led('—', { pitch: 4, tone: 'ink' }) + `<small>${lab}</small>`;
    const ramP = s.ram.used / s.ram.max;
    const series = C.series(s.slug, m); const max = m === 'players' ? s.players.max : m === 'tps' ? 20 : 1;
    return `<div class="stack">${banners.join('')}
      <section class="gauges" aria-label="Mesures en direct">
        <div><div class="g-l">${ic('cpu', 'sm')} Processeur <span class="faint">limite 4 cœurs</span></div><div data-c="gauge" data-value="${on ? s.cpu : 0}" data-tone="led" data-live="cpu:${s.slug}"><div class="g-center">${on ? led(Math.round(s.cpu * 100) + ' %', { pitch: 4, live: 'cpu-t:' + s.slug, min: 17 }) + '<small>CPU</small>' : dash('CPU')}</div></div><div class="g-foot">${on ? 'moy. 24 h · 31 %' : 'aucune mesure · serveur ' + stateOf(s).label.toLowerCase()}</div></div>
        <div><div class="g-l">${ic('memory', 'sm')} Mémoire <span class="faint">${s.ram.max} Go alloués</span></div><div data-c="gauge" data-value="${on ? ramP : 0}" data-tone="${memTone(ramP)}" data-live="ramg:${s.slug}"><div class="g-center">${on ? led(n1(s.ram.used) + ' Go', { pitch: 4, live: 'ram-t:' + s.slug, min: 17 }) + `<small>sur ${s.ram.max} Go</small>` : dash('RAM')}</div></div><div class="g-foot">${on ? 'tas Java · GC G1' : '—'}</div></div>
        <div><div class="g-l">${ic('bolt', 'sm')} Ticks <span class="faint">${on ? n1(s.mspt) + ' ms/tick' : ''}</span></div><div data-c="gauge" data-value="${on ? s.tps / 20 : 0}" data-tone="${tpsTone(s.tps)}" data-live="tpsg:${s.slug}"><div class="g-center">${on ? led(n1(s.tps), { pitch: 4, tone: tpsTone(s.tps), live: 'tps-t:' + s.slug, min: 17 }) + '<small>TPS</small>' : dash('TPS')}</div></div><div class="g-foot">${on ? 'RCON persistant · relevé à la demande' : 'RCON inactif'}</div></div>
        <div><div class="g-l">${ic('players', 'sm')} Joueurs <span class="faint">${s.players.max} places</span></div><div class="seats-wrap">${on ? led(`${s.players.on}/${s.players.max}`, { pitch: 5, live: 'players-t:' + s.slug }) : led('—', { pitch: 5 })}${dotbar(on ? s.players.on / s.players.max : 0, { rows: 1, cols: s.players.max, pitch: 9, tone: 'ok', live: 'seats:' + s.slug })}</div><div class="g-foot">${on ? 'pic du jour · 11' : 'réveil automatique à la connexion'}</div></div>
      </section>
      <div class="grid-main"><div class="stack">
        <section class="panel"><div class="panel-h"><h3>24 dernières heures</h3><div class="right seg">${[['players', 'Joueurs'], ['tps', 'TPS'], ['cpu', 'CPU']].map(([k, l]) => `<button class="${m === k ? 'on' : ''}" data-act="metric" data-m="${k}">${l}</button>`).join('')}</div></div>
          <div class="panel-b">${chart(series, max, m)}<div class="row mono faint" style="justify-content:space-between;font-size:10.5px;margin-top:6px"><span>−24 h</span><span>−18 h</span><span>−12 h</span><span>−6 h</span><span>maintenant</span></div></div></section>
        <section class="panel"><div class="panel-h"><h3>Console</h3><span class="sub">dernières lignes</span><a class="right btn ghost sm" href="#/s/${s.slug}/console">Ouvrir ${ic('chevR', 'xs')}</a></div>
          <div class="panel-b p-0" style="padding:8px 0 10px!important"><div class="vscroll" style="height:132px;contain:none;overflow:hidden" id="mini-console"></div></div></section>
      </div><div class="stack">
        <section class="panel"><div class="panel-h"><h3>Connectés</h3><span class="sub">${on ? s.players.on : 0}</span><a class="right btn ghost sm" href="#/s/${s.slug}/players">Gérer</a></div><div class="panel-b online-list">${on && P.length ? P.map((p) => `<div class="ol">${head(p.name)}<span>${esc(p.name)}</span>${p.op ? `<span class="tag">${ic('crown', 'xs')} OP</span>` : ''}<span class="faint">${p.since}</span></div>`).join('') : `<div class="faint" style="padding:6px 0">Personne pour l’instant.</div>`}</div></section>
        <section class="panel"><div class="panel-h"><h3>Détails</h3></div><div class="panel-b"><dl class="kv">
          <dt>Image</dt><dd class="mono">itzg/minecraft-server:java${s.java}</dd><dt>Adresse directe</dt><dd class="mono">192.168.1.10:${s.port}</dd><dt>Volume</dt><dd>${n1(s.disk)} Go <span class="faint">(dont 4,1 Go partagés via cache)</span></dd>
          <dt>Dernière sauvegarde</dt><dd>il y a 38 min · <span class="ok-t">hors site ✓</span></dd><dt>Veille auto</dt><dd>après 15 min sans joueur</dd><dt>Créé</dt><dd>14 oct. 2026 par alix</dd></dl></div></section>
      </div></div></div>`;
  };
  function chart(data, max, kind) {
    const W = 600, H = 140, step = W / (data.length - 1);
    const pts = data.map((v, i) => [i * step, H - 8 - (Math.min(max, v) / max) * (H - 20)]);
    const line = pts.map((p, i) => (i ? 'L' : 'M') + p[0].toFixed(1) + ' ' + p[1].toFixed(1)).join(' ');
    return `<div class="chart-wrap" data-dots="chart" data-kind="${kind}" data-max="${max}" data-vals="${data.map((v) => +v.toFixed(3)).join(',')}"><svg class="chart" viewBox="0 0 ${W} ${H}" preserveAspectRatio="none" role="img" aria-label="Historique sur 24 heures">
      ${[0.25, 0.5, 0.75].map((g) => `<line class="grid" x1="0" x2="${W}" y1="${H * g}" y2="${H * g}" vector-effect="non-scaling-stroke"/>`).join('')}
      <path class="area" d="${line} L${W} ${H} L0 ${H} Z"/><path class="ln" d="${line}" vector-effect="non-scaling-stroke"/>
      <circle cx="${pts[pts.length - 1][0]}" cy="${pts[pts.length - 1][1]}" r="3" fill="var(--led-on)"/></svg></div>`;
  }

  /* ---- Console virtualisée ---- */
  const LOGS = {};
  const logsOf = (s) => LOGS[s.slug] || (LOGS[s.slug] = C.makeLogs(s.slug, s.state === 'running' ? 8000 : 1200).concat(s.state === 'crashed' ? [
    { t: '18:26:02', lvl: 'ERROR', thread: 'Server thread', src: 'minecraft/MinecraftServer', msg: 'Encountered an unexpected exception: java.lang.OutOfMemoryError: Java heap space' },
    { t: '18:26:02', lvl: 'ERROR', thread: 'Server thread', src: 'minecraft/MinecraftServer', msg: '  at net.minecraft.world.level.chunk.storage.RegionFile.write(RegionFile.java:214)' },
    { t: '18:26:03', lvl: 'CRAFT', thread: 'Craftarr', src: 'craftarr/docker', msg: 'Conteneur arrêté · événement Docker « oom » puis « die » (exitCode 137) · aucune relance automatique (3 échecs / 10 min)' }] : []));
  SPACE.console = (s, r) => {
    const lvl = r.q.get('lvl') || 'all', q = r.q.get('q') || '';
    return `<section class="console">
      <div class="console-bar"><div class="seg">${[['all', 'Tout'], ['chat', 'Chat'], ['warn', 'Alertes'], ['err', 'Erreurs']].map(([k, l]) => `<button class="${lvl === k ? 'on' : ''}" data-act="lvl" data-l="${k}">${l}</button>`).join('')}</div>
        <div class="input-wrap">${ic('search', 'sm')}<input class="input" id="c-search" placeholder="Filtrer les lignes…" value="${esc(q)}" autocomplete="off"></div>
        <span class="live" id="c-count"></span>
        <button class="btn ghost sm" data-act="toast" data-msg="logs-${s.slug}-2026-12-08.txt téléchargé (flux depuis le tampon serveur)">${ic('download', 'sm')} Exporter</button></div>
      <div class="vscroll" id="vs"><div class="spacer" id="vs-sp"></div></div>
      <button class="btn sm jump hidden" id="c-jump" data-act="c-jump">${ic('chevD', 'sm')} Nouvelles lignes</button>
      <div class="console-in"><span class="prompt">›</span><input id="c-in" placeholder="${live(s) ? 'Commande (Tab pour compléter, ↑ pour l’historique)' : 'Serveur arrêté — les commandes sont indisponibles'}" ${live(s) ? '' : 'disabled'} autocomplete="off" spellcheck="false"><span class="faint mono" style="font-size:11px">RCON · ${live(s) ? '<span class="ok-t">connecté</span>' : 'hors ligne'}</span></div>
    </section>`;
  };
  const CMDS = [['list', 'Joueurs connectés'], ['say <message>', 'Message à tous'], ['tp <joueur> <cible>', 'Téléporter'], ['give <joueur> <objet> [n]', 'Donner un objet'], ['gamemode <mode> [joueur]', 'Mode de jeu'], ['time set day', 'Mettre le jour'], ['weather clear', 'Météo claire'], ['whitelist add <joueur>', 'Liste blanche'], ['op <joueur>', 'Promouvoir opérateur', 'perm'], ['kick <joueur> [raison]', 'Expulser'], ['ban <joueur> [raison]', 'Bannir', 'perm'], ['save-all flush', 'Sauvegarder le monde'], ['neoforge tps', 'TPS par dimension'], ['spark profiler start', 'Profileur spark'], ['stop', 'Arrêter le serveur', 'danger']];
  function mountConsole(s, box, { mini = false } = {}) {
    const lines = logsOf(s); const ROW = 20; let idx = []; let follow = true; let frame = 0;
    const r = parse(); let lvl = mini ? 'all' : r.q.get('lvl') || 'all'; let term = mini ? '' : (r.q.get('q') || '').toLowerCase();
    const spacer = mini ? null : $('#vs-sp'); const names = new RegExp('\\b(' + C.PLAYERS.slice(0, 7).map((p) => p.name).join('|') + ')\\b', 'g');
    const keep = (l) => (lvl === 'all' || (lvl === 'err' && (l.lvl === 'ERROR')) || (lvl === 'warn' && (l.lvl === 'WARN' || l.lvl === 'ERROR')) || (lvl === 'chat' && /^<|joined|left/.test(l.msg))) && (!term || l.msg.toLowerCase().includes(term) || l.src.includes(term));
    const row = (l, i) => { let m = esc(l.msg).replace(names, '<span class="pl">$1</span>'); if (term) m = m.replace(new RegExp(term.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'gi'), (x) => `<mark>${x}</mark>`); return `<div class="ln ${l.lvl}" style="top:${i * ROW}px"><span class="t">${l.t}</span><span class="lv">${l.lvl === 'CRAFT' ? 'CRAFT' : l.lvl}</span>${mini ? '' : `<span class="src">${esc(l.thread)}</span>`}<span class="m">${m}</span></div>`; };
    const filter = () => { idx = []; for (let i = 0; i < lines.length; i++) if (keep(lines[i])) idx.push(i); if (spacer) spacer.style.height = idx.length * ROW + 'px'; const c = $('#c-count'); if (c) c.textContent = `${idx.length.toLocaleString('fr-FR')} / ${lines.length.toLocaleString('fr-FR')} lignes · tampon 10 000`; };
    const draw = () => {
      frame = 0;
      if (mini) { const last = idx.slice(-6); box.innerHTML = last.map((k, i) => row(lines[k], i)).join(''); return; }
      const h = box.clientHeight, st = box.scrollTop; const a = Math.max(0, Math.floor(st / ROW) - 8), b = Math.min(idx.length, Math.ceil((st + h) / ROW) + 8);
      let html = ''; for (let i = a; i < b; i++) html += row(lines[idx[i]], i); spacer.innerHTML = html;
    };
    const schedule = () => { if (!frame) frame = requestAnimationFrame(draw); };
    filter(); draw(); if (!mini) { box.scrollTop = box.scrollHeight; draw(); }
    if (!mini) {
      box.addEventListener('scroll', () => { follow = box.scrollTop + box.clientHeight >= box.scrollHeight - 40; $('#c-jump').classList.toggle('hidden', follow); schedule(); }, { passive: true });
      const search = $('#c-search'); search.addEventListener('input', () => { term = search.value.toLowerCase(); setQ('q', search.value); filter(); box.scrollTop = box.scrollHeight; schedule(); });
      const inp = $('#c-in'); const hist = ['list', 'neoforge tps', 'say Redémarrage à 05:00 !']; let hi = hist.length, sel = 0; let sug = null;
      const closeSug = () => { sug && sug.remove(); sug = null; };
      const showSug = () => { const v = inp.value.trim(); closeSug(); if (!v) return; const m = CMDS.filter((c) => c[0].startsWith(v.split(' ')[0]) && v.split(' ').length < 2).slice(0, 6); if (!m.length) return; sel = Math.min(sel, m.length - 1); sug = document.createElement('div'); sug.className = 'suggest'; sug.innerHTML = m.map((c, i) => `<div class="${i === sel ? 'sel' : ''}"><b class="${c[2] === 'danger' ? 'danger' : ''}">${esc(c[0])}</b><span>${c[1]}${c[2] === 'perm' ? ' · permission « commandes sensibles »' : ''}</span></div>`).join(''); sug._m = m; inp.parentElement.appendChild(sug); };
      inp.addEventListener('input', () => { sel = 0; showSug(); });
      inp.addEventListener('blur', () => setTimeout(closeSug, 120));
      inp.addEventListener('keydown', (e) => {
        if (sug && (e.key === 'ArrowDown' || e.key === 'ArrowUp')) { sel = (sel + (e.key === 'ArrowDown' ? 1 : -1) + sug._m.length) % sug._m.length; showSug(); e.preventDefault(); return; }
        if (sug && e.key === 'Tab') { inp.value = sug._m[sel][0].split(' <')[0].split(' [')[0] + ' '; closeSug(); e.preventDefault(); return; }
        if (e.key === 'ArrowUp' && !sug) { hi = Math.max(0, hi - 1); inp.value = hist[hi] || ''; e.preventDefault(); }
        if (e.key === 'ArrowDown' && !sug) { hi = Math.min(hist.length, hi + 1); inp.value = hist[hi] || ''; e.preventDefault(); }
        if (e.key === 'Escape') closeSug();
        if (e.key === 'Enter' && inp.value.trim()) {
          const v = inp.value.trim(); hist.push(v); hi = hist.length; inp.value = ''; closeSug();
          if (v === 'stop') { askStop(s); return; }
          const now = new Date().toTimeString().slice(0, 8); const out = [{ t: now, lvl: 'CMD', thread: 'alix', src: 'craftarr/rcon', msg: '› ' + v }];
          const resp = v === 'list' ? `There are ${s.players.on} of a max of ${s.players.max} players online: ${C.PLAYERS.filter((p) => p.online).map((p) => p.name).join(', ')}` : v.startsWith('say ') ? `[Server] ${v.slice(4)}` : v.includes('tps') ? `Overworld: Mean tick time: ${n1(s.mspt || 9)} ms. Mean TPS: ${n1(s.tps || 20)}` : `Commande exécutée via RCON (connexion persistante) · ${3 + Math.floor(Math.random() * 6)} ms`;
          out.push({ t: now, lvl: 'INFO', thread: 'RCON Client', src: 'minecraft/RconClient', msg: resp }); push(out); follow = true;
        }
      });
    }
    function push(add) { for (const l of add) { lines.push(l); if (keep(l)) idx.push(lines.length - 1); } if (lines.length > 10000) { lines.splice(0, lines.length - 10000); filter(); } if (spacer) spacer.style.height = idx.length * ROW + 'px'; if (follow && !mini) box.scrollTop = box.scrollHeight; schedule(); const c = $('#c-count'); if (c && !mini) c.textContent = `${idx.length.toLocaleString('fr-FR')} / ${lines.length.toLocaleString('fr-FR')} lignes · tampon 10 000`; }
    box._push = push; box._jump = () => { follow = true; box.scrollTop = box.scrollHeight; };
    return push;
  }

  /* ---- Joueurs ---- */
  SPACE.players = (s, r) => {
    const tab = r.q.get('tab') || (live(s) ? 'online' : 'all');
    const P = C.PLAYERS; const sets = { online: live(s) ? P.filter((p) => p.online) : [], all: P, wl: P.filter((p) => p.whitelisted), ban: P.filter((p) => p.banned), op: P.filter((p) => p.op) };
    const list = sets[tab] || P;
    return `<div class="stack"><div class="row wrap"><div class="seg">${[['online', 'En ligne'], ['all', 'Tous'], ['wl', 'Liste blanche'], ['op', 'Opérateurs'], ['ban', 'Bannis']].map(([k, l]) => `<button class="${tab === k ? 'on' : ''}" data-act="ptab" data-t="${k}">${l}<span class="n">${sets[k].length}</span></button>`).join('')}</div>
      <div class="right row"><div class="input-wrap" style="width:220px">${ic('search', 'sm')}<input class="input" placeholder="Rechercher un joueur"></div><button class="btn" data-act="toast" data-msg="Koba ajouté à la liste blanche (appliqué immédiatement via RCON)">${ic('plus', 'sm')} Ajouter à la liste blanche</button></div></div>
      <section class="panel" style="overflow:hidden">${list.length ? `<table class="table"><thead><tr><th>Joueur</th><th>${tab === 'online' ? 'Connecté depuis' : 'Dernière connexion'}</th><th>${tab === 'online' ? 'Position' : 'Temps de jeu'}</th><th>${tab === 'online' ? 'Ping' : 'Statut'}</th><th></th></tr></thead><tbody>
      ${list.map((p) => `<tr><td><div class="row">${head(p.name)}<div class="col"><b style="font-weight:500">${esc(p.name)}</b><span class="faint mono" style="font-size:11px">${p.uuid}</span></div>${p.op ? `<span class="tag">${ic('crown', 'xs')} OP</span>` : ''}</div></td>
        <td>${tab === 'online' ? p.since : p.last}</td><td class="mono" style="font-size:12px">${tab === 'online' ? `${p.dim} · ${p.pos}` : p.total}</td>
        <td>${tab === 'online' ? `<span class="mono ${p.ping > 90 ? 'warn-t' : ''}">${p.ping} ms</span>` : p.banned ? '<span class="tag err">Banni</span>' : p.whitelisted ? '<span class="tag">Liste blanche</span>' : '<span class="tag">Visiteur</span>'}</td>
        <td><div class="row-actions">${tab === 'online' ? `<button class="btn ghost sm icon" aria-label="Message" data-act="toast" data-msg="Message privé envoyé à ${esc(p.name)}">${ic('send', 'sm')}</button><button class="btn ghost sm icon" aria-label="Expulser" data-act="toast" data-msg="${esc(p.name)} expulsé">${ic('kick', 'sm')}</button>` : ''}<button class="btn ghost sm icon" aria-label="${p.op ? 'Retirer OP' : 'Promouvoir OP'}" data-act="toast" data-msg="${esc(p.name)} ${p.op ? 'n’est plus' : 'est maintenant'} opérateur">${ic('crown', 'sm')}</button><button class="btn ghost sm icon danger" aria-label="Bannir" data-act="toast" data-msg="${esc(p.name)} banni · annulable depuis l’onglet Bannis">${ic('ban', 'sm')}</button></div></td></tr>`).join('')}</tbody></table>` : `<div class="empty"><div class="display">Personne en ligne</div><div>${live(s) ? 'Les connexions apparaîtront ici en direct.' : 'Le serveur est ' + stateOf(s).label.toLowerCase() + '. L’historique reste consultable dans « Tous ».'}</div></div>`}</section></div>`;
  };

  /* ---- Contenu (mods) virtualisé ---- */
  SPACE.content = (s, r) => {
    const f = r.q.get('f') || 'all'; const U = s.update;
    const mods = s.kind === 'Modpack' ? C.MODS : [];
    const counts = { all: mods.length, upd: mods.filter((m) => m.update).length, off: mods.filter((m) => !m.enabled).length, client: mods.filter((m) => m.side === 'client').length };
    return `<div class="stack">
      <section class="panel pack-card">${cover(s.slug, { cap: false })}<div class="col gap-6"><span class="eyebrow">${s.source} · ${s.kind}</span><div class="display" style="font-size:24px">${esc(s.pack || s.name)}</div><div class="muted">Version ${s.version} · ${s.loader} ${s.loaderV} · Minecraft ${s.mc} · ${mods.length || '—'} mods</div></div>
        <div class="col gap-6" style="align-items:flex-end">${U ? `<span class="tag signal">${ic('download', 'xs')} ${U.to} disponible</span><button class="btn primary" data-act="update-plan" data-slug="${s.slug}">Préparer la mise à jour</button>` : `<span class="tag ok">${ic('check', 'xs')} À jour</span><button class="btn" data-act="toast" data-msg="Aucune mise à jour · vérifié à l’instant">Vérifier</button>`}</div></section>
      ${mods.length ? `<div class="row wrap"><div class="seg">${[['all', 'Tous'], ['upd', 'Mises à jour'], ['off', 'Désactivés'], ['client', 'Client seulement']].map(([k, l]) => `<button class="${f === k ? 'on' : ''}" data-act="mfilter" data-f="${k}">${l}<span class="n">${counts[k]}</span></button>`).join('')}</div>
        <div class="right row"><div class="input-wrap" style="width:240px">${ic('search', 'sm')}<input class="input" id="m-search" placeholder="Rechercher parmi ${mods.length} mods" value="${esc(r.q.get('q') || '')}"></div><button class="btn">${ic('plus', 'sm')} Ajouter un mod</button></div></div>
      <section class="panel" style="overflow:hidden"><div class="list-h"><span></span><span>Mod</span><span>Auteur</span><span>Version</span><span>Taille</span><span>Côté</span><span></span></div><div class="vlist" id="mods"><div class="spacer" id="mods-sp" style="position:relative"></div></div></section>`
      : `<section class="panel"><div class="empty"><div class="display">Serveur ${s.loader}</div><div>Les plugins se gèrent dans <a href="#/s/${s.slug}/files" style="text-decoration:underline">Fichiers › plugins</a>. Un catalogue Hangar/Modrinth arrive en v2.1.</div></div></section>`}
    </div>`;
  };
  function mountMods(s) {
    const box = $('#mods'); if (!box) return; const sp = $('#mods-sp'); const ROW = 54; const r = parse(); const f = r.q.get('f') || 'all'; let term = (r.q.get('q') || '').toLowerCase(); let list = [];
    const filter = () => { list = C.MODS.filter((m) => (f === 'all' || (f === 'upd' && m.update) || (f === 'off' && !m.enabled) || (f === 'client' && m.side === 'client')) && (!term || m.name.toLowerCase().includes(term))); sp.style.height = list.length * ROW + 'px'; };
    let frame = 0;
    const draw = () => {
      frame = 0; const a = Math.max(0, Math.floor(box.scrollTop / ROW) - 4), b = Math.min(list.length, Math.ceil((box.scrollTop + box.clientHeight) / ROW) + 4); let html = '';
      for (let i = a; i < b; i++) { const m = list[i]; html += `<div class="mod${m.enabled ? '' : ' off'}" style="top:${i * ROW}px"><span class="mi"><canvas data-ident="${esc(m.name)}" width="8" height="8"></canvas></span><div style="min-width:0"><div class="mn">${esc(m.name)}${m.lib ? ' <span class="tag" style="height:17px;font-size:10.5px">bibliothèque</span>' : ''}</div><div class="ma mono">${m.file}</div></div><span class="ma">${esc(m.author)}</span><span class="mono">${m.version}${m.update ? ` <span style="color:var(--signal)">→ ${m.update}</span>` : ''}</span><span class="mono">${m.size}</span><span>${m.side === 'both' ? '<span class="tag">Client + serveur</span>' : m.side === 'client' ? '<span class="tag warn">Client seul</span>' : '<span class="tag">Serveur</span>'}</span><button class="switch${m.enabled ? ' on' : ''}" role="switch" aria-checked="${m.enabled}" aria-label="Activer ${esc(m.name)}" data-act="mod-toggle" data-mod="${esc(m.name)}"></button></div>`; }
      sp.innerHTML = html; $$('canvas[data-ident]', sp).forEach(paintIdent);
    };
    filter(); draw(); box.addEventListener('scroll', () => { if (!frame) frame = requestAnimationFrame(draw); }, { passive: true });
    $('#m-search').addEventListener('input', (e) => { term = e.target.value.toLowerCase(); setQ('q', e.target.value); filter(); box.scrollTop = 0; draw(); });
  }

  /* ---- Monde & sauvegardes ---- */
  SPACE.world = (s) => `<div class="grid-main"><div class="stack">
      <section class="panel"><div class="panel-h"><h3>Sauvegardes</h3><span class="sub">restic · incrémentales · dédupliquées</span><div class="right"><button class="btn" data-act="toast" data-msg="Export ZIP en flux : world-2026-12-08.zip (régions .mca stockées sans recompression)">${ic('download', 'sm')} Exporter ZIP</button><button class="btn primary" data-act="backup-now" data-slug="${s.slug}">${ic('archive', 'sm')} Sauvegarder maintenant</button></div></div>
        <div class="panel-b" style="padding-bottom:6px"><div class="grid-3" style="gap:10px">
          <div class="task" style="gap:6px"><span class="faint" style="font-size:12px">Stocké / logique</span><div class="row" style="align-items:baseline">${led('18,4 Go', { pitch: 3 })}<span class="faint mono" style="font-size:11.5px">/ 212 Go</span></div><span class="faint mono" style="font-size:11px">déduplication ×11,5</span></div>
          <div class="task" style="gap:6px"><span class="faint" style="font-size:12px">Pause des écritures</span><div class="row" style="align-items:baseline">${led('0,3 s', { pitch: 3, tone: 'ok' })}<span class="faint mono" style="font-size:11.5px">médiane</span></div><span class="faint mono" style="font-size:11px">instantané reflink (btrfs)</span></div>
          <div class="task" style="gap:6px"><span class="faint" style="font-size:12px">Hors site · Backblaze B2</span><div class="row" style="align-items:baseline">${led('6/7', { pitch: 3 })}<span class="faint mono" style="font-size:11.5px">copiées</span></div><span class="faint mono" style="font-size:11px">prochaine copie 23:30</span></div>
        </div><div id="bk-progress" class="mt-16 hidden"></div></div>
        <div class="timeline" style="padding-bottom:6px">${C.BACKUPS.map((b) => `<div class="snap"><i class="knot"></i><div><div class="s-t">${b.when} <span class="faint" style="font-weight:400">· ${b.ago}</span></div><div class="s-m"><span class="tag">${esc(b.trigger)}</span><span class="mono">${b.id}</span><span>durée ${b.dur} · pause ${b.pause}</span>${b.off ? `<span class="ok-t">${ic('cloud', 'xs')} hors site</span>` : '<span class="warn-t">local uniquement</span>'}</div></div><div class="s-sz">+${b.added}<small>${b.total} logiques</small></div><div class="row" style="gap:2px"><button class="btn ghost sm" data-act="toast" data-msg="Navigation dans l’instantané ${b.id} (montage restic en lecture seule)">Parcourir</button><button class="btn sm" data-act="restore" data-id="${b.id}" data-when="${b.when}" data-slug="${s.slug}">Restaurer</button></div></div>`).join('')}</div></section>
    </div><div class="stack">
      <section class="panel" style="overflow:hidden">${cover(s.slug, { cap: false, tech: 'dither', cls: '' }).replace('class="cover ', 'style="margin:6px 6px 0;aspect-ratio:16/9" class="cover ')}
        <div class="panel-b"><div class="row"><div class="display" style="font-size:20px">world</div><span class="right faint mono" style="font-size:12px">6,84 Go</span></div>
        <div class="dims mt-8"><i style="flex:4.9;background:var(--ok)"></i><i style="flex:1.1;background:var(--err)"></i><i style="flex:.3;background:var(--sleep)"></i><i style="flex:.54;background:var(--idle)"></i></div>
        <div class="legend mt-8"><span><i style="background:var(--ok)"></i>Overworld 4,9 Go</span><span><i style="background:var(--err)"></i>Nether 1,1 Go</span><span><i style="background:var(--sleep)"></i>End 0,3 Go</span><span><i style="background:var(--idle)"></i>Dimensions de mods 0,54 Go</span></div>
        <dl class="kv mt-16"><dt>Graine</dt><dd class="mono">-4172144997902289642 <button class="btn ghost sm icon" data-act="copy" data-copy="-4172144997902289642" aria-label="Copier la graine">${ic('copy', 'xs')}</button></dd><dt>Prégénération</dt><dd>rayon 5 000 blocs · <span class="ok-t">terminée</span></dd><dt>Bordure</dt><dd>12 000 blocs</dd></dl></div></section>
      <section class="panel"><div class="panel-h"><h3>Installations</h3><span class="sub">profils instantanés</span><button class="right btn ghost sm" data-act="toast" data-msg="Nouvelle installation créée en 0,4 s (liens physiques, 0 octet copié)">${ic('plus', 'sm')} Nouvelle</button></div>
        <div class="panel-b col gap-6"><div class="task"><div class="task-h">${ic('layers', 'sm')}<b>Principale</b><span class="tag ok right">Active</span></div><div class="task-m"><span>ATM10 2.38 · monde « world »</span></div></div><div class="task"><div class="task-h">${ic('layers', 'sm')}<b>Essai 2.39</b><button class="btn sm right" data-act="toast" data-msg="Bascule par renommage atomique · retour arrière instantané">Basculer</button></div><div class="task-m"><span>préparée hier · 0 octet unique</span></div></div></div></section>
      <section class="panel"><div class="panel-h"><h3>Rétention</h3><button class="right btn ghost sm">Modifier</button></div><div class="panel-b"><dl class="kv"><dt>Fréquence</dt><dd>toutes les 6 h + avant chaque mise à jour</dd><dt>Garder</dt><dd>24 dernières · 7 quotidiennes · 4 hebdo · 6 mensuelles</dd><dt>Chiffrement</dt><dd>AES-256 (restic)</dd></dl></div></section>
    </div></div>`;

  /* ---- Fichiers ---- */
  SPACE.files = (s) => {
    const lines = C.PROPS.split('\n');
    const hl = (l) => l.startsWith('#') ? `<span class="cm">${esc(l)}</span>` : l.replace(/^([^=]+)=(.*)$/, (_, k, v) => `<span class="k">${esc(k)}</span>=<span class="${/^(true|false|\d+)$/.test(v) ? 'b' : 'v'}">${esc(v)}</span>`);
    return `<section class="panel files" style="overflow:hidden"><nav class="tree" aria-label="Arborescence">${C.FILES.map((f) => `<a href="#/s/${s.slug}/files" class="${f.active ? 'on' : ''}">${ic(f.dir ? 'files' : 'file', 'sm')}<span>${f.name}</span><span class="faint">${f.dir ? f.n : f.size}</span></a>`).join('')}</nav>
      <div class="editor"><div class="editor-h">${ic('file', 'sm')}<span>/data/server.properties</span><span class="tag" style="margin-left:6px">synchronisé avec Réglages</span><div class="right row" style="gap:6px"><button class="btn ghost sm" data-act="toast" data-msg="Historique : 6 versions (copie avant chaque écriture)">Historique</button><button class="btn sm" data-act="toast" data-msg="server.properties téléchargé">${ic('download', 'sm')}</button></div></div>
      <div class="code"><div class="gut">${lines.map((_, i) => i + 1).join('\n')}</div><pre contenteditable="plaintext-only" spellcheck="false" id="code">${lines.map(hl).join('\n')}</pre></div></div></section>`;
  };

  /* ---- Automatisations ---- */
  SPACE.automations = () => `<div class="grid-main"><div class="stack"><section class="panel"><div class="panel-h"><h3>Planifications</h3><span class="sub">${C.SCHEDULES.filter((x) => x.on).length} actives</span><button class="right btn primary sm" data-act="builder">${ic('plus', 'sm')} Nouvelle automatisation</button></div>
      <div class="panel-b p-0" style="padding:6px 0 0!important" id="autos">${C.SCHEDULES.map((a, i) => `<div class="auto-it${a.on ? '' : ' off'}"><span class="ai">${ic(a.icon, 'sm')}</span><div><div class="at">${a.title}</div><div class="ad">${a.when} · <span class="mono">${a.cron}</span></div></div><div class="an">${a.next}<small>${a.last}</small></div><button class="btn ghost sm icon" aria-label="Plus">${ic('more', 'sm')}</button><button class="switch${a.on ? ' on' : ''}" role="switch" aria-checked="${a.on}" aria-label="Activer ${a.title}" data-act="auto-toggle" data-i="${i}"></button></div>`).join('')}</div></section>
      <section class="panel hidden" id="builder"><div class="panel-h"><h3>Nouvelle automatisation</h3></div><div class="panel-b"><div class="builder">
        <div class="blk"><span class="eyebrow">Quand</span><select class="input"><option>Selon un horaire</option><option>Le serveur démarre</option><option>Un joueur rejoint</option><option>Aucun joueur depuis…</option><option>Le TPS passe sous…</option><option>Le serveur plante</option></select><input class="input mono" value="Chaque vendredi à 21:00"></div>
        <span style="text-align:center;color:var(--text-3)">${ic('chevR')}</span>
        <div class="blk"><span class="eyebrow">Faire</span><select class="input"><option>Envoyer une commande</option><option>Sauvegarder</option><option>Redémarrer avec annonce</option><option>Notifier (Discord)</option></select><input class="input mono" value="say Soirée boss dans 15 minutes !"></div></div>
        <div class="row mt-16" style="justify-content:flex-end"><button class="btn ghost" data-act="builder">Annuler</button><button class="btn primary" data-act="toast" data-msg="Automatisation créée · prochaine exécution vendredi 21:00">Créer</button></div></div></section></div>
    <div class="stack"><section class="panel"><div class="panel-h"><h3>Notifications</h3></div><div class="panel-b col gap-6">
      ${[['Plantage ou arrêt inattendu', true], ['Sauvegarde échouée', true], ['Mise à jour disponible', true], ['Joueur rejoint / quitte', false], ['TPS < 15 pendant 2 min', true]].map(([l, on]) => `<div class="row" style="padding:6px 0"><span>${l}</span><button class="switch right${on ? ' on' : ''}" role="switch" aria-checked="${on}" data-act="switch" aria-label="${l}"></button></div>`).join('')}
      <div class="task mt-8"><div class="task-h">${ic('send', 'sm')}<b>Discord · #serveur-atm</b><span class="tag ok right">Vérifié</span></div><div class="task-m"><span>webhook ••••4f2a</span><span class="r">dernier envoi il y a 12 min</span></div></div></div></section></div></div>`;

  /* ---- Réglages serveur ---- */
  const MC = { '0': '#000', '1': '#00a', '2': '#0a0', '3': '#0aa', '4': '#a00', '5': '#a0a', '6': '#fa0', '7': '#aaa', '8': '#555', '9': '#55f', a: '#5f5', b: '#5ff', c: '#f55', d: '#f5f', e: '#ff5', f: '#fff' };
  const motd = (t) => { let out = '', col = '#aaa'; String(t).split(/&([0-9a-f])/i).forEach((p, i) => { if (i % 2) col = MC[p.toLowerCase()]; else if (p) out += `<span style="color:${col}">${esc(p)}</span>`; }); return out; };
  SPACE.settings = (s, r) => {
    const sec = r.q.get('sec') || 'general';
    const nav = [['general', 'Général', 'sliders'], ['game', 'Jeu', 'world'], ['network', 'Réseau', 'globe'], ['java', 'Java & mémoire', 'memory'], ['access', 'Accès', 'shield'], ['advanced', 'Avancé', 'console'], ['danger', 'Zone de danger', 'trash']];
    return `<div class="settings"><nav class="settings-nav">${nav.map(([k, l, i]) => `<a href="#/s/${s.slug}/settings?sec=${k}" data-act="sec" data-sec="${k}" class="${k === sec ? 'on' : ''}${k === 'danger' ? ' danger' : ''}">${ic(i, 'sm')}${l}</a>`).join('')}</nav>
    <form class="col" id="sform" onsubmit="return false">
      <section class="set-sec" id="sec-general"><h2>Général</h2><p>Identité du serveur dans Craftarr.</p><div class="panel panel-b">
        <div class="field"><div><label for="f-name">Nom</label><div class="hint">Affiché dans Craftarr et la liste des serveurs.</div></div><div class="ctl"><input class="input" id="f-name" data-f value="${esc(s.name)}"></div></div>
        <div class="field"><div><label>Pochette</label><div class="hint">Générée à partir du biome. Rendue une fois, mise en cache.</div></div><div class="ctl"><div class="seg">${Object.keys(BIOME).map((b) => `<button type="button" class="${b === s.biome ? 'on' : ''}" data-act="biome" data-b="${b}">${BIOME[b]}</button>`).join('')}</div></div></div></div></section>
      <section class="set-sec" id="sec-game"><h2>Jeu</h2><p>Équivalent de server.properties, validé avant écriture.</p><div class="panel panel-b">
        <div class="field"><div><label>Message du jour</label><div class="hint">Codes couleur avec &amp; (ex. &amp;6 or).</div></div><div class="ctl"><input class="input mono" id="f-motd" data-f value="&6All the Mods 10 &7— &fsaison 3"><div class="motd"><span class="srvico">${'<canvas data-cover="' + s.slug + '" data-tech="pixel"></canvas>'}</span><div><div style="color:#fff">${esc(s.name)}</div><div id="motd-prev">${motd('&6All the Mods 10 &7— &fsaison 3')}</div></div><span class="right" style="color:#5f5">${s.players.on}/${s.players.max}</span></div></div></div>
        <div class="field"><div><label>Difficulté</label></div><div class="ctl"><div class="seg">${['Paisible', 'Facile', 'Normale', 'Difficile'].map((d, i) => `<button type="button" class="${i === 2 ? 'on' : ''}" data-act="segpick" data-fseg>${d}</button>`).join('')}</div></div></div>
        <div class="field"><div><label for="f-max">Joueurs max.</label></div><div class="ctl"><input class="input" id="f-max" type="number" data-f value="${s.players.max}" style="width:120px"></div></div>
        <div class="field"><div><label>Liste blanche</label><div class="hint">Seuls les joueurs autorisés peuvent rejoindre.</div></div><div class="ctl"><button type="button" class="switch on" role="switch" aria-checked="true" data-act="switch" data-fsw aria-label="Liste blanche"></button></div></div>
        <div class="field"><div><label>Distance de vue</label><div class="hint">En chunks. Fort impact mémoire.</div></div><div class="ctl"><div class="row"><input type="range" class="range" min="4" max="20" value="10" data-f id="f-vd"><span class="mono" id="f-vd-v" style="width:28px">10</span></div></div></div></div></section>
      <section class="set-sec" id="sec-network"><h2>Réseau</h2><p>Routeur géré par Craftarr : un seul port public, une adresse par serveur.</p><div class="panel panel-b">
        <div class="field"><div><label for="f-host">Adresse</label><div class="hint">Enregistrée dans mc-router à l’enregistrement, sans redémarrage.</div></div><div class="ctl"><div class="row"><input class="input mono" id="f-host" data-f value="${s.slug}"><span class="mono faint">.craftarr.lan</span></div></div></div>
        <div class="field"><div><label>Port direct</label><div class="hint">Optionnel, pour les clients sans SRV.</div></div><div class="ctl"><input class="input mono" data-f value="${s.port}" style="width:120px"></div></div></div></section>
      <section class="set-sec" id="sec-java"><h2>Java & mémoire</h2><p>Appliqué au prochain démarrage du conteneur.</p><div class="panel panel-b">
        <div class="field"><div><label>Mémoire allouée</label><div class="hint">Le repère indique la mémoire libre de l’hôte.</div></div><div class="ctl"><div class="range-led">${dotbar(s.ram.max / 32, { rows: 3, pitch: 5, tone: 'led', live: 'ramset', mark: (s.ram.max + 41.9) / 32 > 1 ? 0.98 : (s.ram.max + 41.9) / 32 })}<input type="range" class="range" min="2" max="32" step="1" value="${s.ram.max}" data-f id="f-ram" style="opacity:0"></div><div class="row"><b class="mono" id="f-ram-v">${s.ram.max} Go</b><span class="faint">· tas Java ${s.ram.max - 1} Go · surcoût conteneur 1 Go</span></div></div></div>
        <div class="field"><div><label>Version de Java</label><div class="hint">Détectée automatiquement d’après Minecraft ${s.mc}.</div></div><div class="ctl"><select class="input" data-f style="width:240px"><option>Automatique (Java ${s.java})</option><option>Java 17</option><option>Java 21</option><option>Java 23</option></select></div></div>
        <div class="field"><div><label>Arguments JVM</label></div><div class="ctl"><textarea class="input mono" rows="2" data-f>-XX:+UseG1GC -XX:MaxGCPauseMillis=130 -XX:+ParallelRefProcEnabled</textarea></div></div></div></section>
      <section class="set-sec" id="sec-access"><h2>Accès</h2><p>Qui peut faire quoi sur ce serveur.</p><div class="panel" style="overflow:hidden"><table class="table"><thead><tr><th>Utilisateur</th><th>Rôle</th><th>Console</th><th>Fichiers</th><th>Sauvegardes</th></tr></thead><tbody>
        ${[['alix', 'Administrateur', 'Commandes sensibles', 'Écriture', 'Restaurer'], ['Aldric_', 'Modérateur', 'Commandes', 'Lecture', 'Créer'], ['nyxelle', 'Observatrice', 'Lecture', '—', '—']].map((u) => `<tr><td><div class="row">${head(u[0])}${u[0]}</div></td>${u.slice(1).map((c) => `<td>${c}</td>`).join('')}</tr>`).join('')}</tbody></table></div></section>
      <section class="set-sec" id="sec-advanced"><h2>Avancé</h2><p>Variables d’environnement passées à itzg/minecraft-server. Les secrets sont masqués et jamais renvoyés par l’API.</p><div class="panel panel-b col gap-6">
        ${[['MAX_TICK_TIME', '180000'], ['SYNC_CHUNK_WRITES', 'false'], ['CF_API_KEY', '•••••••••• (secret)']].map(([k, v]) => `<div class="envrow"><input class="input mono" value="${k}" data-f><input class="input mono" value="${v}" data-f ${v.includes('•') ? 'disabled' : ''}><button type="button" class="btn ghost icon" aria-label="Supprimer">${ic('x', 'sm')}</button></div>`).join('')}
        <div><button type="button" class="btn ghost sm">${ic('plus', 'sm')} Ajouter une variable</button></div></div></section>
      <section class="set-sec" id="sec-danger"><h2 style="color:var(--err)">Zone de danger</h2><p>Les données de sauvegarde sont conservées 30 jours après suppression.</p><div class="panel panel-b col gap-16">
        <div class="row wrap"><div class="grow"><b style="font-weight:600">Supprimer ${esc(s.name)}</b><div class="faint" style="font-size:12.5px">Le conteneur et le volume sont supprimés. Les sauvegardes restent restaurables.</div></div><div style="width:320px">${'<div data-c="slide" data-tone="err" data-label="Glisser pour supprimer" data-done="Suppression programmée" data-confirm="delete"></div>'}</div></div></div></section>
    </form></div>`;
  };

  function mountSpace(s, space) {
    if (space === 'overview') { const mc = $('#mini-console'); if (mc) { const p = mountConsole(s, mc, { mini: true }); simConsole(s, mc); } }
    if (space === 'console') { const box = $('#vs'); mountConsole(s, box); simConsole(s, box); const r = parse(); }
    if (space === 'content') mountMods(s);
    if (space === 'settings') mountSettings(s);
    if (space === 'files') { const code = $('#code'); code.addEventListener('input', () => showSavebar(1, 'server.properties modifié · sauvegarde avant écriture', () => toast('server.properties enregistré · version précédente conservée'))); }
  }
  function mountSettings(s) {
    const form = $('#sform'); const init = new Map(); $$('[data-f]', form).forEach((el) => init.set(el, el.value));
    const sec = parse().q.get('sec'); if (sec && sec !== 'general') { const el = $('#sec-' + sec); el && el.scrollIntoView({ block: 'start' }); }
    let extra = new Set();
    const check = () => {
      let n = extra.size; $$('[data-f]', form).forEach((el) => { const d = el.value !== init.get(el); el.closest('.field') && el.closest('.field').classList.toggle('dirty', d); if (d) n++; });
      if (n) showSavebar(n, live(s) ? 's’appliqueront au prochain redémarrage' : 'appliquées au prochain démarrage', () => { if (live(s)) s.pending = n; init.forEach((_, el) => init.set(el, el.value)); extra.clear(); $$('.field.dirty', form).forEach((f) => f.classList.remove('dirty')); toast(live(s) ? `${n} réglage(s) enregistré(s) · redémarrage nécessaire` : `${n} réglage(s) enregistré(s)`); }, () => { $('#ws-body').innerHTML = SPACE.settings(s, parse()); after($('#ws-body')); mountSettings(s); });
      else hideSavebar();
    };
    form.addEventListener('input', (e) => {
      if (e.target.id === 'f-motd') $('#motd-prev').innerHTML = motd(e.target.value);
      if (e.target.id === 'f-vd') $('#f-vd-v').textContent = e.target.value;
      if (e.target.id === 'f-ram') { const v = +e.target.value; $('#f-ram-v').textContent = v + ' Go'; const c = $('[data-live="ramset"]')._comp; c.shown = c.value = v / 32; c.tone = v > 24 ? 'err' : v > 16 ? 'warn' : 'led'; c.draw(); }
      check();
    });
    form.addEventListener('click', (e) => { const t = e.target.closest('[data-fsw],[data-fseg]'); if (t) { extra.add(t.closest('.field')); t.closest('.field').classList.add('dirty'); setTimeout(check); } });
  }

  /* ---------------- Barre d’enregistrement ---------------- */
  let sbSave = null, sbCancel = null;
  function showSavebar(n, detail, onSave, onCancel) { $('#sb-t').textContent = `${n} modification${n > 1 ? 's' : ''} non enregistrée${n > 1 ? 's' : ''}`; $('#sb-d').textContent = detail; sbSave = onSave; sbCancel = onCancel; $('#savebar').classList.add('show'); }
  function hideSavebar() { $('#savebar').classList.remove('show'); }
  $('#sb-save').addEventListener('click', () => { hideSavebar(); sbSave && sbSave(); });
  $('#sb-cancel').addEventListener('click', () => { hideSavebar(); sbCancel ? sbCancel() : render(); });

  /* ---------------- Création ---------------- */
  VIEWS_new = (r) => {
    const src = r.q.get('src') || 'curseforge'; const pick = +(r.q.get('p') || 0); const P = C.PACKS[pick];
    return `<div class="page-h"><div><h1>Nouveau serveur</h1><div class="lede">Les fichiers déjà présents dans le cache partagé ne sont pas retéléchargés.</div></div></div>
      <div class="steps">${['Source', 'Version', 'Ressources', 'Récapitulatif'].map((l, i) => `${i ? '<span class="ln-s"></span>' : ''}<span class="stp ${i === 0 ? 'on' : ''}"><i>${i + 1}</i>${l}</span>`).join('')}</div>
      <div class="grid-main"><div class="stack"><div class="row wrap"><div class="seg">${[['curseforge', 'CurseForge'], ['modrinth', 'Modrinth'], ['plain', 'Vanilla · Paper · Fabric'], ['import', 'Importer un ZIP']].map(([k, l]) => `<button class="${src === k ? 'on' : ''}" data-act="src" data-s="${k}">${l}</button>`).join('')}</div>
        <div class="input-wrap right" style="width:280px">${ic('search', 'sm')}<input class="input" placeholder="Rechercher un modpack"></div></div>
        <div class="packs">${C.PACKS.map((p, i) => `<button class="pk${i === pick ? ' on' : ''}" data-act="pick" data-p="${i}">${customCover(p.name, p.biome, p.tech, '', p.tech)}<div class="pk-b"><span class="pk-n">${esc(p.name)}</span><span class="pk-m">${p.by} · ${p.dl} téléchargements</span><span class="pk-m">${p.loader} · MC ${p.mc} · ${p.mods} mods</span></div></button>`).join('')}</div></div>
      <aside class="panel summary"><div style="padding:6px 6px 0">${customCover(P.name, P.biome, P.tech, '', 'aperçu').replace('class="cover ', 'style="aspect-ratio:16/9" class="cover ')}</div><div class="panel-b col gap-16">
        <div><div class="display" style="font-size:22px">${esc(P.name)}</div><div class="muted">${P.loader} · Minecraft ${P.mc} · ${P.mods} mods</div></div>
        <div class="col gap-6"><div class="row"><span class="faint" style="font-size:12px">Déjà dans le cache</span><span class="right mono" style="font-size:12px">${Math.round(P.cached * P.mods)} / ${P.mods} fichiers</span></div>${dotbar(P.cached, { rows: 3, pitch: 5, tone: 'ok' })}<div class="faint" style="font-size:12px">Installation estimée : <b class="mono" style="color:var(--text)">${P.cached > 0.8 ? '≈ 25 s' : P.cached > 0.4 ? '≈ 1 min 10' : '≈ 3 min'}</b> · ${n1((1 - P.cached) * 0.9 * P.mods / 10)} Mo à télécharger</div></div>
        <div class="col gap-6"><label class="faint" style="font-size:12px">Nom</label><input class="input" value="${esc(P.name)}"><label class="faint" style="font-size:12px">Adresse</label><div class="row"><input class="input mono" value="${P.name.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/-$/, '')}"><span class="mono faint">.craftarr.lan</span></div></div>
        <div class="col gap-6"><label class="faint" style="font-size:12px">Mémoire recommandée</label><div class="seg">${[6, 8, 10, 12].map((g) => `<button class="${g === 10 ? 'on' : ''}">${g} Go</button>`).join('')}</div></div>
        <button class="btn primary" data-act="create" data-p="${pick}">Créer le serveur ${ic('chevR', 'sm')}</button></div></aside></div>`;
  };

  /* ---------------- Activité ---------------- */
  VIEWS_activity = (r) => {
    const cat = r.q.get('cat') || 'all';
    return `<div class="page-h"><div><h1>Activité</h1><div class="lede">Journal d’audit de toute l’instance. Conservé 90 jours.</div></div><div class="right"><div class="seg">${[['all', 'Tout'], ['server', 'Serveurs'], ['backup', 'Sauvegardes'], ['players', 'Joueurs'], ['security', 'Sécurité']].map(([k, l]) => `<button class="${cat === k ? 'on' : ''}" data-act="cat" data-c="${k}">${l}</button>`).join('')}</div><button class="btn">${ic('download', 'sm')} Exporter CSV</button></div></div>
      ${C.ACTIVITY.map((g) => { const items = g.items.filter((i) => cat === 'all' || i.cat === cat); return items.length ? `<section class="mb-16"><div class="eyebrow" style="margin:0 0 8px 4px">${g.day}</div><div class="panel panel-b feed">${items.map(feedItem).join('')}</div></section>` : ''; }).join('')}`;
  };

  /* ---------------- Réglages globaux ---------------- */
  VIEWS_settings = (r) => {
    const sec = r.q.get('sec') || 'system';
    const nav = [['general', 'Général', 'sliders'], ['users', 'Comptes & accès', 'players'], ['sources', 'Sources de contenu', 'content'], ['backups', 'Sauvegardes', 'archive'], ['router', 'Routeur', 'globe'], ['security', 'Sécurité', 'shield'], ['system', 'Système', 'cpu']];
    const H = C.HOST;
    const body = {
      general: `<div class="field"><div><label>Nom de l’instance</label></div><div class="ctl"><input class="input" value="Craftarr — maison"></div></div><div class="field"><div><label>URL publique</label><div class="hint">Utilisée dans les notifications.</div></div><div class="ctl"><input class="input mono" value="https://craftarr.maison.lan"></div></div><div class="field"><div><label>Langue</label></div><div class="ctl"><select class="input" style="width:200px"><option>Français</option><option>English</option></select></div></div>`,
      users: `<table class="table"><thead><tr><th>Compte</th><th>Rôle</th><th>2FA</th><th>Dernière connexion</th></tr></thead><tbody>${[['alix', 'Administrateur', true, 'maintenant'], ['Aldric_', 'Modérateur · 2 serveurs', true, 'hier'], ['nyxelle', 'Observatrice · 1 serveur', false, 'il y a 4 j']].map((u) => `<tr><td><div class="row">${head(u[0])}${u[0]}</div></td><td>${u[1]}</td><td>${u[2] ? '<span class="tag ok">Activée</span>' : '<span class="tag warn">Non</span>'}</td><td>${u[3]}</td></tr>`).join('')}</tbody></table><div class="mt-16"><button class="btn">${ic('plus', 'sm')} Inviter</button></div>`,
      sources: `<div class="field"><div><label>CurseForge</label><div class="hint">Clé API chiffrée (AES-256-GCM), jamais renvoyée.</div></div><div class="ctl"><div class="row"><input class="input mono" value="••••••••••••••••" disabled><button class="btn" data-act="toast" data-msg="Clé CurseForge valide · quota OK">Tester</button></div></div></div><div class="field"><div><label>Modrinth</label><div class="hint">Aucune clé nécessaire.</div></div><div class="ctl"><span class="tag ok">Disponible</span></div></div>`,
      backups: `<div class="field"><div><label>Dépôt local</label></div><div class="ctl"><input class="input mono" value="/data/backups/repo" disabled><span class="faint" style="font-size:12px">restic 0.17 · 18,4 Go · vérifié il y a 2 j</span></div></div><div class="field"><div><label>Copie hors site</label></div><div class="ctl"><select class="input"><option>Backblaze B2 · craftarr-maison</option><option>S3 compatible</option><option>SFTP</option><option>Désactivée</option></select></div></div>`,
      router: `<div class="field"><div><label>mc-router</label><div class="hint">Conteneur géré par Craftarr (créé, mis à jour et supprimé depuis ici).</div></div><div class="ctl"><div class="row"><span class="pill ok"><i class="sh"></i>En ligne</span><span class="mono faint">itzg/mc-router:1.24 · port 25565</span></div></div></div><div class="field"><div><label>Domaine</label></div><div class="ctl"><input class="input mono" value="*.craftarr.lan"></div></div>`,
      security: `<div class="field"><div><label>Double authentification</label></div><div class="ctl"><span class="tag ok">Activée · TOTP</span></div></div><div class="field"><div><label>Sessions actives</label><div class="hint">Cookies HttpOnly, révocables.</div></div><div class="ctl"><div class="task"><div class="task-h">${ic('globe', 'sm')}<b>Firefox · Windows</b><span class="tag ok right">Cette session</span></div><div class="task-m"><span>192.168.1.24 · depuis 17:40</span></div></div></div></div><div class="field"><div><label>Clés API</label></div><div class="ctl"><button class="btn">${ic('key', 'sm')} Nouvelle clé</button></div></div>`,
      system: `<div class="field"><div><label>Version</label></div><div class="ctl mono">Craftarr ${H.version} · binaire Go · 24 Mo RAM</div></div><div class="field"><div><label>Base de données</label><div class="hint">Migrations versionnées (goose).</div></div><div class="ctl"><span class="mono">schéma v${H.schema} · 14/14 migrations appliquées</span></div></div><div class="field"><div><label>Docker</label></div><div class="ctl"><span class="mono">Engine ${H.docker} via socket-proxy · événements <span class="ok-t">abonnés</span></span></div></div>
        <div class="field"><div><label>Cache partagé</label><div class="hint">Fichiers adressés par empreinte SHA-256 et liés aux serveurs (hardlinks).</div></div><div class="ctl"><div class="row"><span class="mono">${H.cache.blobs.toLocaleString('fr-FR')} fichiers · ${n1(H.cache.size)} Go</span><span class="right ok-t mono">−${n1(H.cache.saved)} Go</span></div>${dotbar(H.cache.size / 64, { rows: 3, pitch: 5, tone: 'ok' })}<div><button class="btn sm" data-act="toast" data-msg="Nettoyage : 212 fichiers inutilisés depuis 30 j supprimés (1,8 Go)">Nettoyer les fichiers inutilisés</button></div></div></div>`,
    };
    return `<div class="page-h"><div><h1>Réglages</h1><div class="lede">Instance, comptes et intégrations.</div></div></div>
      <div class="settings"><nav class="settings-nav">${nav.map(([k, l, i]) => `<a href="#/settings?sec=${k}" class="${k === sec ? 'on' : ''}">${ic(i, 'sm')}${l}</a>`).join('')}</nav>
      <section class="set-sec"><h2>${nav.find((n) => n[0] === sec)[1]}</h2><p>&nbsp;</p><div class="panel panel-b">${body[sec]}</div></section></div>`;
  };

  /* ---------------- Motion Lab ---------------- */
  VIEWS_lab = (r) => {
    const biome = r.q.get('b') || 'jungle';
    return `<div class="page-h"><div><h1>Motion Lab</h1><div class="lede">Système d’animation et de chargement. Une seule boucle rAF, arrêtée au repos. Observez l’indicateur en bas de la barre latérale.</div></div>
      <div class="right"><button class="btn" data-act="motion-toggle">${ic('pause', 'sm')} ${document.documentElement.dataset.motion === 'off' ? 'Réactiver le mouvement' : 'Simuler « mouvement réduit »'}</button></div></div>
    <div class="lab">
      <section class="panel"><div class="panel-h"><h3>Progression Dot-Matrix</h3><span class="sub">tâches longues</span></div><div class="panel-b demo">
        <div class="col gap-6"><div class="row mono" style="font-size:11.5px"><span id="lab-phase">Téléchargement · 162 fichiers</span><span class="right faint" id="lab-pct">42 %</span></div>${dotbar(0.42, { rows: 4, pitch: 6, live: 'lab-bar' })}</div>
        <div class="row"><button class="btn sm" data-act="lab-bar" data-d="-0.1">−10</button><button class="btn sm" data-act="lab-bar" data-d="0.1">+10</button><button class="btn sm primary" data-act="lab-run">${ic('play', 'sm')} Simuler une mise à jour</button></div>
        <div class="col gap-6"><span class="faint" style="font-size:12px">Indéterminé (démarrage, réveil) — s’arrête hors écran</span>${dotbar(0, { rows: 3, pitch: 5, ind: true })}</div>
        <div class="row" style="gap:18px">${[['ok', 0.62], ['warn', 0.84], ['err', 0.96], ['ink', 0.3]].map(([t, v]) => `<div class="grow">${dotbar(v, { rows: 2, pitch: 4, tone: t })}</div>`).join('')}</div>
        <div class="spec">pas 4–6 px · point 64 % · tête « chaude » · interpolation 520 ms ease-out · aucun rendu entre deux valeurs</div></div></section>
      <section class="panel"><div class="panel-h"><h3>Chiffres</h3><span class="sub">tabulaires · seuls les caractères modifiés glissent</span></div><div class="panel-b demo">
        <div class="row" style="gap:28px;align-items:flex-end">${led('19,8', { pitch: 7, tone: 'ok', live: 'lab-led1', min: 23 })}${led('7/20', { pitch: 5, live: 'lab-led2', min: 23 })}</div>
        <div class="row"><button class="btn sm" data-act="lab-led">${ic('restart', 'sm')} Nouvelle valeur</button></div>
        <div class="spec">Inter 500 tnum · unité à 46 % en gris · glissement + flou 280 ms, décalage 24 ms par caractère · Web Animations (compositeur, pas de rAF)</div></div></section>
      <section class="panel w4"><div class="panel-h"><h3>Jauge halftone</h3><span class="sub">CPU · mémoire · ticks</span></div><div class="panel-b demo"><div data-c="gauge" data-value=".62" data-tone="led" data-live="lab-gauge"><div class="g-center">${led('62%', { pitch: 4, live: 'lab-gauge-t', min: 17 })}<small>CPU</small></div></div><input type="range" class="range" min="0" max="100" value="62" id="lab-gr" aria-label="Valeur de la jauge" style="width:100%;accent-color:var(--text)"></div></section>
      <section class="panel w8"><div class="panel-h"><h3>Slide-to-confirm</h3><span class="sub">actions irréversibles</span><button class="right btn ghost sm" data-act="lab-reset">${ic('restart', 'sm')} Réinitialiser</button></div><div class="panel-b demo">
        <div data-c="slide" data-tone="err" data-label="Glisser pour restaurer l’instantané a91f2c03" data-done="Restauration lancée"></div>
        <div data-c="slide" data-tone="ok" data-label="Glisser pour déployer ATM10 2.39" data-done="Déploiement lancé"></div>
        <div class="spec">pointeur capturé · ressort de retour (k 420, c 30) · clavier : ← → par 10 %, Fin pour confirmer · aria-valuenow</div></div></section>
      <section class="panel"><div class="panel-h"><h3>Morphing halftone</h3><span class="sub">changement d’état</span></div><div class="panel-b demo">
        <div class="morph-stage" id="morph"><div class="ms-l"><span class="eyebrow">Atelier Créatif</span><b id="morph-t">Arrêté</b></div><span id="morph-p">${pill({ slug: 'x', state: 'stopped' })}</span></div>
        <div class="row"><button class="btn sm primary" data-act="lab-morph">${ic('play', 'sm')} Basculer l’état</button></div>
        <div class="spec">onde de points depuis le bouton · recouvrement puis révélation · bascule du contenu à 50 % · 900 ms</div></div></section>
      <section class="panel"><div class="panel-h"><h3>Changement d’onglet</h3><span class="sub">morphing halftone + ressort + trait→plein</span></div><div class="panel-b demo">
        <nav class="tabs" id="lab-tabs">${[['overview', 'Vue', 'overview'], ['console', 'Console', 'console'], ['players', 'Joueurs', 'players'], ['world', 'Monde', 'world']].map(([k, l, i], j) => `<a class="tab${j === 0 ? ' is-active' : ''}" href="javascript:void 0" data-act="lab-tab" data-l="${l}">${ic(i, 'sm')}${l}</a>`).join('')}<span class="tab-ind" id="lab-ind"></span></nav>
        <div class="morph-stage" id="lab-tab-stage" style="height:110px"><div class="ms-l"><span class="eyebrow">Espace</span><b id="lab-tab-t">Vue</b></div>${cover('atm10', { cap: false }).replace('class="cover ', 'style="width:84px;height:84px" class="cover ')}</div>
        <div class="spec">le contenu se dissout en trame depuis l’onglet cliqué · bascule à 50 % · révélation · 640 ms, cellule 8 px · indicateur à ressort (k 320, c 26)</div></div></section>
      <section class="panel"><div class="panel-h"><h3>Chargement halftone</h3><span class="sub">pending · révélation de page</span></div><div class="panel-b demo">
        <div id="dith" style="position:relative;height:150px"><div data-c="pending" data-label="Chargement du joueur…" style="height:150px"></div></div>
        <div class="row"><button class="btn sm primary" data-act="lab-dither">${ic('play', 'sm')} Charger le contenu</button><button class="btn sm" data-act="lab-page">${ic('restart', 'sm')} Révélation de page</button></div><div class="spec">pending : trame 10 px, onde diagonale 2,6 rad/s, s’arrête hors écran · résolution : révélation diagonale 380 ms (bande 240 px) · même révélation à chaque changement de page</div></div></section>
      <section class="panel"><div class="panel-h"><h3>Icônes</h3><span class="sub">cliquer : trait → plein</span></div><div class="panel-b"><div class="icons">${['home', 'servers', 'overview', 'console', 'players', 'content', 'world', 'files', 'auto', 'sliders', 'archive', 'cloud', 'shield', 'bolt', 'cpu', 'memory', 'play', 'stop', 'layers', 'lab'].map((k) => `<button data-act="lab-icon">${ic(k, 'lg')}${k}</button>`).join('')}</div></div></section>
      <section class="panel w12"><div class="panel-h"><h3>Pochettes génératives · ${C.TECH.length} techniques</h3><span class="sub">rendu unique puis cache (${'<span id="cache-n"></span>'} images)</span><div class="right seg">${Object.keys(C.PAL).map((b) => `<button class="${b === biome ? 'on' : ''}" data-act="lab-biome" data-b="${b}">${BIOME[b]}</button>`).join('')}</div></div>
        <div class="panel-b"><div class="techs">${C.TECH.map((t) => `<figure>${customCover('lab-' + biome, biome, t)}<figcaption><span>${t}</span><span>${C.PAL[biome].join(' ')}</span></figcaption></figure>`).join('')}</div></div></section>
      <section class="panel"><div class="panel-h"><h3>Typographie</h3></div><div class="panel-b typespec"><div class="z">Zodiak — Prominence II</div><div class="i">Inter 15 — Interface, réglages, tableaux. Chiffres tabulaires 0123456789.</div><div class="j">JetBrains Mono 300 — [18:00:01] [Server thread/INFO]: Done (14.2s)!</div></div></section>
      <section class="panel"><div class="panel-h"><h3>Surfaces & états</h3></div><div class="panel-b"><div class="swatches">${['--bg', '--surface', '--sunken', '--text', '--signal', '--led-off', '--ok', '--warn', '--err', '--sleep', '--info', '--idle'].map((v) => `<div style="background:var(${v})"><span style="background:var(--surface);padding:1px 4px;border-radius:3px">${v.slice(2)}</span></div>`).join('')}</div></div></section>
    </div>`;
  };

  const VIEWS = { dash: (r) => VIEWS_dash(r), ws: (r) => VIEWS_ws(r), new: (r) => VIEWS_new(r), activity: (r) => VIEWS_activity(r), settings: (r) => VIEWS_settings(r), lab: (r) => VIEWS_lab(r) };
  var VIEWS_dash, VIEWS_ws, VIEWS_new, VIEWS_activity, VIEWS_settings, VIEWS_lab;

  /* ---------------- Cycle de vie des serveurs (simulé) ---------------- */
  function refreshServer(s, { morph = false, tone = 'signal', origin } = {}) {
    const apply = () => {
      $$(`[data-pill="${s.slug}"]`).forEach((el) => { el.outerHTML = pill(s); });
      $$(`[data-dot="${s.slug}"]`).forEach((el) => { el.className = `dot-state ${stateOf(s).tone}`; el.title = stateOf(s).label; });
      const card = $(`[data-srv="${s.slug}"]`); if (card) { const nc = document.createElement('div'); nc.innerHTML = srvCard(s); const n = nc.firstElementChild; card.replaceWith(n); after(n); }
      if (cur.page === 'ws' && cur.slug === s.slug) { $('#ws-actions').innerHTML = actionsHTML(s); after($('#ws-actions')); if (cur.space === 'overview' || cur.space === 'console' || cur.space === 'players') switchSpaceSilently(); }
    };
    const host = cur.page === 'ws' && cur.slug === s.slug ? $('#ws-h .cover-in') : $(`[data-srv="${s.slug}"] .cover-in`);
    if (morph && host) M.halftone(host, { tone, onMid: apply, origin }); else apply();
  }
  function switchSpaceSilently() { const s = C.byslug(cur.slug); cleanup(); const body = $('#ws-body'); body.innerHTML = SPACE[cur.space](s, parse()); after(body); mountSpace(s, cur.space); }
  function doStart(s) {
    if (!['stopped', 'crashed', 'sleeping'].includes(s.state)) return;
    s.state = 'starting'; s.task = null; refreshServer(s, { morph: true, tone: 'signal' });
    const phases = ['Création du conteneur', 'Vérification des fichiers (cache)', `Chargement des mods`, 'Génération du spawn', 'Connexion RCON'];
    let k = 0; const tick = setInterval(() => {
      k++; const p = Math.min(1, k / 18);
      $$(`[data-live="task:${s.slug}"]`).forEach((el) => el._comp && (el._comp.ind ? el._comp.setIndeterminate(false) : 0, el._comp.set(p)));
      $$(`[data-live="phase:${s.slug}"]`).forEach((el) => { el.textContent = `Démarrage · ${phases[Math.min(phases.length - 1, Math.floor(p * phases.length))]}${p > 0.4 && p < 0.8 ? ` ${Math.round(((p - 0.4) / 0.4) * 162)}/162` : ''}`; });
      if (p >= 1) { clearInterval(tick); s.state = 'running'; s.uptime = 'quelques secondes'; s.cpu = 0.42; s.ram.used = Math.min(s.ram.max - 1, s.ram.max * 0.55); s.tps = 19.9; s.mspt = 18; s.players.on = 0; delete s.crash; s.pending = 0; refreshServer(s, { morph: true, tone: 'ok' }); toast(`${s.name} est en ligne · ${s.host}`); }
    }, 200);
  }
  function doStop(s, delay) {
    s.state = 'stopping'; s.task = null; refreshServer(s, { morph: true, tone: 'ink' });
    let k = 0; const total = delay ? 20 : 10; const tick = setInterval(() => {
      k++; const p = k / total; $$(`[data-live="task:${s.slug}"]`).forEach((el) => el._comp && (el._comp.ind && el._comp.setIndeterminate(false), el._comp.set(p)));
      $$(`[data-live="phase:${s.slug}"]`).forEach((el) => { el.textContent = `Arrêt · ${p < 0.5 && delay ? 'annonce aux joueurs (30 s, accélérée)' : p < 0.8 ? 'save-all flush · attente « Saved the game »' : 'arrêt du conteneur'}`; });
      if (k >= total) { clearInterval(tick); s.state = 'stopped'; s.since = 'arrêté à l’instant'; s.players.on = 0; refreshServer(s, { morph: true, tone: 'ink' }); toast(`${s.name} arrêté proprement`); }
    }, 200);
  }
  function askStop(s) {
    if (!s.players.on) return doStop(s, false);
    modal(`<div class="modal-h"><h3>Arrêter ${esc(s.name)} ?</h3></div><div class="modal-b muted">${s.players.on} joueurs sont connectés. Craftarr peut les prévenir avant l’arrêt, puis sauvegarder le monde.</div>
      <div class="modal-f"><button class="btn ghost" data-close>Annuler</button><button class="btn" data-close data-act="stop-now" data-slug="${s.slug}">Arrêter maintenant</button><button class="btn primary" data-close data-act="stop-announce" data-slug="${s.slug}">Prévenir et arrêter dans 30 s</button></div>`);
  }

  /* ---------------- Modales, palette, toasts ---------------- */
  function modal(html, cls = '') {
    const sc = document.createElement('div'); sc.className = 'scrim'; sc.innerHTML = `<div class="modal ${cls}" role="dialog" aria-modal="true">${html}</div>`; document.body.appendChild(sc);
    requestAnimationFrame(() => sc.classList.add('show')); after(sc);
    const close = () => { sc.classList.remove('show'); setTimeout(() => sc.remove(), 200); document.removeEventListener('keydown', esck); };
    const esck = (e) => { if (e.key === 'Escape') close(); }; document.addEventListener('keydown', esck);
    sc.addEventListener('click', (e) => { if (e.target === sc || e.target.closest('[data-close]')) close(); });
    const f = sc.querySelector('input, .slide-thumb, .btn.primary'); f && setTimeout(() => f.focus(), 50);
    sc._close = close; return sc;
  }
  function toast(msg, err) {
    const t = document.createElement('div'); t.className = 'toast' + (err ? ' err' : ''); t.innerHTML = ic(err ? 'alert' : 'check', 'sm') + `<span>${esc(msg)}</span>`; $('#toasts').appendChild(t);
    setTimeout(() => { t.classList.add('out'); setTimeout(() => t.remove(), 260); }, 3200);
  }
  function palette() {
    const items = [];
    C.SERVERS.forEach((s) => items.push({ g: 'Serveurs', l: s.name, h: `#/s/${s.slug}`, cover: s.slug, hint: stateOf(s).label }));
    C.SERVERS.forEach((s) => SPACES.slice(1).forEach(([k, l]) => items.push({ g: 'Aller à', l: `${s.short} › ${l}`, h: `#/s/${s.slug}/${k}`, icon: SPACES.find((x) => x[0] === k)[2] })));
    C.SERVERS.filter((s) => !live(s) && s.state !== 'updating').forEach((s) => items.push({ g: 'Actions', l: `Démarrer ${s.name}`, act: () => doStart(s), icon: 'play' }));
    C.SERVERS.filter(live).forEach((s) => items.push({ g: 'Actions', l: `Sauvegarder ${s.name}`, act: () => { location.hash = `#/s/${s.slug}/world`; setTimeout(() => backupNow(s), 400); }, icon: 'archive' }));
    items.push({ g: 'Actions', l: 'Changer de thème', act: toggleTheme, icon: 'moon', hint: 'clair / sombre' }, { g: 'Actions', l: 'Nouveau serveur', h: '#/new', icon: 'plus' }, { g: 'Actions', l: 'Ouvrir le Motion Lab', h: '#/lab', icon: 'lab' });
    const sc = modal(`<div class="p-in">${ic('search')}<input placeholder="Aller à un serveur, lancer une action…" aria-label="Recherche"><kbd>Échap</kbd></div><div class="p-list" role="listbox"></div>`, 'palette');
    const inp = $('input', sc), list = $('.p-list', sc); let sel = 0, shown = [];
    const draw = () => {
      const q = inp.value.toLowerCase().trim(); shown = items.filter((i) => !q || i.l.toLowerCase().split(' ').some((w) => w.startsWith(q)) || i.l.toLowerCase().includes(q)).slice(0, 40); sel = Math.min(sel, Math.max(0, shown.length - 1));
      let g = ''; list.innerHTML = shown.map((it, i) => `${it.g !== g ? `<div class="p-grp">${(g = it.g)}</div>` : ''}<div class="p-it${i === sel ? ' sel' : ''}" data-i="${i}" role="option">${it.cover ? `<span class="thumb"><canvas data-cover="${it.cover}"></canvas></span>` : ic(it.icon || 'chevR', 'sm')}<span>${esc(it.l)}</span>${it.hint ? `<span class="hint">${it.hint}</span>` : ''}</div>`).join('') || '<div class="empty">Aucun résultat</div>';
      $$('canvas[data-cover]', list).forEach((cv) => C.cover.paint(cv)); const s = $('.p-it.sel', list); s && s.scrollIntoView({ block: 'nearest' });
    };
    const run = (it) => { sc._close(); if (it.h) location.hash = it.h; else it.act(); };
    inp.addEventListener('input', () => { sel = 0; draw(); });
    inp.addEventListener('keydown', (e) => { if (e.key === 'ArrowDown') { sel = Math.min(shown.length - 1, sel + 1); draw(); e.preventDefault(); } if (e.key === 'ArrowUp') { sel = Math.max(0, sel - 1); draw(); e.preventDefault(); } if (e.key === 'Enter' && shown[sel]) run(shown[sel]); });
    list.addEventListener('click', (e) => { const it = e.target.closest('.p-it'); if (it) run(shown[+it.dataset.i]); });
    draw(); inp.focus();
  }
  function toggleTheme() {
    const t = document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark'; document.documentElement.dataset.theme = t; localStorage.setItem('craftarr-theme', t); M.refreshTheme();
    $$('[data-act="theme"]').forEach((b) => { b.innerHTML = ic(t === 'dark' ? 'sun' : 'moon', b.closest('.me') ? 'sm' : ''); });
  }
  function backupNow(s) {
    const box = $('#bk-progress'); if (!box) return; box.classList.remove('hidden');
    box.innerHTML = `<div class="task"><div class="task-h">${ic('archive', 'sm')}<b>Sauvegarde manuelle</b><span class="right mono faint" id="bk-ph" style="font-size:11.5px">save-off · save-all flush</span></div>${dotbar(0, { rows: 3, pitch: 5, live: 'bk' })}<div class="task-m"><span id="bk-m">attente de « Saved the game »…</span><span class="r" id="bk-r"></span></div></div>`; after(box);
    const steps = [[0.08, 'save-off · save-all flush', 'attente de « Saved the game »…'], [0.16, 'instantané reflink', 'écritures reprises après 0,3 s — les joueurs ne voient rien'], [0.9, 'restic backup', 'fichiers modifiés uniquement'], [1, 'terminé', '+62,4 Mo · 6,8 s']];
    let p = 0; const bar = $('[data-live="bk"]', box)._comp; const tick = setInterval(() => {
      p = Math.min(1, p + 0.06); bar.set(p); const st = steps.find((x) => p <= x[0]) || steps[3]; $('#bk-ph').textContent = st[1]; $('#bk-m').textContent = st[2]; $('#bk-r').textContent = p < 1 && p > 0.16 ? `${Math.round(30 + Math.random() * 40)} Mo/s` : '';
      if (p >= 1) { clearInterval(tick); toast(`${s.name} sauvegardé · +62,4 Mo (dédupliqué)`); }
    }, 220);
    onCleanup(() => clearInterval(tick));
  }
  function updatePlan(s) {
    const U = s.update; if (!U) return;
    const sc = modal(`<div class="modal-h"><span class="eyebrow">Plan de mise à jour</span><h3>${esc(s.pack)} ${U.from} → ${U.to}</h3></div>
      <div class="modal-b col gap-16"><div class="plan"><div><b class="ok-t">+${U.add}</b><span>ajoutés</span></div><div><b class="warn-t">~${U.replace}</b><span>remplacés</span></div><div><b class="err-t">−${U.remove}</b><span>retirés</span></div><div><b>${U.keep}</b><span>inchangés</span></div></div>
      <div class="diff panel panel-b"><div class="a">+ Oritech 0.18.2</div><div class="a">+ Create: Dreams &amp; Desires 2.1</div><div class="c">~ Mekanism 10.7.7 → 10.7.8</div><div class="c">~ Applied Energistics 2 19.0.24 → 19.0.27</div><div class="c">~ Apotheosis 8.1.2 → 8.2.0 <span class="faint">+ 6 autres</span></div><div class="r">− Ad Astra 1.15.19 <span class="faint">(retiré du pack)</span></div><div class="r">− Fluxlike 1.2.0</div></div>
      <dl class="kv"><dt>À télécharger</dt><dd>${n1(U.mb)} Mo · ${U.cached} fichiers déjà en cache</dd><dt>Configs que vous avez modifiées</dt><dd>${U.configs} conservées (kubejs/server_scripts)</dd><dt>Interruption estimée</dt><dd><b>≈ 25 s</b> · le monde n’est ni copié ni déplacé</dd><dt>Avant d’appliquer</dt><dd>sauvegarde incrémentale automatique</dd><dt>En cas d’échec</dt><dd>retour arrière instantané (renommage)</dd></dl>
      <div data-c="slide" data-tone="ok" data-label="Glisser pour mettre à jour" data-done="Mise à jour lancée" data-confirm="update" data-slug="${s.slug}"></div></div>`);
    sc.addEventListener('confirm', () => setTimeout(() => { sc._close(); runUpdate(s); }, 650));
  }
  function runUpdate(s) {
    const U = s.update; s.state = 'updating'; s.task = { label: `Mise à jour ${U.to}`, phase: 'Préchargement dans le cache', p: 0, rate: '', eta: '' };
    refreshServer(s, { morph: true }); const phases = [[0.45, 'Préchargement dans le cache (serveur toujours en ligne)'], [0.6, 'Arrêt et sauvegarde incrémentale'], [0.75, 'Application du plan (liens + renommage)'], [1, 'Démarrage et vérification']];
    let p = 0; const tick = setInterval(() => {
      p = Math.min(1, p + 0.035); s.task.p = p; s.task.phase = (phases.find((x) => p <= x[0]) || phases[3])[1]; s.task.rate = p < 0.45 ? `${Math.round(40 + Math.random() * 30)} Mo/s` : ''; s.task.eta = `${Math.max(1, Math.round((1 - p) * 30))} s`;
      $$(`[data-live="task:${s.slug}"]`).forEach((el) => el._comp && el._comp.set(p)); $$(`[data-live="phase:${s.slug}"]`).forEach((el) => { el.textContent = `${s.task.label} · ${s.task.phase}`; }); $$(`[data-live="eta:${s.slug}"]`).forEach((el) => { el.textContent = s.task.rate ? `${s.task.rate} · reste ${s.task.eta}` : `reste ${s.task.eta}`; });
      if (p >= 1) { clearInterval(tick); s.state = 'running'; s.version = U.to; delete s.update; s.task = null; refreshServer(s, { morph: true, tone: 'ok' }); toast(`${s.pack} ${s.version} déployé · interruption 23 s`); }
    }, 220);
  }
  function restore(s, id, when) {
    const sc = modal(`<div class="modal-h"><span class="eyebrow">Restauration</span><h3>Revenir à ${esc(when)}</h3></div><div class="modal-b col gap-16"><div class="muted">Le monde actuel sera d’abord sauvegardé (≈ 6 s), puis l’instantané <span class="mono">${id}</span> remplacera <span class="mono">world/</span>. ${live(s) ? 'Le serveur sera arrêté puis redémarré.' : ''}</div>
      <div data-c="slide" data-tone="err" data-label="Glisser pour restaurer" data-done="Restauration lancée"></div></div>`);
    sc.addEventListener('confirm', () => setTimeout(() => { sc._close(); toast(`Restauration de ${id} lancée · sauvegarde de sécurité en cours`); }, 650));
  }

  /* ---------------- Actions déléguées ---------------- */
  const ACTS = {
    theme: toggleTheme, palette, nav: () => document.body.classList.toggle('nav-open'),
    toast: (t) => toast(t.dataset.msg),
    copy: (t) => { navigator.clipboard && navigator.clipboard.writeText(t.dataset.copy).catch(() => {}); toast(`Copié : ${t.dataset.copy}`); },
    start: (t) => doStart(C.byslug(t.dataset.slug)),
    stop: (t) => askStop(C.byslug(t.dataset.slug)), 'stop-now': (t) => doStop(C.byslug(t.dataset.slug), false), 'stop-announce': (t) => doStop(C.byslug(t.dataset.slug), true),
    restart: (t) => { const s = C.byslug(t.dataset.slug); s.state = 'stopped'; s.pending = 0; refreshServer(s); doStart(s); },
    'fix-oom': (t) => { const s = C.byslug(t.dataset.slug); s.ram.max = 10; toast('Mémoire portée à 10 Go'); doStart(s); },
    'fleet-filter': (t) => { setQ('f', t.dataset.f); render2(); }, 'fleet-view': (t) => { setQ('v', t.dataset.v); render2(); },
    metric: (t) => { setQ('m', t.dataset.m); switchSpaceSilently(); },
    lvl: (t) => { setQ('lvl', t.dataset.l); switchSpaceSilently(); }, 'c-jump': () => { const b = $('#vs'); b && b._jump(); },
    ptab: (t) => { setQ('tab', t.dataset.t); switchSpaceSilently(); }, mfilter: (t) => { setQ('f', t.dataset.f); switchSpaceSilently(); },
    'mod-toggle': (t) => { const m = C.MODS.find((x) => x.name === t.dataset.mod); m.enabled = !m.enabled; t.classList.toggle('on', m.enabled); t.setAttribute('aria-checked', m.enabled); t.closest('.mod').classList.toggle('off', !m.enabled); toast(`${m.name} ${m.enabled ? 'activé' : 'désactivé'} · effectif au prochain redémarrage`); },
    switch: (t) => { t.classList.toggle('on'); t.setAttribute('aria-checked', t.classList.contains('on')); },
    'auto-toggle': (t) => { const a = C.SCHEDULES[+t.dataset.i]; a.on = !a.on; t.classList.toggle('on', a.on); t.closest('.auto-it').classList.toggle('off', !a.on); },
    builder: () => $('#builder').classList.toggle('hidden'),
    segpick: (t) => { $$('button', t.parentElement).forEach((b) => b.classList.toggle('on', b === t)); },
    sec: (t, e) => { e.preventDefault(); setQ('sec', t.dataset.sec); $$('.settings-nav a').forEach((a) => a.classList.toggle('on', a === t)); $('#sec-' + t.dataset.sec).scrollIntoView({ behavior: M.reduced ? 'auto' : 'smooth', block: 'start' }); },
    biome: (t) => { $$('button', t.parentElement).forEach((b) => b.classList.toggle('on', b === t)); const s = C.byslug(cur.slug); s.biome = t.dataset.b; $$(`canvas[data-cover="${s.slug}"]`).forEach((cv) => C.cover.paint(cv)); },
    'backup-now': (t) => backupNow(C.byslug(t.dataset.slug)), restore: (t) => restore(C.byslug(t.dataset.slug), t.dataset.id, t.dataset.when),
    'update-plan': (t) => updatePlan(C.byslug(t.dataset.slug)),
    src: (t) => { setQ('src', t.dataset.s); render2(); }, pick: (t) => { setQ('p', t.dataset.p); render2(); },
    create: (t) => { const p = C.PACKS[+t.dataset.p]; location.hash = '#/'; setTimeout(() => toast(`Installation de « ${p.name} » lancée · ${Math.round(p.cached * 100)} % des fichiers déjà en cache`), 400); },
    cat: (t) => { setQ('cat', t.dataset.c); render2(); },
    'motion-toggle': () => { const d = document.documentElement; d.dataset.motion = d.dataset.motion === 'off' ? '' : 'off'; render2(); },
    'lab-bar': (t) => { const c = $('[data-live="lab-bar"]')._comp; const v = Math.max(0, Math.min(1, c.value + +t.dataset.d)); c.set(v); $('#lab-pct').textContent = Math.round(v * 100) + ' %'; },
    'lab-run': () => { const c = $('[data-live="lab-bar"]')._comp; c.set(0); let p = 0; const ph = ['Résolution du manifeste', 'Préchargement · 271 en cache', 'Téléchargement · 14 fichiers', 'Sauvegarde incrémentale', 'Application du plan', 'Démarrage']; const tk = setInterval(() => { p = Math.min(1, p + 0.05); c.set(p); $('#lab-pct').textContent = Math.round(p * 100) + ' %'; $('#lab-phase').textContent = ph[Math.min(ph.length - 1, Math.floor(p * ph.length))]; if (p >= 1) clearInterval(tk); }, 160); onCleanup(() => clearInterval(tk)); },
    'lab-led': () => { const tps = 14 + Math.random() * 6; $('[data-live="lab-led1"]')._comp.set(n1(tps), tpsTone(tps)); $('[data-live="lab-led2"]')._comp.set(`${Math.floor(Math.random() * 21)}/20`); },
    'lab-reset': () => $$('[data-c="slide"]', $('#view')).forEach((el) => el._comp.reset()),
    'lab-morph': (t) => { const st = $('#morph'); const on = st.dataset.on === '1'; const r1 = st.getBoundingClientRect(), r2 = t.getBoundingClientRect(); M.halftone(st, { tone: on ? 'ink' : 'ok', origin: [r2.left - r1.left + 20, r1.height - 6], onMid: () => { st.dataset.on = on ? '0' : '1'; $('#morph-t').textContent = on ? 'Arrêté' : 'En ligne'; $('#morph-p').innerHTML = pill({ slug: 'x', state: on ? 'stopped' : 'running' }); } }); },
    'lab-tab': (t) => { const tabs = $('#lab-tabs'); $$('.tab', tabs).forEach((x) => x.classList.toggle('is-active', x === t)); labInd(false); const st = $('#lab-tab-stage'), sr = st.getBoundingClientRect(), rc = t.getBoundingClientRect(); M.halftone(st, { tone: 'bg', origin: [rc.left + rc.width / 2 - sr.left, rc.bottom - sr.top], dur: 640, cell: 8, band: 90, onMid: () => { $('#lab-tab-t').textContent = t.dataset.l; } }); },
    'lab-dither': () => { const st = $('#dith'); if (st.dataset.loaded) { st.dataset.loaded = ''; st.innerHTML = '<div data-c="pending" data-label="Chargement du joueur…" style="height:150px"></div>'; after(st); return; } st.dataset.loaded = '1'; st.innerHTML = `<div class="morph-stage" style="height:150px"><div class="col gap-6"><div class="row">${head('Koba')}<b style="font-weight:500">Koba</b><span class="tag ok">En ligne</span></div><div class="faint">Overworld · 1 204, 71, −338 · ping 42 ms</div></div><span class="faint mono" style="font-size:11.5px">a rejoint · 18:33</span></div>`; after(st); M.reveal(st, 380); },
    'lab-page': () => M.reveal($('#view'), 420),
    'lab-icon': (t) => t.classList.toggle('on'),
    /* mise à jour sur place (pas de re-rendu de la page) : seules les pochettes sont re-tramées */
    'lab-biome': (t) => {
      const b = t.dataset.b; setQ('b', b); $$('button', t.parentElement).forEach((x) => x.classList.toggle('on', x === t));
      $$('.techs figure').forEach((f, i) => { const cv = $('canvas', f), tech = C.TECH[i]; cv.dataset.coverCustom = `lab-${b}|${b}|${tech}`; C.cover.paint(cv); $('figcaption span:last-child', f).textContent = C.PAL[b].join(' '); });
      const n = $('#cache-n'); if (n) n.textContent = C.cover.size();
    },
  };
  let labIndState = null;
  function labInd(instant) { const t = $('#lab-tabs .tab.is-active'), el = $('#lab-ind'); if (!t || !el) return; const to = { x: t.offsetLeft + 10, w: t.offsetWidth - 20 }; if (instant || !labIndState) { labIndState = to; el.style.transform = `translateX(${to.x}px)`; el.style.width = to.w + 'px'; return; } const from = { ...labIndState }; M.spring(0, 1, (k) => { labIndState = { x: from.x + (to.x - from.x) * k, w: from.w + (to.w - from.w) * k }; el.style.transform = `translateX(${labIndState.x}px)`; el.style.width = labIndState.w + 'px'; }, 320, 26); }
  function render2() { cleanup(); const v = $('#view'); v.innerHTML = VIEWS[cur.page](parse()); after(v); if (cur.page === 'lab') labSetup(); M.reveal(v, 320); }
  function labSetup() {
    labIndState = null; labInd(true); const n = $('#cache-n'); if (n) n.textContent = C.cover.size();
    const gr = $('#lab-gr'); gr && gr.addEventListener('input', () => { const v = +gr.value / 100; const g = $('[data-live="lab-gauge"]')._comp; g.set(v, v > 0.9 ? 'err' : v > 0.75 ? 'warn' : 'led'); $('[data-live="lab-gauge-t"]')._comp.set(Math.round(v * 100) + ' %'); });
  }

  document.addEventListener('click', (e) => { const t = e.target.closest('[data-act]'); if (!t) return; const f = ACTS[t.dataset.act]; if (f) { if (t.tagName === 'BUTTON' && t.type !== 'button' && t.closest('form')) e.preventDefault(); f(t, e); } });
  document.addEventListener('keydown', (e) => { if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') { e.preventDefault(); if (!$('.palette')) palette(); } });
  document.addEventListener('confirm', (e) => { const t = e.target; if (t.dataset.confirm === 'delete') toast('Suppression programmée dans 10 s — annulable depuis la notification'); });

  /* ---------------- Simulation d’événements (WebSocket simulé : 1 message / 2 s) ---------------- */
  const sims = new Set();
  function simConsole(s, box) { if (!live(s)) return; const f = { s, box }; sims.add(f); onCleanup(() => sims.delete(f)); }
  setInterval(() => {
    if (document.hidden) return;
    C.SERVERS.filter(live).forEach((s) => {
      s.cpu = Math.max(0.05, Math.min(0.95, s.cpu + (Math.random() - 0.5) * 0.08)); s.ram.used = Math.max(1, Math.min(s.ram.max * 0.95, s.ram.used + (Math.random() - 0.48) * 0.25)); s.tps = Math.max(14, Math.min(20, s.tps + (Math.random() - 0.45) * 0.4)); if (s.tps > 19.95) s.tps = 20;
      const set = (k, fn) => $$(`[data-live="${k}:${s.slug}"]`).forEach((el) => el._comp && fn(el._comp));
      set('cpu', (c) => c.set(s.cpu)); set('cpu-t', (c) => c.set(Math.round(s.cpu * 100) + ' %'));
      const rp = s.ram.used / s.ram.max; set('ramg', (c) => c.set(rp, memTone(rp))); set('ram', (c) => c.set(rp, memTone(rp))); set('ram-t', (c) => c.set(n1(s.ram.used) + ' Go'));
      set('tpsg', (c) => c.set(s.tps / 20, tpsTone(s.tps))); set('tps-t', (c) => c.set(n1(s.tps), tpsTone(s.tps)));
    });
    const H = C.HOST; H.cpu = Math.max(0.1, Math.min(0.9, H.cpu + (Math.random() - 0.5) * 0.05)); $$('[data-live="host-cpu"]').forEach((el) => el._comp.set(H.cpu)); $$('[data-live="host-cpu-t"]').forEach((el) => el._comp.set(Math.round(H.cpu * 100) + ' %'));
    sims.forEach(({ s, box }) => { if (!box.isConnected || !box._push) return; const r = C._logR || Math.random; const tpl = C._logTpl; if (!tpl) return; const n = 1 + Math.floor(Math.random() * 3); const add = []; for (let i = 0; i < n; i++) { let k = Math.random() * C._logTotal, j = 0; while ((k -= tpl[j][0]) > 0) j++; add.push({ t: new Date().toTimeString().slice(0, 8), lvl: tpl[j][1], thread: tpl[j][2], src: tpl[j][3], msg: tpl[j][4]() }); } box._push(add); });
  }, 2000);

  /* ---------------- Démarrage ---------------- */
  window.addEventListener('hashchange', () => { render(); if (cur.page === 'lab') labSetup(); });
  let rz; window.addEventListener('resize', () => { clearTimeout(rz); rz = setTimeout(() => { $$('canvas[data-cover], canvas[data-cover-custom]').forEach((cv) => C.cover.paint(cv)); M.remeasure(); placeIndicator(true); labInd(true); }, 150); });
  matchMedia('(prefers-color-scheme: dark)').addEventListener('change', (e) => { if (!localStorage.getItem('craftarr-theme')) { document.documentElement.dataset.theme = e.matches ? 'dark' : 'light'; M.refreshTheme(); } });
  M.refreshTheme(); render(); if (cur.page === 'lab') labSetup();
  document.fonts && document.fonts.ready.then(() => { M.remeasure(); placeIndicator(true); labInd(true); });
})(window.C);
