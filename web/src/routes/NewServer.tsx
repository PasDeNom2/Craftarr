import { toast } from '../ui/bits';
import { useNavigate } from '@solidjs/router';
import { For, Show, createMemo, createResource, createSignal, type ParentProps } from 'solid-js';
import { api, problemMessage } from '../api/client';
import { addServer } from '../lib/fleet';
import { Icon } from '../ui/Icon';
import { bestVersion } from '../lib/packs';
import { BIOMES, TECHS, TECH_LABEL, hash } from '../motion/covers';
import { Cover } from '../ui/fx';
import { CatalogSearch, LOADER_LABEL, PackMods, ProjectSheet, ProjectThumb, packSources, sourceName, type Hit, type Source } from '../ui/catalog';
import { reduced } from '../motion/engine';
import { rearrange } from '../motion/layout';
import { applyTask } from '../lib/tasks';

/** Même identifiant que celui que calculera le serveur (la pochette en dépend). */
const slugify = (n: string) =>
  n.toLowerCase().normalize('NFD').replace(/[̀-ͯ]/g, '').replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 40).replace(/-+$/, '') || 'serveur';

type Kind = 'vanilla' | 'paper' | 'purpur' | 'fabric' | 'forge' | 'neoforge';

const KINDS: { k: Kind; label: string; hint: string; min: string }[] = [
  { k: 'vanilla', label: 'Vanilla', hint: 'Le serveur officiel de Mojang, sans modification.', min: '1.0' },
  { k: 'paper', label: 'Paper', hint: 'Plus rapide que Vanilla, compatible avec les plugins Bukkit et Spigot.', min: '1.8' },
  { k: 'purpur', label: 'Purpur', hint: 'Paper avec davantage de réglages de jeu ; mêmes plugins.', min: '1.14.1' },
  { k: 'fabric', label: 'Fabric', hint: 'Chargeur de mods léger : performances (Lithium…) et mods Fabric.', min: '1.14' },
  { k: 'forge', label: 'Forge', hint: 'Le chargeur de mods historique : le plus grand choix de mods jusqu’à la 1.20.1.', min: '1.7.10' },
  { k: 'neoforge', label: 'NeoForge', hint: 'Le successeur de Forge, choisi par la plupart des gros mods depuis la 1.21.', min: '1.20.2' },
];

const RAM = [2048, 3072, 4096, 6144, 8192, 10240, 12288, 16384];

/** Mémoire conseillée d'après le nombre de mods du serveur. */
const adviseRam = (n: number) => (n < 20 ? 3072 : n < 50 ? 4096 : n < 150 ? 6144 : n < 250 ? 8192 : 10240);

/** Compare deux versions « 1.20.4 » / « 26.1 » numériquement. */
function cmp(a: string, b: string) {
  const x = a.split('.').map(Number), y = b.split('.').map(Number);
  for (let i = 0; i < 3; i++) if ((x[i] ?? 0) !== (y[i] ?? 0)) return (x[i] ?? 0) - (y[i] ?? 0);
  return 0;
}

/** Une tuile de l'écran : un sujet, son titre, son contenu. */
function Tile(props: ParentProps<{ title: string; hint?: string; class?: string }>) {
  return (
    <section class={`panel nf-tile ${props.class ?? ''}`}>
      <div class="nf-h"><h2>{props.title}</h2><Show when={props.hint}><p class="hint">{props.hint}</p></Show></div>
      {props.children}
    </section>
  );
}

