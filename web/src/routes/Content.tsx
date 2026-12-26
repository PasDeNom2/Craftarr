/* Espace « Contenu » d'un serveur : modpack (mises à jour en deux temps), mods, ajout depuis les catalogues. */
import { For, Show, createEffect, createMemo, createResource, createSignal, on, onCleanup } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { can, isUp, putServer, type ServerDTO } from '../lib/fleet';
import { bestVersion, isStable, updatesFor } from '../lib/packs';
import { activeTask, applyTask, onTask, type Task } from '../lib/tasks';
import { ConfirmButton, fmtBytes, toast } from '../ui/bits';
import { CatalogSearch, LOADER_LABEL, ProjectThumb, SOURCE_LABEL, sourceName, type Source } from '../ui/catalog';
import { Slide } from '../ui/fx';
import { Icon } from '../ui/Icon';

type Mod = components['schemas']['Mod'];
type Plan = components['schemas']['PlanView'];
type ModUpdate = components['schemas']['ModUpdate'];
type ModCheck = components['schemas']['ModCheck'];

const day = (ms: number) => new Date(ms).toLocaleDateString('fr-FR', { day: 'numeric', month: 'short', year: 'numeric' });

const FILTERS = [
  { k: 'all', label: 'Tous' },
  { k: 'off', label: 'Désactivés' },
  { k: 'pack', label: 'Du modpack' },
  { k: 'mod', label: 'Ajoutés' },
  { k: 'manual', label: 'Déposés à la main' },
] as const;

const ORIGIN: Record<string, string> = { pack: 'modpack', mod: 'ajouté', manual: 'manuel' };

export function Content(props: { s: ServerDTO }) {
  const id = () => props.s.id;
  // toute tâche finie de ce serveur rafraîchit ce qui en dépend
  const [tick, setTick] = createSignal(0);
  const off = onTask((t) => { if (t.serverId === id() && t.state !== 'running' && t.state !== 'queued') setTick((n) => n + 1); });
  onCleanup(off);

  return (
    <div class="stack">
      <Show when={props.s.kind === 'modpack'}><PackPanel s={props.s} tick={tick()} /></Show>
      <Mods s={props.s} tick={tick()} />
      <Activity id={id()} tick={tick()} />
    </div>
  );
}

// ---- modpack ----

