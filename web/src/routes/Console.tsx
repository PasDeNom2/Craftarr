import { For, Show, createMemo, createSignal, onCleanup, onMount } from 'solid-js';
import { api, problemMessage } from '../api/client';
import { isUp, type Status } from '../lib/fleet';
import { connected, onLive, subscribe } from '../lib/live';
import { diagnose, issueText, styled, suggest } from '../lib/mc';
import { Icon } from '../ui/Icon';

const ROW = 20; // hauteur d'une ligne (px), identique à .ln
const MAX = 10000; // lignes gardées côté client, comme le tampon du serveur

type Line = { t: string; lv: string; src: string; m: string; cls: string; hint?: string; mod?: boolean };

// « [12:00:01] [Server thread/INFO]: message » (format des serveurs Minecraft)
const RE = /^\[(\d\d:\d\d:\d\d)\] \[([^\]]*?)\/?(INFO|WARN|ERROR|FATAL|DEBUG)?\]:? ?(.*)$/;

function parse(raw: string): Line {
  const l = split(raw);
  if (l.cls === 'ERROR' || l.cls === 'WARN' || !l.t) { // seules les alertes et les traces sont examinées
    const d = diagnose(raw);
    l.hint = d?.text; l.mod = d?.mod;
  }
  return l;
}

function split(raw: string): Line {
  if (raw.startsWith('> ')) return { t: '', lv: 'CMD', src: '', m: raw.slice(2), cls: 'CMD' };
  if (raw.startsWith('< ')) return { t: '', lv: 'RCON', src: '', m: raw.slice(2), cls: 'CRAFT' };
  if (raw.startsWith('! ')) return { t: '', lv: 'ERREUR', src: '', m: raw.slice(2), cls: 'ERROR' };
  const x = RE.exec(raw);
  if (!x) return { t: '', lv: '', src: '', m: raw, cls: /\b(ERROR|Exception)\b/.test(raw) ? 'ERROR' : /\bWARN/.test(raw) ? 'WARN' : '' };
  const lv = x[3] ?? '';
  return { t: x[1]!, lv, src: x[2] ?? '', m: x[4] ?? '', cls: lv === 'FATAL' ? 'ERROR' : lv };
}

type Filter = 'all' | 'warn' | 'err';

