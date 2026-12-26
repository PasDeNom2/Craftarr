/* Espace « Monde » d'un serveur : import d'un monde (ZIP) et téléchargement, profils d'installation
   (plusieurs modpacks ou mondes sur un même serveur, un seul actif), prégénération avec Chunky. */
import { For, Show, createEffect, createMemo, createResource, createSignal, on, onCleanup } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { KIND, can, isUp, type ServerDTO } from '../lib/fleet';
import { loadPregen, pregenDetail, pregenOf, savePregen, type Pregen } from '../lib/pregen';
import { isAdmin } from '../lib/session';
import { bestVersion } from '../lib/packs';
import { activeTask, applyTask, onTask, type Task } from '../lib/tasks';
import { CatalogSearch, LOADER_LABEL, packSources, type Hit, type Source } from '../ui/catalog';
import { serverAction, ConfirmButton, fmtBytes, toast } from '../ui/bits';
import { DotBar, Slide } from '../ui/fx';
import { Icon } from '../ui/Icon';

type Profile = components['schemas']['ProfileView'];

const day = (ms?: number) => (ms ? new Date(ms).toLocaleDateString('fr-FR', { day: 'numeric', month: 'short', year: 'numeric' }) : '—');

/** Rafraîchit une ressource quand une tâche du serveur se termine. */
function useTaskTick(id: () => string) {
  const [tick, setTick] = createSignal(0);
  const off = onTask((t) => { if (t.serverId === id() && (t.state === 'succeeded' || t.state === 'failed')) setTick((n) => n + 1); });
  onCleanup(off);
  return [tick, () => setTick((n) => n + 1)] as const;
}

export function World(props: { s: ServerDTO }) {
  return (
    <div class="grid-main">
      <div class="stack">
        <WorldPanel s={props.s} />
        <Profiles s={props.s} />
      </div>
      <div class="stack">
        <PregenPanel s={props.s} />
      </div>
    </div>
  );
}

// ---- monde : import et téléchargement ----

function WorldPanel(props: { s: ServerDTO }) {
  const id = () => props.s.id;
  const busy = () => !!activeTask(id());
  const [file, setFile] = createSignal<File>();
  const [sent, setSent] = createSignal<number>(); // progression de l'envoi (0 à 1)
  let input!: HTMLInputElement;

  // XMLHttpRequest plutôt que fetch : seul lui donne la progression d'un envoi
  function upload() {
    const f = file();
    if (!f) return;
    const form = new FormData();
    form.append('file', f);
    const xhr = new XMLHttpRequest();
    xhr.open('POST', `/api/servers/${id()}/world/import`);
    xhr.setRequestHeader('X-Craftarr', '1');
    xhr.upload.onprogress = (e) => { if (e.lengthComputable) setSent(e.loaded / e.total); };
    xhr.onload = () => {
      setSent(undefined);
      let body: unknown;
      try { body = JSON.parse(xhr.responseText); } catch { body = undefined; }
      if (xhr.status >= 200 && xhr.status < 300) {
        applyTask(body as Task);
        setFile(undefined);
        input.value = '';
        toast('Monde reçu : l’import commence');
      } else toast(problemMessage(body, `Envoi refusé (${xhr.status}).`), true);
    };
    xhr.onerror = () => { setSent(undefined); toast('Envoi interrompu.', true); };
    setSent(0);
    xhr.send(form);
  }

  return (
    <section class="panel">
      <div class="panel-h"><h3>Monde</h3><span class="sub">monde principal, Nether et End</span>
        <Show when={can(props.s, 'files.read')}>
          <a class="right btn ghost sm" href={`/api/servers/${id()}/world/download`} download=""><Icon name="download" size="sm" />Télécharger (ZIP)</a>
        </Show>
      </div>
      <div class="panel-b col gap-10">
        <Show when={can(props.s, 'restore')} fallback={<p class="faint">Remplacer le monde demande le droit de restauration.</p>}>
          <p class="faint">Remplacez le monde par une archive ZIP : le dossier du monde (avec son <span class="mono">level.dat</span>) ou son contenu. Un export d’un autre serveur, d’un hébergeur ou d’une partie solo convient ; les dossiers <span class="mono">_nether</span> et <span class="mono">_the_end</span> voisins sont repris.</p>
          <div class="row gap-6 wrap">
            <button class="btn" type="button" disabled={sent() !== undefined} onClick={() => input.click()}>
              <Icon name="upload" size="sm" />{file() ? 'Autre archive' : 'Choisir une archive'}
            </button>
            <input ref={input} type="file" accept=".zip,application/zip" hidden onChange={(e) => setFile(e.currentTarget.files?.[0])} />
            <Show when={file()}><span class="mono">{file()!.name}</span><span class="faint">{fmtBytes(file()!.size)}</span></Show>
          </div>
          <Show when={sent() !== undefined}>
            <div class="col gap-6">
              <div class="row"><span>Envoi de l’archive</span><span class="right faint mono">{Math.round(sent()! * 100)} %</span></div>
              <DotBar value={sent()} rows={2} pitch={5} label="Envoi" />
            </div>
          </Show>
          <Show when={file() && sent() === undefined}>
            <p class="muted">Le monde actuel est sauvegardé d’abord{isUp(props.s.status) ? ' ; le serveur est arrêté le temps de l’échange, puis relancé' : ''}. La prégénération recommence sur le nouveau monde.</p>
            <Slide label="Glisser pour remplacer le monde" done="Envoi lancé" disabled={busy()} onConfirm={upload} />
          </Show>
        </Show>
      </div>
    </section>
  );
}

