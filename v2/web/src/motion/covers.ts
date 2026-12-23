/* Pochettes « affiches de biome » génératives (reprises de la maquette validée).
   Une scène (champ de luminance 0..1) est rendue UNE fois par taille via une technique d'impression
   (halftone, dither, scanline, hatch, riso) sur 2-3 tons, puis mise en cache.
   Survol : seule la zone sous le curseur est re-tramée, avec une loupe « fisheye ». */

export const PAL: Record<string, [string, string, string]> = {
  jungle: ['#0d2a1c', '#2f7d4f', '#e9d77e'],
  plains: ['#1c2a12', '#7aa63b', '#f2eed9'],
  desert: ['#3a1d10', '#d9772b', '#f4e4c4'],
  nether: ['#1a0606', '#b3261e', '#f5a65a'],
  ocean: ['#071f37', '#2e6fb0', '#d2e8f3'],
  snow: ['#18202d', '#7f9fc2', '#f4f6f8'],
  end: ['#120c1f', '#6b4fbf', '#ebe4a8'],
};
export const BIOMES: { k: string; label: string }[] = [
  { k: 'plains', label: 'Plaines' }, { k: 'jungle', label: 'Jungle' }, { k: 'desert', label: 'Désert' }, { k: 'ocean', label: 'Océan' },
  { k: 'snow', label: 'Toundra' }, { k: 'nether', label: 'Nether' }, { k: 'end', label: 'End' },
];
export const TECHS = ['halftone', 'dither', 'scanline', 'hatch', 'riso'] as const;
export const TECH_LABEL: Record<string, string> = { halftone: 'Trame', dither: 'Tramage', scanline: 'Lignes', hatch: 'Hachures', riso: 'Riso' };

const BAYER = [0, 32, 8, 40, 2, 34, 10, 42, 48, 16, 56, 24, 50, 18, 58, 26, 12, 44, 4, 36, 14, 46, 6, 38, 60, 28, 52, 20, 62, 30, 54, 22, 3, 35, 11, 43, 1, 33, 9, 41, 51, 19, 59, 27, 49, 17, 57, 25, 15, 47, 7, 39, 13, 45, 5, 37, 63, 31, 55, 23, 61, 29, 53, 21].map((v) => (v + 0.5) / 64);

export const rng = (seed: number) => { let s = seed >>> 0 || 1; return () => ((s = (Math.imul(s, 1664525) + 1013904223) >>> 0) / 4294967296); };
export const hash = (str: string) => { let h = 2166136261; for (let i = 0; i < str.length; i++) { h ^= str.charCodeAt(i); h = Math.imul(h, 16777619); } return h >>> 0; };
const hex = (h: string): [number, number, number] => [parseInt(h.slice(1, 3), 16), parseInt(h.slice(3, 5), 16), parseInt(h.slice(5, 7), 16)];

function noise1(r: () => number, n: number) {
  const pts = Array.from({ length: n + 2 }, r);
  return (x: number) => { const f = Math.max(0, x) * n, i = Math.floor(f), t = f - i, s = t * t * (3 - 2 * t); return pts[i]! * (1 - s) + pts[i + 1]! * s; };
}

type Field = (u: number, v: number) => number;
type Layer = { base: number; amp: number; n: number; tone: number; f?: (x: number) => number };

