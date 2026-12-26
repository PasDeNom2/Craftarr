/* Espace « Fichiers » : navigation dans le dossier du serveur, éditeur de texte (conflits détectés,
   historique des 20 dernières écritures), dépôt et téléchargement de fichiers. */
import { For, Show, createEffect, createResource, createSignal, on, onCleanup, onMount } from 'solid-js';
import { useBeforeLeave, useLocation, useSearchParams } from '@solidjs/router';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { can, type ServerDTO } from '../lib/fleet';
import { ConfirmButton, bring, fmtBytes, toast, val } from '../ui/bits';
import type { Editor } from '../ui/editor';
import { Icon } from '../ui/Icon';

type Entry = components['schemas']['Entry'];
type Version = components['schemas']['FileVersion'];

const join = (dir: string, name: string) => (dir === '.' || !dir ? name : `${dir}/${name}`);
const parent = (p: string) => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '.');
const when = (ms: number) => new Date(ms).toLocaleString('fr-FR', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
const TEXTY = /\.(properties|json|json5|toml|ya?ml|txt|cfg|conf|ini|log|md|mcmeta|snbt|js|zs|sh|csv|xml|lang|secret|dat|dat_old|nbt|schem|schematic|litematic)$/i;
const NBT = /\.(dat|dat_old|nbt|schem|schematic|litematic)$/i;

export function Files(props: { s: ServerDTO }) {
  const id = () => props.s.id;
  // dossier et fichier ouverts sont dans l'adresse : un lien ou un retour en arrière retrouve sa place
  const [q, setQ] = useSearchParams<{ d?: string; f?: string }>();
  const loc = useLocation();
  const dir = () => q.d || '.';
  const setDir = (d: string) => { setPicked([]); setQ({ d: d === '.' ? undefined : d }); };
  const [picked, setPicked] = createSignal<string[]>([]);
  const pick = (n: string) => setPicked(picked().includes(n) ? picked().filter((x) => x !== n) : [...picked(), n]);
  const [tick, setTick] = createSignal(0);
  const [listing] = createResource(() => ({ id: id(), dir: dir(), t: tick() }), async (k) => {
    const { data, error } = await api.GET('/api/servers/{id}/files', { params: { path: { id: k.id }, query: { path: k.dir } } });
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const entries = () => (listing.error ? [] : listing.latest?.entries ?? []);

  // fichier ouvert
  let pane!: HTMLDivElement;
  const [open, setOpen] = createSignal<{ path: string; sha: string; text: string } | null>(null);
  const [text, setText] = createSignal('');
  const [saving, setSaving] = createSignal(false);
  const [hist, setHist] = createSignal<Version[] | null>(null);
  const [viewing, setViewing] = createSignal<string | null>(null); // version affichée (lecture seule)
  const [renaming, setRenaming] = createSignal('');
  const dirty = () => !!open() && viewing() === null && text() !== open()!.text;

  useBeforeLeave((e) => {
    if (!dirty()) return;
    const to = typeof e.to === 'string' ? new URL(e.to, location.origin) : undefined;
    if (to?.pathname === loc.pathname && to.searchParams.get('f') === q.f) return; // autre dossier, même fichier
    if (!confirm('Abandonner les modifications non enregistrées ?')) e.preventDefault();
  });
  const openFile = (path: string) => { if (q.f === path) void load(path); else setQ({ f: path }); };
  createEffect(on(() => q.f, (p) => { if (p) void load(p); else setOpen(null); }));
  async function load(path: string) {
    const { data, error } = await api.GET('/api/servers/{id}/files/text', { params: { path: { id: id() }, query: { path } } });
    if (path !== q.f) return; // un autre fichier a été ouvert entre-temps
    if (error) { setOpen(null); return toast(problemMessage(error), true); }
    setOpen({ path: data.path, sha: data.sha256, text: data.content });
    setText(data.content);
    setHist(null);
    setViewing(null);
    bring(pane);
  }
  async function save() {
    const o = open();
    if (!o || !dirty() || saving()) return;
    setSaving(true);
    const { data, error } = await api.PUT('/api/servers/{id}/files/text', { params: { path: { id: id() } }, body: { path: o.path, content: text(), sha256: o.sha } });
    setSaving(false);
    if (error) return toast(problemMessage(error), true);
    if (data.content) setText(data.content); // fichier NBT : forme relue
    setOpen({ path: o.path, sha: data.sha256, text: text() });
    setHist(null);
    setTick((n) => n + 1);
    toast(o.path === 'server.properties' && props.s.status.state !== 'stopped' ? 'Enregistré · pris en compte au prochain redémarrage' : 'Enregistré');
  }
  async function showHistory() {
    const o = open();
    if (!o) return;
    if (hist()) return setHist(null);
    const { data, error } = await api.GET('/api/servers/{id}/files/history', { params: { path: { id: id() }, query: { path: o.path } } });
    if (error) return toast(problemMessage(error), true);
    setHist(data.versions ?? []);
  }
  async function viewVersion(v: Version) {
    const o = open();
    if (!o) return;
    const { data, error } = await api.GET('/api/servers/{id}/files/history', { params: { path: { id: id() }, query: { path: o.path, version: v.id } } });
    if (error) return toast(problemMessage(error), true);
    setViewing(v.id);
    setText(data.content ?? '');
  }
  function restoreVersion() { const t = text(); setViewing(null); setText(t); } // devient une modification à enregistrer
  function closeVersion() { setViewing(null); setText(open()?.text ?? ''); }

  async function op(body: { op: 'mkdir' | 'rename' | 'delete'; path: string; to?: string }) {
    const { error } = await api.POST('/api/servers/{id}/files/op', { params: { path: { id: id() } }, body });
    if (error) return toast(problemMessage(error), true), false;
    setTick((n) => n + 1);
    return true;
  }
  async function mkdir() {
    const name = prompt('Nom du nouveau dossier');
    if (name?.trim()) await op({ op: 'mkdir', path: join(dir(), name.trim()) });
  }
  async function rename(e: Entry, to: string) {
    if (renaming() !== e.name) return; // Entrée retire le champ, qui perd alors le focus : déjà traité
    to = to.trim();
    setRenaming('');
    if (!to || to === e.name) return;
    const from = join(dir(), e.name);
    if (await op({ op: 'rename', path: from, to: join(dir(), to) }) && open()?.path === from) close();
  }
  const close = () => { setText(open()?.text ?? ''); setViewing(null); setQ({ f: undefined }); };
  async function bulk(kind: 'delete' | 'move') {
    let to = '';
    if (kind === 'move') {
      const d = prompt('Déplacer vers quel dossier ? (chemin depuis la racine du serveur, vide = racine)', dir() === '.' ? '' : dir());
      if (d === null) return;
      to = d.trim().replace(/^\/+|\/+$/g, '') || '.';
    }
    let n = 0;
    for (const name of picked()) {
      const p = join(dir(), name);
      if (!(await op(kind === 'move' ? { op: 'rename', path: p, to: join(to, name) } : { op: 'delete', path: p }))) break;
      if (open()?.path === p || open()?.path.startsWith(p + '/')) close();
      n++;
    }
    if (n) toast(kind === 'move' ? `${n} élément${n > 1 ? 's' : ''} déplacé${n > 1 ? 's' : ''}` : `${n} élément${n > 1 ? 's' : ''} supprimé${n > 1 ? 's' : ''}`);
    setPicked([]);
  }
  async function remove(e: Entry) {
    const p = join(dir(), e.name);
    if (await op({ op: 'delete', path: p })) {
      if (open()?.path === p || open()?.path.startsWith(p + '/')) close();
      toast(`${e.name} supprimé`);
    }
  }
  let upload!: HTMLInputElement;
  const [uploading, setUploading] = createSignal('');
  const [over, setOver] = createSignal(false);
  async function onUpload(list: FileList | null) {
    for (const f of Array.from(list ?? [])) {
      setUploading(f.name);
      const fd = new FormData();
      fd.append('file', f);
      const r = await fetch(`/api/servers/${id()}/files/upload?path=${encodeURIComponent(join(dir(), f.name))}`, {
        method: 'PUT', body: fd, headers: { 'X-Craftarr': '1' }, credentials: 'same-origin',
      }).catch(() => undefined);
      if (!r?.ok) {
        const p = await r?.json().catch(() => null);
        toast(`${f.name} : ${p?.detail ?? (r ? `erreur ${r.status}` : 'Le serveur Craftarr ne répond pas.')}`, true);
      } else toast(`${f.name} déposé`);
    }
    setUploading('');
    upload.value = '';
    setTick((n) => n + 1);
  }

  // Ctrl+S
  onMount(() => {
    const key = (e: KeyboardEvent) => { if ((e.ctrlKey || e.metaKey) && e.key === 's' && open()) { e.preventDefault(); void save(); } };
    window.addEventListener('keydown', key);
    onCleanup(() => window.removeEventListener('keydown', key));
  });

  const crumbs = () => (dir() === '.' ? [] : dir().split('/'));

  // l'éditeur se charge au premier fichier ouvert ; d'ici là, un champ simple affiche le texte
  let host!: HTMLDivElement;
  const [editor, setEditor] = createSignal<Editor>();
  const locked = () => !can(props.s, 'files.write') || viewing() !== null;
  createEffect(on(() => !!open(), (on_) => {
    if (!on_) { editor()?.destroy(); setEditor(undefined); return; }
    void import('../ui/editor').then((m) => { if (open() && host?.isConnected) setEditor(m.createEditor(host, 'Contenu du fichier', setText)); })
      .catch(() => { /* hors ligne : le champ simple reste utilisable */ });
  }));
  createEffect(() => { const o = open(); if (o) editor()?.set(text(), o.path, locked()); });
  onCleanup(() => editor()?.destroy());

  return (
    <section class="panel files">
      <nav class="tree" classList={{ 'drop-on': over() }} aria-label="Arborescence"
        onDragOver={(e) => { if (can(props.s, 'files.write') && e.dataTransfer?.types.includes('Files')) { e.preventDefault(); setOver(true); } }}
        onDragLeave={() => setOver(false)}
        onDrop={(e) => { if (!over()) return; e.preventDefault(); setOver(false); void onUpload(e.dataTransfer?.files ?? null); }}>
        <div class="tree-h">
          <button class="crumb" onClick={() => setDir('.')}><Icon name="files" size="sm" />serveur</button>
          <For each={crumbs()}>{(c, i) => (
            <>
              <span class="faint">/</span>
              <button class="crumb" onClick={() => setDir(crumbs().slice(0, i() + 1).join('/'))}>{c}</button>
            </>
          )}</For>
        </div>
        <Show when={can(props.s, 'files.write')}>
          <div class="tree-tools">
            <button class="btn ghost sm" onClick={() => void mkdir()}><Icon name="plus" size="sm" /> Dossier</button>
            <button class="btn ghost sm" disabled={!!uploading()} onClick={() => upload.click()}><Icon name="upload" size="sm" /> {uploading() ? `Envoi de ${uploading()}…` : 'Déposer'}</button>
            <input ref={upload} type="file" multiple hidden onChange={() => void onUpload(upload.files)} />
          </div>
        </Show>
        <Show when={picked().length}>
          <div class="tree-tools"><span class="faint">{picked().length} sélectionné{picked().length > 1 ? 's' : ''}</span>
            <button class="btn ghost sm" type="button" onClick={() => void bulk('move')}>Déplacer</button>
            <ConfirmButton label="Supprimer" confirm="Confirmer ?" icon="trash" onConfirm={() => void bulk('delete')} />
            <button class="btn ghost sm icon" type="button" aria-label="Annuler la sélection" onClick={() => setPicked([])}><Icon name="x" size="sm" /></button></div>
        </Show>
        <Show when={listing.error}><div class="note err">{String(listing.error?.message ?? listing.error)}</div></Show>
        <div class="tree-list">
          <Show when={dir() !== '.'}>
            <button class="tree-it" onClick={() => setDir(parent(dir()))}><Icon name="chevR" size="sm" /><span>..</span></button>
          </Show>
          <For each={entries()}>{(e) => {
            const p = () => join(dir(), e.name);
            return (
              <div class={`tree-it${open()?.path === p() ? ' on' : ''}`}>
                <Show when={can(props.s, 'files.write')}>
                  <input class="tree-ck" type="checkbox" checked={picked().includes(e.name)} onChange={() => pick(e.name)} aria-label={`Sélectionner ${e.name}`} />
                </Show>
                <Show when={renaming() === e.name} fallback={
                  <button class="tree-open" title={e.name} onClick={() => (e.dir ? setDir(p()) : TEXTY.test(e.name) || e.size < 64 << 10 ? void openFile(p()) : window.open(`/api/servers/${id()}/files/download?path=${encodeURIComponent(p())}`))}>
                    <Icon name={e.dir ? 'files' : 'file'} size="sm" /><span class="tree-n">{e.name}</span>
                    <span class="faint mono tree-s">{e.dir ? '' : fmtBytes(e.size)}</span>
                  </button>
                }>
                  <input class="input tree-rn" value={e.name} ref={(el) => queueMicrotask(() => { el.focus(); el.select(); })}
                    onKeyDown={(ev) => { if (ev.key === 'Enter') void rename(e, ev.currentTarget.value); if (ev.key === 'Escape') setRenaming(''); }}
                    onBlur={(ev) => void rename(e, ev.currentTarget.value)} aria-label={`Nouveau nom de ${e.name}`} />
                </Show>
                <div class="row-actions">
                  <Show when={!e.dir}>
                    <a class="btn ghost sm icon" href={`/api/servers/${id()}/files/download?path=${encodeURIComponent(p())}`} aria-label={`Télécharger ${e.name}`}><Icon name="download" size="sm" /></a>
                  </Show>
                  <Show when={can(props.s, 'files.write')}>
                    <button class="btn ghost sm icon" aria-label={`Renommer ${e.name}`} onClick={() => setRenaming(e.name)}><Icon name="wand" size="sm" /></button>
                    <ConfirmButton label="" confirm="Supprimer" icon="trash" onConfirm={() => void remove(e)} />
                  </Show>
                </div>
              </div>
            );
          }}</For>
          <Show when={val(listing) && !entries().length}><p class="faint tree-empty">Dossier vide</p></Show>
        </div>
      </nav>

      <div class="editor" ref={pane}>
        <Show when={open()} fallback={<div class="empty"><div class="display">Aucun fichier ouvert</div><div>Choisissez un fichier texte dans la liste : réglages, configuration des mods, listes…</div></div>}>
          <div class="editor-h">
            <Icon name="file" size="sm" /><span class="mono">{open()!.path}</span>
            <Show when={dirty()}><span class="tag warn">modifié</span></Show>
            <Show when={viewing()}><span class="tag">version du {when(Number(viewing()) / 1e6)}</span></Show>
            <div class="right row">
              <Show when={viewing()} fallback={
                <>
                  <button class={`btn ghost sm${hist() ? ' on' : ''}`} onClick={() => void showHistory()}>Historique</button>
                  <a class="btn ghost sm icon" href={`/api/servers/${id()}/files/download?path=${encodeURIComponent(open()!.path)}`} aria-label="Télécharger"><Icon name="download" size="sm" /></a>
                  <Show when={can(props.s, 'files.write')}><button class="btn primary sm" disabled={!dirty() || saving()} onClick={() => void save()}>Enregistrer</button></Show>
                </>
              }>
                <button class="btn ghost sm" onClick={closeVersion}>Fermer</button>
                <Show when={can(props.s, 'files.write')}><button class="btn sm" onClick={restoreVersion}>Reprendre cette version</button></Show>
              </Show>
            </div>
          </div>
          <Show when={NBT.test(open()!.path)}>
            <p class="faint editor-note"><Icon name="alert" size="xs" /> Fichier NBT affiché en texte (SNBT). Il ne peut être enregistré que serveur arrêté.</p>
          </Show>
          <Show when={open()!.path === 'server.properties'}>
            <p class="faint editor-note"><Icon name="alert" size="xs" /> Les réglages définis dans l’onglet Réglages remplacent ces valeurs à chaque démarrage.</p>
          </Show>
          <Show when={hist()}>
            <div class="hist">
              <Show when={hist()!.length} fallback={<span class="faint">Aucune version précédente : l’historique commence à la première écriture depuis Craftarr.</span>}>
                <For each={hist()!}>{(v) => (
                  <button class={`btn ghost sm${viewing() === v.id ? ' on' : ''}`} onClick={() => void viewVersion(v)}>{when(v.at)} · {fmtBytes(v.size)}</button>
                )}</For>
              </Show>
            </div>
          </Show>
          <div class="code">
            <div class="code-ed" ref={host} hidden={!editor()} />
            <Show when={!editor()}>
              <textarea class="code-ta" spellcheck={false} value={text()} readOnly={locked()} onInput={(e) => setText(e.currentTarget.value)} aria-label={`Contenu de ${open()!.path}`} />
            </Show>
          </div>
        </Show>
      </div>
    </section>
  );
}
