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

export function CatalogSearch(props: {
  source: Source; type: 'modpack' | 'mod' | 'plugin'; mc?: string; loader?: string;
  selected?: string; action?: string; onPick: (h: Hit) => void;
}) {
  const [q, setQ] = createSignal('');
  const [debounced, setDebounced] = createSignal('');
  let timer: number | undefined;
  createEffect(on(q, (v) => { clearTimeout(timer); timer = window.setTimeout(() => setDebounced(v.trim()), 300); }, { defer: true }));
  onCleanup(() => clearTimeout(timer));

  // clé comparée par valeur : un parent qui se re-rend ne relance pas la recherche
  const key = createMemo(() => JSON.stringify({ q: debounced(), source: props.source, type: props.type, mc: props.mc ?? '', loader: props.loader ?? '' }));
  const [res, { refetch }] = createResource(
    () => JSON.parse(key()) as { q: string; source: Source; type: 'modpack' | 'mod' | 'plugin'; mc: string; loader: Loader },
    async (k) => {
      const { data, error, response } = await api.GET('/api/content/search', { params: { query: k } });
      if (response.status === 412) throw new NoKey(problemMessage(error));
      if (error) throw new Error(problemMessage(error, 'Recherche impossible.'));
      return data;
    },
  );

  // en Solid, lire une ressource en erreur lève l'erreur : on passe par ce garde
  const data = () => (res.error ? undefined : res.latest);

  return (
    <div class="catalog">
      <div class="cat-search">
        <Icon name="search" size="sm" />
        <input class="input" type="search" placeholder={props.type === 'modpack' ? 'Rechercher un modpack…' : 'Rechercher un mod…'}
          value={q()} onInput={(e) => setQ(e.currentTarget.value)} aria-label="Rechercher" />
        <Show when={data()}><span class="faint mono">{fmtCount(data()!.total)} résultats</span></Show>
      </div>
      <Show when={res.error}>
        <Show when={res.error instanceof NoKey} fallback={<p class="faint cat-msg"><Icon name="alert" size="sm" />{(res.error as Error).message}</p>}>
          <CurseForgeKey onSaved={() => void refetch()} />
        </Show>
      </Show>
      <div class="cat-grid" classList={{ loading: res.loading }} aria-busy={res.loading}>
        <Show when={res.loading && !data()}><For each={Array.from({ length: 12 })}>{() => <div class="cat-item skel" aria-hidden="true"><span class="thumb" /><div class="ci-b"><i /><i /><i /></div></div>}</For></Show>
        <For each={data()?.hits ?? []}>{(h) => (
          <button type="button" class="cat-item" classList={{ on: props.selected === h.id }} onClick={() => props.onPick(h)} aria-pressed={props.selected === h.id}>
            <ProjectThumb source={h.source} id={h.id} name={h.title} />
            <div class="ci-b">
              <div class="ci-t"><b>{h.title}</b><span class="faint">{h.author ? `par ${h.author}` : ''}</span></div>
              <p class="ci-s">{h.summary}</p>
              <div class="ci-m">
                <span class="mono"><Icon name="download" size="xs" />{fmtCount(h.downloads)}</span>
                <For each={h.loaders ?? []}>{(l) => <span class="tag">{LOADER_LABEL[l] ?? l}</span>}</For>
                <Show when={h.mc?.length}><span class="faint mono">{h.mc!.join(' · ')}</span></Show>
              </div>
            </div>
            <Show when={props.action}><span class="ci-act btn sm">{props.action}</span></Show>
          </button>
        )}</For>
        <Show when={data() && !data()!.hits?.length}><p class="faint cat-msg">Aucun résultat{debounced() ? ` pour « ${debounced()} »` : ''}.</p></Show>
      </div>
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