function scene(seed: number, biome: string, aspect: number): Field {
  const r = rng(seed);
  const sun = { x: 0.18 + r() * 0.64, y: 0.16 + r() * 0.2, r: 0.075 + r() * 0.05 };
  const L: [Layer, Layer, Layer] = [
    { base: 0.5 + r() * 0.06, amp: 0.13, n: 5, tone: 0.6 },
    { base: 0.63 + r() * 0.05, amp: 0.13, n: 7, tone: 0.38 },
    { base: 0.79 + r() * 0.04, amp: 0.09, n: 10, tone: 0.13 },
  ];
  let sky0 = 0.36, sky1 = 0.82, shape = (f: number) => f, stars = false;
  if (biome === 'jungle') L.forEach((l, i) => { l.n = 14 + i * 6; l.amp = 0.08; });
  if (biome === 'plains') L.forEach((l) => { l.n = 3; l.amp = 0.07; });
  if (biome === 'desert') { L.forEach((l) => { l.n = 3; l.amp = 0.1; }); L[2].tone = 0.72; L[1].tone = 0.46; L[0].tone = 0.62; }
  if (biome === 'snow') { shape = (f) => 1 - Math.abs(2 * f - 1); L.forEach((l) => { l.amp = 0.22; l.n = 6; }); L[0].tone = 0.42; L[1].tone = 0.66; L[2].tone = 0.9; sky0 = 0.12; sky1 = 0.45; }
  if (biome === 'nether') { sky0 = 0.08; sky1 = 0.3; L[0].tone = 0.26; L[1].tone = 0.16; L[2].tone = 0.06; shape = (f) => Math.pow(f, 2.2); L.forEach((l) => { l.amp = 0.24; l.n = 9; }); sun.y = 0.86; sun.r = 0.22; }
  if (biome === 'end') { sky0 = 0.04; sky1 = 0.18; stars = true; L[2].tone = 0.42; L[1].tone = 0.22; L[0].tone = 0.12; sun.r = 0.1; }
  L.forEach((l) => { l.f = noise1(r, l.n); });
  const pillars = biome === 'end' ? Array.from({ length: 5 }, () => ({ x: r(), w: 0.025 + r() * 0.02, top: 0.32 + r() * 0.25 })) : [];
  const sh = r() * 1000;
  return (u, v) => {
    if (biome === 'ocean' && v > 0.66) {
      const near = Math.abs(u - sun.x) < 0.07 + (v - 0.66) * 0.35;
      const wave = 0.5 + 0.5 * Math.sin(v * 140 + Math.sin(u * 18 + sh) * 2);
      return near ? 0.45 + wave * 0.5 : 0.12 + wave * 0.18 * (1 - (v - 0.66));
    }
    if (biome === 'nether' && v > 0.9) return 0.78 + 0.2 * Math.sin(u * 40 + sh);
    for (let i = 2; i >= 0; i--) {
      const l = L[i]!, ridge = l.base - l.amp * shape(l.f!(u));
      if (v > ridge) return Math.max(0, Math.min(1, l.tone + (i === 2 ? -(v - ridge) * 0.25 : (v - ridge) * 0.2)));
    }
    for (const p of pillars) if (Math.abs(u - p.x) < p.w && v > p.top) return 0.3;
    const dx = (u - sun.x) * aspect, dy = v - sun.y, d = Math.sqrt(dx * dx + dy * dy);
    if (d < sun.r) return biome === 'nether' ? 0.62 : 0.98;
    let s = sky0 + (sky1 - sky0) * Math.min(1, v / 0.62) + 0.22 * Math.exp(-(d - sun.r) * 9);
    if (stars && hash(`${Math.floor(u * 160)}:${Math.floor(v * 90)}`) % 97 === 0) s = 0.9;
    return Math.min(1, s);
  };
}

type Reg = [number, number, number, number];
type RGB = [number, number, number];

/* Trame en cellules (dither, hatch) : seules les cellules qui touchent la région sont calculées, puis agrandies
   sans lissage — un rendu partiel est identique au pixel près au rendu complet. */
function cells(g: CanvasRenderingContext2D, W: number, H: number, cell: number, reg: Reg, fn: (x: number, y: number, w: number, h: number) => RGB) {
  const w = Math.ceil(W / cell), h = Math.ceil(H / cell), cw = W / w, ch = H / h;
  const x0 = Math.max(0, Math.floor(reg[0] / cw)), y0 = Math.max(0, Math.floor(reg[1] / ch)), x1 = Math.min(w, Math.ceil(reg[2] / cw)), y1 = Math.min(h, Math.ceil(reg[3] / ch));
  const iw = x1 - x0, ih = y1 - y0;
  if (iw <= 0 || ih <= 0) return;
  const c = document.createElement('canvas'); c.width = iw; c.height = ih;
  const cg = c.getContext('2d')!, img = cg.createImageData(iw, ih);
  for (let y = 0; y < ih; y++) for (let x = 0; x < iw; x++) {
    const col = fn(x + x0, y + y0, w, h), k = (y * iw + x) * 4;
    img.data[k] = col[0]; img.data[k + 1] = col[1]; img.data[k + 2] = col[2]; img.data[k + 3] = 255;
  }
  cg.putImageData(img, 0, 0);
  g.drawImage(c, x0 * cw, y0 * ch, iw * cw, ih * ch);
}

