import React, { useState } from 'react';
import { Link } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import toast from 'react-hot-toast';
import { Plus, Play, Square, Copy, RotateCcw, Compass, Box, Loader2, Search, AlertTriangle } from 'lucide-react';
import { useAuthStore, useServerStore } from '../store';
import { useI18n } from '../i18n';
import { startServer, stopServer, restartServer } from '../services/api';
import PageHeader, { Page } from '../components/layout/PageHeader';
import ServerAvatar from '../components/ui/ServerAvatar';
import StatusBadge from '../components/ui/StatusBadge';
import VanillaModal from '../components/catalog/VanillaModal';
import Segmented from '../components/ui/Segmented';
import ConfirmDialog from '../components/ui/ConfirmDialog';
import { InstallProgressLine } from '../components/servers/overview/InstallProgress';
import { isInstalling, serverAddress } from '../utils/server';
import { loaderLabel } from '../utils/loaders';
import { formatRam } from '../utils/format';
import { copyText } from '../utils/clipboard';

/** Chiffre clé (ligne de résumé en haut de page). */
function Stat({ label, value, color }) {
  return (
    <div className="px-5 py-4 min-w-0">
      <p className="text-[12.5px] text-fg-2 flex items-center gap-2">
        {color && <span className="w-1.5 h-1.5 rounded-full" style={{ background: color }} />}
        {label}
      </p>
      <p className="text-[26px] font-semibold text-fg mt-1 tabular-nums leading-none">{value}</p>
    </div>
  );
}

function Fact({ label, children }) {
  return (
    <div className="min-w-0">
      <dt className="text-[11.5px] text-fg-3">{label}</dt>
      <dd className="text-[13px] text-fg mt-0.5 truncate tabular-nums">{children}</dd>
    </div>
  );
}

function ServerCard({ server }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const updateServer = useServerStore(s => s.updateServer);
  const [pending, setPending] = useState(false);
  const [confirm, setConfirm] = useState(null); // action demandée alors que des joueurs sont connectés

  const canPower = server.my_perms?.includes('power') ?? true;
  const canStart = canPower && ['stopped', 'error'].includes(server.status) && server.container_id;
  const canStop = canPower && ['running', 'starting'].includes(server.status);
  const address = serverAddress(server);
  const online = server.online_players || 0;

  const ACTIONS = {
    start: { call: startServer, status: 'starting', message: 'server.started' },
    stop: { call: stopServer, status: 'stopped', message: 'server.stoppedMsg' },
    restart: { call: restartServer, status: 'starting', message: 'server.restarted' },
  };

  async function act(kind) {
    setConfirm(null);
    setPending(true);
    const { call, status, message } = ACTIONS[kind];
    try {
      await call(server.id);
      updateServer(server.id, { status });
      toast.success(t(message));
      qc.invalidateQueries({ queryKey: ['server', server.id] });
    } catch (err) {
      toast.error(err.response?.data?.error || t('common.error'));
    } finally {
      setPending(false);
    }
  }
  const request = kind => (online > 0 ? setConfirm(kind) : act(kind));

  async function copy() {
    try { await copyText(address); toast.success(t('server.addressCopied', { address })); }
    catch { toast(address); }
  }

  const loader = server.loader_type && server.loader_type !== 'vanilla' && loaderLabel(server.loader_type);

  return (
    <article className="card card-interactive !p-0 relative flex flex-col">
      <div className="p-4 flex items-center gap-3">
        <ServerAvatar server={server} size={42} showDot={false} />
        <div className="min-w-0 flex-1">
          {/* Le lien couvre toute la carte ; les boutons passent au-dessus */}
          <h2 className="text-[14.5px] font-semibold text-fg truncate">
            <Link to={`/servers/${server.id}`} className="after:absolute after:inset-0 after:rounded-xl">{server.name}</Link>
          </h2>
          <p className="text-[12.5px] text-fg-3 truncate">{server.modpack_name}</p>
        </div>
        <StatusBadge status={server.status} />
      </div>

      <div className="px-4 pb-4 flex-1">
        {isInstalling(server) ? <InstallProgressLine server={server} />
          : server.status === 'error' && server.install_error ? (
            <p className="flex items-start gap-2 text-[12.5px] text-fg-2">
              <AlertTriangle size={14} className="text-danger shrink-0 mt-0.5" />
              <span className="line-clamp-3 break-words min-w-0">{server.install_error.message}</span>
            </p>
          ) : (
            <dl className="grid grid-cols-[auto_minmax(0,1fr)_auto] gap-5">
              <Fact label={t('console.players')}>{server.status === 'running' ? `${online} / ${server.max_players}` : '—'}</Fact>
              <Fact label="Minecraft">{[server.mc_version, loader].filter(Boolean).join(' · ') || '—'}</Fact>
              <Fact label="RAM">{formatRam(server.ram_mb)}</Fact>
            </dl>
          )}
      </div>

      <div className="border-t border-line px-2.5 py-2 flex items-center gap-1.5 min-h-[50px]">
        <button onClick={copy} className="relative z-10 inline-flex items-center gap-1.5 min-w-0 mr-auto px-1.5 h-8 font-mono text-[12px] text-fg-2 hover:text-fg transition-colors" title={t('server.copyAddress')} aria-label={`${t('server.copyAddress')} : ${address}`}>
          <span className="truncate">{address}</span><Copy size={12} strokeWidth={1.75} className="shrink-0 text-fg-3" />
        </button>
        {pending && <Loader2 size={15} className="animate-spin text-fg-3" />}
        {canStop && (
          <>
            <button className="btn-ghost relative z-10 !h-8 !px-2" onClick={() => request('restart')} disabled={pending} title={t('server.actions.restart')} aria-label={`${t('server.actions.restart')} : ${server.name}`}>
              <RotateCcw size={14} strokeWidth={1.75} />
            </button>
            <button className="btn-secondary relative z-10 !h-8 !px-2.5" onClick={() => request('stop')} disabled={pending}>
              <Square size={11} strokeWidth={2} fill="currentColor" /> {t('server.actions.stop')}
            </button>
          </>
        )}
        {canStart && (
          <button className="btn-secondary relative z-10 !h-8 !px-2.5" onClick={() => act('start')} disabled={pending}>
            <Play size={12} strokeWidth={2} fill="currentColor" /> {t('server.actions.start')}
          </button>
        )}
      </div>

      <ConfirmDialog
        open={!!confirm} onClose={() => setConfirm(null)} onConfirm={() => act(confirm)} tone="default"
        title={t(confirm === 'restart' ? 'confirm.restartServerTitle' : 'confirm.stopServerTitle')}
        message={t('confirm.playersOnlineDisconnect', { count: online })}
        confirmLabel={t(confirm === 'restart' ? 'server.actions.restart' : 'server.actions.stop')}
      />
    </article>
  );
}

