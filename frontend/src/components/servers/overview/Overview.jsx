import React from 'react';
import clsx from 'clsx';
import toast from 'react-hot-toast';
import { useQuery } from '@tanstack/react-query';
import { ArrowUp, ArrowRight } from 'lucide-react';
import { useI18n } from '../../../i18n';
import { getPlayers, sendRcon } from '../../../services/api';
import { useLogsStore, useMetricsStore } from '../../../store';
import { isInstalling, isModpack } from '../../../utils/server';
import { loaderLabel } from '../../../utils/loaders';
import { formatRam, unitGB } from '../../../utils/format';
import { parseLine } from '../console/parseLog';
import McText from '../console/McText';
import { PlayerHead } from '../console/LivePanel';
import QuickActions from '../console/QuickActions';
import PregenStatus from '../PregenStatus';
import PackCheck from '../PackCheck';
import InstallProgress from './InstallProgress';
import InstallError from './InstallError';

/** Courbe des dernières minutes. */
function Sparkline({ points }) {
  if (points.length < 2) return null;
  const max = Math.max(...points);
  const min = Math.min(...points);
  const span = max - min || 1;
  const d = points.map((v, i) => `${(i / (points.length - 1)) * 100},${22 - ((v - min) / span) * 20}`).join(' ');
  return (
    <svg viewBox="0 0 100 24" preserveAspectRatio="none" className="w-full h-6 mt-3 text-fg-3" aria-hidden="true">
      <polyline points={d} fill="none" stroke="currentColor" strokeWidth="1.5" vectorEffect="non-scaling-stroke" strokeLinejoin="round" />
    </svg>
  );
}

function Tile({ label, value, unit, tone, points = [] }) {
  return (
    <div className="px-4 py-3.5 min-w-0">
      <p className="text-[12.5px] text-fg-2">{label}</p>
      <p className="mt-1 text-[22px] font-semibold leading-none tabular-nums truncate" style={{ color: tone || 'var(--fg)' }}>
        {value}{unit && <span className="text-[12px] text-fg-3 font-normal ml-1">{unit}</span>}
      </p>
      <Sparkline points={points} />
    </div>
  );
}

function Card({ title, action, children, className }) {
  return (
    <section className={clsx('card !p-0', className)}>
      <div className="flex items-center justify-between gap-3 px-4 h-11 border-b border-line">
        <h2 className="text-[13px] font-medium text-fg truncate">{title}</h2>
        {action}
      </div>
      <div className="p-4">{children}</div>
    </section>
  );
}

const LinkButton = ({ onClick, children }) => (
  <button onClick={onClick} className="inline-flex items-center gap-1 shrink-0 whitespace-nowrap text-[12.5px] text-fg-2 hover:text-fg transition-colors">{children} <ArrowRight size={12} /></button>
);