export function Console(props: { id: string; status: Status; canSend: boolean }) {
  let box!: HTMLDivElement;
  const up = () => isUp(props.status);
  let lines: Line[] = [];
  let epoch = 0;
  let last = 0; // numéro de la dernière ligne reçue
  const [tick, setTick] = createSignal(0); // une nouvelle valeur = nouvelles lignes
  const [top, setTop] = createSignal(0);
  const [height, setHeight] = createSignal(400);
  const [stick, setStick] = createSignal(true); // suit la fin tant qu'on n'a pas remonté
  const [filter, setFilter] = createSignal<Filter>('all');
  const [query, setQuery] = createSignal('');
  const [cmd, setCmd] = createSignal('');
  // erreurs connues repérées depuis le dernier lancement du serveur
  const [hints, setHints] = createSignal<string[]>([]);
  // ce que le serveur a compris de la console : il connaît les mods et leurs fichiers
  const issues = createMemo(() => (props.status.issues ?? []).map((i) => ({ text: issueText(i), done: i.kind === 'disabled' })));
  const known = () => [...issues(), ...hints().map((text) => ({ text, done: false }))];
  const [closed, setClosed] = createSignal<string[]>([]);
  const [sel, setSel] = createSignal(0);
  const [quiet, setQuiet] = createSignal(false); // propositions masquées (Échap, historique)
  const options = createMemo(() => (quiet() || !up() ? [] : suggest(cmd(), props.status.players?.names ?? [])));
  const accept = (t: string) => { setCmd(t + ' '); setSel(0); input.focus(); };
  let input!: HTMLInputElement;
  const history: string[] = [];
  let hpos = -1;

  // indices des lignes affichées (filtres) ; recalculé seulement si les lignes ou les filtres changent
  const view = createMemo(() => {
    tick();
    const f = filter(), q = query().trim().toLowerCase();
    if (f === 'all' && !q) return null; // pas de filtre : accès direct
    const out: number[] = [];
    for (let i = 0; i < lines.length; i++) {
      const l = lines[i]!;
      if (f === 'warn' && l.cls !== 'WARN' && l.cls !== 'ERROR') continue;
      if (f === 'err' && l.cls !== 'ERROR') continue;
      if (q && !l.m.toLowerCase().includes(q) && !l.src.toLowerCase().includes(q)) continue;
      out.push(i);
    }
    return out;
  });
  const count = () => { tick(); const v = view(); return v ? v.length : lines.length; };
  const rows = createMemo(() => {
    const n = count(), v = view();
    const from = Math.max(0, Math.floor(top() / ROW) - 8);
    const to = Math.min(n, Math.ceil((top() + height()) / ROW) + 8);
    const out: { i: number; l: Line }[] = [];
    for (let k = from; k < to; k++) out.push({ i: k, l: lines[v ? v[k]! : k]! });
    return out;
  });

  const toBottom = () => { box.scrollTop = box.scrollHeight; setTop(box.scrollTop); };

  onMount(() => {
    const ro = new ResizeObserver(() => { setHeight(box.clientHeight); if (stick()) toBottom(); });
    ro.observe(box);
    let raf = 0;
    const off = onLive((m) => {
      if (m.t !== 'logs' || m.id !== props.id) return;
      if (m.epoch !== epoch) { epoch = m.epoch as number; lines = []; last = 0; } // Craftarr a redémarré
      const seq = m.seq as number;
      const incoming = (m.lines as string[] | null) ?? [];
      for (let k = 0; k < incoming.length; k++) {
        if (seq + k <= last) continue; // déjà reçue (instantané + lot qui se chevauchent)
        const l = parse(incoming[k]!);
        lines.push(l);
        if (l.m.includes('Starting the Minecraft server...')) { setHints([]); setClosed([]); }
        else if (l.hint && !l.mod && !hints().includes(l.hint)) setHints([...hints(), l.hint].slice(-4));
      }
      last = Math.max(last, seq + incoming.length - 1);
      if (lines.length > MAX) lines = lines.slice(lines.length - MAX);
      // un seul rendu par image, même si plusieurs lots arrivent ensemble
      if (!raf) raf = requestAnimationFrame(() => { raf = 0; setTick((t) => t + 1); if (stick()) toBottom(); });
    });
    const unsub = subscribe(`srv:${props.id}:logs`, () => ({ epoch, after: last }));
    onCleanup(() => { off(); unsub(); ro.disconnect(); cancelAnimationFrame(raf); });
  });

  function onScroll() {
    // des lignes ont pu arriver avant cet événement : ne pas être tout en bas ne veut pas dire qu'on a remonté
    if (box.scrollTop + box.clientHeight >= box.scrollHeight - ROW) setStick(true);
    else if (box.scrollTop < top() - 1) setStick(false);
    setTop(box.scrollTop);
  }

  async function send(e: SubmitEvent) {
    e.preventDefault();
    const c = cmd().trim();
    if (!c) return;
    history.unshift(c);
    hpos = -1;
    setCmd('');
    setStick(true);
    const { error } = await api.POST('/api/servers/{id}/command', { params: { path: { id: props.id } }, body: { command: c } });
    if (error) {
      lines.push({ t: '', lv: 'ERREUR', src: '', m: problemMessage(error), cls: 'ERROR' });
      setTick((t) => t + 1);
      toBottom();
    }
  }

  function keys(e: KeyboardEvent) {
    const o = options();
    if (o.length && e.key === 'Tab' && !e.shiftKey) { e.preventDefault(); accept(o[Math.min(sel(), o.length - 1)]!.text); return; }
    if (o.length && e.key === 'Escape') { e.preventDefault(); setQuiet(true); return; }
    if (o.length && hpos < 0 && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) { e.preventDefault(); setSel((sel() + (e.key === 'ArrowDown' ? 1 : o.length - 1)) % o.length); return; }
    if (e.key === 'ArrowUp' || e.key === 'ArrowDown') setQuiet(true);
    if (e.key === 'ArrowUp' && hpos < history.length - 1) { hpos++; setCmd(history[hpos]!); e.preventDefault(); }
    else if (e.key === 'ArrowDown' && hpos >= 0) { hpos--; setCmd(hpos < 0 ? '' : history[hpos]!); e.preventDefault(); }
  }

  return (
    <section class="console">
      <div class="console-bar">
        <div class="seg">
          <For each={[['all', 'Tout'], ['warn', 'Alertes'], ['err', 'Erreurs']] as [Filter, string][]}>
            {([k, l]) => <button type="button" class={filter() === k ? 'on' : ''} onClick={() => { setFilter(k); setStick(true); queueMicrotask(toBottom); }}>{l}</button>}
          </For>
        </div>
        <div class="input-wrap">
          <Icon name="search" size="sm" />
          <input class="input" type="search" placeholder="Rechercher" aria-label="Rechercher dans la console" value={query()} onInput={(e) => setQuery(e.currentTarget.value)} />
        </div>
        <span class="live">
          <span class={`dot-state ${connected() ? 'ok' : 'idle'}`} />
          {connected() ? `${count()} lignes · en direct` : 'reconnexion…'}
        </span>
      </div>
      <For each={known().filter((h) => !closed().includes(h.text))}>{(h) => (
        <div class="console-hint" role="status"><Icon name={h.done ? 'check' : 'wand'} size="sm" /><span>{h.text}</span>
          <button class="btn ghost icon sm" type="button" aria-label="Masquer" onClick={() => setClosed([...closed(), h.text])}><Icon name="x" size="sm" /></button></div>
      )}</For>
      <div class="vscroll" ref={box} onScroll={onScroll} tabIndex={0} aria-label="Sortie de la console" role="log">
        <div class="spacer" style={{ height: `${count() * ROW}px` }}>
          <For each={rows()}>
            {(r) => (
              <div class={`ln ${r.l.cls}`} classList={{ known: !!r.l.hint }} title={r.l.hint} style={{ top: `${r.i * ROW}px` }}>
                <Show when={r.l.t}><span class="t">{r.l.t}</span></Show>
                <span class="lv">{r.l.lv}</span>
                <Show when={r.l.src}><span class="src">{r.l.src}</span></Show>
                <span class="m">{r.l.m.includes('§') ? <For each={styled(r.l.m)}>{(p) => <span class={p.c}>{p.t}</span>}</For> : r.l.m}</span>
              </div>
            )}
          </For>
        </div>
        <Show when={count() === 0}>
          <p class="console-empty faint">{up() ? 'En attente des premières lignes…' : 'Démarrez le serveur pour voir sa console.'}</p>
        </Show>
      </div>
      <Show when={!stick()}>
        <button class="btn sm jump" type="button" onClick={() => { setStick(true); toBottom(); }}><Icon name="chevD" size="sm" />Aller à la fin</button>
      </Show>
      <Show when={props.canSend} fallback={<div class="console-in faint"><span class="prompt">›</span><span>Lecture seule : il vous faut le droit « Console » pour envoyer des commandes.</span></div>}>
      <form class="console-in" onSubmit={send}>
        <span class="prompt">›</span>
        <Show when={options().length}>
          <div class="suggest" id="cmd-options" role="listbox" aria-label="Propositions">
            <For each={options()}>{(o, i) => (
              <div role="option" id={`cmd-opt-${i()}`} aria-selected={i() === sel()} classList={{ sel: i() === sel() }} onMouseDown={(e) => { e.preventDefault(); accept(o.text); }}>
                <b>{o.text}</b><span>{o.hint}</span></div>
            )}</For>
          </div>
        </Show>
        <input ref={input} value={cmd()} onInput={(e) => { setCmd(e.currentTarget.value); setSel(0); setQuiet(false); hpos = -1; }} role="combobox" aria-expanded={options().length > 0} aria-controls="cmd-options"
          aria-activedescendant={options().length ? `cmd-opt-${sel()}` : undefined} onKeyDown={keys} disabled={!up()} autocomplete="off" spellcheck={false}
          aria-label="Commande" maxLength={1446}
          placeholder={up() ? 'Commande : Tab complète, ↑ rappelle les précédentes' : 'Serveur arrêté : les commandes sont indisponibles'} />
        <span class="faint mono rcon">RCON · {props.status.state === 'running' ? 'prêt' : up() ? 'démarrage' : 'hors ligne'}</span>
      </form>
      </Show>
    </section>
  );
}
