/* Historique d'un joueur : ses sessions avec leur bilan, ce qu'il a dit et fait, ses morts, ses succès et les
   actions des administrateurs, du plus récent au plus ancien. */
import { For, Show, createEffect, createMemo, createSignal, on, onCleanup } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { COUNTERS, DIST, MODES, label, meters, nb, span } from '../lib/gamestats';
import { Icon } from './Icon';
import type { IconName } from './icons-data';

type Ev = components['schemas']['HistoryEvent'];
type Did = components['schemas']['Did'];
type Group = components['schemas']['Group'];
type Count = components['schemas']['Count'];
type Kind = Ev['type'];

const FAMILIES: { k: string; label: string; types: Kind[] }[] = [
  { k: 'session', label: 'Sessions', types: ['join', 'leave'] },
  { k: 'chat', label: 'Messages', types: ['chat', 'me'] },
  { k: 'command', label: 'Commandes', types: ['command', 'result'] },
  { k: 'fight', label: 'Morts et combats', types: ['death', 'kill'] },
  { k: 'adv', label: 'Succès', types: ['advancement'] },
  { k: 'admin', label: 'Modération', types: ['admin'] },
];
const ICON: Record<Kind, IconName> = { join: 'play', leave: 'stop', chat: 'send', me: 'send', command: 'command', result: 'chevR', advancement: 'crown', death: 'alert', kill: 'bolt', admin: 'shield' };
const ACTIONS: Record<string, string> = {
  whitelist: 'Ajouté à la liste blanche', unwhitelist: 'Retiré de la liste blanche', op: 'Nommé opérateur', deop: 'N’est plus opérateur',
  ban: 'Banni', pardon: 'Gracié', kick: 'Expulsé', msg: 'Message privé reçu',
};
const PAGE = 100;

/** Raison donnée par le jeu à la fin d'une session. */
function reason(e: Ev) {
  if (e.data.lost) return 'le serveur s’est arrêté sans prévenir';
  const r = e.detail;
  if (!r || r === 'Disconnected') return '';
  if (/^Timed out/i.test(r)) return 'connexion perdue';
  if (/^Server closed/i.test(r)) return 'arrêt du serveur';
  return r;
}

/** Cause d'une mort. Une cause inconnue (mod, plugin) reste telle que le jeu l'écrit. */
function cause(e: Ev) {
  const t = e.detail, by = / by (.+?)(?: (?:using|with) \[?(.+?)\]?)?$/.exec(t);
  const who = by?.[1] ?? '', arm = by?.[2] ? ` (${by[2]})` : '';
  if (/^was (slain|killed)/.test(t) && who) return `Tué par ${who}${arm}`;
  if (/^was shot/.test(t) && who) return `Abattu à distance par ${who}${arm}`;
  if (/^was blown up/.test(t) && who) return `Tué dans une explosion causée par ${who}${arm}`;
  if (/^was fireballed/.test(t) && who) return `Tué par une boule de feu de ${who}${arm}`;
  if (/^blew up/.test(t)) return 'Mort dans une explosion';
  if (/^drowned/.test(t)) return 'Noyé';
  if (/^(fell out of the world|left the confines)/.test(t)) return 'Tombé dans le vide';
  if (/^(fell|hit the ground|was doomed to fall)/.test(t)) return 'Mort d’une chute';
  if (/^tried to swim in lava/.test(t)) return 'Mort dans la lave';
  if (/^(burned|went up in flames|walked into fire|was burn)/.test(t)) return 'Mort brûlé';
  if (/^suffocated/.test(t)) return 'Étouffé dans un mur';
  if (/^starved/.test(t)) return 'Mort de faim';
  if (/^froze|^was frozen/.test(t)) return 'Mort de froid';
  if (/^was struck by lightning/.test(t)) return 'Foudroyé';
  if (/^experienced kinetic/.test(t)) return 'Écrasé en élytres';
  if (/^was killed$/.test(t)) return 'Tué par une commande';
  if (/^died$/.test(t)) return 'Mort';
  return label(t);
}

