/* Moteur de mouvement (repris de la maquette validée) : UNE boucle rAF partagée, qui s'arrête dès qu'il
   n'y a plus rien à animer — 0 % CPU au repos. prefers-reduced-motion est respecté partout. */

type Task = (t: number) => boolean | void;

const mq = matchMedia('(prefers-reduced-motion: reduce)');
const tasks = new Set<Task>();
let raf = 0;
const listeners = new Set<(n: number) => void>();

export const reduced = () => mq.matches || document.documentElement.dataset.motion === 'off';

function tick(t: number) {
  for (const fn of [...tasks]) {
    let keep = false;
    try { keep = fn(t) !== false; } catch (e) { console.error(e); }
    if (!keep) tasks.delete(fn);
  }
  raf = tasks.size ? requestAnimationFrame(tick) : 0;
  if (!raf) listeners.forEach((f) => f(0));
}

/** Ajoute une tâche à la boucle ; elle tourne tant qu'elle ne renvoie pas false. Renvoie de quoi l'arrêter. */
export function addTask(fn: Task): () => void {
  tasks.add(fn);
  if (!raf) { raf = requestAnimationFrame(tick); listeners.forEach((f) => f(tasks.size)); }
  return () => { tasks.delete(fn); };
}
export const onEngine = (f: (n: number) => void) => { listeners.add(f); return () => listeners.delete(f); };
export const activeTasks = () => tasks.size;

export const ease = {
  out: (t: number) => 1 - Math.pow(1 - t, 3),
  inOut: (t: number) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2),
  linear: (t: number) => t,
};

export function tween(dur: number, onUpdate: (k: number) => void, e: (t: number) => number = ease.out): Promise<void> {
  return new Promise((res) => {
    if (reduced()) { onUpdate(1); return res(); }
    let t0 = 0;
    addTask((t) => {
      if (!t0) t0 = t;
      const p = Math.min(1, (t - t0) / dur);
      onUpdate(e(p));
      if (p >= 1) { res(); return false; }
    });
  });
}

/** Ressort amorti intégré à pas fixe. */
export function spring(from: number, to: number, onUpdate: (x: number) => void, k = 380, c = 32): () => void {
  if (reduced()) { onUpdate(to); return () => undefined; }
  let x = from, v = 0, last = 0;
  return addTask((t) => {
    const dt = last ? Math.min(0.032, (t - last) / 1000) : 0.016;
    last = t;
    for (let i = 0; i < 4; i++) { const a = -k * (x - to) - c * v; v += (a * dt) / 4; x += (v * dt) / 4; }
    onUpdate(x);
    if (Math.abs(v) < 0.02 && Math.abs(x - to) < 0.05) { onUpdate(to); return false; }
  });
}

// ---- couleurs : lues dans les tokens CSS, relues au changement de thème ----

export type Tone = 'led' | 'ok' | 'warn' | 'err' | 'sleep' | 'ink' | 'signal' | 'bg' | 'line';
const VARS = ['--led-on', '--led-off', '--led-hot', '--ok', '--warn', '--err', '--sleep', '--text', '--text-3', '--bg', '--surface', '--signal', '--line-strong', '--line'] as const;
export const T: Record<string, string> = {};
const TONE: Record<Tone, string> = { led: '--led-on', ok: '--ok', warn: '--warn', err: '--err', sleep: '--sleep', ink: '--text', signal: '--signal', bg: '--bg', line: '--line-strong' };

export interface Comp { el: HTMLElement; draw(): void; measure?(): void; wake?(): void }
export const registry = new Set<Comp>();

function readTheme() {
  const cs = getComputedStyle(document.documentElement);
  VARS.forEach((v) => { T[v] = cs.getPropertyValue(v).trim(); });
}
export function refreshTheme() {
  readTheme();
  registry.forEach((c) => (c.el.isConnected ? c.draw() : registry.delete(c)));
}
export const color = (tone: string) => {
  if (!T['--text']) readTheme();
  return T[TONE[tone as Tone] ?? '--led-on'] || '#f60';
};
export const tok = (v: (typeof VARS)[number]) => { if (!T['--text']) readTheme(); return T[v] ?? ''; };

