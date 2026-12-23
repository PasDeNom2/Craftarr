/* Mesures d'un serveur dans le temps. */
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';

export type Metric = components['schemas']['Metric'];
export type Range = '1h' | '6h' | '24h' | '7d' | '30d';

export async function metrics(id: string, range: Range) {
  const { data, error } = await api.GET('/api/servers/{id}/metrics', { params: { path: { id }, query: { range } } });
  if (error) throw new Error(problemMessage(error));
  return { ...data, points: data.points ?? [] };
}
