/* Client API typé, généré depuis l'OpenAPI du binaire Go (npm run api:types). */
import createClient, { type Middleware } from 'openapi-fetch';
import type { paths } from './schema';
import { ready, translate } from '../lib/serverText';

const csrf: Middleware = {
  onRequest({ request }) {
    // protection CSRF : exigée par le serveur sur toute requête qui modifie un état
    if (request.method !== 'GET' && request.method !== 'HEAD') request.headers.set('X-Craftarr', '1');
    return request;
  },
};

/** Appelé quand une requête renvoie 401 alors qu'une session était attendue (expiration…). */
let onUnauthorized: (() => void) | undefined;
export const setUnauthorizedHandler = (fn: () => void) => { onUnauthorized = fn; };

const unauthorized: Middleware = {
  onResponse({ response, schemaPath }) {
    if (response.status === 401 && schemaPath !== '/api/auth/login' && schemaPath !== '/api/me') onUnauthorized?.();
    return response;
  },
};

let reading = 0;
/** Nombre de lectures en cours. */
export const pending = () => reading;

/** Réseau coupé, ou Craftarr qui redémarre : une erreur comme une autre, pour que chaque écran la dise et se débloque. */
const unreachable = () => new Response(JSON.stringify({ detail: 'Le serveur Craftarr ne répond pas.' }), { status: 503, headers: { 'Content-Type': 'application/problem+json' } });

export const api = createClient<paths>({
  baseUrl: '', credentials: 'same-origin',
  fetch: (r) => {
    const res = fetch(r).catch(unreachable);
    if (r.method !== 'GET') return res;
    reading++;
    return res.finally(() => { reading--; });
  },
});
const english: Middleware = {
  async onResponse({ response }) {
    if (!/json/.test(response.headers.get('Content-Type') ?? '')) return response;
    await ready();
    return new Response(JSON.stringify(translate(await response.json())), { status: response.status, statusText: response.statusText, headers: response.headers });
  },
};
api.use(csrf, unauthorized);
if (__EN__) api.use(english);

/** Message lisible depuis une réponse d'erreur RFC 9457 (problem+json) renvoyée par Huma. */
export function problemMessage(err: unknown, fallback = 'Une erreur est survenue.'): string {
  if (err && typeof err === 'object') {
    const e = err as { detail?: string; errors?: { message?: string; location?: string }[] };
    const first = e.errors?.find((x) => x.message);
    if (first?.message) return humanize(first.location, first.message);
    if (e.detail) return e.detail;
  }
  return fallback;
}

// messages de validation du schéma, reformulés pour l'utilisateur
function humanize(location: string | undefined, msg: string): string {
  const field = location?.split('.').pop();
  const label = field === 'username' ? 'Nom de compte' : field === 'password' ? 'Mot de passe' : field;
  if (/expected string length >= (\d+)/.test(msg)) return `${label} : ${RegExp.$1} caractères minimum.`;
  if (/expected string length <= (\d+)/.test(msg)) return `${label} : ${RegExp.$1} caractères maximum.`;
  if (/pattern/.test(msg)) return `${label} : lettres, chiffres, _ . - uniquement.`;
  return label ? `${label} : ${msg}` : msg;
}
