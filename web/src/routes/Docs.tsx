/* Documentation de l'API, rendue depuis /api/openapi.json (la page de Huma charge des scripts externes,
   refusés par la CSP). Par thème : méthode, chemin, description, paramètres, corps et réponses. */
import { ready, translate } from '../lib/serverText';
import { For, Show, createMemo, createResource, createSignal } from 'solid-js';
import { Icon } from '../ui/Icon';

type Schema = { type?: string | string[]; $ref?: string; items?: Schema; properties?: Record<string, Schema>; required?: string[];
  enum?: unknown[]; description?: string; format?: string; minimum?: number; maximum?: number; maxLength?: number; default?: unknown };
type Param = { name: string; in: string; required?: boolean; description?: string; schema?: Schema };
type Op = { operationId: string; summary?: string; description?: string; tags?: string[]; parameters?: Param[];
  requestBody?: { content?: Record<string, { schema?: Schema }> }; responses?: Record<string, { description?: string; content?: Record<string, { schema?: Schema }> }> };
type Spec = { info: { title: string; version: string; description?: string }; paths: Record<string, Record<string, Op>>; components?: { schemas?: Record<string, Schema> } };

const METHODS = ['get', 'post', 'put', 'patch', 'delete'];

export function Docs() {
  const [spec] = createResource(async () => {
    const r = await fetch('/api/openapi.json', { credentials: 'same-origin' }).catch(() => undefined);
    if (!r) throw new Error('Le serveur Craftarr ne répond pas.');
    if (!r.ok) throw new Error(`Description de l’API indisponible (${r.status}).`);
    await (__EN__ ? ready() : undefined);
    return translate((await r.json()) as Spec);
  });
  const [filter, setFilter] = createSignal('');
  const [open, setOpen] = createSignal<string>();
  const groups = createMemo(() => {
    const s = spec();
    if (!s) return [];
    const f = filter().trim().toLowerCase();
    const by = new Map<string, { method: string; path: string; op: Op }[]>();
    for (const [path, item] of Object.entries(s.paths)) {
      for (const m of METHODS) {
        const op = item[m];
        if (!op) continue;
        if (f && !`${m} ${path} ${op.summary ?? ''} ${op.description ?? ''}`.toLowerCase().includes(f)) continue;
        const tag = op.tags?.[0] ?? 'Divers';
        if (!by.has(tag)) by.set(tag, []);
        by.get(tag)!.push({ method: m, path, op });
      }
    }
    return [...by.entries()].map(([tag, ops]) => ({ tag, ops: ops.sort((a, b) => a.path.localeCompare(b.path) || METHODS.indexOf(a.method) - METHODS.indexOf(b.method)) }));
  });
  const resolve = (s?: Schema): Schema | undefined => {
    if (!s?.$ref) return s;
    return spec()?.components?.schemas?.[s.$ref.split('/').at(-1)!];
  };
  const typeOf = (s?: Schema): string => {
    const r = resolve(s);
    if (!r) return '';
    if (s?.$ref && r.properties) return s.$ref.split('/').at(-1)!;
    const t = Array.isArray(r.type) ? r.type.filter((x) => x !== 'null').join(' | ') : r.type ?? '';
    if (t === 'array') return `${typeOf(r.items)}[]`;
    return r.enum ? r.enum.filter((x) => x !== '').map((x) => JSON.stringify(x)).join(' | ') : t + (r.format ? ` (${r.format})` : '');
  };
  const Fields = (props: { schema?: Schema }) => {
    const r = () => {
      let x = resolve(props.schema);
      if (x?.type === 'array') x = resolve(x.items);
      return x;
    };
    return (
      <Show when={r()?.properties}>
        <table class="table doc-t">
          <tbody>
            <For each={Object.entries(r()!.properties!).filter(([k]) => k !== '$schema')}>{([k, v]) => (
              <tr>
                <td class="mono">{k}<Show when={r()!.required?.includes(k)}><span class="req" title="obligatoire">*</span></Show></td>
                <td class="mono faint">{typeOf(v)}</td>
                <td>{resolve(v)?.description ?? ''}</td>
              </tr>
            )}</For>
          </tbody>
        </table>
      </Show>
    );
  };

  return (
    <>
      <div class="page-h">
        <div>
          <h1>API</h1>
          <p class="lede">
            Toutes les opérations de l’interface sont accessibles par l’API. Authentification : une clé (Réglages → Clés d’API) dans
            l’en-tête <span class="mono">Authorization: Bearer cft_…</span>. Les comptes, les clés et le mot de passe ne se gèrent qu’avec une session.
          </p>
        </div>
        <a class="btn right" href="/api/openapi.json" target="_blank" rel="noopener"><Icon name="ext" size="sm" />OpenAPI (JSON)</a>
      </div>
      <section class="panel">
        <div class="panel-b col gap-10">
          <div class="input-wrap"><Icon name="search" size="sm" />
            <input class="input" type="search" placeholder="Filtrer (chemin, méthode, description)" value={filter()} onInput={(e) => setFilter(e.currentTarget.value)} aria-label="Filtrer les opérations" />
          </div>
          <Show when={spec.error}><div class="note err">{String(spec.error?.message ?? spec.error)}</div></Show>
          <For each={groups()}>{(g) => (
            <div class="doc-g">
              <h2>{g.tag}</h2>
              <For each={g.ops}>{(o) => {
                const id = `${o.method} ${o.path}`;
                const body = () => Object.values(o.op.requestBody?.content ?? {})[0]?.schema;
                const ok = () => Object.entries(o.op.responses ?? {}).find(([c]) => c.startsWith('2'));
                return (
                  <div class="doc-op" classList={{ open: open() === id }}>
                    <button type="button" class="doc-h" aria-expanded={open() === id} onClick={() => setOpen(open() === id ? undefined : id)}>
                      <span class={`verb v-${o.method}`}>{o.method.toUpperCase()}</span>
                      <span class="mono doc-p">{o.path}</span>
                      <span class="faint grow">{o.op.summary}</span>
                      <Icon name="chevD" size="xs" />
                    </button>
                    <Show when={open() === id}>
                      <div class="doc-b">
                        <Show when={o.op.description}><p>{o.op.description}</p></Show>
                        <Show when={(o.op.parameters ?? []).length}>
                          <h4>Paramètres</h4>
                          <table class="table doc-t"><tbody>
                            <For each={o.op.parameters}>{(p) => (
                              <tr><td class="mono">{p.name}<Show when={p.required}><span class="req">*</span></Show></td><td class="faint">{p.in === 'path' ? 'chemin' : p.in === 'query' ? 'requête' : p.in}</td>
                                <td class="mono faint">{typeOf(p.schema)}</td><td>{p.description ?? p.schema?.description ?? ''}</td></tr>
                            )}</For>
                          </tbody></table>
                        </Show>
                        <Show when={body()}><h4>Corps (JSON)</h4><Fields schema={body()} /></Show>
                        <h4>Réponses</h4>
                        <ul class="doc-r">
                          <For each={Object.entries(o.op.responses ?? {})}>{([code, r]) => <li><span class="mono">{code}</span> {r.description}</li>}</For>
                        </ul>
                        <Show when={ok()?.[1].content}><Fields schema={Object.values(ok()![1].content!)[0]?.schema} /></Show>
                        <pre class="mono doc-ex">{`curl -H "Authorization: Bearer $CRAFTARR_KEY"${o.method !== 'get' ? ` -X ${o.method.toUpperCase()}` : ''}${body() ? " -H 'Content-Type: application/json' -d '{…}'" : ''} ${location.origin}${o.path}`}</pre>
                      </div>
                    </Show>
                  </div>
                );
              }}</For>
            </div>
          )}</For>
        </div>
      </section>
    </>
  );
}