const STATUS_FILTERS = {
  all: () => true,
  online: s => ['running', 'starting'].includes(s.status),
  offline: s => s.status === 'stopped',
  attention: s => s.status === 'error' || isInstalling(s),
};

export default function DashboardPage() {
  const { t } = useI18n();
  const { servers, loaded } = useServerStore();
  const isAdmin = useAuthStore(s => s.user?.role === 'admin');
  const [vanillaOpen, setVanillaOpen] = useState(false);
  const [filter, setFilter] = useState('all');
  const [search, setSearch] = useState('');

  const count = (pred) => servers.filter(pred).length;
  const running = count(s => s.status === 'running');
  const busy = count(s => ['starting', 'installing', 'updating'].includes(s.status));
  const errors = count(s => s.status === 'error');
  const totalRam = servers.filter(s => ['running', 'starting'].includes(s.status)).reduce((a, s) => a + (s.ram_mb || 0), 0);

  const needle = search.trim().toLowerCase();
  const shown = servers.filter(s => STATUS_FILTERS[filter](s) && (!needle || `${s.name} ${s.modpack_name}`.toLowerCase().includes(needle)));

  // Créer un serveur est réservé aux administrateurs
  const actions = isAdmin && (
    <>
      <button className="btn-secondary" onClick={() => setVanillaOpen(true)}>
        <Box size={14} strokeWidth={1.75} /> {t('catalog.vanillaServer')}
      </button>
      <Link to="/catalog" className="btn-primary">
        <Plus size={15} strokeWidth={2} /> {t('nav.newServer')}
      </Link>
    </>
  );

  return (
    <Page>
      <PageHeader title={t('dashboard.title')} description={t('dashboard.subtitle')} actions={servers.length > 0 && actions} />

      {!loaded ? (
        <div className="space-y-6"><div className="skeleton h-[88px]" /><div className="grid md:grid-cols-2 gap-4"><div className="skeleton h-44" /><div className="skeleton h-44" /></div></div>
      ) : servers.length === 0 ? (
        <div className="card !p-0 flex flex-col items-center text-center py-16 px-6">
          <div className="w-12 h-12 rounded-xl border border-line-strong flex items-center justify-center mb-5">
            <Compass size={22} strokeWidth={1.5} className="text-fg-2" />
          </div>
          <h2 className="text-[16px] font-semibold text-fg">{t('dashboard.emptyTitle')}</h2>
          <p className="text-[13.5px] text-fg-2 mt-1.5 max-w-sm">{t('dashboard.emptyBody')}</p>
          <div className="flex gap-2 mt-6">{actions}</div>
        </div>
      ) : (
        <>
          <div className="rounded-xl border border-line overflow-hidden grid grid-cols-2 lg:grid-cols-4 gap-px bg-line mb-6 [&>*]:bg-surface">
            <Stat label={t('dashboard.online')} value={running} color={running ? 'var(--success)' : undefined} />
            <Stat label={t('dashboard.total')} value={servers.length} />
            <Stat label={t('dashboard.busy')} value={busy} color={busy ? 'var(--warn)' : undefined} />
            {errors > 0
              ? <Stat label={t('dashboard.errors')} value={errors} color="var(--danger)" />
              : <Stat label={t('dashboard.ramInUse')} value={totalRam ? formatRam(totalRam) : '—'} />}
          </div>

          {servers.length > 1 && (
            <div className="flex items-center gap-2 flex-wrap mb-4">
              <Segmented
                size="sm" value={filter} onChange={setFilter}
                items={Object.keys(STATUS_FILTERS).map(id => ({ id, label: `${t(`srvDash.${id}`)} · ${count(STATUS_FILTERS[id])}` }))}
              />
              {servers.length > 4 && (
                <div className="relative ml-auto w-full sm:w-60">
                  <Search size={14} strokeWidth={1.75} className="absolute left-3 top-1/2 -translate-y-1/2 text-fg-3 pointer-events-none" />
                  <input className="input pl-9" value={search} onChange={ev => setSearch(ev.target.value)} placeholder={t('srvDash.search')} aria-label={t('srvDash.search')} />
                </div>
              )}
            </div>
          )}

          {shown.length === 0 ? (
            <p className="card text-center text-[13px] text-fg-3 !py-10">{t('srvDash.none')}</p>
          ) : (
            <div className="grid grid-cols-1 md:grid-cols-2 2xl:grid-cols-3 gap-4">
              {shown.map(s => <ServerCard key={s.id} server={s} />)}
            </div>
          )}
        </>
      )}

      <VanillaModal open={vanillaOpen} onClose={() => setVanillaOpen(false)} />
    </Page>
  );
}