// ---- profils ----

type NewKind = 'vanilla' | 'paper' | 'purpur' | 'fabric' | 'forge' | 'neoforge' | 'modpack';
const NEW_KINDS: { k: NewKind; label: string }[] = [
  { k: 'vanilla', label: 'Vanilla' }, { k: 'paper', label: 'Paper' }, { k: 'purpur', label: 'Purpur' }, { k: 'fabric', label: 'Fabric' }, { k: 'forge', label: 'Forge' }, { k: 'neoforge', label: 'NeoForge' }, { k: 'modpack', label: 'Modpack' },
];

/** Types qui ne couvrent pas toutes les versions de Minecraft. */
const loaderOf = (k: NewKind): 'forge' | 'neoforge' | '' => (k === 'forge' || k === 'neoforge' ? k : '');

function describe(p: Profile) {
  if (p.kind === 'modpack') return `${p.packName || 'Modpack'}${p.packVersion ? ` ${p.packVersion}` : ''}${p.loader ? ` · ${LOADER_LABEL[p.loader] ?? p.loader}` : ''}`;
  return `${KIND[p.kind] ?? p.kind} ${p.mcVersion || 'dernière version'}`;
}

function Profiles(props: { s: ServerDTO }) {
  const id = () => props.s.id;
  const [tick, bump] = useTaskTick(id);
  const [res] = createResource(() => ({ id: id(), t: tick() }), async (k) => {
    const { data, error } = await api.GET('/api/servers/{id}/profiles', { params: { path: { id: k.id } } });
    if (error) throw new Error(problemMessage(error));
    return data.profiles ?? [];
  });
  const list = () => (res.error ? [] : res.latest ?? []);
  const edit = () => can(props.s, 'content');
  const busy = () => !!activeTask(id());
  const [open, setOpen] = createSignal(''); // profil dont la bascule est ouverte
  const [renaming, setRenaming] = createSignal('');
  const [creating, setCreating] = createSignal(false);

  async function activate(p: Profile) {
    const { data, error } = await api.POST('/api/servers/{id}/profiles/{profile}/activate', { params: { path: { id: id(), profile: p.id } } });
    if (error) return toast(problemMessage(error), true), false;
    applyTask(data);
    setOpen('');
  }
  async function rename(p: Profile, name: string) {
    if (renaming() !== p.id) return; // Entrée puis perte du focus : déjà traité
    setRenaming('');
    if (!name.trim() || name.trim() === p.name) return;
    const { error } = await api.PATCH('/api/servers/{id}/profiles/{profile}', { params: { path: { id: id(), profile: p.id } }, body: { name: name.trim() } });
    if (error) return toast(problemMessage(error), true);
    bump();
  }
  async function remove(p: Profile) {
    const { error } = await api.DELETE('/api/servers/{id}/profiles/{profile}', { params: { path: { id: id(), profile: p.id } } });
    if (error) return toast(problemMessage(error), true);
    toast(`Profil « ${p.name} » supprimé`);
    bump();
  }

  return (
    <section class="panel">
      <div class="panel-h"><h3>Profils d’installation</h3><span class="sub">un seul actif à la fois</span>
        <Show when={edit()}>
          <button class={`right btn sm${creating() ? ' on' : ''}`} disabled={busy()} onClick={() => setCreating(!creating())}><Icon name="plus" size="sm" />Nouveau profil</button>
        </Show>
      </div>
      <Show when={res.error}><div class="panel-b"><div class="note err">{String(res.error?.message ?? res.error)}</div></div></Show>
      <Show when={creating()}><NewProfile s={props.s} onDone={() => { setCreating(false); bump(); }} /></Show>
      <div class="panel-b col gap-6">
        <p class="faint">Chaque profil garde sa propre installation : monde, mods, réglages. Passer de l’un à l’autre range l’installation active et sort celle du profil, sans rien perdre.</p>
        <div class="autos">
          <For each={list()}>{(p) => (
            <>
              <div class="auto-row prof-row" classList={{ 'is-active': p.active }}>
                <span class="auto-ic"><Icon name={p.active ? 'play' : 'layers'} size="sm" /></span>
                <div class="col grow">
                  <Show when={renaming() === p.id} fallback={
                    <strong>{p.name || (p.active ? 'Installation actuelle' : 'Sans nom')} <Show when={p.active}><span class="tag ok">actif</span></Show></strong>
                  }>
                    <input class="input" maxLength={48} value={p.name} autofocus
                      onKeyDown={(e) => { if (e.key === 'Enter') void rename(p, e.currentTarget.value); if (e.key === 'Escape') setRenaming(''); }}
                      onBlur={(e) => void rename(p, e.currentTarget.value)} />
                  </Show>
                  <span class="faint">{describe(p)} · {fmtBytes(p.size)}{!p.mods ? '' : p.mods > 1 ? ` · ${p.mods} fichiers suivis` : ` · ${p.mods} fichier suivi`}</span>
                  <Show when={!p.active}><span class="faint">rangé le {day(p.lastUsedAt || p.createdAt)}</span></Show>
                </div>
                <div class="row-actions">
                  <Show when={edit()}>
                    <button class="btn ghost sm icon" aria-label={`Renommer ${p.name}`} title="Renommer" onClick={() => setRenaming(p.id)}><Icon name="sliders" size="sm" /></button>
                  </Show>
                  <Show when={!p.active && isAdmin()}>
                    <ConfirmButton label="" confirm="Supprimer" icon="trash" disabled={busy()} onConfirm={() => void remove(p)} />
                  </Show>
                  <Show when={!p.active && edit()}>
                    <button class={`btn sm${open() === p.id ? ' on' : ''}`} disabled={busy()} onClick={() => setOpen(open() === p.id ? '' : p.id)}>Activer</button>
                  </Show>
                </div>
              </div>
              <Show when={open() === p.id}>
                <div class="restore">
                  <p class="muted">L’installation active est rangée en profil, puis « {p.name} » ({describe(p)}) prend sa place{isUp(props.s.status) ? ' ; le serveur est arrêté le temps de l’échange, puis relancé' : ''}.</p>
                  <Slide label="Glisser pour activer" done="Bascule lancée" disabled={busy()} onConfirm={() => activate(p)} />
                </div>
              </Show>
            </>
          )}</For>
        </div>
      </div>
    </section>
  );
}

