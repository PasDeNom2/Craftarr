/* Composants animés (repris de la maquette validée) : pochettes, barres LED, chiffres, jauges halftone,
   glisser pour confirmer. Chacun dessine sur un canvas et ne demande la boucle rAF que pendant une transition. */
import { Show, createEffect, on, onCleanup, onMount, type JSX } from 'solid-js';
import { coverLens, hash, paintCover, rng } from '../motion/covers';
import { addTask, color, dprOf, ease, hf, hovOf, isVisible, observe, reduced, registry, setHoverRenderer, spring, tok, tween, unobserve, type Comp, type Tone } from '../motion/engine';
import { Icon } from './Icon';

// ---- pochette ----

type CoverProps = { seed: string; biome: string; tech: string; class?: string; children?: JSX.Element };

/** Pochette générative. Survol (≥ 60 px) : loupe fisheye qui re-trame la zone sous le curseur. */
export function Cover(props: CoverProps) {
  let host!: HTMLDivElement, cv!: HTMLCanvasElement;
  const paint = () => {
    paintCover(cv, props.seed, props.biome, props.tech);
    const big = host.clientWidth >= 60;
    if (big) host.dataset.dots = 'cover'; else delete host.dataset.dots;
  };
  onMount(() => {
    setHoverRenderer(host, () => { const h = hovOf(host); coverLens(cv, h?.x ?? 0, h?.y ?? 0, h?.R ?? 0, h?.s ?? 0); });
    const ro = new ResizeObserver(() => paint()); // premier rendu + changements de mise en page
    ro.observe(host);
    onCleanup(() => ro.disconnect());
  });
  createEffect(on(() => [props.seed, props.biome, props.tech], () => paint(), { defer: true }));
  return (
    <div class={`cover ${props.class ?? ''}`} aria-hidden="true">
      <div class="cover-in" ref={host}><canvas ref={cv} /></div>
      {props.children}
    </div>
  );
}

/** Vignette (barre latérale) : pochette sans cadre ni survol. */
export function Thumb(props: { seed: string; biome: string; tech: string }) {
  let cv!: HTMLCanvasElement;
  onMount(() => {
    const ro = new ResizeObserver(() => paintCover(cv, props.seed, props.biome, props.tech));
    ro.observe(cv);
    onCleanup(() => ro.disconnect());
  });
  createEffect(on(() => [props.seed, props.biome, props.tech], () => paintCover(cv, props.seed, props.biome, props.tech), { defer: true }));
  return <span class="thumb" aria-hidden="true"><canvas ref={cv} /></span>;
}

// ---- barre LED (progression ou jauge linéaire) ----

