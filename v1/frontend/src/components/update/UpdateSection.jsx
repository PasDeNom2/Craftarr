import React from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { RefreshCw } from 'lucide-react';
import toast from 'react-hot-toast';
import { useI18n } from '../../i18n';
import { checkUpdate } from '../../services/features/update';
import { UPDATE_KEY, useUpdateDialog, useUpdateStatus } from '../../hooks/useUpdate';

/** Paramètres → version de Craftarr. */
export default function UpdateSection() {
  const { t } = useI18n();
  const qc = useQueryClient();
  const show = useUpdateDialog(s => s.show);
  const { data } = useUpdateStatus();
  const running = data?.job?.state === 'running';

  const check = useMutation({
    mutationFn: checkUpdate,
    onSuccess: (status) => {
      qc.setQueryData(UPDATE_KEY, status);
      if (status.checkFailed) toast.error(t('update.checkFailed'));
      else if (!status.available) toast.success(t('update.upToDate', { version: status.current }));
    },
    onError: err => toast.error(err.response?.data?.error || t('update.checkFailed')),
  });

  let detail = '…';
  if (running) detail = t('update.running');
  else if (data?.available) detail = t('update.availableVersion', { version: data.latest });
  else if (data?.checkFailed) detail = t('update.checkFailed');
  else if (data) detail = t('update.latest');

  return (
    <div className="card flex flex-wrap items-center justify-between gap-3 !py-3.5">
      <div className="min-w-0">
        <p className="text-[13.5px] font-medium text-fg">
          Craftarr <span className="font-mono text-[13px]">{data?.current || ''}</span>
        </p>
        <p className="text-[12.5px] text-fg-2 mt-0.5">{detail}</p>
      </div>
      <div className="flex items-center gap-2">
        {!running && (
          <button type="button" className="btn-secondary" disabled={check.isPending} onClick={() => check.mutate()}>
            <RefreshCw size={13} className={check.isPending ? 'animate-spin' : ''} />
            {t('update.check')}
          </button>
        )}
        {(running || data?.available) && (
          <button type="button" className="btn-primary" onClick={show}>
            {t(running ? 'update.follow' : 'update.start')}
          </button>
        )}
      </div>
    </div>
  );
}
