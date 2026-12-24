import React from 'react';
import clsx from 'clsx';
import { useI18n } from '../../../i18n';
import { isPluginLoader } from '../../../utils/loaders';

// Regroupement du menu ; un onglet d'extension non listé rejoint « Gérer »
const GROUPS = [
  { id: 'live', tabs: ['overview', 'console', 'metrics'] },
  { id: 'community', tabs: ['players', 'whitelist'] },
  { id: 'manage', tabs: null },
];
const GROUPED = new Set(GROUPS.flatMap(g => g.tabs || []));

/** Menu du serveur sur grand écran (les petits écrans gardent les onglets de l'en-tête). */
export default function ServerNav({ server, tabs, activeTab, onTabChange }) {
  const { t } = useI18n();
  return (
    <nav className="hidden xl:block w-[208px] shrink-0 border-r border-line overflow-y-auto px-3 py-5 space-y-5" aria-label={server.name}>
      {GROUPS.map(group => {
        const items = tabs.filter(tb => (group.tabs ? group.tabs.includes(tb.id) : !GROUPED.has(tb.id)));
        if (!items.length) return null;
        return (
          <div key={group.id}>
            <p className="eyebrow px-2.5 mb-1.5">{t(`srvOverview.nav.${group.id}`)}</p>
            <div className="space-y-0.5">
              {items.map(({ id, Icon, labelKey }) => (
                <button
                  key={id} type="button" onClick={() => onTabChange(id)}
                  aria-current={activeTab === id ? 'page' : undefined}
                  className={clsx(
                    'w-full flex items-center gap-2.5 h-8 px-2.5 rounded-md text-[13px] text-left transition-colors',
                    activeTab === id ? 'bg-surface-2 text-fg font-medium' : 'text-fg-2 hover:text-fg hover:bg-tint/[0.04]',
                  )}
                >
                  {Icon && <Icon size={15} strokeWidth={1.75} className="shrink-0" />}
                  <span className="truncate">{t(id === 'mods' && isPluginLoader(server.loader_type) ? 'serverTypes.plugins.tab' : labelKey)}</span>
                </button>
              ))}
            </div>
          </div>
        );
      })}
    </nav>
  );
}
