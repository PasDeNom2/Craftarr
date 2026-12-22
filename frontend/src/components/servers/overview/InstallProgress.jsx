import React, { useState } from 'react';
import clsx from 'clsx';
import toast from 'react-hot-toast';
import { useQueryClient } from '@tanstack/react-query';
import { Check, Loader2, AlertTriangle, FileDown } from 'lucide-react';
import { useI18n } from '../../../i18n';
import { confirmClientPack, cancelInstall } from '../../../services/api';
import { formatBytes } from '../../../utils/format';

const PHASES = ['prepare', 'pack', 'mods', 'java', 'start'];

export function ProgressBar({ percent = 0, label }) {
  return (
    <div
      className="h-1.5 rounded-full bg-tint/[0.08] overflow-hidden"
      role="progressbar" aria-label={label} aria-valuenow={percent} aria-valuemin={0} aria-valuemax={100}
    >
      <div className="h-full rounded-full bg-fg transition-[width] duration-500 ease-out" style={{ width: `${percent}%` }} />
    </div>
  );
}

/** Version courte : tableau de bord. */
export function InstallProgressLine({ server }) {
  const { t } = useI18n();
  const { percent = 0, message, question } = server.install || {};
  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between gap-3 text-[12px]">
        <span className={clsx('truncate', question ? 'text-warn font-medium' : 'text-fg-2')}>
          {question ? t('srvInstall.waiting') : message || t('srvInstall.starting')}
        </span>
        <span className="text-fg tabular-nums shrink-0">{percent} %</span>
      </div>
      <ProgressBar percent={percent} label={server.name} />
    </div>
  );
}

/** Le pack n'a pas de server pack : l'installation attend une réponse. */
function ClientPackQuestion({ server }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const [pending, setPending] = useState(false);

  async function answer(action) {
    setPending(true);
    try {
      await action(server.id);
      qc.setQueryData(['server', server.id], old => (old?.install ? { ...old, install: { ...old.install, question: null } } : old));
    } catch (err) {
      toast.error(err.response?.data?.error || t('common.error'));
    } finally {
      setPending(false);
    }
  }

  return (
    <div className="rounded-lg border border-warn/30 bg-warn/[0.06] p-4 flex items-start gap-3 flex-wrap">
      <AlertTriangle size={16} className="text-warn shrink-0 mt-0.5" />
      <div className="flex-1 min-w-[220px]">
        <p className="text-[13.5px] font-medium text-fg">{t('console.noServerPack')}</p>
        <p className="text-[12.5px] text-fg-2 mt-0.5">{t('console.noServerPackDesc')}</p>
      </div>
      <div className="flex gap-2">
        <button className="btn-secondary" disabled={pending} onClick={() => answer(cancelInstall)}>{t('common.cancel')}</button>
        <button className="btn-primary" disabled={pending} onClick={() => answer(confirmClientPack)}>{t('console.useClientPack')}</button>
      </div>
    </div>
  );
}

/** Installation ou mise à jour en cours : étapes, avancement réel, fichiers et avertissements. */
export default function InstallProgress({ server, canManage }) {
  const { t } = useI18n();
  const { phase = 'prepare', percent = 0, message, detail, warnings = [], question } = server.install || {};
  const current = PHASES.indexOf(phase);

  const facts = detail && [
    detail.total ? t('srvInstall.files', { done: detail.done, total: detail.total }) : null,
    detail.bytes ? (detail.totalBytes ? `${formatBytes(detail.bytes)} / ${formatBytes(detail.totalBytes)}` : formatBytes(detail.bytes)) : null,
    detail.speed ? `${formatBytes(detail.speed)}/s` : null,
  ].filter(Boolean);

  return (
    <section className="card space-y-5" aria-live="polite">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <h2 className="text-[15px] font-semibold text-fg">
            {t(server.status === 'updating' ? 'srvInstall.updating' : 'srvInstall.installing', { name: server.modpack_name || server.name })}
          </h2>
          <p className="text-[13px] text-fg-2 mt-1 break-words">{message || t('srvInstall.starting')}</p>
        </div>
        <p className="text-[24px] font-semibold text-fg tabular-nums leading-none shrink-0">{percent}<span className="text-[14px] text-fg-3 ml-0.5">%</span></p>
      </div>

      <div>
        <ProgressBar percent={percent} label={t('srvInstall.progress')} />
        {!!facts?.length && (
          <p className="flex flex-wrap gap-x-4 gap-y-1 mt-2 text-[12.5px] text-fg-2 tabular-nums">
            {facts.map(f => <span key={f}>{f}</span>)}
            {detail.failed > 0 && <span className="text-danger">{t('srvInstall.failed', { count: detail.failed })}</span>}
          </p>
        )}
      </div>

      {question && canManage && <ClientPackQuestion server={server} />}

      <ol className="grid grid-cols-2 sm:grid-cols-3 xl:grid-cols-5 gap-x-3 gap-y-2.5">
        {PHASES.map((id, i) => {
          const done = i < current;
          const active = i === current;
          return (
            <li key={id} className={clsx('flex items-center gap-2 text-[12.5px] min-w-0', active ? 'text-fg font-medium' : done ? 'text-fg-2' : 'text-fg-3')} aria-current={active ? 'step' : undefined}>
              <span className={clsx('w-5 h-5 rounded-full border flex items-center justify-center shrink-0', done ? 'bg-fg border-fg text-inverse' : 'border-line-strong')}>
                {done ? <Check size={11} strokeWidth={3} /> : active ? <Loader2 size={11} strokeWidth={2.5} className="animate-spin" /> : <span className="text-[10px]">{i + 1}</span>}
              </span>
              <span className="truncate">{t(`srvInstall.phase.${id}`)}</span>
            </li>
          );
        })}
      </ol>

      {!!detail?.current?.length && (
        <div className="border-t border-line pt-4">
          <p className="eyebrow mb-2">{t('srvInstall.current')}</p>
          {/* Hauteur fixe : la page ne saute pas à chaque fichier terminé */}
          <ul className="grid sm:grid-cols-2 gap-x-6 gap-y-1 sm:h-[66px] overflow-hidden content-start">
            {detail.current.map(name => (
              <li key={name} className="flex items-center gap-2 text-[12px] font-mono text-fg-2 min-w-0">
                <FileDown size={12} className="text-fg-3 shrink-0" /><span className="truncate">{name}</span>
              </li>
            ))}
          </ul>
        </div>
      )}

      {warnings.length > 0 && (
        <ul className="border-t border-line pt-4 space-y-1.5">
          {warnings.map(w => (
            <li key={w} className="flex items-start gap-2 text-[12.5px] text-fg-2">
              <AlertTriangle size={13} className="text-warn shrink-0 mt-0.5" /><span className="break-words min-w-0">{w}</span>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
