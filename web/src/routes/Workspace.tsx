import { hold } from '../motion/hold';
import { loadPregen, pregenActive, pregenOf } from '../lib/pregen';
import { A, useNavigate, useParams } from '@solidjs/router';
import { For, Match, Show, Switch, createEffect, createSignal, lazy, on, onCleanup } from 'solid-js';
import { api, problemMessage } from '../api/client';
import { can, KIND, fmtRam, isBusy, isUp, loaded, servers, stateOf, type ServerDTO } from '../lib/fleet';
import { isAdmin } from '../lib/session';
import { fmtGo, fmtRate, memTone, stats, useStats } from '../lib/stats';
import { TECH_LABEL, biomeLabel } from '../motion/covers';
import { halftone, spring } from '../motion/engine';
import { ConfirmButton, StatePill, copyText, fmtBytes, serverAction, toast } from '../ui/bits';
import { Cover, DotBar, Gauge, Head, Led, Slide } from '../ui/fx';
import { Icon } from '../ui/Icon';
import { Console } from './Console';
import { activeTask, cancelTask, eta } from '../lib/tasks';
import { SPACES } from '../lib/spaces';
import { dec } from '../lib/num';


const Automations = lazy(() => import('./Automations').then((m) => ({ default: m.Automations })));
const Backups = lazy(() => import('./Backups').then((m) => ({ default: m.Backups })));
const Players = lazy(() => import('./Players').then((m) => ({ default: m.Players })));
const Files = lazy(() => import('./Files').then((m) => ({ default: m.Files })));
const Settings = lazy(() => import('./Settings').then((m) => ({ default: m.Settings })));
const Content = lazy(() => import('./Content').then((m) => ({ default: m.Content })));
const World = lazy(() => import('./World').then((m) => ({ default: m.World })));
const Diagnostics = lazy(() => import('./Diagnostics').then((m) => ({ default: m.Diagnostics })));
const History = lazy(() => import('./History').then((m) => ({ default: m.History })));
const pct = (v: number) => `${Math.round(v * 100)} %`;
const admin = isAdmin;

function ago(ms: number) {
  const s = Math.max(0, (Date.now() - ms) / 1000);
  if (s < 90) return 'quelques instants';
  if (s < 3600) return `${Math.round(s / 60)} min`;
  if (s < 86400 * 2) return `${Math.floor(s / 3600)} h ${String(Math.round((s % 3600) / 60)).padStart(2, '0')}`;
  return `${Math.round(s / 86400)} jours`;
}

