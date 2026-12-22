import React, { useState } from 'react';
import toast from 'react-hot-toast';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, ExternalLink, Play, RotateCcw, X, SkipForward } from 'lucide-react';
import { useI18n } from '../../../i18n';
import { reinstallServer } from '../../../services/api';
import { dismissInstallError } from '../../../services/features/pack-check';
import ConfirmDialog from '../../ui/ConfirmDialog';

/** Dernier échec d'installation ou de mise à jour : la raison, et comment repartir. */
export default function InstallError({ server, canManage }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const [confirmReset, setConfirmReset] = useState(false);
  const [confirmSkip, setConfirmSkip] = useState(false);
  const error = server.install_error;
  const failures = error?.failures || [];
  const canRetry = canManage && server.status === 'error' && error?.kind !== 'update';
  const refresh = () => qc.invalidateQueries({ queryKey: ['server', server.id] });

  const retry = useMutation({
    mutationFn: options => reinstallServer(server.id, options),
    onSuccess: () => { setConfirmReset(false); setConfirmSkip(false); refresh(); },
    onError: err => toast.error(err.response?.data?.error || t('common.error')),
  });
  const dismiss = useMutation({ mutationFn: () => dismissInstallError(server.id), onSuccess: refresh });

  return (
    <section className="rounded-xl border border-danger/30 bg-danger/[0.05] p-5 space-y-4" role="alert">
      <div className="flex items-start gap-3">
        <AlertTriangle size={17} className="text-danger shrink-0 mt-0.5" />
        <div className="min-w-0 flex-1">
          <h2 className="text-[15px] font-semibold text-fg">{t(error.kind === 'update' ? 'srvInstall.updateFailed' : 'srvInstall.installFailed')}</h2>
          <p className="text-[13px] text-fg-2 mt-1 break-words whitespace-pre-line">{failures.length ? t('srvInstall.missingFiles', { count: failures.length }) : error.message}</p>
        </div>
        {canManage && server.status !== 'error' && (
          <button className="icon-btn shrink-0" onClick={() => dismiss.mutate()} disabled={dismiss.isPending} aria-label={t('common.close')} title={t('common.close')}><X size={15} /></button>
        )}
      </div>

      {failures.length > 0 && (
        <div className="rounded-lg border border-line bg-surface">
          <ul className="divide-y divide-line max-h-60 overflow-y-auto">
            {failures.map(f => (
              <li key={f.name} className="flex items-center gap-3 px-3.5 py-2">
                <div className="min-w-0 flex-1">
                  <p className="text-[13px] text-fg truncate">{f.title || f.name}</p>
                  <p className="text-[11.5px] text-fg-3 truncate">{f.reason ? `${f.name} · ${f.reason}` : f.name}</p>
                </div>
                {f.url && (
                  <a className="btn-secondary !h-8 shrink-0" href={f.url} target="_blank" rel="noreferrer">
                    <ExternalLink size={13} /> <span className="hidden sm:inline">{t('srvInstall.openPage')}</span>
                  </a>
                )}
              </li>
            ))}
          </ul>
          <p className="px-3.5 py-2.5 border-t border-line text-[12px] text-fg-3">{t('srvInstall.manualHint')}</p>
        </div>
      )}

      {canRetry && (
        <div className="flex gap-2 flex-wrap">
          <button className="btn-primary" onClick={() => retry.mutate({ resume: true })} disabled={retry.isPending}>
            <Play size={13} fill="currentColor" /> {t('srvInstall.resume')}
          </button>
          {failures.length > 0 && (
            <button className="btn-secondary" onClick={() => setConfirmSkip(true)} disabled={retry.isPending}>
              <SkipForward size={14} /> {t('srvInstall.skip')}
            </button>
          )}
          <button className="btn-ghost" onClick={() => setConfirmReset(true)} disabled={retry.isPending}>
            <RotateCcw size={14} /> {t('srvInstall.reset')}
          </button>
        </div>
      )}

      <ConfirmDialog
        open={confirmReset} onClose={() => setConfirmReset(false)} onConfirm={() => retry.mutate({})} busy={retry.isPending}
        title={t('srvInstall.reset')} message={t('srvInstall.resetConfirm')} confirmLabel={t('srvInstall.reset')}
      />
      <ConfirmDialog
        open={confirmSkip} onClose={() => setConfirmSkip(false)} onConfirm={() => retry.mutate({ skipMissing: true })} busy={retry.isPending} tone="default"
        title={t('srvInstall.skip')} message={t('srvInstall.skipConfirm', { count: failures.length })} confirmLabel={t('srvInstall.skip')}
      />
    </section>
  );
}