export const dprOf = () => Math.min(2, window.devicePixelRatio || 1);

export function remeasure() {
  registry.forEach((c) => {
    if (!c.el.isConnected) { registry.delete(c); return; }
    c.measure?.();
    c.draw();
  });
}

// ---- visibilité : les animations continues s'arrêtent hors écran ----

const visible = new WeakMap<Element, boolean>();
const comps = new WeakMap<Element, Comp>();
export const isVisible = (el: Element) => visible.get(el) !== false;
const io = new IntersectionObserver((es) => es.forEach((e) => {
  visible.set(e.target, e.isIntersecting);
  const c = comps.get(e.target);
  if (c && e.isIntersecting) c.wake?.();
}));
// une tuile peut changer de largeur sans la fenêtre : menu replié, mesure qui arrive…
const ro = new ResizeObserver((es) => es.forEach((e) => { const c = comps.get(e.target); c?.measure?.(); c?.draw(); }));
export function observe(el: HTMLElement, c: Comp) { comps.set(el, c); io.observe(el); ro.observe(el); }
export function unobserve(el: HTMLElement) { io.unobserve(el); ro.unobserve(el); comps.delete(el); }

// ---- survol des points : une loupe halftone suit le curseur sur tout élément [data-dots] ----

type Hov = { s: number; target: number; x: number; y: number; R: number; dirty?: boolean; loop?: (() => void) | null };
const hovs = new WeakMap<Element, Hov>();
/** Renderers par élément : composant (redessin) ou pochette (loupe). */
const hovRender = new WeakMap<Element, () => void>();
export function setHoverRenderer(el: Element, fn: () => void) { hovRender.set(el, fn); }

/** Intensité du survol (0..1) au point (x, y) en px CSS dans el. */
export function hf(el: Element, x: number, y: number): number {
  const h = hovs.get(el);
  if (!h || h.s <= 0.001) return 0;
  const dd = Math.hypot(x - h.x, y - h.y);
  if (dd >= h.R) return 0;
  const t = 1 - dd / h.R;
  return h.s * t * t * (3 - 2 * t);
}
export const hovOf = (el: Element) => hovs.get(el);

function render(el: Element) { const f = hovRender.get(el) ?? comps.get(el)?.draw.bind(comps.get(el)); f?.(); }

function pump(el: Element) {
  const h = hovs.get(el);
  if (!h || h.loop) return;
  h.loop = addTask(() => {
    if (!el.isConnected) { h.loop = null; return false; }
    const diff = h.target - h.s;
    h.s = Math.abs(diff) < 0.02 ? h.target : h.s + diff * (reduced() ? 1 : 0.22);
    render(el);
    if (h.s === h.target && !h.dirty) {
      h.loop = null;
      if (h.s === 0) { hovs.delete(el); render(el); }
      return false;
    }
    h.dirty = false;
  });
}
function enter(el: HTMLElement) {
  const r = el.getBoundingClientRect();
  const h = hovs.get(el) ?? { s: 0, target: 0, x: 0, y: 0, R: 40 };
  hovs.set(el, h);
  h.target = 1;
  h.R = el.dataset.dots === 'cover' ? Math.max(40, Math.min(84, Math.min(r.width, r.height) * 0.36)) : Math.max(26, Math.min(56, r.height * 1.6));
}
function leave(el: Element) { const h = hovs.get(el); if (h) { h.target = 0; pump(el); } }

let cur: HTMLElement | null = null;
document.addEventListener('pointermove', (e) => {
  const tg = e.target as Element | null;
  let el = (tg?.closest?.('[data-dots]') as HTMLElement | null) ?? null;
  if (!el && tg?.closest) { // carte de serveur : le survol du lien anime la pochette
    const via = tg.closest('.srv-link');
    if (via) el = (via.closest('.srv') ?? via).querySelector<HTMLElement>('[data-dots="cover"]');
  }
  if (el !== cur) { if (cur) leave(cur); cur = el; if (el) enter(el); }
  if (!el || reduced()) return;
  const r = el.getBoundingClientRect();
  const h = hovs.get(el)!;
  h.x = e.clientX - r.left; h.y = e.clientY - r.top; h.dirty = true;
  pump(el);
}, { passive: true });
document.addEventListener('pointerout', (e) => { if (!e.relatedTarget && cur) { leave(cur); cur = null; } });

