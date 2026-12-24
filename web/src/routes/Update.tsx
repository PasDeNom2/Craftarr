/* Réglages : version de Craftarr et mise à jour en un clic. */
import { For, Show, createSignal } from 'solid-js';
import { checkUpdate, startUpdate, update, waiting } from '../lib/update';
import { ConfirmButton, toast } from '../ui/bits';
import { Icon } from '../ui/Icon';

const STEPS: [string, string][] = [['prepare', 'Préparation'], ['download', 'Téléchargement'], ['build', 'Construction (quelques minutes)'], ['restart', 'Redémarrage de Craftarr']];
const WHY: Record<string, string> = {
  local_changes: 'Des fichiers de Craftarr ont été modifiés sur cette machine : ils auraient été écrasés.',
  diverged: 'Le code installé ne vient pas de la version officielle.',
  custom_compose: 'Cette installation utilise ses propres fichiers Compose.',
  layout: 'Le dossier d’installation n’a pas la forme attendue.',
  download: 'Le téléchargement a échoué : vérifiez la connexion de la machine.',
  build: 'La construction de la nouvelle version a échoué.',
  start: 'La nouvelle version n’a pas démarré.',
  helper: 'Le conteneur de mise à jour n’a pas pu démarrer.',
  interrupted: 'La mise à jour a été interrompue.',
};

export function UpdatePanel() {
  const [busy, setBusy] = createSignal(false);
  const job = () => update()?.job;
  const running = () => job()?.state === 'running';
  const failed = () => job()?.state === 'failed' && job()!.to === update()!.latest;
  const at = () => STEPS.findIndex(([k]) => k === job()?.step);
  const day = (d: string) => new Date(d).toLocaleDateString('fr-FR', { day: 'numeric', month: 'long', year: 'numeric' });
  const go = async (f: () => Promise<string | undefined>, ok?: () => string | undefined) => {
    setBusy(true);
    const err = await f();
    setBusy(false);
    if (err) toast(err, true);
    else { const m = ok?.(); if (m) toast(m); }
  };
  const Log = () => <Show when={update()?.log?.length}><details><summary>Journal</summary><pre class="upd-log mono">{update()!.log!.join('\n')}</pre></details></Show>;
  return (
    <div class="panel panel-b col gap-10">
      <Show when={update()} fallback={<p class="faint">Chargement…</p>}>{(u) => (
        <>
          <div class="row wrap"><strong>Craftarr <span class="mono">{u().current}</span></strong>
            <Show when={u().available && !running()} fallback={<Show when={!running()}><span class="faint">{u().checkFailed ? 'Impossible de joindre GitHub pour l’instant.' : 'À jour'}</span></Show>}>
              <span class="tag ok">Version {u().latest} disponible</span></Show>
            <Show when={!running()}><button class="btn ghost sm right" type="button" disabled={busy()} onClick={() => void go(checkUpdate, () => (update()!.available ? undefined : 'Craftarr est à jour'))}><Icon name="restart" size="sm" />Vérifier</button></Show></div>
          <Show when={u().latest}>
            <div class="row wrap faint"><span>Dernière release : <span class="mono">{u().latest}</span>{u().publishedAt ? `, publiée le ${day(u().publishedAt)}` : ''}</span>
              <Show when={u().url}><a class="linkish" href={u().url} target="_blank" rel="noopener noreferrer">Voir sur GitHub</a></Show></div>
          </Show>
          <Show when={u().notes && !u().available && !running()}><details><summary>Nouveautés de la version {u().latest}</summary><div class="upd-notes">{u().notes}</div></details></Show>
          <Show when={running()}>
            <ol class="upd-steps" aria-live="polite"><For each={STEPS}>{([, l], i) => <li class={i() < at() ? 'done' : i() === at() ? 'now' : ''} aria-current={i() === at() ? 'step' : undefined}>{l}</li>}</For></ol>
            <p class="faint">{waiting() ? 'Craftarr redémarre, la page se rechargera toute seule.' : 'Vos serveurs Minecraft continuent de tourner. Vous pouvez quitter cette page.'}</p>
            <Log />
          </Show>
          <Show when={failed() && u().available}>
            <div class="note err" role="alert">{WHY[job()!.code] ?? 'La mise à jour n’a pas abouti.'} {job()!.rolledBack ? 'L’ancienne version est toujours en service.' : 'Vérifiez l’état de Craftarr sur la machine.'}</div>
            <Log />
          </Show>
          <Show when={u().available && !running()}>
            <Show when={u().notes}><div class="upd-notes">{u().notes}</div></Show>
            <Show when={!u().unsupported} fallback={<p class="faint">{u().unsupported} Pour la mettre à jour, lancez sur la machine : <span class="mono">git pull && ./setup.sh</span></p>}>
              <div class="row wrap"><span class="faint">La nouvelle version est préparée pendant que Craftarr tourne ; seule l’interface s’interrompt quelques secondes.</span>
                <span class="right"><ConfirmButton label={failed() ? 'Réessayer' : 'Mettre à jour'} confirm="Mettre à jour maintenant" icon="download" primary disabled={busy()} onConfirm={() => void go(startUpdate)} /></span></div>
            </Show>
          </Show>
        </>
      )}</Show>
    </div>
  );
}