/** Dessine la technique dans g, limitée à la région reg = [x0, y0, x1, y1] (pixels du canvas). */
function draw(g: CanvasRenderingContext2D, W: number, H: number, F: Field, pal: [string, string, string], tech: string, dpr: number, reg: Reg) {
  const P = pal.map(hex) as [RGB, RGB, RGB];
  g.save(); g.beginPath(); g.rect(reg[0], reg[1], reg[2] - reg[0], reg[3] - reg[1]); g.clip(); g.imageSmoothingEnabled = false;
  if (tech === 'dither') {
    cells(g, W, H, 2.5 * dpr, reg, (x, y, w, h) => {
      const v = F((x + 0.5) / w, (y + 0.5) / h) * 2, lo = Math.min(1, Math.floor(v)), fr = v - lo;
      return P[(lo + (fr > BAYER[(x & 7) + (y & 7) * 8]! ? 1 : 0)) as 0 | 1 | 2];
    });
  } else if (tech === 'hatch') {
    cells(g, W, H, 1.5 * dpr, reg, (x, y, w, h) => {
      const d = 1 - F((x + 0.5) / w, (y + 0.5) / h);
      const ink = (d > 0.18 && (x + y) % 5 === 0) || (d > 0.42 && (((x - y) % 5) + 5) % 5 === 0) || (d > 0.66 && x % 3 === 0) || (d > 0.86 && y % 2 === 0);
      return ink ? (d > 0.55 ? P[0] : P[1]) : P[2];
    });
  } else if (tech === 'scanline') {
    g.fillStyle = pal[0]; g.fillRect(reg[0], reg[1], reg[2] - reg[0], reg[3] - reg[1]);
    const s = 4 * dpr, cw = 2 * dpr;
    for (let y = Math.floor(reg[1] / s) * s; y < Math.min(H, reg[3]); y += s) for (let x = Math.floor(reg[0] / cw) * cw; x < Math.min(W, reg[2]); x += cw) {
      const v = F(x / W, y / H), th = v * s * 0.95;
      if (th < 0.4 * dpr) continue;
      g.fillStyle = v > 0.6 ? pal[2] : pal[1]; g.fillRect(x, y + (s - th) / 2, cw + 0.5, th);
    }
  } else {
    const riso = tech === 'riso';
    g.fillStyle = riso ? pal[2] : pal[0]; g.fillRect(reg[0], reg[1], reg[2] - reg[0], reg[3] - reg[1]);
    const layers: [string | null, number, number, (v: number) => number][] = riso
      ? [[pal[1], 0, 6.5, (v) => 1 - v], [pal[0], 2.2, 6.5, (v) => Math.pow(1 - v, 2.2)]]
      : [[null, 0, 6, (v) => v]];
    if (riso) g.globalCompositeOperation = 'multiply';
    for (const [col, off, sz, map] of layers) {
      const s = sz * dpr, o = off * dpr, rs = s * 0.866;
      const r0 = Math.max(0, Math.floor((reg[1] - o - s) / rs)), r1 = Math.ceil((reg[3] - o + s) / rs);
      for (let row = r0; row <= r1; row++) {
        const y = row * rs, sx = row & 1 ? s / 2 : 0;
        for (let x = sx - s + Math.max(0, Math.floor((reg[0] - o - s - sx + s) / s)) * s; x < Math.min(W + s, reg[2] - o + s); x += s) {
          const v = F(Math.min(1, Math.max(0, (x + o) / W)), Math.min(1, Math.max(0, (y + o) / H)));
          const rr = Math.sqrt(map(v)) * s * 0.6;
          if (rr < 0.35 * dpr) continue;
          g.fillStyle = col ?? (v > 0.62 ? pal[2] : pal[1]);
          g.beginPath(); g.arc(x + o, y + o, rr, 0, 6.2832); g.fill();
        }
      }
    }
    g.globalCompositeOperation = 'source-over';
  }
  g.restore();
}