/** Accueil du serveur : ce qui se passe maintenant, l'état du modpack, les joueurs. */
export default function Overview({ server, hasPerm, onOpenTab, onOpenUpdate }) {
  const { t } = useI18n();
  const metrics = useMetricsStore(s => s.metrics[server.id]);
  const history = useMetricsStore(s => s.history[server.id]) || [];
  const lines = useLogsStore(s => s.logs[server.id]);
  const running = server.status === 'running';
  const busy = isInstalling(server);
  const canManage = hasPerm('manage');

  const { data: players = [] } = useQuery({
    queryKey: ['players', server.id],
    queryFn: () => getPlayers(server.id),
    refetchInterval: running ? 30000 : false,
  });
  const online = running ? players.filter(p => p.is_online) : [];
  const live = running ? metrics : null;
  const series = key => (running ? history.slice(-90).map(p => p[key]).filter(v => v != null) : []);
  const tps = live?.tps?.tps1;

  async function run(cmd) {
    try {
      const { response } = await sendRcon(server.id, cmd);
      toast.success(response?.replace(/§./g, '').trim().slice(0, 200) || t('srvOverview.sent'));
    } catch (err) {
      toast.error(err.response?.data?.error || t('common.error'));
    }
  }

  const facts = [
    [t('srvOverview.version'), server.modpack_version],
    ['Minecraft', server.mc_version],
    [t('srvOverview.loader'), server.loader_type && server.loader_type !== 'vanilla' && loaderLabel(server.loader_type)],
    [t('srvOverview.ram'), formatRam(server.ram_mb)],
    [t('srvOverview.port'), server.port],
  ].filter(([, v]) => v);

  return (
    <div className="space-y-4">
      {busy && <InstallProgress server={server} canManage={canManage} />}
      {!busy && server.install_error && <InstallError server={server} canManage={canManage} />}

      {!busy && (
        <div className="rounded-xl border border-line overflow-hidden grid grid-cols-2 lg:grid-cols-4 gap-px bg-line [&>*]:bg-surface">
          <Tile label={t('console.players')} value={live?.players?.online ?? online.length} unit={`/ ${server.max_players}`} points={series('players')} />
          <Tile label="TPS" value={tps != null ? tps.toFixed(1) : '—'} points={series('tps')}
            tone={tps == null ? 'var(--fg-3)' : tps >= 18 ? undefined : tps >= 12 ? 'var(--warn)' : 'var(--danger)'} />
          <Tile label="CPU" value={live?.cpu != null ? live.cpu.toFixed(0) : '—'} unit={live?.cpu != null ? '%' : null} tone={live?.cpu == null ? 'var(--fg-3)' : undefined} points={series('cpu')} />
          <Tile label="RAM" value={live?.memUsed ? (live.memUsed / 1024).toFixed(1) : '—'} unit={live?.memUsed ? unitGB() : null} tone={live?.memUsed ? undefined : 'var(--fg-3)'} points={series('memUsed')} />
        </div>
      )}

      <div className="grid xl:grid-cols-[minmax(0,1.7fr)_minmax(0,1fr)] gap-4 items-start">
        <div className="space-y-4 min-w-0">
          <Card
            title={server.modpack_name || t('srvOverview.server')}
            action={canManage && isModpack(server) && ['running', 'stopped'].includes(server.status) && (
              <button className="btn-secondary !h-7 !px-2.5 !text-[12px]" onClick={onOpenUpdate}><ArrowUp size={13} /> {t('server.actions.update')}</button>
            )}
          >
            <dl className="grid grid-cols-2 sm:grid-cols-3 gap-x-4 gap-y-3.5">
              {facts.map(([label, value]) => (
                <div key={label} className="min-w-0">
                  <dt className="text-[12px] text-fg-3">{label}</dt>
                  <dd className="text-[13.5px] text-fg mt-0.5 truncate" title={String(value)}>{value}</dd>
                </div>
              ))}
            </dl>
          </Card>

          <PackCheck server={server} canManage={canManage} />

          {lines?.length > 0 && (
            <Card title={t('server.tabs.console')} action={<LinkButton onClick={() => onOpenTab('console')}>{t('srvOverview.open')}</LinkButton>}>
              <div className="well rounded-lg p-3 font-mono text-[11.5px] leading-[1.6] overflow-hidden">
                {lines.slice(-7).map((l, i) => <p key={i} className="truncate"><McText text={parseLine(l).message || l} /></p>)}
              </div>
            </Card>
          )}
        </div>

        <div className="space-y-4 min-w-0">
          {server.pregen_enabled && server.pregen_status !== 'done' && <Card title={t('pregen.title')}><PregenStatus server={server} compact /></Card>}
          <Card
            title={t('console.onlinePlayers')}
            action={hasPerm('players') && <LinkButton onClick={() => onOpenTab('players')}>{t('srvOverview.all')}</LinkButton>}
          >
            {online.length === 0 ? <p className="text-[13px] text-fg-3">{t('console.noPlayersOnline')}</p> : (
              <ul className="space-y-2">
                {online.slice(0, 12).map(p => (
                  <li key={p.username} className="flex items-center gap-2.5 text-[13px] text-fg min-w-0">
                    <PlayerHead name={p.username} /><span className="truncate">{p.username}</span>
                    {p.is_op ? <span className="text-[10px] text-warn font-mono ml-auto">OP</span> : null}
                  </li>
                ))}
                {online.length > 12 && <li className="text-[12.5px] text-fg-3">+{online.length - 12}</li>}
              </ul>
            )}
          </Card>
          {hasPerm('console') && !busy && <Card title={t('console.quickActions')}><QuickActions running={running} onRun={run} /></Card>}
        </div>
      </div>
    </div>
  );
}
