import React, { useEffect, useState } from 'react';
import { extraPages } from '../../extensions/registry';
import { NavLink, useNavigate } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import clsx from 'clsx';
import { LayoutGrid, Compass, Settings, LogOut, Plus, PanelLeftClose, PanelLeftOpen, CircleArrowUp, Loader2 } from 'lucide-react';
import { useServerStore, useAuthStore } from '../../store';
import { useI18n } from '../../i18n';
import ServerAvatar from '../ui/ServerAvatar';
import LanguageSwitcher from '../ui/LanguageSwitcher';
import { LogoMark } from '../ui/Logo';
import { resetSocket } from '../../hooks/useSocket';
import { isInstalling } from '../../utils/server';
import { useUpdateDialog, useUpdateStatus } from '../../hooks/useUpdate';

const COLLAPSE_KEY = 'craftarr_sidebar_collapsed';

// Sous 768 px, la barre latérale dépliée (236 px) mangeait plus de la moitié de l'écran :
// elle passe automatiquement en rail d'icônes.
const NARROW_QUERY = '(max-width: 767px)';

function useNarrowScreen() {
  const [narrow, setNarrow] = useState(() => window.matchMedia?.(NARROW_QUERY).matches ?? false);
  useEffect(() => {
    const mq = window.matchMedia?.(NARROW_QUERY);
    if (!mq) return undefined;
    const onChange = e => setNarrow(e.matches);
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, []);
  return narrow;
}

function readCollapsed() {
  try { return localStorage.getItem(COLLAPSE_KEY) === '1'; } catch { return false; }
}

const itemClass = (isActive, collapsed) => clsx(
  'flex items-center gap-2.5 h-8 rounded-md text-[13px] transition-colors',
  collapsed ? 'justify-center w-8 mx-auto' : 'px-2.5',
  isActive ? 'bg-surface-2 text-fg font-medium' : 'text-fg-2 hover:text-fg hover:bg-tint/[0.04]',
);

function NavItem({ to, icon: Icon, label, collapsed, end = true }) {
  return (
    <NavLink to={to} end={end} title={collapsed ? label : undefined} className={({ isActive }) => itemClass(isActive, collapsed)}>
      <Icon size={16} strokeWidth={1.75} className="shrink-0" />
      {!collapsed && <span className="truncate">{label}</span>}
    </NavLink>
  );
}

/** Visible seulement quand une nouvelle version de Craftarr existe, ou pendant son installation. */
function UpdateItem({ collapsed }) {
  const { t } = useI18n();
  const show = useUpdateDialog(s => s.show);
  const { data } = useUpdateStatus();
  const running = data?.job?.state === 'running';
  if (!running && !data?.available) return null;
  const label = running ? t('update.running') : t('update.navAvailable', { version: data.latest });
  const Icon = running ? Loader2 : CircleArrowUp;
  return (
    <button type="button" onClick={show} title={collapsed ? label : undefined} aria-label={label} className={clsx(itemClass(true, collapsed), !collapsed && 'w-full')}>
      <Icon size={16} strokeWidth={1.75} className={clsx('shrink-0', running && 'animate-spin')} style={{ color: 'var(--success)' }} />
      {!collapsed && <span className="truncate">{label}</span>}
    </button>
  );
}

export default function Sidebar() {
  const [collapsedPref, setCollapsed] = useState(readCollapsed);
  const narrow = useNarrowScreen();
  const collapsed = collapsedPref || narrow;
  const servers = useServerStore(s => s.servers);
  const loaded = useServerStore(s => s.loaded);
  const logout = useAuthStore(s => s.logout);
  const user = useAuthStore(s => s.user);
  const isAdmin = user?.role === 'admin';
  const navigate = useNavigate();
  const qc = useQueryClient();
  const { t } = useI18n();

  function toggle() {
    setCollapsed(c => {
      try { localStorage.setItem(COLLAPSE_KEY, c ? '0' : '1'); } catch {}
      return !c;
    });
  }

  function handleLogout() {
    // Ferme le socket authentifié avec l'ancien token (sinon il resterait ouvert après la déconnexion)
    resetSocket();
    logout();
    qc.clear();
    navigate('/login');
  }

  return (
    <aside
      className="flex flex-col shrink-0 h-full bg-bg-2 border-r border-line"
      style={{ width: collapsed ? 56 : 236, transition: 'width .2s ease' }}
    >
      {/* Marque */}
      <div className={clsx('flex items-center h-14 shrink-0', collapsed ? 'justify-center' : 'gap-2.5 px-4')}>
        <LogoMark size={24} />
        {!collapsed && <span className="font-semibold text-fg text-[14px] tracking-tight">Craftarr</span>}
      </div>

      <nav className="flex-1 overflow-y-auto overflow-x-hidden px-2 pb-2">
        <div className="space-y-0.5">
          <NavItem to="/" icon={LayoutGrid} label={t('nav.overview')} collapsed={collapsed} />
          {isAdmin && <NavItem to="/catalog" icon={Compass} label={t('nav.catalogue')} collapsed={collapsed} />}
        </div>

        {/* Serveurs */}
        <div className="mt-5">
          {!collapsed && (
            <div className="flex items-center justify-between px-2.5 mb-1">
              <span className="eyebrow">{t('nav.servers')}</span>
              {isAdmin && (
                <NavLink to="/catalog" className="icon-btn !h-6 !min-w-6" title={t('nav.newServer')} aria-label={t('nav.newServer')}>
                  <Plus size={14} strokeWidth={2} />
                </NavLink>
              )}
            </div>
          )}
          <div className="space-y-0.5">
            {loaded && servers.length === 0 && !collapsed && (
              <p className="text-[12px] text-fg-3 px-2.5 py-1.5">{t('nav.noServers')}</p>
            )}
            {servers.map(server => (
              <NavLink
                key={server.id}
                to={`/servers/${server.id}`}
                title={collapsed ? server.name : undefined}
                className={({ isActive }) => clsx(itemClass(isActive, collapsed), !collapsed && 'h-9')}
              >
                <ServerAvatar server={server} size={collapsed ? 22 : 20} showDot />
                {!collapsed && <span className="truncate flex-1">{server.name}</span>}
                {!collapsed && isInstalling(server) && <span className="text-[11px] text-fg-3 tabular-nums shrink-0">{server.install?.percent ?? 0} %</span>}
              </NavLink>
            ))}
          </div>
        </div>
      </nav>

      {/* Pied : paramètres, langue, compte */}
      <div className="shrink-0 border-t border-line p-2 space-y-0.5">
        {isAdmin && <UpdateItem collapsed={collapsed} />}
        {extraPages.filter(pg => pg.navKey && (!pg.adminOnly || isAdmin)).map(pg => (
          <NavItem key={pg.path} to={`/${pg.path}`} icon={pg.Icon || Settings} label={t(pg.navKey)} collapsed={collapsed} />
        ))}
        <NavItem to="/settings" icon={Settings} label={t('nav.settings')} collapsed={collapsed} />
        {!collapsed ? (
          <div className="flex items-center gap-2 h-10 pl-2.5 pr-1">
            <div className="w-6 h-6 rounded-full bg-surface-2 border border-line-strong flex items-center justify-center text-[11px] font-semibold text-fg-2 uppercase shrink-0">
              {user?.username?.[0] || '?'}
            </div>
            <span className="text-[13px] text-fg-2 truncate flex-1">{user?.username}</span>
            <LanguageSwitcher placement="up" compact />
            <button onClick={handleLogout} className="icon-btn" title={t('nav.logout')} aria-label={t('nav.logout')}>
              <LogOut size={14} strokeWidth={1.75} />
            </button>
          </div>
        ) : (
          <button onClick={handleLogout} className={itemClass(false, true)} title={t('nav.logout')} aria-label={t('nav.logout')}>
            <LogOut size={15} strokeWidth={1.75} />
          </button>
        )}
        {!narrow && <button
          onClick={toggle}
          className={clsx(itemClass(false, collapsed), 'w-full text-fg-3')}
          title={collapsed ? t('nav.expand') : t('nav.collapse')}
        >
          {collapsed ? <PanelLeftOpen size={15} strokeWidth={1.75} /> : <PanelLeftClose size={15} strokeWidth={1.75} />}
          {!collapsed && <span>{t('nav.collapse')}</span>}
        </button>}
      </div>
    </aside>
  );
}
