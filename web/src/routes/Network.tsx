/* Réglages d'un serveur : veille, sous-domaine et modules (carte, Bedrock, voix). Chaque changement s'applique seul. */
import { For, Show, createResource, createSignal, onCleanup } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { can, putServer, type ServerDTO } from '../lib/fleet';
import { isAdmin } from '../lib/session';
import { activeTask, applyTask, onTask } from '../lib/tasks';
import { copyText, toast, val } from '../ui/bits';
import { Icon } from '../ui/Icon';
import type { IconName } from '../ui/icons-data';

type Addon = components['schemas']['Addon'];
const INFO: Record<string, { label: string; hint: string; icon: IconName }> = {
  map: { label: 'Carte en ligne', hint: 'BlueMap : le monde en 3D dans le navigateur. Elle se dessine peu à peu et demande du processeur au début. Toute personne qui a l’adresse peut la voir.', icon: 'world' },
  bedrock: { label: 'Joueurs Bedrock', hint: 'Geyser : consoles, téléphones et Windows peuvent rejoindre ce serveur Java. Sur Paper et Purpur, ViaVersion est ajouté aussi : il accepte les versions plus récentes du jeu.', icon: 'globe' },
  voice: { label: 'Discussion vocale', hint: 'Simple Voice Chat : les joueurs qui ont aussi le mod se parlent selon la distance.', icon: 'bell' },
};