// ---- sélecteurs (.seg) et navigation latérale : la pastille se dissout en trame et file vers sa cible ----

type Rect = { x0: number; y0: number; x1: number; y1: number };
type Move = { from: Rect; to: Rect; p: number; last: number | null; dur: number; col: string; line: string; waited?: number; calm?: number; go?: boolean };
type SegSt = { cv: HTMLCanvasElement; g: CanvasRenderingContext2D; d: number; w: number; h: number; hov: { s: number; target: number; r: Rect | null; tr: Rect | null; x: number; y: number }; mv: Move | null; loop: (() => void) | null; dirty: boolean };
const segs = new WeakMap<Element, SegSt>();
const HOSTS = '.seg, #side';

function itemOf(t: Element, host: Element) {
  const b = host.matches('.seg') ? t.closest('.seg > button, .seg > a') : t.closest('#side > .nav-item');
  return b && b.parentElement === host ? (b as HTMLElement) : null;
}
export function segRect(b: Element, seg: HTMLElement): Rect {
  const r = b.getBoundingClientRect(), s = seg.getBoundingClientRect();
  const ox = s.left + seg.clientLeft - seg.scrollLeft, oy = s.top + seg.clientTop - seg.scrollTop;
  return { x0: r.left - ox, y0: r.top - oy, x1: r.right - ox, y1: r.bottom - oy };
}
const sstep = (a: number, b: number, x: number) => { const t = Math.max(0, Math.min(1, (x - a) / (b - a))); return t * t * (3 - 2 * t); };
function sdPill(x: number, y: number, r: Rect) {
  const rad = Math.min(7, (r.y1 - r.y0) / 2), cx = (r.x0 + r.x1) / 2, cy = (r.y0 + r.y1) / 2;
  const qx = Math.abs(x - cx) - ((r.x1 - r.x0) / 2 - rad), qy = Math.abs(y - cy) - ((r.y1 - r.y0) / 2 - rad);
  return Math.hypot(Math.max(qx, 0), Math.max(qy, 0)) + Math.min(Math.max(qx, qy), 0) - rad;
}
function segState(seg: HTMLElement): SegSt {
  let st = segs.get(seg);
  if (st && st.cv.isConnected) return st;
  const d = dprOf(), w = Math.max(seg.clientWidth, seg.scrollWidth), h = Math.max(seg.clientHeight, seg.scrollHeight);
  const cv = document.createElement('canvas');
  cv.className = 'seg-fx'; cv.setAttribute('aria-hidden', 'true');
  cv.width = Math.round(w * d); cv.height = Math.round(h * d); cv.style.width = w + 'px'; cv.style.height = h + 'px';
  seg.prepend(cv);
  st = { cv, g: cv.getContext('2d')!, d, w, h, hov: { s: 0, target: 0, r: null, tr: null, x: -99, y: -99 }, mv: null, loop: null, dirty: false };
  segs.set(seg, st);
  return st;
}
function segDraw(seg: HTMLElement, st: SegSt, now: number) {
  const { g, d, hov } = st;
  g.clearRect(0, 0, st.cv.width, st.cv.height);
  const cell = 4, ink = tok('--text-3');
  const dots = (r: Rect, fn: (x: number, y: number, dens: number) => [number, number] | null) => {
    for (let y = cell / 2; y < st.h; y += cell) {
      if (y < r.y0 - 2 || y > r.y1 + 2) continue;
      for (let x = cell / 2; x < st.w; x += cell) {
        if (x < r.x0 - 2 || x > r.x1 + 2) continue;
        const sd = sdPill(x, y, r);
        if (sd > 0.6) continue;
        const o = fn(x, y, Math.max(0, Math.min(1, 0.3 - sd / 4)));
        if (!o || o[0] < 0.15) continue;
        g.globalAlpha = o[1]; g.beginPath(); g.arc(x * d, y * d, o[0] * d, 0, 6.2832); g.fill();
      }
    }
  };
  const pill = (r: Rect, a: number, mv: Move) => {
    if (a < 0.01) return;
    const rad = Math.min(7, (r.y1 - r.y0) / 2);
    g.globalAlpha = a; g.fillStyle = mv.col; g.strokeStyle = mv.line; g.lineWidth = d;
    g.beginPath(); g.roundRect(r.x0 * d, r.y0 * d, (r.x1 - r.x0) * d, (r.y1 - r.y0) * d, rad * d); g.fill(); g.stroke();
  };
  if (hov.s > 0.01 && hov.r) {
    g.fillStyle = ink;
    dots(hov.r, (x, y, dens) => {
      const dd = Math.hypot(x - hov.x, y - hov.y), t = Math.max(0, 1 - dd / 26), f = t * t * (3 - 2 * t);
      return [cell * (0.17 + 0.25 * f) * (0.55 + 0.45 * dens), hov.s * (0.32 + 0.55 * f)];
    });
  }
  const mv = st.mv;
  if (mv) {
    // pas plafonné + départ « au calme » : une image longue (re-rendu de la vue) met l'animation en pause au lieu de la faire sauter
    if (mv.last != null && now > mv.last) {
      const dt = now - mv.last;
      mv.waited = (mv.waited ?? 0) + dt;
      mv.calm = dt < 24 ? (mv.calm ?? 0) + 1 : 0;
      if (mv.go || mv.calm >= 1 || mv.waited > 120) { mv.go = true; mv.p = Math.min(1, mv.p + Math.min(dt, 20) / mv.dur); }
    }
    mv.last = now;
    const k = mv.p, lead = 1 - Math.pow(1 - k, 4), trail = k * k * (3 - 2 * k);
    const vert = Math.abs(mv.to.y0 - mv.from.y0) > Math.abs(mv.to.x0 - mv.from.x0);
    const A = (vert ? ['y0', 'y1', 'x0', 'x1'] : ['x0', 'x1', 'y0', 'y1']) as (keyof Rect)[];
    const [a0, a1, a2, a3] = A as [keyof Rect, keyof Rect, keyof Rect, keyof Rect];
    const fwd = mv.to[a0] >= mv.from[a0];
    const L = (a: number, b: number, e: number) => a + (b - a) * e;
    const r = {} as Rect;
    r[a0] = L(mv.from[a0], mv.to[a0], fwd ? trail : lead); r[a1] = L(mv.from[a1], mv.to[a1], fwd ? lead : trail);
    r[a2] = L(mv.from[a2], mv.to[a2], k); r[a3] = L(mv.from[a3], mv.to[a3], k);
    pill(mv.from, 1 - sstep(0, 0.28, k), mv); pill(mv.to, sstep(0.72, 1, k), mv);
    const vis = sstep(0, 0.14, k) * (1 - sstep(0.8, 1, k)), thin = Math.sin(Math.PI * k), mid = (r[a0] + r[a1]) / 2, half = Math.max(1, (r[a1] - r[a0]) / 2);
    g.fillStyle = ink;
    dots(r, (x, y, dens) => {
      const c = 1 - Math.abs((vert ? y : x) - mid) / half;
      const m = dens * (1 - 0.6 * thin * c * c);
      return [cell * 0.46 * Math.sqrt(m), vis * (0.35 + 0.45 * m)];
    });
    if (k >= 1) { st.mv = null; seg.classList.remove('seg-moving'); }
  }
  g.globalAlpha = 1;
}
function segPump(seg: HTMLElement) {
  const st = segState(seg);
  st.dirty = true;
  if (st.loop) return;
  st.loop = addTask((now) => {
    if (!seg.isConnected) { st.loop = null; return false; }
    const h = st.hov;
    h.s += (h.target - h.s) * 0.25;
    if (Math.abs(h.target - h.s) < 0.01) h.s = h.target;
    let moving = false;
    if (h.tr) {
      if (!h.r) h.r = { ...h.tr };
      for (const k of ['x0', 'y0', 'x1', 'y1'] as const) {
        const dv = h.tr[k] - h.r[k];
        if (Math.abs(dv) > 0.3) { h.r[k] += dv * 0.3; moving = true; } else h.r[k] = h.tr[k];
      }
    }
    segDraw(seg, st, now);
    if (!moving && !st.mv && !st.dirty && h.s === h.target) {
      st.loop = null;
      if (h.s === 0) { st.cv.remove(); segs.delete(seg); }
      return false;
    }
    st.dirty = false;
  });
}