function NewProfile(props: { s: ServerDTO; onDone: () => void }) {
  const [name, setName] = createSignal('');
  const [mode, setMode] = createSignal<'copy' | 'new'>('copy');
  const [kind, setKind] = createSignal<NewKind>('paper');
  const [version, setVersion] = createSignal('');
  const [source, setSource] = createSignal<Source>('modrinth');
  const [pack, setPack] = createSignal<Hit>();
  const [packVer, setPackVer] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const [versions] = createResource(() => mode() === 'new' && kind() !== 'modpack' && (loaderOf(kind()) || 'all' as const), async (l) => {
    const { data, error } = await api.GET('/api/minecraft/versions', { params: { query: { loader: l === 'all' ? '' : l } } });
    if (error) throw new Error(problemMessage(error, 'Liste des versions indisponible.'));
    return data.versions ?? [];
  });
  const [packVersions] = createResource(() => (kind() === 'modpack' && pack() ? { s: source(), p: pack()!.id } : undefined), async (k) => {
    const { data, error } = await api.GET('/api/content/versions', { params: { query: { source: k.s, project: k.p, type: 'modpack' } } });
    if (error) throw new Error(problemMessage(error, 'Versions indisponibles.'));
    return data.versions ?? [];
  });
  const packList = () => (packVersions.error ? [] : packVersions() ?? []);
  const chosenVer = () => packVer() || bestVersion(packList())?.id;
  const ready = createMemo(() => name().trim() && (mode() === 'copy' || kind() !== 'modpack' || pack()));

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (!ready()) return;
    setBusy(true);
    const body = mode() === 'copy'
      ? { name: name().trim(), mode: 'copy' as const }
      : kind() === 'modpack'
        ? { name: name().trim(), mode: 'new' as const, kind: 'modpack' as const, source: source(), project: pack()!.id, version: chosenVer() ?? '' }
        : { name: name().trim(), mode: 'new' as const, kind: kind(), mcVersion: version() };
    const { data, error } = await api.POST('/api/servers/{id}/profiles', { params: { path: { id: props.s.id } }, body });
    setBusy(false);
    if (error) return toast(problemMessage(error), true);
    applyTask(data);
    toast(mode() === 'copy' ? 'Copie de l’installation en cours' : 'Nouvelle installation en préparation');
    props.onDone();
  }

  return (
    <form class="panel-b col gap-10 new-prof" onSubmit={submit}>
      <div class="seg" role="radiogroup" aria-label="Contenu du profil">
        <button type="button" role="radio" aria-checked={mode() === 'copy'} class={mode() === 'copy' ? 'on' : ''} onClick={() => setMode('copy')}>Copie de l’installation actuelle</button>
        <button type="button" role="radio" aria-checked={mode() === 'new'} class={mode() === 'new' ? 'on' : ''} onClick={() => setMode('new')}>Nouvelle installation</button>
      </div>
      <p class="faint">{mode() === 'copy'
        ? 'Un instantané rangé de l’installation actuelle (le monde compris), qui reste active : pratique avant une grosse mise à jour.'
        : 'L’installation actuelle est rangée en profil, et le serveur repart de zéro (monde neuf compris) avec le type choisi.'}</p>
      <label class="pol-row"><span>Nom</span>
        <input class="input" maxLength={48} required placeholder={mode() === 'copy' ? 'Avant la 1.21' : 'Créatif'} value={name()} onInput={(e) => setName(e.currentTarget.value)} />
      </label>
      <Show when={mode() === 'new'}>
        <div class="seg wrap" role="radiogroup" aria-label="Type">
          <For each={NEW_KINDS}>{(x) => <button type="button" role="radio" aria-checked={kind() === x.k} class={kind() === x.k ? 'on' : ''} onClick={() => { if (loaderOf(x.k) !== loaderOf(kind())) setVersion(''); setKind(x.k); }}>{x.label}</button>}</For>
        </div>
        <Show when={kind() !== 'modpack'} fallback={
          <>
            <div class="seg" role="radiogroup" aria-label="Catalogue">
              <For each={packSources()}>{(x) => <button type="button" role="radio" aria-checked={source() === x.id} class={source() === x.id ? 'on' : ''} onClick={() => { setSource(x.id); setPack(undefined); }}>{x.name}</button>}</For>
            </div>
            <CatalogSearch source={source()} type="modpack" selected={pack()?.id} onPick={(h) => { setPack(h); setPackVer(''); if (!name().trim()) setName(h.title.slice(0, 48)); }} />
            <Show when={pack()}>
              <label class="pol-row"><span>Version</span>
                <select class="input" disabled={packVersions.loading} onChange={(e) => setPackVer(e.currentTarget.value)}>
                  <For each={packList()}>{(v) => <option value={v.id} selected={v.id === chosenVer()}>{v.number}{v.mc?.length ? ` · Minecraft ${v.mc.join(', ')}` : ''}</option>}</For>
                </select>
              </label>
            </Show>
          </>
        }>
          <label class="pol-row"><span>Minecraft</span>
            <select class="input" value={version()} onChange={(e) => setVersion(e.currentTarget.value)}>
              <option value="">Dernière version</option>
              <For each={versions.error ? [] : versions() ?? []}>{(v) => <option value={v.id}>{v.id}</option>}</For>
            </select>
          </label>
        </Show>
      </Show>
      <div class="row">
        <button class="btn ghost sm right" type="button" onClick={() => props.onDone()}>Annuler</button>
        <button class="btn primary sm" type="submit" disabled={busy() || !ready() || !!activeTask(props.s.id)}>{mode() === 'copy' ? 'Ranger une copie' : 'Créer et activer'}</button>
      </div>
    </form>
  );
}

