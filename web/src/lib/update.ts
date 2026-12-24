/* Mise à jour de Craftarr : version publiée et avancement, partagés entre la barre latérale et les réglages. */
import { createSignal } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { isAdmin } from './session';

export type UpdateState = components['schemas']['AppUpdate'];
const [state, setState] = createSignal<UpdateState>();
export const update = state;
/** Craftarr ne répond pas pendant qu'il est remplacé. */
export const [waiting, setWaiting] = createSignal(false);

let timer: number | undefined;
let watched = '';
export async function pollUpdate(): Promise<void> {
  clearTimeout(timer);
  if (!isAdmin()) return;
  const res = await api.GET('/api/update').catch(() => undefined);
  setWaiting(!res?.data);
  if (res?.data) setState(res.data);
  const job = state()?.job;
  if (job?.state === 'running') watched = job.to;
  else if (res?.data && watched) {
    const to = watched;
    watched = '';
    if (job?.state === 'done') { sessionStorage.setItem('craftarr-updated', to); location.reload(); return; } // la page chargée est encore l'ancienne interface
  }
  timer = window.setTimeout(() => void pollUpdate(), watched ? 2000 : 3600_000);
}
export const stopUpdatePolling = () => clearTimeout(timer);

export async function checkUpdate(): Promise<string | undefined> {
  const { data, error } = await api.POST('/api/update/check');
  if (error) return problemMessage(error);
  setState(data);
  return data.checkFailed ? 'Impossible de joindre GitHub pour l’instant.' : undefined;
}

export async function startUpdate(): Promise<string | undefined> {
  const { data, error } = await api.POST('/api/update');
  if (error) return problemMessage(error);
  setState({ ...state()!, job: data, log: [] });
  void pollUpdate();
  return undefined;
}