let segHov: HTMLElement | null = null;
document.addEventListener('pointermove', (e) => {
  const tg = e.target as Element | null;
  if (reduced() || !tg?.closest) return;
  const seg = tg.closest<HTMLElement>(HOSTS);
  const prev = segHov;
  if (prev && prev !== seg && segs.get(prev)) { segs.get(prev)!.hov.target = 0; segPump(prev); }
  segHov = seg;
  if (!seg) return;
  const b = itemOf(tg, seg);
  if (!b && !segs.get(seg)) return;
  const st = segState(seg), s = seg.getBoundingClientRect();
  st.hov.x = e.clientX - s.left - seg.clientLeft + seg.scrollLeft;
  st.hov.y = e.clientY - s.top - seg.clientTop + seg.scrollTop;
  if (b) { st.hov.tr = segRect(b, seg); st.hov.target = 1; } else st.hov.target = 0;
  segPump(seg);
}, { passive: true });
document.addEventListener('pointerout', (e) => {
  if (!e.relatedTarget && segHov && segs.get(segHov)) { segs.get(segHov)!.hov.target = 0; segPump(segHov); segHov = null; }
});

const lineColor = () => getComputedStyle(document.documentElement).getPropertyValue('--line').trim() || 'transparent';

/* Clic sur un .seg : on relève la pastille AVANT le gestionnaire de l'app (capture), puis on anime APRÈS sa mise
   à jour (window, fin de propagation), dans la même tâche : aucune image ne s'affiche entre les deux. */