// ---- prégénération ----

const DIMS: { k: string; label: string }[] = [
  { k: 'minecraft:overworld', label: 'Monde principal' }, { k: 'minecraft:the_nether', label: 'Nether' }, { k: 'minecraft:the_end', label: 'End' },
];
const RADII = [1000, 2000, 3000, 5000, 10000];

/** Ce que fait la prégénération, et ce qu'elle attend. */
function statusText(p: Pregen, s: ServerDTO): { title: string; hint?: string } {
  const n = s.status.players?.online ?? 0;
  const who = n > 1 ? `${n} joueurs sont connectés` : n === 1 ? 'un joueur est connecté' : 'des joueurs sont connectés';
  const up = s.status.state === 'running';
  if (p.enabled && !up && ['', 'waiting', 'running', 'paused', 'needs_restart'].includes(p.status))
    return { title: 'En attente du serveur', hint: p.progress > 0 ? 'La génération reprendra dès qu’il tournera.' : 'La génération commencera dès qu’il tournera.' };
  switch (p.status) {
    case 'installing': return { title: 'Installation de Chunky…' };
    case 'needs_restart': return { title: 'Redémarrage nécessaire', hint: 'Chunky est installé : il sera chargé au prochain démarrage du serveur.' };
    case 'waiting': return { title: 'Prête, en attente', hint: `La génération commencera quand le serveur sera vide : ${who}.` };
    case 'running': return { title: 'Génération en cours' };
    case 'paused': return { title: 'En pause', hint: p.message === 'players' ? `La génération reprendra quand le serveur sera vide : ${who}.` : undefined };
    case 'done': return { title: 'Terminée' };
    case 'error': return { title: 'Erreur' };
    case 'unsupported': return { title: 'Indisponible pour ce type de serveur' };
    default: return p.enabled ? { title: 'Démarrage…' } : { title: 'Désactivée', hint: p.progress > 0 ? `${p.progress.toLocaleString('fr-FR')} % déjà générés : la réactiver reprendra où elle en était.` : undefined };
  }
}

