/* Messages rédigés par le serveur (erreurs, étapes, libellés) : il les envoie en français, l'interface anglaise les
   traduit à l'arrivée. L'interface française n'embarque ni le dictionnaire ni ce travail. */

const KEYS = new Set(['detail', 'message', 'label', 'hint', 'title', 'phase', 'error', 'reason', 'optionLabels', 'kindLabel', 'summary', 'last', 'lastError', 'lastMessage', 'note', 'warning', 'warnings', 'description', 'tags', 'lastDetail', 'trigger']);
type Rule = { re: RegExp; order: number[]; to: string };
let exact: Map<string, string> | undefined;
let loading: Promise<void> | undefined;
const rules: Rule[] = [];

/** Charge le dictionnaire (une fois) ; la première réponse de l'API l'attend. Un échec n'est pas gardé : l'appel suivant réessaie. */
export const ready = () => (loading ??= import('../i18n/server.en.json').then((m) => load(m.default)).catch((e) => { loading = undefined; throw e; }));

function load(dict: Record<string, string>) {
  const exact0 = new Map<string, string>();
  for (const [k, v] of Object.entries(dict)) {
    if (!/\{\d+\}/.test(k)) { exact0.set(k, v); continue; }
    const order: number[] = [];
    const re = k.split(/(\{\d+\})/).map((p, i) => (i % 2 ? (order.push(Number(p.slice(1, -1))), '([\\s\\S]*?)') : p.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))).join('');
    rules.push({ re: new RegExp(`^${re}$`), order, to: v });
  }
  exact = exact0;
  rules.sort((a, b) => b.re.source.length - a.re.source.length); // le motif le plus précis d'abord
}

export function serverText(s: string, depth = 0): string {
  if (!__EN__ || !exact || s.length < 2) return s;
  const hit = exact.get(s);
  if (hit !== undefined || depth > 3) return hit ?? s;
  for (const r of rules) {
    const m = r.re.exec(s);
    if (m) return r.to.replace(/\{(\d+)(=?)\}/g, (_, n: string, raw: string) => { const x = m[r.order.indexOf(Number(n)) + 1] ?? ''; return raw ? x : serverText(x, depth + 1); });
  }
  return s;
}

/** Traduit sur place les champs de texte d'une réponse. */
export function translate<T>(v: T, inside = false): T {
  if (!__EN__) return v;
  if (typeof v === 'string') return (inside ? serverText(v) : v) as T;
  if (Array.isArray(v)) { v.forEach((x, i) => { v[i] = translate(x, inside && typeof x === 'string'); }); return v; }
  if (v && typeof v === 'object') for (const [k, x] of Object.entries(v)) (v as Record<string, unknown>)[k] = translate(x, KEYS.has(k));
  return v;
}
