/* Espace « Joueurs » : en ligne (en direct), historique, liste blanche, opérateurs, bannis.
   Serveur en marche : effet immédiat par RCON ; arrêté : les fichiers de listes sont modifiés. */
import { dec } from '../lib/num';
import { For, Show, createMemo, createResource, createSignal } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { can, type ServerDTO } from '../lib/fleet';
import { ConfirmButton, toast } from '../ui/bits';
import { Head } from '../ui/fx';
import { HourBars } from '../ui/Chart';
import { PlayerSheet } from '../ui/profile';
import { metrics } from '../lib/metrics';
import { Icon } from '../ui/Icon';

type Player = components['schemas']['Player'];
type Action = 'whitelist' | 'unwhitelist' | 'op' | 'deop' | 'ban' | 'pardon' | 'kick' | 'msg';

const TABS = [
  { k: 'online', label: 'En ligne', f: (p: Player) => p.online },
  { k: 'all', label: 'Tous', f: () => true },
  { k: 'wl', label: 'Liste blanche', f: (p: Player) => p.whitelisted },
  { k: 'op', label: 'Opérateurs', f: (p: Player) => p.op },
  { k: 'ban', label: 'Bannis', f: (p: Player) => p.banned },
] as const;
const DONE: Record<Action, string> = {
  whitelist: 'ajouté à la liste blanche', unwhitelist: 'retiré de la liste blanche', op: 'est maintenant opérateur', deop: 'n’est plus opérateur',
  ban: 'banni', pardon: 'n’est plus banni', kick: 'expulsé', msg: 'a reçu le message',
};

function since(ms: number) {
  const m = Math.floor((Date.now() - ms) / 60000);
  return m < 1 ? 'à l’instant' : m < 60 ? `${m} min` : `${Math.floor(m / 60)} h ${String(m % 60).padStart(2, '0')}`;
}
function playtime(ms: number) {
  const h = ms / 3_600_000;
  return h < 1 ? `${Math.round(ms / 60000)} min` : `${dec(h, h < 10 ? 1 : 0)} h`;
}
const day = (ms?: number) => (ms ? new Date(ms).toLocaleDateString('fr-FR', { day: 'numeric', month: 'short', year: 'numeric' }) : '—');

