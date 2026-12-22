import React, { useEffect, useRef, useState } from 'react';
import clsx from 'clsx';
import toast from 'react-hot-toast';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ShieldCheck, ShieldAlert, ShieldQuestion, Loader2, Download, RefreshCw, ExternalLink, ChevronDown, Undo2, Package } from 'lucide-react';
import { useI18n } from '../../i18n';
import { getPackCheck, startPackCheck, repairPack } from '../../services/features/pack-check';
import { isInstalling, isModpack } from '../../utils/server';
import { formatBytes } from '../../utils/format';
import Segmented from '../ui/Segmented';
import { ProgressBar } from './overview/InstallProgress';

const ORDER = ['missing', 'corrupted', 'replaced', 'disabled', 'removed', 'client', 'ok'];
const RESTORABLE = new Set(['missing', 'corrupted', 'disabled', 'removed']);
const PAGE = 100;

function Thumb({ url }) {
  const [failed, setFailed] = useState(false);
  if (!url || failed) return <span className="w-7 h-7 rounded-md bg-surface-2 flex items-center justify-center shrink-0"><Package size={13} className="text-fg-3" /></span>;
  return <img src={url} alt="" loading="lazy" className="w-7 h-7 rounded-md object-cover shrink-0" onError={() => setFailed(true)} />;
}

function FileRow({ file, failure, canRepair, onRestore }) {
  const { t } = useI18n();
  return (
    <li className="flex items-center gap-3 px-4 py-2" style={{ contentVisibility: 'auto', containIntrinsicSize: 'auto 50px' }}>
      <Thumb url={file.thumbnailUrl} />
      <div className="min-w-0 flex-1">
        <p className="text-[13px] text-fg truncate">{file.title || file.name}</p>
        <p className="text-[11.5px] text-fg-3 truncate">
          {failure ? <span className="text-danger">{failure.error}</span>
            : file.replacedBy ? t('packCheck.replacedBy', { file: file.replacedBy })
              : [file.title ? file.name : file.path, file.reason, file.size && formatBytes(file.size)].filter(Boolean).join(' · ')}
        </p>
      </div>
      <div className="flex items-center gap-1 shrink-0">
        {canRepair && RESTORABLE.has(file.status) && (
          <button className="icon-btn" onClick={() => onRestore(file.path)} title={t('packCheck.restore')} aria-label={`${t('packCheck.restore')} : ${file.title || file.name}`}>
            {['disabled', 'removed'].includes(file.status) ? <Undo2 size={14} /> : <Download size={14} />}
          </button>
        )}
        {file.pageUrl && (
          <a className="icon-btn" href={file.pageUrl} target="_blank" rel="noreferrer" title={t('packCheck.page')} aria-label={`${t('packCheck.page')} : ${file.title || file.name}`}>
            <ExternalLink size={14} />
          </a>
        )}
      </div>
    </li>
  );
}

