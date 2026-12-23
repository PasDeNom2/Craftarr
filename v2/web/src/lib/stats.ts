/* Mesures en direct (CPU, mémoire, réseau) : le serveur n'ouvre les flux Docker que tant qu'une vue est abonnée. */
import { dec } from './num';
import { onCleanup } from 'solid-js';
import { createStore } from 'solid-js/store';
import { onLive, subscribe } from './live';

export type Sample = { cpu: number; cores: number; mem: number; memLimit: number; rx: number; tx: number };

const [stats, setStats] = createStore<Record<string, Sample>>({});
export { stats };

let users = 0;
let off: (() => void) | undefined;
let unsub: (() => void) | undefined;

/** À appeler dans un composant qui affiche des mesures : abonnement tant qu'il est monté. */
export function useStats() {
  if (users++ === 0) {
    off = onLive((m) => {
      if (m.t !== 'stats') return;
      const { cpu, cores, mem, memLimit, rx, tx } = m as unknown as Sample & { id: string };
      setStats(m.id as string, { cpu, cores, mem, memLimit, rx, tx });
    });
    unsub = subscribe('stats');
  }
  onCleanup(() => {
    if (--users === 0) { off?.(); unsub?.(); off = unsub = undefined; }
  });
}

export const GiB = 1024 ** 3;
export const fmtGo = (b: number) => `${dec(b / GiB, b >= 10 * GiB ? 0 : 1)} Go`;
export const fmtRate = (b: number) =>
  b >= 1 << 20 ? `${dec(b / (1 << 20))} Mo/s` : b >= 1024 ? `${Math.round(b / 1024)} Ko/s` : `${Math.round(b)} o/s`;
export const memTone = (p: number) => (p > 0.9 ? 'err' : p > 0.8 ? 'warn' : 'led') as 'err' | 'warn' | 'led';