class DotBarC implements Comp {
  cv = document.createElement('canvas'); g = this.cv.getContext('2d')!;
  rows: number; pitch: number; fixedCols: number; value: number; shown: number; tone: string; ind: boolean; mark: number | null;
  cols = 0; p = 0; d = 1; t = 0; loop: (() => void) | null = null; stop?: () => void;
  constructor(public el: HTMLElement, o: { rows: number; pitch: number; cols: number; value?: number; tone: string; mark?: number }) {
    this.rows = o.rows; this.pitch = o.pitch; this.fixedCols = o.cols; this.tone = o.tone; this.mark = o.mark ?? null;
    this.ind = o.value === undefined; this.value = this.shown = clamp(o.value ?? 0);
    el.dataset.dots = 'comp'; el.appendChild(this.cv);
    this.measure(); this.draw(); registry.add(this); observe(el, this); setHoverRenderer(el, () => this.draw());
    if (this.ind) this.wake();
  }
  measure() {
    const d = dprOf(), w = this.el.clientWidth || 200;
    this.cols = this.fixedCols || Math.max(4, Math.floor((w + this.pitch * 0.4) / this.pitch));
    this.p = this.fixedCols ? Math.min(this.pitch * 2.2, w / this.fixedCols) : this.pitch;
    this.cv.style.width = this.cols * this.p + 'px'; this.cv.style.height = this.rows * this.p + 'px';
    this.cv.width = Math.round(this.cols * this.p * d); this.cv.height = Math.round(this.rows * this.p * d); this.d = d;
  }
  set(v: number | undefined, tone: string) {
    const toneChanged = tone !== this.tone;
    this.tone = tone;
    if (v === undefined) { if (!this.ind) { this.ind = true; this.wake(); } return; }
    v = clamp(v);
    if (!this.ind && Math.abs(v - this.value) < 0.005) { if (toneChanged) this.draw(); return; } // bruit de mesure : pas d'animation
    this.ind = false;
    const from = this.shown; this.value = v;
    let alive = true; this.stop?.(); this.stop = () => { alive = false; };
    void tween(520, (k) => { if (!alive) return; this.shown = from + (v - from) * k; this.draw(); });
  }
  wake() {
    if (!this.ind || this.loop || reduced()) { this.draw(); return; }
    this.loop = addTask((t) => {
      if (!this.el.isConnected || !this.ind || !isVisible(this.el)) { this.loop = null; return false; }
      this.t = t; this.draw();
    });
  }
  draw() {
    const { g, d, p, rows, cols } = this;
    g.clearRect(0, 0, this.cv.width, this.cv.height);
    const r = p * 0.32 * d, on = color(this.tone), off = tok('--led-off'), hot = tok('--led-hot');
    const lit = this.shown * cols, head = this.ind ? ((this.t / 1100) % 1.5 - 0.25) * cols : -99;
    for (let c = 0; c < cols; c++) {
      let a = 0;
      if (this.ind) {
        const dist = head - c;
        a = dist >= 0 && dist < cols * 0.28 ? 1 - dist / (cols * 0.28) : 0;
        if (reduced()) a = c % 4 === 0 ? 0.6 : 0;
      } else a = c < Math.floor(lit) ? 1 : c === Math.floor(lit) ? lit - Math.floor(lit) : 0;
      for (let rr = 0; rr < rows; rr++) {
        const x = (c + 0.5) * p * d, y = (rr + 0.5) * p * d;
        const f = hf(this.el, x / d, y / d), rad = r * (1 + 0.9 * f), aa = Math.max(a, 0.32 * f);
        g.globalAlpha = 1; g.fillStyle = off; g.beginPath(); g.arc(x, y, rad, 0, 6.2832); g.fill();
        if (aa > 0.02) {
          g.globalAlpha = Math.min(1, aa + 0.4 * f * a);
          g.fillStyle = (!this.ind && c === Math.floor(lit) - 1 && this.shown < 1) || (this.ind && a > 0.92) || (a > 0.5 && f > 0.55) ? hot : on;
          g.beginPath(); g.arc(x, y, rad * 1.04, 0, 6.2832); g.fill();
        }
      }
      if (this.mark != null && c === Math.round(this.mark * cols)) { g.globalAlpha = 1; g.fillStyle = tok('--text-3'); g.fillRect(c * p * d, 0, Math.max(1, d), this.cv.height); }
    }
    g.globalAlpha = 1;
  }
}

const clamp = (v: number) => Math.max(0, Math.min(1, v));

type DotBarProps = { value?: number; tone?: Tone; rows?: number; pitch?: number; cols?: number; mark?: number; label?: string };

/** Barre de points LED. value 0..1, ou undefined pour une progression indéterminée. */
export function DotBar(props: DotBarProps) {
  let el!: HTMLSpanElement;
  let c: DotBarC | undefined;
  onMount(() => {
    c = new DotBarC(el, { rows: props.rows ?? 3, pitch: props.pitch ?? 5, cols: props.cols ?? 0, value: props.value, tone: props.tone ?? 'led', mark: props.mark });
    onCleanup(() => { registry.delete(c!); unobserve(el); });
  });
  createEffect(on(() => [props.value, props.tone] as const, ([v, t]) => c?.set(v, t ?? 'led'), { defer: true }));
  return (
    <span ref={el} data-c="dotbar" role={props.label ? 'progressbar' : undefined} aria-label={props.label}
      aria-valuemin={props.label ? 0 : undefined} aria-valuemax={props.label ? 100 : undefined}
      aria-valuenow={props.label && props.value !== undefined ? Math.round(props.value * 100) : undefined} />
  );
}

// ---- chiffres : seuls les caractères modifiés glissent (WAAPI, pas de rAF) ----

const split = (t: string): [string, string] => {
  const m = /^([\d\s,./—\-%↓↑]*?)\s*([A-Za-zé/]+)?$/.exec(t);
  return m ? [m[1]!.replace(/\s*%$/, ''), (m[2] ?? '') + (/%$/.test(m[1]!) ? '%' : '')] : [t, ''];
};

