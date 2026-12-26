import { A, useSearchParams } from '@solidjs/router';
import { For, Match, Show, Switch, createMemo, createResource } from 'solid-js';
import { api } from '../api/client';
import { biomeLabel, TECH_LABEL } from '../motion/covers';
import { KIND, can, dockerError, fmtRam, isBusy, isUp, loaded, order, servers, type ServerDTO } from '../lib/fleet';
import { auth } from '../lib/session';
import { fmtGo, memTone, stats, useStats } from '../lib/stats';
import { StatePill, fmtBytes, serverAction } from '../ui/bits';
import { Cover, DotBar, Led } from '../ui/fx';
import { Icon } from '../ui/Icon';

const isAdmin = () => { const a = auth(); return a.kind === 'user' && a.me.role === 'admin'; };
const pct = (v: number) => `${Math.round(v * 100)} %`;

type Filter = 'all' | 'online' | 'off' | 'attention';
const FILTERS: [Filter, string][] = [['all', 'Tous'], ['online', 'En ligne'], ['off', 'Arrêtés'], ['attention', 'À surveiller']];
const inState = (l: ServerDTO[], state: ServerDTO['status']['state']) => l.filter((s) => s.status.state === state).length;
const match = (s: ServerDTO, f: Filter) =>
  f === 'online' ? s.status.state === 'running' : f === 'off' ? s.status.state === 'stopped' : f === 'attention' ? ['crashed', 'error'].includes(s.status.state) || !!s.status.detail : true;

function Card(props: { s: ServerDTO; n: number }) {
  const st = () => props.s.status;
  const sample = () => (st().state === 'running' || st().state === 'starting' ? stats[props.s.id] : undefined);
  return (
    <article class="srv">
      <A class="srv-link" href={`/s/${props.s.id}`} aria-label={`Ouvrir ${props.s.name}`} />
      <div class="srv-act">
        <Show when={!isBusy(st()) && can(props.s, 'control')}>
          <Show when={isUp(st())} fallback={
            <button class="btn sm icon" type="button" aria-label="Démarrer" title="Démarrer" onClick={() => void serverAction(props.s.id, 'start')}><Icon name="play" size="sm" /></button>
          }>
            <button class="btn sm icon" type="button" aria-label="Arrêter" title="Arrêter" onClick={() => void serverAction(props.s.id, 'stop')}><Icon name="stop" size="sm" /></button>
          </Show>
        </Show>
        <A class="btn sm icon" href={`/s/${props.s.id}/console`} aria-label="Console" title="Console"><Icon name="console" size="sm" /></A>
      </div>
      <Cover seed={props.s.slug} biome={props.s.biome} tech={props.s.tech}>
        <div class="cover-cap"><span>N°{String(props.n).padStart(2, '0')}</span><span>{biomeLabel(props.s.biome)} · {TECH_LABEL[props.s.tech] ?? props.s.tech}</span></div>
      </Cover>
      <div class="srv-b">
        <div class="col gap-6">
          <h2 class="srv-name">{props.s.name}</h2>
          <div class="srv-meta">
            <StatePill status={st()} />
            <span>{KIND[props.s.kind]}</span><i>·</i><span>MC {props.s.mcVersion || 'dernière'}</span><i>·</i><span class="mono">:{props.s.port}</span>
          </div>
        </div>
        <Switch fallback={<div class="srv-note"><Icon name={st().state === 'stopped' ? 'stop' : 'globe'} size="sm" /><span>{st().state === 'stopped' ? `Arrêté · ${fmtRam(props.s.ramMb)} alloués` : '—'}</span></div>}>
          <Match when={st().progress}>
            {(p) => (
              <div class="srv-stats single">
                <div class="st"><span class="row"><span>{p().phase}</span><span class="right mono">{p().total ? `${fmtBytes(p().done)} / ${fmtBytes(p().total)}` : ''}</span></span>
                  <DotBar value={p().total ? p().done / p().total : undefined} rows={3} pitch={4} label={p().phase} /></div>
              </div>
            )}
          </Match>
          <Match when={st().detail}>
            <div class={`srv-note${st().state === 'crashed' || st().state === 'error' ? ' err' : ''}`}><Icon name="alert" size="sm" /><span>{st().detail}</span></div>
          </Match>
          <Match when={st().state === 'starting' || st().state === 'stopping' || st().state === 'deleting'}>
            <div class="srv-stats single"><div class="st"><span>{st().state === 'starting' ? 'Démarrage de Minecraft…' : st().state === 'stopping' ? 'Sauvegarde du monde et arrêt…' : 'Suppression…'}</span>
              <DotBar rows={3} pitch={4} label="En cours" /></div></div>
          </Match>
          <Match when={st().state === 'running'}>
            <div class="srv-stats">
              <div class="st"><span>Joueurs</span><Led text={st().players ? `${st().players!.online}/${st().players!.max}` : '—'} pitch={2.6} /></div>
              <div class="st"><span>Processeur</span><Led text={sample() ? pct(sample()!.cpu) : '—'} pitch={2.6} /></div>
              <div class="st grow"><span>Mémoire · {sample() ? `${fmtGo(sample()!.mem)} / ${fmtGo(sample()!.memLimit)}` : fmtRam(props.s.ramMb)}</span>
                <DotBar value={sample() ? sample()!.mem / sample()!.memLimit : 0} tone={sample() ? memTone(sample()!.mem / sample()!.memLimit) : 'led'} rows={3} pitch={4} /></div>
            </div>
          </Match>
        </Switch>
      </div>
    </article>
  );
}