function PackPanel(props: { s: ServerDTO; tick: number }) {
  const pack = () => props.s.pack;
  const [infoR, { refetch }] = createResource(() => ({ id: props.s.id, t: props.tick, v: pack()?.versionId }), async (k) => {
    const { data, error } = await api.GET('/api/servers/{id}/pack', { params: { path: { id: k.id } } });
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const info = () => (infoR.error ? undefined : infoR.latest);
  const [target, setTarget] = createSignal('');
  const versions = () => info()?.versions ?? [];
  const idx = () => versions().findIndex((v) => v.id === pack()?.versionId);
  const newer = () => (idx() < 0 ? versions() : versions().slice(0, idx()));
  const updates = () => updatesFor(newer(), props.s.mcVersion);
  // proposée d'office : la mise à jour stable pour le même Minecraft, sinon la version installée (changer de Minecraft est un choix)
  const chosen = () => target() || (installed() ? updates().find(isStable)?.id ?? pack()?.versionId : bestVersion(versions())?.id);
  const busy = () => !!activeTask(props.s.id);
  const installed = () => !!pack()?.versionId;

  // après chaque tâche : la liste des fichiers à déposer a pu changer
  createEffect(on(() => props.tick, async () => {
    const { data } = await api.GET('/api/servers/{id}', { params: { path: { id: props.s.id } } });
    if (data) putServer(data);
  }, { defer: true }));

  async function prepare(ver?: string) {
    const v = ver || chosen();
    if (!v) return;
    const { data, error } = await api.POST('/api/servers/{id}/pack/prepare', { params: { path: { id: props.s.id } }, body: { version: v } });
    if (error) return toast(problemMessage(error), true);
    applyTask(data);
  }
  async function repair() {
    const { data, error } = await api.POST('/api/servers/{id}/pack/repair', { params: { path: { id: props.s.id } } });
    if (error) return toast(problemMessage(error), true);
    applyTask(data);
  }
  async function autoUpdate() {
    const { data, error } = await api.PATCH('/api/servers/{id}', { params: { path: { id: props.s.id } }, body: { autoUpdate: !props.s.extras.autoUpdate } });
    if (error) return toast(problemMessage(error), true);
    putServer(data);
  }
  async function reinstall(ver?: string) {
    const p = pack();
    const v = ver || chosen();
    if (!p || !v) return;
    const { data, error } = await api.POST('/api/servers/{id}/pack/install', {
      params: { path: { id: props.s.id } }, body: { source: p.source, project: p.projectId, version: v },
    });
    if (error) return toast(problemMessage(error), true);
    applyTask(data);
  }

  return (
    <section class="panel">
      <div class="panel-h">
        <h3>Modpack</h3><span class="sub">{pack() ? sourceName(pack()!.source) : ''}</span>
      </div>
      <div class="panel-b">
        <Show when={pack()}>{(p) => (
          <div class="pack-card">
            <ProjectThumb source={p().source} id={p().projectId} name={p().name || p().projectId} />
            <div class="pc-b">
              <div class="pc-t"><b>{p().name || p().projectId}</b><Show when={installed()}><span class="tag">{p().versionName}</span></Show></div>
              <div class="faint">
                {installed() ? `Minecraft ${props.s.mcVersion} · ${LOADER_LABEL[p().loader] ?? p().loader} ${p().loaderVersion}` : 'Installation non terminée'}
              </div>
            </div>
            <div class="pc-a">
              <Show when={installed()} fallback={<span class="tag warn">non installé</span>}>
                <Show when={!infoR.error} fallback={<span class="faint">{(infoR.error as Error).message}</span>}>
                <Show when={!infoR.loading || info()} fallback={<span class="faint">Recherche des mises à jour…</span>}>
                  <Show when={!info()?.versionsError} fallback={<span class="faint">{info()!.versionsError}</span>}>
                    <Show when={updates().length} fallback={<span class="tag ok"><Icon name="check" size="xs" />{newer().length ? `À jour pour Minecraft ${props.s.mcVersion}` : 'À jour'}</span>}>
                      <span class="tag signal">{updates().length} version{updates().length > 1 ? 's' : ''} plus récente{updates().length > 1 ? 's' : ''}</span>
                    </Show>
                  </Show>
                </Show>
                </Show>
              </Show>
            </div>
          </div>
        )}</Show>
        <Show when={props.s.extras.missing}>{(m) => (
          <MissingFiles s={props.s} files={m().files} busy={busy()} onReady={() => void (installed() ? prepare(m().version) : reinstall(m().version))} />
        )}</Show>
        <Show when={can(props.s, 'content') && versions().length && !info()?.prepared}>
          <div class="pack-upd">
            <select class="input" onChange={(e) => setTarget(e.currentTarget.value)} aria-label="Version visée">
              <For each={versions()}>{(v) => (
                <option value={v.id} selected={v.id === chosen()}>
                  {v.number}{v.id === pack()?.versionId ? ' (installée)' : ''} · {day(v.date)}{v.mc?.length ? ` · ${v.mc.join(', ')}` : ''}{v.channel !== 'release' ? ` · ${v.channel}` : ''}
                </option>
              )}</For>
            </select>
            <Show when={installed()} fallback={
              <button class="btn primary" type="button" disabled={busy()} onClick={() => void reinstall()}><Icon name="download" size="sm" />Installer cette version</button>
            }>
              <button class="btn" type="button" disabled={busy() || chosen() === pack()?.versionId} onClick={() => void prepare()}>
                <Icon name="layers" size="sm" />Préparer la mise à jour
              </button>
              <span class="faint pu-h">Le serveur continue de tourner pendant la préparation.</span>
            </Show>
          </div>
        </Show>
        <Show when={installed()}>
          <div class="pack-opts">
            <label class="opt-line">
              <button type="button" class="switch" classList={{ on: props.s.extras.autoUpdate }} role="switch" aria-checked={props.s.extras.autoUpdate}
                aria-label="Mise à jour automatique" disabled={!can(props.s, 'content') || !can(props.s, 'settings')} onClick={() => void autoUpdate()} />
              <span>Mise à jour automatique<span class="faint"> · seulement quand personne ne joue, et sans changer de version de Minecraft</span></span>
            </label>
            <Show when={can(props.s, 'content')}>
              <span class="opt-repair">
                <Show when={props.s.extras.removedMods?.length}>{(n) => <span class="faint">{n()} mod{n() > 1 ? 's' : ''} du pack retiré{n() > 1 ? 's' : ''}</span>}</Show>
                <ConfirmButton label="Réparer l’installation" confirm="Arrêter et réparer ?" icon="restart" disabled={busy()} onConfirm={() => void repair()} />
              </span>
            </Show>
          </div>
        </Show>
        <Show when={info()?.prepared}>{(plan) => <PlanView s={props.s} plan={plan()} onDone={() => void refetch()} />}</Show>
      </div>
    </section>
  );
}

/** Fichiers que leur auteur interdit de télécharger automatiquement : l'utilisateur les prend sur CurseForge et les dépose ici. */
function MissingFiles(props: { s: ServerDTO; files: { name: string; file: string; url: string }[]; busy: boolean; onReady: () => void }) {
  const [over, setOver] = createSignal(false), [sending, setSending] = createSignal(false);
  const edit = () => can(props.s, 'content');
  let picker!: HTMLInputElement;
  async function send(files: Iterable<File>) {
    const list = [...files];
    if (!list.length || sending()) return;
    setSending(true);
    let left = props.files.length;
    for (const f of list) {
      const body = new FormData();
      body.append('file', f);
      const { data, error } = await api.POST('/api/servers/{id}/pack/files', { params: { path: { id: props.s.id } }, body: body as never });
      if (error) { toast(`${f.name} : ${problemMessage(error)}`, true); continue; }
      putServer(data);
      left = data.extras.missing?.files.length ?? 0;
    }
    setSending(false);
    if (!left) props.onReady();
  }
  return (
    <div class="miss" classList={{ 'drop-on': over() }}
      onDragOver={(e) => { if (edit() && e.dataTransfer?.types.includes('Files')) { e.preventDefault(); setOver(true); } }}
      onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setOver(false); }}
      onDrop={(e) => { if (!over()) return; e.preventDefault(); setOver(false); void send(e.dataTransfer?.files ?? []); }}>
      <Show when={props.files.length} fallback={
        <div class="row"><strong>Tous les fichiers sont là</strong>
          <Show when={edit()}><button class="btn primary sm right" type="button" disabled={props.busy} onClick={() => props.onReady()}><Icon name="download" size="sm" />Reprendre l’installation</button></Show></div>
      }>
        <div class="row wrap"><strong>{props.files.length > 1 ? `${props.files.length} fichiers à télécharger vous-même` : '1 fichier à télécharger vous-même'}</strong>
          <Show when={edit()}>
            <button class="btn primary sm right" type="button" disabled={sending() || props.busy} onClick={() => picker.click()}><Icon name="upload" size="sm" />{sending() ? 'Envoi…' : 'Déposer les fichiers'}</button>
            <input ref={picker} type="file" accept=".jar,.zip" multiple hidden onChange={(e) => { const l = [...(e.currentTarget.files ?? [])]; e.currentTarget.value = ''; void send(l); }} />
          </Show>
        </div>
        <p class="faint">Leurs auteurs interdisent le téléchargement automatique depuis CurseForge. Ouvrez chaque page, téléchargez le fichier, puis glissez-les tous ici : l’installation reprendra seule.</p>
        <ul class="miss-l">
          <For each={props.files}>{(f) => (
            <li><span><b>{f.name || f.file}</b><small class="mono faint">{f.file}</small></span>
              <Show when={f.url}><a class="btn sm" href={f.url} target="_blank" rel="noopener noreferrer"><Icon name="download" size="sm" />Page CurseForge</a></Show></li>
          )}</For>
        </ul>
      </Show>
    </div>
  );
}

