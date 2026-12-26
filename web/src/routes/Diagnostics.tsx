/* Espace « Diagnostic » : rapports de plantage et journaux, partage sur mclo.gs, analyse spark. */
import { For, Show, createEffect, createMemo, createResource, createSignal, on, onCleanup } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { can, type ServerDTO } from '../lib/fleet';
import { activeTask, applyTask, onTask } from '../lib/tasks';
import { diagnose, issueText } from '../lib/mc';
import { ConfirmButton, bring, copyText, fmtBytes, toast, val } from '../ui/bits';
import { Icon } from '../ui/Icon';

type Shared = components['schemas']['Shared'];
const when = (ms: number) => new Date(ms).toLocaleString('fr-FR', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });

export function Diagnostics(props: { s: ServerDTO }) {
  const id = () => props.s.id;
  const [res, { refetch }] = createResource(id, async (k) => {
    const { data, error } = await api.GET('/api/servers/{id}/reports', { params: { path: { id: k } } });
    if (error) throw new Error(problemMessage(error));
    return data.reports ?? [];
  });
  createEffect(on(() => props.s.status.state, () => void refetch(), { defer: true }));
  const [kind, setKind] = createSignal<'crash' | 'log'>('crash');
  const list = () => (val(res) ?? []).filter((r) => r.kind === kind());
  createEffect(on(() => val(res), (l) => { if (l && !l.some((r) => r.kind === 'crash')) setKind('log'); }));
  const [name, setName] = createSignal<string>();
  const [doc] = createResource(() => (name() ? { id: id(), n: name()! } : undefined), async (k) => {
    const { data, error } = await api.GET('/api/servers/{id}/reports/content', { params: { path: { id: k.id }, query: { name: k.n } } });
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const text = () => (doc.loading ? undefined : val(doc));
  // les mods en cause d'abord ; sinon, la première erreur connue du fichier
  const known = createMemo(() => {
    const l = (text()?.issues ?? []).map(issueText);
    if (l.length) return l;
    for (const x of (text()?.text ?? '').split('\n')) { const h = diagnose(x); if (h) return [h.text]; }
    return [];
  });
  const [shared, setShared] = createSignal<Shared>();
  const [busy, setBusy] = createSignal(false);
  let editor!: HTMLDivElement;
  const open = (n: string) => { setShared(); setName(n); bring(editor); };
  async function share() {
    setBusy(true);
    const { data, error } = await api.POST('/api/servers/{id}/reports/share', { params: { path: { id: id() }, query: { name: name()! } } });
    setBusy(false);
    if (error) return toast(problemMessage(error), true);
    setShared(data);
  }

  // spark
  const [addons, { refetch: again }] = createResource(id, async (k) => (await api.GET('/api/servers/{id}/addons', { params: { path: { id: k } } })).data?.addons ?? []);
  const spark = () => val(addons)?.find((a) => a.key === 'spark');
  const [report, setReport] = createSignal('');
  const [fail, setFail] = createSignal('');
  onCleanup(onTask((t) => {
    if (t.serverId !== id()) return;
    if (t.kind === 'module.update' && t.state === 'succeeded') void again();
    if (t.kind !== 'profiler.run') return;
    if (t.state === 'succeeded') setReport((t.result as { url?: string } | undefined)?.url ?? '');
    if (t.state === 'failed') setFail(t.error ?? 'L’analyse a échoué.');
  }));
  async function run(k: 'profiler' | 'heap') {
    setReport(''); setFail('');
    const { data, error } = await api.POST('/api/servers/{id}/profiler', { params: { path: { id: id() } }, body: { kind: k } });
    if (error) return toast(problemMessage(error), true);
    applyTask(data);
  }
  async function install() {
    const { data, error } = await api.PUT('/api/servers/{id}/addons/{key}', { params: { path: { id: id(), key: 'spark' } }, body: { enabled: true } });
    if (error) return toast(problemMessage(error), true);
    applyTask(data);
  }
  const ready = () => props.s.status.state === 'running' && !props.s.status.asleep;

  return (
    <div class="stack">
      <Show when={spark()?.supported}>
        <section class="panel">
          <div class="panel-h"><h3>Performances</h3><span class="sub">spark</span>
            <div class="right row">
              <Show when={spark()!.enabled} fallback={
                <button class="btn sm" type="button" disabled={!can(props.s, 'content') || !!activeTask(id())} onClick={() => void install()}><Icon name="plus" size="sm" />Installer spark</button>
              }>
                <button class="btn primary sm" type="button" disabled={!ready() || !can(props.s, 'console') || !!activeTask(id())} onClick={() => void run('profiler')}><Icon name="chart" size="sm" />Mesurer pendant une minute</button>
                <button class="btn sm" type="button" disabled={!ready() || !can(props.s, 'console') || !!activeTask(id())} onClick={() => void run('heap')}><Icon name="memory" size="sm" />Analyser la mémoire</button>
              </Show>
            </div>
          </div>
          <div class="panel-b col gap-6">
            <p class="faint">Trouve ce qui ralentit le serveur : mods, entités, génération du monde. Le rapport est hébergé par spark.lucko.me, à une adresse que seuls ceux à qui vous la donnez connaissent.</p>
            <Show when={spark()!.enabled && !ready()}><p class="faint">Le serveur doit être en ligne pour lancer une analyse.</p></Show>
            <Show when={report()}><div class="note"><Icon name="check" size="sm" /> Rapport prêt : <a class="linkish" href={report()} target="_blank" rel="noopener noreferrer">{report()}</a></div></Show>
            <Show when={fail()}><div class="note err">{fail()}</div></Show>
          </div>
        </section>
      </Show>
      <section class="panel files diag">
        <nav class="tree" aria-label="Rapports">
          <div class="tree-tools"><div class="seg" role="radiogroup" aria-label="Type">
            <button type="button" role="radio" aria-checked={kind() === 'crash'} class={kind() === 'crash' ? 'on' : ''} onClick={() => setKind('crash')}>Plantages<span class="n">{(val(res) ?? []).filter((r) => r.kind === 'crash').length}</span></button>
            <button type="button" role="radio" aria-checked={kind() === 'log'} class={kind() === 'log' ? 'on' : ''} onClick={() => setKind('log')}>Journaux</button>
          </div></div>
          <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>
          <div class="tree-list">
            <For each={list()}>{(r) => (
              <div class={`tree-it${name() === r.name ? ' on' : ''}`}>
                <button class="tree-open" title={r.name} onClick={() => open(r.name)}><Icon name={r.kind === 'crash' ? 'alert' : 'file'} size="sm" />
                  <span class="tree-n">{r.name === 'logs/latest.log' ? 'Journal en cours' : r.name.split('/')[1]}</span><span class="faint mono tree-s">{when(r.at)}</span></button>
              </div>
            )}</For>
            <Show when={val(res) && !list().length}><p class="faint tree-empty">{kind() === 'crash' ? 'Aucun plantage : tant mieux.' : 'Aucun journal'}</p></Show>
          </div>
        </nav>
        <div class="editor" ref={editor}>
          <Show when={name()} fallback={<div class="empty"><div class="display">Aucun rapport ouvert</div><div>Choisissez un rapport de plantage ou un journal dans la liste.</div></div>}>
            <div class="editor-h"><Icon name="file" size="sm" /><span class="mono">{name()}</span>
              <div class="right row">
                <Show when={text()}><span class="faint mono">{fmtBytes(text()!.size)}</span>
                  <button class="btn ghost sm" type="button" onClick={() => void copyText(text()!.text)}><Icon name="copy" size="sm" />Copier</button></Show>
                <Show when={can(props.s, 'console')}><ConfirmButton label="Partager" confirm="Publier sur mclo.gs ?" icon="link" disabled={busy() || !text()} onConfirm={() => void share()} /></Show>
              </div>
            </div>
            <Show when={doc.error}><div class="note err">{String(doc.error?.message ?? doc.error)}</div></Show>
            <Show when={shared()}>{(x) => (
              <div class="note diag-sum">
                <div class="row"><a class="linkish" href={x().url} target="_blank" rel="noopener noreferrer">{x().url}</a>
                  <button class="btn ghost sm" type="button" onClick={() => void copyText(x().url)}><Icon name="copy" size="sm" />Copier</button></div>
                <For each={(x().insights ?? []).filter((i) => i.label === 'problem')}>{(i) => <div><strong>{i.message}</strong><For each={i.solutions ?? []}>{(sol) => <div class="faint">→ {sol}</div>}</For></div>}</For>
              </div>
            )}</Show>
            <Show when={text()?.summary}>{(x) => (
              <dl class="kv diag-sum">
                <Show when={x().description}><dt>Description</dt><dd>{x().description}</dd></Show>
                <Show when={x().exception}><dt>Erreur</dt><dd class="mono">{x().exception}</dd></Show>
                <Show when={x().mod && !text()?.issues?.length}><dt>Mod probablement en cause</dt><dd><span class="tag warn">{x().mod}</span></dd></Show>
              </dl>
            )}</Show>
            <For each={known()}>{(h) => <div class="console-hint"><Icon name="wand" size="sm" /><span>{h}</span></div>}</For>
            <Show when={text()?.truncated}><p class="faint editor-note">Fichier long : seuls les 2 premiers Mio sont affichés.</p></Show>
            <pre class="diag-text" tabIndex={0}>{text()?.text ?? 'Chargement…'}</pre>
          </Show>
        </div>
      </section>
    </div>
  );
}