const sum = (d: Did) => [
  d.mined.total ? (d.mined.total > 1 ? `${nb(d.mined.total)} blocs minés` : '1 bloc miné') : '',
  d.killed.total ? (d.killed.total > 1 ? `${nb(d.killed.total)} créatures tuées` : '1 créature tuée') : '',
  d.crafted.total ? (d.crafted.total > 1 ? `${nb(d.crafted.total)} objets fabriqués` : '1 objet fabriqué') : '',
  d.meters ? `${meters(d.meters)} parcourus` : '',
  d.deaths ? (d.deaths > 1 ? `${nb(d.deaths)} morts` : '1 mort') : '',
].filter(Boolean);

function Top(props: { title: string; g?: Group; list?: Count[] | null; name?: (id: string) => string; fmt?: (v: number) => string }) {
  const list = () => props.g?.top ?? props.list ?? [];
  const [all, setAll] = createSignal(false);
  return (
    <Show when={list().length}>
      <div class="col gap-3"><div class="eyebrow">{props.title}<Show when={props.g}> · {nb(props.g!.total)}</Show></div>
        <For each={all() ? list() : list().slice(0, 6)}>{(c) => <div class="row top-l"><span>{(props.name ?? label)(c.id)}</span><span class="right mono">{(props.fmt ?? nb)(c.value)}</span></div>}</For>
        <Show when={list().length > 6}><button type="button" class="linkish top-l" onClick={() => setAll(!all())}>{all() ? 'Réduire' : `Voir les ${list().length}`}</button></Show>
      </div>
    </Show>
  );
}

function Report(props: { d: Did }) {
  const d = () => props.d;
  return (
    <div class="ph-did">
      <Top title="Miné" g={d().mined} /><Top title="Utilisé ou posé" g={d().used} /><Top title="Fabriqué" g={d().crafted} />
      <Top title="Ramassé" g={d().pickedUp} /><Top title="Jeté" g={d().dropped} /><Top title="Outils cassés" g={d().broken} />
      <Top title="Tué" g={d().killed} /><Top title="Tué par" g={d().killedBy} />
      <Top title="Déplacements" list={d().distances} name={(k) => DIST[k] ?? label(k)} fmt={meters} />
      <Top title="Autres actions" list={d().other} name={(k) => COUNTERS[k] ?? label(k)} />
      <Show when={d().damageDealt || d().damageTaken}>
        <div class="col gap-3"><div class="eyebrow">Dégâts (points de vie)</div>
          <div class="row top-l"><span>Infligés</span><span class="right mono">{nb(d().damageDealt)}</span></div>
          <div class="row top-l"><span>Subis</span><span class="right mono">{nb(d().damageTaken)}</span></div>
        </div>
      </Show>
    </div>
  );
}

/** Résumé d'une session, dépliable quand le jeu a donné ses statistiques. */
function Summary(props: { d?: Did; empty: string }) {
  const [open, setOpen] = createSignal(false);
  return (
    <Show when={props.d} fallback={<span class="faint ph-sum">{props.empty}</span>}>
      <button type="button" class="linkish ph-sum" aria-expanded={open()} onClick={() => setOpen(!open())}>
        <Icon name={open() ? 'chevD' : 'chevR'} size="xs" />{sum(props.d!).join(' · ') || 'Voir le détail'}
      </button>
      <Show when={open()}><Report d={props.d!} /></Show>
    </Show>
  );
}