let segPending: (() => void) | null = null;
document.addEventListener('click', (e) => {
  segPending = null;
  const b = (e.target as Element | null)?.closest?.('.seg > button, .seg > a') as HTMLElement | null;
  if (!b) return;
  const seg = b.parentElement as HTMLElement, old = seg.querySelector(':scope > .on');
  if (!old || old === b) return;
  const from = segRect(old, seg), col = getComputedStyle(old).backgroundColor, line = lineColor();
  segPending = () => {
    if (!seg.isConnected || !b.classList.contains('on') || reduced()) return;
    const st = segState(seg);
    st.mv = { from, to: segRect(b, seg), p: 0, last: null, dur: 280, col, line };
    seg.classList.add('seg-moving');
    st.hov.target = 0; st.hov.s = 0;
    segDraw(seg, st, 0); st.mv.last = null;
    segPump(seg);
  };
}, true);
window.addEventListener('click', () => { const f = segPending; segPending = null; f?.(); });

/** Navigation latérale : la pastille active file de l'ancienne entrée vers la nouvelle. */
export function navMove(host: HTMLElement, from: Rect | null, to: Element | null) {
  if (!from || !to || reduced()) return;
  const r = segRect(to, host);
  if (Math.abs(r.y0 - from.y0) < 1 && Math.abs(r.x0 - from.x0) < 1) return;
  const st = segState(host);
  st.mv = { from, to: r, p: 0, last: null, dur: 320, col: getComputedStyle(to).backgroundColor, line: lineColor() };
  host.classList.add('seg-moving');
  st.hov.s = 0; st.hov.target = 0;
  segDraw(host, st, 0); st.mv.last = null;
  segPump(host);
}

// ---- morphing halftone et révélation de page ----

type HalftoneOpts = { tone?: Tone; origin?: [number, number]; onMid?: () => void; dur?: number; clip?: boolean; cell?: number; band?: number };

