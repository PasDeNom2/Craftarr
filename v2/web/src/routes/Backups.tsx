/* Espace « Sauvegardes » d'un serveur : instantanés restic, restauration (monde seul ou tout), export ZIP,
   fréquence et rétention. */
import { dec } from '../lib/num';
import { For, Show, createResource, createSignal, onCleanup } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { can, isUp, type ServerDTO } from '../lib/fleet';
import { isAdmin as admin } from '../lib/session';
import { activeTask, applyTask, onTask } from '../lib/tasks';
import { ConfirmButton, fmtBytes, toast } from '../ui/bits';
import { Led, Slide } from '../ui/fx';
import { Icon } from '../ui/Icon';

type Backup = components['schemas']['BackupDTO'];
type Policy = components['schemas']['PolicyDTO'];

const when = (ms: number) => new Date(ms).toLocaleString('fr-FR', { weekday: 'short', day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
const dur = (ms: number) => (ms < 1000 ? `${ms} ms` : ms < 60_000 ? `${dec(ms / 1000)} s` : `${Math.floor(ms / 60_000)} min ${Math.round((ms % 60_000) / 1000)} s`);
function ago(ms: number) {
  const s = (Date.now() - ms) / 1000;
  if (s < 60) return 'à l’instant';
  if (s < 3600) return `il y a ${Math.floor(s / 60)} min`;
  if (s < 86400) return `il y a ${Math.floor(s / 3600)} h`;
  return `il y a ${Math.floor(s / 86400)} j`;
}
function median(xs: number[]) {
  if (!xs.length) return 0;
  const s = [...xs].sort((a, b) => a - b);
  return s[Math.floor(s.length / 2)]!;
}
const EVERY = [0, 1, 3, 6, 12, 24, 48];

export function Backups(props: { s: ServerDTO }) {
  const id = () => props.s.id;
  const [tick, setTick] = createSignal(0);
  const off = onTask((t) => { if (t.serverId === id() && (t.state === 'succeeded' || t.state === 'failed')) setTick((n) => n + 1); });
  onCleanup(off);
  const [res, { mutate }] = createResource(() => ({ id: id(), t: tick() }), async (k) => {
    const { data, error } = await api.GET('/api/servers/{id}/backups', { params: { path: { id: k.id } } });
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const data = () => (res.error ? undefined : res.latest);
  const list = () => data()?.backups ?? [];
  const busy = () => !!activeTask(id());
  const [open, setOpen] = createSignal(''); // sauvegarde dont le panneau de restauration est ouvert

  async function backupNow() {
    const { data: t, error } = await api.POST('/api/servers/{id}/backups', { params: { path: { id: id() } }, body: {} });
    if (error) return toast(problemMessage(error), true);
    applyTask(t);
  }
  async function pin(b: Backup) {
    const { error } = await api.PUT('/api/servers/{id}/backups/{backup}/pinned', { params: { path: { id: id(), backup: b.id } }, body: { pinned: !b.pinned } });
    if (error) return toast(problemMessage(error), true);
    toast(b.pinned ? 'Sauvegarde libérée' : 'Sauvegarde épinglée : elle ne sera jamais supprimée automatiquement');
    setTick((n) => n + 1);
  }
  async function remove(b: Backup) {
    const { error } = await api.DELETE('/api/servers/{id}/backups/{backup}', { params: { path: { id: id(), backup: b.id } } });
    if (error) return toast(problemMessage(error), true);
    toast('Sauvegarde supprimée');
    setTick((n) => n + 1);
  }

  return (
    <div class="grid-main">
      <div class="stack">
        <section class="panel">
          <div class="panel-h">
            <h3>Sauvegardes</h3><span class="sub">restic · incrémentales · dédupliquées · chiffrées</span>
            <div class="right">
              <button class="btn primary" disabled={busy() || data()?.available === false || !can(props.s, 'backup')} onClick={() => void backupNow()}>
                <Icon name="archive" size="sm" /> Sauvegarder maintenant
              </button>
            </div>
          </div>
          <Show when={res.error}><div class="panel-b"><div class="note err">{String(res.error?.message ?? res.error)}</div></div></Show>
          <Show when={data()?.available === false}>
            <div class="panel-b"><div class="note warn">restic est introuvable dans cette installation : les sauvegardes sont désactivées.</div></div>
          </Show>
          <div class="panel-b">
            <div class="grid-3 bk-stats">
              <div class="task">
                <span class="faint">Dépôt (tous serveurs)</span>
                <Led text={data() ? fmtBytes(data()!.stored) : '—'} pitch={3} />
                <span class="faint mono">{list().length} sauvegarde{list().length > 1 ? 's' : ''} de ce serveur</span>
              </div>
              <div class="task">
                <span class="faint">Pause des écritures</span>
                <Led text={list().some((b) => b.pauseMs) ? dur(median(list().filter((b) => b.pauseMs).map((b) => b.pauseMs))) : '—'} pitch={3} tone="ok" />
                <span class="faint mono">médiane, serveur en marche</span>
              </div>
              <div class="task">
                <span class="faint">Prochaine sauvegarde</span>
                <Led text={data()?.nextAt ? new Date(data()!.nextAt!).toLocaleTimeString('fr-FR', { hour: '2-digit', minute: '2-digit' }) : '—'} pitch={3} />
                <span class="faint mono">{data()?.policy.everyHours ? (isUp(props.s.status) ? `toutes les ${data()!.policy.everyHours} h` : 'quand le serveur tourne') : 'planification désactivée'}</span>
              </div>
            </div>
          </div>
          <Show when={list().length} fallback={
            <Show when={data()}><div class="empty"><div class="display">Aucune sauvegarde</div><div>La première prend le temps de tout lire ; les suivantes ne stockent que ce qui a changé.</div></div></Show>
          }>
            <div class="timeline">
              <For each={list()}>{(b) => (
                <>
                  <div class="snap">
                    <i class="knot" />
                    <div>
                      <div class="s-t">{when(b.createdAt)} <span class="faint s-ago">· {ago(b.createdAt)}</span></div>
                      <div class="s-m">
                        <span class="tag">{b.trigger}</span>
                        <span class="mono">{b.snapshot}</span>
                        <span>durée {dur(b.durationMs)}{b.pauseMs ? ` · pause ${dur(b.pauseMs)}` : ' · serveur arrêté'}</span>
                        <Show when={b.note}><span>{b.note}</span></Show>
                      </div>
                    </div>
                    <div class="s-sz">+{fmtBytes(b.bytesAdded)}<small>{fmtBytes(b.bytesTotal)} · {b.files} fichiers</small></div>
                    <div class="row bk-act">
                      <Show when={can(props.s, 'backup')} fallback={<Show when={b.pinned}><span class="tag">épinglée</span></Show>}>
                        <button class={`btn ghost sm icon${b.pinned ? ' on' : ''}`} type="button" aria-pressed={b.pinned} aria-label={b.pinned ? 'Libérer la sauvegarde' : 'Épingler la sauvegarde'}
                          title={b.pinned ? 'Libérer : la rétention pourra la supprimer' : 'Épingler : la garder pour toujours'} onClick={() => void pin(b)}><Icon name="pin" size="sm" /></button>
                      </Show>
                      <Show when={admin()}>
                        <a class="btn ghost sm icon" href={`/api/servers/${id()}/backups/${b.id}/export`} download="" aria-label="Télécharger en ZIP" title="Télécharger en ZIP">
                          <Icon name="download" size="sm" />
                        </a>
                        <ConfirmButton label="" confirm="Supprimer" icon="trash" disabled={busy() || b.pinned} onConfirm={() => void remove(b)} />
                      </Show>
                      <Show when={can(props.s, 'restore')}>
                        <button class={`btn sm${open() === b.id ? ' on' : ''}`} disabled={busy()} onClick={() => setOpen(open() === b.id ? '' : b.id)}>Restaurer</button>
                      </Show>
                    </div>
                  </div>
                  <Show when={open() === b.id}>
                    <RestorePanel s={props.s} b={b} onDone={() => setOpen('')} />
                  </Show>
                </>
              )}</For>
            </div>
          </Show>
        </section>
      </div>
      <div class="stack">
        <Show when={data()}>
          <PolicyPanel id={id()} edit={can(props.s, 'settings')} p={data()!.policy} onSaved={(p) => mutate((d) => (d ? { ...d, policy: p } : d))} />
        </Show>
        <Show when={data()?.available}><OffsitePanel s={props.s} tick={tick()} /></Show>
      </div>
    </div>
  );
}

function RestorePanel(props: { s: ServerDTO; b: Backup; onDone: () => void }) {
  const [world, setWorld] = createSignal(true);
  const busy = () => !!activeTask(props.s.id);
  async function restore() {
    const { data, error } = await api.POST('/api/servers/{id}/backups/{backup}/restore', {
      params: { path: { id: props.s.id, backup: props.b.id } }, body: { worldOnly: world() },
    });
    if (error) return toast(problemMessage(error), true);
    applyTask(data);
    props.onDone();
  }
  return (
    <div class="restore">
      <div class="seg">
        <button class={world() ? 'on' : ''} onClick={() => setWorld(true)}>Monde seulement</button>
        <button class={world() ? '' : 'on'} onClick={() => setWorld(false)}>Tout le serveur</button>
      </div>
      <p class="muted">
        {world()
          ? 'Les dossiers du monde (Nether et End compris) reviennent à leur état du ' + when(props.b.createdAt) + '. Mods, réglages et liste des joueurs ne changent pas.'
          : props.b.trigger === 'reprise v1'
            ? 'Ce que contenait la sauvegarde de la v1 (mondes, réglages, listes des joueurs) revient à son état du ' + when(props.b.createdAt) + ' ; le reste du serveur (mods, modpack) ne change pas.'
            : 'Tout le dossier du serveur revient à son état du ' + when(props.b.createdAt) + ', modpack et mods compris.'}
        {' '}L’état actuel est sauvegardé d’abord{isUp(props.s.status) ? ' ; le serveur est arrêté le temps de l’échange, puis relancé' : ''}.
      </p>
      <Slide label="Glisser pour restaurer" done="Restauration lancée" disabled={busy()} onConfirm={() => void restore()} />
    </div>
  );
}

function PolicyPanel(props: { id: string; edit: boolean; p: Policy; onSaved: (p: Policy) => void }) {
  const [p, setP] = createSignal<Policy>({ ...props.p });
  const [saving, setSaving] = createSignal(false);
  const dirty = () => JSON.stringify(p()) !== JSON.stringify(props.p);
  const set = <K extends keyof Policy>(k: K, v: Policy[K]) => setP({ ...p(), [k]: v });
  const num = (k: 'keepLast' | 'keepDaily' | 'keepWeekly' | 'keepMonthly', min: number) => (
    <input class="input mono" type="number" min={min} max={1000} value={p()[k]} disabled={!props.edit}
      onInput={(e) => set(k, Math.max(min, Math.min(1000, Number(e.currentTarget.value) || 0)))} />
  );
  async function save() {
    setSaving(true);
    const { data, error } = await api.PUT('/api/servers/{id}/backups/policy', { params: { path: { id: props.id } }, body: p() });
    setSaving(false);
    if (error) return toast(problemMessage(error), true);
    props.onSaved(data);
    toast('Politique de sauvegarde enregistrée');
  }
  return (
    <section class="panel">
      <div class="panel-h"><h3>Fréquence et rétention</h3></div>
      <div class="panel-b col gap-6 policy">
        <label class="pol-row"><span>Sauvegarder</span>
          <select class="input" value={p().everyHours} disabled={!props.edit} onChange={(e) => set('everyHours', Number(e.currentTarget.value))}>
            <For each={EVERY}>{(h) => <option value={h}>{h === 0 ? 'jamais automatiquement' : h === 1 ? 'toutes les heures' : `toutes les ${h} h`}</option>}</For>
          </select>
        </label>
        <div class="pol-row"><span>Avant chaque mise à jour</span>
          <button class={`switch${p().beforeUpdate ? ' on' : ''}`} role="switch" aria-checked={p().beforeUpdate} aria-label="Sauvegarder avant chaque mise à jour"
            disabled={!props.edit} onClick={() => set('beforeUpdate', !p().beforeUpdate)} />
        </div>
        <div class="eyebrow mt-8">Garder</div>
        <label class="pol-row"><span>Dernières</span>{num('keepLast', 1)}</label>
        <label class="pol-row"><span>Quotidiennes</span>{num('keepDaily', 0)}</label>
        <label class="pol-row"><span>Hebdomadaires</span>{num('keepWeekly', 0)}</label>
        <label class="pol-row"><span>Mensuelles</span>{num('keepMonthly', 0)}</label>
        <p class="faint pol-hint">Une sauvegarde est gardée si l’une des règles la retient. Les données partagées entre sauvegardes ne sont stockées qu’une fois.</p>
        <Show when={props.edit}>
          <div class="row"><button class="btn primary sm right" disabled={!dirty() || saving()} onClick={() => void save()}>Enregistrer</button></div>
        </Show>
      </div>
    </section>
  );
}

// ---- dépôt hors site ----

type Run = components['schemas']['OffsiteRunDTO'];

const RUN_LABEL: Record<string, string> = { running: 'En cours', success: 'Réussi', failed: 'Échec' };

function OffsitePanel(props: { s: ServerDTO; tick: number }) {
  const id = () => props.s.id;
  const [res] = createResource(() => ({ id: id(), t: props.tick }), async (k) => {
    const { data, error } = await api.GET('/api/servers/{id}/offsite', { params: { path: { id: k.id } } });
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const d = () => (res.error ? undefined : res.latest);
  const busy = () => !!activeTask(id());
  const [all, setAll] = createSignal(false);
  const snaps = () => { const l = d()?.snapshots ?? []; return all() ? l : l.slice(0, 6); };
  const last = (): Run | undefined => (d()?.runs ?? []).find((r) => r.kind === 'send');

  async function send() {
    const { data, error } = await api.POST('/api/servers/{id}/offsite', { params: { path: { id: id() } } });
    if (error) return toast(problemMessage(error), true);
    applyTask(data);
  }
  async function fetchBack(snap: string) {
    const { data, error } = await api.POST('/api/servers/{id}/offsite/{snapshot}/fetch', { params: { path: { id: id(), snapshot: snap } } });
    if (error) return toast(problemMessage(error), true);
    applyTask(data);
    toast('Rapatriement lancé : la sauvegarde apparaîtra dans la liste');
  }

  return (
    <section class="panel">
      <div class="panel-h"><h3>Hors site</h3><span class="sub">copie distante</span>
        <Show when={d()?.configured && can(props.s, 'backup')}>
          <button class="right btn sm" disabled={busy()} onClick={() => void send()}><Icon name="cloud" size="sm" />Envoyer</button>
        </Show>
      </div>
      <div class="panel-b col gap-6">
        <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>
        <Show when={d()}>
          <Show when={d()!.configured} fallback={
            <p class="faint">Aucun dépôt hors site. {admin() ? <>Configurez-en un dans <a href="/settings#sec-offsite">Réglages → Hors site</a> : un seau S3, B2, Azure, GCS ou un dossier monté.</> : 'Un administrateur peut en configurer un.'} Une copie ailleurs protège de la perte du disque.</p>
          }>
            <Show when={last()}>{(r) => (
              <div class="row"><span class={`tag${r().status === 'success' ? ' ok' : r().status === 'failed' ? ' err' : ''}`}>{RUN_LABEL[r().status]}</span>
                <span class="faint">dernier envoi {ago(r().finishedAt || r().startedAt)}{r().status === 'success' ? ` · ${r().copied} copiée${r().copied > 1 ? 's' : ''}` : ''}</span></div>
            )}</Show>
            <Show when={last()?.status === 'failed' && last()?.message}><div class="note err">{last()!.message}</div></Show>
            <Show when={d()!.error}><div class="note err">Dépôt injoignable : {d()!.error}</div></Show>
            <Show when={(d()!.snapshots ?? []).length} fallback={<Show when={!d()!.error}><p class="faint">Rien n’a encore été envoyé pour ce serveur.</p></Show>}>
              <div class="eyebrow mt-8">{(d()!.snapshots ?? []).length} sauvegarde{(d()!.snapshots ?? []).length > 1 ? 's' : ''} à distance</div>
              <div class="off-list">
                <For each={snaps()}>{(s) => (
                  <div class="row off-row">
                    <span>{when(s.time)}</span><span class="tag">{s.trigger || '—'}</span><span class="mono faint">{s.short}</span>
                    <Show when={can(props.s, 'restore')}>
                      <button class="btn ghost sm right" disabled={busy()} title="Copier dans le dépôt local pour la restaurer" onClick={() => void fetchBack(s.id)}><Icon name="download" size="sm" />Rapatrier</button>
                    </Show>
                  </div>
                )}</For>
              </div>
              <Show when={(d()!.snapshots ?? []).length > 6}>
                <button class="btn ghost sm" onClick={() => setAll(!all())}>{all() ? 'Moins' : 'Tout afficher'}</button>
              </Show>
            </Show>
          </Show>
        </Show>
      </div>
    </section>
  );
}