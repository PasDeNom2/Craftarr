/* Transitions de mise en page, pour toute l'application. Un bloc apparaît, disparaît ou en remplace un autre :
   l'observateur est prévenu avant que l'écran soit redessiné, reconstitue l'état d'avant pour le mesurer, puis
   anime la différence : hauteur du conteneur, glissement des voisins, fondu de ce qui entre et de ce qui sort.
   Les composants n'ont rien à faire ; `data-still` exclut une zone. */
import { reduced } from './engine';

const OUT = 150, MAX = 60;
const EASE = 'cubic-bezier(.3, .1, .2, 1)';
/** Zones qui ont leur propre mouvement, ou dont le contenu défile en continu. */
const STILL = '.console, .cm-editor, .seg, .tabs, .toasts, .crumbs, svg, button, a, select, pre, [data-still], [data-hold]';
/** Changement de page ou d'onglet : la trame s'en charge. */
const PAGES = 'html, body, #root, .app, .view, .ws-body';
const IGNORED = 'canvas, option, script, style, .fx-overlay';

type Change = { p: HTMLElement; box: HTMLElement; added: HTMLElement[]; removed: { el: HTMLElement; next: Node | null; prev: Node | null }[]; texts: { n: CharacterData; old: string }[] };
type Pos = { x: number; y: number; w: number; h: number };

const running = new Map<HTMLElement, Animation>(), gliding = new WeakMap<HTMLElement, Animation>();
const ghosts = new Map<HTMLElement, () => void>();
/** Blocs dont la sortie est terminée : leur retrait final n'est pas un changement. */
const left = new WeakSet<Node>();
let lastInput = 0;
for (const e of ['pointerdown', 'keydown', 'input'] as const) addEventListener(e, () => { lastInput = performance.now(); }, { capture: true, passive: true });

const tablePart = (el: Element) => /^(TR|TD|TH|TBODY|THEAD)$/.test(el.tagName);

/** Premier ancêtre dont la hauteur s'anime (ni tableau, ni élément en ligne). */
function boxOf(p: HTMLElement): HTMLElement {
  let el = p;
  while (el.parentElement && /^(table|inline$|contents)/.test(getComputedStyle(el).display)) el = el.parentElement;
  return el;
}

function collect(records: MutationRecord[]): Change[] {
  const byParent = new Map<HTMLElement, Change>();
  const fresh = new Set<Node>();
  for (const r of records) for (const n of r.addedNodes) {
    const g = ghosts.get(n as HTMLElement);
    if (g) g(); // un bloc en train de sortir vient d'être remis en place
    if (n.isConnected) fresh.add(n);
  }
  const inFresh = (el: Element) => { for (let a: Node | null = el; a; a = a.parentNode) if (fresh.has(a)) return true; return false; };
  const quiet = performance.now() - lastInput > 1500;
  for (const r of records) {
    if (r.type === 'characterData') { // un texte qui passe sur plus ou moins de lignes ; les compteurs en direct sont ignorés
      const n = r.target as CharacterData, el = n.parentElement;
      if (quiet || !el?.isConnected || el.matches(IGNORED) || el.closest(STILL) || inFresh(el)) continue;
      let c = byParent.get(el);
      if (!c) byParent.set(el, (c = { p: el, box: el, added: [], removed: [], texts: [] }));
      if (!c.texts.some((x) => x.n === n)) c.texts.push({ n, old: r.oldValue ?? '' });
      continue;
    }
    const p = r.target as HTMLElement;
    if (!(p instanceof HTMLElement) || !p.isConnected || p.matches(PAGES) || p.closest(STILL)) continue;
    let c = byParent.get(p);
    for (const n of r.addedNodes) {
      if (!(n instanceof HTMLElement) || n.parentNode !== p || n.matches(IGNORED)) continue;
      if (!c) byParent.set(p, (c = { p, box: p, added: [], removed: [], texts: [] }));
      if (!c.added.includes(n)) c.added.push(n);
    }
    for (const n of r.removedNodes) {
      if (!(n instanceof HTMLElement) || n.matches(IGNORED) || left.delete(n)) continue;
      if (n.isConnected) { if (c) c.added = c.added.filter((x) => x !== n); continue; } // déplacé
      if (!c) byParent.set(p, (c = { p, box: p, added: [], removed: [], texts: [] }));
      c.removed.push({ el: n, next: r.nextSibling, prev: r.previousSibling });
    }
  }
  const out: Change[] = [];
  for (const c of byParent.values()) {
    if (inFresh(c.p)) continue;
    // liste relue à l'identique (rafraîchissement périodique) : rien ne doit bouger
    const key = (el: HTMLElement) => el.tagName + '\n' + el.textContent;
    const old = new Map<string, number>();
    for (const x of c.removed) old.set(key(x.el), (old.get(key(x.el)) ?? 0) + 1);
    let same = 0;
    for (const a of c.added) { const n = old.get(key(a)) ?? 0; if (n) { old.set(key(a), n - 1); same++; } }
    if (!c.texts.length && same && same === c.added.length && same === c.removed.length) continue;
    if (c.added.length || c.removed.length || c.texts.some((x) => x.n.data !== x.old)) out.push(c);
  }
  return out;
}