/** Valeur numérique animée (texte « 12,4 Go », « 3/20 », « 31 % »…). */
export function Led(props: { text: string; tone?: Tone; pitch?: number }) {
  let el!: HTMLSpanElement;
  let prev = '';
  const set = (text: string, instant: boolean) => {
    if (text === prev) return;
    const old = split(prev)[0], [num, unit] = split(text);
    prev = text;
    el.replaceChildren(...[...num].map((ch) => { const s = document.createElement('span'); s.className = 'ch'; s.textContent = ch === ' ' ? ' ' : ch; return s; }));
    if (unit) { const u = document.createElement('span'); u.className = 'u'; u.textContent = unit; el.appendChild(u); }
    if (instant || reduced()) return;
    el.querySelectorAll<HTMLElement>('.ch').forEach((s, i) => {
      if (old[i] === num[i]) return;
      s.animate([{ transform: 'translateY(40%)', opacity: 0, filter: 'blur(2px)' }, { transform: 'none', opacity: 1, filter: 'none' }],
        { duration: 280, delay: i * 24, easing: 'cubic-bezier(.2,.8,.2,1)', fill: 'backwards' });
    });
  };
  const draw = () => { el.style.color = color(props.tone ?? 'ink'); };
  onMount(() => {
    set(props.text, true); draw();
    const comp: Comp = { el, draw };
    registry.add(comp);
    onCleanup(() => registry.delete(comp));
  });
  createEffect(on(() => props.text, (t) => set(t, false), { defer: true }));
  createEffect(on(() => props.tone, draw, { defer: true }));
  return <span ref={el} class="numd" style={{ 'font-size': `${(props.pitch ?? 3) * 7.5}px` }} aria-label={props.text} />;
}

// ---- jauge halftone ----

class GaugeC implements Comp {
  box = document.createElement('div'); cv = document.createElement('canvas'); g = this.cv.getContext('2d')!;
  rows = 4; p = 5; cols = 0; d = 1; value: number; shown: number; tone: string; stop?: () => void;
  constructor(public el: HTMLElement, value: number, tone: string) {
    this.value = this.shown = clamp(value); this.tone = tone;
    this.box.className = 'hgauge'; this.box.dataset.dots = 'comp'; this.box.appendChild(this.cv); el.appendChild(this.box);
    setHoverRenderer(this.box, () => this.draw());
    this.measure(); this.draw(); registry.add(this);
  }
  measure() {
    const d = dprOf(); this.d = d;
    this.cols = Math.max(8, Math.floor((this.box.clientWidth || 200) / this.p));
    const W = this.cols * this.p, H = this.rows * this.p * 0.866 + this.p * 0.2;
    this.cv.style.width = W + 'px'; this.cv.style.height = H + 'px'; this.cv.width = Math.round(W * d); this.cv.height = Math.round(H * d);
  }
  set(v: number, tone: string) {
    v = clamp(v);
    const tc = tone !== this.tone; this.tone = tone;
    if (Math.abs(v - this.value) < 0.005) { if (tc) this.draw(); return; } // bruit de mesure : pas d'animation
    const from = this.shown; this.value = v; this.stop?.();
    let alive = true; this.stop = () => { alive = false; };
    void tween(640, (k) => { if (!alive) return; this.shown = from + (v - from) * k; this.draw(); }, ease.inOut);
  }
  draw() {
    const { g, d, p, rows, cols } = this;
    g.clearRect(0, 0, this.cv.width, this.cv.height);
    const on = color(this.tone), off = tok('--led-off'), tick = tok('--text-3'), ramp = 0.16, edge = this.shown;
    for (let r = 0; r < rows; r++) {
      const yc = (r * 0.866 + 0.6) * p, sh = r & 1 ? p / 2 : 0;
      for (let c = 0; c < cols; c++) {
        const xc = (c + 0.5) * p + sh;
        if (xc > cols * p - p * 0.3) continue;
        const t = xc / (cols * p), f = hf(this.box, xc, yc);
        let a = Math.max(0, Math.min(1, 0.5 + (edge - t) / ramp + (r - rows / 2) * 0.04));
        if (edge <= 0.001) a = 0;
        const isTick = Math.abs(t * 10 - Math.round(t * 10)) < (p / (cols * p)) * 5 && t > 0.02 && t < 0.98;
        const base = (isTick ? 0.26 : 0.19) * p * (1 + 0.8 * f);
        g.globalAlpha = 1; g.fillStyle = isTick && a < 0.5 ? tick : off; g.beginPath(); g.arc(xc * d, yc * d, base * d, 0, 6.2832); g.fill();
        const aa = Math.max(a, 0.35 * f);
        if (aa < 0.03) continue;
        const rad = p * (0.12 + 0.34 * Math.sqrt(aa)) * (1 + 0.35 * f);
        g.globalAlpha = a > 0 ? 1 : Math.min(1, 0.4 + f); g.fillStyle = on; g.beginPath(); g.arc(xc * d, yc * d, rad * d, 0, 6.2832); g.fill();
      }
    }
    g.globalAlpha = 1;
  }
}