export function Network(props: { s: ServerDTO }) {
  const id = () => props.s.id;
  const x = () => props.s.extras;
  const ro = () => !can(props.s, 'settings');
  const [res, { refetch }] = createResource(id, async (k) => {
    const { data, error } = await api.GET('/api/servers/{id}/addons', { params: { path: { id: k } } });
    if (error) throw new Error(problemMessage(error));
    return data.addons ?? [];
  });
  onCleanup(onTask(async (t) => {
    if (t.serverId !== id() || t.kind !== 'module.update' || (t.state !== 'succeeded' && t.state !== 'failed')) return;
    void refetch();
    const { data } = await api.GET('/api/servers/{id}', { params: { path: { id: id() } } });
    if (data) putServer(data);
  }));
  async function patch(body: components['schemas']['UpdateServerInputBody']) {
    const { data, error } = await api.PATCH('/api/servers/{id}', { params: { path: { id: id() } }, body });
    if (error) return toast(problemMessage(error), true);
    putServer(data);
    toast(data.status.restartNeeded ? 'Enregistré · s’appliquera au prochain redémarrage' : 'Enregistré');
  }
  async function set(a: Addon, enabled: boolean, more: { port?: number; floodgate?: boolean; hosts?: string } = {}) {
    const { data, error } = await api.PUT('/api/servers/{id}/addons/{key}', { params: { path: { id: id(), key: a.key } }, body: { enabled, floodgate: a.floodgate, hosts: a.hosts, ...more } });
    if (error) return toast(problemMessage(error), true);
    applyTask(data);
  }
  const [sub, setSub] = createSignal<string>();
  const domain = () => props.s.address?.replace(/^[^.]+\./, '');
  const locked = () => !can(props.s, 'content') || !!activeTask(id()) || props.s.status.state === 'provisioning';
  const up = () => ['running', 'starting'].includes(props.s.status.state);
  // adresse IP tapée pour ouvrir Craftarr : c'est aussi celle du serveur Bedrock sur le réseau local
  const lan = () => (/^(?!127\.)\d+(\.\d+){3}$/.test(location.hostname) ? location.hostname : '');
  const link = (a: Addon) => (a.key === 'map' ? `http://${location.hostname}:${a.port}` : `${location.hostname}:${a.port}`);

  return (
    <section class="set-sec" id="sec-network">
      <h2>Réseau et modules</h2><p>Veille, adresse et fonctions ajoutées au serveur. Chaque changement est enregistré aussitôt.</p>
      <div class="panel panel-b">
        <div class="field">
          <div><label>Veille</label><div class="hint">{x().sleepMode === 'stop' ? 'Sans joueurs, le serveur s’arrête et libère sa mémoire. Il se relance depuis Craftarr, ou à la connexion d’un joueur si le routeur de sous-domaines est actif.'
            : x().sleepMode === 'pause' ? 'Sans joueurs, Java est figé : aucun calcul, mais la mémoire reste occupée. Le serveur repart dès qu’un joueur se connecte.' : 'Le serveur tourne en permanence, même vide.'}</div></div>
          <div class="ctl col gap-6">
            <div class="seg" role="radiogroup" aria-label="Veille">
              <For each={[['', 'Jamais'], ['pause', 'Figer'], ['stop', 'Arrêter']] as const}>{([k, l]) => (
                <button type="button" role="radio" aria-checked={x().sleepMode === k} class={x().sleepMode === k ? 'on' : ''} disabled={ro()}
                  onClick={() => void patch({ sleepMode: k, ...(k && !x().sleepMinutes ? { sleepMinutes: 10 } : {}) })}>{l}</button>
              )}</For>
            </div>
            <Show when={x().sleepMode}>
              <label class="row">après <input class="input mono set-num" type="number" min={1} max={1440} value={x().sleepMinutes || 10} disabled={ro()}
                onChange={(e) => void patch({ sleepMinutes: Math.min(1440, Math.max(1, Number(e.currentTarget.value) || 10)) })} /> minutes sans joueur</label>
            </Show>
          </div>
        </div>
        <div class="field">
          <div><label for="nw-sub">Sous-domaine</label><div class="hint">{props.s.address ? 'Adresse à donner aux joueurs, sans numéro de port à retenir.' : 'Inactif : un administrateur peut activer le routeur dans les réglages de l’instance.'}</div></div>
          <div class="ctl">
            <Show when={props.s.address} fallback={<span class="faint">{location.hostname}:{props.s.port}</span>}>
              <form class="row wrap" onSubmit={(e) => { e.preventDefault(); void patch({ subdomain: (sub() ?? '').trim().toLowerCase() }).then(() => setSub()); }}>
                <input id="nw-sub" class="input mono nw-sub" maxLength={63} value={sub() ?? x().subdomain} placeholder={props.s.slug} disabled={ro()} onInput={(e) => setSub(e.currentTarget.value)} />
                <span class="mono faint">.{domain()}</span>
                <Show when={sub() !== undefined}><button class="btn primary sm" type="submit">Enregistrer</button></Show>
              </form>
            </Show>
          </div>
        </div>
        <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>
        <For each={(val(res) ?? []).filter((a) => INFO[a.key])}>{(a) => (
          <div class="field">
            <div><label>{INFO[a.key]!.label}</label><div class="hint">{a.supported ? INFO[a.key]!.hint : a.reason}</div></div>
            <div class="ctl col gap-6">
              <Show when={a.supported} fallback={<span class="faint">Indisponible</span>}>
                <div class="row wrap">
                  <button type="button" class={`switch${a.enabled ? ' on' : ''}`} role="switch" aria-checked={a.enabled} aria-label={INFO[a.key]!.label} disabled={locked()}
                    onClick={() => void set(a, !a.enabled, a.key === 'bedrock' && !a.enabled ? { floodgate: true, hosts: a.hosts || lan() } : {})} />
                  <Show when={a.enabled} fallback={<span class="faint">{a.installed ? 'Mod présent, port non publié' : up() ? 'Le serveur sera redémarré' : ''}</span>}>
                    <Show when={a.key === 'map'} fallback={<button class="addr" type="button" title="Copier l’adresse" onClick={() => void copyText(link(a))}>{link(a)}<Icon name="copy" size="xs" /></button>}>
                      <a class="btn sm" href={link(a)} target="_blank" rel="noopener noreferrer"><Icon name="world" size="sm" />Ouvrir la carte</a>
                    </Show>
                  </Show>
                </div>
                <Show when={a.enabled && a.key === 'bedrock'}>
                  <label class="check"><input type="checkbox" checked={a.floodgate} disabled={locked()} onChange={(e) => void set(a, true, { floodgate: e.currentTarget.checked })} /> Accepter les joueurs sans compte Java (Floodgate)</label>
                  <label class="col gap-3"><span>Adresses annoncées</span>
                    <input class="input mono" maxLength={300} value={a.hosts} placeholder="192.168.1.20, jeu.exemple.fr" disabled={locked()} onChange={(e) => void set(a, true, { hosts: e.currentTarget.value.trim() })} />
                    <span class="faint nw-hint">Les adresses par lesquelles les joueurs atteignent cette machine : locale, et publique pour ceux de l’extérieur. Vide : seulement l’adresse publique, détectée.</span></label>
                </Show>
                <Show when={a.enabled && isAdmin()}>
                  <label class="row">{a.key === 'map' ? 'Port TCP' : a.key === 'bedrock' ? 'Port TCP et UDP' : 'Port UDP'} <input class="input mono set-num" type="number" min={1024} max={65535} value={a.port} disabled={locked()}
                    onChange={(e) => { const p = Number(e.currentTarget.value); if (p >= 1024 && p <= 65535 && p !== a.port) void set(a, true, { port: p }); else e.currentTarget.value = String(a.port); }} /></label>
                </Show>
              </Show>
            </div>
          </div>
        )}</For>
      </div>
    </section>
  );
}
