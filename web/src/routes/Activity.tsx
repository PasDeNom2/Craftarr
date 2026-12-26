/* Journal d'activité : qui a fait quoi, quand, d'où. Filtres (recherche, auteur, famille, période),
   pagination, export CSV avec les mêmes filtres. Hors administrateurs : ses propres actions seulement. */
import { For, Show, createEffect, createSignal, on } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { isAdmin } from '../lib/session';
import { toast } from '../ui/bits';
import { Icon } from '../ui/Icon';

type Entry = components['schemas']['ActivityEntry'];

const FAMILIES: Record<string, string> = {
  auth: 'Connexions', user: 'Comptes', access: 'Accès', key: 'Clés d’API', server: 'Serveurs', backup: 'Sauvegardes',
  file: 'Fichiers', mod: 'Mods', pack: 'Modpacks', player: 'Joueurs', automation: 'Automatisations', webhook: 'Notifications',
  settings: 'Réglages', activity: 'Journal', v1: 'Reprise v1', world: 'Monde', profile: 'Profils', pregen: 'Prégénération',
  offsite: 'Hors site', storage: 'Stockage', module: 'Modules', network: 'Réseau', source: 'Sources', instance: 'Mises à jour', log: 'Partages',
  profiler: 'Analyses',
};
const LABELS: Record<string, string> = {
  'auth.login': 'Connexion', 'auth.login_failed': 'Échec de connexion', 'auth.mfa_failed': 'Code de vérification refusé',
  'auth.password_reset': 'Mot de passe réinitialisé (ligne de commande)', 'auth.setup': 'Création de l’instance', 'instance.update': 'Mise à jour de Craftarr', 'auth.password_change': 'Mot de passe changé', 'auth.2fa_enable': 'Double authentification activée',
  'auth.2fa_disable': 'Double authentification désactivée', 'auth.2fa_recovery': 'Nouveaux codes de secours',
  'user.create': 'Compte créé', 'user.delete': 'Compte supprimé', 'user.role': 'Rôle changé', 'user.disable': 'Compte désactivé',
  'user.enable': 'Compte réactivé', 'user.password_reset': 'Mot de passe régénéré', 'user.2fa_reset': 'Double authentification retirée',
  'access.grant': 'Accès accordé', 'access.revoke': 'Accès retiré', 'key.create': 'Clé créée', 'key.revoke': 'Clé révoquée',
  'server.create': 'Serveur créé', 'server.delete': 'Serveur supprimé', 'server.update': 'Serveur modifié', 'server.command': 'Commande',
  'server.start': 'Démarrage', 'server.stop': 'Arrêt', 'server.restart': 'Redémarrage', 'server.kill': 'Arrêt forcé',
  'backup.create': 'Sauvegarde', 'backup.delete': 'Sauvegarde supprimée', 'backup.restore': 'Restauration', 'backup.export': 'Sauvegarde téléchargée',
  'backup.policy': 'Fréquence des sauvegardes', 'file.write': 'Fichier modifié', 'file.upload': 'Fichier déposé',
  'mod.add': 'Mod ajouté', 'mod.remove': 'Mod retiré', 'pack.install': 'Modpack installé', 'pack.update': 'Modpack mis à jour',
  'automation.create': 'Automatisation créée', 'automation.update': 'Automatisation modifiée', 'automation.delete': 'Automatisation supprimée',
  'webhook.create': 'Webhook ajouté', 'webhook.update': 'Webhook modifié', 'webhook.delete': 'Webhook supprimé',
  'settings.curseforge_key': 'Clé CurseForge', 'activity.export': 'Journal exporté', 'v1.import': 'Reprise de la v1',
  'world.import': 'Monde importé', 'world.download': 'Monde téléchargé', 'profile.create': 'Profil créé', 'profile.switch': 'Profil activé',
  'profile.delete': 'Profil supprimé', 'pregen.update': 'Prégénération réglée', 'offsite.update': 'Dépôt hors site configuré',
  'offsite.delete': 'Dépôt hors site oublié', 'offsite.send': 'Envoi hors site', 'offsite.fetch': 'Sauvegarde rapatriée',
  'backup.pin': 'Sauvegarde épinglée', 'backup.unpin': 'Sauvegarde libérée', 'backup.check': 'Dépôt de sauvegardes vérifié',
  'file.mkdir': 'Dossier créé', 'file.rename': 'Fichier renommé', 'file.move': 'Fichier déplacé', 'file.copy': 'Fichier copié', 'file.delete': 'Fichier supprimé',
  'file.unzip': 'Archive extraite', 'mod.enable': 'Mod activé', 'mod.disable': 'Mod désactivé', 'mod.update': 'Mods mis à jour', 'mod.upload': 'Mod déposé', 'pack.deposit': 'Fichier du modpack déposé',
  'pack.repair': 'Installation réparée', 'player.op': 'Opérateur nommé', 'player.deop': 'Opérateur retiré', 'player.whitelist': 'Ajout à la liste blanche',
  'player.unwhitelist': 'Retrait de la liste blanche', 'player.kick': 'Joueur expulsé', 'player.ban': 'Joueur banni', 'player.pardon': 'Joueur gracié',
  'player.nbt': 'Données de joueur modifiées', 'world.nbt': 'Données du monde modifiées', 'network.update': 'Réseau configuré', 'module.update': 'Module réglé',
  'source.create': 'Source ajoutée', 'source.update': 'Source modifiée', 'source.delete': 'Source supprimée', 'log.share': 'Journal partagé (mclo.gs)',
  'profiler.run': 'Analyse Spark', 'server.icon': 'Icône du serveur changée',
  'storage.cleanup': 'Restes nettoyés', 'storage.purge': 'Fichiers d’un serveur supprimé effacés',
};
const BAD = new Set(['auth.login_failed', 'auth.mfa_failed']);
const label = (a: string) => LABELS[a] ?? a;
const family = (a: string) => a.split('.')[0] ?? a;
const PERIODS: { k: string; label: string; ms: number }[] = [
  { k: 'all', label: 'Tout', ms: 0 }, { k: '24h', label: '24 h', ms: 864e5 }, { k: '7d', label: '7 jours', ms: 7 * 864e5 }, { k: '30d', label: '30 jours', ms: 30 * 864e5 },
];
const time = (ms: number) => new Date(ms).toLocaleString('fr-FR', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit', second: '2-digit' });
const dayKey = (ms: number) => new Date(ms).toLocaleDateString('fr-FR', { weekday: 'long', day: 'numeric', month: 'long', year: 'numeric' });

export function Activity() {
  const [q, setQ] = createSignal('');
  const [actor, setActor] = createSignal('');
  const [fams, setFams] = createSignal<string[]>([]);
  const [period, setPeriod] = createSignal('7d');
  const [entries, setEntries] = createSignal<Entry[]>([]);
  const [next, setNext] = createSignal<number>();
  const [actors, setActors] = createSignal<string[]>([]);
  const [families, setFamilies] = createSignal<string[]>([]);
  const [loading, setLoading] = createSignal(false);
  const [err, setErr] = createSignal('');

  const filter = () => {
    const p = PERIODS.find((x) => x.k === period())!;
    return {
      q: q().trim() || undefined, actor: actor() || undefined,
      action: fams().length ? fams().map((f) => `${f}.`) : undefined,
      from: p.ms ? Date.now() - p.ms : undefined,
    };
  };
  let seq = 0;
  async function load(more = false) {
    const id = ++seq;
    setLoading(true);
    const { data, error } = await api.GET('/api/activity', {
      params: { query: { ...filter(), before: more ? next() : undefined, limit: 100 } },
      querySerializer: { array: { style: 'form', explode: false } }, // action=a,b (format attendu par l'API)
    });
    if (id !== seq) return;
    setLoading(false);
    if (error) return setErr(problemMessage(error));
    setErr('');
    setEntries(more ? [...entries(), ...(data.entries ?? [])] : data.entries ?? []);
    setNext(data.next || undefined);
    if (!more) { setActors(data.actors ?? []); setFamilies(data.families ?? []); }
  }
  // recherche différée pendant la frappe ; filtres immédiats
  let t: number | undefined;
  createEffect(on([actor, fams, period], () => void load(), { defer: false }));
  createEffect(on(q, () => { clearTimeout(t); t = window.setTimeout(() => void load(), 300); }, { defer: true }));

  const csvHref = () => {
    const f = filter();
    const p = new URLSearchParams();
    if (f.q) p.set('q', f.q);
    if (f.actor) p.set('actor', f.actor);
    if (f.action) p.set('action', f.action.join(','));
    if (f.from) p.set('from', String(Math.floor(f.from)));
    return `/api/activity.csv${p.size ? `?${p}` : ''}`;
  };
  const toggleFam = (f: string) => setFams(fams().includes(f) ? fams().filter((x) => x !== f) : [...fams(), f]);
  const grouped = () => {
    const out: { day: string; items: Entry[] }[] = [];
    for (const e of entries()) {
      const d = dayKey(e.at);
      if (out.at(-1)?.day !== d) out.push({ day: d, items: [] });
      out.at(-1)!.items.push(e);
    }
    return out;
  };

  return (
    <>
      <div class="page-h">
        <div><h1>Activité</h1><p class="lede">{isAdmin() ? 'Tout ce qui s’est passé sur l’instance : connexions, actions sur les serveurs, automatisations.' : 'Vos actions sur l’instance.'}</p></div>
        <a class="btn right" href={csvHref()} download="" onClick={() => toast('Export CSV · 10 000 entrées au plus')}><Icon name="download" size="sm" />Exporter (CSV)</a>
      </div>
      <section class="panel">
        <div class="panel-b col gap-10">
          <div class="row wrap act-filters">
            <div class="input-wrap grow"><Icon name="search" size="sm" />
              <input class="input" type="search" placeholder="Rechercher (auteur, action, cible, détail)" value={q()} onInput={(e) => setQ(e.currentTarget.value)} aria-label="Rechercher" />
            </div>
            <Show when={isAdmin()}>
              <select class="input" value={actor()} onChange={(e) => setActor(e.currentTarget.value)} aria-label="Auteur">
                <option value="">Tous les auteurs</option>
                <For each={actors()}>{(a) => <option value={a}>{a}</option>}</For>
              </select>
            </Show>
            <div class="seg" role="radiogroup" aria-label="Période">
              <For each={PERIODS}>{(p) => <button type="button" role="radio" aria-checked={period() === p.k} class={period() === p.k ? 'on' : ''} onClick={() => setPeriod(p.k)}>{p.label}</button>}</For>
            </div>
          </div>
          <Show when={families().length > 1}>
            <div class="chips">
              <For each={families()}>{(f) => (
                <button type="button" class="chip" classList={{ on: fams().includes(f) }} aria-pressed={fams().includes(f)} onClick={() => toggleFam(f)}>{FAMILIES[f] ?? f}</button>
              )}</For>
              <Show when={fams().length}><button type="button" class="linkish" onClick={() => setFams([])}>Effacer</button></Show>
            </div>
          </Show>
          <Show when={err()}><div class="note err">{err()}</div></Show>
          <Show when={!loading() && !entries().length && !err()}><p class="faint act-empty">Rien sur cette période avec ces filtres.</p></Show>
          <For each={grouped()}>{(g) => (
            <div class="act-day">
              <h3>{g.day}</h3>
              <ul class="act-list">
                <For each={g.items}>{(e) => (
                  <li classList={{ bad: BAD.has(e.action) }}>
                    <span class="act-t mono faint">{time(e.at).split(' ').at(-1)}</span>
                    <span class={`act-f f-${family(e.action)}`}>{FAMILIES[family(e.action)] ?? family(e.action)}</span>
                    <span class="act-main">
                      <strong>{e.actor || 'anonyme'}</strong> · {label(e.action)}
                      <Show when={e.target}> · <span class="mono">{e.target}</span></Show>
                      <Show when={e.detail}><span class="faint act-d" title={e.detail}> — {e.detail}</span></Show>
                    </span>
                    <Show when={e.ip}><span class="act-ip mono faint" title="Adresse IP">{e.ip}</span></Show>
                  </li>
                )}</For>
              </ul>
            </div>
          )}</For>
          <Show when={next()}>
            <button class="btn" disabled={loading()} onClick={() => void load(true)}>{loading() ? 'Chargement…' : 'Plus ancien'}</button>
          </Show>
        </div>
      </section>
    </>
  );
}