const measure = (els: HTMLElement[], o: DOMRect): Map<HTMLElement, Pos> =>
  new Map(els.map((el) => { const r = el.getBoundingClientRect(); return [el, { x: r.left - o.left, y: r.top - o.top, w: r.width, h: r.height }]; }));

function run(records: MutationRecord[]) {
  if (reduced() || document.hidden) return;
  const list = collect(records);
  if (!list.length) return;
  // un contenu arrive dans un bloc dont la hauteur s'anime encore : sa hauteur d'arrivée est à revoir
  for (const box of running.keys()) {
    if (!box.isConnected) running.delete(box);
    else if (list.some((c) => c.p !== box && box.contains(c.p)) && !list.some((c) => c.p === box)) list.push({ p: box, box, added: [], removed: [], texts: [] });
  }

  // 1. état d'avant : ce qui est entré est masqué, ce qui est sorti revient à sa place
  const kids = new Map<Change, HTMLElement[]>(), display = new Map<HTMLElement, string>();
  for (const c of list) {
    kids.set(c, ([...c.p.children] as HTMLElement[]).filter((k) => k instanceof HTMLElement && !c.added.includes(k) && !ghosts.has(k)));
    for (const a of c.added) { display.set(a, a.style.display); a.style.setProperty('display', 'none', 'important'); }
    for (const r of [...c.removed].reverse()) {
      const at = r.next?.parentNode === c.p ? r.next : r.prev?.parentNode === c.p ? r.prev.nextSibling : null;
      c.p.insertBefore(r.el, at);
    }
  }
  const now = new Map<CharacterData, string>();
  for (const c of list) for (const t of c.texts) { now.set(t.n, t.n.data); t.n.data = t.old; }
  const scroll = scrollY;
  const before = list.map((c) => {
    c.box = boxOf(c.p);
    const h = c.box.getBoundingClientRect().height, o = c.p.getBoundingClientRect(), k = kids.get(c)!;
    return { h, pos: k.length <= MAX ? measure(k, o) : new Map<HTMLElement, Pos>(), out: measure(c.removed.slice(0, MAX).map((r) => r.el), o) };
  });

  // 2. état d'après
  for (const c of list) for (const r of c.removed) r.el.remove();
  for (const [n, d] of now) n.data = d;
  for (const [el, d] of display) { el.style.removeProperty('display'); if (d) el.style.display = d; }
  for (const c of list) { running.get(c.box)?.cancel(); running.delete(c.box); for (const k of kids.get(c)!) { gliding.get(k)?.cancel(); gliding.delete(k); } }
  const quiet = performance.now() - lastInput > 1500;
  const heights = list.map((c) => c.box.getBoundingClientRect().height);
  // plus le déplacement est grand, plus il prend de temps (300 à 480 ms)
  const dur = Math.min(480, 300 + Math.max(...list.map((_, i) => Math.abs(heights[i]! - before[i]!.h))) / 4);
  const seen = list.map((c, i) => {
    const r = c.p.getBoundingClientRect();
    if (r.top > innerHeight || r.top + Math.max(r.height, before[i]!.h) < 0) return false; // hors de l'écran
    // rafraîchissement en arrière-plan, même forme : remplacer sans clignoter
    return !(quiet && c.added.length === c.removed.length && Math.abs(heights[i]! - before[i]!.h) < 2);
  });

  // 3. les hauteurs d'abord : dès leur première image, chaque conteneur a sa taille d'avant…
  const boxes = new Set<HTMLElement>();
  list.forEach((c, i) => {
    if (!seen[i] || boxes.has(c.box)) return;
    boxes.add(c.box);
    const h = before[i]!.h, to = heights[i]!;
    const css = getComputedStyle(c.box);
    const clip = css.overflowY !== 'visible' ? 'inset(0)' : 'inset(-24px -24px -2px -24px)';
    // une grille plus haute que son contenu étirerait ses lignes
    const grid = css.display === 'grid' && css.alignContent === 'normal' ? { alignContent: 'start' } : {};
    if (Math.abs(to - h) > 1) {
      const an = c.box.animate([{ height: `${h}px`, clipPath: clip, ...grid }, { height: `${to}px`, clipPath: clip, ...grid }], { duration: dur, easing: EASE });
      running.set(c.box, an);
      an.onfinish = () => { if (running.get(c.box) === an) running.delete(c.box); };
    } else if (c.removed.length) c.box.animate([{ clipPath: clip }, { clipPath: clip }], OUT);
  });
  // …et ce qui n'est pas déjà à sa place d'avant y est ramené, puis glisse
  const start = list.map((c, i) => { const o = c.p.getBoundingClientRect(); return { o, pos: seen[i] ? measure([...before[i]!.pos.keys()], o) : null }; });
  list.forEach((c, i) => {
    const a = before[i]!, b = start[i]!;
    if (!b.pos) return;
    for (const [el, n] of b.pos) {
      const o = a.pos.get(el)!, dx = o.x - n.x, dy = o.y - n.y;
      if (!o.w || !n.w || Math.hypot(dx, dy) < 1 || Math.abs(dy) > innerHeight * 2) continue;
      gliding.set(el, el.animate([{ translate: `${dx}px ${dy}px` }, { translate: '0 0' }], { duration: dur, easing: EASE }));
    }
    c.added.slice(0, MAX).forEach((el) => el.animate(
      tablePart(el) ? [{ opacity: 0 }, {}] : [{ opacity: 0, translate: '0 6px' }, {}],
      { duration: dur - 40, delay: c.removed.length ? 50 : 0, easing: EASE, fill: 'backwards' }));
    if (tablePart(c.p) || c.p.tagName === 'TABLE') return;
    for (const r of c.removed.slice(0, MAX)) {
      const q = a.out.get(r.el)!;
      if (!q.w || !q.h || b.o.top + q.y > innerHeight || b.o.top + q.y + q.h < 0) continue;
      ghost(c.p, r.el, q, b.o);
    }
  });
  // l'état d'après, plus court, a pu ramener le défilement : la hauteur animée le rend possible à nouveau
  if (scrollY !== scroll) scrollTo({ top: scroll, behavior: 'instant' });
}

