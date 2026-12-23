/* Réglages de l'instance : affichage, routeur de sous-domaines et catalogues de modpacks. */
import { For, Show, createResource, createSignal } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { calm, cvd, lang, setCalm, setCvd, setLang, setTheme, theme, type Theme } from '../lib/prefs';
import { ConfirmButton, toast, val } from '../ui/bits';
import { Icon } from '../ui/Icon';

export function Display() {
  const sw = (label: string, on: () => boolean, set: (v: boolean) => void) => (
    <button type="button" class={`switch${on() ? ' on' : ''}`} role="switch" aria-checked={on()} aria-label={label} onClick={() => set(!on())} />
  );
  return (
    <div class="panel panel-b">
      <div class="field"><div><label>Thème</label><div class="hint">« Système » suit le réglage clair ou sombre de votre appareil.</div></div>
        <div class="ctl"><div class="seg" role="radiogroup" aria-label="Thème">
          <For each={[['system', 'Système'], ['light', 'Clair'], ['dark', 'Sombre']] as [Theme, string][]}>{([k, l]) => <button type="button" role="radio" aria-checked={theme() === k} class={theme() === k ? 'on' : ''} onClick={() => setTheme(k)}>{l}</button>}</For>
        </div></div></div>
      <div class="field"><div><label>Langue</label><div class="hint">Le choix vaut pour ce navigateur.</div></div>
        <div class="ctl"><div class="seg" role="radiogroup" aria-label="Langue">
          <For each={[['fr', 'Français'], ['en', 'English']] as const}>{([k, l]) => <button type="button" role="radio" aria-checked={lang === k} class={lang === k ? 'on' : ''} lang={k} onClick={() => lang !== k && setLang(k)}>{l}</button>}</For>
        </div></div></div>
      <div class="field"><div><label>Réduire les animations</label><div class="hint">Déjà le cas si votre appareil le demande.</div></div><div class="ctl">{sw('Réduire les animations', calm, setCalm)}</div></div>
      <div class="field"><div><label>Couleurs pour daltoniens</label><div class="hint">Bleu et orange à la place du vert et du rouge.</div></div><div class="ctl">{sw('Couleurs pour daltoniens', cvd, setCvd)}</div></div>
    </div>
  );
}

const STATE: Record<string, [string, string]> = { off: ['Désactivé', ''], starting: ['Démarrage…', 'warn'], running: ['Actif', 'ok'], error: ['En erreur', 'err'] };

