/* Espace « Automatisations » d'un serveur : une action simple ou une suite d'étapes, déclenchée à heure
   fixe, à intervalle, quand le serveur est vide, selon une expression cron ou sur un événement ;
   condition facultative sur les joueurs, préavis, exécution immédiate, historique. */
import { For, Index, Show, createResource, createSignal, onCleanup } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { can, type ServerDTO } from '../lib/fleet';
import { ConfirmButton, toast, val } from '../ui/bits';
import { Icon } from '../ui/Icon';
import type { IconName } from '../ui/icons-data';

type Auto = components['schemas']['AutomationDTO'];
type Body = components['schemas']['AutomationBody'];
type Step = components['schemas']['AutomationStep'];
type Run = components['schemas']['AutomationRunDTO'];
type Action = Body['action'];
type Trigger = Body['trigger'];
type EventInfo = { kind: string; label: string };

const ACTIONS: { k: Action; label: string; icon: IconName; perm: string }[] = [
  { k: 'restart', label: 'Redémarrer', icon: 'restart', perm: 'control' },
  { k: 'stop', label: 'Arrêter', icon: 'stop', perm: 'control' },
  { k: 'start', label: 'Démarrer', icon: 'play', perm: 'control' },
  { k: 'backup', label: 'Sauvegarder', icon: 'archive', perm: 'backup' },
  { k: 'command', label: 'Commande', icon: 'command', perm: 'console' },
  { k: 'steps', label: 'Suite d’étapes', icon: 'list', perm: '' },
];
const TRIGGERS: { k: Trigger; label: string }[] = [
  { k: 'daily', label: 'À heure fixe' },
  { k: 'interval', label: 'À intervalle' },
  { k: 'empty', label: 'Serveur vide' },
  { k: 'event', label: 'Sur événement' },
  { k: 'cron', label: 'Cron' },
];
/** Types d'étape proposés (power est décliné en trois). */
const STEP_KINDS: { k: string; label: string; icon: IconName; perm: string; make: () => Step }[] = [
  { k: 'say', label: 'Annonce', icon: 'send', perm: 'console', make: () => ({ type: 'say', message: '' }) },
  { k: 'wait', label: 'Attente', icon: 'pause', perm: '', make: () => ({ type: 'wait', seconds: 60 }) },
  { k: 'command', label: 'Commande', icon: 'command', perm: 'console', make: () => ({ type: 'command', command: '' }) },
  { k: 'restart', label: 'Redémarrer', icon: 'restart', perm: 'control', make: () => ({ type: 'power', action: 'restart' }) },
  { k: 'stop', label: 'Arrêter', icon: 'stop', perm: 'control', make: () => ({ type: 'power', action: 'stop' }) },
  { k: 'start', label: 'Démarrer', icon: 'play', perm: 'control', make: () => ({ type: 'power', action: 'start' }) },
  { k: 'backup', label: 'Sauvegarder', icon: 'archive', perm: 'backup', make: () => ({ type: 'backup' }) },
];
const stepKind = (s: Step) => STEP_KINDS.find((x) => x.k === (s.type === 'power' ? s.action : s.type)) ?? STEP_KINDS[0]!;
const PLAYERS: { k: NonNullable<Body['players']>; label: string }[] = [
  { k: 'any', label: 'toujours' },
  { k: 'online', label: 'seulement si des joueurs sont connectés' },
  { k: 'empty', label: 'seulement si personne n’est connecté' },
];
const DAYS = ['lun', 'mar', 'mer', 'jeu', 'ven', 'sam', 'dim'];
const EVERY = [15, 30, 60, 120, 180, 360, 720, 1440];
const IDLE = [5, 10, 15, 30, 60, 120];
const WARN = [0, 1, 5, 10, 15];
const WAITS = [5, 10, 30, 60, 120, 300, 600, 900, 1800, 3600];
const CRON_EX: [string, string][] = [
  ['0 */6 * * *', 'toutes les 6 heures'],
  ['30 3 * * 1', 'le lundi à 3 h 30'],
  ['0 9-23/2 * * *', 'toutes les 2 h, de 9 h à 23 h'],
  ['0 5 1 * *', 'le 1er du mois à 5 h'],
];