/** Bandeau « hôte » : la machine vue par Docker et ce que les serveurs en consomment. */
function HostStrip(props: { list: ServerDTO[] }) {
  const [host] = createResource(async () => (await api.GET('/api/host')).data);
  const online = () => inState(props.list, 'running'), starting = () => inState(props.list, 'starting');
  const up = () => props.list.filter((s) => isUp(s.status));
  const cpu = () => up().reduce((a, s) => a + (stats[s.id]?.cpu ?? 0), 0);
  const mem = () => up().reduce((a, s) => a + (stats[s.id]?.mem ?? 0), 0);
  const reserved = () => up().reduce((a, s) => a + (stats[s.id]?.memLimit ?? s.ramMb * 1024 * 1024), 0);
  const total = () => host()?.memTotal ?? 0;
  const players = () => props.list.reduce((a, s) => a + (s.status.players?.online ?? 0), 0);
  const diskUsed = () => (host()?.diskTotal ? 1 - host()!.diskFree / host()!.diskTotal : 0);
  const slots = () => props.list.reduce((a, s) => a + (s.status.players?.max ?? 0), 0);
  return (
    <section class="host" aria-label="Machine">
      <div>
        <div class="h-t"><Icon name="cpu" size="sm" />Processeur <span class="faint">{host() ? `${host()!.cpus} cœurs` : ''}</span></div>
        <div class="h-v"><Led text={pct(cpu())} pitch={3.4} /><small>serveurs Minecraft</small></div>
        <DotBar value={cpu()} rows={2} pitch={4.5} tone="ink" />
      </div>
      <div>
        <div class="h-t"><Icon name="memory" size="sm" />Mémoire <span class="faint">{total() ? `${fmtGo(total())} au total` : ''}</span></div>
        <div class="h-v"><Led text={fmtGo(mem())} pitch={3.4} /><small>limite : {fmtGo(reserved())}</small></div>
        <DotBar value={total() ? mem() / total() : 0} mark={total() ? Math.min(1, reserved() / total()) : undefined} rows={2} pitch={4.5} tone="ink" />
      </div>
      <div>
        <div class="h-t"><Icon name="servers" size="sm" />Serveurs <span class="faint">{host() ? `Docker ${host()!.docker}` : ''}</span></div>
        <div class="h-v"><Led text={`${online()}/${props.list.length}`} pitch={3.4} /><small>en ligne{starting() ? ` · ${starting()} en démarrage` : ''}</small></div>
        <DotBar value={props.list.length ? online() / props.list.length : 0} rows={2} pitch={4.5} tone="ok" />
      </div>
      <div>
        <div class="h-t"><Icon name="players" size="sm" />Joueurs <span class="faint">{slots() ? `${slots()} places` : ''}</span></div>
        <div class="h-v"><Led text={String(players())} pitch={3.4} /><small>connectés</small></div>
        <DotBar value={slots() ? players() / slots() : 0} rows={2} pitch={4.5} tone="ok" />
      </div>
      <Show when={host()?.diskTotal}>
        <div>
          <div class="h-t"><Icon name="disk" size="sm" />Disque <span class="faint">{fmtGo(host()!.diskTotal)} au total</span></div>
          <div class="h-v"><Led text={fmtGo(host()!.diskFree)} pitch={3.4} tone={diskUsed() > 0.9 ? 'err' : undefined} /><small>libres</small></div>
          <DotBar value={diskUsed()} rows={2} pitch={4.5} tone={diskUsed() > 0.9 ? 'err' : diskUsed() > 0.8 ? 'warn' : 'ink'} />
        </div>
      </Show>
    </section>
  );
}

