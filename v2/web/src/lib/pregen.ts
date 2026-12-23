/* Prégénération : état de chaque serveur, tenu à jour en direct (message « pregen » du sujet « fleet »). */
import { createStore, reconcile } from 'solid-js/store';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { onLive } from './live';

export type Pregen = components['schemas']['PregenState'];
export type PregenConfig = components['schemas']['PregenDTO'];

const [states, setStates] = createStore<Record<string, Pregen>>({});
export const pregenOf = (id: string): Pregen | undefined => states[id];

const again = new Set<string>(), loading = new Set<string>();

/** Relit l'état ; renvoie un message d'erreur, s'il y en a une. */
export async function loadPregen(id: string): Promise<string | undefined> {
  if (loading.has(id)) { again.add(id); return; }
  loading.add(id);
  try {
    const { data, error } = await api.GET('/api/servers/{id}/pregen', { params: { path: { id } } });
    if (error) return problemMessage(error);
    setStates(id, reconcile(data));
  } catch { return 'Connexion à Craftarr perdue.'; } finally {
    loading.delete(id);
    if (again.delete(id)) void loadPregen(id);
  }
}

export async function savePregen(id: string, body: PregenConfig): Promise<string | undefined> {
  const { data, error } = await api.PUT('/api/servers/{id}/pregen', { params: { path: { id } }, body });
  if (error) return problemMessage(error);
  setStates(id, reconcile(data));
}

onLive((m) => { if (m.t === 'pregen' && states[m.id as string]) void loadPregen(m.id as string); });

/** La tâche avance, ou reprendra d'elle-même : à montrer partout dans l'espace du serveur. */
export const pregenActive = (p?: Pregen) => !!p?.enabled && (p.status === 'running' || p.status === 'paused');

/** Avancement en clair : tronçons, vitesse, temps restant. */
export function pregenDetail(p: Pregen): string {
  const n = (v: number) => Math.round(v).toLocaleString('fr-FR');
  return [
    p.chunks && p.total ? `${n(p.chunks)} / ${n(p.total)} tronçons` : '',
    p.status === 'running' && p.rate ? `${n(p.rate)} par seconde` : '',
    p.status === 'running' && p.eta && !/^[0:]+$/.test(p.eta) ? `reste ${p.eta}` : '',
  ].filter(Boolean).join(' · ');
}