function Overview(props: { s: ServerDTO }) {
  const nav = useNavigate();
  const st = () => props.s.status;
  const up = () => st().state === 'running' || st().state === 'starting';
  const x = () => (up() ? stats[props.s.id] : undefined);
  const players = () => st().players;
  const now = () => stateOf(st()).label.toLowerCase();
  const off = () => `aucune mesure · ${now()}`;

  const [delFiles, setDelFiles] = createSignal(false);
  const [delBackups, setDelBackups] = createSignal(false);
  async function remove() {
    const { error } = await api.DELETE('/api/servers/{id}', { params: { path: { id: props.s.id }, query: { files: delFiles(), backups: delBackups() } } });
    if (error) return toast(problemMessage(error), true), false;
    toast('Suppression en cours : le serveur est arrêté proprement.');
    nav('/');
  }

  return (
    <div class="stack">
      <section class="gauges" aria-label="Mesures en direct">
        <div>
          <div class="g-l"><Icon name="cpu" size="sm" />Processeur <span class="faint">{x() ? `${x()!.cores} cœurs` : ''}</span></div>
          <Gauge value={x()?.cpu ?? 0}>
            <Show when={x()} fallback={<><Led text="—" pitch={4} /><small>CPU</small></>}><Led text={pct(x()!.cpu)} pitch={4} /><small>de la machine</small></Show>
          </Gauge>
          <div class="g-foot">{x() ? `≈ ${dec(x()!.cpu * x()!.cores)} cœur(s) occupé(s)` : off()}</div>
        </div>
        <div>
          <div class="g-l"><Icon name="memory" size="sm" />Mémoire <span class="faint">{fmtRam(props.s.ramMb)} de tas</span></div>
          <Gauge value={x() ? x()!.mem / x()!.memLimit : 0} tone={x() ? memTone(x()!.mem / x()!.memLimit) : 'led'}>
            <Show when={x()} fallback={<><Led text="—" pitch={4} /><small>RAM</small></>}><Led text={fmtGo(x()!.mem)} pitch={4} /><small>sur {fmtGo(x()!.memLimit)}</small></Show>
          </Gauge>
          <div class="g-foot">{x() ? 'limite du conteneur : tas + 25 % + 512 Mo' : '—'}</div>
        </div>
        <div>
          <div class="g-l"><Icon name="globe" size="sm" />Réseau <span class="faint">port {props.s.port}</span></div>
          <div class="seats-wrap">
            <Led text={x() ? `↓ ${fmtRate(x()!.rx)}` : '—'} pitch={4} />
            <Led text={x() ? `↑ ${fmtRate(x()!.tx)}` : ''} pitch={2.4} tone="ink" />
          </div>
          <div class="g-foot">{x() ? 'trafic du conteneur, en direct' : off()}</div>
        </div>
        <div>
          <div class="g-l"><Icon name="players" size="sm" />Joueurs <span class="faint">{players() ? `${players()!.max} places` : ''}</span></div>
          <div class="seats-wrap">
            <Led text={players() ? `${players()!.online}/${players()!.max}` : '—'} pitch={4} />
            <DotBar value={players() && players()!.max ? players()!.online / players()!.max : 0} rows={1} cols={Math.min(40, Math.max(1, players()?.max ?? 20))} pitch={9} tone="ok" />
          </div>
          <div class="g-foot">{st().state === 'running' ? `en ligne depuis ${ago(st().startedAt ?? st().since)}` : now()}</div>
        </div>
      </section>
      <History s={props.s} />
      <div class="grid-main">
        <div class="stack">
          <section class="panel">
            <div class="panel-h"><h3>Connectés</h3><span class="sub">{players()?.online ?? 0}</span><A class="right btn ghost sm" href={`/s/${props.s.id}/console`}>Console <Icon name="chevR" size="xs" /></A></div>
            <div class="panel-b online-list">
              <Show when={players()?.names?.length} fallback={<div class="faint ol-empty">{st().state === 'running' ? 'Personne pour l’instant.' : st().state === 'starting' ? 'Le serveur démarre.' : 'Le serveur est arrêté.'}</div>}>
                <For each={players()?.names ?? []}>{(n) => <div class="ol"><Head name={n} /><span>{n}</span></div>}</For>
              </Show>
            </div>
          </section>
          <Show when={admin()}>
            <section class="panel">
              <div class="panel-h"><h3>Supprimer le serveur</h3><span class="sub">{delFiles() || delBackups() ? 'définitif' : 'les fichiers sont conservés'}</span></div>
              <div class="panel-b col gap-6">
                <p class="faint danger-note">Le serveur est arrêté proprement (monde sauvegardé), puis son conteneur est retiré. Sauf choix contraire, le dossier <span class="mono">servers/{props.s.id.slice(0, 8)}…</span> et les sauvegardes restent sur le disque.</p>
                <label class="check"><input type="checkbox" checked={delFiles()} onChange={(e) => setDelFiles(e.currentTarget.checked)} /> Effacer aussi ses fichiers, monde compris</label>
                <label class="check"><input type="checkbox" checked={delBackups()} onChange={(e) => setDelBackups(e.currentTarget.checked)} /> Effacer aussi ses sauvegardes</label>
                <Slide label="Glisser pour supprimer" done="Suppression demandée" onConfirm={remove}
                  disabled={st().state === 'deleting' || st().state === 'provisioning'} />
              </div>
            </section>
          </Show>
        </div>
        <section class="panel">
          <div class="panel-h"><h3>Détails</h3></div>
          <div class="panel-b">
            <dl class="kv">
              <dt>Adresse</dt><dd class="mono">{props.s.address || `${location.hostname}:${props.s.port}`}</dd>
              <Show when={props.s.address}><dt>Adresse directe</dt><dd class="mono">{location.hostname}:{props.s.port}</dd></Show>
              <dt>Type</dt><dd>{KIND[props.s.kind]}{props.s.pack ? ` · ${props.s.pack.name}` : ''}</dd>
              <dt>Minecraft</dt><dd>{props.s.mcVersion || 'dernière version'}</dd>
              <dt>Mémoire allouée</dt><dd>{fmtRam(props.s.ramMb)}</dd>
              <dt>Pochette</dt><dd>{biomeLabel(props.s.biome)} · {TECH_LABEL[props.s.tech] ?? props.s.tech}</dd>
              <dt>Créé le</dt><dd>{new Date(props.s.createdAt).toLocaleDateString('fr-FR', { day: 'numeric', month: 'short', year: 'numeric' })}</dd>
              <dt>Identifiant</dt><dd class="mono">{props.s.slug}</dd>
            </dl>
          </div>
        </section>
      </div>
    </div>
  );
}