type Art = { F: Field; pal: [string, string, string]; tech: string; dpr: number; W: number; H: number; img: HTMLCanvasElement; box: Reg | null };
const arts = new WeakMap<HTMLCanvasElement, Art>();
const cache = new Map<string, HTMLCanvasElement>();

/** Peint la pochette dans canvas, à sa taille affichée. seed : texte stable (slug du serveur). */
export function paintCover(canvas: HTMLCanvasElement, seed: string, biome: string, tech: string) {
  if (!(TECHS as readonly string[]).includes(tech)) tech = 'halftone';
  const rect = canvas.getBoundingClientRect(), dpr = Math.min(2, window.devicePixelRatio || 1);
  if (rect.width < 1 || rect.height < 1) return;
  const W = Math.max(8, Math.round(rect.width * dpr)), H = Math.max(8, Math.round(rect.height * dpr));
  const s = hash(seed), key = `${s}|${biome}|${tech}|${W}x${H}`;
  const pal = PAL[biome] ?? PAL.plains!, F = scene(s, biome, W / H);
  let img = cache.get(key);
  if (!img) {
    img = document.createElement('canvas'); img.width = W; img.height = H;
    draw(img.getContext('2d')!, W, H, F, pal, tech, dpr, [0, 0, W, H]);
    if (cache.size > 120) cache.delete(cache.keys().next().value!); // les plus anciennes d'abord
    cache.set(key, img);
  }
  canvas.width = W; canvas.height = H;
  canvas.getContext('2d')!.drawImage(img, 0, 0);
  arts.set(canvas, { F, pal, tech, dpr, W, H, img, box: null });
}

/** Loupe fisheye : (x, y) et R en px CSS, s = intensité 0..1. Re-trame l'union de l'ancienne et de la nouvelle zone. */
export function coverLens(canvas: HTMLCanvasElement, x: number, y: number, R: number, s: number) {
  const a = arts.get(canvas);
  if (!a) return;
  const d = a.dpr, cx = x * d, cy = y * d, Rd = R * d, pad = 8 * d;
  const box: Reg | null = s > 0.005 ? [cx - Rd - pad, cy - Rd - pad, cx + Rd + pad, cy + Rd + pad] : null;
  const prev = a.box;
  a.box = box;
  if (!box && !prev) return;
  const u = box && prev ? [Math.min(box[0], prev[0]), Math.min(box[1], prev[1]), Math.max(box[2], prev[2]), Math.max(box[3], prev[3])] : (box ?? prev)!;
  const reg: Reg = [Math.max(0, Math.floor(u[0]!)), Math.max(0, Math.floor(u[1]!)), Math.min(a.W, Math.ceil(u[2]!)), Math.min(a.H, Math.ceil(u[3]!))];
  if (reg[2] <= reg[0] || reg[3] <= reg[1]) return;
  const g = canvas.getContext('2d')!;
  if (!box) {
    g.clearRect(reg[0], reg[1], reg[2] - reg[0], reg[3] - reg[1]);
    g.drawImage(a.img, reg[0], reg[1], reg[2] - reg[0], reg[3] - reg[1], reg[0], reg[1], reg[2] - reg[0], reg[3] - reg[1]);
    return;
  }
  const W = a.W, H = a.H, ux = cx / W, vy = cy / H;
  const Fw: Field = (uu, vv) => {
    const dx = (uu - ux) * W, dy = (vv - vy) * H, dd = Math.sqrt(dx * dx + dy * dy);
    if (dd >= Rd) return a.F(uu, vv);
    const t = 1 - dd / Rd, f = s * t * t * (3 - 2 * t), k = 1 - 0.42 * f;
    return Math.min(1, a.F(ux + (uu - ux) * k, vy + (vv - vy) * k) + 0.1 * f);
  };
  draw(g, W, H, Fw, a.pal, a.tech, d, reg);
}

export const biomeLabel = (b: string) => BIOMES.find((x) => x.k === b)?.label ?? b;