function PlanView(props: { s: ServerDTO; plan: Plan; onDone: () => void }) {
  const [show, setShow] = createSignal<'all' | 'add' | 'replace' | 'remove'>('all');
  const changes = () => (props.plan.changes ?? []).filter((c) => show() === 'all' || c.op === show());
  const busy = () => !!activeTask(props.s.id);
  const p = () => props.plan;

  async function apply() {
    const { data, error } = await api.POST('/api/servers/{id}/pack/apply', { params: { path: { id: props.s.id } } });
    if (error) return toast(problemMessage(error), true), false;
    applyTask(data);
  }
  async function discard() {
    const { error } = await api.DELETE('/api/servers/{id}/pack/prepared', { params: { path: { id: props.s.id } } });
    if (error) return toast(problemMessage(error), true);
    props.onDone();
  }

  return (
    <div class="plan">
      <div class="plan-h">
        <div><b>{p().fromVersion} → {p().toVersion}</b>
          <Show when={p().fromMc !== p().toMc}><div class="tag warn">Minecraft {p().fromMc} → {p().toMc}</div></Show>
          <Show when={p().fromLoader !== p().toLoader}><div class="faint">Loader {p().fromLoader} → {p().toLoader}</div></Show>
        </div>
        <div class="plan-n" role="group" aria-label="Filtrer les changements">
          <button type="button" class="pn add" classList={{ on: show() === 'add' }} onClick={() => setShow(show() === 'add' ? 'all' : 'add')}><b>+{p().add}</b>ajoutés</button>
          <button type="button" class="pn rep" classList={{ on: show() === 'replace' }} onClick={() => setShow(show() === 'replace' ? 'all' : 'replace')}><b>~{p().replace}</b>remplacés</button>
          <button type="button" class="pn rem" classList={{ on: show() === 'remove' }} onClick={() => setShow(show() === 'remove' ? 'all' : 'remove')}><b>−{p().remove}</b>retirés</button>
          <div class="pn"><b>{p().keep}</b>inchangés</div>
        </div>
      </div>
      <ul class="plan-list">
        <For each={changes()} fallback={<li class="faint">Aucun changement de fichier.</li>}>{(c) => (
          <li class={c.op}>
            <span class="op">{c.op === 'add' ? '+' : c.op === 'remove' ? '−' : '~'}</span>
            <span class="nm">{c.name}</span>
            <span class="faint mono">{c.op === 'replace' ? `${c.from || '?'} → ${c.to || '?'}` : c.to || c.from || ''}</span>
            <span class="faint mono pl-p">{c.path}</span>
          </li>
        )}</For>
      </ul>
      <Show when={p().kept?.length}>
        <details class="plan-kept">
          <summary>{p().kept!.length} réglage{p().kept!.length > 1 ? 's' : ''} modifié{p().kept!.length > 1 ? 's' : ''} depuis l’installation (par vous ou par le serveur) : conservé{p().kept!.length > 1 ? 's' : ''} tel{p().kept!.length > 1 ? 's' : ''} quel{p().kept!.length > 1 ? 's' : ''}</summary>
          <ul><For each={p().kept}>{(k) => <li class="mono">{k}</li>}</For></ul>
        </details>
      </Show>
      <Show when={!busy()} fallback={<p class="faint plan-note"><Icon name="restart" size="xs" />Application en cours : suivez la progression en haut de la page.</p>}>
      <p class="faint plan-note">
        <Icon name="alert" size="xs" />
        {isUp(props.s.status) ? 'Le serveur sera arrêté proprement, mis à jour, puis relancé. ' : 'Le serveur est arrêté : il le restera. '}
        En cas d’échec, chaque fichier est remis en place.{' '}Une sauvegarde est faite d’abord, sauf si la politique du serveur la désactive (Sauvegardes).
      </p>
      <div class="plan-a">
        <Slide label="Glisser pour appliquer" done="Mise à jour lancée" disabled={busy()} onConfirm={apply} />
        <button class="btn ghost" type="button" disabled={busy()} onClick={() => void discard()}>Abandonner</button>
      </div>
      </Show>
    </div>
  );
}

