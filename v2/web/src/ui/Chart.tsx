/* Courbe d'une mesure dans le temps : une seule série par graphique, un seul axe, repère au survol ou au clavier.
   Une mesure absente (serveur arrêté) laisse un trou, elle n'est ni reliée ni ramenée à zéro. */
import { For, Show, createMemo, createSignal, onCleanup, onMount } from 'solid-js';

export type Pt = { t: number; v?: number };
const H = 120, L = 42, R = 10, T = 8, B = 20;

const nice = (v: number) => { const p = 10 ** Math.floor(Math.log10(v)); return [1, 2, 4, 5, 10].map((x) => x * p).find((x) => x >= v - 1e-9)!; };

export function TimeChart(props: { label: string; points: Pt[]; from: number; to: number; step: number; fmt: (v: number) => string; max?: number; floor?: number; unit?: number; tick: (t: number) => string; when: (t: number) => string }) {
  let box!: HTMLDivElement;
  const [w, setW] = createSignal(480);
  const [at, setAt] = createSignal<number>();
  onMount(() => { const ro = new ResizeObserver(() => setW(Math.max(220, box.clientWidth))); ro.observe(box); onCleanup(() => ro.disconnect()); });
  const known = createMemo(() => props.points.filter((p): p is { t: number; v: number } => p.v !== undefined));
  const top = createMemo(() => props.max ?? nice(Math.max(props.floor ?? 1e-6, ...known().map((p) => p.v)) / (props.unit ?? 1)) * (props.unit ?? 1));
  const X = (t: number) => L + ((t - props.from) / (props.to - props.from)) * (w() - L - R);
  const Y = (v: number) => T + (1 - Math.min(1, v / top())) * (H - T - B);
  const runs = createMemo(() => {
    const out: { t: number; v: number }[][] = [];
    let last = -Infinity;
    for (const p of known()) {
      if (p.t - last > props.step * 2.5) out.push([]);
      out.at(-1)!.push(p);
      last = p.t;
    }
    return out;
  });
  const line = (r: { t: number; v: number }[]) => r.map((p, i) => `${i ? 'L' : 'M'}${X(p.t).toFixed(1)} ${Y(p.v).toFixed(1)}`).join('');
  const area = (r: { t: number; v: number }[]) => `${line(r)}L${X(r.at(-1)!.t).toFixed(1)} ${H - B}L${X(r[0]!.t).toFixed(1)} ${H - B}Z`;
  const cur = () => (at() === undefined ? undefined : known()[at()!]);
  const ticks = () => [0, 1, 2, 3].map((i) => props.from + ((props.to - props.from) * (i + 0.5)) / 4);
  function near(e: PointerEvent) {
    const t = props.from + ((e.clientX - box.getBoundingClientRect().left - L) / (w() - L - R)) * (props.to - props.from);
    let best = -1;
    known().forEach((p, i) => { if (best < 0 || Math.abs(p.t - t) < Math.abs(known()[best]!.t - t)) best = i; });
    setAt(best < 0 ? undefined : best);
  }
  const keys = (e: KeyboardEvent) => {
    const n = known().length;
    if (!n || (e.key !== 'ArrowLeft' && e.key !== 'ArrowRight')) return;
    e.preventDefault();
    setAt(Math.min(n - 1, Math.max(0, (at() ?? n) + (e.key === 'ArrowLeft' ? -1 : 1))));
  };
  const place = (el: HTMLElement, x: number) => { el.style.left = `${Math.min(w() - 70, Math.max(70, x))}px`; };
  return (
    <figure class="tc">
      <figcaption><span>{props.label}</span><b class="mono">{cur() ? props.fmt(cur()!.v) : known().length ? props.fmt(known().at(-1)!.v) : '—'}</b></figcaption>
      <div class="chart-wrap" ref={box} tabIndex={0} role="group" aria-label={props.label} onPointerMove={near} onPointerLeave={() => setAt(undefined)} onKeyDown={keys} onBlur={() => setAt(undefined)}>
        <svg class="tc-svg" width={w()} height={H} aria-hidden="true">
          <For each={[0, 0.5, 1]}>{(k) => <><line class="grid" x1={L} x2={w() - R} y1={Y(top() * k)} y2={Y(top() * k)} /><text x={L - 6} y={Y(top() * k) + 3} text-anchor="end">{props.fmt(top() * k)}</text></>}</For>
          <For each={ticks()}>{(t) => <text x={X(t)} y={H - 5} text-anchor="middle">{props.tick(t)}</text>}</For>
          <For each={runs()}>{(r) => <><path class="fill" d={area(r)} /><path class="ln" d={line(r)} /><Show when={r.length === 1}><circle class="pt" cx={X(r[0]!.t)} cy={Y(r[0]!.v)} r="2" /></Show></>}</For>
          <Show when={cur()}>{(c) => <><line class="hair" x1={X(c().t)} x2={X(c().t)} y1={T} y2={H - B} /><circle class="dot" cx={X(c().t)} cy={Y(c().v)} r="4" /></>}</Show>
        </svg>
        <Show when={cur()}>{(c) => <div class="tc-tip" ref={(el) => place(el, X(c().t))} role="status"><b>{props.fmt(c().v)}</b><span>{props.when(c().t)}</span></div>}</Show>
        <Show when={!known().length}><span class="tc-none faint">Aucune mesure sur cette période</span></Show>
      </div>
    </figure>
  );
}

/** Barres : une valeur par heure de la journée. */
export function HourBars(props: { label: string; values: (number | undefined)[]; fmt: (v: number) => string }) {
  const max = () => Math.max(1e-6, ...props.values.map((v) => v ?? 0));
  const [at, setAt] = createSignal<number>();
  return (
    <figure class="tc">
      <figcaption><span>{props.label}</span><b class="mono">{at() === undefined ? '' : `${at()} h · ${props.values[at()!] === undefined ? '—' : props.fmt(props.values[at()!]!)}`}</b></figcaption>
      <svg class="hb" viewBox="0 0 480 90" role="img" aria-label={props.label} onPointerLeave={() => setAt(undefined)}>
        <For each={props.values}>{(v, i) => {
          const h = () => ((v ?? 0) / max()) * 66;
          return (
            <g onPointerEnter={() => setAt(i())}>
              <rect class="hit" x={i() * 20} y="0" width="20" height="74" />
              <Show when={h() > 0}><path class="bar" d={`M${i() * 20 + 2} 72v-${Math.max(0, h() - 3).toFixed(1)}q0 -3 3 -3h10q3 0 3 3v${Math.max(0, h() - 3).toFixed(1)}z`} /></Show>
              <Show when={i() % 6 === 0}><text x={i() * 20 + 2} y="86">{i()} h</text></Show>
            </g>
          );
        }}</For>
        <line class="grid" x1="0" x2="480" y1="72.5" y2="72.5" />
      </svg>
    </figure>
  );
}
