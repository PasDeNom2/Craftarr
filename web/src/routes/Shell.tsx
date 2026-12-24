import { A, useLocation } from '@solidjs/router';
import { For, Show, createEffect, createSignal, on, onCleanup, onMount, type ParentProps } from 'solid-js';
import { order, servers, stateOf, startFleet, type ServerDTO } from '../lib/fleet';
import { startLive, stopLive } from '../lib/live';
import { dark, setSlim, setTheme, slim } from '../lib/prefs';
import type { Me } from '../lib/session';
import { signOut } from '../lib/session';
import { hold } from '../motion/hold';
import { navMove, reveal, segRect } from '../motion/engine';
import { Guard, Toasts, toast } from '../ui/bits';
import { pollUpdate, stopUpdatePolling, update } from '../lib/update';
import { Thumb } from '../ui/fx';
import { SPACES } from '../lib/spaces';
import { Brand } from '../ui/Brand';
import { Icon } from '../ui/Icon';
import type { IconName } from '../ui/icons-data';

const NAV: { href: string; icon: IconName; label: string; admin?: boolean }[] = [
  { href: '/', icon: 'home', label: 'Serveurs' },
  { href: '/new', icon: 'plus', label: 'Nouveau serveur', admin: true },
  { href: '/activity', icon: 'activity', label: 'Activité' },
  { href: '/settings', icon: 'sliders', label: 'Réglages' },
];

const TITLES: Record<string, string> = { '/': 'Serveurs', '/new': 'Nouveau serveur', '/activity': 'Activité', '/settings': 'Réglages', '/docs': 'API' };

