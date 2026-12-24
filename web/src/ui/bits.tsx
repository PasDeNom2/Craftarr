import { dec } from '../lib/num';
import { ErrorBoundary, For, Show, createEffect, createSignal, on, type ParentProps, type Resource } from 'solid-js';
import { api, problemMessage } from '../api/client';
import { stateOf, type Status } from '../lib/fleet';
import { Icon } from './Icon';

/** Pastille d'état d'un serveur (forme + couleur : lisible sans distinguer les couleurs). */
export function StatePill(props: { status: Status }) {
  const s = () => stateOf(props.status);
  return <span class={`pill ${s().tone}`}><span class="sh" />{s().label}</span>;
}

export const fmtBytes = (n: number) =>
  n >= 1 << 30 ? `${dec(n / (1 << 30))} Go` : n >= 1 << 20 ? `${Math.round(n / (1 << 20))} Mo` : n >= 1024 ? `${Math.round(n / 1024)} Ko` : `${n} o`;

/** Une erreur d'affichage reste limitée à la page : message et nouvel essai au lieu d'un écran vide. */
export function Guard(props: ParentProps<{ key: string }>) {
  return (
    <ErrorBoundary fallback={(err, reset) => {
      console.error(err);
      createEffect(on(() => props.key, reset, { defer: true })); // changer de page suffit à repartir
      return (
        <section class="panel"><div class="empty" role="alert">
          <Icon name="alert" size="lg" />
          <h2 class="display">Cette page a rencontré une erreur</h2>
          <p class="mono">{String((err as Error)?.message ?? err)}</p>
          <button class="btn" type="button" onClick={reset}>Réessayer</button>
        </div></section>
      );
    }}>{props.children}</ErrorBoundary>
  );
}

/** Valeur d'une ressource sans lever d'exception quand elle est en erreur (lue avec res.error). */
export const val = <T,>(r: Resource<T>): T | undefined => (r.error ? undefined : r.latest);

// ---- notifications ----

type Toast = { id: number; text: string; err: boolean; out: boolean };
const [toasts, setToasts] = createSignal<Toast[]>([]);
let seq = 0;

export function toast(text: string, err = false) {
  const id = ++seq;
  setToasts((t) => [...t.slice(-3), { id, text, err, out: false }]);
  window.setTimeout(() => setToasts((t) => t.map((x) => (x.id === id ? { ...x, out: true } : x))), err ? 6000 : 3500);
  window.setTimeout(() => setToasts((t) => t.filter((x) => x.id !== id)), err ? 6300 : 3800);
}

export function Toasts() {
  return (
    <div class="toasts" role="status" aria-live="polite">
      <For each={toasts()}>
        {(t) => (
          <div class={`toast${t.err ? ' err' : ''}${t.out ? ' out' : ''}`}>
            <Icon name={t.err ? 'alert' : 'check'} size="sm" />{t.text}
          </div>
        )}
      </For>
    </div>
  );
}

/** Copie un texte. L'API moderne exige HTTPS ou localhost : repli par sélection pour un accès en HTTP local. */
export async function copyText(text: string, done = 'Copié'): Promise<boolean> {
  let ok = false;
  try { await navigator.clipboard.writeText(text); ok = true; } catch {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.className = 'copy-ta';
    document.body.append(ta);
    ta.select();
    try { ok = document.execCommand('copy'); } catch { ok = false; }
    ta.remove();
  }
  if (!ok) toast('Copie impossible : sélectionnez le texte', true);
  else if (done) toast(done);
  return ok;
}

// ---- actions sur un serveur ----

type Act = 'start' | 'stop' | 'restart' | 'kill';
const LABEL: Record<Act, string> = { start: 'Démarrage demandé', stop: 'Arrêt demandé : le monde est sauvegardé', restart: 'Redémarrage demandé', kill: 'Arrêt forcé demandé' };

export async function serverAction(id: string, act: Act) {
  const path = `/api/servers/{id}/${act}` as const;
  const { error } = await api.POST(path, { params: { path: { id } } });
  if (error) toast(problemMessage(error), true);
  else if (act !== 'start') toast(LABEL[act]);
}

/** Bouton qui demande une seconde confirmation (clic puis clic) au lieu d'une boîte de dialogue. */
export function ConfirmButton(props: { label: string; confirm: string; icon: Parameters<typeof Icon>[0]['name']; onConfirm: () => void; disabled?: boolean; primary?: boolean }) {
  const [armed, setArmed] = createSignal(false);
  let t: number | undefined;
  return (
    <button class={`btn sm${armed() ? ' danger' : props.primary ? ' primary' : ' ghost'}`} type="button" disabled={props.disabled}
      onClick={() => {
        if (armed()) { clearTimeout(t); setArmed(false); props.onConfirm(); return; }
        setArmed(true);
        t = window.setTimeout(() => setArmed(false), 4000);
      }}>
      <Icon name={props.icon} size="sm" />
      <Show when={armed()} fallback={props.label}>{props.confirm}</Show>
    </button>
  );
}
