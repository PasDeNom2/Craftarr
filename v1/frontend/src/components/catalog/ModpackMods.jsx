import React, { useDeferredValue, useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { AlertCircle, Download, ExternalLink, Package, Search, X } from 'lucide-react';
import { getModpackMods, getModpackVersions } from '../../services/api';
import { useI18n } from '../../i18n';
import { formatCount } from '../../utils/format';
import Segmented from '../ui/Segmented';

/** Contenu d'un modpack ; partagé avec le compteur de l'onglet (même clé, un seul appel). */
export const modpackModsQuery = (modpack, version = '') => ({
  queryKey: ['modpack-mods', modpack.source, modpack.id, version],
  queryFn: () => getModpackMods(modpack.source, modpack.id, version),
  staleTime: 30 * 60_000,
  retry: false,
});

const KINDS = ['mod', 'resourcepack', 'shader', 'datapack'];
const versionLabel = v => v.displayName || v.versionNumber || v.name || v.fileName || v.id;

export default function ModpackMods({ modpack }) {
  const { t } = useI18n();
  const [version, setVersion] = useState('');
  const [search, setSearch] = useState('');
  const [kind, setKind] = useState('mod');
  const [sort, setSort] = useState('name');
  const query = useDeferredValue(search).trim().toLowerCase();

  const { data, isLoading, error, refetch, isFetching } = useQuery(modpackModsQuery(modpack, version));
  const { data: versions = [] } = useQuery({
    queryKey: ['modpack-versions', modpack.source, modpack.id],
    queryFn: () => getModpackVersions(modpack.source, modpack.id),
    staleTime: 5 * 60_000,
    select: list => list.filter(v => !v.isServerPack),
  });

  const all = useMemo(() => data?.mods || [], [data]);
  const kinds = KINDS.map(id => ({ id, count: all.filter(m => (m.kind || 'mod') === id).length })).filter(k => k.count);
  // Un pack sans mod (rare) ouvre directement sur ce qu'il contient
  const activeKind = kinds.some(k => k.id === kind) ? kind : kinds[0]?.id;

  const shown = useMemo(() => {
    const list = all.filter(m => (m.kind || 'mod') === activeKind
      && (!query || `${m.name} ${m.summary}`.toLowerCase().includes(query)));
    return sort === 'downloads' ? list.sort((a, b) => b.downloadCount - a.downloadCount) : list;
  }, [all, activeKind, query, sort]);

  return (
    <div className="space-y-3">
      <div className="flex gap-2 flex-wrap">
        <div className="relative flex-1 min-w-[200px]">
          <Search size={14} strokeWidth={1.75} className="absolute left-3 top-1/2 -translate-y-1/2 text-fg-3 pointer-events-none" />
          <input className="input px-9" placeholder={t('modpack.searchMod')} aria-label={t('modpack.searchMod')} value={search} onChange={e => setSearch(e.target.value)} />
          {search && (
            <button type="button" onClick={() => setSearch('')} aria-label={t('catalog.clear')} className="icon-btn absolute right-1 top-1/2 -translate-y-1/2">
              <X size={13} strokeWidth={2} />
            </button>
          )}
        </div>
        {versions.length > 1 && (
          <select className="input !w-auto max-w-[240px]" aria-label={t('modList.version')} value={version} onChange={e => setVersion(e.target.value)}>
            <option value="">{t('modList.latest')}</option>
            {versions.map(v => <option key={v.id} value={v.id}>{versionLabel(v)}</option>)}
          </select>
        )}
        <select className="input !w-auto" aria-label={t('modList.sort')} value={sort} onChange={e => setSort(e.target.value)}>
          <option value="name">{t('modList.sortName')}</option>
          <option value="downloads">{t('modList.sortDownloads')}</option>
        </select>
      </div>

      {isLoading ? (
        <div className="space-y-2" role="status" aria-label={t('modpack.modsLoading')}>
          {Array.from({ length: 8 }).map((_, i) => <div key={i} className="skeleton h-14" />)}
        </div>
      ) : error ? (
        <div className="flex flex-col items-center py-12 gap-2 text-center">
          <AlertCircle size={22} strokeWidth={1.5} className="text-danger" />
          <p className="text-[14px] text-fg font-medium">{t('modpack.modsError')}</p>
          <p className="text-[13px] text-fg-2 max-w-md">{error.response?.data?.error || t('common.error')}</p>
          <button className="btn-secondary mt-2" onClick={() => refetch()} disabled={isFetching}>{t('catalog.retry')}</button>
        </div>
      ) : (
        <>
          <div className="flex items-center gap-3 flex-wrap min-h-[30px]">
            {kinds.length > 1 && (
              <Segmented
                size="sm" value={activeKind} onChange={setKind}
                items={kinds.map(k => ({ id: k.id, label: `${t(`modList.kinds.${k.id}`)} · ${k.count}` }))}
              />
            )}
            <p className="text-[12.5px] text-fg-3 ml-auto">
              {query
                ? t('modList.results', { count: shown.length })
                : t('modList.contentOf', { version: data.version || '—' })}
            </p>
          </div>

          {shown.length === 0 ? (
            <div className="flex flex-col items-center py-12 gap-2 text-center">
              <Package size={22} strokeWidth={1.5} className="text-fg-3" />
              <p className="text-[13px] text-fg-2">{query ? t('modpack.modsNoMatch', { search }) : t('modpack.modsEmpty')}</p>
            </div>
          ) : (
            <ul className="rounded-xl border border-line divide-y divide-line overflow-hidden">
              {shown.map(mod => <ModRow key={mod.id} mod={mod} t={t} />)}
            </ul>
          )}
        </>
      )}
    </div>
  );
}

function ModRow({ mod, t }) {
  const [failed, setFailed] = useState(false);
  return (
    // content-visibility : les lignes hors écran ne sont pas dessinées (packs de 400 mods et plus)
    <li className="flex items-center gap-3 px-3 h-14 row-hover" style={{ contentVisibility: 'auto', containIntrinsicSize: 'auto 56px' }}>
      {mod.thumbnailUrl && !failed ? (
        <img src={mod.thumbnailUrl} alt="" loading="lazy" decoding="async" width={36} height={36}
          className="w-9 h-9 rounded-lg object-cover shrink-0 bg-surface-2" onError={() => setFailed(true)} />
      ) : (
        <div className="w-9 h-9 rounded-lg shrink-0 flex items-center justify-center text-[13px] font-semibold text-fg-3 bg-surface-2 border border-line">
          {mod.name[0]?.toUpperCase()}
        </div>
      )}
      <div className="min-w-0 flex-1">
        <p className="text-[13.5px] font-medium text-fg flex items-center gap-2 min-w-0">
          <span className="truncate">{mod.name}</span>
          {mod.clientOnly && (
            <span className="text-[10.5px] font-normal px-1.5 rounded border border-line-strong text-fg-3 shrink-0" title={t('modList.clientOnlyHint')}>
              {t('modList.clientOnly')}
            </span>
          )}
        </p>
        {mod.summary && <p className="text-[12px] text-fg-3 truncate">{mod.summary}</p>}
      </div>
      {mod.downloadCount > 0 && (
        <span className="hidden sm:flex text-[12px] text-fg-3 items-center gap-1 shrink-0 tabular-nums">
          <Download size={11} strokeWidth={1.75} /> {formatCount(mod.downloadCount)}
        </span>
      )}
      {mod.websiteUrl && (
        <a href={mod.websiteUrl} target="_blank" rel="noopener noreferrer" className="icon-btn shrink-0"
          title={t('modpack.openPage')} aria-label={`${t('modpack.openPage')} : ${mod.name}`}>
          <ExternalLink size={13} strokeWidth={1.75} />
        </a>
      )}
    </li>
  );
}
