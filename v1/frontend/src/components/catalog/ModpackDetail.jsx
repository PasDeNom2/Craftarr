import React, { useState } from 'react';
import Modal from '../ui/Modal';
import SourceBadge from '../ui/SourceBadge';
import { useQuery } from '@tanstack/react-query';
import { getModpackDetail } from '../../services/api';
import { useI18n } from '../../i18n';
import ReactMarkdown from 'react-markdown';
import { Download, Gamepad2, ExternalLink, Rocket } from 'lucide-react';
import ModpackMods, { modpackModsQuery } from './ModpackMods';
import { formatCount } from '../../utils/format';

// Les sources personnalisées n'exposent pas le contenu de leurs packs
const HAS_MOD_LIST = new Set(['modrinth', 'curseforge']);

export default function ModpackDetail({ modpack, onClose, onDeploy }) {
  const { t } = useI18n();
  const [tab, setTab] = useState('overview');
  const [imgIdx, setImgIdx] = useState(0);

  const TABS = [
    { key: 'overview', label: t('modpack.tabOverview') },
    HAS_MOD_LIST.has(modpack?.source) && { key: 'mods', label: t('modpack.tabMods') },
  ].filter(Boolean);

  const { data: detail, isLoading } = useQuery({
    queryKey: ['modpack', modpack?.source, modpack?.id],
    queryFn: () => getModpackDetail(modpack.source, modpack.id),
    enabled: !!modpack,
  });

  // Chargé dès l'ouverture : la liste est prête quand on clique sur l'onglet
  const { data: modsData } = useQuery({ ...modpackModsQuery(modpack || {}), enabled: !!modpack && HAS_MOD_LIST.has(modpack.source) });
  const modCount = modsData?.mods.filter(m => (m.kind || 'mod') === 'mod').length || 0;

  const screenshots = detail?.screenshots || modpack?.screenshots || [];

  if (!modpack) return null;

  return (
    <Modal open={!!modpack} onClose={onClose} title={detail?.name || modpack.name} size="xl">
      <div className="flex flex-col" style={{ height: 'min(80vh, 720px)' }}>

        {/* Header sticky */}
        <div className="px-6 pt-5 pb-0 shrink-0">
          {/* Modpack info */}
          {isLoading ? (
            <div className="flex items-center gap-3 mb-4">
              <div className="skeleton w-14 h-14 rounded-xl" />
              <div className="space-y-2 flex-1">
                <div className="skeleton h-4 w-48 rounded" />
                <div className="skeleton h-3 w-72 rounded" />
              </div>
            </div>
          ) : (
            <div className="flex flex-wrap sm:flex-nowrap gap-4 mb-4">
              {(detail?.thumbnailUrl || modpack.thumbnailUrl) && (
                <img
                  src={detail?.thumbnailUrl || modpack.thumbnailUrl}
                  alt={detail?.name || modpack.name}
                  className="w-14 h-14 rounded-xl object-cover shrink-0"
                  style={{ background: 'var(--surface-2)' }}
                />
              )}
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2 flex-wrap mb-1">
                  <h2 className="text-base font-semibold text-fg truncate">{detail?.name || modpack.name}</h2>
                  <SourceBadge source={modpack.source} sourceName={modpack._sourceName} />
                </div>
                <p className="text-sm text-fg-2 line-clamp-2">{detail?.summary || modpack.summary}</p>
                {detail?.authors?.length > 0 && (
                  <p className="text-xs text-fg-3 mt-0.5 line-clamp-2" title={detail.authors.join(', ')}>{t('modpack.by')} {detail.authors.join(', ')}</p>
                )}
                <div className="flex gap-4 text-xs text-fg-3 mt-1 flex-wrap">
                  {(detail?.mcVersions || modpack.mcVersions)?.length > 0 && (
                    <span className="flex items-center gap-1">
                      <Gamepad2 size={11} strokeWidth={1.5} />
                      {(detail?.mcVersions || modpack.mcVersions).slice(0, 3).join(', ')}
                    </span>
                  )}
                  {(detail?.downloadCount || modpack.downloadCount) > 0 && (
                    <span className="flex items-center gap-1">
                      <Download size={11} strokeWidth={1.5} />
                      {formatCount(detail?.downloadCount || modpack.downloadCount)} {t('modpack.downloads')}
                    </span>
                  )}
                </div>
              </div>

              {/* Actions */}
              <div className="flex items-start gap-2 shrink-0 w-full sm:w-auto">
                {detail?.websiteUrl && (
                  <a
                    href={detail.websiteUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="btn-secondary gap-1.5 text-xs py-1.5 px-2.5"
                  >
                    <ExternalLink size={12} strokeWidth={1.5} />
                    {t('modpack.officialSite')}
                  </a>
                )}
                <button
                  className="btn-primary gap-1.5 text-xs py-1.5 px-2.5"
                  onClick={() => { onClose(); onDeploy(modpack); }}
                >
                  <Rocket size={12} strokeWidth={1.5} />
                  {t('modpack.deploy')}
                </button>
              </div>
            </div>
          )}

          {/* Tabs */}
          <div className="flex gap-0" style={{ borderBottom: '1px solid rgba(var(--tint-rgb),0.06)' }}>
            {TABS.map(tb => (
              <button
                key={tb.key}
                onClick={() => setTab(tb.key)}
                className="relative px-4 py-2 text-xs font-medium transition-colors duration-150"
                style={{ color: tab === tb.key ? 'var(--accent)' : 'var(--fg-2)' }}
              >
                {tb.label}
                {tb.key === 'mods' && modCount > 0 && (
                  <span
                    className="ml-1.5 text-[10px] px-1.5 py-0.5 rounded-md"
                    style={{ background: 'rgba(var(--accent-rgb),0.1)', color: 'var(--accent)' }}
                  >
                    {modCount}
                  </span>
                )}
                {tab === tb.key && (
                  <span
                    className="absolute bottom-0 left-0 right-0 h-0.5 rounded-t-full"
                    style={{ background: 'var(--accent)' }}
                  />
                )}
              </button>
            ))}
          </div>
        </div>

        {/* Scrollable content */}
        <div className="flex-1 overflow-y-auto px-6 py-5">

          {/* ── OVERVIEW TAB ── */}
          {tab === 'overview' && (
            <div className="space-y-5">
              {/* Screenshots */}
              {screenshots.length > 0 && (
                <div className="space-y-2">
                  <img
                    src={screenshots[imgIdx]}
                    alt="screenshot"
                    className="w-full rounded-xl object-cover"
                    style={{ maxHeight: '220px' }}
                  />
                  {screenshots.length > 1 && (
                    <div className="flex gap-2 overflow-x-auto pb-1">
                      {screenshots.map((s, i) => (
                        <img
                          key={i} src={s} alt=""
                          onClick={() => setImgIdx(i)}
                          className="w-14 h-14 rounded-lg object-cover cursor-pointer shrink-0 transition-opacity"
                          style={{
                            border: `2px solid ${i === imgIdx ? 'rgba(var(--tint-rgb),0.4)' : 'transparent'}`,
                            opacity: i === imgIdx ? 1 : 0.5,
                          }}
                        />
                      ))}
                    </div>
                  )}
                </div>
              )}

              {/* Description */}
              {isLoading ? (
                <div className="space-y-2">
                  {[...Array(6)].map((_, i) => (
                    <div key={i} className="skeleton h-3 rounded" style={{ width: `${60 + (i * 7) % 35}%` }} />
                  ))}
                </div>
              ) : detail?.description ? (
                detail.descriptionIsHtml ? (
                  <div
                    className="cf-description text-sm text-fg-2 leading-relaxed"
                    dangerouslySetInnerHTML={{ __html: detail.description }}
                  />
                ) : (
                  <div className="text-sm text-fg-2 leading-relaxed prose-sm prose-invert max-w-none">
                    <ReactMarkdown>{detail.description}</ReactMarkdown>
                  </div>
                )
              ) : (
                <p className="text-sm text-fg-3 italic">{t('modpack.noDescription')}</p>
              )}
            </div>
          )}

          {tab === 'mods' && <ModpackMods modpack={modpack} />}
        </div>
      </div>
    </Modal>
  );
}
