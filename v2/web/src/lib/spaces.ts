/* Espaces d'un serveur, dans l'ordre des onglets. */
import type { IconName } from '../ui/icons-data';

export const SPACES: { k: string; label: string; icon: IconName }[] = [
  { k: 'overview', label: 'Vue d’ensemble', icon: 'overview' },
  { k: 'console', label: 'Console', icon: 'console' },
  { k: 'players', label: 'Joueurs', icon: 'players' },
  { k: 'content', label: 'Contenu', icon: 'content' },
  { k: 'world', label: 'Monde', icon: 'world' },
  { k: 'backups', label: 'Sauvegardes', icon: 'archive' },
  { k: 'automations', label: 'Automatisations', icon: 'auto' },
  { k: 'diagnostics', label: 'Diagnostic', icon: 'chart' },
  { k: 'files', label: 'Fichiers', icon: 'files' },
  { k: 'settings', label: 'Réglages', icon: 'sliders' },
];