export function Workspace() {
  useStats();
  const params = useParams<{ id: string; space?: string }>();
  const nav = useNavigate();
  const s = () => servers[params.id];
  const space = () => (SPACES.some((x) => x.k === params.space) ? params.space! : 'overview');
  const addr = () => s()?.address || `${location.hostname}:${s()?.port}`;
  const [copied, setCopied] = createSignal(false);
  let tabs: HTMLElement | undefined, ind: HTMLSpanElement | undefined, body: HTMLDivElement | undefined;

  async function copy() {
    if (await copyText(addr(), '')) { setCopied(true); setTimeout(() => setCopied(false), 1500); }
  }

  createEffect(on(() => params.id, (id) => void loadPregen(id)));

  // indicateur d'onglet : ressort vers l'onglet actif
  let at = { x: 0, w: 0 }, stopInd: (() => void) | undefined;
  const place = (instant: boolean) => {
    const tab = tabs?.querySelector<HTMLElement>('.tab.is-active');
    if (!tab || !ind) return;
    // onglet hors de vue (fenêtre étroite) : ramené avec un bout de son voisin
    const box = tabs!, left = tab.offsetLeft - 48, right = tab.offsetLeft + tab.offsetWidth + 48;
    if (left < box.scrollLeft) box.scrollLeft = left;
    else if (right > box.scrollLeft + box.clientWidth) box.scrollLeft = right - box.clientWidth;
    const to = { x: tab.offsetLeft + 10, w: tab.offsetWidth - 20 };
    const paint = () => { ind!.style.transform = `translateX(${at.x}px)`; ind!.style.width = `${at.w}px`; };
    stopInd?.();
    if (instant || !at.w) { at = to; paint(); return; }
    const from = { ...at };
    stopInd = spring(0, 1, (k) => { at = { x: from.x + (to.x - from.x) * k, w: Math.max(8, from.w + (to.w - from.w) * k) }; paint(); }, 320, 26);
  };
  createEffect(on(space, () => queueMicrotask(() => place(false))));
  // les onglets n'existent qu'une fois le serveur chargé : on les observe dès leur création, un par un aussi, car la
  // police qui arrive ou le nombre de joueurs changent leur largeur sans changer celle de la barre
  const ro = new ResizeObserver(() => place(true));
  const tabsRef = (e: HTMLElement) => { tabs = e; ro.observe(e); };
  onCleanup(() => { ro.disconnect(); stopInd?.(); });

  // changement d'espace : le contenu se dissout en trame depuis l'onglet cliqué, bascule à mi-parcours, se recompose
  function go(e: MouseEvent, k: string) {
    if (e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey) return;
    e.preventDefault();
    if (k === space() || !body) return;
    const href = `/s/${params.id}${k === 'overview' ? '' : '/' + k}`;
    const br = body.getBoundingClientRect(), rc = (e.currentTarget as HTMLElement).getBoundingClientRect();
    tabs?.querySelectorAll('.tab').forEach((t) => t.classList.toggle('is-active', t === e.currentTarget));
    place(false);
    void halftone(body, { tone: 'bg', clip: true, origin: [rc.left + rc.width / 2 - br.left, rc.bottom - br.top], dur: 640, cell: 8, band: 90, onMid: () => { nav(href); hold(body!); } });
  }

  return (
    <Show when={s()} fallback={
      <Show when={loaded()} fallback={<div class="boot" />}>
        <section class="panel"><div class="empty"><Icon name="alert" size="lg" /><h2 class="display">Serveur introuvable</h2>
          <p>Il a peut-être été supprimé.</p><A class="btn" href="/">Retour aux serveurs</A></div></section>
      </Show>
    }>
      {(srv) => (
        <>
          <header class="ws-h">
            <Cover seed={srv().slug} biome={srv().biome} tech={srv().tech} />
            <div>
              <div class="ws-title"><h1>{srv().name}</h1><StatePill status={srv().status} /></div>
              <div class="ws-meta">
                <button class="addr" type="button" onClick={copy} title="Copier l’adresse">
                  {addr()}<Icon name={copied() ? 'check' : 'copy'} size="xs" />
                </button>
                <span>{KIND[srv().kind]}</span><span class="faint">·</span>
                <span>Minecraft {srv().mcVersion || 'dernière version'}</span><span class="faint">·</span>
                <span>{fmtRam(srv().ramMb)}</span>
              </div>
              <div class="ws-actions">
                <Switch>
                  <Match when={activeTask(srv().id)}>
                    {(t) => (
                      <div class="ws-progress">
                        <div class="wp-t">
                          <span>{t().title} · {t().phase}</span>
                          <span class="r">{t().total ? `${fmtBytes(t().done)} / ${fmtBytes(t().total)}` : ''}{t().rate ? ` · ${fmtBytes(t().rate)}/s` : ''}{eta(t()) ? ` · ${eta(t())}` : ''}</span>
                        </div>
                        <div class="row gap-6">
                          <DotBar value={t().total ? t().done / t().total : undefined} rows={3} pitch={5} label={t().phase} />
                          <Show when={can(srv(), 'content') && t().phase !== 'Application des changements'}>
                            <button class="btn sm ghost" type="button" onClick={() => void cancelTask(t().id)}><Icon name="x" size="sm" />Annuler</button>
                          </Show>
                        </div>
                      </div>
                    )}
                  </Match>
                  <Match when={srv().status.progress}>
                    {(p) => (
                      <div class="ws-progress">
                        <div class="wp-t"><span>{p().phase}</span><span class="r">{p().total ? `${fmtBytes(p().done)} / ${fmtBytes(p().total)}` : ''}</span></div>
                        <DotBar value={p().total ? p().done / p().total : undefined} rows={3} pitch={5} label={p().phase} />
                      </div>
                    )}
                  </Match>
                  <Match when={srv().status.state === 'stopping' || srv().status.state === 'deleting'}>
                    <div class="ws-progress">
                      <div class="wp-t"><span>{srv().status.state === 'stopping' ? 'Sauvegarde du monde et arrêt…' : 'Suppression…'}</span></div>
                      <DotBar rows={3} pitch={5} label="En cours" />
                    </div>
                    <Show when={srv().status.state === 'stopping' && can(srv(), 'control')}>
                      <ConfirmButton label="Forcer l’arrêt" confirm="Sans sauvegarder ?" icon="bolt" onConfirm={() => void serverAction(srv().id, 'kill')} />
                    </Show>
                  </Match>
                  <Match when={isUp(srv().status)}>
                    <Show when={can(srv(), 'control')}>
                      <button class="btn" type="button" onClick={() => void serverAction(srv().id, 'stop')}><Icon name="stop" size="sm" />Arrêter</button>
                      <button class="btn" type="button" onClick={() => void serverAction(srv().id, 'restart')}><Icon name="restart" size="sm" />Redémarrer</button>
                      <Show when={srv().status.state === 'starting'}>
                        <ConfirmButton label="Forcer l’arrêt" confirm="Sans sauvegarder ?" icon="bolt" onConfirm={() => void serverAction(srv().id, 'kill')} />
                      </Show>
                    </Show>
                    <Show when={space() !== 'console'}><A class="btn ghost" href={`/s/${srv().id}/console`}><Icon name="console" size="sm" />Console</A></Show>
                  </Match>
                  <Match when={!isBusy(srv().status)}>
                    <Show when={can(srv(), 'control')}>
                      <button class="btn primary" type="button" onClick={() => void serverAction(srv().id, 'start')}><Icon name="play" size="sm" />Démarrer</button>
                    </Show>
                    <Show when={space() !== 'console' && (srv().status.state === 'crashed' || srv().status.state === 'error')}>
                      <A class="btn" href={`/s/${srv().id}/console`}><Icon name="console" size="sm" />Voir la console</A>
                    </Show>
                  </Match>
                </Switch>
              </div>
            </div>
          </header>
          <Show when={srv().status.detail}>
            <div class={`banner ${srv().status.state === 'crashed' || srv().status.state === 'error' ? 'err' : ''}`} role="alert">
              <Icon name={srv().status.asleep ? 'moon' : 'alert'} size="sm" /><span>{srv().status.detail}</span>
            </div>
          </Show>
          <Show when={pregenActive(pregenOf(srv().id)) && space() !== 'world' && pregenOf(srv().id)}>
            {(p) => (
              <A class="pg-strip" href={`/s/${srv().id}/world`} title="Ouvrir la prégénération">
                <span class="pg-l"><Icon name="globe" size="sm" />Prégénération{p().status === 'paused' ? ' en pause' : ''}</span>
                <DotBar value={p().progress / 100} rows={2} pitch={5} tone={p().status === 'paused' ? undefined : 'ok'} label="Prégénération" />
                <span class="mono">{p().progress.toLocaleString('fr-FR')} %</span>
              </A>
            )}
          </Show>
          <nav class="tabs" ref={tabsRef} aria-label="Espaces du serveur">
            <For each={SPACES.filter((x) => x.k !== 'files' || can(srv(), 'files.read'))}>{(x) => (
              <a class="tab" ref={(e) => ro.observe(e)} classList={{ 'is-active': space() === x.k }} href={`/s/${srv().id}${x.k === 'overview' ? '' : '/' + x.k}`}
                aria-current={space() === x.k ? 'page' : undefined} on:click={(e) => go(e, x.k)}>
                <Icon name={x.icon} size="sm" />{x.label}
                <Show when={x.k === 'overview' && srv().status.players?.online}><span class="badge">{srv().status.players!.online}</span></Show>
              </a>
            )}</For>
            <span class="tab-ind" ref={ind} />
          </nav>
          <div class="ws-body" ref={body}>
            {/* recréés quand on passe d'un serveur à l'autre : abonnements et tampons propres à chaque serveur */}
            <Show when={srv().id} keyed>{(id) => (
              <Switch>
                <Match when={space() === 'console'}><Console id={id} status={srv().status} canSend={can(srv(), 'console')} /></Match>
                <Match when={space() === 'overview'}><Overview s={srv()} /></Match>
                <Match when={space() === 'content'}><Content s={srv()} /></Match>
                <Match when={space() === 'players'}><Players s={srv()} /></Match>
                <Match when={space() === 'world'}><World s={srv()} /></Match>
                <Match when={space() === 'backups'}><Backups s={srv()} /></Match>
                <Match when={space() === 'automations'}><Automations s={srv()} /></Match>
                <Match when={space() === 'files' && can(srv(), 'files.read')}><Files s={srv()} /></Match>
                <Match when={space() === 'diagnostics'}><Diagnostics s={srv()} /></Match>
                <Match when={space() === 'settings'}><Settings s={srv()} /></Match>
              </Switch>
            )}</Show>
          </div>
        </>
      )}
    </Show>
  );
}