const hour = (ms: number) => new Date(ms).toLocaleTimeString('fr-FR', { hour: '2-digit', minute: '2-digit', second: '2-digit' });
const day = (ms: number) => new Date(ms).toLocaleDateString('fr-FR', { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' });
/** « [world]1.5, 64.0, -3.2 » → « 1 64 -3 ». */
const spot = (p: string) => p.replace(/^\[.*?\]/, '').split(',').map((v) => Math.floor(Number(v))).join(' ');

function Row(props: { e: Ev; res?: string }) {
  const e = () => props.e, d = () => props.e.data;
  return (
    <li class={`ph-${e().type}`}>
      <time class="mono faint">{hour(e().at)}</time>
      <span class="ph-i"><Icon name={ICON[e().type]} size="xs" /></span>
      <div class="ph-main">
        <Show when={e().type === 'join'}>
          <strong>Arrivée</strong>
          <Show when={d().pos}> <span class="faint">· position <span class="mono">{spot(d().pos!)}</span></span></Show>
          <Show when={d().ip}> <span class="faint">· IP <span class="mono">{d().ip}</span></span></Show>
        </Show>
        <Show when={e().type === 'leave'}>
          <div><strong>Départ</strong>
            <Show when={d().durationMs}> après {span(d().durationMs!)}</Show>
            <Show when={reason(e())}><span class="faint"> · {reason(e())}</span></Show>
            <Show when={d().end}><span class="faint"> · en <span class="mono">{(d().end!.pos ?? []).map((v) => Math.floor(v)).join(' ')}</span> ({label(d().end!.dimension || 'overworld')}), niveau {d().end!.xpLevel}, {(MODES[d().end!.gameMode] ?? '?').toLowerCase()}</span></Show>
          </div>
          <Show when={!d().lost && d().durationMs}><Summary d={d().did} empty="Pas de statistiques pour cette session." /></Show>
        </Show>
        <Show when={e().type === 'chat'}><q>{e().detail}</q></Show>
        <Show when={e().type === 'me'}><em>{e().detail}</em></Show>
        <Show when={e().type === 'command'}><span class="mono">{e().detail}</span><Show when={props.res}><div class="faint">{props.res}</div></Show></Show>
        <Show when={e().type === 'result'}><span class="faint">{e().detail}</span></Show>
        <Show when={e().type === 'advancement'}>{d().level === 'challenge' ? 'Défi relevé' : d().level === 'goal' ? 'Objectif atteint' : 'Succès obtenu'} : <strong>{e().detail}</strong></Show>
        <Show when={e().type === 'death'}><span title={e().detail}>{cause(e())}</span></Show>
        <Show when={e().type === 'kill'}>A tué <strong>{e().detail}</strong><Show when={d().with}> ({d().with})</Show></Show>
        <Show when={e().type === 'admin'}>{ACTIONS[d().action ?? ''] ?? d().action}<Show when={e().detail}> : {e().detail}</Show><Show when={d().by}><span class="faint"> · par {d().by}</span></Show></Show>
      </div>
    </li>
  );
}

export function PlayerHistory(props: { id: string; name: string }) {
  const [fam, setFam] = createSignal('');
  const [q, setQ] = createSignal('');
  const [until, setUntil] = createSignal('');
  const [evs, setEvs] = createSignal<Ev[]>([]);
  const [info, setInfo] = createSignal<components['schemas']['History']>();
  const [more, setMore] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  const [err, setErr] = createSignal('');

  const counts = () => info()?.counts ?? {};
  const count = (types: Kind[]) => types.reduce((n, t) => n + (t === 'result' ? 0 : counts()[t] ?? 0), 0);
  let seq = 0;
  async function load(mode: 'new' | 'more' | 'refresh') {
    if (mode === 'refresh' && (busy() || document.hidden)) return;
    const n = ++seq, last = evs().at(-1);
    if (mode !== 'refresh') setBusy(true);
    const { data, error } = await api.GET('/api/servers/{id}/players/{name}/history', {
      params: { path: { id: props.id, name: props.name }, query: {
        types: FAMILIES.find((f) => f.k === fam())?.types, q: q().trim() || undefined, limit: PAGE,
        until: until() ? new Date(`${until()}T23:59:59.999`).getTime() : undefined,
        ...(mode === 'more' && last ? { before: last.at, beforeId: last.id } : {}),
      } },
      querySerializer: { array: { style: 'form', explode: false } },
    }).catch((e: unknown) => ({ data: undefined, error: e }));
    if (n !== seq) return;
    setBusy(false);
    if (!data) { if (mode !== 'refresh') setErr(problemMessage(error)); return; }
    setErr('');
    setInfo(data);
    const got = data.events ?? [];
    if (mode === 'more') { setEvs([...evs(), ...got]); setMore(data.more); return; }
    if (mode === 'new') { setEvs(got); setMore(data.more); return; }
    // rafraîchissement : les lignes inchangées gardent leur place (et leur détail déplié)
    const old = new Map(evs().map((e) => [e.id, e])), low = got.at(-1);
    const kept = got.map((e) => { const o = old.get(e.id); return o && JSON.stringify(o) === JSON.stringify(e) ? o : e; });
    const ids = new Set(got.map((e) => e.id));
    setEvs([...kept, ...evs().filter((e) => !ids.has(e.id) && low && (e.at < low.at || (e.at === low.at && e.id < low.id)))]);
    if (evs().length <= PAGE) setMore(data.more);
  }
  let t: number | undefined;
  createEffect(on([fam, until], () => void load('new')));
  createEffect(on(q, () => { clearTimeout(t); t = window.setTimeout(() => void load('new'), 300); }, { defer: true }));
  const live = window.setInterval(() => void load('refresh'), 8000);
  onCleanup(() => { clearInterval(live); clearTimeout(t); seq++; });

  /** Réponse du jeu à une commande : montrée avec elle. */
  const answers = createMemo(() => {
    const by = new Map<number, string>(), used = new Set<number>(), l = evs();
    l.forEach((e, i) => {
      if (e.type !== 'result') return;
      const c = l.slice(i + 1, i + 6).find((x) => x.type === 'command' && !by.has(x.id));
      if (c && e.at - c.at < 1000) { by.set(c.id, e.detail); used.add(e.id); }
    });
    return { by, used };
  });
  const days = () => {
    const out: { day: string; items: Ev[] }[] = [];
    for (const e of evs()) {
      if (answers().used.has(e.id)) continue;
      const d = day(e.at);
      if (out.at(-1)?.day !== d) out.push({ day: d, items: [] });
      out.at(-1)!.items.push(e);
    }
    return out;
  };
  const rows = () => days().flatMap((d) => [d.day, ...d.items] as (string | Ev)[]);
  const filtered = () => !!(fam() || q().trim() || until());

  return (
    <div class="col gap-10 ph">
      <Show when={info()?.current}>
        <div class="ph-now">
          <div><span class="tag ok">En ligne</span> depuis {span(Date.now() - info()!.current!.since)}<Show when={info()!.current!.asOf}><span class="faint"> · statistiques à {hour(info()!.current!.asOf!)}</span></Show></div>
          <Summary d={info()!.current!.did} empty="Le bilan apparaît dès la prochaine sauvegarde du monde." />
        </div>
      </Show>
      <div class="row wrap">
        <div class="chips">
          <For each={FAMILIES}>{(f) => <Show when={count(f.types) || fam() === f.k}>
            <button type="button" class="chip" classList={{ on: fam() === f.k }} aria-pressed={fam() === f.k} onClick={() => setFam(fam() === f.k ? '' : f.k)}>{f.label} <span class="faint">{nb(count(f.types))}</span></button>
          </Show>}</For>
        </div>
        <div class="right row wrap">
          <div class="input-wrap"><Icon name="search" size="sm" /><input class="input" type="search" placeholder="Rechercher…" value={q()} onInput={(e) => setQ(e.currentTarget.value)} aria-label="Rechercher dans l’historique" /></div>
          <label class="row faint">Jusqu’au <input class="input ph-date" type="date" value={until()} onChange={(e) => setUntil(e.currentTarget.value)} /></label>
        </div>
      </div>
      <Show when={err()}><div class="note err">{err()}</div></Show>
      <Show when={info() && !busy() && !evs().length && !err()}>
        <p class="faint">{filtered() ? 'Rien ne correspond à ces filtres.' : 'Rien d’enregistré pour l’instant. L’historique se remplit dès que ce joueur est sur le serveur.'}</p>
      </Show>
      <ul class="ph-list">
        <For each={rows()}>{(r) => (typeof r === 'string' ? <li class="ph-day">{r}</li> : <Row e={r} res={answers().by.get(r.id)} />)}</For>
      </ul>
      <Show when={more()}><button class="btn" type="button" disabled={busy()} onClick={() => void load('more')}>{busy() ? 'Chargement…' : 'Plus ancien'}</button></Show>
    </div>
  );
}
