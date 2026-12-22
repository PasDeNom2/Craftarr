import React, { useState } from 'react';
import { useMetricsStore } from '../../../store';
import { useI18n } from '../../../i18n';
import PregenStatus from '../PregenStatus';
import QuickActions from './QuickActions';
import { formatRam, unitGB } from '../../../utils/format';

export function PlayerHead({ name, size = 22 }) {
  const [failed, setFailed] = useState(false);
  if (failed) {
    return (
      <span className="rounded-[4px] bg-surface-2 text-fg-2 text-[10px] font-bold flex items-center justify-center shrink-0" style={{ width: size, height: size }}>
        {name[0]?.toUpperCase()}
      </span>
    );
  }
  return (
    <img
      src={`https://mc-heads.net/avatar/${encodeURIComponent(name)}/${size * 2}`}
      alt="" width={size} height={size}
      className="rounded-[4px] shrink-0" style={{ imageRendering: 'pixelated' }}
      onError={() => setFailed(true)}
    />
  );
}

function Stat({ label, value, unit, sub, tone }) {
  return (
    <div className="rounded-2xl px-3 py-2.5 bg-tint/[0.06] min-w-0">
      <p className="text-[10px] uppercase tracking-[0.08em] text-fg-3 font-medium truncate">{label}</p>
      <p className="mt-1 font-mono text-lg leading-none font-semibold truncate" style={{ color: tone || 'var(--fg)' }}>
        {value}{unit && <span className="text-[11px] text-fg-3 font-normal ml-1">{unit}</span>}
      </p>
      {sub && <p className="text-[10px] text-fg-3 mt-1 font-mono truncate">{sub}</p>}
    </div>
  );
}

function Section({ title, right, children }) {
  return (
    <section className="px-4 py-4 border-b border-tint/[0.06] last:border-b-0">
      <div className="flex items-center justify-between mb-3">
        <h3 className="eyebrow">{title}</h3>
        {right}
      </div>
      {children}
    </section>
  );
}

/** Panneau « en direct » à droite de la console : état, joueurs connectés, actions rapides. */
export default function LivePanel({ server, onlinePlayers, onRun, onPickPlayer }) {
  const { t } = useI18n();
  const metrics = useMetricsStore(s => s.metrics[server.id]);
  const running = server.status === 'running';

  const tps = metrics?.tps?.tps1;
  const tpsTone = tps == null ? 'var(--fg-3)' : tps >= 18 ? 'var(--success)' : tps >= 12 ? 'var(--warn)' : 'var(--danger)';
  // memUsed = tout le processus Java (jeu + JVM + natif), qui dépasse normalement la RAM allouée au jeu
  // (~+25 %) : on le compare donc à la mémoire de la machine, pas à ram_mb (barre rouge à tort sinon).
  const usedGb = metrics?.memUsed ? metrics.memUsed / 1024 : null;
  const limitGb = metrics?.memLimit ? metrics.memLimit / 1024 : null;
  const memPct = usedGb && limitGb ? Math.min(100, (usedGb / limitGb) * 100) : 0;
  const cpu = metrics?.cpu;

  return (
    <aside className="glass w-[290px] shrink-0 rounded-2xl overflow-y-auto hidden 2xl:block">
      <Section title={t('console.live')} right={running && <span className="status-block live text-success" />}>
        <div className="grid grid-cols-2 gap-2">
          <Stat label="TPS" value={tps != null ? tps.toFixed(1) : '—'} tone={tpsTone} />
          <Stat label={t('console.players')} value={metrics?.players?.online ?? onlinePlayers.length} unit={`/ ${server.max_players}`} />
          <Stat label="CPU" value={cpu != null ? cpu.toFixed(0) : '—'} unit="%" />
          <Stat label="RAM" value={usedGb != null ? usedGb.toFixed(1) : '—'} unit={limitGb ? `/ ${limitGb.toFixed(0)} ${unitGB()}` : unitGB()} />
        </div>
        <div className="mt-2 h-1 rounded-full bg-surface-2 overflow-hidden" title={t('console.ramHint')}>
          <div
            className="h-full rounded-full transition-all duration-500"
            style={{ width: `${memPct}%`, background: memPct > 90 ? 'var(--danger)' : memPct > 75 ? 'var(--warn)' : 'var(--fg)' }}
          />
        </div>
        <p className="mt-1.5 text-[10.5px] text-fg-3">{t('console.ramAlloc', { alloc: formatRam(server.ram_mb) })}</p>
      </Section>

      {server.pregen_enabled && server.pregen_status !== 'done' && (
        <Section title={t('pregen.title')}>
          <PregenStatus server={server} compact />
        </Section>
      )}

      <Section title={t('console.onlinePlayers')} right={<span className="text-[11px] font-mono text-fg-3">{onlinePlayers.length}</span>}>
        {onlinePlayers.length === 0 ? (
          <p className="text-xs text-fg-3">{t('console.noPlayersOnline')}</p>
        ) : (
          <ul className="space-y-0.5 -mx-1.5">
            {onlinePlayers.map(p => (
              <li key={p.username}>
                <button
                  className="w-full flex items-center gap-2.5 px-1.5 py-1.5 rounded-xl hover:bg-tint/[0.08] transition-all text-left group"
                  onClick={() => onPickPlayer(p.username)}
                  title={t('console.insertPlayer')}
                >
                  <PlayerHead name={p.username} />
                  <span className="text-[13px] text-fg truncate flex-1">{p.username}</span>
                  {p.is_op ? <span className="text-[10px] text-warn font-mono">OP</span> : null}
                </button>
              </li>
            ))}
          </ul>
        )}
      </Section>

      <Section title={t('console.quickActions')}>
        <QuickActions running={running} onRun={onRun} />
      </Section>
    </aside>
  );
}
