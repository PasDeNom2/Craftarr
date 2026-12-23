/* Fiche d'un joueur : statistiques, progrès et inventaire, lus dans le monde à sa dernière sauvegarde. */
import { For, Show, createResource, createSignal } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { val } from './bits';

type Item = components['schemas']['Item'];
type Count = components['schemas']['Count'];
const nb = (v: number) => v.toLocaleString('fr-FR', { maximumFractionDigits: 1 });
/** « minecraft:diamond_sword » → « Diamond sword » : les noms du jeu restent en anglais. */
const label = (id: string) => { const s = id.replace(/^[^:]+:/, '').replace(/.*\//, '').replace(/_/g, ' '); return s.charAt(0).toUpperCase() + s.slice(1); };
const MODES = ['Survie', 'Créatif', 'Aventure', 'Spectateur'];
const DIST: Record<string, string> = { walk: 'marche', sprint: 'course', crouch: 'accroupi', swim: 'nage', walk_under_water: 'sous l’eau', walk_on_water: 'sur l’eau', climb: 'escalade', fly: 'vol', aviate: 'élytres', fall: 'chute',
  boat: 'bateau', minecart: 'wagonnet', horse: 'cheval', pig: 'cochon', strider: 'arpenteur', happy_ghast: 'ghast joyeux' };

function Slots(props: { items: Item[]; count: number; from?: number }) {
  const cells = () => Array.from({ length: props.count }, (_, i) => props.items.find((x) => x.slot === i + (props.from ?? 0)));
  const tip = (x: Item) => [x.name || label(x.id), ...(x.enchants ?? []).map((e) => `${label(e.id)} ${e.level}`), x.damage ? `usure ${x.damage}` : '', x.id].filter(Boolean).join('\n');
  return (
    <div class="inv">
      <For each={cells()}>{(x) => (
        <div class="inv-c" classList={{ full: !!x, magic: !!x?.enchants?.length }} title={x ? tip(x) : undefined}>
          <Show when={x}><span>{x!.name || label(x!.id)}</span><Show when={x!.count > 1}><b class="mono">{x!.count}</b></Show></Show>
        </div>
      )}</For>
    </div>
  );
}

function Top(props: { title: string; list?: Count[] | null; fmt?: (c: Count) => string }) {
  return (
    <Show when={props.list?.length}>
      <div class="col gap-3"><div class="eyebrow">{props.title}</div>
        <For each={props.list!.slice(0, 5)}>{(c) => <div class="row top-l"><span>{props.fmt ? props.fmt(c) : label(c.id)}</span><span class="right mono">{nb(c.value)}</span></div>}</For>
      </div>
    </Show>
  );
}

export function PlayerSheet(props: { id: string; name: string }) {
  const [res] = createResource(() => ({ id: props.id, name: props.name }), async (k) => {
    const { data, error } = await api.GET('/api/servers/{id}/players/{name}/profile', { params: { path: k } });
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const p = () => val(res);
  const d = () => p()?.data;
  const st = () => p()?.stats;
  const [tab, setTab] = createSignal<'inv' | 'stats' | 'adv'>('inv');
  const pos = (v?: number[] | null) => (v?.length === 3 ? v.map((n) => Math.round(n)).join(' ') : '—');
  const eq = () => ['head', 'chest', 'legs', 'feet', 'offhand'].map((k, i) => { const x = d()?.equipment[k]; return x ? { ...x, slot: i } : undefined; }).filter((x): x is Item => !!x);
  return (
    <div class="sheet">
      <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>
      <Show when={!p() && res.loading}><p class="faint">Lecture du monde…</p></Show>
      <Show when={p()}>
        <Show when={d() || st()} fallback={<p class="faint">Le monde ne contient encore rien sur ce joueur : Minecraft écrit ses données à sa déconnexion et à chaque sauvegarde.</p>}>
          <Show when={d()}>
            <div class="row wrap sheet-h">
              <span class="tag">{MODES[d()!.gameMode] ?? '?'}</span>
              <span>Vie <b class="mono">{nb(d()!.health)}/{nb(d()!.maxHealth)}</b></span><span>Faim <b class="mono">{d()!.food}/20</b></span><span>Niveau <b class="mono">{d()!.xpLevel}</b></span>
              <span>Position <b class="mono">{pos(d()!.pos)}</b> <span class="faint">{label(d()!.dimension || 'overworld')}</span></span>
              <Show when={d()!.deathPos}><span>Dernière mort <b class="mono">{pos(d()!.deathPos)}</b> <span class="faint">{label(d()!.deathDim || '')}</span></span></Show>
              <span class="right faint">au {new Date(d()!.savedAt).toLocaleString('fr-FR', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })}</span>
            </div>
          </Show>
          <div class="seg" role="tablist" aria-label="Fiche du joueur">
            <For each={[['inv', 'Inventaire'], ['stats', 'Statistiques'], ['adv', 'Progrès']] as const}>{([k, l]) => <button type="button" role="tab" aria-selected={tab() === k} class={tab() === k ? 'on' : ''} onClick={() => setTab(k)}>{l}</button>}</For>
          </div>
          <Show when={tab() === 'inv'}>
            <Show when={d()} fallback={<p class="faint">Inventaire inconnu.</p>}>
              <div class="col gap-6">
                <div class="eyebrow">Équipement (tête, torse, jambes, pieds, main gauche)</div><Slots items={eq()} count={5} />
                <div class="eyebrow">Inventaire</div><Slots items={d()!.inventory ?? []} count={27} from={9} /><Slots items={d()!.inventory ?? []} count={9} />
                <Show when={d()!.enderChest?.length}><div class="eyebrow">Coffre de l’Ender</div><Slots items={d()!.enderChest ?? []} count={27} /></Show>
              </div>
            </Show>
          </Show>
          <Show when={tab() === 'stats'}>
            <Show when={st()} fallback={<p class="faint">Aucune statistique.</p>}>
              <dl class="kpis">
                <div><dt>Temps de jeu</dt><dd>{nb(st()!.playSeconds / 3600)} h</dd></div><div><dt>Morts</dt><dd>{nb(st()!.deaths)}</dd></div>
                <div><dt>Créatures tuées</dt><dd>{nb(st()!.mobKills)}</dd></div><div><dt>Joueurs tués</dt><dd>{nb(st()!.playerKills)}</dd></div>
                <div><dt>Blocs minés</dt><dd>{nb(st()!.blocksMined)}</dd></div><div><dt>Distance</dt><dd>{nb(st()!.meters / 1000)} km</dd></div>
              </dl>
              <div class="grid-3">
                <Top title="Le plus miné" list={st()!.topMined} /><Top title="Le plus tué" list={st()!.topKilled} />
                <Top title="Déplacements (m)" list={st()!.distances} fmt={(c) => DIST[c.id] ?? label(c.id)} />
              </div>
            </Show>
          </Show>
          <Show when={tab() === 'adv'}>
            <p class="faint">{(p()!.advancements ?? []).length} accomplis · {p()!.inProgress} commencés</p>
            <div class="adv"><For each={p()!.advancements ?? []}>{(a) => <span class="tag" title={a.id}>{label(a.id)}{a.at ? ` · ${new Date(a.at).toLocaleDateString('fr-FR')}` : ''}</span>}</For></div>
          </Show>
        </Show>
      </Show>
    </div>
  );
}