/** Jauge en trame halftone : les points pleins se résorbent en dégradé au niveau de la valeur. */
export function Gauge(props: { value: number; tone?: Tone; children?: JSX.Element }) {
  let el!: HTMLDivElement;
  let c: GaugeC | undefined;
  onMount(() => {
    c = new GaugeC(el, props.value, props.tone ?? 'led');
    onCleanup(() => registry.delete(c!));
  });
  createEffect(on(() => [props.value, props.tone] as const, ([v, t]) => c?.set(v, t ?? 'led'), { defer: true }));
  return <div ref={el} data-c="gauge"><div class="g-center">{props.children}</div></div>;
}

// ---- glisser pour confirmer (actions destructrices) ----

/** Glissière : il faut la tirer jusqu'au bout (ou Fin / Entrée au clavier) pour confirmer. */
export function Slide(props: { label: string; done?: string; tone?: Tone; disabled?: boolean; /** rend false si l'action est refusée */ onConfirm: () => unknown }) {
  let el!: HTMLDivElement, cv!: HTMLCanvasElement, thumb!: HTMLButtonElement, label!: HTMLSpanElement;
  let p = 0, done = false, drag = false, flash = 0, w = 0, h = 0, range = 0, d = 1, stop: (() => void) | undefined;
  const tone = () => props.tone ?? 'err';
  const measure = () => {
    d = dprOf(); w = el.clientWidth; h = el.clientHeight; range = w - h;
    cv.width = w * d; cv.height = h * d; cv.style.width = w + 'px'; cv.style.height = h + 'px';
  };
  const draw = () => {
    const g = cv.getContext('2d')!, W = w * d, H = h * d;
    g.clearRect(0, 0, W, H);
    const pp = 6 * d, r = pp * 0.3, rows = Math.floor(H / pp), cols = Math.floor(W / pp), ox = (W - cols * pp) / 2, oy = (H - rows * pp) / 2, edge = (p * range + h / 2) * d;
    const on = color(tone()), off = tok('--led-off');
    for (let c = 0; c < cols; c++) for (let y = 0; y < rows; y++) {
      const x = ox + (c + 0.5) * pp, yy = oy + (y + 0.5) * pp;
      let a = x < edge ? Math.min(1, 0.35 + (x / edge) * 0.65) : 0;
      if (done) a = 0.55 + 0.45 * flash;
      const f = hf(el, x / d, yy / d), rad = r * (1 + 0.9 * f), aa = Math.max(a, 0.3 * f);
      g.globalAlpha = 1; g.fillStyle = off; g.beginPath(); g.arc(x, yy, rad, 0, 6.2832); g.fill();
      if (aa > 0) { g.globalAlpha = Math.min(1, aa); g.fillStyle = on; g.beginPath(); g.arc(x, yy, rad, 0, 6.2832); g.fill(); }
    }
    g.globalAlpha = 1;
  };
  const setP = (v: number) => {
    p = clamp(v);
    thumb.style.transform = `translateX(${p * range}px)`;
    label.style.opacity = String(Math.max(0, 1 - p * 1.6));
    thumb.setAttribute('aria-valuenow', String(Math.round(p * 100)));
    draw();
  };
  const confirm = async () => {
    if (done) return;
    done = true; setP(1); el.classList.add('done'); label.textContent = props.done ?? 'Confirmé'; label.style.opacity = '1';
    void tween(520, (k) => { flash = 1 - k; draw(); });
    if (await props.onConfirm() !== false) return;
    done = false; el.classList.remove('done'); label.textContent = props.label; release(); // refusée : le curseur revient
  };
  const release = () => { stop = spring(p, 0, setP, 420, 30); };
  let sx = 0, sp = 0;
  onMount(() => {
    measure(); draw();
    const comp: Comp = { el, draw, measure };
    registry.add(comp); setHoverRenderer(el, draw);
    onCleanup(() => registry.delete(comp));
  });
  return (
    <div ref={el} class="slide" data-dots="comp" aria-disabled={props.disabled}>
      <canvas ref={cv} aria-hidden="true" />
      <span ref={label} class="slide-label">{props.label}</span>
      <button ref={thumb} type="button" class="slide-thumb" role="slider" aria-valuemin={0} aria-valuemax={100} aria-valuenow={0} aria-label={props.label} disabled={props.disabled}
        onPointerDown={(e) => { if (done || props.disabled) return; thumb.setPointerCapture(e.pointerId); sx = e.clientX; sp = p; drag = true; stop?.(); el.classList.add('dragging'); }}
        onPointerMove={(e) => { if (drag) setP(sp + (e.clientX - sx) / range); }}
        onPointerUp={() => { if (!drag) return; drag = false; el.classList.remove('dragging'); if (p > 0.9) void confirm(); else release(); }}
        onPointerCancel={() => { if (!drag) return; drag = false; el.classList.remove('dragging'); release(); }}
        onKeyDown={(e) => {
          if (done || props.disabled) return;
          if (e.key === 'ArrowRight') { setP(p + 0.1); e.preventDefault(); }
          if (e.key === 'ArrowLeft') { setP(p - 0.1); e.preventDefault(); }
          if (e.key === 'End' || (e.key === 'Enter' && p > 0.85)) void confirm();
        }}>
        <Icon name="chevR" size="sm" />
      </button>
    </div>
  );
}

