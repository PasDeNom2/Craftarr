/* Recherche dans les catalogues (Modrinth, CurseForge) et réglage de la clé CurseForge. */
import { dec } from '../lib/num';
import { For, Show, createEffect, createMemo, createResource, createSignal, on, onCleanup } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { auth } from '../lib/session';
import { Icon } from './Icon';
import { toast } from './bits';

export type Hit = components['schemas']['Hit'];
export type Source = string; // modrinth, curseforge ou src_… (catalogue personnalisé)
type Loader = 'fabric' | 'forge' | 'neoforge' | 'quilt' | 'paper' | 'purpur' | '';

export const SOURCE_LABEL: Record<string, string> = { modrinth: 'Modrinth', curseforge: 'CurseForge' };
const [custom, setCustom] = createSignal<{ id: string; name: string }[]>([]);
let asked = false;
/** Catalogues de modpacks proposés : les deux publics, puis ceux de l'administrateur. */
export function packSources(): { id: Source; name: string }[] {
  if (!asked) {
    asked = true;
    void api.GET('/api/content/sources').then(({ data }) => setCustom((data?.sources ?? []).filter((x) => x.enabled)));
  }
  return [{ id: 'modrinth', name: 'Modrinth' }, { id: 'curseforge', name: 'CurseForge' }, ...custom()];
}
export const sourceName = (id: string) => SOURCE_LABEL[id] ?? custom().find((x) => x.id === id)?.name ?? 'Catalogue supprimé';

