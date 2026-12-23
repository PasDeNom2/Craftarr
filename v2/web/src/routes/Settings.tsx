/* Espace « Réglages » d'un serveur : identité, mémoire, réglages de jeu (validés, appliqués par l'image à
   chaque démarrage). Un champ non défini garde la valeur de server.properties. */
import { For, Show, createMemo, createResource, createSignal, onCleanup, onMount } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { can, fmtRam, putServer, type ServerDTO } from '../lib/fleet';
import { isAdmin } from '../lib/session';
import { BIOMES, TECHS, TECH_LABEL } from '../motion/covers';
import { serverAction, toast } from '../ui/bits';
import { Icon } from '../ui/Icon';
import { Network } from './Network';
import type { IconName } from '../ui/icons-data';

type Setting = components['schemas']['Setting'];

const SECTIONS: { k: string; label: string; icon: IconName; intro: string }[] = [
  { k: 'general', label: 'Général', icon: 'sliders', intro: 'Identité du serveur dans Craftarr et mémoire allouée.' },
  { k: 'game', label: 'Jeu', icon: 'play', intro: 'Équivalent de server.properties, vérifié avant l’enregistrement.' },
  { k: 'access', label: 'Accès', icon: 'shield', intro: 'Qui peut rejoindre le serveur.' },
  { k: 'world', label: 'Monde', icon: 'world', intro: 'Génération et contenu du monde.' },
  { k: 'java', label: 'Java', icon: 'memory', intro: 'Machine virtuelle Java.' },
  { k: 'network', label: 'Réseau et modules', icon: 'globe', intro: '' },
];
const RAM = [1024, 2048, 3072, 4096, 6144, 8192, 10240, 12288, 16384];
const MC: Record<string, string> = { '0': '#000', '1': '#00a', '2': '#0a0', '3': '#0aa', '4': '#a00', '5': '#a0a', '6': '#fa0', '7': '#aaa', '8': '#555', '9': '#55f', a: '#5f5', b: '#5ff', c: '#f55', d: '#f5f', e: '#ff5', f: '#fff' };

/** Aperçu du message du jour avec ses codes couleur (& ou §). */
function Motd(props: { text: string }) {
  const parts = createMemo(() => {
    const out: { t: string; c: string }[] = [];
    let c = '#aaa';
    props.text.split(/[&§]([0-9a-fk-or])/i).forEach((p, i) => {
      if (i % 2) c = MC[p.toLowerCase()] ?? c;
      else if (p) out.push({ t: p, c });
    });
    return out;
  });
  // couleurs appliquées par classe : la CSP interdit les styles en ligne
  return <div class="motd-prev"><For each={parts()}>{(p) => <span class={`mc-${p.c.slice(1)}`}>{p.t}</span>}</For></div>;
}

/** Icône du serveur dans la liste de Minecraft : n'importe quelle image, ramenée ici à 64 × 64. */
function ServerIcon(props: { id: string; edit: boolean }) {
  const [v, setV] = createSignal(0);
  const [has, setHas] = createSignal(true);
  let file!: HTMLInputElement;
  async function put(png: string) {
    const { error } = await api.PUT('/api/servers/{id}/icon', { params: { path: { id: props.id } }, body: { png } });
    if (error) return toast(problemMessage(error), true);
    setHas(!!png); setV(v() + 1);
    toast('Icône enregistrée · visible au prochain démarrage');
  }
  async function pick() {
    const f = file.files?.[0];
    file.value = '';
    if (!f) return;
    try {
      const img = await createImageBitmap(f);
      const c = document.createElement('canvas');
      c.width = c.height = 64;
      const g = c.getContext('2d')!, n = Math.min(img.width, img.height);
      g.imageSmoothingEnabled = n > 64;
      g.drawImage(img, (img.width - n) / 2, (img.height - n) / 2, n, n, 0, 0, 64, 64);
      await put(c.toDataURL('image/png').split(',')[1]!);
    } catch { toast('Cette image est illisible', true); }
  }
  return (
    <div class="srv-ico">
      <Show when={has()} fallback={<span class="srvico" />}><img class="srvico" src={`/api/servers/${props.id}/icon?v=${v()}`} alt="Icône du serveur" onError={() => setHas(false)} /></Show>
      <Show when={props.edit}><input ref={file} type="file" accept="image/*" hidden onChange={() => void pick()} />
        <button class="btn sm" type="button" onClick={() => file.click()}>Icône…</button><Show when={has()}><button class="btn ghost sm icon" type="button" aria-label="Retirer l’icône" onClick={() => void put('')}><Icon name="x" size="sm" /></button></Show></Show>
    </div>
  );
}