/** La zone se dissout en trame depuis origin, bascule à mi-parcours (onMid), puis se recompose. */
export function halftone(el: HTMLElement, { tone = 'signal', origin, onMid, dur = 900, clip = false, cell: cellPx = 9, band: bandPx = 120 }: HalftoneOpts = {}): Promise<void> {
  if (reduced()) { onMid?.(); return Promise.resolve(); }
  const d = dprOf(), rect = el.getBoundingClientRect();
  const cv = document.createElement('canvas');
  cv.className = 'fx-overlay'; cv.setAttribute('aria-hidden', 'true');
  let top = rect.top, h = rect.height;
  if (clip) {
    top = Math.max(0, rect.top); h = Math.max(1, Math.min(innerHeight, rect.bottom) - top);
    Object.assign(cv.style, { position: 'fixed', left: rect.left + 'px', top: top + 'px', width: rect.width + 'px', height: h + 'px', inset: 'auto', borderRadius: '0', zIndex: '30' });
  }
  cv.width = rect.width * d; cv.height = h * d;
  (clip ? document.body : el).appendChild(cv);
  const g = cv.getContext('2d')!;
  const ox = (origin ? origin[0] : rect.width * 0.1) * d, oy = ((origin ? origin[1] : rect.height * 0.5) - (top - rect.top)) * d;
  const cell = cellPx * d, band = bandPx * d, col = color(tone);
  const maxD = Math.hypot(Math.max(ox, cv.width - ox), Math.max(Math.abs(oy), cv.height - oy));
  let mid = false;
  return tween(dur, (k) => {
    g.clearRect(0, 0, cv.width, cv.height); g.fillStyle = col;
    const phase = k < 0.5 ? k * 2 : (k - 0.5) * 2, front = phase * (maxD + band);
    if (k >= 0.5 && !mid) { mid = true; onMid?.(); }
    for (let y = cell / 2; y < cv.height; y += cell) for (let x = cell / 2; x < cv.width; x += cell) {
      let s = Math.max(0, Math.min(1, (front - Math.hypot(x - ox, y - oy)) / band));
      if (k >= 0.5) s = 1 - s;
      if (s < 0.04) continue;
      g.beginPath(); g.arc(x, y, s * cell * 0.72, 0, 6.2832); g.fill();
    }
  }, ease.linear).then(() => cv.remove());
}

/** Révélation de page : une trame couleur fond se résorbe en diagonale. */
export function reveal(el: HTMLElement, dur = 420): Promise<void> {
  if (reduced()) return Promise.resolve();
  const d = dprOf(), rect = el.getBoundingClientRect();
  const top = Math.max(0, rect.top), bottom = Math.min(innerHeight, rect.bottom);
  if (bottom <= top || rect.width < 2) return Promise.resolve();
  const cv = document.createElement('canvas');
  cv.className = 'fx-overlay'; cv.setAttribute('aria-hidden', 'true');
  Object.assign(cv.style, { position: 'fixed', left: rect.left + 'px', top: top + 'px', width: rect.width + 'px', height: bottom - top + 'px', inset: 'auto', borderRadius: '0', zIndex: '30' });
  cv.width = Math.round(rect.width * d); cv.height = Math.round((bottom - top) * d);
  document.body.appendChild(cv);
  const g = cv.getContext('2d')!;
  const cell = 9 * d, band = 240 * d, span = cv.width + cv.height * 0.8, col = tok('--bg');
  return tween(dur, (k) => {
    g.clearRect(0, 0, cv.width, cv.height); g.fillStyle = col;
    const front = k * (span + band);
    for (let y = cell / 2; y < cv.height + cell; y += cell) for (let x = cell / 2; x < cv.width + cell; x += cell) {
      const s = 1 - Math.max(0, Math.min(1, (front - (x + y * 0.8)) / band));
      if (s < 0.04) continue;
      g.beginPath(); g.arc(x, y, s * cell * 0.74, 0, 6.2832); g.fill();
    }
  }, ease.linear).then(() => cv.remove());
}

// ---- thème, taille de fenêtre, polices ----

const resizeHooks = new Set<() => void>();
export const onResize = (f: () => void) => { resizeHooks.add(f); return () => resizeHooks.delete(f); };
let rz: number | undefined;
window.addEventListener('resize', () => {
  clearTimeout(rz);
  rz = window.setTimeout(() => { remeasure(); resizeHooks.forEach((f) => f()); }, 150);
});
document.fonts?.ready.then(() => remeasure());
new MutationObserver(() => refreshTheme()).observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