/** Fiche d'un projet : description nettoyée par le serveur (ni script, ni style, ni image). */
export function ProjectSheet(props: { source: Source; id: string }) {
  const [res] = createResource(() => ({ source: props.source, project: props.id }), async (query) => {
    const { data, error } = await api.GET('/api/content/project', { params: { query } });
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const d = () => (res.error ? undefined : res.latest);
  return (
    <div class="proj">
      <Show when={res.error}><p class="faint">{(res.error as Error).message}</p></Show>
      <Show when={d()}>
        <div class="row wrap"><strong>{d()!.title}</strong><span class="faint mono">{fmtCount(d()!.downloads)} téléchargements</span>
          <Show when={d()!.updated > 0}><span class="faint">mis à jour le {new Date(d()!.updated).toLocaleDateString('fr-FR', { day: 'numeric', month: 'short', year: 'numeric' })}</span></Show>
          <Show when={d()!.url}><a class="linkish right" href={d()!.url} target="_blank" rel="noopener noreferrer">Page du projet</a></Show></div>
        <Show when={d()!.html} fallback={<p>{d()!.summary}</p>}><div class="project" innerHTML={d()!.html} /></Show>
      </Show>
    </div>
  );
}

export const LOADER_LABEL: Record<string, string> = { fabric: 'Fabric', forge: 'Forge', neoforge: 'NeoForge', quilt: 'Quilt', paper: 'Paper', purpur: 'Purpur' };

/** Icône d'un projet : celle du catalogue (servie par Craftarr), sinon celle du jar, sinon l'initiale du nom. */
export function ProjectThumb(props: { source?: string; id?: string; name: string; server?: string; file?: string }) {
  const urls = createMemo(() => {
    const l: string[] = [];
    if (props.id && (props.source === 'modrinth' || props.source === 'curseforge')) l.push(`/api/content/icon?source=${props.source}&project=${encodeURIComponent(props.id)}`);
    if (props.server && props.file) l.push(`/api/servers/${props.server}/mods/${encodeURIComponent(props.file)}/icon`);
    return l;
  }, undefined, { equals: (a, b) => a.join() === b.join() });
  const [at, setAt] = createSignal(0);
  createEffect(on(urls, () => setAt(0), { defer: true }));
  return (
    <span class="thumb pthumb" aria-hidden="true">
      <Show when={urls()[at()]} keyed fallback={<span class="pt-l">{(props.name.match(/[\p{L}\p{N}]/u)?.[0] ?? '?').toUpperCase()}</span>}>
        {(u) => <img src={u} alt="" loading="lazy" decoding="async" draggable={false}
          ref={(el) => queueMicrotask(() => { if (!el.complete) el.classList.add('wait'); })} onLoad={(e) => e.currentTarget.classList.remove('wait')} onError={() => setAt(at() + 1)} />}
      </Show>
    </span>
  );
}

export const fmtCount = (n: number) =>
  n >= 1e6 ? `${dec(n / 1e6)} M` : n >= 1e3 ? `${Math.round(n / 1e3)} k` : String(n);

class NoKey extends Error {}

type Part = { hits: Hit[]; total: number; got: number; error?: Error };

/** Résultats de plusieurs catalogues : un de chaque à tour de rôle, le classement de chacun est conservé. */
function mix(lists: Hit[][]): Hit[] {
  const out: Hit[] = [];
  for (let i = 0; lists.some((l) => i < l.length); i++) for (const l of lists) if (l[i]) out.push(l[i]!);
  return out;
}

export function CatalogSearch(props: {
  source: Source; type: 'modpack' | 'mod' | 'plugin'; mc?: string; loader?: string;
  selected?: string; action?: string; onPick: (h: Hit) => void; onAll?: () => void;
}) {
  const [q, setQ] = createSignal('');
  const [debounced, setDebounced] = createSignal('');
  let timer: number | undefined;
  createEffect(on(q, (v) => { clearTimeout(timer); timer = window.setTimeout(() => setDebounced(v.trim()), 300); }, { defer: true }));
  onCleanup(() => clearTimeout(timer));

  const all = () => props.source === 'all';
  const [parts, setParts] = createSignal<Record<Source, Part>>({});
  const [hits, setHits] = createSignal<Hit[]>([]);
  const [loading, setLoading] = createSignal(true);
  const [again, setAgain] = createSignal(0);
  // clé comparée par valeur : un parent qui se re-rend ne relance pas la recherche
  const key = createMemo(() => JSON.stringify({ q: debounced(), sources: all() ? packSources().map((x) => x.id) : [props.source], type: props.type, mc: props.mc ?? '', loader: props.loader ?? '', n: again() }));
  let run = 0;
  async function load(more: boolean) {
    const id = ++run;
    const k = JSON.parse(key()) as { q: string; sources: Source[]; type: 'modpack' | 'mod' | 'plugin'; mc: string; loader: Loader };
    const before = more ? parts() : {};
    setLoading(true);
    const list = await Promise.all(k.sources.map(async (source): Promise<[Source, Part]> => {
      const old = before[source];
      if (more && (!old || old.error || old.got >= old.total)) return [source, { ...(old ?? { total: 0, got: 0 }), hits: [] }];
      try {
        const { data, error, response } = await api.GET('/api/content/search', { params: { query: { q: k.q, source, type: k.type, mc: k.mc, loader: k.loader, offset: old?.got ?? 0 } } });
        if (response.status === 412) throw new NoKey(problemMessage(error));
        if (error) throw new Error(problemMessage(error, 'Recherche impossible.'));
        const h = data.hits ?? [];
        // les catalogues servent des pages de 24 ; une page vide termine la liste
        return [source, { hits: h, total: h.length ? data.total : 0, got: (old?.got ?? 0) + 24 }];
      } catch (e) { return [source, { hits: [], total: old?.total ?? 0, got: old?.got ?? 0, error: e as Error }]; }
    }));
    if (id !== run) return; // une recherche plus récente est partie
    const seen = new Set(more ? hits().map((h) => h.source + h.id) : []);
    const fresh = mix(list.map(([, p]) => p.hits)).filter((h) => !seen.has(h.source + h.id));
    setHits(more ? [...hits(), ...fresh] : fresh);
    setParts(Object.fromEntries(list));
    setLoading(false);
  }
  createEffect(on(key, () => void load(false)));
  const states = () => Object.entries(parts());
  const errors = () => states().filter(([, p]) => p.error && !(p.error instanceof NoKey));
  const noKey = () => states().some(([, p]) => p.error instanceof NoKey);
  const total = () => states().reduce((n, [, p]) => n + p.total, 0);
  const canMore = () => states().some(([, p]) => !p.error && p.got < p.total);
  const link = () => /(modrinth|curseforge)\.com\//i.test(debounced());

  return (
    <div class="catalog">
      <div class="cat-search">
        <Icon name="search" size="sm" />
        <input class="input" type="search" placeholder={props.type === 'modpack' ? 'Nom du modpack, ou lien de sa page…' : 'Rechercher un mod…'}
          value={q()} onInput={(e) => setQ(e.currentTarget.value)} onKeyDown={(e) => { if (e.key === 'Enter') e.preventDefault(); }} aria-label="Rechercher" />
        <Show when={hits().length}><span class="faint mono">{fmtCount(total())} {total() > 1 ? 'résultats' : 'résultat'}</span></Show>
      </div>
      <For each={errors()}>{([s, p]) => <p class="faint cat-msg"><Icon name="alert" size="sm" />{sourceName(s)} : {p.error!.message}<button class="linkish" type="button" onClick={() => setAgain(again() + 1)}>Réessayer</button></p>}</For>
      <Show when={noKey() && (!all() || !loading())}>
        <Show when={all()} fallback={<CurseForgeKey onSaved={() => setAgain(again() + 1)} />}>
          <details class="cat-key"><summary class="faint">CurseForge n’est pas inclus : il demande une clé gratuite.</summary><CurseForgeKey onSaved={() => setAgain(again() + 1)} /></details>
        </Show>
      </Show>
      <div class="cat-grid" classList={{ loading: loading() }} aria-busy={loading()}>
        <Show when={loading() && !hits().length}><For each={Array.from({ length: 12 })}>{() => <div class="cat-item skel" aria-hidden="true"><span class="thumb" /><div class="ci-b"><i /><i /><i /></div></div>}</For></Show>
        <For each={hits()}>{(h) => (
          <button type="button" class="cat-item" classList={{ on: props.selected === h.id }} onClick={() => props.onPick(h)} aria-pressed={props.selected === h.id}>
            <ProjectThumb source={h.source} id={h.id} name={h.title} />
            <div class="ci-b">
              <div class="ci-t"><b>{h.title}</b><span class="faint">{h.author ? `par ${h.author}` : ''}</span></div>
              <p class="ci-s">{h.summary}</p>
              <div class="ci-m">
                <Show when={all()}><span class="tag">{sourceName(h.source)}</span></Show>
                <span class="mono"><Icon name="download" size="xs" />{fmtCount(h.downloads)}</span>
                <For each={h.loaders ?? []}>{(l) => <span class="tag">{LOADER_LABEL[l] ?? l}</span>}</For>
                <Show when={h.mc?.length}><span class="faint mono">{h.mc!.join(' · ')}</span></Show>
              </div>
            </div>
            <Show when={props.action}><span class="ci-act btn sm">{props.action}</span></Show>
          </button>
        )}</For>
        <Show when={!loading() && !hits().length && !errors().length && (all() || !noKey())}>
          <div class="cat-none">
            <strong>Aucun résultat{debounced() ? ` pour « ${debounced()} »` : ''}</strong>
            <span class="faint">{link() ? 'Ce lien ne mène à aucun projet de ce type dans le catalogue choisi, ou ce projet ne sert que dans le jeu.'
              : props.type === 'modpack' ? 'Essayez avec moins de mots, ou collez le lien de la page du modpack. Un modpack absent d’ici n’existe pas pour un serveur ou n’est pas publié sur ces catalogues.'
              : 'Seuls les projets compatibles avec la version et le loader du serveur sont proposés. Essayez avec moins de mots.'}</span>
            <Show when={!all() && props.onAll}><button class="btn sm" type="button" onClick={() => props.onAll!()}><Icon name="search" size="sm" />Chercher dans tous les catalogues</button></Show>
          </div>
        </Show>
      </div>
      <Show when={canMore() && hits().length}><button class="btn sm cat-more" type="button" disabled={loading()} onClick={() => void load(true)}>{loading() ? 'Chargement…' : 'Afficher plus de résultats'}</button></Show>
    </div>
  );
}

export type PackMod = components['schemas']['PackMod'];

/** Mods d'une version de modpack, avant de l'installer. */
export function PackMods(props: { mods?: PackMod[]; loading: boolean; error?: string }) {
  const [q, setQ] = createSignal('');
  const [side, setSide] = createSignal<'server' | 'client' | 'blocked'>('server');
  const of = (k: 'server' | 'client' | 'blocked') => (props.mods ?? []).filter((m) => (k === 'client' ? m.clientOnly : k === 'blocked' ? m.blocked && !m.clientOnly : !m.clientOnly));
  const shown = () => { const s = q().trim().toLowerCase(); return of(side()).filter((m) => !s || m.name.toLowerCase().includes(s) || m.file.toLowerCase().includes(s)); };
  return (
    <div class="pmods">
      <Show when={props.loading}><p class="faint" aria-busy="true">Lecture du contenu du modpack…</p></Show>
      <Show when={props.error}><p class="faint">{props.error}</p></Show>
      <Show when={!props.loading && props.mods?.length === 0}><p class="faint">Cette archive ne décrit pas ses mods : ils seront listés après l’installation.</p></Show>
      <Show when={!props.loading && props.mods?.length}>
        <div class="row wrap gap-6">
          <div class="seg" role="radiogroup" aria-label="Mods affichés">
            <For each={[['server', 'Sur le serveur'], ['client', 'Client seulement'], ['blocked', 'Téléchargement restreint']] as const}>{([k, l]) => (
              <Show when={k === 'server' || of(k).length}><button type="button" role="radio" aria-checked={side() === k} class={side() === k ? 'on' : ''} onClick={() => setSide(k)}>{l} <span class="mono faint">{of(k).length}</span></button></Show>
            )}</For>
          </div>
          <input class="input right" type="search" placeholder="Filtrer…" aria-label="Filtrer les mods" value={q()} onInput={(e) => setQ(e.currentTarget.value)} onKeyDown={(e) => { if (e.key === 'Enter') e.preventDefault(); }} />
        </div>
        <Show when={side() === 'blocked'}><p class="faint">Leur auteur interdit le téléchargement automatique. Craftarr cherche le même fichier ailleurs ; s’il ne le trouve pas, il vous donnera le lien.</p></Show>
        <ul class="pm-list">
          <For each={shown()} fallback={<li class="faint">Aucun mod ne correspond.</li>}>{(m) => (
            <li title={m.file}><Show when={m.url} fallback={<span>{m.name}</span>}><a href={m.url} target="_blank" rel="noopener noreferrer">{m.name}</a></Show></li>
          )}</For>
        </ul>
      </Show>
    </div>
  );
}

/** Saisie de la clé d'API CurseForge (administrateurs) ; elle est chiffrée côté serveur et jamais réaffichée. */
export function CurseForgeKey(props: { onSaved?: () => void }) {
  const [key, setKey] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const isAdmin = () => { const a = auth(); return a.kind === 'user' && a.me.role === 'admin'; };
  async function save(e: SubmitEvent) {
    e.preventDefault();
    setBusy(true);
    const { error } = await api.PUT('/api/content/settings/curseforge', { body: { key: key().trim() } });
    setBusy(false);
    if (error) return toast(problemMessage(error), true);
    setKey('');
    toast('Clé CurseForge enregistrée (chiffrée).');
    props.onSaved?.();
  }
  return (
    <div class="cf-key">
      <p><Icon name="key" size="sm" />CurseForge exige une clé d’API, gratuite sur <span class="mono">console.curseforge.com</span>.</p>
      <Show when={isAdmin()} fallback={<p class="faint">Demandez à un administrateur de la renseigner.</p>}>
        <form class="row gap-6" onSubmit={save}>
          <input class="input mono" type="password" autocomplete="off" placeholder="Clé d’API" value={key()} onInput={(e) => setKey(e.currentTarget.value)} aria-label="Clé d’API CurseForge" />
          <button class="btn" type="submit" disabled={busy() || !key().trim()}>Enregistrer</button>
        </form>
      </Show>
    </div>
  );
}
