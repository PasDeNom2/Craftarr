/* Tâches longues (installation, mises à jour, mods) : reçues en direct sur le sujet « fleet ». */
import { createStore, reconcile } from 'solid-js/store';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { toast } from '../ui/bits';

export type Task = components['schemas']['Info'];

const [tasks, setTasks] = createStore<Record<string, Task>>({});
export { tasks };

type Listener = (t: Task) => void;
const listeners = new Set<Listener>();

/** Appelé par la flotte pour chaque message « task ». */
const RANK: Record<string, number> = { queued: 0, running: 1, succeeded: 2, failed: 2, cancelled: 2 };

export function applyTask(t: Task) {
  // la réponse HTTP qui crée la tâche peut arriver après ses premiers messages temps réel : un état plus ancien est ignoré
  const cur = tasks[t.id];
  if (cur && (RANK[t.state] ?? 0) < (RANK[cur.state] ?? 0)) return;
  setTasks(t.id, reconcile(t));
  // sans ce message, un ajout qui échoue aussitôt ressemble à un clic sans effet
  if (t.state === 'failed' && cur?.state !== 'failed' && t.error && /^(mod|pack)\./.test(t.kind)) toast(`${t.title} : ${t.error}`, true);
  listeners.forEach((fn) => fn(t));
}

/** Suit les changements de tâches (fin d'une installation…). */
export function onTask(fn: Listener): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

const live = (t: Task) => t.state === 'running' || t.state === 'queued';

/** Tâche en cours (ou en attente) la plus ancienne d'un serveur. */
export function activeTask(serverId: string): Task | undefined {
  let best: Task | undefined;
  for (const t of Object.values(tasks)) {
    if (t.serverId !== serverId || !live(t)) continue;
    if (!best || (t.state === 'running' && best.state !== 'running') || (t.state === best.state && t.createdAt < best.createdAt)) best = t;
  }
  return best;
}

/** Après une reconnexion : une tâche « en cours » que le serveur ne republie pas s'est terminée pendant la coupure. */
export function settleTasks() {
  const before = Object.values(tasks).filter(live).map((t) => t.id);
  if (!before.length) return;
  const seen = new Set<string>();
  const off = onTask((t) => seen.add(t.id));
  window.setTimeout(async () => {
    off();
    const lost = before.filter((id) => !seen.has(id) && tasks[id] && live(tasks[id]!));
    for (const srv of new Set(lost.map((id) => tasks[id]!.serverId))) {
      const { data, response } = await api.GET('/api/servers/{id}/tasks', { params: { path: { id: srv } } });
      if (response.status === 503) continue; // coupé de nouveau : la prochaine reconnexion y revient
      for (const id of lost.filter((x) => tasks[x]!.serverId === srv)) {
        const cur = data?.tasks?.find((t) => t.id === id);
        applyTask(cur ?? { ...tasks[id]!, state: 'failed' });
      }
    }
  }, 1500);
}

export async function cancelTask(id: string) {
  const { error } = await api.POST('/api/tasks/{task}/cancel', { params: { path: { task: id } } });
  if (error) toast(problemMessage(error), true);
}

export function eta(t: Task): string {
  if (!t.rate || !t.total || t.done >= t.total) return '';
  const s = (t.total - t.done) / t.rate;
  if (s < 60) return `${Math.max(1, Math.round(s))} s`;
  return `${Math.round(s / 60)} min`;
}
