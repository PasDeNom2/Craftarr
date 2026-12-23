/* Historique d'un serveur : processeur, mémoire, fluidité (TPS) et joueurs. */
import { For, Show, createResource, createSignal, onCleanup } from 'solid-js';
import type { ServerDTO } from '../lib/fleet';
import { metrics, type Metric, type Range } from '../lib/metrics';
import { fmtGo } from '../lib/stats';
import { val } from '../ui/bits';
import { TimeChart } from '../ui/Chart';

const RANGES: [Range, string][] = [['1h', '1 h'], ['6h', '6 h'], ['24h', '24 h'], ['7d', '7 jours'], ['30d', '30 jours']];
const num = (v: number, d: number) => v.toLocaleString('fr-FR', { maximumFractionDigits: d });

export function History(props: { s: ServerDTO }) {
  const [range, setRange] = createSignal<Range>('24h');
  const [table, setTable] = createSignal(false);
  const [res, { refetch }] = createResource(() => ({ id: props.s.id, r: range() }), (k) => metrics(k.id, k.r));
  const iv = setInterval(() => { if (!document.hidden) void refetch(); }, 60_000);
  onCleanup(() => clearInterval(iv));
  const d = () => val(res);
  const long = () => range() === '7d' || range() === '30d';
  const tick = (t: number) => new Date(t).toLocaleString('fr-FR', long() ? { day: 'numeric', month: 'short' } : { hour: '2-digit', minute: '2-digit' });
  const when = (t: number) => new Date(t).toLocaleString('fr-FR', { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
  const SERIES: { label: string; get: (m: Metric) => number | undefined; fmt: (v: number) => string; max?: () => number; floor?: number; unit?: number }[] = [
    { label: 'Processeur', get: (m) => m.cpu, fmt: (v) => `${num(v * 100, v < 0.1 ? 1 : 0)} %`, floor: 0.1 },
    { label: 'Mémoire', get: (m) => m.mem, fmt: (v) => (v ? fmtGo(v) : '0'), floor: 1 << 30, unit: 1 << 30 },
    { label: 'Fluidité (TPS, 20 au mieux)', get: (m) => m.tps, fmt: (v) => num(v, 1), max: () => 20 },
    { label: 'Joueurs', get: (m) => m.players, fmt: (v) => num(v, v % 1 ? 1 : 0), floor: 4 },
  ];
  const seen = () => SERIES.filter((x) => x.label === 'Fluidité (TPS, 20 au mieux)' ? d()!.points.some((p) => x.get(p) !== undefined) : true);
  return (
    <section class="panel">
      <div class="panel-h"><h3>Historique</h3>
        <div class="right row">
          <button class={`btn ghost sm${table() ? ' on' : ''}`} type="button" aria-pressed={table()} onClick={() => setTable(!table())}>Tableau</button>
          <div class="seg" role="radiogroup" aria-label="Période">
            <For each={RANGES}>{([k, l]) => <button type="button" role="radio" aria-checked={range() === k} class={range() === k ? 'on' : ''} onClick={() => setRange(k)}>{l}</button>}</For>
          </div>
        </div>
      </div>
      <div class="panel-b">
        <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>
        <Show when={d()}>
          <Show when={!table()} fallback={
            <div class="table-wrap tc-table"><table class="table">
              <thead><tr><th>Date</th><For each={seen()}>{(x) => <th class="r">{x.label}</th>}</For></tr></thead>
              <tbody><For each={[...d()!.points].reverse().slice(0, 500)}>{(p) => (
                <tr><td>{when(p.at)}</td><For each={seen()}>{(x) => <td class="r mono">{x.get(p) === undefined ? '—' : x.fmt(x.get(p)!)}</td>}</For></tr>
              )}</For></tbody>
            </table></div>
          }>
            <div class="tc-grid"><For each={seen()}>{(x) => (
              <TimeChart label={x.label} points={d()!.points.map((p) => ({ t: p.at, v: x.get(p) }))} from={d()!.from} to={d()!.to} step={d()!.step} fmt={x.fmt} max={x.max?.()} floor={x.floor} unit={x.unit} tick={tick} when={when} />
            )}</For></div>
          </Show>
        </Show>
      </div>
    </section>
  );
}