export function NewServer() {
  const nav = useNavigate();
  let form!: HTMLFormElement, picker!: HTMLDivElement;
  const [name, setName] = createSignal('');
  const [kind, setKind] = createSignal<Kind>('paper');
  // source : installation simple, ou modpack d'un catalogue
  const [source, setSource] = createSignal<'' | Source>('');
  const [pack, setPack] = createSignal<Hit>();
  const [packVer, setPackVer] = createSignal('');
  const [packVersions] = createResource(() => (source() && pack() ? { s: pack()!.source as Source, p: pack()!.id } : undefined), async (k) => {
    const { data, error } = await api.GET('/api/content/versions', { params: { query: { source: k.s, project: k.p, type: 'modpack' } } });
    if (error) throw new Error(problemMessage(error, 'Versions indisponibles.'));
    return data.versions;
  });
  const packList = () => (packVersions.error ? [] : packVersions() ?? []);
  const chosenVer = () => packVer() || bestVersion(packList())?.id;
  // contenu de la version choisie : liste des mods et mémoire conseillée
  const [content] = createResource(() => {
    const v = pack() && !packVersions.loading ? chosenVer() : undefined;
    return v ? { source: pack()!.source, project: pack()!.id, version: v } : undefined;
  }, async (query) => {
    const { data, error } = await api.GET('/api/content/mods', { params: { query } });
    if (error) throw new Error(problemMessage(error, 'Liste des mods indisponible.'));
    const n = (data.mods ?? []).filter((m) => !m.clientOnly).length;
    if (n && !ramSet()) setRam(adviseRam(n));
    return { n, mods: data.mods ?? [] };
  });
  const info = () => (content.error || content.loading ? undefined : content());
  const pickPack = (h: Hit) => {
    // le nom proposé suit le modpack tant qu'il n'a pas été changé à la main
    if (!name().trim() || name() === pack()?.title.slice(0, 48)) setName(h.title.slice(0, 48));
    // la fiche s'ouvre à côté : les cartes glissent vers leurs nouvelles colonnes
    const cards = () => [...form.querySelectorAll<HTMLElement>('.cat-item')];
    rearrange(cards, () => { setPack(h); setPackVer(''); setFolded(true); }, cards().find((c) => c === document.activeElement || c.matches(':hover')));
    if (!picker.querySelector('.cat-grid')!.clientHeight) picker.scrollIntoView({ block: 'start', behavior: reduced() ? 'auto' : 'smooth' });
  };
  // sur une seule colonne, la liste se replie une fois le modpack choisi
  const [folded, setFolded] = createSignal(false);
  const unfold = () => { setFolded(false); picker.querySelector('.cat-item.on')?.scrollIntoView({ block: 'nearest' }); };
  const chooseSource = (s: '' | Source) => {
    setSource(s); setPack(undefined); setPackVer('');
    if (s && ram() < 6144) setRam(6144);
  };
  const [version, setVersion] = createSignal('');
  const [ram, setRam] = createSignal(4096);
  const [ramSet, setRamSet] = createSignal(false); // choisie à la main : elle n'est plus proposée d'office
  const [port, setPort] = createSignal('');
  const [start, setStart] = createSignal(true);
  const [more, setMore] = createSignal(false);
  const [seed, setSeed] = createSignal('');
  const [slots, setSlots] = createSignal('');
  const [wl, setWl] = createSignal(false);
  const [offline, setOffline] = createSignal(false);
  const [autoUp, setAutoUp] = createSignal(false);
  const settings = () => {
    const o: Record<string, string> = {};
    if (seed().trim()) o['level-seed'] = seed().trim();
    if (slots().trim()) o['max-players'] = slots().trim();
    if (wl()) { o['white-list'] = 'true'; o['enforce-whitelist'] = 'true'; }
    if (offline()) o['online-mode'] = 'false';
    return o;
  };
  const [pregen, setPregen] = createSignal(0);
  const canPregen = () => !!source() || kind() !== 'vanilla';
  /** Prégénération demandée à la création : elle attend le premier démarrage. */
  async function askPregen(id: string) {
    if (!pregen() || !canPregen()) return;
    const { error } = await api.PUT('/api/servers/{id}/pregen', { params: { path: { id } }, body: { enabled: true, radius: pregen(), worlds: ['minecraft:overworld'], pausePlayers: true } });
    if (error) toast(problemMessage(error), true);
  }
  const [error, setError] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  // pochette : tirée du nom tant qu'on ne la choisit pas
  const [biomePick, setBiome] = createSignal('');
  const [techPick, setTech] = createSignal('');
  const auto = () => hash(name().trim() || 'serveur');
  const biome = () => biomePick() || BIOMES[auto() % BIOMES.length]!.k;
  const tech = () => techPick() || TECHS[Math.floor(auto() / 7) % TECHS.length]!;

  // Forge et NeoForge ne couvrent pas toutes les versions de Minecraft : chacun a sa liste
  const loader = (): 'forge' | 'neoforge' | '' => { const k = kind(); return k === 'forge' || k === 'neoforge' ? k : ''; };
  const [versions] = createResource(() => ({ loader: loader() }), async (query) => {
    const { data, error } = await api.GET('/api/minecraft/versions', { params: { query } });
    if (error) throw new Error(problemMessage(error, 'Liste des versions indisponible.'));
    return data.versions;
  });
  const available = createMemo(() => {
    const min = KINDS.find((x) => x.k === kind())!.min;
    return (versions.error ? [] : versions.latest ?? []).filter((v) => cmp(v.id, min) >= 0);
  });
  const pickKind = (k: Kind, min: string) => {
    const before = loader();
    setKind(k);
    if (version() && (before !== loader() || cmp(version(), min) < 0)) setVersion('');
  };

  /** Ce qui manque pour créer le serveur. */
  const lack = () => {
    const pick = !!source() && !pack();
    if (!name().trim()) return pick ? 'Il manque le nom du serveur et le modpack.' : 'Il manque le nom du serveur.';
    return pick ? 'Il manque le modpack : choisissez-le dans la liste.' : '';
  };

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    setError('');
    const p = port().trim() === '' ? 0 : Number(port());
    if (!Number.isInteger(p) || (p !== 0 && (p < 1024 || p > 65535))) return setError('Port : un nombre entre 1024 et 65535, ou vide pour le choisir automatiquement.');
    setBusy(true);
    if (source()) {
      const ver = chosenVer();
      if (!pack() || !ver) { setBusy(false); return setError('Choisissez un modpack et sa version.'); }
      const r = await api.POST('/api/servers/modpack', {
        body: { source: pack()!.source, project: pack()!.id, version: ver, packName: pack()!.title.slice(0, 100), name: name().trim(), ramMb: ram(), port: p, start: start(), biome: biome() as 'plains', tech: tech() as 'halftone', settings: settings(), autoUpdate: autoUp() },
      });
      setBusy(false);
      if (r.error) return setError(problemMessage(r.error));
      addServer(r.data.server);
      applyTask(r.data.task);
      void askPregen(r.data.server.id);
      nav(`/s/${r.data.server.id}/content`);
      return;
    }
    const { data, error } = await api.POST('/api/servers', {
      body: { name: name().trim(), kind: kind(), mcVersion: version(), ramMb: ram(), port: p, start: start(), biome: biome() as 'plains', tech: tech() as 'halftone', settings: settings() },
    });
    setBusy(false);
    if (error) return setError(problemMessage(error));
    addServer(data);
    void askPregen(data.id);
    nav(`/s/${data.id}`);
  }

  return (
    <>
      <div class="page-h"><div><h1>Nouveau serveur</h1><p class="lede">Il sera prêt en quelques instants ; le premier démarrage télécharge Minecraft.</p></div></div>
      <form class="new-form" ref={form} onSubmit={submit} novalidate>
        <Tile class="nf-id" title="Identité">
          <div class="field">
            <div><label for="n-name">Nom</label><div class="hint">Affiché dans Craftarr et comme message d’accueil du serveur.</div></div>
            <div class="ctl"><input id="n-name" class="input" maxLength={48} required value={name()} onInput={(e) => setName(e.currentTarget.value)} placeholder="Survie entre amis" /></div>
          </div>
          <div class="field">
            <div><label id="n-cover">Pochette</label><div class="hint">Générée à partir du nom : un paysage et une technique d’impression. Survolez-la.</div></div>
            <div class="ctl cover-pick">
              <Cover seed={slugify(name().trim())} biome={biome()} tech={tech()} class="cover-prev" />
              <div class="col gap-6">
                <div class="seg wrap" role="radiogroup" aria-label="Paysage">
                  <For each={BIOMES}>{(b) => <button type="button" role="radio" aria-checked={biome() === b.k} class={biome() === b.k ? 'on' : ''} onClick={() => setBiome(b.k)}>{b.label}</button>}</For>
                </div>
                <div class="seg wrap" role="radiogroup" aria-label="Technique">
                  <For each={TECHS}>{(x) => <button type="button" role="radio" aria-checked={tech() === x} class={tech() === x ? 'on' : ''} onClick={() => setTech(x)}>{TECH_LABEL[x]}</button>}</For>
                </div>
              </div>
            </div>
          </div>
        </Tile>

        <div class="nf-main">
          <Tile title="Source" hint={source() === 'all' ? 'Cherche dans tous les catalogues à la fois. Craftarr installe le loader du modpack, ses mods et ses réglages.' : source() ? `Un modpack ${sourceName(source())} : Craftarr installe son loader, ses mods et ses réglages.` : 'Un serveur Minecraft simple, à compléter ensuite avec des mods ou des plugins.'}>
            <div class="seg wrap" role="radiogroup" aria-label="Source">
              <button type="button" role="radio" aria-checked={source() === ''} class={source() === '' ? 'on' : ''} onClick={() => chooseSource('')}>Sans modpack</button>
              <For each={[{ id: 'all', name: 'Tous les modpacks' }, ...packSources()]}>{(x) => <button type="button" role="radio" aria-checked={source() === x.id} class={source() === x.id ? 'on' : ''} onClick={() => chooseSource(x.id)}>{x.name}</button>}</For>
            </div>
          </Tile>

          <Show when={!source()}>
            <Tile title="Type">
              <div class="kinds" role="radiogroup" aria-label="Type">
                <For each={KINDS}>
                  {(x) => (
                    <button type="button" role="radio" class="kind" aria-checked={kind() === x.k} classList={{ on: kind() === x.k }}
                      onClick={() => pickKind(x.k, x.min)}><b>{x.label}</b><span>{x.hint}</span></button>
                  )}
                </For>
              </div>
            </Tile>
          </Show>

          {/* au-dessus de la liste des modpacks : visibles sans descendre */}
          <Tile title="Version et options">
            <div class="nf-fields">
              <Show when={source()} fallback={
                <div class="field span">
                  <div><label for="n-ver">Version de Minecraft</label><div class="hint">{loader() ? 'Seulement celles que ce type prend en charge. Le serveur garde ensuite cette version, dont ses mods dépendent.' : '« Dernière version » suit les nouvelles sorties à chaque recréation du serveur.'}</div></div>
                  <div class="ctl">
                    <select id="n-ver" class="input" value={version()} onChange={(e) => setVersion(e.currentTarget.value)}>
                      <option value="">Dernière version{available()[0] ? ` (${available()[0]!.id})` : ''}</option>
                      <For each={available()}>{(v) => <option value={v.id}>{v.id} · Java {v.java}</option>}</For>
                    </select>
                    <Show when={versions.error}><small class="faint">{(versions.error as Error).message} Seule la dernière version est proposée.</small></Show>
                  </div>
                </div>
              }>
                <div class="field">
                  <div><label for="n-pver">Version du pack</label><div class="hint nf-pick">{pack()?.title ?? 'Choisissez un modpack dans la liste.'}</div></div>
                  <div class="ctl">
                    <select id="n-pver" class="input" onChange={(e) => setPackVer(e.currentTarget.value)} disabled={!pack() || packVersions.loading}>
                      <Show when={packList().length} fallback={<option value="">{pack() && packVersions.loading ? 'Chargement…' : '—'}</option>}>
                        <For each={packList()}>{(v) => (
                          <option value={v.id} selected={v.id === chosenVer()}>{v.number}{v.mc?.length ? ` · Minecraft ${v.mc.join(', ')}` : ''}{v.loaders?.length ? ` · ${v.loaders.map((l) => LOADER_LABEL[l] ?? l).join(', ')}` : ''}{v.channel !== 'release' ? ` · ${v.channel}` : ''}</option>
                        )}</For>
                      </Show>
                    </select>
                    <Show when={packVersions.error}><small class="faint">{(packVersions.error as Error).message}</small></Show>
                  </div>
                </div>
                <div class="field">
                  <div><label id="n-more">Options</label><div class="hint">Modifiables ensuite dans les réglages, sauf la graine.</div></div>
                  <div class="ctl"><button class="btn" type="button" aria-expanded={more()} aria-labelledby="n-more" onClick={() => setMore(!more())}><Icon name={more() ? 'chevD' : 'chevR'} size="sm" />{more() ? 'Masquer' : 'Graine, accès, joueurs…'}</button></div>
                </div>
              </Show>
            </div>
            <Show when={more() || !source()}>
              <div class="nf-fields nf-opts">
                <div class="field">
                  <div><label for="n-seed">Graine</label><div class="hint">Vide : monde aléatoire.</div></div>
                  <div class="ctl"><input id="n-seed" class="input mono" maxLength={64} value={seed()} onInput={(e) => setSeed(e.currentTarget.value)} placeholder="aléatoire" /></div>
                </div>
                <div class="field">
                  <div><label for="n-slots">Joueurs max.</label><div class="hint">Vide : 20 joueurs.</div></div>
                  <div class="ctl"><input id="n-slots" class="input mono" type="number" min={1} max={1000} value={slots()} onInput={(e) => setSlots(e.currentTarget.value)} placeholder="20" /></div>
                </div>
                <Show when={canPregen()}>
                  <div class="field">
                    <div><label for="n-pre">Prégénération</label><div class="hint">Le terrain est créé d’avance, quand personne ne joue : plus de ralentissement en explorant.</div></div>
                    <div class="ctl"><select id="n-pre" class="input" value={pregen()} onChange={(e) => setPregen(Number(e.currentTarget.value))}>
                      <option value={0}>Non</option><option value={1000}>1 000 blocs autour du centre</option><option value={2500}>2 500 blocs</option><option value={5000}>5 000 blocs</option>
                    </select></div>
                  </div>
                </Show>
                <Show when={source()}>
                  <div class="field span">
                    <div><label>Mises à jour</label></div>
                    <div class="ctl"><label class="check"><input type="checkbox" checked={autoUp()} onChange={(e) => setAutoUp(e.currentTarget.checked)} /> Mettre à jour le modpack tout seul, quand personne ne joue</label></div>
                  </div>
                </Show>
                <div class="field span">
                  <div><label>Accès</label></div>
                  <div class="ctl">
                    <label class="check"><input type="checkbox" checked={wl()} onChange={(e) => setWl(e.currentTarget.checked)} /> Liste blanche : seuls les joueurs que vous ajoutez peuvent rejoindre</label>
                    <label class="check"><input type="checkbox" checked={offline()} onChange={(e) => setOffline(e.currentTarget.checked)} /> Accepter les comptes non vérifiés par Mojang (n’importe qui peut alors prendre n’importe quel pseudo)</label>
                  </div>
                </div>
              </div>
            </Show>
          </Tile>

          <Show when={source()}>
            <div class="nf-pack" ref={picker} classList={{ picked: !!pack(), folded: !!pack() && folded() }}>
              <Tile title="Modpack" hint="Les mods marqués « client seulement » ne sont pas installés sur le serveur.">
                <Show when={pack()}>{(p) => (
                  <div class="nf-chosen">
                    <ProjectThumb source={p().source} id={p().id} name={p().title} />
                    <div class="ci-b"><b>{p().title}</b><span class="faint">{p().author ? `par ${p().author}` : ''}</span></div>
                    <button class="btn" type="button" onClick={unfold}>Changer</button>
                  </div>
                )}</Show>
                <CatalogSearch source={source() as Source} type="modpack" selected={pack()?.id} onPick={pickPack} onAll={() => chooseSource('all')} />
              </Tile>
              <Show when={pack()}>
                <Tile class="nf-sheet" title="Présentation"><ProjectSheet source={pack()!.source} id={pack()!.id} /></Tile>
                <Tile class="nf-mods" title="Mods inclus"><PackMods mods={info()?.mods} loading={packVersions.loading || content.loading} error={content.error ? (content.error as Error).message : undefined} /></Tile>
              </Show>
            </div>
          </Show>
        </div>

        <Tile class="nf-res" title="Ressources">
          <div class="field">
            <div><label for="n-ram">Mémoire</label><div class="hint">{info()?.n ? `${info()!.n} mods sur le serveur : ${adviseRam(info()!.n) / 1024} Go conseillés.` : source() ? 'Un modpack demande souvent 6 à 10 Go.' : '2 à 4 Go suffisent pour un petit serveur Vanilla ou Paper.'}</div></div>
            <div class="ctl">
              <select id="n-ram" class="input" value={ram()} onChange={(e) => { setRamSet(true); setRam(Number(e.currentTarget.value)); }}>
                <For each={RAM}>{(r) => <option value={r}>{r / 1024} Go</option>}</For>
              </select>
            </div>
          </div>
          <div class="field">
            <div><label for="n-port">Port</label><div class="hint">Vide : le premier port libre à partir de 25565.</div></div>
            <div class="ctl"><input id="n-port" class="input mono" inputMode="numeric" value={port()} onInput={(e) => setPort(e.currentTarget.value)} placeholder="auto" /></div>
          </div>
          <label class="check"><input id="n-start" type="checkbox" checked={start()} onChange={(e) => setStart(e.currentTarget.checked)} /> Démarrer le serveur dès qu’il est prêt</label>
          <Show when={error()}><p class="auth-err" role="alert"><Icon name="alert" size="sm" />{error()}</p></Show>
          <div class="nf-foot">
            <button class="btn primary nf-go" type="submit" disabled={busy() || !!lack()} aria-describedby="n-lack"><Icon name="plus" size="sm" />{busy() ? 'Création…' : 'Créer le serveur'}</button>
            <p id="n-lack" class="faint" aria-live="polite">{lack()}</p>
          </div>
        </Tile>
      </form>
    </>
  );
}