/** Contrôle du modpack : tout ce que le pack prévoit est-il installé ? Ce qui manque est téléchargé un par un. */
export default function PackCheck({ server, canManage = true, defaultOpen = false }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const key = ['pack-check', server.id];
  const [open, setOpen] = useState(defaultOpen);
  const [view, setView] = useState(null);
  const [limit, setLimit] = useState(PAGE);
  const installing = isInstalling(server);
  const enabled = isModpack(server) && !installing;

  const { data } = useQuery({
    queryKey: key,
    queryFn: () => getPackCheck(server.id),
    enabled,
    refetchInterval: q => (q.state.data?.job?.running ? 1000 : false),
  });
  const job = data?.job;
  const running = !!job?.running;

  // Fin d'une réparation : la liste des mods a changé
  const wasRunning = useRef(false);
  useEffect(() => {
    if (wasRunning.current && !running) qc.invalidateQueries({ queryKey: ['mods', server.id] });
    wasRunning.current = running;
  }, [running, qc, server.id]);

  const options = {
    onSuccess: next => qc.setQueryData(key, next),
    onError: err => toast.error(err.response?.data?.error || t('common.error')),
  };
  const check = useMutation({ mutationFn: () => startPackCheck(server.id), ...options });
  const repair = useMutation({ mutationFn: files => repairPack(server.id, files), ...options });

  if (!enabled || !data?.supported) return null;

  const { report, stale } = data;
  const s = report?.summary;
  const problems = s ? s.missing + s.corrupted : 0;
  const busy = running || check.isPending || repair.isPending;
  const canAct = canManage && !busy;
  const failures = new Map((job?.result?.failed || []).map(f => [f.path, f]));
  const views = s ? ORDER.filter(id => s[id] > 0) : [];
  const activeView = views.includes(view) ? view : views[0];
  const files = report?.files.filter(f => f.status === activeView) || [];
  const Icon = !report ? ShieldQuestion : problems ? ShieldAlert : ShieldCheck;

  const title = running
    ? t(job.kind === 'repair' ? 'packCheck.repairing' : 'packCheck.checking')
    : !report ? t('packCheck.never')
      : problems ? t('packCheck.problems', { count: problems }) : t('packCheck.complete');
  const subtitle = running
    ? job.current || t('packCheck.reading')
    : job?.error ? job.error
      : !report ? t('packCheck.neverHint')
        : [t('packCheck.present', { ok: s.expected - problems, total: s.expected }),
          stale ? t('packCheck.stale') : t('packCheck.checkedAt', { date: new Date(report.checkedAt).toLocaleString(lang, { dateStyle: 'short', timeStyle: 'short' }) })].join(' · ');

  return (
    <section className="card !p-0 overflow-hidden" aria-label={t('packCheck.title')}>
      <div className="p-4 flex items-center gap-3 flex-wrap">
        {running ? <Loader2 size={18} className="animate-spin text-fg-2 shrink-0" />
          : <Icon size={18} strokeWidth={1.75} className="shrink-0" style={{ color: !report ? 'var(--fg-3)' : problems ? 'var(--danger)' : 'var(--success)' }} />}
        <div className="min-w-[180px] flex-1">
          <p className="text-[14px] font-medium text-fg">{title}</p>
          <p className={clsx('text-[12.5px] mt-0.5 break-words', job?.error && !running ? 'text-danger' : 'text-fg-2')}>{subtitle}</p>
        </div>
        {canManage && (
          <div className="flex gap-2 flex-wrap">
            <button className={problems || report ? 'btn-secondary' : 'btn-primary'} onClick={() => check.mutate()} disabled={busy}>
              <RefreshCw size={14} strokeWidth={1.75} /> {t(report ? 'packCheck.again' : 'packCheck.start')}
            </button>
            {problems > 0 && (
              <button className="btn-primary" onClick={() => repair.mutate(undefined)} disabled={busy}>
                <Download size={14} strokeWidth={2} /> {t('packCheck.download', { count: problems })}
              </button>
            )}
          </div>
        )}
      </div>

      {running && job.total > 0 && (
        <div className="px-4 pb-4">
          <ProgressBar percent={Math.round(((job.done + (job.percent || 0) / 100 * (job.done < job.total ? 1 : 0)) / job.total) * 100)} label={title} />
          <p className="text-[12px] text-fg-3 tabular-nums mt-1.5">{job.done} / {job.total}</p>
        </div>
      )}

      {!running && job?.result && (
        <p className="px-4 pb-3 text-[12.5px] text-fg-2">
          {t('packCheck.result', { count: job.result.installed.length })}
          {job.result.restartRequired && ` ${t('packCheck.restart')}`}
          {job.result.failed.length > 0 && <span className="text-danger"> {t('packCheck.manual', { count: job.result.failed.length })}</span>}
        </p>
      )}

      {report && (
        <>
          <button
            type="button" onClick={() => setOpen(o => !o)} aria-expanded={open}
            className="w-full flex items-center justify-between px-4 h-10 border-t border-line text-[12.5px] text-fg-2 hover:text-fg row-hover"
          >
            {t(open ? 'packCheck.hide' : 'packCheck.show')}
            <ChevronDown size={14} className={clsx('transition-transform', open && 'rotate-180')} />
          </button>
          {open && (
            <div className="border-t border-line fade-in">
              <div className="p-3 overflow-x-auto">
                <Segmented size="sm" value={activeView} onChange={id => { setView(id); setLimit(PAGE); }}
                  items={views.map(id => ({ id, label: `${t(`packCheck.status.${id}`)} · ${s[id]}` }))} />
              </div>
              <p className="px-4 pb-2.5 text-[12px] text-fg-3">{t(`packCheck.help.${activeView}`)}</p>
              <ul className="divide-y divide-line border-t border-line max-h-[420px] overflow-y-auto">
                {files.slice(0, limit).map(f => (
                  <FileRow key={f.path} file={f} failure={failures.get(f.path)} canRepair={canAct} onRestore={path => repair.mutate([path])} />
                ))}
                {files.length > limit && (
                  <li className="p-3 text-center"><button className="btn-ghost !h-8" onClick={() => setLimit(l => l + PAGE)}>{t('catalogMore.load')}</button></li>
                )}
              </ul>
              {s.extra > 0 && <p className="px-4 py-2.5 border-t border-line text-[12px] text-fg-3 break-words">{t('packCheck.extra', { count: s.extra })} {report.extra.slice(0, 12).join(', ')}{s.extra > 12 && '…'}</p>}
            </div>
          )}
        </>
      )}
    </section>
  );
}
