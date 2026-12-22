import React from 'react';
import { Link } from 'react-router-dom';
import { AlertTriangle, SearchX } from 'lucide-react';
import { useI18n } from '../../i18n';

const NEEDS_KEY = new Set(['no_key', 'bad_key']);

function Reasons({ failing }) {
  const { t } = useI18n();
  return failing.map(s => <p key={s.id} className="text-[13px] text-fg-2">{t(`catalogState.${s.status}`, { source: s.name })}</p>);
}

function Actions({ failing, onRetry }) {
  const { t } = useI18n();
  return (
    <>
      {failing.some(s => NEEDS_KEY.has(s.status)) && <Link to="/settings" className="btn-secondary !h-8">{t('catalogState.openSettings')}</Link>}
      {failing.some(s => !NEEDS_KEY.has(s.status)) && <button className="btn-secondary !h-8" onClick={() => onRetry()}>{t('catalog.retry')}</button>}
    </>
  );
}

/** Une source n'a pas répondu, mais d'autres ont des résultats. */
export function SourceNotice({ failing, onRetry }) {
  if (!failing.length) return null;
  return (
    <div className="rounded-xl border border-warn/30 bg-warn/[0.06] px-4 py-3 mb-5 flex items-center gap-3 flex-wrap" role="status">
      <AlertTriangle size={15} className="text-warn shrink-0" />
      <div className="flex-1 min-w-[200px]"><Reasons failing={failing} /></div>
      <Actions failing={failing} onRetry={onRetry} />
    </div>
  );
}

/** Aucun modpack : pourquoi, et quoi faire. */
export function NoResults({ query, filterCount, failing, onClearFilters, onClearSearch, onRetry }) {
  const { t } = useI18n();
  const Icon = failing.length ? AlertTriangle : SearchX;
  return (
    <div className="card flex flex-col items-center py-14 px-6 gap-2 text-center" role="status">
      <Icon size={22} strokeWidth={1.5} className={failing.length ? 'text-warn mb-1' : 'text-fg-3 mb-1'} />
      <p className="font-medium text-fg text-[14px] break-words max-w-full">
        {query ? t('catalogState.noneFor', { query }) : t(failing.length ? 'catalogState.sourcesDown' : 'catalog.noResults')}
      </p>
      <Reasons failing={failing} />
      {!failing.length && <p className="text-[13px] text-fg-2 max-w-md">{t(filterCount ? 'catalogState.filtersHint' : 'catalogState.searchHint')}</p>}
      <div className="flex flex-wrap justify-center gap-2 mt-3">
        <Actions failing={failing} onRetry={onRetry} />
        {filterCount > 0 && <button className="btn-secondary !h-8" onClick={onClearFilters}>{t('catalogState.clearFilters', { count: filterCount })}</button>}
        {query && <button className="btn-ghost !h-8" onClick={onClearSearch}>{t('catalogState.clearSearch')}</button>}
      </div>
    </div>
  );
}
