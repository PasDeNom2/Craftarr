/* État d'authentification partagé : utilisateur connecté et besoin d'initialisation. */
import { createSignal } from 'solid-js';
import { api } from '../api/client';
import type { components } from '../api/schema';

export type Me = components['schemas']['MeDTO'];

export type AuthState =
  | { kind: 'loading' }
  | { kind: 'setup' } // aucun compte : créer l'administrateur
  | { kind: 'anon' }
  | { kind: 'user'; me: Me }
  | { kind: 'offline'; message: string };

const [state, setState] = createSignal<AuthState>({ kind: 'loading' });
export const auth = state;

export async function refreshAuth(): Promise<void> {
  try {
    const { data } = await api.GET('/api/session');
    if (!data) throw new Error();
    setState(data.user ? { kind: 'user', me: data.user } : data.setupNeeded ? { kind: 'setup' } : { kind: 'anon' });
  } catch {
    setState({ kind: 'offline', message: 'Le serveur Craftarr ne répond pas.' });
  }
}

export const signedIn = (me: Me) => setState({ kind: 'user', me });

export async function signOut(): Promise<void> {
  await api.POST('/api/auth/logout').catch(() => undefined);
  setState({ kind: 'anon' });
}

export const sessionExpired = () => {
  if (state().kind === 'user') setState({ kind: 'anon' });
};

export const isAdmin = () => { const a = state(); return a.kind === 'user' && a.me.role === 'admin'; };