function PregenPanel(props: { s: ServerDTO }) {
  const id = () => props.s.id;
  const [failed, setFailed] = createSignal<string>();
  createEffect(on(id, async (k) => setFailed(await loadPregen(k))));
  const p = () => pregenOf(id());
  const [draft, setDraft] = createSignal<{ enabled: boolean; radius: number; worlds: string[]; pausePlayers: boolean }>();
  const form = () => draft() ?? (p() ? { enabled: p()!.enabled, radius: p()!.radius, worlds: p()!.worlds ?? [], pausePlayers: p()!.pausePlayers } : undefined);
  const set = (patch: Partial<NonNullable<ReturnType<typeof form>>>) => setDraft({ ...form()!, ...patch });
  const dirty = () => !!draft() && JSON.stringify(draft()) !== JSON.stringify({ enabled: p()!.enabled, radius: p()!.radius, worlds: p()!.worlds ?? [], pausePlayers: p()!.pausePlayers });
  const restarts = () => !!p() && !!draft() && p()!.progress > 0 && (draft()!.radius !== p()!.radius || draft()!.worlds.join() !== (p()!.worlds ?? []).join());
  const edit = () => can(props.s, 'settings');
  const [saving, setSaving] = createSignal(false);
  const area = () => { const r = form()?.radius ?? 0; return Math.round(((2 * r) / 16) ** 2); };

  async function save() {
    const f = form()!;
    if (!f.worlds.length) return toast('Choisissez au moins une dimension.', true);
    setSaving(true);
    const err = await savePregen(id(), f);
    setSaving(false);
    if (err) return toast(err, true);
    setDraft(undefined);
    toast(f.enabled ? 'Prégénération activée' : 'Prégénération désactivée');
  }

  /** Activer, désactiver, pause : effet immédiat. À l'activation, le rayon et les dimensions choisis sont pris en compte. */
  async function flip(patch: { enabled?: boolean; pausePlayers?: boolean }) {
    const c = p()!, base = patch.enabled ? form()! : { enabled: c.enabled, radius: c.radius, worlds: c.worlds ?? [], pausePlayers: c.pausePlayers };
    if (!base.worlds.length) return toast('Choisissez au moins une dimension.', true);
    set(patch); // l'interrupteur répond tout de suite
    setSaving(true);
    const err = await savePregen(id(), { ...base, ...patch });
    setSaving(false);
    if (err) {
      set({ enabled: p()!.enabled, pausePlayers: p()!.pausePlayers });
      toast(err, true);
    } else if (patch.enabled !== undefined) toast(patch.enabled ? 'Prégénération activée' : 'Prégénération désactivée');
    if (!dirty()) setDraft(undefined);
  }

  /** Continuer même avec des joueurs : seul ce réglage change, tout de suite. */
  async function goAnyway() {
    const c = p()!;
    const err = await savePregen(id(), { enabled: c.enabled, radius: c.radius, worlds: c.worlds, pausePlayers: false });
    if (err) return toast(err, true);
    if (draft()) set({ pausePlayers: false });
    toast('La génération continue avec des joueurs connectés');
  }
  const waitsPlayers = () => p()?.enabled && (p()!.status === 'waiting' || (p()!.status === 'paused' && p()!.message === 'players')) && props.s.status.state === 'running';
  const barred = () => !!p()?.enabled && !['', 'unsupported', 'error'].includes(p()!.status);

  return (
    <section class="panel">
      <div class="panel-h"><h3>Prégénération</h3><span class="sub">Chunky</span></div>
      <Show when={failed()}><div class="panel-b"><div class="note err">{failed()}</div></div></Show>
      <Show when={p()}>
        <div class="panel-b col gap-10 policy">
          <Show when={!p()!.supported} fallback={
            <p class="faint">Génère le terrain à l’avance autour du point d’apparition : plus de saccades quand les joueurs explorent. Chunky est installé automatiquement ; la génération se met en pause dès qu’un joueur se connecte.</p>
          }>
            <div class="note warn">Chunky est un mod ou un plugin : la prégénération demande un serveur Paper, Purpur, Fabric, Forge, NeoForge ou un modpack.</div>
          </Show>
          <div class="pg-state">
            <div class="row"><strong>{statusText(p()!, props.s).title}</strong>
              <Show when={barred() && p()!.status !== 'installing'}><span class="right pg-pct mono">{p()!.progress.toLocaleString('fr-FR')} %</span></Show>
            </div>
            <Show when={barred()}>
              <DotBar value={p()!.status === 'installing' ? undefined : p()!.progress / 100} rows={3} pitch={5} tone={p()!.status === 'running' || p()!.status === 'done' ? 'ok' : undefined} label="Prégénération" />
            </Show>
            <Show when={barred() && (p()!.status === 'running' || p()!.status === 'paused')}>
              <span class="faint">{DIMS.find((d) => d.k === (p()!.worlds ?? [])[p()!.worldIndex])?.label ?? ''}{(p()!.worlds ?? []).length > 1 ? ` (${p()!.worldIndex + 1} sur ${(p()!.worlds ?? []).length})` : ''}{pregenDetail(p()!) ? ` · ${pregenDetail(p()!)}` : ''}</span>
            </Show>
            <Show when={statusText(p()!, props.s).hint}><p class="faint">{statusText(p()!, props.s).hint}</p></Show>
            <Show when={waitsPlayers() && edit()}><div><button class="btn sm" type="button" onClick={() => void goAnyway()}><Icon name="play" size="sm" />Générer quand même</button></div></Show>
            <Show when={p()!.enabled && p()!.status === 'needs_restart' && props.s.status.state === 'running' && can(props.s, 'control')}>
              <div><button class="btn sm" type="button" onClick={() => void serverAction(id(), 'restart')}><Icon name="restart" size="sm" />Redémarrer maintenant</button></div>
            </Show>
            <Show when={p()!.status === 'error' && p()!.message}><div class="note err">{p()!.message}</div></Show>
          </div>
          <div class="pol-row"><span>Activer</span>
            <button class={`switch${form()!.enabled ? ' on' : ''}`} role="switch" aria-checked={form()!.enabled} aria-label="Activer la prégénération"
              disabled={!edit() || saving() || (!p()!.supported && !form()!.enabled)} onClick={() => void flip({ enabled: !form()!.enabled })} />
          </div>
          <label class="pol-row"><span>Rayon (blocs)</span>
            <input class="input mono" type="number" min={100} max={50000} step={100} value={form()!.radius} disabled={!edit()} list="pg-radii"
              onChange={(e) => set({ radius: Math.max(100, Math.min(50000, Number(e.currentTarget.value) || 3000)) })} />
            <datalist id="pg-radii"><For each={RADII}>{(r) => <option value={r} />}</For></datalist>
          </label>
          <p class="faint pol-hint">≈ {area().toLocaleString('fr-FR')} tronçons par dimension. Comptez quelques minutes pour 1&nbsp;000 blocs, plusieurs heures au-delà de 5&nbsp;000 selon la machine.</p>
          <div class="eyebrow mt-8">Dimensions</div>
          <For each={DIMS}>{(d) => (
            <label class="pol-row"><span>{d.label}</span>
              <input type="checkbox" checked={form()!.worlds.includes(d.k)} disabled={!edit()}
                onChange={(e) => set({ worlds: e.currentTarget.checked ? DIMS.map((x) => x.k).filter((k) => k === d.k || form()!.worlds.includes(k)) : form()!.worlds.filter((k) => k !== d.k) })} />
            </label>
          )}</For>
          <div class="pol-row"><span>Pause si des joueurs sont connectés</span>
            <button class={`switch${form()!.pausePlayers ? ' on' : ''}`} role="switch" aria-checked={form()!.pausePlayers} aria-label="Pause si des joueurs sont connectés"
              disabled={!edit() || saving()} onClick={() => void flip({ pausePlayers: !form()!.pausePlayers })} />
          </div>
          <Show when={restarts()}><div class="note warn">Nouveau rayon ou nouvelles dimensions : la prégénération recommencera depuis le début.</div></Show>
          <Show when={edit()}>
            <div class="row"><button class="btn primary sm right" disabled={!dirty() || saving()} onClick={() => void save()}>Enregistrer</button></div>
          </Show>
        </div>
      </Show>
    </section>
  );
}
