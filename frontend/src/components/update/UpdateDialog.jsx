import React, { useEffect, useRef } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { ArrowRight, Check, CircleArrowUp, Loader2, TriangleAlert } from 'lucide-react';
import clsx from 'clsx';
import toast from 'react-hot-toast';
import Modal from '../ui/Modal';
import { useI18n } from '../../i18n';
import { startUpdate } from '../../services/features/update';
import { UPDATE_KEY, useUpdateDialog, useUpdateStatus } from '../../hooks/useUpdate';

const STEPS = ['prepare', 'download', 'build', 'restart'];
const KNOWN_ERRORS = ['local_changes', 'diverged', 'custom_compose', 'download', 'build', 'start', 'helper', 'interrupted'];
const UPDATED_KEY = 'craftarr_updated_to';

function Log({ lines }) {
  const { t } = useI18n();
  const box = useRef(null);
  // La fin du journal d'abord : c'est là que se trouvent l'étape en cours ou l'erreur
  const toEnd = () => { if (box.current) box.current.scrollTop = box.current.scrollHeight; };
  useEffect(toEnd, [lines]);
  if (!lines?.length) return null;
  return (
    <details className="text-[12.5px]" onToggle={toEnd}>
      <summary className="cursor-pointer text-fg-2 hover:text-fg w-fit">{t('update.showLog')}</summary>
      <pre ref={box} className="mt-2 max-h-52 overflow-auto rounded-lg border border-line bg-bg p-3 font-mono text-[11px] leading-relaxed text-fg-2 whitespace-pre-wrap break-words">
        {lines.join('\n')}
      </pre>
    </details>
  );
}

function Versions({ from, to }) {
  return (
    <p className="flex items-center gap-2.5 font-mono text-[15px]">
      <span className="text-fg-3">{from}</span>
      <ArrowRight size={14} className="text-fg-3 shrink-0" aria-hidden="true" />
      <span className="text-fg font-semibold">{to}</span>
    </p>
  );
}

function Progress({ job, reconnecting }) {
  const { t } = useI18n();
  const current = job.state === 'done' ? STEPS.length : STEPS.indexOf(job.step);
  return (
    <ol className="space-y-2.5" aria-live="polite">
      {STEPS.map((step, i) => {
        const active = i === current;
        return (
          <li key={step} aria-current={active ? 'step' : undefined} className={clsx('flex items-center gap-2.5 text-[13.5px]', i > current ? 'text-fg-3' : 'text-fg')}>
            <span className="w-4 h-4 flex items-center justify-center shrink-0">
              {i < current && <Check size={15} style={{ color: 'var(--success)' }} />}
              {active && <Loader2 size={15} className="animate-spin" />}
              {i > current && <span className="w-1.5 h-1.5 rounded-full bg-line-strong" />}
            </span>
            {t(`update.steps.${step}`)}
            {active && step === 'restart' && reconnecting && <span className="text-fg-3 text-[12.5px]">{t('update.reconnecting')}</span>}
          </li>
        );
      })}
    </ol>
  );
}

export default function UpdateDialog() {
  const { t } = useI18n();
  const qc = useQueryClient();
  const { open, hide } = useUpdateDialog();
  const { data, isError } = useUpdateStatus();
  const job = data?.job;
  const running = job?.state === 'running';
  const watched = useRef(false); // vue en cours depuis cette page : la fin recharge l'interface

  const start = useMutation({
    mutationFn: startUpdate,
    onSuccess: (newJob) => {
      qc.setQueryData(UPDATE_KEY, old => ({ ...old, job: newJob }));
      qc.invalidateQueries({ queryKey: UPDATE_KEY });
    },
    onError: err => toast.error(err.response?.data?.error || t('update.startError')),
  });

  // Après le rechargement : confirmation
  useEffect(() => {
    const version = sessionStorage.getItem(UPDATED_KEY);
    if (!version) return;
    sessionStorage.removeItem(UPDATED_KEY);
    toast.success(t('update.updatedTo', { version }), { duration: 6000 });
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // La nouvelle version répond : la page chargée est encore l'ancienne interface
  useEffect(() => {
    if (running) watched.current = true;
    if (job?.state !== 'done' || !watched.current) return undefined;
    sessionStorage.setItem(UPDATED_KEY, job.to);
    const timer = setTimeout(() => window.location.reload(), 1500);
    return () => clearTimeout(timer);
  }, [running, job?.state, job?.to]);

  if (!open || !data) return null;

  const finished = job?.state === 'done' && watched.current;
  const failed = job?.state === 'failed' && job.to === data.latest;
  const canStart = data.available && !data.unsupported;

  let body;
  if (running || finished) {
    body = (
      <>
        <Versions from={job.from} to={job.to} />
        <Progress job={job} reconnecting={isError} />
        <p className="text-[12.5px] text-fg-2">{finished ? t('update.reloading') : t('update.runningHint')}</p>
        <Log lines={job.log} />
      </>
    );
  } else {
    body = (
      <>
        {data.available
          ? <Versions from={data.current} to={data.latest} />
          : <p className="text-[13.5px] text-fg">{t('update.upToDate', { version: data.current })}</p>}

        {failed && data.available && (
          <div role="alert" className="rounded-lg border p-3 space-y-2 text-[13px]" style={{ borderColor: 'rgba(var(--danger-rgb), 0.35)', background: 'rgba(var(--danger-rgb), 0.06)' }}>
            <p className="flex items-start gap-2 text-fg">
              <TriangleAlert size={15} className="shrink-0 mt-0.5" style={{ color: 'var(--danger)' }} />
              <span>
                {t(`update.errors.${KNOWN_ERRORS.includes(job.code) ? job.code : 'other'}`)}{' '}
                {t(job.rolledBack ? 'update.rolledBack' : 'update.notRolledBack', { version: job.from })}
              </span>
            </p>
            <Log lines={job.log} />
          </div>
        )}

        {data.available && data.notes && (
          <div>
            <p className="label">{t('update.notes')}</p>
            <div className="max-h-64 overflow-y-auto rounded-lg border border-line bg-bg p-3 text-[13px] leading-relaxed text-fg-2 whitespace-pre-wrap break-words">
              {data.notes}
            </div>
          </div>
        )}

        {data.available && (data.unsupported ? (
          <div className="text-[13px] text-fg-2 space-y-1.5">
            <p>{t('update.unsupported')}</p>
            <code className="block rounded-lg border border-line bg-bg px-3 py-2 font-mono text-[12px] text-fg">git pull && ./setup.sh</code>
          </div>
        ) : (
          <p className="text-[12.5px] text-fg-2">{t('update.whatHappens')}</p>
        ))}
      </>
    );
  }

  return (
    <Modal open onClose={hide} title={t('update.title')} icon={CircleArrowUp}>
      <div className="p-5 space-y-4">
        {body}
        <div className="flex justify-end gap-2 pt-1">
          <button type="button" className="btn-secondary" onClick={hide}>
            {t(running ? 'update.hide' : 'common.close')}
          </button>
          {!running && !finished && canStart && (
            <button type="button" className="btn-primary" disabled={start.isPending} onClick={() => start.mutate()}>
              {start.isPending && <Loader2 size={14} className="animate-spin" />}
              {t(failed ? 'update.retry' : 'update.start')}
            </button>
          )}
        </div>
      </div>
    </Modal>
  );
}