const dur = (m: number) => (m < 60 ? `${m} min` : m % 60 ? `${Math.floor(m / 60)} h ${m % 60}` : m === 1440 ? '24 h' : `${m / 60} h`);
const secs = (s: number) => (s < 60 ? `${s} s` : s % 60 ? `${Math.floor(s / 60)} min ${s % 60} s` : dur(s / 60));
const when = (ms: number) => new Date(ms).toLocaleString('fr-FR', { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
function until(ms: number) {
  const m = Math.round((ms - Date.now()) / 60_000);
  if (m <= 0) return 'imminent';
  if (m < 60) return `dans ${m} min`;
  if (m < 48 * 60) return `dans ${Math.floor(m / 60)} h${m % 60 ? ` ${m % 60}` : ''}`;
  return `dans ${Math.round(m / 1440)} j`;
}
function days(mask: number) {
  if (mask === 127) return 'tous les jours';
  if (mask === 31) return 'en semaine';
  if (mask === 96) return 'le week-end';
  return DAYS.filter((_, i) => mask & (1 << i)).join(', ');
}
function schedule(a: Auto, evs: EventInfo[]) {
  switch (a.trigger) {
    case 'daily': return `À ${a.at}, ${days(a.days)}`;
    case 'interval': return `Toutes les ${dur(a.everyMinutes)}`;
    case 'empty': return `Après ${dur(a.everyMinutes)} sans joueur`;
    case 'cron': return `Cron ${a.cron}`;
    default: return `Événement : ${(evs.find((e) => e.kind === a.event)?.label ?? a.event).toLowerCase()}`;
  }
}
function stepText(s: Step) {
  switch (s.type) {
    case 'say': return `annonce « ${s.message} »`;
    case 'wait': return `attente ${secs(s.seconds ?? 0)}`;
    case 'command': return `/${s.command}`;
    case 'backup': return 'sauvegarde';
    default: return stepKind(s).label.toLowerCase();
  }
}
const actionOf = (k: string) => ACTIONS.find((x) => x.k === k) ?? ACTIONS[0]!;

/** Droits nécessaires (miroir de l'API : union des droits des étapes). */
function mayRun(s: ServerDTO, a: { action: string; steps?: Step[] | null }) {
  if (a.action !== 'steps') return can(s, actionOf(a.action).perm);
  return (a.steps ?? []).every((x) => !stepKind(x).perm || can(s, stepKind(x).perm));
}

const TEMPLATES: { label: string; hint: string; body: Body }[] = [
  { label: 'Redémarrage nocturne', hint: 'Chaque nuit à 4 h, joueurs prévenus 5 min avant.',
    body: { name: 'Redémarrage nocturne', action: 'restart', trigger: 'daily', at: '04:00', days: 127, warnMinutes: 5, enabled: true } },
  { label: 'Maintenance complète', hint: 'Annonce, sauvegarde puis redémarrage, chaque lundi.',
    body: { name: 'Maintenance', action: 'steps', trigger: 'daily', at: '05:00', days: 1, enabled: true, steps: [
      { type: 'say', message: 'Maintenance dans 1 minute : sauvegarde puis redémarrage.' }, { type: 'wait', seconds: 60 },
      { type: 'backup' }, { type: 'power', action: 'restart' }] } },
  { label: 'Arrêt quand personne ne joue', hint: 'Libère la mémoire après 15 min sans joueur.',
    body: { name: 'Arrêt si vide', action: 'stop', trigger: 'empty', everyMinutes: 15, enabled: true } },
  { label: 'Relance après plantage', hint: 'Redémarre le serveur s’il plante.',
    body: { name: 'Relance après plantage', action: 'start', trigger: 'event', event: 'server.crashed', enabled: true } },
  { label: 'Annonce régulière', hint: 'Un message toutes les heures, s’il y a du monde.',
    body: { name: 'Annonce', action: 'command', command: 'say Pensez à voter pour le serveur !', trigger: 'interval', everyMinutes: 60, players: 'online', enabled: true } },
];

function StepsEditor(props: { s: ServerDTO; steps: Step[]; onChange: (s: Step[]) => void }) {
  const kinds = () => STEP_KINDS.filter((x) => !x.perm || can(props.s, x.perm));
  const put = (i: number, v: Step) => props.onChange(props.steps.map((x, j) => (j === i ? v : x)));
  const move = (i: number, d: number) => {
    const n = [...props.steps];
    [n[i], n[i + d]] = [n[i + d]!, n[i]!];
    props.onChange(n);
  };
  return (
    <div class="steps">
      <Index each={props.steps}>{(st, i) => (
        <div class="step">
          <span class="step-n mono">{i + 1}</span>
          <select class="input step-k" value={stepKind(st()).k} aria-label={`Type de l’étape ${i + 1}`}
            onChange={(e) => put(i, STEP_KINDS.find((x) => x.k === e.currentTarget.value)!.make())}>
            <For each={STEP_KINDS}>{(x) => <option value={x.k} disabled={!kinds().includes(x)}>{x.label}</option>}</For>
          </select>
          <div class="grow">
            <Show when={st().type === 'say'}>
              <input class="input" maxLength={200} placeholder="Message aux joueurs" value={st().message ?? ''} aria-label="Message"
                onInput={(e) => put(i, { ...st(), message: e.currentTarget.value })} />
            </Show>
            <Show when={st().type === 'command'}>
              <div class="input-wrap mono"><span class="faint">/</span>
                <input class="input mono" maxLength={200} placeholder="save-all" value={st().command ?? ''} aria-label="Commande"
                  onInput={(e) => put(i, { ...st(), command: e.currentTarget.value })} />
              </div>
            </Show>
            <Show when={st().type === 'wait'}>
              <select class="input" value={st().seconds ?? 60} aria-label="Durée" onChange={(e) => put(i, { ...st(), seconds: Number(e.currentTarget.value) })}>
                <For each={WAITS.includes(st().seconds ?? 60) ? WAITS : [...WAITS, st().seconds!].sort((a, b) => a - b)}>{(s) => <option value={s}>{secs(s)}</option>}</For>
              </select>
            </Show>
            <Show when={st().type === 'power' || st().type === 'backup'}>
              <span class="faint step-h">{st().type === 'backup' ? 'Attend qu’elle soit finie.' : 'Attend le nouvel état.'}</span>
            </Show>
          </div>
          <div class="row-actions">
            <button type="button" class="btn ghost sm icon" disabled={i === 0} aria-label="Monter" title="Monter" onClick={() => move(i, -1)}><Icon name="chevD" size="xs" class="flip" /></button>
            <button type="button" class="btn ghost sm icon" disabled={i === props.steps.length - 1} aria-label="Descendre" title="Descendre" onClick={() => move(i, 1)}><Icon name="chevD" size="xs" /></button>
            <button type="button" class="btn ghost sm icon" aria-label={`Retirer l’étape ${i + 1}`} title="Retirer" onClick={() => props.onChange(props.steps.filter((_, j) => j !== i))}><Icon name="x" size="xs" /></button>
          </div>
        </div>
      )}</Index>
      <Show when={props.steps.length < 20}>
        <div class="row wrap gap-6">
          <span class="faint">Ajouter :</span>
          <For each={kinds()}>{(x) => (
            <button type="button" class="chip" onClick={() => props.onChange([...props.steps, x.make()])}><Icon name={x.icon} size="xs" />{x.label}</button>
          )}</For>
        </div>
      </Show>
    </div>
  );
}

function Editor(props: { s: ServerDTO; init: Body; id?: string; events: EventInfo[]; onDone: (a?: Auto) => void }) {
  const [b, setB] = createSignal<Body>({ at: '04:00', days: 127, everyMinutes: 60, warnMinutes: 0, command: '', players: 'any', cron: '0 */6 * * *',
    event: 'server.crashed', ...props.init, steps: props.init.steps?.length ? props.init.steps : [{ type: 'say', message: '' }] });
  const [saving, setSaving] = createSignal(false);
  const set = <K extends keyof Body>(k: K, v: Body[K]) => setB({ ...b(), [k]: v });
  const allowed = () => ACTIONS.filter((x) => !x.perm || can(props.s, x.perm));
  const warnable = () => (b().action === 'restart' || b().action === 'stop') && b().trigger !== 'empty' && b().trigger !== 'event';
  async function save(e: SubmitEvent) {
    e.preventDefault();
    setSaving(true);
    const v = b();
    const body: Body = { ...v, everyMinutes: v.trigger === 'interval' || v.trigger === 'empty' ? v.everyMinutes : 0,
      steps: v.action === 'steps' ? v.steps : undefined, cron: v.trigger === 'cron' ? v.cron : undefined, event: v.trigger === 'event' ? v.event : undefined };
    const res = props.id
      ? await api.PUT('/api/servers/{id}/automations/{auto}', { params: { path: { id: props.s.id, auto: props.id } }, body })
      : await api.POST('/api/servers/{id}/automations', { params: { path: { id: props.s.id } }, body });
    setSaving(false);
    if (res.error) return toast(problemMessage(res.error), true);
    toast(props.id ? 'Automatisation modifiée' : 'Automatisation créée');
    props.onDone(res.data);
  }
  return (
    <form class="auto-ed" onSubmit={save}>
      <div class="field">
        <div><label for="a-name">Nom</label></div>
        <div class="ctl"><input id="a-name" class="input" maxLength={48} value={b().name} onInput={(e) => set('name', e.currentTarget.value)} /></div>
      </div>
      <div class="field">
        <div><label>Quand</label><div class="hint">Les heures suivent le fuseau de l’instance.</div></div>
        <div class="ctl col gap-6">
          <div class="seg wrap" role="radiogroup" aria-label="Déclencheur">
            <For each={TRIGGERS}>{(x) => (
              <button type="button" role="radio" aria-checked={b().trigger === x.k} class={b().trigger === x.k ? 'on' : ''} onClick={() => {
                const next: Body = { ...b(), trigger: x.k };
                if (x.k === 'empty') { next.everyMinutes = 15; next.players = 'any'; if (next.action === 'start' || next.action === 'restart') next.action = 'stop'; }
                if (x.k === 'interval' && (next.everyMinutes ?? 0) < 15) next.everyMinutes = 60;
                setB(next);
              }}>{x.label}</button>
            )}</For>
          </div>
          <Show when={b().trigger === 'daily'}>
            <div class="row wrap">
              <input class="input mono auto-time" type="time" value={b().at} onInput={(e) => set('at', e.currentTarget.value)} aria-label="Heure" />
              <div class="chips">
                <For each={DAYS}>{(d, i) => {
                  const on = () => ((b().days ?? 127) & (1 << i())) !== 0;
                  return <button type="button" class="chip" classList={{ on: on() }} aria-pressed={on()} onClick={() => set('days', (b().days ?? 127) ^ (1 << i()))}>{d}</button>;
                }}</For>
              </div>
            </div>
          </Show>
          <Show when={b().trigger === 'interval'}>
            <select class="input" value={b().everyMinutes} onChange={(e) => set('everyMinutes', Number(e.currentTarget.value))} aria-label="Intervalle">
              <For each={EVERY.includes(b().everyMinutes ?? 60) ? EVERY : [...EVERY, b().everyMinutes!].sort((x, y) => x - y)}>{(m) => <option value={m}>toutes les {dur(m)}</option>}</For>
            </select>
          </Show>
          <Show when={b().trigger === 'empty'}>
            <select class="input" value={b().everyMinutes} onChange={(e) => set('everyMinutes', Number(e.currentTarget.value))} aria-label="Durée sans joueur">
              <For each={IDLE}>{(m) => <option value={m}>après {dur(m)} sans joueur</option>}</For>
            </select>
          </Show>
          <Show when={b().trigger === 'event'}>
            <select class="input" value={b().event} onChange={(e) => set('event', e.currentTarget.value)} aria-label="Événement">
              <For each={props.events}>{(ev) => <option value={ev.kind}>{ev.label}</option>}</For>
            </select>
            <span class="hint">Au plus une fois par minute.</span>
          </Show>
          <Show when={b().trigger === 'cron'}>
            <input class="input mono" maxLength={100} value={b().cron ?? ''} aria-label="Expression cron" placeholder="minute heure jour mois jour-semaine"
              onInput={(e) => set('cron', e.currentTarget.value)} />
            <div class="row wrap gap-6">
              <For each={CRON_EX}>{([ex, label]) => (
                <button type="button" class="chip" classList={{ on: b().cron?.trim() === ex }} title={label} onClick={() => set('cron', ex)}><span class="mono">{ex}</span></button>
              )}</For>
            </div>
            <span class="hint">Minute, heure, jour du mois, mois, jour de la semaine (0 = dimanche). 5 minutes d’écart au moins.</span>
          </Show>
        </div>
      </div>
      <div class="field">
        <div><label>Action</label></div>
        <div class="ctl col gap-6">
          <div class="seg wrap" role="radiogroup" aria-label="Action">
            <For each={allowed()}>{(x) => (
              <button type="button" role="radio" aria-checked={b().action === x.k} class={b().action === x.k ? 'on' : ''}
                disabled={b().trigger === 'empty' && (x.k === 'start' || x.k === 'restart')} onClick={() => set('action', x.k)}>
                <Icon name={x.icon} size="xs" />{x.label}
              </button>
            )}</For>
          </div>
          <Show when={b().action === 'command'}>
            <div class="input-wrap mono"><span class="faint">/</span>
              <input class="input mono" maxLength={200} placeholder="say Bonjour à tous" value={b().command ?? ''} aria-label="Commande"
                onInput={(e) => set('command', e.currentTarget.value)} />
            </div>
          </Show>
          <Show when={b().action === 'steps'}>
            <StepsEditor s={props.s} steps={b().steps ?? []} onChange={(s) => set('steps', s)} />
          </Show>
        </div>
      </div>
      <Show when={warnable()}>
        <div class="field">
          <div><label>Préavis</label><div class="hint">Message dans le jeu avant l’action, puis à 1 min et 10 s.</div></div>
          <div class="ctl">
            <select class="input" value={b().warnMinutes ?? 0} onChange={(e) => set('warnMinutes', Number(e.currentTarget.value))} aria-label="Préavis">
              <For each={WARN}>{(m) => <option value={m}>{m === 0 ? 'aucun' : `${m} min`}</option>}</For>
            </select>
          </div>
        </div>
      </Show>
      <Show when={b().trigger !== 'empty'}>
        <div class="field">
          <div><label>Condition</label><div class="hint">Vérifiée au moment d’exécuter ; sinon le passage est ignoré.</div></div>
          <div class="ctl">
            <select class="input" value={b().players ?? 'any'} onChange={(e) => set('players', e.currentTarget.value as Body['players'])} aria-label="Condition sur les joueurs">
              <For each={PLAYERS}>{(p) => <option value={p.k}>Exécuter {p.label}</option>}</For>
            </select>
          </div>
        </div>
      </Show>
      <div class="row">
        <button class="btn ghost sm right" type="button" onClick={() => props.onDone()}>Annuler</button>
        <button class="btn primary sm" type="submit" disabled={saving() || !b().name.trim()}>{props.id ? 'Enregistrer' : 'Créer'}</button>
      </div>
    </form>
  );
}

function History(props: { s: ServerDTO; a: Auto }) {
  const [runs] = createResource(() => [props.a.id, props.a.lastRunAt] as const, async ([auto]) => {
    const { data, error } = await api.GET('/api/servers/{id}/automations/{auto}/runs', { params: { path: { id: props.s.id, auto } } });
    if (error) throw new Error(problemMessage(error));
    return data.runs ?? [];
  });
  const label = (r: Run) => (r.status === 'ok' ? 'OK' : r.status === 'failed' ? 'Échec' : 'Ignorée');
  return (
    <div class="auto-hist">
      <Show when={runs.error}><div class="note err">{String(runs.error?.message ?? runs.error)}</div></Show>
      <Show when={val(runs) && !val(runs)!.length}><p class="faint">Aucune exécution pour l’instant.</p></Show>
      <For each={val(runs) ?? []}>{(r) => (
        <details class="run">
          <summary>
            <span class={`tag${r.status === 'ok' ? ' ok' : r.status === 'failed' ? ' err' : ''}`}>{label(r)}</span>
            <span>{when(r.at)}</span>
            <span class="faint">{r.reason}{r.durationMs >= 1000 ? ` · ${secs(Math.round(r.durationMs / 1000))}` : ''}</span>
            <span class="faint auto-detail">{r.detail.split('\n')[0]}</span>
          </summary>
          <Show when={r.detail.includes('\n')}><pre class="mono">{r.detail.slice(r.detail.indexOf('\n') + 1)}</pre></Show>
        </details>
      )}</For>
    </div>
  );
}

export function Automations(props: { s: ServerDTO }) {
  const [res, { refetch, mutate }] = createResource(() => props.s.id, async (id) => {
    const { data, error } = await api.GET('/api/servers/{id}/automations', { params: { path: { id } } });
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const list = () => (res.error ? [] : res.latest?.automations ?? []);
  const evs = () => val(res)?.events ?? [];
  const [edit, setEdit] = createSignal<{ id?: string; init: Body }>();
  const [hist, setHist] = createSignal<string>();
  const [ideas, setIdeas] = createSignal(false);
  // les « dans 3 h » et résultats se rafraîchissent
  const iv = window.setInterval(() => void refetch(), 30_000);
  // une automatisation en cours : suivi rapproché jusqu'à la fin
  const fast = window.setInterval(() => { if (list().some((a) => a.running)) void refetch(); }, 3_000);
  onCleanup(() => { clearInterval(iv); clearInterval(fast); });
  const anyRight = () => ACTIONS.some((x) => x.perm && can(props.s, x.perm));

  async function toggle(a: Auto) {
    const body: Body = { ...toBody(a), enabled: !a.enabled };
    const { data, error } = await api.PUT('/api/servers/{id}/automations/{auto}', { params: { path: { id: props.s.id, auto: a.id } }, body });
    if (error) return toast(problemMessage(error), true);
    mutate((d) => (d ? { ...d, automations: (d.automations ?? []).map((x) => (x.id === a.id ? data : x)) } : d));
  }
  async function run(a: Auto) {
    const { error } = await api.POST('/api/servers/{id}/automations/{auto}/run', { params: { path: { id: props.s.id, auto: a.id } } });
    if (error) return toast(problemMessage(error), true);
    toast(`« ${a.name} » lancée`);
    window.setTimeout(() => void refetch(), 1500);
  }
  async function remove(a: Auto) {
    const { error } = await api.DELETE('/api/servers/{id}/automations/{auto}', { params: { path: { id: props.s.id, auto: a.id } } });
    if (error) return toast(problemMessage(error), true);
    toast('Automatisation supprimée');
    void refetch();
  }
  const done = () => { setEdit(); void refetch(); };

  return (
    <section class="panel">
      <div class="panel-h">
        <h3>Automatisations</h3><span class="sub">fuseau {val(res)?.timeZone ?? '…'}</span>
        <Show when={anyRight() && !edit()}>
          <div class="right row">
            <Show when={list().length}><button class={`btn ghost${ideas() ? ' on' : ''}`} type="button" aria-pressed={ideas()} onClick={() => setIdeas(!ideas())}><Icon name="wand" size="sm" />Modèles</button></Show>
            <button class="btn primary" onClick={() => setEdit({ init: { name: '', action: allowedFirst(props.s), trigger: 'daily', at: '04:00', days: 127, enabled: true } })}>
              <Icon name="plus" size="sm" />Nouvelle automatisation
            </button>
          </div>
        </Show>
      </div>
      <div class="panel-b col gap-10">
        <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>
        <Show when={val(res)?.timeZone === 'UTC'}>
          <div class="note">Les heures sont en UTC. Pour votre heure locale, définissez <span class="mono">TZ</span> (par ex. <span class="mono">TZ=Europe/Paris</span>) dans le fichier <span class="mono">.env</span> de Craftarr puis redémarrez-le.</div>
        </Show>
        <Show when={edit() && !edit()!.id}><Editor s={props.s} init={edit()!.init} events={evs()} onDone={done} /></Show>
        <Show when={(!list().length || ideas()) && !edit() && val(res)}>
          <div class="auto-empty">
            <p class="faint">{list().length ? 'Quelques idées :' : 'Aucune automatisation. Quelques idées :'}</p>
            <div class="auto-tpl">
              <For each={TEMPLATES.filter((x) => mayRun(props.s, x.body))}>{(x) => (
                <button class="tpl" type="button" onClick={() => { setIdeas(false); setEdit({ init: x.body }); }}>
                  <Icon name={actionOf(x.body.action).icon} size="sm" /><strong>{x.label}</strong><span class="faint">{x.hint}</span>
                </button>
              )}</For>
            </div>
            <Show when={!anyRight()}><p class="faint">Il vous faut le droit de démarrer et arrêter, de sauvegarder ou la console pour en créer.</p></Show>
          </div>
        </Show>
        <div class="autos">
          <For each={list()}>{(a) => (
            <>
              <div class="auto-row" classList={{ off: !a.enabled }}>
                <span class="auto-ic"><Icon name={a.trigger === 'event' ? 'bolt' : actionOf(a.action).icon} size="sm" /></span>
                <div class="col grow">
                  <strong>{a.name}</strong>
                  <span class="faint">
                    {schedule(a, evs())} · {a.action === 'command' ? <span class="mono">/{a.command}</span>
                      : a.action === 'steps' ? `${(a.steps ?? []).length} étape${(a.steps ?? []).length > 1 ? 's' : ''}`
                      : actionOf(a.action).label.toLowerCase()}
                    {a.warnMinutes ? ` · préavis ${a.warnMinutes} min` : ''}
                    {a.players === 'online' ? ' · si des joueurs sont là' : a.players === 'empty' ? ' · si personne n’est là' : ''}
                  </span>
                  <Show when={a.action === 'steps'}>
                    <ol class="auto-steps">
                      <For each={a.steps ?? []}>{(st) => <li>{stepText(st)}</li>}</For>
                    </ol>
                  </Show>
                  <span class="auto-st">
                    <Show when={a.running}><span class="tag">En cours…</span></Show>
                    <Show when={a.enabled && a.nextAt}><span>Prochaine : {when(a.nextAt!)} <span class="faint">({until(a.nextAt!)})</span></span></Show>
                    <Show when={a.enabled && a.trigger === 'empty'}><span class="faint">Surveille les joueurs connectés</span></Show>
                    <Show when={a.lastRunAt}>
                      <span class={`tag${a.lastOk ? ' ok' : ' err'}`} title={a.lastDetail}>{a.lastOk ? 'OK' : 'Échec'} · {when(a.lastRunAt!)}</span>
                      <span class="faint auto-detail">{a.lastDetail.split('\n')[0]}</span>
                    </Show>
                    <button type="button" class="linkish" aria-expanded={hist() === a.id} onClick={() => setHist(hist() === a.id ? undefined : a.id)}>
                      {hist() === a.id ? 'Masquer l’historique' : 'Historique'}
                    </button>
                  </span>
                </div>
                <Show when={mayRun(props.s, a)}>
                  <div class="row-actions">
                    <button type="button" class={`switch${a.enabled ? ' on' : ''}`} role="switch" aria-checked={a.enabled} aria-label={`Activer ${a.name}`} onClick={() => void toggle(a)} />
                    <ConfirmButton label="Exécuter" confirm="Maintenant ?" icon="play" onConfirm={() => void run(a)} />
                    <button class="btn ghost sm icon" aria-label={`Modifier ${a.name}`} title="Modifier" onClick={() => setEdit({ id: a.id, init: toBody(a) })}><Icon name="sliders" size="sm" /></button>
                    <ConfirmButton label="" confirm="Supprimer" icon="trash" onConfirm={() => void remove(a)} />
                  </div>
                </Show>
              </div>
              <Show when={hist() === a.id}><History s={props.s} a={a} /></Show>
              <Show when={edit()?.id === a.id}><Editor s={props.s} id={a.id} init={edit()!.init} events={evs()} onDone={done} /></Show>
            </>
          )}</For>
        </div>
      </div>
    </section>
  );
}

function allowedFirst(s: ServerDTO): Action {
  return (ACTIONS.find((x) => x.perm && can(s, x.perm)) ?? ACTIONS[0]!).k;
}

/** Corps d'API d'une automatisation existante (l'API refuse les champs inconnus). */
function toBody(a: Auto): Body {
  return { name: a.name, action: a.action, command: a.command, steps: a.action === 'steps' ? a.steps ?? [] : undefined, trigger: a.trigger,
    at: a.at, days: a.days, everyMinutes: a.everyMinutes, cron: a.cron || undefined, event: a.event || undefined, players: a.players,
    warnMinutes: a.warnMinutes, enabled: a.enabled };
}
