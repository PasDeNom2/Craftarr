import React, { useState } from 'react';
import { Save, Sun, CloudSun, Users, Megaphone, Send } from 'lucide-react';
import { useI18n } from '../../../i18n';

/** Commandes courantes et annonce aux joueurs. onRun(commande) l'envoie au serveur. */
export default function QuickActions({ running, onRun }) {
  const { t } = useI18n();
  const [announce, setAnnounce] = useState('');
  const quick = [
    { icon: Save, label: t('console.quick.save'), cmd: 'save-all' },
    { icon: Sun, label: t('console.quick.day'), cmd: 'time set day' },
    { icon: CloudSun, label: t('console.quick.weather'), cmd: 'weather clear' },
    { icon: Users, label: t('console.quick.list'), cmd: 'list' },
  ];
  return (
    <>
      <div className="grid grid-cols-2 gap-1.5">
        {quick.map(({ icon: Icon, label, cmd }) => (
          <button
            key={cmd} disabled={!running} onClick={() => onRun(cmd)} title={`/${cmd}`}
            className="flex items-center gap-2 px-3 py-2 rounded-md bg-tint/[0.07] text-xs font-medium text-fg-2 hover:text-fg hover:bg-tint/[0.13] disabled:opacity-40 disabled:cursor-not-allowed transition-all"
          >
            <Icon size={13} strokeWidth={1.5} className="shrink-0" />
            <span className="truncate">{label}</span>
          </button>
        ))}
      </div>
      <form
        className="mt-2 flex items-center gap-1.5"
        onSubmit={e => { e.preventDefault(); if (announce.trim()) { onRun(`say ${announce.trim()}`); setAnnounce(''); } }}
      >
        <div className="relative flex-1">
          <Megaphone size={12} strokeWidth={1.5} className="absolute left-2.5 top-1/2 -translate-y-1/2 text-fg-3" />
          <input
            className="input !h-9 !pl-7 text-xs" placeholder={t('console.quick.announce')} aria-label={t('console.quick.announce')}
            value={announce} onChange={e => setAnnounce(e.target.value)} disabled={!running}
          />
        </div>
        <button type="submit" disabled={!running || !announce.trim()} className="w-9 h-9 shrink-0 flex items-center justify-center rounded-md bg-fg text-inverse disabled:opacity-30 transition-all" aria-label={t('console.send')}>
          <Send size={12} strokeWidth={1.5} />
        </button>
      </form>
    </>
  );
}