export function RouterPanel() {
  const [res, { mutate, refetch }] = createResource(async () => {
    const { data, error } = await api.GET('/api/router');
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const d = () => val(res);
  const [domain, setDomain] = createSignal<string>();
  const [port, setPort] = createSignal<number>();
  async function save(enabled: boolean) {
    const { data, error } = await api.PUT('/api/router', { body: { enabled, domain: domain() ?? d()!.domain, port: port() ?? d()!.port } });
    if (error) return toast(problemMessage(error), true);
    mutate(data); setDomain(); setPort();
    toast(enabled ? 'Routeur enregistré' : 'Routeur désactivé');
    let n = 0;
    const iv = setInterval(() => { void refetch(); if (++n > 20 || (d()?.state !== 'starting' && n > 2)) clearInterval(iv); }, 2000);
  }
  return (
    <div class="panel panel-b">
      <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>
      <Show when={d()}>
        <Show when={d()!.error}><div class="note err">{d()!.error}</div></Show>
        <div class="field"><div><label for="rt-dom">Domaine</label><div class="hint">Un domaine dont tous les sous-domaines pointent vers cette machine (enregistrement DNS « * »). Sur un réseau local, votre box ou un serveur DNS comme Pi-hole peut le faire.</div></div>
          <div class="ctl"><input id="rt-dom" class="input mono" placeholder="mc.exemple.fr" value={domain() ?? d()!.domain} onInput={(e) => setDomain(e.currentTarget.value)} /></div></div>
        <div class="field"><div><label for="rt-port">Port</label><div class="hint">Avec 25565, les joueurs n’ont aucun numéro à taper. Aucun serveur ne doit alors utiliser ce port.</div></div>
          <div class="ctl"><input id="rt-port" class="input mono set-num" type="number" min={1024} max={65535} value={port() ?? d()!.port} onInput={(e) => setPort(Number(e.currentTarget.value) || undefined)} /></div></div>
        <div class="row"><span class={`tag ${STATE[d()!.state]?.[1] ?? ''}`}>{STATE[d()!.state]?.[0] ?? d()!.state}</span>
          <div class="right row">
            <Show when={d()!.enabled}><button class="btn sm" type="button" onClick={() => void save(false)}>Désactiver</button></Show>
            <button class="btn primary sm" type="button" disabled={!(domain() ?? d()!.domain) || (d()!.enabled && domain() === undefined && port() === undefined)} onClick={() => void save(true)}>{d()!.enabled ? 'Enregistrer' : 'Activer'}</button>
          </div></div>
      </Show>
    </div>
  );
}

type Src = components['schemas']['SourceDTO'];
type Cfg = components['schemas']['CustomConfig'];
const EMPTY: Cfg = { baseUrl: '', search: 'search', param: 'query', items: '', id: 'id', title: 'name', summary: 'description', downloads: 'downloads', mcVersion: 'mcVersion', loader: 'loader', version: 'version', downloadUrl: 'downloadUrl' };
const FIELDS: [keyof Cfg, string][] = [['search', 'Chemin de recherche'], ['param', 'Paramètre du texte'], ['items', 'Liste des modpacks'], ['id', 'Identifiant'], ['title', 'Nom'], ['summary', 'Description'],
  ['downloads', 'Téléchargements'], ['mcVersion', 'Version de Minecraft'], ['loader', 'Loader'], ['version', 'Version du modpack'], ['downloadUrl', 'Adresse de l’archive']];

function SourceEditor(props: { src?: Src; onDone: () => void }) {
  const [name, setName] = createSignal(props.src?.name ?? '');
  const [cfg, setCfg] = createSignal<Cfg>({ ...EMPTY, ...(props.src?.config ?? {}) });
  const [key, setKey] = createSignal<string>();
  const set = (k: keyof Cfg, v: string) => setCfg({ ...cfg(), [k]: v });
  async function save(e: SubmitEvent) {
    e.preventDefault();
    const { $schema: _, ...config } = cfg() as Cfg & { $schema?: string };
    const body = { name: name(), enabled: props.src?.enabled ?? true, config, ...(key() !== undefined ? { key: key()! } : {}) };
    const r = props.src ? await api.PUT('/api/content/sources/{source}', { params: { path: { source: props.src.id } }, body }) : await api.POST('/api/content/sources', { body });
    if (r.error) return toast(problemMessage(r.error), true);
    toast('Catalogue enregistré');
    props.onDone();
  }
  return (
    <form class="col gap-6 src-form" onSubmit={save}>
      <label class="pol-row"><span>Nom</span><input class="input" maxLength={48} required value={name()} onInput={(e) => setName(e.currentTarget.value)} /></label>
      <label class="pol-row"><span>Adresse de l’API</span><input class="input mono" type="url" required placeholder="https://packs.exemple.fr/api" value={cfg().baseUrl} onInput={(e) => set('baseUrl', e.currentTarget.value)} /></label>
      <label class="pol-row"><span>Clé (facultative)</span><input class="input mono" type="password" autocomplete="off" placeholder={props.src?.hasKey ? 'enregistrée' : ''} value={key() ?? ''} onInput={(e) => setKey(e.currentTarget.value)} /></label>
      <details><summary>Correspondance des champs</summary>
        <p class="faint">Chemin de chaque champ dans la réponse JSON, séparé par des points (« files.0.url »).</p>
        <div class="src-map"><For each={FIELDS}>{([k, l]) => <label><span>{l}</span><input class="input mono" value={cfg()[k] ?? ''} onInput={(e) => set(k, e.currentTarget.value)} /></label>}</For></div>
      </details>
      <div class="row"><button class="btn ghost sm right" type="button" onClick={() => props.onDone()}>Annuler</button><button class="btn primary sm" type="submit">Enregistrer</button></div>
    </form>
  );
}

export function Sources() {
  const [res, { refetch }] = createResource(async () => {
    const { data, error } = await api.GET('/api/content/sources');
    if (error) throw new Error(problemMessage(error));
    return data.sources ?? [];
  });
  const [edit, setEdit] = createSignal<string>();
  let file!: HTMLInputElement;
  const done = () => { setEdit(); void refetch(); };
  async function test(s: Src) {
    const { data, error } = await api.POST('/api/content/sources/{source}/test', { params: { path: { source: s.id } } });
    if (error) return toast(problemMessage(error), true);
    toast(data.count ? `${data.count} modpacks trouvés : ${(data.hits ?? []).map((h) => h.title).join(', ')}…` : 'Le catalogue répond, mais aucun modpack n’a été reconnu', !data.count);
  }
  async function toggle(s: Src) {
    const { error } = await api.PUT('/api/content/sources/{source}', { params: { path: { source: s.id } }, body: { name: s.name, enabled: !s.enabled, config: s.config } });
    if (error) return toast(problemMessage(error), true);
    void refetch();
  }
  async function remove(s: Src) {
    const { error } = await api.DELETE('/api/content/sources/{source}', { params: { path: { source: s.id } } });
    if (error) return toast(problemMessage(error), true);
    void refetch();
  }
  function exportAll() {
    const blob = new Blob([JSON.stringify({ sources: (val(res) ?? []).map((s) => ({ name: s.name, enabled: s.enabled, config: s.config })) }, null, 2)], { type: 'application/json' });
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob); a.download = 'craftarr-sources.json'; a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  }
  async function importAll() {
    try {
      const list = (JSON.parse(await file.files![0]!.text()) as { sources: { name: string; enabled?: boolean; config: Cfg }[] }).sources;
      for (const s of list) {
        const { error } = await api.POST('/api/content/sources', { body: { name: s.name, enabled: s.enabled ?? true, config: { ...EMPTY, ...s.config } } });
        if (error) throw new Error(`${s.name} : ${problemMessage(error)}`);
      }
      toast(`${list.length} catalogue(s) importé(s) ; les clés sont à ressaisir`);
    } catch (e) { toast(e instanceof SyntaxError || e instanceof TypeError ? 'Ce fichier n’est pas un export de catalogues' : (e as Error).message, true); }
    file.value = '';
    void refetch();
  }
  return (
    <div class="panel panel-b col gap-10">
      <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>
      <For each={val(res) ?? []}>{(s) => (
        <>
          <div class="row off-row"><strong>{s.name}</strong><span class="faint mono src-u">{s.config.baseUrl}</span>
            <div class="right row">
              <button class="btn ghost sm" type="button" onClick={() => void test(s)}>Tester</button>
              <button class="btn ghost sm" type="button" onClick={() => setEdit(edit() === s.id ? undefined : s.id)}>Modifier</button>
              <ConfirmButton label="" confirm="Supprimer" icon="trash" onConfirm={() => void remove(s)} />
              <button type="button" class={`switch${s.enabled ? ' on' : ''}`} role="switch" aria-checked={s.enabled} aria-label={`Activer ${s.name}`} onClick={() => void toggle(s)} />
            </div></div>
          <Show when={edit() === s.id}><SourceEditor src={s} onDone={done} /></Show>
        </>
      )}</For>
      <Show when={val(res) && !val(res)!.length && edit() !== 'new'}><p class="faint">Aucun catalogue personnalisé. Modrinth et CurseForge restent disponibles.</p></Show>
      <Show when={edit() === 'new'}><SourceEditor onDone={done} /></Show>
      <div class="row">
        <button class="btn ghost sm" type="button" disabled={!val(res)?.length} onClick={exportAll}><Icon name="download" size="sm" />Exporter</button>
        <button class="btn ghost sm" type="button" onClick={() => file.click()}><Icon name="upload" size="sm" />Importer</button>
        <input ref={file} type="file" accept="application/json,.json" hidden onChange={() => void importAll()} />
        <button class="btn sm right" type="button" onClick={() => setEdit('new')}><Icon name="plus" size="sm" />Ajouter un catalogue</button>
      </div>
    </div>
  );
}