/** Le bloc retiré reste un instant par-dessus, sans prendre de place ni recevoir de clic. */
function ghost(p: HTMLElement, el: HTMLElement, q: Pos, o: DOMRect) {
  const css = el.style.cssText;
  Object.assign(el.style, { position: 'absolute', left: '0', top: '0', right: 'auto', bottom: 'auto', margin: '0', width: `${q.w}px`, height: `${q.h}px`, pointerEvents: 'none', zIndex: '1' });
  el.inert = true;
  p.appendChild(el); // en dernier : Solid relit parfois le premier enfant
  const r = el.getBoundingClientRect();
  el.style.left = `${o.left + q.x - r.left}px`;
  el.style.top = `${o.top + q.y - r.top}px`;
  const an = el.animate([{ opacity: 1 }, { opacity: 0 }], { duration: OUT, easing: 'ease-out', fill: 'forwards' });
  const restore = () => { ghosts.delete(el); an.onfinish = null; an.cancel(); el.style.cssText = css; el.inert = false; };
  ghosts.set(el, restore);
  an.onfinish = () => { restore(); left.add(el); el.remove(); };
}

const observer = new MutationObserver((records) => {
  try { run(records); } catch (e) { console.error(e); }
  observer.takeRecords(); // nos propres déplacements
});

/** À appeler une fois, au démarrage. */
export function animateLayout(root: HTMLElement) { observer.observe(root, { childList: true, subtree: true, characterData: true, characterDataOldValue: true }); }

/** Réagencement sans ajout ni retrait (changement de colonnes) : chaque élément glisse vers sa nouvelle place. */
export function rearrange(items: () => Iterable<HTMLElement>, change: () => void, keep?: HTMLElement) {
  if (reduced()) return change();
  const old = new Map([...items()].slice(0, MAX).map((el) => [el, el.getBoundingClientRect()]));
  change();
  const box = keep?.parentElement;
  if (keep?.clientHeight && box && old.has(keep)) box.scrollTop += keep.getBoundingClientRect().top - old.get(keep)!.top; // l'élément cliqué reste sous le pointeur
  for (const [el, a] of old) {
    const b = el.getBoundingClientRect();
    if (b.width && Math.hypot(a.left - b.left, a.top - b.top) >= 1)
      el.animate([{ translate: `${a.left - b.left}px ${a.top - b.top}px` }, { translate: '0 0' }], { duration: 320, easing: EASE });
  }
}

/** Changement global (thème, palette) : fondu de toute la page. */
export function crossfade(change: () => void) {
  if (reduced() || !document.startViewTransition) return change();
  document.startViewTransition(change);
}
