/* Moteur de mouvement : UNE boucle rAF partagée, qui s'arrête dès qu'il n'y a plus rien à animer
   (0 % CPU au repos). Composants : DotBar (LED), chiffres animés, Gauge (jauge halftone), Slide-to-confirm,
   morphing halftone, révélation de page et chargement « pending » en trame halftone. prefers-reduced-motion respecté partout. */
(function (C) {
  'use strict';
  const mq = matchMedia('(prefers-reduced-motion: reduce)');
  const M = { tasks: new Set(), raf: 0, listeners: new Set(), get reduced() { return mq.matches || document.documentElement.dataset.motion === 'off'; } };
  const notify = () => M.listeners.forEach((f) => f(M.tasks.size));
  M.add = (fn) => { M.tasks.add(fn); if (!M.raf) { M.raf = requestAnimationFrame(tick); notify(); } return () => M.tasks.delete(fn); };
  function tick(t) { for (const fn of [...M.tasks]) { let keep = false; try { keep = fn(t) !== false; } catch (e) { console.error(e); } if (!keep) M.tasks.delete(fn); } M.raf = M.tasks.size ? requestAnimationFrame(tick) : 0; if (!M.raf) notify(); }
  M.ease = { out: (t) => 1 - Math.pow(1 - t, 3), inOut: (t) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2), outExpo: (t) => (t === 1 ? 1 : 1 - Math.pow(2, -10 * t)) };
  M.tween = (dur, onUpdate, ease = M.ease.out) => new Promise((res) => {
    if (M.reduced) { onUpdate(1); return res(); }
    let t0 = 0; M.add((t) => { if (!t0) t0 = t; const p = Math.min(1, (t - t0) / dur); onUpdate(ease(p)); if (p >= 1) { res(); return false; } });
  });
  /* Ressort critique-ish (raideur 380, amortissement 32) intégré à pas fixe. */
  M.spring = (from, to, onUpdate, k = 380, c = 32) => {
    if (M.reduced) { onUpdate(to); return () => {}; }
    let x = from, v = 0, last = 0;
    return M.add((t) => { const dt = last ? Math.min(0.032, (t - last) / 1000) : 0.016; last = t; for (let i = 0; i < 4; i++) { const a = -k * (x - to) - c * v; v += a * dt / 4; x += v * dt / 4; } onUpdate(x); if (Math.abs(v) < 0.02 && Math.abs(x - to) < 0.05) { onUpdate(to); return false; } });
  };

  /* Couleurs lues dans les tokens CSS, rafraîchies au changement de thème. */
  const T = {}; const VARS = ['--led-on', '--led-off', '--led-hot', '--ok', '--warn', '--err', '--sleep', '--text', '--text-3', '--bg', '--surface', '--signal', '--line-strong'];
  M.refreshTheme = () => { const cs = getComputedStyle(document.documentElement); VARS.forEach((v) => { T[v] = cs.getPropertyValue(v).trim(); }); M.registry.forEach((c) => c.el.isConnected ? c.draw() : M.registry.delete(c)); };
  M.color = (tone) => T[{ led: '--led-on', ok: '--ok', warn: '--warn', err: '--err', sleep: '--sleep', ink: '--text', signal: '--signal', bg: '--bg', line: '--line-strong' }[tone] || '--led-on'] || '#f60';
  M.T = T;
  M.registry = new Set();
  const dprOf = () => Math.min(2, window.devicePixelRatio || 1);
  const visible = new WeakMap();
  const io = new IntersectionObserver((es) => es.forEach((e) => { visible.set(e.target, e.isIntersecting); const c = e.target._comp; if (c && e.isIntersecting && c.wake) c.wake(); }));

  /* ---------- DotBar : barre de progression / jauge linéaire en LED ---------- */
  class DotBar {
    constructor(el) {
      this.el = el; el._comp = this; el.dataset.dots = 'comp'; this.rows = +el.dataset.rows || 3; this.pitch = +el.dataset.pitch || 5; this.fixedCols = +el.dataset.cols || 0;
      this.value = this.shown = Math.max(0, Math.min(1, +el.dataset.value || 0)); this.tone = el.dataset.tone || 'led';
      this.ind = el.hasAttribute('data-indeterminate'); this.mark = el.dataset.mark != null ? +el.dataset.mark : null;
      this.cv = document.createElement('canvas'); el.appendChild(this.cv); this.g = this.cv.getContext('2d');
      this.measure(); this.draw(); M.registry.add(this); io.observe(el); if (this.ind) this.wake();
    }
    measure() {
      const d = dprOf(); const w = this.el.clientWidth || 200;
      this.cols = this.fixedCols || Math.max(4, Math.floor((w + this.pitch * 0.4) / this.pitch));
      const p = this.fixedCols ? Math.min(this.pitch * 2.2, w / this.fixedCols) : this.pitch; this.p = p;
      this.cv.style.width = this.cols * p + 'px'; this.cv.style.height = this.rows * p + 'px';
      this.cv.width = Math.round(this.cols * p * d); this.cv.height = Math.round(this.rows * p * d); this.d = d;
    }
    set(v, tone) { v = Math.max(0, Math.min(1, v)); if (tone) this.tone = tone; const from = this.shown; this.value = v; if (this.ind) { this.ind = false; } M.tween(520, (k) => { this.shown = from + (v - from) * k; this.draw(); }); }
    setIndeterminate(on) { this.ind = on; if (on) this.wake(); else this.draw(); }
    wake() { if (!this.ind || this.loop || M.reduced) return; this.loop = M.add((t) => { if (!this.el.isConnected || !this.ind || visible.get(this.el) === false) { this.loop = null; return false; } this.t = t; this.draw(); }); }
    draw() {
      const { g, d, p, rows, cols } = this; g.clearRect(0, 0, this.cv.width, this.cv.height);
      const r = p * 0.32 * d, on = M.color(this.tone), off = T['--led-off'], hot = T['--led-hot'];
      const lit = this.shown * cols; const head = this.ind ? ((this.t || 0) / 1100 % 1.5 - 0.25) * cols : -99;
      for (let c = 0; c < cols; c++) {
        let a = 0;
        if (this.ind) { const dist = head - c; a = dist >= 0 && dist < cols * 0.28 ? 1 - dist / (cols * 0.28) : 0; if (M.reduced) a = (c % 4 === 0) ? 0.6 : 0; }
        else a = c < Math.floor(lit) ? 1 : c === Math.floor(lit) ? lit - Math.floor(lit) : 0;
        for (let rr = 0; rr < rows; rr++) {
          const x = (c + 0.5) * p * d, y = (rr + 0.5) * p * d;
          const f = hf(this.el, x / d, y / d), rad = r * (1 + 0.9 * f), aa = Math.max(a, 0.32 * f);
          g.globalAlpha = 1; g.fillStyle = off; g.beginPath(); g.arc(x, y, rad, 0, 6.2832); g.fill();
          if (aa > 0.02) { g.globalAlpha = Math.min(1, aa + 0.4 * f * a); g.fillStyle = (!this.ind && c === Math.floor(lit) - 1 && this.shown < 1) || (this.ind && a > 0.92) || (a > 0.5 && f > 0.55) ? hot : on; g.beginPath(); g.arc(x, y, rad * 1.04, 0, 6.2832); g.fill(); }
        }
        if (this.mark != null && c === Math.round(this.mark * cols)) { g.globalAlpha = 1; g.fillStyle = T['--text-3']; g.fillRect(c * p * d, 0, Math.max(1, d), this.cv.height); }
      }
      g.globalAlpha = 1;
    }
  }

  /* ---------- NumText : chiffres tabulaires, seuls les caractères modifiés glissent (WAAPI, pas de rAF) ---------- */
  class LedText {
    constructor(el) {
      this.el = el; el._comp = this; el.classList.add('numd'); this.tone = el.dataset.tone || 'ink';
      el.style.fontSize = (+el.dataset.pitch || 3) * 7.5 + 'px'; this.text = ''; this.set(el.dataset.text || '', null, true); M.registry.add(this);
    }
    split(t) { const m = String(t).match(/^([\d\s,.\/—\-%]*?)\s*([A-Za-zé]+)?$/); return m ? [m[1].replace(/\s*%$/, ''), (m[2] || '') + (/%$/.test(m[1]) ? '%' : '')] : [String(t), '']; }
    set(text, tone, instant) {
      text = String(text); if (tone) this.tone = tone; this.el.style.color = M.color(this.tone);
      if (text === this.text) return; const prev = this.split(this.text)[0]; const [num, unit] = this.split(text); this.text = text;
      this.el.innerHTML = [...num].map((c) => `<span class="ch">${c === ' ' ? '&nbsp;' : c}</span>`).join('') + (unit ? `<span class="u">${unit}</span>` : '');
      if (instant || M.reduced) return;
      [...this.el.querySelectorAll('.ch')].forEach((s, i) => { if (prev[i] === num[i]) return; s.animate([{ transform: 'translateY(40%)', opacity: 0, filter: 'blur(2px)' }, { transform: 'none', opacity: 1, filter: 'none' }], { duration: 280, delay: i * 24, easing: 'cubic-bezier(.2,.8,.2,1)', fill: 'backwards' }); });
    }
    draw() { this.el.style.color = M.color(this.tone); }
  }

  /* ---------- Gauge : jauge en trame halftone — les points pleins se résorbent en dégradé tramé
     au niveau de la valeur, puis une trame fine marque le reste. Repères tous les 10 %. rAF seulement pendant la transition. ---------- */
  class Gauge {
    constructor(el) {
      this.el = el; el._comp = this; this.value = this.shown = Math.max(0, Math.min(1, +el.dataset.value || 0)); this.tone = el.dataset.tone || 'led';
      this.box = document.createElement('div'); this.box.className = 'hgauge'; this.box._comp = this; this.box.dataset.dots = 'comp'; el.appendChild(this.box);
      this.cv = document.createElement('canvas'); this.box.appendChild(this.cv); this.g = this.cv.getContext('2d');
      this.rows = +el.dataset.rows || 4; this.p = 5;
      this.measure(); this.draw(); M.registry.add(this);
    }
    measure() {
      const d = dprOf(); this.d = d; const w = this.box.clientWidth || 200; this.cols = Math.max(8, Math.floor(w / this.p));
      const W = this.cols * this.p, H = this.rows * this.p * 0.866 + this.p * 0.2;
      this.cv.style.width = W + 'px'; this.cv.style.height = H + 'px'; this.cv.width = Math.round(W * d); this.cv.height = Math.round(H * d);
    }
    set(v, tone) {
      v = Math.max(0, Math.min(1, v)); const tc = tone && tone !== this.tone; if (tone) this.tone = tone; if (v === this.value && !tc) return;
      const from = this.shown; this.value = v; this.stop && this.stop();
      let alive = true; this.stop = () => { alive = false; };
      M.tween(640, (k) => { if (!alive) return; this.shown = from + (v - from) * k; this.draw(); }, M.ease.inOut);
    }
    draw() {
      const { g, d, p, rows, cols } = this; g.clearRect(0, 0, this.cv.width, this.cv.height);
      const on = M.color(this.tone), off = T['--led-off'], tick = T['--text-3'], ramp = 0.16, edge = this.shown;
      for (let r = 0; r < rows; r++) {
        const yc = (r * 0.866 + 0.6) * p, sh = r & 1 ? p / 2 : 0;
        for (let c = 0; c < cols; c++) {
          const xc = (c + 0.5) * p + sh; if (xc > cols * p - p * 0.3) continue;
          const t = xc / (cols * p), f = hf(this.box, xc, yc);
          /* couverture : 1 sous la valeur, dégradé tramé (avec une légère variation par rangée) jusqu'à 0 au-delà */
          let a = Math.max(0, Math.min(1, 0.5 + (edge - t) / ramp + (r - rows / 2) * 0.04)); if (edge <= 0.001) a = 0;
          const isTick = Math.abs(t * 10 - Math.round(t * 10)) < (p / (cols * p)) * 5 && t > 0.02 && t < 0.98;
          const base = (isTick ? 0.26 : 0.19) * p * (1 + 0.8 * f);
          g.globalAlpha = 1; g.fillStyle = isTick && a < 0.5 ? tick : off; g.beginPath(); g.arc(xc * d, yc * d, base * d, 0, 6.2832); g.fill();
          const aa = Math.max(a, 0.35 * f); if (aa < 0.03) continue;
          const rad = p * (0.12 + 0.34 * Math.sqrt(aa)) * (1 + 0.35 * f);
          g.globalAlpha = a > 0 ? 1 : Math.min(1, 0.4 + f); g.fillStyle = on; g.beginPath(); g.arc(xc * d, yc * d, rad * d, 0, 6.2832); g.fill();
        }
      }
      g.globalAlpha = 1;
    }
  }

  /* ---------- Slide-to-confirm ---------- */
  class Slide {
    constructor(el) {
      this.el = el; el._comp = this; el.classList.add('slide'); el.dataset.dots = 'comp'; this.tone = el.dataset.tone || 'err'; this.p = 0; this.done = false;
      el.innerHTML = `<canvas aria-hidden="true"></canvas><span class="slide-label">${el.dataset.label || 'Glisser pour confirmer'}</span><button class="slide-thumb" role="slider" aria-valuemin="0" aria-valuemax="100" aria-valuenow="0" aria-label="${el.dataset.label || 'Glisser pour confirmer'}">${C.ic('chevR')}</button>`;
      this.cv = el.querySelector('canvas'); this.g = this.cv.getContext('2d'); this.thumb = el.querySelector('.slide-thumb'); this.label = el.querySelector('.slide-label');
      this.measure(); this.draw(); M.registry.add(this);
      let sx = 0, sp = 0;
      this.thumb.addEventListener('pointerdown', (e) => { if (this.done) return; this.thumb.setPointerCapture(e.pointerId); sx = e.clientX; sp = this.p; this.drag = true; this.stop && this.stop(); el.classList.add('dragging'); });
      this.thumb.addEventListener('pointermove', (e) => { if (!this.drag) return; this.setP(sp + (e.clientX - sx) / this.range); });
      const up = () => { if (!this.drag) return; this.drag = false; el.classList.remove('dragging'); if (this.p > 0.9) this.confirm(); else this.release(); };
      this.thumb.addEventListener('pointerup', up); this.thumb.addEventListener('pointercancel', up);
      this.thumb.addEventListener('keydown', (e) => { if (this.done) return; if (e.key === 'ArrowRight') { this.setP(this.p + 0.1); e.preventDefault(); } if (e.key === 'ArrowLeft') { this.setP(this.p - 0.1); e.preventDefault(); } if (e.key === 'End' || (e.key === 'Enter' && this.p > 0.85)) this.confirm(); });
    }
    measure() { const d = dprOf(); this.d = d; this.w = this.el.clientWidth; this.h = this.el.clientHeight; this.range = this.w - this.h; this.cv.width = this.w * d; this.cv.height = this.h * d; this.cv.style.width = this.w + 'px'; this.cv.style.height = this.h + 'px'; }
    setP(p) { this.p = Math.max(0, Math.min(1, p)); this.thumb.style.transform = `translateX(${this.p * this.range}px)`; this.label.style.opacity = String(Math.max(0, 1 - this.p * 1.6)); this.thumb.setAttribute('aria-valuenow', Math.round(this.p * 100)); this.draw(); }
    release() { this.stop = M.spring(this.p, 0, (x) => this.setP(x), 420, 30); }
    confirm() {
      this.done = true; this.setP(1); this.el.classList.add('done'); this.label.textContent = this.el.dataset.done || 'Confirmé'; this.label.style.opacity = 1;
      M.tween(520, (k) => { this.flash = 1 - k; this.draw(); });
      this.el.dispatchEvent(new CustomEvent('confirm', { bubbles: true }));
    }
    draw() {
      const { g, d } = this; const W = this.w * d, H = this.h * d; g.clearRect(0, 0, W, H); const p = 6 * d, r = p * 0.3;
      const rows = Math.floor(H / p), cols = Math.floor(W / p), ox = (W - cols * p) / 2, oy = (H - rows * p) / 2, edge = (this.p * this.range + this.h / 2) * d;
      const on = M.color(this.tone), off = T['--led-off'];
      for (let c = 0; c < cols; c++) for (let y = 0; y < rows; y++) {
        const x = ox + (c + 0.5) * p, yy = oy + (y + 0.5) * p; let a = x < edge ? Math.min(1, 0.35 + (x / edge) * 0.65) : 0;
        if (this.done) a = 0.55 + 0.45 * (this.flash || 0);
        const f = hf(this.el, x / d, yy / d), rad = r * (1 + 0.9 * f), aa = Math.max(a, 0.3 * f);
        g.globalAlpha = 1; g.fillStyle = off; g.beginPath(); g.arc(x, yy, rad, 0, 6.2832); g.fill();
        if (aa > 0) { g.globalAlpha = Math.min(1, aa); g.fillStyle = on; g.beginPath(); g.arc(x, yy, rad, 0, 6.2832); g.fill(); }
      }
      g.globalAlpha = 1;
    }
    reset() { this.done = false; this.el.classList.remove('done'); this.label.textContent = this.el.dataset.label; this.setP(0); }
  }

  /* ---------- Morphing halftone (changement d'état : démarrer/arrêter/déployer) ---------- */
  /* clip : canvas fixe limité à la partie visible (grandes zones de contenu) ; cell/band : finesse de la trame. */
  M.halftone = (el, { tone = 'signal', origin, onMid, dur = 900, clip = false, cell: cellPx = 9, band: bandPx = 120 } = {}) => {
    if (M.reduced) { onMid && onMid(); el.animate && el.animate([{ opacity: 0.6 }, { opacity: 1 }], { duration: 160 }); return Promise.resolve(); }
    const d = dprOf(), rect = el.getBoundingClientRect(); const cv = document.createElement('canvas'); cv.className = 'fx-overlay';
    let top = rect.top, h = rect.height;
    if (clip) { top = Math.max(0, rect.top); h = Math.max(1, Math.min(innerHeight, rect.bottom) - top); cv.style.cssText = `position:fixed;left:${rect.left}px;top:${top}px;width:${rect.width}px;height:${h}px;inset:auto;border-radius:0;z-index:30`; }
    cv.width = rect.width * d; cv.height = h * d; (clip ? document.body : el).appendChild(cv); const g = cv.getContext('2d');
    const ox = (origin ? origin[0] : rect.width * 0.1) * d, oy = ((origin ? origin[1] : rect.height * 0.5) - (top - rect.top)) * d;
    const cell = cellPx * d, maxD = Math.hypot(Math.max(ox, cv.width - ox), Math.max(Math.abs(oy), cv.height - oy)), band = bandPx * d; const col = M.color(tone);
    let mid = false;
    return M.tween(dur, (k) => {
      g.clearRect(0, 0, cv.width, cv.height); g.fillStyle = col;
      const phase = k < 0.5 ? k * 2 : (k - 0.5) * 2; const front = phase * (maxD + band);
      if (k >= 0.5 && !mid) { mid = true; onMid && onMid(); }
      for (let y = cell / 2; y < cv.height; y += cell) for (let x = cell / 2; x < cv.width; x += cell) {
        const dist = Math.hypot(x - ox, y - oy); let s = Math.max(0, Math.min(1, (front - dist) / band));
        if (k >= 0.5) s = 1 - s; if (s < 0.04) continue;
        g.beginPath(); g.arc(x, y, s * cell * 0.72, 0, 6.2832); g.fill();
      }
    }, (t) => t).then(() => cv.remove());
  };

  /* ---------- Transition de page : révélation halftone (la trame couleur fond se résorbe en diagonale) ---------- */
  M.reveal = (el, dur = 420) => {
    if (M.reduced) return Promise.resolve();
    const d = dprOf(), rect = el.getBoundingClientRect(); const top = Math.max(0, rect.top), bottom = Math.min(innerHeight, rect.bottom); if (bottom <= top || rect.width < 2) return Promise.resolve();
    const cv = document.createElement('canvas'); cv.className = 'fx-overlay'; cv.style.cssText = `position:fixed;left:${rect.left}px;top:${top}px;width:${rect.width}px;height:${bottom - top}px;inset:auto;border-radius:0;z-index:30`;
    cv.width = Math.round(rect.width * d); cv.height = Math.round((bottom - top) * d); document.body.appendChild(cv); const g = cv.getContext('2d');
    const cell = 9 * d, band = 240 * d, span = cv.width + cv.height * 0.8; const col = el.dataset.revealTone ? M.color(el.dataset.revealTone) : T['--bg'];
    return M.tween(dur, (k) => {
      g.clearRect(0, 0, cv.width, cv.height); g.fillStyle = col; const front = k * (span + band);
      for (let y = cell / 2; y < cv.height + cell; y += cell) for (let x = cell / 2; x < cv.width + cell; x += cell) {
        const s = 1 - Math.max(0, Math.min(1, (front - (x + y * 0.8)) / band)); if (s < 0.04) continue;
        g.beginPath(); g.arc(x, y, s * cell * 0.74, 0, 6.2832); g.fill();
      }
    }, (t) => t).then(() => cv.remove());
  };

  /* ---------- Pending : trame halftone qui ondule tant qu'un contenu charge (s'arrête hors écran / une fois résolu) ---------- */
  class Pending {
    constructor(el) {
      this.el = el; el._comp = this; el.classList.add('pending'); el.dataset.dots = 'comp';
      if (el.dataset.label) { const l = document.createElement('span'); l.className = 'pending-l'; l.textContent = el.dataset.label; el.appendChild(l); }
      this.cv = document.createElement('canvas'); el.prepend(this.cv); this.g = this.cv.getContext('2d');
      this.measure(); this.draw(); M.registry.add(this); io.observe(el); this.wake();
    }
    measure() { const d = dprOf(); this.d = d; const w = this.el.clientWidth || 200, h = this.el.clientHeight || 80; this.cv.style.width = w + 'px'; this.cv.style.height = h + 'px'; this.cv.width = Math.round(w * d); this.cv.height = Math.round(h * d); }
    wake() { if (this.loop || M.reduced) return; this.loop = M.add((t) => { if (!this.el.isConnected || visible.get(this.el) === false) { this.loop = null; return false; } this.t = t; this.draw(); }); }
    draw() {
      const { g, d } = this; const W = this.cv.width, H = this.cv.height; g.clearRect(0, 0, W, H);
      const cell = 10 * d, t = (this.t || 0) / 1000, base = T['--line-strong'], hot = T['--text-3'];
      for (let y = cell / 2, row = 0; y < H; y += cell, row++) for (let x = (row & 1 ? cell : cell / 2); x < W; x += cell) {
        const u = (x + y * 0.7) / (cell * 9); const f = hf(this.el, x / d, y / d); const w = Math.max(Math.pow(Math.sin(u - t * 2.6) * 0.5 + 0.5, 4), f);
        g.fillStyle = w > 0.55 ? hot : base; g.globalAlpha = 0.45 + 0.55 * w;
        g.beginPath(); g.arc(x, y, cell * (0.09 + 0.27 * w + 0.12 * f), 0, 6.2832); g.fill();
      }
      g.globalAlpha = 1;
    }
  }

  /* ---------- Survol des points : une loupe halftone suit le curseur sur TOUT élément à points
     (barres, places, slide, chargement, graphiques, pochettes). Une boucle ne tourne que pendant le mouvement
     et le fondu d'entrée/sortie, puis s'arrête. ---------- */
  function hf(el, x, y) {
    const h = el._hov; if (!h || h.s <= 0.001) return 0;
    const R = h.R, dd = Math.hypot(x - h.x, y - h.y); if (dd >= R) return 0;
    const t = 1 - dd / R; return h.s * t * t * (3 - 2 * t);
  }
  M.hf = hf;
  const HOV = { cur: null };
  function hovKind(el) { return el.dataset.dots; }
  function hovRender(el) {
    const k = hovKind(el);
    if (k === 'comp') { el._comp && el._comp.draw(); return; }
    if (k === 'cover') return coverLens(el);
    if (k === 'chart' && el._hov) return chartLens(el);
  }
  function overlay(el, h) {
    if (h.cv && h.cv.isConnected) return h.cv;
    const d = dprOf(), r = el.getBoundingClientRect(); const cv = document.createElement('canvas'); cv.className = 'fx-overlay hov';
    cv.width = Math.round(r.width * d); cv.height = Math.round(r.height * d); el.appendChild(cv); h.cv = cv; h.d = d; return cv;
  }
  /* Pochette : pas de calque — la pochette re-trame elle-même la zone sous le curseur (loupe fisheye, cf. covers.js). */
  function coverLens(el) {
    const cv = el.querySelector('canvas[data-painted]'); if (!cv || !C.cover) return;
    const h = el._hov; C.cover.lens(cv, h ? h.x : 0, h ? h.y : 0, h ? h.R : 0, h ? h.s : 0);
  }
  function chartLens(el) {
    const h = el._hov; const cv = overlay(el, h); const g = cv.getContext('2d'); const d = h.d; g.clearRect(0, 0, cv.width, cv.height); if (h.s <= 0.01) return;
    const vals = el.dataset.vals.split(',').map(Number), max = +el.dataset.max; const W = cv.width, Hh = cv.height, n = vals.length;
    const px = (i) => (i / (n - 1)) * W, py = (v) => Hh - (8 / 140) * Hh - (Math.min(max, v) / max) * Hh * (120 / 140);
    const area = new Path2D(); vals.forEach((v, i) => (i ? area.lineTo(px(i), py(v)) : area.moveTo(px(i), py(v)))); area.lineTo(W, Hh); area.lineTo(0, Hh); area.closePath();
    const cell = 5 * d, ink = T['--text'];
    g.fillStyle = ink;
    for (let y = cell / 2; y < Hh; y += cell) for (let x = cell / 2; x < W; x += cell) {
      const f = hf(el, x / d, y / d); if (f < 0.03 || !g.isPointInPath(area, x, y)) continue;
      g.globalAlpha = 0.25 + 0.75 * f; g.beginPath(); g.arc(x, y, (0.7 + 1.9 * f) * d, 0, 6.2832); g.fill();
    }
    /* repère + valeur du point le plus proche */
    const i = Math.max(0, Math.min(n - 1, Math.round((h.x * d / W) * (n - 1)))); const X = px(i), Y = py(vals[i]);
    g.globalAlpha = h.s; g.strokeStyle = T['--line-strong']; g.lineWidth = d; g.setLineDash([2 * d, 3 * d]); g.beginPath(); g.moveTo(X, 0); g.lineTo(X, Hh); g.stroke(); g.setLineDash([]);
    g.fillStyle = M.color('signal'); g.beginPath(); g.arc(X, Y, 3.5 * d, 0, 6.2832); g.fill();
    const kind = el.dataset.kind, v = vals[i];
    const txt = `${kind === 'cpu' ? Math.round(v * 100) + ' %' : kind === 'tps' ? v.toFixed(1).replace('.', ',') + ' TPS' : v + ' joueurs'} · −${Math.round(((n - 1 - i) * 20) / 60 * 10) / 10} h`.replace('.', ',');
    g.font = `500 ${11 * d}px "JetBrains Mono", monospace`; const tw = g.measureText(txt).width + 14 * d; let lx = X + 10 * d; if (lx + tw > W) lx = X - 10 * d - tw; const ly = Math.max(4 * d, Y - 28 * d);
    g.fillStyle = T['--surface']; g.strokeStyle = T['--line-strong']; g.beginPath(); g.roundRect ? g.roundRect(lx, ly, tw, 20 * d, 6 * d) : g.rect(lx, ly, tw, 20 * d); g.fill(); g.stroke();
    g.fillStyle = T['--text']; g.textBaseline = 'middle'; g.fillText(txt, lx + 7 * d, ly + 10 * d); g.globalAlpha = 1;
  }
  function pump(el) {
    const h = el._hov; if (h.loop) return;
    h.loop = M.add(() => {
      if (!el.isConnected) { h.loop = null; return false; }
      const diff = h.target - h.s; h.s = Math.abs(diff) < 0.02 ? h.target : h.s + diff * (M.reduced ? 1 : 0.22);
      hovRender(el);
      if (h.s === h.target && !h.dirty) { h.loop = null; if (h.s === 0) { h.cv && h.cv.remove(); h.cv = null; h.src = null; el._hov = null; hovRender(el); } return false; }
      h.dirty = false;
    });
  }
  function hovEnter(el) { const r = el.getBoundingClientRect(); el._hov = el._hov || { s: 0, x: 0, y: 0 }; const h = el._hov; h.target = 1; h.R = hovKind(el) === 'cover' ? Math.max(40, Math.min(84, Math.min(r.width, r.height) * 0.36)) : hovKind(el) === 'chart' ? 64 : Math.max(26, Math.min(56, r.height * 1.6)); }
  function hovLeave(el) { if (el._hov) { el._hov.target = 0; pump(el); } }
  document.addEventListener('pointermove', (e) => {
    let el = e.target.closest ? e.target.closest('[data-dots]') : null;
    if (!el && e.target.closest) {
      const via = e.target.closest('.srv-link, .range-led');
      if (via) el = via.matches('.range-led') ? via.querySelector('[data-dots]') : (via.closest('.srv') || via).querySelector('[data-dots="cover"]');
    }
    if (el !== HOV.cur) { if (HOV.cur) hovLeave(HOV.cur); HOV.cur = el; if (el) hovEnter(el); }
    if (!el) return; const r = el.getBoundingClientRect(); const h = el._hov; h.x = e.clientX - r.left; h.y = e.clientY - r.top; h.dirty = true; pump(el);
  }, { passive: true });
  document.addEventListener('pointerout', (e) => { if (!e.relatedTarget && HOV.cur) { hovLeave(HOV.cur); HOV.cur = null; } });

  /* ---------- Sélecteurs (.seg) : la pastille sélectionnée se dissout en trame halftone, file vers le bouton cliqué
     (bord avant rapide, bord arrière en retard, milieu qui s'éclaircit), puis se recompose. Survol : une pastille
     de points suit le bouton survolé et grossit autour du curseur. Boucle rAF uniquement pendant le mouvement. ---------- */
  const SEGB = ':scope > button, :scope > a';
  /* Hôtes pris en charge : sélecteurs (.seg) et navigation latérale (#side, éléments .nav-item). */
  const HOSTS = '.seg, #side';
  const itemOf = (t, host) => { const b = host.matches('.seg') ? t.closest('.seg > button, .seg > a') : t.closest('#side > .nav-item'); return b && b.parentElement === host ? b : null; };
  /* rectangle relatif au contenu de l'hôte (bordure et défilement compris) */
  const segRect = (b, seg) => { const r = b.getBoundingClientRect(), s = seg.getBoundingClientRect(), ox = s.left + seg.clientLeft - seg.scrollLeft, oy = s.top + seg.clientTop - seg.scrollTop; return { x0: r.left - ox, y0: r.top - oy, x1: r.right - ox, y1: r.bottom - oy }; };
  const sstep = (a, b, x) => { const t = Math.max(0, Math.min(1, (x - a) / (b - a))); return t * t * (3 - 2 * t); };
  function sdPill(x, y, r) {
    const rad = Math.min(7, (r.y1 - r.y0) / 2), cx = (r.x0 + r.x1) / 2, cy = (r.y0 + r.y1) / 2;
    const qx = Math.abs(x - cx) - ((r.x1 - r.x0) / 2 - rad), qy = Math.abs(y - cy) - ((r.y1 - r.y0) / 2 - rad);
    return Math.hypot(Math.max(qx, 0), Math.max(qy, 0)) + Math.min(Math.max(qx, qy), 0) - rad;
  }
  function segState(seg) {
    let st = seg._seg; if (st && st.cv.isConnected) return st;
    const d = dprOf(), w = Math.max(seg.clientWidth, seg.scrollWidth), h = Math.max(seg.clientHeight, seg.scrollHeight); const cv = document.createElement('canvas'); cv.className = 'seg-fx';
    cv.width = Math.round(w * d); cv.height = Math.round(h * d); cv.style.width = w + 'px'; cv.style.height = h + 'px'; seg.prepend(cv);
    st = seg._seg = { cv, g: cv.getContext('2d'), d, w, h, hov: { s: 0, target: 0, r: null, tr: null, x: -99, y: -99 }, mv: null, loop: null, dirty: false };
    return st;
  }
  function segDraw(seg, st, now) {
    const { g, d, hov } = st; g.clearRect(0, 0, st.cv.width, st.cv.height); const cell = 4, ink = T['--text-3'];
    const dots = (r, fn) => {
      for (let y = cell / 2; y < st.h; y += cell) { if (y < r.y0 - 2 || y > r.y1 + 2) continue;
        for (let x = cell / 2; x < st.w; x += cell) { if (x < r.x0 - 2 || x > r.x1 + 2) continue;
          const sd = sdPill(x, y, r); if (sd > 0.6) continue; const dens = Math.max(0, Math.min(1, 0.3 - sd / 4));
          const o = fn(x, y, dens); if (!o || o[0] < 0.15) continue; g.globalAlpha = o[1]; g.beginPath(); g.arc(x * d, y * d, o[0] * d, 0, 6.2832); g.fill(); } }
    };
    const pill = (r, a) => { if (a < 0.01) return; const rad = Math.min(7, (r.y1 - r.y0) / 2); g.globalAlpha = a; g.fillStyle = st.mv.col; g.strokeStyle = st.mv.line; g.lineWidth = d; g.beginPath(); g.roundRect ? g.roundRect(r.x0 * d, r.y0 * d, (r.x1 - r.x0) * d, (r.y1 - r.y0) * d, rad * d) : g.rect(r.x0 * d, r.y0 * d, (r.x1 - r.x0) * d, (r.y1 - r.y0) * d); g.fill(); g.stroke(); };
    if (hov.s > 0.01 && hov.r) {
      g.fillStyle = ink;
      dots(hov.r, (x, y, dens) => { const dd = Math.hypot(x - hov.x, y - hov.y), t = Math.max(0, 1 - dd / 26), f = t * t * (3 - 2 * t);
        return [cell * (0.17 + 0.25 * f) * (0.55 + 0.45 * dens), hov.s * (0.32 + 0.55 * f)]; });
    }
    const mv = st.mv;
    if (mv) {
      /* progression accumulée avec un pas plafonné : une image longue (re-rendu de la vue) met l'animation en pause
         au lieu de la faire sauter */
      /* départ « au calme » : on attend une image régulière (ou 120 ms) pour que le coût du re-rendu ne tombe pas en plein mouvement */
      if (mv.last != null && now > mv.last) {
        const dt = now - mv.last; mv.waited = (mv.waited || 0) + dt; mv.calm = dt < 24 ? (mv.calm || 0) + 1 : 0;
        if (mv.go || mv.calm >= 1 || mv.waited > 120) { mv.go = true; mv.p = Math.min(1, mv.p + Math.min(dt, 20) / mv.dur); }
      }
      mv.last = now; const k = mv.p, lead = 1 - Math.pow(1 - k, 4), trail = k * k * (3 - 2 * k);
      /* axe du déplacement : horizontal (sélecteurs) ou vertical (navigation) */
      const vert = Math.abs(mv.to.y0 - mv.from.y0) > Math.abs(mv.to.x0 - mv.from.x0), A = vert ? ['y0', 'y1', 'x0', 'x1'] : ['x0', 'x1', 'y0', 'y1'];
      const fwd = mv.to[A[0]] >= mv.from[A[0]];
      const L = (a, b, e) => a + (b - a) * e, r = {};
      r[A[0]] = L(mv.from[A[0]], mv.to[A[0]], fwd ? trail : lead); r[A[1]] = L(mv.from[A[1]], mv.to[A[1]], fwd ? lead : trail);
      r[A[2]] = L(mv.from[A[2]], mv.to[A[2]], k); r[A[3]] = L(mv.from[A[3]], mv.to[A[3]], k);
      pill(mv.from, 1 - sstep(0, 0.28, k)); pill(mv.to, sstep(0.72, 1, k));
      const vis = sstep(0, 0.14, k) * (1 - sstep(0.8, 1, k)), thin = Math.sin(Math.PI * k), mid = (r[A[0]] + r[A[1]]) / 2, half = Math.max(1, (r[A[1]] - r[A[0]]) / 2);
      g.fillStyle = ink;
      dots(r, (x, y, dens) => { const c = 1 - Math.abs((vert ? y : x) - mid) / half; const m = dens * (1 - 0.6 * thin * c * c);
        return [cell * 0.46 * Math.sqrt(m), vis * (0.35 + 0.45 * m)]; });
      if (k >= 1) { st.mv = null; seg.classList.remove('seg-moving'); }
    }
    g.globalAlpha = 1;
  }
  function segPump(seg) {
    const st = segState(seg); st.dirty = true; if (st.loop) return;
    st.loop = M.add((now) => {
      if (!seg.isConnected) { st.loop = null; return false; }
      const h = st.hov; h.s += (h.target - h.s) * 0.25; if (Math.abs(h.target - h.s) < 0.01) h.s = h.target;
      let moving = false;
      if (h.tr) { if (!h.r) h.r = { ...h.tr }; for (const k of ['x0', 'y0', 'x1', 'y1']) { const dv = h.tr[k] - h.r[k]; if (Math.abs(dv) > 0.3) { h.r[k] += dv * 0.3; moving = true; } else h.r[k] = h.tr[k]; } }
      segDraw(seg, st, now);
      if (!moving && !st.mv && !st.dirty && h.s === h.target) { st.loop = null; if (h.s === 0) { st.cv.remove(); seg._seg = null; } return false; }
      st.dirty = false;
    });
  }
  document.addEventListener('pointermove', (e) => {
    if (M.reduced || !e.target.closest) return; const seg = e.target.closest(HOSTS); const prev = M._segHov;
    if (prev && prev !== seg && prev._seg) { prev._seg.hov.target = 0; segPump(prev); }
    M._segHov = seg; if (!seg) return;
    const b = itemOf(e.target, seg); if (!b && !seg._seg) return; const st = segState(seg); const s = seg.getBoundingClientRect();
    st.hov.x = e.clientX - s.left - seg.clientLeft + seg.scrollLeft; st.hov.y = e.clientY - s.top - seg.clientTop + seg.scrollTop;
    if (b) { st.hov.tr = segRect(b, seg); st.hov.target = 1; } else st.hov.target = 0;
    segPump(seg);
  }, { passive: true });
  document.addEventListener('pointerout', (e) => { if (!e.relatedTarget && M._segHov && M._segHov._seg) { M._segHov._seg.hov.target = 0; segPump(M._segHov); M._segHov = null; } });
  /* Capture : on relève l'état AVANT le gestionnaire de l'app ; window (fin de la propagation) : on démarre APRÈS
     son re-rendu, dans la même tâche — aucune image ne s'affiche entre les deux. */
  let segPending = null;
  document.addEventListener('click', (e) => {
    segPending = null;
    const b = e.target.closest && e.target.closest('.seg > button, .seg > a'); if (!b) return;
    const seg = b.parentElement, old = seg.querySelector(':scope > .on'); if (!old || old === b) return;
    const sr = seg.getBoundingClientRect(), from = segRect(old, seg), idx = [...seg.querySelectorAll(SEGB)].indexOf(b);
    const cs = getComputedStyle(old), col = cs.backgroundColor, line = getComputedStyle(document.documentElement).getPropertyValue('--line').trim() || 'transparent';
    segPending = () => {
      /* La vue a pu être re-rendue : on retrouve le sélecteur à la même place. */
      const s2 = seg.isConnected ? seg : [...document.querySelectorAll('.seg')].find((x) => { const r = x.getBoundingClientRect(); return Math.abs(r.left - sr.left) < 2 && Math.abs(r.top - sr.top) < 2 && x.querySelectorAll(SEGB).length === seg.querySelectorAll(SEGB).length; });
      if (!s2) return; const nb = s2.querySelectorAll(SEGB)[idx]; if (!nb) return;
      if (!nb.classList.contains('on')) { if (nb.dataset.act) return; s2.querySelectorAll(SEGB).forEach((x) => x.classList.toggle('on', x === nb)); }
      if (M.reduced) return;
      const st = segState(s2); st.mv = { from, to: segRect(nb, s2), p: 0, last: null, dur: 280, col, line }; s2.classList.add('seg-moving');
      if (M._segHov === seg) M._segHov = s2;
      if (s2 !== seg && seg._seg) { st.hov = { ...seg._seg.hov }; }
      st.hov.target = 0; st.hov.s = 0; /* la pastille de survol cède la place au déplacement */
      segDraw(s2, st, 0); st.mv.last = null; /* première image dessinée tout de suite : l'ancienne pastille reste en place */
      segPump(s2);
    };
  }, true);
  window.addEventListener('click', () => { const f = segPending; segPending = null; f && f(); });

  /* Navigation latérale : renderSide passe son re-rendu ici. On relève la pastille active avant, on garde le calque
     de points (il survit au innerHTML), puis la pastille file vers la nouvelle entrée — quelle que soit la cause
     de la navigation (clic, carte, palette, lien). */
  M.navMorph = (host, sel, rerender) => {
    const old = host.querySelector(sel), from = old && segRect(old, host);
    const col = old && getComputedStyle(old).backgroundColor, line = getComputedStyle(document.documentElement).getPropertyValue('--line').trim() || 'transparent';
    const keep = host._seg && host._seg.cv;
    rerender();
    if (keep) host.prepend(keep);
    const nb = host.querySelector(sel); if (!from || !nb || M.reduced) return;
    const to = segRect(nb, host); if (Math.abs(to.y0 - from.y0) < 1 && Math.abs(to.x0 - from.x0) < 1) return;
    const st = segState(host); st.mv = { from, to, p: 0, last: null, dur: 320, col, line }; host.classList.add('seg-moving');
    st.hov.s = 0; st.hov.target = 0;
    segDraw(host, st, 0); st.mv.last = null; segPump(host);
  };

  M.hydrate = (root) => {
    root.querySelectorAll('[data-c="dotbar"]').forEach((el) => el._comp || new DotBar(el));
    root.querySelectorAll('[data-c="led"]').forEach((el) => el._comp || new LedText(el));
    root.querySelectorAll('[data-c="gauge"]').forEach((el) => el._comp || new Gauge(el));
    root.querySelectorAll('[data-c="slide"]').forEach((el) => el._comp || new Slide(el));
    root.querySelectorAll('[data-c="pending"]').forEach((el) => el._comp || new Pending(el));
  };
  M.remeasure = () => M.registry.forEach((c) => { if (!c.el.isConnected) return M.registry.delete(c); c.measure && c.measure(); c.draw(); });
  C.M = M;
})(window.C);