export function Players(props: { s: ServerDTO }) {
  const up = () => props.s.status.state === 'running';
  // la liste suit les arrivées et départs publiés en direct
  const key = () => ({ id: props.s.id, on: (props.s.status.players?.names ?? []).join(','), up: up(), t: tick() });
  const [tick, setTick] = createSignal(0);
  const [res] = createResource(key, async (k) => {
    const { data, error } = await api.GET('/api/servers/{id}/players', { params: { path: { id: k.id } } });
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const data = () => (res.error ? undefined : res.latest);
  const all = () => data()?.players ?? [];
  const [tab, setTab] = createSignal<string>(up() ? 'online' : 'all');
  const [q, setQ] = createSignal('');
  const [add, setAdd] = createSignal('');
  const [msgTo, setMsgTo] = createSignal('');
  const [msg, setMsg] = createSignal('');
  const list = createMemo(() => {
    const t = TABS.find((x) => x.k === tab()) ?? TABS[1];
    const term = q().trim().toLowerCase();
    return all().filter((p) => t.f(p) && (!term || p.name.toLowerCase().includes(term)));
  });
  const [sheet, setSheet] = createSignal('');
  const [hist] = createResource(() => props.s.id, (id) => metrics(id, '30d'));
  const points = () => (hist.error ? [] : hist.latest?.points ?? []);
  const hours = createMemo(() => {
    const sum = Array<number>(24).fill(0), n = Array<number>(24).fill(0);
    for (const p of points()) if (p.players !== undefined) { const h = new Date(p.at).getHours(); sum[h]! += p.players; n[h]!++; }
    return sum.map((v, i) => (n[i] ? v / n[i]! : undefined));
  });
  const peak = () => Math.max(0, ...points().map((p) => p.playersMax ?? p.players ?? 0));
  const week = () => all().filter((p) => p.online || (p.lastSeen ?? 0) > Date.now() - 7 * 86_400_000).length;
  const count = (k: string) => all().filter(TABS.find((x) => x.k === k)!.f).length;

  async function act(name: string, action: Action, text = '') {
    const { error } = await api.POST('/api/servers/{id}/players/{name}/{action}', {
      params: { path: { id: props.s.id, name, action } }, body: text ? { text } : {},
    });
    if (error) return toast(problemMessage(error), true), false;
    toast(`${name} ${DONE[action]}${up() || action === 'msg' || action === 'kick' ? '' : ' · appliqué au prochain démarrage'}`);
    setTick((n) => n + 1);
    return true;
  }
  async function addWl(e: Event) {
    e.preventDefault();
    const n = add().trim();
    if (!/^\.?[A-Za-z0-9_]{1,16}$/.test(n)) return toast('Nom de joueur invalide (1 à 16 lettres, chiffres ou _)', true);
    if (await act(n, 'whitelist')) setAdd('');
  }
  async function send(e: Event) {
    e.preventDefault();
    if (msg().trim() && (await act(msgTo(), 'msg', msg()))) { setMsg(''); setMsgTo(''); }
  }

  return (
    <div class="stack">
      <Show when={all().length > 0}>
        <section class="panel panel-b pl-over">
          <dl class="kpis">
            <div><dt>Joueurs connus</dt><dd>{all().length}</dd></div><div><dt>Actifs sur 7 jours</dt><dd>{week()}</dd></div>
            <div><dt>Record sur 30 jours</dt><dd>{peak() || '—'}</dd></div><div><dt>Temps de jeu cumulé</dt><dd>{playtime(all().reduce((a, p) => a + p.playtimeMs, 0))}</dd></div>
          </dl>
          <Show when={peak() > 0}><HourBars label="Joueurs en moyenne selon l’heure, sur 30 jours" values={hours()} fmt={(v) => v.toLocaleString('fr-FR', { maximumFractionDigits: 1 })} /></Show>
        </section>
      </Show>
      <div class="row wrap">
        <div class="seg wrap" role="radiogroup" aria-label="Filtre">
          <For each={TABS}>{(t) => (
            <button role="radio" aria-checked={tab() === t.k} class={tab() === t.k ? 'on' : ''} onClick={() => setTab(t.k)}>
              {t.label}<span class="n">{count(t.k)}</span>
            </button>
          )}</For>
        </div>
        <div class="right row">
          <div class="input-wrap pl-q"><Icon name="search" size="sm" /><input class="input" type="search" placeholder="Rechercher un joueur" value={q()} onInput={(e) => setQ(e.currentTarget.value)} aria-label="Rechercher un joueur" /></div>
          <Show when={can(props.s, 'players')}><form class="row pl-add" onSubmit={addWl}>
            <input class="input mono" placeholder="Pseudo" maxLength={16} value={add()} onInput={(e) => setAdd(e.currentTarget.value)} aria-label="Pseudo à ajouter à la liste blanche" />
            <button class="btn" type="submit" disabled={!add().trim()}><Icon name="plus" size="sm" /> Liste blanche</button>
          </form></Show>
        </div>
      </div>
      <Show when={data() && !data()!.whitelist && count('wl') > 0}>
        <p class="faint pl-note"><Icon name="alert" size="xs" /> La liste blanche est inactive : tout le monde peut rejoindre (réglage white-list du serveur).</p>
      </Show>
      <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>

      <section class="panel pl-panel">
        <Show when={list().length} fallback={
          <div class="empty">
            <div class="display">{tab() === 'online' ? 'Personne en ligne' : 'Aucun joueur'}</div>
            <div>{tab() === 'online' ? (up() ? 'Les connexions apparaîtront ici en direct.' : 'Le serveur est arrêté. L’historique reste dans « Tous ».') : 'Les joueurs apparaissent ici dès leur première connexion.'}</div>
          </div>
        }>
          <table class="table">
            <thead><tr>
              <th>Joueur</th>
              <th>{tab() === 'online' ? 'Connecté depuis' : 'Dernière connexion'}</th>
              <th>Temps de jeu</th>
              <th>Statut</th>
              <th />
            </tr></thead>
            <tbody>
              <For each={list()}>{(p) => (
                <>
                  <tr>
                    <td>
                      <div class="row">
                        <Head name={p.name} />
                        <div class="col">
                          <button class="pl-name linkish" type="button" aria-expanded={sheet() === p.name} onClick={() => setSheet(sheet() === p.name ? '' : p.name)}>{p.name}</button>
                          <span class="faint mono pl-uuid">{p.uuid || 'UUID inconnu'}</span>
                        </div>
                        <Show when={p.op}><span class="tag"><Icon name="crown" size="xs" /> OP</span></Show>
                      </div>
                    </td>
                    <td>{p.online ? since(p.onlineSince ?? Date.now()) : day(p.lastSeen)}</td>
                    <td class="mono">{p.sessions ? `${playtime(p.playtimeMs)} · ${p.sessions} session${p.sessions > 1 ? 's' : ''}` : '—'}</td>
                    <td>
                      <Show when={p.online}><span class="tag ok">En ligne</span> </Show>
                      <Show when={p.banned} fallback={<Show when={p.whitelisted} fallback={<span class="tag">Visiteur</span>}><span class="tag">Liste blanche</span></Show>}>
                        <span class="tag err" title={p.banReason}>Banni</span>
                      </Show>
                    </td>
                    <td>
                      <div class="row-actions">
                        <Show when={can(props.s, 'players')}>
                        <Show when={p.online && up()}>
                          <button class="btn ghost sm icon" aria-label={`Message à ${p.name}`} title="Message privé" onClick={() => setMsgTo(msgTo() === p.name ? '' : p.name)}><Icon name="send" size="sm" /></button>
                          <ConfirmButton label="" confirm="Expulser" icon="kick" onConfirm={() => void act(p.name, 'kick')} />
                        </Show>
                        <button class="btn ghost sm icon" aria-label={p.whitelisted ? 'Retirer de la liste blanche' : 'Ajouter à la liste blanche'} title={p.whitelisted ? 'Retirer de la liste blanche' : 'Ajouter à la liste blanche'}
                          onClick={() => void act(p.name, p.whitelisted ? 'unwhitelist' : 'whitelist')}><Icon name={p.whitelisted ? 'x' : 'check'} size="sm" /></button>
                          <Show when={p.banned} fallback={<ConfirmButton label="" confirm="Bannir" icon="ban" onConfirm={() => void act(p.name, 'ban')} />}>
                            <button class="btn sm" onClick={() => void act(p.name, 'pardon')}>Gracier</button>
                          </Show>
                        </Show>
                        <Show when={can(props.s, 'console')}>
                          <button class={`btn ghost sm icon${p.op ? ' on' : ''}`} aria-label={p.op ? 'Retirer OP' : 'Promouvoir OP'} title={p.op ? 'Retirer OP' : 'Promouvoir opérateur'}
                            onClick={() => void act(p.name, p.op ? 'deop' : 'op')}><Icon name="crown" size="sm" /></button>
                        </Show>
                      </div>
                    </td>
                  </tr>
                  <Show when={sheet() === p.name}><tr class="pl-msg"><td colSpan={5}><PlayerSheet id={props.s.id} name={p.name} /></td></tr></Show>
                  <Show when={msgTo() === p.name}>
                    <tr class="pl-msg"><td colSpan={5}>
                      <form class="row" onSubmit={send}>
                        <input class="input grow" placeholder={`Message privé à ${p.name}`} maxLength={200} value={msg()} onInput={(e) => setMsg(e.currentTarget.value)} ref={(el) => queueMicrotask(() => el.focus())} />
                        <button class="btn primary" type="submit" disabled={!msg().trim()}><Icon name="send" size="sm" /> Envoyer</button>
                      </form>
                    </td></tr>
                  </Show>
                </>
              )}</For>
            </tbody>
          </table>
        </Show>
      </section>
    </div>
  );
}