export function Fleet() {
  useStats();
  const [q, setQ] = useSearchParams<{ f?: string; v?: string }>();
  const filter = () => (FILTERS.some(([k]) => k === q.f) ? q.f : 'all') as Filter;
  const layout = () => (q.v === 'list' ? 'list' : 'grid');
  const list = createMemo(() => order().map((id) => servers[id]).filter((s): s is ServerDTO => !!s));
  const shown = () => list().filter((s) => match(s, filter()));
  const starting = () => inState(list(), 'starting');
  const players = () => list().reduce((a, s) => a + (s.status.players?.online ?? 0), 0);
  const count = (f: Filter) => list().filter((s) => match(s, f)).length;
  return (
    <>
      <div class="page-h">
        <div>
          <h1>Serveurs</h1>
          <p class="lede">
            <Show when={loaded()} fallback="Chargement…">
              {list().length === 0 ? 'Aucun serveur pour l’instant.'
                : <>{list().length} serveur{list().length > 1 ? 's' : ''} · <span class="ok-t">{inState(list(), 'running')} en ligne</span>{starting() ? ` · ${starting()} en démarrage` : ''} · {players()} joueur{players() > 1 ? 's' : ''} connecté{players() > 1 ? 's' : ''}{count('attention') ? ` · ${count('attention')} à surveiller` : ''}</>}
            </Show>
          </p>
        </div>
        <Show when={list().length > 0}>
          <div class="right">
            <div class="seg" role="tablist" aria-label="Filtrer">
              <For each={FILTERS}>{([k, l]) => (
                <button type="button" role="tab" aria-selected={filter() === k} class={filter() === k ? 'on' : ''} onClick={() => setQ({ f: k === 'all' ? undefined : k })}>{l}<span class="n">{count(k)}</span></button>
              )}</For>
            </div>
            <div class="seg" aria-label="Affichage">
              <button type="button" class={layout() === 'grid' ? 'on' : ''} aria-label="Grille" aria-pressed={layout() === 'grid'} onClick={() => setQ({ v: undefined })}><Icon name="grid" size="sm" /></button>
              <button type="button" class={layout() === 'list' ? 'on' : ''} aria-label="Liste" aria-pressed={layout() === 'list'} onClick={() => setQ({ v: 'list' })}><Icon name="list" size="sm" /></button>
            </div>
            <Show when={isAdmin()}><A class="btn primary" href="/new"><Icon name="plus" size="sm" />Nouveau serveur</A></Show>
          </div>
        </Show>
      </div>
      <Show when={dockerError()}>
        <div class="banner err" role="alert"><Icon name="alert" size="sm" /><span>{dockerError()}</span></div>
      </Show>
      <Show when={loaded() && list().length === 0}>
        <section class="panel">
          <div class="empty">
            <Icon name="servers" size="lg" />
            <h2 class="display">Aucun serveur</h2>
            <p>Créez votre premier serveur : Vanilla, Paper, Purpur, Fabric, Forge, NeoForge ou un modpack.</p>
            <Show when={isAdmin()}><A class="btn primary" href="/new"><Icon name="plus" size="sm" />Nouveau serveur</A></Show>
          </div>
        </section>
      </Show>
      <Show when={list().length > 0}>
        <HostStrip list={list()} />
        <section class={`fleet${layout() === 'list' ? ' list' : ''}`}>
          <For each={shown()} fallback={<p class="faint fleet-none">Aucun serveur dans cette catégorie.</p>}>
            {(s) => <Card s={s} n={list().indexOf(s) + 1} />}
          </For>
        </section>
      </Show>
    </>
  );
}