// ---- mods ----

function Mods(props: { s: ServerDTO; tick: number }) {
  const [modsR, { mutate, refetch }] = createResource(() => ({ id: props.s.id, t: props.tick, l: props.s.loader }), async (k) => {
    const { data, error } = await api.GET('/api/servers/{id}/mods', { params: { path: { id: k.id } } });
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const res = () => (modsR.error ? undefined : modsR.latest);
  const [filter, setFilter] = createSignal<(typeof FILTERS)[number]['k']>('all');
  const [q, setQ] = createSignal('');
  const [adding, setAdding] = createSignal(false);
  const [src, setSrc] = createSignal<Source>('modrinth');
  const [changed, setChanged] = createSignal(false);
  const plugins = () => res()?.dir === 'plugins';
  const noun = () => (plugins() ? 'plugin' : 'mod');

  const list = createMemo(() => {
    const t = q().trim().toLowerCase();
    return (res()?.mods ?? []).filter((m) =>
      (filter() === 'all' || (filter() === 'off' ? !m.enabled : m.origin === filter())) &&
      (!t || m.name.toLowerCase().includes(t) || m.file.toLowerCase().includes(t)));
  });
  const count = (k: string) => (res()?.mods ?? []).filter((m) => (k === 'all' ? true : k === 'off' ? !m.enabled : m.origin === k)).length;

  async function toggle(m: Mod) {
    const on = !m.enabled;
    mutate((r) => r && { ...r, mods: (r.mods ?? []).map((x) => (x.file === m.file ? { ...x, enabled: on } : x)) });
    const { error } = await api.PUT('/api/servers/{id}/mods/{file}/enabled', { params: { path: { id: props.s.id, file: m.file } }, body: { enabled: on } });
    if (error) {
      mutate((r) => r && { ...r, mods: (r.mods ?? []).map((x) => (x.file === m.file ? { ...x, enabled: !on } : x)) });
      return toast(problemMessage(error), true);
    }
    setChanged(true);
  }
  async function remove(m: Mod) {
    const { error } = await api.DELETE('/api/servers/{id}/mods/{file}', { params: { path: { id: props.s.id, file: m.file } } });
    if (error) return toast(problemMessage(error), true);
    mutate((r) => r && { ...r, mods: (r.mods ?? []).filter((x) => x.file !== m.file) });
    setChanged(true);
  }
  async function add(source: Source, project: string, title: string) {
    const { data, error } = await api.POST('/api/servers/{id}/mods', { params: { path: { id: props.s.id } }, body: { source, project } });
    if (error) return toast(problemMessage(error), true);
    applyTask(data);
    toast(`${title} : installation lancée.`);
    setChanged(true);
  }

  // mises à jour des mods ajoutés : cherchées à la demande, puis oubliées dès que la liste change
  const [updates, setUpdates] = createSignal<ModUpdate[]>();
  const [checking, setChecking] = createSignal(false);
  createEffect(on(() => [props.s.id, props.tick], () => setUpdates(undefined), { defer: true }));
  async function check() {
    setChecking(true);
    const { data, error } = await api.GET('/api/servers/{id}/mods/updates', { params: { path: { id: props.s.id } } });
    setChecking(false);
    if (error) return toast(problemMessage(error), true);
    setUpdates(data.updates ?? []);
    if (!data.updates?.length) toast('Tous les mods ajoutés sont à jour');
  }
  async function update(files: string[]) {
    const { data, error } = await api.POST('/api/servers/{id}/mods/update', { params: { path: { id: props.s.id } }, body: { files } });
    if (error) return toast(problemMessage(error), true);
    applyTask(data);
    setChanged(true);
  }
  const updateOf = (m: Mod) => updates()?.find((u) => u.file === m.file);

  // dépendances absentes, lues dans les jars
  const [checkR] = createResource(() => (props.s.loader ? { id: props.s.id, t: props.tick } : false), async (k): Promise<ModCheck | undefined> => {
    const { data } = await api.GET('/api/servers/{id}/mods/check', { params: { path: { id: k.id } } });
    return data;
  });
  const missing = () => checkR.latest?.missing ?? [];

  const [over, setOver] = createSignal(false);
  let picker!: HTMLInputElement;
  async function upload(files: Iterable<File>) {
    const jars = [...files].filter((f) => f.name.toLowerCase().endsWith('.jar'));
    if (!jars.length) return toast('Déposez des fichiers .jar', true);
    let n = 0;
    for (const f of jars) {
      const body = new FormData();
      body.append('file', f);
      const { error } = await api.POST('/api/servers/{id}/mods/upload', { params: { path: { id: props.s.id } }, body: body as never });
      if (error) toast(`${f.name} : ${problemMessage(error)}`, true); else n++;
    }
    if (n) { setChanged(true); void refetch(); toast(n > 1 ? `${n} fichiers déposés` : 'Fichier déposé'); }
  }

  return (
    <section class="panel" classList={{ 'drop-on': over() }}
      onDragOver={(e) => { if (can(props.s, 'content') && props.s.loader && e.dataTransfer?.types.includes('Files')) { e.preventDefault(); setOver(true); } }}
      onDragLeave={(e) => { if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setOver(false); }}
      onDrop={(e) => { if (!over()) return; e.preventDefault(); setOver(false); void upload(e.dataTransfer?.files ?? []); }}>
      <div class="panel-h">
        <h3>{plugins() ? 'Plugins' : 'Mods'}</h3><span class="sub">{res()?.mods?.length ?? ''}</span>
        <Show when={can(props.s, 'content') && props.s.loader}>
          <div class="right row gap-3">
            <button class="btn sm ghost" type="button" disabled={checking()} onClick={() => void check()}><Icon name="restart" size="sm" />{checking() ? 'Recherche…' : 'Mises à jour'}</button>
            <button class="btn sm ghost" type="button" onClick={() => picker.click()}><Icon name="upload" size="sm" />Déposer un JAR</button>
            <input ref={picker} type="file" accept=".jar" multiple hidden onChange={(e) => { void upload(e.currentTarget.files ?? []); e.currentTarget.value = ''; }} />
            <button class="btn sm" classList={{ primary: !adding() }} type="button" onClick={() => setAdding(!adding())}>
            <Icon name={adding() ? 'x' : 'plus'} size="sm" />{adding() ? 'Fermer' : `Ajouter un ${noun()}`}
          </button></div>
        </Show>
      </div>
      <div class="panel-b col gap-6">
        <Show when={props.s.loader} fallback={
          <div class="empty"><Icon name="content" size="lg" />
            <Show when={props.s.kind === 'modpack'} fallback={<p>Un serveur Vanilla ne charge ni mods ni plugins.<br />Créez un serveur Fabric, Forge, NeoForge, Paper ou un modpack pour en ajouter.</p>}>
              <p>Les mods apparaîtront une fois le modpack installé.</p>
            </Show>
          </div>
        }>
          <Show when={changed() && isUp(props.s.status)}>
            <div class="banner warn"><span class="b-ic"><Icon name="restart" size="sm" /></span><div><div class="b-t">Redémarrage nécessaire</div><div class="b-d">Les changements de {noun()}s s’appliquent au prochain démarrage du serveur.</div></div></div>
          </Show>
          <Show when={missing().length}>
            <div class="banner err"><span class="b-ic"><Icon name="alert" size="sm" /></span><div>
              <div class="b-t">{missing().length > 1 ? `${missing().length} dépendances manquantes` : 'Une dépendance manquante'}</div>
              <div class="b-d">{missing().length > 1 ? 'Sans elles, le serveur refusera de démarrer.' : 'Sans elle, le serveur refusera de démarrer.'}</div>
              <ul class="dep-list"><For each={missing()}>{(d) => (
                <li><b class="mono">{d.title || d.id}</b><span class="faint">demandé par {(d.neededBy ?? []).slice(0, 3).join(', ')}{(d.neededBy?.length ?? 0) > 3 ? '…' : ''}</span>
                  <Show when={can(props.s, 'content') && d.project} fallback={<Show when={!d.project}><span class="faint">introuvable sur Modrinth</span></Show>}>
                    <button class="btn sm" type="button" disabled={!!activeTask(props.s.id)} onClick={() => void add('modrinth', d.project!, d.title || d.id)}><Icon name="plus" size="sm" />Ajouter</button>
                  </Show></li>
              )}</For></ul>
            </div></div>
          </Show>
          <Show when={updates()?.length}>{(n) => (
            <div class="banner"><span class="b-ic"><Icon name="download" size="sm" /></span><div class="b-row">
              <div><div class="b-t">{n()} mise{n() > 1 ? 's' : ''} à jour disponible{n() > 1 ? 's' : ''}</div><div class="b-d">Les mods du modpack suivent ses propres mises à jour.</div></div>
              <Show when={can(props.s, 'content')}><button class="btn sm primary" type="button" disabled={!!activeTask(props.s.id)} onClick={() => void update([])}>Tout mettre à jour</button></Show>
            </div></div>
          )}</Show>
          <Show when={adding()}>
            <div class="mod-add">
              <div class="row gap-6">
                <div class="seg" role="radiogroup" aria-label="Catalogue">
                  <For each={['modrinth', 'curseforge'] as Source[]}>{(x) => (
                    <button type="button" role="radio" aria-checked={src() === x} class={src() === x ? 'on' : ''} onClick={() => setSrc(x)}>{SOURCE_LABEL[x]}</button>
                  )}</For>
                </div>
                <span class="faint">Compatibles avec Minecraft {props.s.mcVersion || '(dernière)'} · {LOADER_LABEL[props.s.loader] ?? props.s.loader}. Les dépendances requises sont ajoutées.</span>
              </div>
              <CatalogSearch source={src()} type={plugins() ? 'plugin' : 'mod'} mc={props.s.mcVersion} loader={props.s.loader} action="Ajouter" onPick={(h) => void add(src(), h.id, h.title)} />
            </div>
          </Show>
          <div class="row gap-6 wrap mods-bar">
            <div class="seg wrap" role="radiogroup" aria-label="Filtre">
              <For each={FILTERS}>{(f) => (
                <button type="button" role="radio" aria-checked={filter() === f.k} class={filter() === f.k ? 'on' : ''} onClick={() => setFilter(f.k)}>
                  {f.label}<span class="n">{count(f.k)}</span>
                </button>
              )}</For>
            </div>
            <div class="input-wrap mods-q"><Icon name="search" size="sm" /><input class="input" type="search" placeholder="Filtrer…" value={q()} onInput={(e) => setQ(e.currentTarget.value)} aria-label="Filtrer les mods" /></div>
          </div>
          <Show when={modsR.error}><p class="faint"><Icon name="alert" size="sm" />{(modsR.error as Error).message}</p></Show>
          <div class="table-wrap">
            <table class="table mods">
              <tbody>
                <For each={list()} fallback={<tr><td class="faint">{modsR.loading ? 'Chargement…' : `Aucun ${noun()}${filter() !== 'all' || q() ? ' ne correspond' : ' pour l’instant'}.`}</td></tr>}>{(m) => (
                  <tr classList={{ disabled: !m.enabled }}>
                    <td class="m-thumb"><ProjectThumb source={m.source} id={m.projectId} name={m.name} server={props.s.id} file={m.file} /></td>
                    <td><div class="m-n">{m.name}</div><div class="faint mono m-f" title={m.file}>{m.file}</div></td>
                    <td class="m-x"><div>
                      <span class="faint mono">{m.version}
                        <Show when={updateOf(m)}>{(u) => (
                          <button type="button" class="tag signal tag-btn" disabled={!can(props.s, 'content') || !!activeTask(props.s.id)} title="Mettre à jour" onClick={() => void update([m.file])}>→ {u().to}</button>
                        )}</Show>
                      </span>
                      <span><span class="tag">{ORIGIN[m.origin] ?? m.origin}</span><Show when={m.enabled && checkR.latest?.clientOnly?.includes(m.file)}><span class="tag warn" title="Ce mod ne sert que dans le jeu : il est inutile sur un serveur">client</span></Show></span>
                      <span class="faint mono m-sz">{fmtBytes(m.size)}</span>
                    </div></td>
                    <td class="m-a">
                      <Show when={can(props.s, 'content')} fallback={<span class="faint">{m.enabled ? 'actif' : 'désactivé'}</span>}>
                        <div class="row-actions"><ConfirmButton label="" confirm="Retirer" icon="trash" onConfirm={() => void remove(m)} /></div>
                        <button type="button" class="switch" classList={{ on: m.enabled }} role="switch" aria-checked={m.enabled}
                          aria-label={`${m.enabled ? 'Désactiver' : 'Activer'} ${m.name}`} onClick={() => void toggle(m)} />
                      </Show>
                    </td>
                  </tr>
                )}</For>
              </tbody>
            </table>
          </div>
        </Show>
      </div>
    </section>
  );
}

// ---- activité ----

const TASK_STATE: Record<string, { label: string; tone: string }> = {
  queued: { label: 'en attente', tone: '' }, running: { label: 'en cours', tone: 'warn' }, succeeded: { label: 'terminée', tone: 'ok' },
  failed: { label: 'échec', tone: 'err' }, cancelled: { label: 'annulée', tone: '' },
};

function Activity(props: { id: string; tick: number }) {
  const [res] = createResource(() => ({ id: props.id, t: props.tick }), async (k) => {
    const { data } = await api.GET('/api/servers/{id}/tasks', { params: { path: { id: k.id } } });
    return data?.tasks ?? [];
  });
  const when = (t: Task) => new Date(t.finishedAt || t.createdAt).toLocaleString('fr-FR', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
  return (
    <Show when={res()?.length}>
      <section class="panel">
        <div class="panel-h"><h3>Activité</h3><span class="sub">tâches du serveur</span></div>
        <div class="panel-b">
          <ul class="activity">
            <For each={res()}>{(t) => (
              <li>
                <span class={`tag ${TASK_STATE[t.state]?.tone ?? ''}`}>{TASK_STATE[t.state]?.label ?? t.state}</span>
                <span>{t.title}</span>
                <span class="faint">{when(t)}</span>
                <Show when={t.error}><div class="act-err">{t.error}</div></Show>
              </li>
            )}</For>
          </ul>
        </div>
      </section>
    </Show>
  );
}