/** Coque de l'application : barre latérale (menu et flotte), barre du haut, zone de contenu. */
export function Shell(props: ParentProps<{ me: Me }>) {
  const loc = useLocation();
  const active = (href: string) => (href === '/' ? loc.pathname === '/' : loc.pathname.startsWith(href));
  const fleet = () => order().map((id) => servers[id]).filter((s): s is ServerDTO => !!s);
  const current = () => { const m = /^\/s\/([0-9a-f]+)/.exec(loc.pathname); return m ? servers[m[1]!] : undefined; };

  // la pastille active file vers la nouvelle entrée ; changement de page : révélation en trame
  let side!: HTMLElement, view!: HTMLElement;
  let prevItem: Element | null = null;
  const pageKey = (p: string) => p.split('/').slice(0, 3).join('/');
  createEffect(on(() => loc.pathname, (path, prev) => {
    const to = side.querySelector(':scope > .nav-item[aria-current="page"]');
    if (prevItem?.isConnected && prevItem !== to) navMove(side, segRect(prevItem, side), to);
    prevItem = to;
    if (prev !== undefined && pageKey(path) !== pageKey(prev)) { window.scrollTo(0, 0); void reveal(view, 320); }
    if (prev === undefined || pageKey(path) !== pageKey(prev)) hold(view);
  }));

  // petit écran : la barre latérale s'ouvre par-dessus la page
  const [menu, setMenu] = createSignal(false);
  createEffect(() => document.body.classList.toggle('nav-open', menu()));
  createEffect(on(() => loc.pathname, () => setMenu(false), { defer: true }));

  onMount(() => {
    const esc = (e: KeyboardEvent) => { if (e.key === 'Escape') setMenu(false); };
    addEventListener('keydown', esc);
    onCleanup(() => { removeEventListener('keydown', esc); document.body.classList.remove('nav-open'); });
    startLive();
    const stop = startFleet();
    onCleanup(() => { stop(); stopLive(); stopUpdatePolling(); });
    void pollUpdate();
    const done = sessionStorage.getItem('craftarr-updated');
    if (done) { sessionStorage.removeItem('craftarr-updated'); toast(`Craftarr est passé à la version ${done}`); }
  });

  return (
    <div class="app" classList={{ slim: slim() }}>
      <aside class="side" id="side" ref={side}>
        <Brand />
        <For each={NAV.filter((n) => !n.admin || props.me.role === 'admin')}>
          {(n) => (
            <A class="nav-item" href={n.href} aria-current={active(n.href) ? 'page' : undefined} end={n.href === '/'}>
              <Icon name={n.icon} />
              <span class="nl">{n.label}</span>
              <Show when={n.href === '/' && fleet().length > 0}><span class="count">{fleet().length}</span></Show>
            </A>
          )}
        </For>
        <div class="nav-sec"><span>Flotte</span></div>
        <Show when={fleet().length > 0} fallback={<p class="faint side-empty">Aucun serveur pour l’instant.</p>}>
          <For each={fleet()}>
            {(s) => (
              <A class="nav-item srv-item" href={`/s/${s.id}`} aria-current={loc.pathname.startsWith(`/s/${s.id}`) ? 'page' : undefined}>
                <Thumb seed={s.slug} biome={s.biome} tech={s.tech} />
                <span class="nm">{s.name}</span>
                <i class={`dot-state ${stateOf(s.status).tone}`} title={stateOf(s.status).label} />
              </A>
            )}
          </For>
        </Show>
        <div class="side-foot">
          <Show when={update()?.job?.state === 'running' || update()?.available}>
            <A class="nav-item upd-link" href="/settings#sec-update" title="Mise à jour de Craftarr"><Icon name="download" /><span class="nl">{update()?.job?.state === 'running' ? 'Mise à jour en cours…' : `Version ${update()!.latest} disponible`}</span></A>
          </Show>
          <div class="me">
            <span class="avatar" aria-hidden="true">{props.me.username.slice(0, 1).toUpperCase()}</span>
            <div class="col">
              <b class="me-n">{props.me.username}</b>
              <span class="faint me-r">{props.me.role === 'admin' ? 'Administrateur' : 'Utilisateur'}</span>
            </div>
            <button class="btn ghost icon sm right" type="button" onClick={() => setTheme(dark() ? 'light' : 'dark')} aria-label="Changer de thème" title="Changer de thème">
              <Icon name={dark() ? 'sun' : 'moon'} size="sm" />
            </button>
            <button class="btn ghost icon sm" type="button" onClick={() => void signOut()} aria-label="Se déconnecter" title="Se déconnecter">
              <Icon name="kick" size="sm" />
            </button>
          </div>
        </div>
      </aside>
      <button class="nav-scrim" classList={{ on: menu() }} type="button" tabindex={menu() ? 0 : -1} aria-hidden={!menu()} aria-label="Fermer le menu" onClick={() => setMenu(false)} />
      <div class="main">
        <header class="top">
          <button class="btn ghost icon only-wide" type="button" aria-label={slim() ? 'Agrandir la barre latérale' : 'Réduire la barre latérale'} title={slim() ? 'Agrandir la barre latérale' : 'Réduire la barre latérale'}
            aria-controls="side" aria-expanded={!slim()} onClick={() => setSlim(!slim())}><Icon name="menu" /></button>
          <button class="btn ghost icon only-mobile" type="button" aria-label="Menu" aria-controls="side" aria-expanded={menu()} onClick={() => setMenu(!menu())}><Icon name="menu" /></button>
          <nav class="crumbs" aria-label="Fil d’Ariane">
            <Show when={current()} fallback={<span class="cur">{TITLES[loc.pathname] ?? 'Craftarr'}</span>}>
              {(s) => <><A href="/">Serveurs</A><Icon name="chevR" size="xs" /><A href={`/s/${s().id}`}>{s().name}</A><Icon name="chevR" size="xs" /><span class="cur">{SPACES.find((x) => x.k === loc.pathname.split('/')[3])?.label ?? SPACES[0]!.label}</span></>}
            </Show>
          </nav>
        </header>
        <main class="view" ref={view}><Guard key={loc.pathname}>{props.children}</Guard></main>
      </div>
      <Toasts />
    </div>
  );
}
