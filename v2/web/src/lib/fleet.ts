/* Flotte : liste des serveurs chargée par l'API, puis tenue à jour par les messages temps réel. */
import { createSignal } from 'solid-js';
import { createStore, produce, reconcile } from 'solid-js/store';
import { api } from '../api/client';
import type { components } from '../api/schema';
import { onLive, subscribe } from './live';
import { applyTask, settleTasks, type Task } from './tasks';

export type ServerDTO = components['schemas']['ServerDTO'];
export type Status = components['schemas']['Status'];

const [servers, setServers] = createStore<Record<string, ServerDTO>>({});
const [order, setOrder] = createSignal<string[]>([]);
const [loaded, setLoaded] = createSignal(false);
const [dockerError, setDockerError] = createSignal('');

export { servers, order, loaded, dockerError };

let pending: Promise<void> | undefined;

export function loadFleet(): Promise<void> {
  pending ??= (async () => {
    const { data } = await api.GET('/api/servers');
    if (!data) return;
    const map: Record<string, ServerDTO> = {};
    const list = data.servers ?? [];
    for (const s of list) map[s.id] = s;
    setServers(reconcile(map));
    setOrder(list.map((s) => s.id));
    setDockerError(data.dockerError ?? '');
    setLoaded(true);
  })().catch(() => undefined).finally(() => { pending = undefined; }); // réseau coupé : le prochain appel réessaie
  return pending;
}

function applyStatus(st: Status) {
  if (!servers[st.id]) return void loadFleet(); // serveur créé ailleurs : on recharge la liste
  setServers(st.id, 'status', reconcile(st));
}

let started = false;

/** Branche la flotte sur le temps réel (une fois, à l'ouverture de la session). */
export function startFleet(): () => void {
  if (started) return () => undefined;
  started = true;
  void loadFleet();
  const off = onLive((m) => {
    if (m.t === 'fleet') {
      // instantané envoyé à chaque (re)connexion : ce qui a disparu pendant la coupure est retiré, les tâches
      // en cours suivent dans la même salve
      const list = m.d as Status[];
      const ids = new Set(list.map((s) => s.id));
      if (loaded() && order().some((id) => !ids.has(id))) void loadFleet();
      list.forEach(applyStatus);
      settleTasks();
    }
    else if (m.t === 'docker') setDockerError((m.error as string) ?? '');
    else if (m.t === 'state') applyStatus(m.d as Status);
    else if (m.t === 'task') {
      const t = m.d as Task;
      applyTask(t);
      // une installation ou une mise à jour change la fiche du serveur (version, loader, modpack)
      if (t.state === 'succeeded' && /^(pack|profile|reinstall)\.|^(backup\.restore|world\.import)$/.test(t.kind)) void reloadServer(t.serverId);
    }
    else if (m.t === 'removed') {
      const id = m.id as string;
      setOrder((o) => o.filter((x) => x !== id));
      setServers(produce((s) => { delete s[id]; }));
    }
  });
  const unsub = subscribe('fleet');
  return () => { off(); unsub(); started = false; };
}

async function reloadServer(id: string) {
  const { data } = await api.GET('/api/servers/{id}', { params: { path: { id } } });
  if (data) setServers(id, reconcile(data));
}

/** Remplace la fiche d'un serveur (après une modification). */
export function putServer(s: ServerDTO) {
  setServers(s.id, reconcile(s));
}

/** Ajoute un serveur tout juste créé (sans attendre le prochain rechargement). */
export function addServer(s: ServerDTO) {
  setServers(s.id, s);
  setOrder((o) => (o.includes(s.id) ? o : [...o, s.id]));
}

// ---- présentation de l'état ----

export type Tone = 'ok' | 'idle' | 'warn' | 'err' | 'sleep';

export const STATE: Record<string, { label: string; tone: Tone }> = {
  running: { label: 'En ligne', tone: 'ok' },
  starting: { label: 'Démarrage', tone: 'warn' },
  stopping: { label: 'Arrêt en cours', tone: 'warn' },
  provisioning: { label: 'Préparation', tone: 'warn' },
  deleting: { label: 'Suppression', tone: 'warn' },
  stopped: { label: 'Arrêté', tone: 'idle' },
  crashed: { label: 'Planté', tone: 'err' },
  error: { label: 'Erreur', tone: 'err' },
};

export const stateOf = (s: Status) => (s.asleep ? { label: 'En veille', tone: 'sleep' as Tone } : undefined) ?? STATE[s.state] ?? { label: s.state, tone: 'idle' as Tone };

export const isUp = (s: Status) => s.state === 'running' || s.state === 'starting';
export const isBusy = (s: Status) => ['provisioning', 'stopping', 'deleting'].includes(s.state);

export const KIND: Record<string, string> = { vanilla: 'Vanilla', paper: 'Paper', fabric: 'Fabric', purpur: 'Purpur', forge: 'Forge', neoforge: 'NeoForge', modpack: 'Modpack' };

export const fmtRam = (mb: number) => `${(mb / 1024).toLocaleString('fr-FR', { maximumFractionDigits: 1 })} Go`;

/** Droit de l'utilisateur sur un serveur (la lecture est toujours acquise). */
export const can = (s: ServerDTO | undefined, perm: string) => !!s && (s.perms ?? []).includes(perm);