export function Settings(props: { s: ServerDTO }) {
  const [res, { mutate }] = createResource(() => props.s.id, async (id) => {
    const { data, error } = await api.GET('/api/servers/{id}/settings', { params: { path: { id } } });
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const data = () => (res.error ? undefined : res.latest);
  // brouillon : seulement les champs modifiés
  const [draft, setDraft] = createSignal<Record<string, string>>({});
  const [name, setName] = createSignal<string>();
  const [ram, setRam] = createSignal<number>();
  const [port, setPort] = createSignal<number>();
  const [biome, setBiome] = createSignal<string>();
  const [tech, setTech] = createSignal<string>();
  const [saving, setSaving] = createSignal(false);
  const [sec, setSec] = createSignal('general');

  const def = (k: string) => (data()?.schema ?? []).find((s) => s.key === k)?.default ?? '';
  const current = (k: string) => draft()[k] ?? data()?.values[k] ?? data()?.effective[k] ?? def(k);
  const defined = (k: string) => (k in draft() ? draft()[k] !== '' : k in (data()?.values ?? {}));
  const set = (k: string, v: string) => setDraft({ ...draft(), [k]: v });
  const dirty = () => Object.keys(draft()).length > 0 || name() !== undefined || ram() !== undefined || port() !== undefined || biome() !== undefined || tech() !== undefined;
  const ro = () => !can(props.s, 'settings');

  // la section affichée suit le défilement
  onMount(() => {
    const seen = new Map<string, boolean>();
    const io = new IntersectionObserver((es) => {
      for (const e of es) seen.set(e.target.id.slice(4), e.isIntersecting);
      const first = SECTIONS.find((x) => seen.get(x.k));
      if (first) setSec(first.k);
    }, { rootMargin: '-80px 0px -55% 0px' });
    const watch = () => SECTIONS.forEach((x) => { const el = document.getElementById(`sec-${x.k}`); if (el) io.observe(el); });
    watch();
    const t = window.setTimeout(watch, 600); // sections chargées avec le schéma
    const bottom = () => { if (innerHeight + scrollY >= document.documentElement.scrollHeight - 4) setSec(SECTIONS.at(-1)!.k); };
    addEventListener('scroll', bottom, { passive: true });
    onCleanup(() => { io.disconnect(); clearTimeout(t); removeEventListener('scroll', bottom); });
  });

  function reset() { setDraft({}); setName(); setRam(); setPort(); setBiome(); setTech(); }
  async function save() {
    setSaving(true);
    const body: Record<string, unknown> = {};
    if (Object.keys(draft()).length) body.settings = draft();
    if (name() !== undefined) body.name = name();
    if (ram() !== undefined) body.ramMb = ram();
    if (port() !== undefined) body.port = port();
    if (biome() !== undefined) body.biome = biome();
    if (tech() !== undefined) body.tech = tech();
    const { data: srv, error } = await api.PATCH('/api/servers/{id}', { params: { path: { id: props.s.id } }, body });
    setSaving(false);
    if (error) return toast(problemMessage(error), true);
    putServer(srv);
    const values = { ...(data()?.values ?? {}) };
    for (const [k, v] of Object.entries(draft())) { if (v === '') delete values[k]; else values[k] = v; }
    mutate((d) => (d ? { ...d, values } : d));
    reset();
    toast(srv.status.restartNeeded ? 'Enregistré · s’appliquera au prochain redémarrage' : 'Enregistré · appliqué au prochain démarrage');
  }

  const field = (st: Setting) => (
    <div class="field">
      <div>
        <label for={`f-${st.key}`}>{st.label}</label>
        <Show when={st.hint}><div class="hint">{st.hint}</div></Show>
        <div class="hint mono set-origin">
          {st.key} · {defined(st.key) ? 'défini dans Craftarr' : data()?.effective[st.key] !== undefined ? 'valeur de server.properties' : 'valeur par défaut du jeu'}
          <Show when={defined(st.key) && !ro()}>
            {' · '}<button class="linkish" type="button" onClick={() => set(st.key, '')}>ne plus imposer</button>
          </Show>
        </div>
      </div>
      <div class="ctl">
        {st.type === 'bool' ? (
          <button id={`f-${st.key}`} type="button" class={`switch${current(st.key) === 'true' ? ' on' : ''}`} role="switch" aria-checked={current(st.key) === 'true'}
            aria-label={st.label} disabled={ro()} onClick={() => set(st.key, current(st.key) === 'true' ? 'false' : 'true')} />
        ) : st.type === 'enum' ? (
          <div class="seg wrap" role="radiogroup" aria-label={st.label}>
            <For each={st.options ?? []}>{(o, i) => (
              <button type="button" role="radio" aria-checked={current(st.key) === o} class={current(st.key) === o ? 'on' : ''} disabled={ro()} onClick={() => set(st.key, o)}>
                {st.optionLabels?.[i()] ?? o}
              </button>
            )}</For>
          </div>
        ) : st.type === 'int' ? (
          <input id={`f-${st.key}`} class="input mono set-num" type="number" min={st.min} max={st.max} value={current(st.key)} disabled={ro()}
            onInput={(e) => set(st.key, e.currentTarget.value)} />
        ) : (
          <>
            <input id={`f-${st.key}`} class={`input${st.key === 'motd' ? ' mono' : ''}`} maxLength={st.max} value={current(st.key)} disabled={ro()}
              onInput={(e) => set(st.key, e.currentTarget.value)} />
            <Show when={st.key === 'motd'}><div class="motd"><ServerIcon id={props.s.id} edit={!ro()} /><Motd text={current('motd') || props.s.name} /></div></Show>
          </>
        )}
      </div>
    </div>
  );

  return (
    <div class="settings">
      <nav class="settings-nav" aria-label="Sections">
        <For each={SECTIONS}>{(x) => (
          <a href={`#sec-${x.k}`} class={sec() === x.k ? 'on' : ''} onClick={(e) => {
            e.preventDefault(); setSec(x.k); document.getElementById(`sec-${x.k}`)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
          }}><Icon name={x.icon} size="sm" />{x.label}</a>
        )}</For>
      </nav>
      <div class="col">
        <Show when={props.s.status.restartNeeded}>
          <div class="banner-restart">
            <Icon name="restart" size="sm" /><span>Des réglages modifiés s’appliqueront au prochain redémarrage.</span>
            <button class="btn sm right" onClick={() => void serverAction(props.s.id, 'restart')}>Redémarrer maintenant</button>
          </div>
        </Show>
        <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>

        <section class="set-sec" id="sec-general">
          <h2>Général</h2><p>{SECTIONS[0]!.intro}</p>
          <div class="panel panel-b">
            <div class="field">
              <div><label for="f-name">Nom</label><div class="hint">Affiché dans Craftarr, et comme message du jour s’il n’est pas défini.</div></div>
              <div class="ctl"><input id="f-name" class="input" maxLength={48} value={name() ?? props.s.name} disabled={ro()} onInput={(e) => setName(e.currentTarget.value)} /></div>
            </div>
            <div class="field">
              <div><label for="f-ram">Mémoire</label><div class="hint">Tas Java ; le conteneur reçoit environ 25 % de plus.{isAdmin() ? '' : ' Modifiable par un administrateur.'}</div></div>
              <div class="ctl">
                <select id="f-ram" class="input set-ram" value={ram() ?? props.s.ramMb} disabled={ro() || !isAdmin()} onChange={(e) => setRam(Number(e.currentTarget.value))}>
                  <For each={[...new Set([...RAM, props.s.ramMb])].sort((a, b) => a - b)}>{(m) => <option value={m}>{fmtRam(m)}</option>}</For>
                </select>
              </div>
            </div>
            <div class="field">
              <div><label for="f-port">Port</label><div class="hint">Celui que les joueurs utilisent pour rejoindre le serveur, 25565 par défaut dans le jeu.{isAdmin() ? '' : ' Modifiable par un administrateur.'}</div></div>
              <div class="ctl"><input id="f-port" class="input mono set-num" type="number" min={1024} max={65535} value={port() ?? props.s.port} disabled={ro() || !isAdmin()}
                onInput={(e) => setPort(Number(e.currentTarget.value) || undefined)} /></div>
            </div>
            <div class="field">
              <div><label>Pochette</label><div class="hint">Paysage et technique d’impression.</div></div>
              <div class="ctl">
                <div class="seg wrap" role="radiogroup" aria-label="Paysage">
                  <For each={BIOMES}>{(b) => <button type="button" class={(biome() ?? props.s.biome) === b.k ? 'on' : ''} disabled={ro()} onClick={() => setBiome(b.k)}>{b.label}</button>}</For>
                </div>
                <div class="seg wrap" role="radiogroup" aria-label="Technique">
                  <For each={TECHS}>{(t) => <button type="button" class={(tech() ?? props.s.tech) === t ? 'on' : ''} disabled={ro()} onClick={() => setTech(t)}>{TECH_LABEL[t]}</button>}</For>
                </div>
              </div>
            </div>
          </div>
        </section>

        <For each={SECTIONS.slice(1).filter((x) => x.k !== 'network')}>{(x) => (
          <Show when={(data()?.schema ?? []).some((st) => st.section === x.k)}>
            <section class="set-sec" id={`sec-${x.k}`}>
              <h2>{x.label}</h2><p>{x.intro}</p>
              <div class="panel panel-b">
                <For each={(data()?.schema ?? []).filter((st) => st.section === x.k)}>{field}</For>
              </div>
            </section>
          </Show>
        )}</For>
        <Network s={props.s} />

        <Show when={dirty()}>
          <div class="save-bar">
            <span>Modifications non enregistrées</span>
            <button class="btn ghost sm right" onClick={reset}>Annuler</button>
            <button class="btn primary sm" disabled={saving()} onClick={() => void save()}>Enregistrer</button>
          </div>
        </Show>
      </div>
    </div>
  );
}