// ---- tête de joueur : visage du skin officiel (servi par Craftarr) ; à défaut, pixels déterministes tirés du pseudo ----

export function Head(props: { name: string }) {
  let cv!: HTMLCanvasElement;
  onMount(() => {
    const r = rng(hash(props.name)), g = cv.getContext('2d')!;
    const pick = <T,>(a: T[]) => a[Math.floor(r() * a.length)]!;
    const skin = pick(['#f2c9a0', '#e0ac7e', '#c68a5c', '#8d5a3b', '#5e3a24']), hair = pick(['#2b1d12', '#6b3f1d', '#c9a04a', '#1a1a1a', '#a33b20', '#e8e2d0', '#3c4a6b']);
    const eye = pick(['#3b6fd1', '#3a7d44', '#5a3b22', '#6a4fbf']);
    g.fillStyle = skin; g.fillRect(0, 0, 8, 8); g.fillStyle = hair; g.fillRect(0, 0, 8, 2);
    g.fillRect(0, 2, 1, 2 + Math.floor(r() * 3)); g.fillRect(7, 2, 1, 2 + Math.floor(r() * 3));
    if (r() > 0.5) g.fillRect(1, 2, 2 + Math.floor(r() * 4), 1);
    g.fillStyle = '#ffffff'; g.fillRect(1, 4, 1, 1); g.fillRect(6, 4, 1, 1); g.fillStyle = eye; g.fillRect(2, 4, 1, 1); g.fillRect(5, 4, 1, 1);
    g.fillStyle = 'rgba(0,0,0,.18)'; g.fillRect(3, 5, 2, 1); g.fillStyle = 'rgba(80,30,20,.5)'; g.fillRect(3, 6, 2, 1);
    if (r() > 0.7) { g.fillStyle = hair; g.fillRect(1, 6, 6, 2); g.fillStyle = 'rgba(80,30,20,.6)'; g.fillRect(3, 6, 2, 1); }
  });
  return (
    <span class="head" aria-hidden="true">
      <canvas ref={cv} width={8} height={8} />
      <Show when={/^\.?\w{1,16}$/.test(props.name)}>
        <img src={`/api/players/${props.name}/head`} alt="" class="wait" draggable={false} onLoad={(e) => e.currentTarget.classList.remove('wait')} />
      </Show>
    </span>
  );
}