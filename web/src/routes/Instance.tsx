/* Réglages de l'instance : mon compte (mot de passe), mes clés d'API, et pour les administrateurs les
   comptes et leurs droits serveur par serveur. Mots de passe générés et clés ne s'affichent qu'une fois. */
import { useLocation } from '@solidjs/router';
import { For, Show, createEffect, createResource, createSignal, onCleanup, onMount } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { order, servers } from '../lib/fleet';
import { auth, isAdmin, refreshAuth } from '../lib/session';
import { ConfirmButton, copyText, fmtBytes, toast, val } from '../ui/bits';
import { DotBar } from '../ui/fx';
import { Display, RouterPanel, Sources } from './InstanceMore';
import { UpdatePanel } from './Update';
import { Icon } from '../ui/Icon';
import type { IconName } from '../ui/icons-data';

type User = components['schemas']['UserDTO'];
type Key = components['schemas']['KeyDTO'];
type PermInfo = components['schemas']['PermInfo'];

const day = (ms: number) => new Date(ms).toLocaleDateString('fr-FR', { day: 'numeric', month: 'short', year: 'numeric' });
const PRESETS: { label: string; perms: string[] }[] = [
  { label: 'Lecture', perms: [] },
  { label: 'Modération', perms: ['control', 'players', 'backup'] },
  { label: 'Gestion', perms: ['control', 'console', 'players', 'backup', 'restore', 'files.read', 'files.write', 'content', 'settings'] },
];

/** Secret affiché une seule fois, avec copie. */
function Reveal(props: { title: string; value: string; hint: string; onClose: () => void }) {
  return (
    <div class="reveal">
      <div class="row"><Icon name="key" size="sm" /><strong>{props.title}</strong></div>
      <div class="row reveal-v">
        <code class="mono grow" tabindex="0">{props.value}</code>
        <button class="btn sm" onClick={() => void copyText(props.value)}><Icon name="copy" size="sm" />Copier</button>
      </div>
      <p class="faint">{props.hint}</p>
      <div class="row"><button class="btn sm right" onClick={() => props.onClose()}>C’est noté</button></div>
    </div>
  );
}

function Password() {
  const [cur, setCur] = createSignal('');
  const [next, setNext] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  async function submit(e: SubmitEvent) {
    e.preventDefault();
    setBusy(true);
    const { error } = await api.PUT('/api/me/password', { body: { current: cur(), next: next() } });
    setBusy(false);
    if (error) return toast(problemMessage(error), true);
    setCur(''); setNext('');
    toast('Mot de passe changé · vos autres sessions sont fermées');
  }
  const me = () => { const a = auth(); return a.kind === 'user' ? a.me : undefined; };
  return (
    <div class="panel panel-b">
      <div class="field">
        <div><label>Compte</label><div class="hint">Nom de connexion et rôle.</div></div>
        <div class="ctl"><div class="row"><span class="mono">{me()?.username}</span><span class="tag">{me()?.role === 'admin' ? 'Administrateur' : 'Utilisateur'}</span></div></div>
      </div>
      <form class="field" onSubmit={submit}>
        <div><label for="pw-cur">Mot de passe</label><div class="hint">10 caractères au moins. Les autres sessions sont fermées.</div></div>
        <div class="ctl col gap-6">
          <input id="pw-cur" class="input" type="password" autocomplete="current-password" placeholder="Mot de passe actuel" value={cur()} onInput={(e) => setCur(e.currentTarget.value)} />
          <input class="input" type="password" autocomplete="new-password" placeholder="Nouveau mot de passe" aria-label="Nouveau mot de passe" value={next()} onInput={(e) => setNext(e.currentTarget.value)} />
          <button class="btn primary sm" type="submit" disabled={busy() || !cur() || !next()}>Changer</button>
        </div>
      </form>
    </div>
  );
}

/** QR code dessiné à partir des modules renvoyés par l'API (aucune image ni script externe). */
function QR(props: { rows: string[] }) {
  const n = () => props.rows.length;
  const path = () => props.rows.map((r, y) => [...r].map((c, x) => (c === '1' ? `M${x + 4} ${y + 4}h1v1h-1z` : '')).join('')).join('');
  return (
    <svg class="qr" viewBox={`0 0 ${n() + 8} ${n() + 8}`} role="img" aria-label="QR code à scanner avec l’application d’authentification" shape-rendering="crispEdges">
      <rect width="100%" height="100%" fill="#fff" /><path d={path()} fill="#000" />
    </svg>
  );
}

/** Codes de secours affichés une seule fois : copie et téléchargement. */
function Codes(props: { codes: string[]; onClose: () => void }) {
  const text = () => `Codes de secours Craftarr (${location.host}) — chacun ne sert qu’une fois\n\n${props.codes.join('\n')}\n`;
  const download = () => {
    const a = document.createElement('a');
    a.href = URL.createObjectURL(new Blob([text()], { type: 'text/plain' }));
    a.download = 'craftarr-codes-de-secours.txt';
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  };
  return (
    <div class="reveal">
      <div class="row"><Icon name="shield" size="sm" /><strong>Codes de secours</strong></div>
      <ul class="codes mono">{props.codes.map((c) => <li>{c}</li>)}</ul>
      <p class="faint">Gardez-les en lieu sûr : ils remplacent l’application si vous perdez votre téléphone. Ils ne seront plus affichés.</p>
      <div class="row">
        <button class="btn sm" onClick={() => void copyText(text(), 'Codes copiés')}><Icon name="copy" size="sm" />Copier</button>
        <button class="btn sm" onClick={download}><Icon name="download" size="sm" />Télécharger</button>
        <button class="btn sm right" onClick={() => props.onClose()}>C’est noté</button>
      </div>
    </div>
  );
}

function TwoFactor() {
  const [st, { refetch }] = createResource(async () => {
    const { data, error } = await api.GET('/api/me/2fa');
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const [step, setStep] = createSignal<'' | 'password' | 'scan' | 'disable' | 'renew'>('');
  const [pw, setPw] = createSignal('');
  const [code, setCode] = createSignal('');
  const [setup, setSetup] = createSignal<{ secret: string; uri: string; qr: string[] }>();
  const [codes, setCodes] = createSignal<string[]>();
  const [busy, setBusy] = createSignal(false);
  const reset = () => { setStep(''); setPw(''); setCode(''); setSetup(); };
  const done = () => { void refetch(); void refreshAuth(); };

  async function prepare(e: SubmitEvent) {
    e.preventDefault();
    setBusy(true);
    const { data, error } = await api.POST('/api/me/2fa/setup', { body: { password: pw() } });
    setBusy(false);
    if (error) return toast(problemMessage(error), true);
    setPw(''); setSetup({ secret: data.secret, uri: data.uri, qr: data.qr ?? [] }); setStep('scan');
  }
  async function enable(e: SubmitEvent) {
    e.preventDefault();
    setBusy(true);
    const { data, error } = await api.POST('/api/me/2fa/enable', { body: { code: code().trim() } });
    setBusy(false);
    if (error) { setCode(''); return toast(problemMessage(error), true); }
    reset(); setCodes(data.recoveryCodes ?? []); done();
    toast('Double authentification activée · vos autres sessions sont fermées');
  }
  async function disable(e: SubmitEvent) {
    e.preventDefault();
    setBusy(true);
    const { error } = await api.POST('/api/me/2fa/disable', { body: { password: pw(), code: code().trim() } });
    setBusy(false);
    if (error) return toast(problemMessage(error), true);
    reset(); done();
    toast('Double authentification désactivée');
  }
  async function renew(e: SubmitEvent) {
    e.preventDefault();
    setBusy(true);
    const { data, error } = await api.POST('/api/me/2fa/recovery', { body: { password: pw() } });
    setBusy(false);
    if (error) return toast(problemMessage(error), true);
    reset(); setCodes(data.recoveryCodes ?? []); void refetch();
  }
  const pwField = (label: string) => (
    <input class="input" type="password" autocomplete="current-password" placeholder="Mot de passe" aria-label={label} value={pw()} onInput={(e) => setPw(e.currentTarget.value)} />
  );
  return (
    <div class="panel panel-b col gap-10">
      <Show when={codes()}><Codes codes={codes()!} onClose={() => setCodes()} /></Show>
      <Show when={st.error}><div class="note err">{String(st.error?.message ?? st.error)}</div></Show>
      <Show when={val(st) && !val(st)!.available}><div class="note">Indisponible : la clé de chiffrement de l’instance est absente.</div></Show>
      <Show when={val(st)}>
        <div class="field">
          <div><label>État</label><div class="hint">Un code de votre téléphone est demandé après le mot de passe.</div></div>
          <div class="ctl col gap-6">
            <div class="row">
              <span class={`tag${val(st)!.enabled ? ' ok' : ''}`}>{val(st)!.enabled ? 'Active' : 'Inactive'}</span>
              <Show when={val(st)!.enabled}>
                <span class={val(st)!.recoveryLeft <= 2 ? 'warn-t' : 'faint'}>{val(st)!.recoveryLeft} code{val(st)!.recoveryLeft > 1 ? 's' : ''} de secours restant{val(st)!.recoveryLeft > 1 ? 's' : ''}</span>
              </Show>
            </div>
            <Show when={!step()}>
              <div class="row wrap">
                <Show when={!val(st)!.enabled} fallback={<>
                  <button class="btn sm" onClick={() => setStep('renew')}><Icon name="restart" size="sm" />Nouveaux codes de secours</button>
                  <button class="btn ghost sm" onClick={() => setStep('disable')}>Désactiver</button>
                </>}>
                  <button class="btn primary sm" disabled={!val(st)!.available} onClick={() => setStep('password')}><Icon name="shield" size="sm" />Activer</button>
                </Show>
              </div>
            </Show>
          </div>
        </div>
      </Show>
      <Show when={step() === 'password'}>
        <form class="mfa-step" onSubmit={prepare}>
          <p>Confirmez votre mot de passe pour commencer.</p>
          <div class="row wrap">{pwField('Mot de passe')}
            <button class="btn primary sm" type="submit" disabled={busy() || !pw()}>Continuer</button>
            <button class="btn ghost sm" type="button" onClick={reset}>Annuler</button>
          </div>
        </form>
      </Show>
      <Show when={step() === 'scan' && setup()}>
        <form class="mfa-step mfa-scan" onSubmit={enable}>
          <QR rows={setup()!.qr} />
          <div class="col gap-6 grow">
            <p><strong>1.</strong> Scannez ce QR code avec une application d’authentification (Aegis, 2FAS, Google Authenticator, 1Password…).</p>
            <p class="faint">Pas de caméra ? Saisissez cette clé à la main : <code class="mono secret-k" tabindex="0">{setup()!.secret.replace(/(.{4})/g, '$1 ').trim()}</code></p>
            <p><strong>2.</strong> Entrez le code à 6 chiffres affiché.</p>
            <div class="row wrap">
              <input class="input mono auth-code" inputmode="numeric" autocomplete="one-time-code" maxLength={6} placeholder="000000" aria-label="Code de l’application"
                value={code()} onInput={(e) => setCode(e.currentTarget.value)} />
              <button class="btn primary sm" type="submit" disabled={busy() || code().trim().length !== 6}>Activer</button>
              <button class="btn ghost sm" type="button" onClick={reset}>Annuler</button>
            </div>
          </div>
        </form>
      </Show>
      <Show when={step() === 'disable'}>
        <form class="mfa-step" onSubmit={disable}>
          <p>Mot de passe, puis un code de l’application (ou un code de secours).</p>
          <div class="row wrap">{pwField('Mot de passe')}
            <input class="input mono" autocomplete="one-time-code" maxLength={19} placeholder="Code" aria-label="Code" value={code()} onInput={(e) => setCode(e.currentTarget.value)} />
            <button class="btn danger sm" type="submit" disabled={busy() || !pw() || code().trim().length < 6}>Désactiver</button>
            <button class="btn ghost sm" type="button" onClick={reset}>Annuler</button>
          </div>
        </form>
      </Show>
      <Show when={step() === 'renew'}>
        <form class="mfa-step" onSubmit={renew}>
          <p>Les anciens codes de secours ne fonctionneront plus.</p>
          <div class="row wrap">{pwField('Mot de passe')}
            <button class="btn primary sm" type="submit" disabled={busy() || !pw()}>Générer</button>
            <button class="btn ghost sm" type="button" onClick={reset}>Annuler</button>
          </div>
        </form>
      </Show>
    </div>
  );
}

function Keys() {
  const [res, { refetch }] = createResource(async () => {
    const { data, error } = await api.GET('/api/me/keys');
    if (error) throw new Error(problemMessage(error));
    return data.keys;
  });
  const [name, setName] = createSignal('');
  const [ro, setRo] = createSignal(true);
  const [days, setDays] = createSignal(90);
  const [limit, setLimit] = createSignal(false);
  const [picked, setPicked] = createSignal<string[]>([]);
  const [secret, setSecret] = createSignal('');
  const togglePick = (id: string) => setPicked(picked().includes(id) ? picked().filter((x) => x !== id) : [...picked(), id]);
  const srvName = (id: string) => servers[id]?.name ?? 'serveur supprimé';
  async function create(e: SubmitEvent) {
    e.preventDefault();
    const body = { name: name().trim(), readOnly: ro(), expiresDays: days(), servers: limit() ? picked() : undefined };
    const { data, error } = await api.POST('/api/me/keys', { body });
    if (error) return toast(problemMessage(error), true);
    setSecret(data.secret); setName(''); setLimit(false); setPicked([]);
    void refetch();
  }
  async function revoke(k: Key) {
    const { error } = await api.DELETE('/api/me/keys/{key}', { params: { path: { key: k.id } } });
    if (error) return toast(problemMessage(error), true);
    toast(`Clé « ${k.name} » révoquée`);
    void refetch();
  }
  return (
    <div class="panel panel-b col gap-10">
      <Show when={secret()}>
        <Reveal title="Nouvelle clé d’API" value={secret()} onClose={() => setSecret('')}
          hint="Elle ne sera plus jamais affichée : Craftarr n’en garde que l’empreinte. À envoyer dans l’en-tête « Authorization: Bearer … »." />
      </Show>
      <p class="faint key-doc"><a class="linkish" href="/docs">Documentation de l’API</a>, avec toutes les opérations, leurs paramètres et un exemple.</p>
      <form class="row wrap key-new" onSubmit={create}>
        <input class="input grow" placeholder="Nom (ex. Home Assistant)" maxLength={48} value={name()} onInput={(e) => setName(e.currentTarget.value)} aria-label="Nom de la clé" />
        <div class="seg" role="radiogroup" aria-label="Portée">
          <button type="button" role="radio" aria-checked={ro()} class={ro() ? 'on' : ''} onClick={() => setRo(true)}>Lecture seule</button>
          <button type="button" role="radio" aria-checked={!ro()} class={ro() ? '' : 'on'} onClick={() => setRo(false)}>Mes droits</button>
        </div>
        <select class="input" value={days()} onChange={(e) => setDays(Number(e.currentTarget.value))} aria-label="Expiration">
          <option value={30}>30 jours</option><option value={90}>90 jours</option><option value={365}>1 an</option><option value={0}>sans expiration</option>
        </select>
        <button class="btn primary" type="submit" disabled={!name().trim() || (limit() && !picked().length)}><Icon name="plus" size="sm" />Créer</button>
        <div class="key-srv">
          <div class="seg" role="radiogroup" aria-label="Serveurs">
            <button type="button" role="radio" aria-checked={!limit()} class={limit() ? '' : 'on'} onClick={() => setLimit(false)}>Tous mes serveurs</button>
            <button type="button" role="radio" aria-checked={limit()} class={limit() ? 'on' : ''} onClick={() => setLimit(true)}>Certains serveurs</button>
          </div>
          <Show when={limit()}>
            <div class="chips">
              <For each={order()}>{(id) => (
                <button type="button" class="chip" classList={{ on: picked().includes(id) }} aria-pressed={picked().includes(id)} onClick={() => togglePick(id)}>
                  <Icon name={picked().includes(id) ? 'check' : 'plus'} size="xs" />{servers[id]?.name}
                </button>
              )}</For>
            </div>
            <p class="faint">Une clé limitée n’a accès qu’à ces serveurs et perd tout droit d’administration de l’instance.</p>
          </Show>
        </div>
      </form>
      <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>
      <Show when={(val(res) ?? []).length} fallback={<p class="faint">Aucune clé. Une clé permet à un script ou à un service d’utiliser l’API sans votre mot de passe.</p>}>
        <table class="table">
          <thead><tr><th>Nom</th><th>Clé</th><th>Portée</th><th>Serveurs</th><th>Dernier usage</th><th>Expire</th><th /></tr></thead>
          <tbody>
            <For each={val(res) ?? []}>{(k) => (
              <tr classList={{ dim: !!k.expiresAt && k.expiresAt < Date.now() }}>
                <td>{k.name}</td>
                <td class="mono">{k.prefix}…</td>
                <td><span class={`tag${k.readOnly ? '' : ' warn'}`}>{k.readOnly ? 'lecture seule' : 'mes droits'}</span></td>
                <td class="faint">{(k.servers ?? []).length ? (k.servers ?? []).map(srvName).join(', ') : 'tous'}</td>
                <td class="faint">{k.lastUsedAt ? day(k.lastUsedAt) : 'jamais'}</td>
                <td class="faint">{k.expiresAt ? (k.expiresAt < Date.now() ? 'expirée' : day(k.expiresAt)) : 'jamais'}</td>
                <td><div class="row-actions"><ConfirmButton label="" confirm="Révoquer" icon="trash" onConfirm={() => void revoke(k)} /></div></td>
              </tr>
            )}</For>
          </tbody>
        </table>
      </Show>
    </div>
  );
}

/** Droits d'un compte sur chaque serveur de la flotte. */
function Access(props: { u: User; perms: PermInfo[]; onChange: () => void }) {
  const grant = (id: string) => (props.u.grants ?? []).find((g) => g.serverId === id);
  async function set(serverId: string, perms: string[] | null) {
    const params = { path: { id: serverId, user: props.u.id } };
    const { error } = perms === null
      ? await api.DELETE('/api/servers/{id}/access/{user}', { params })
      : await api.PUT('/api/servers/{id}/access/{user}', { params, body: { perms } });
    if (error) return toast(problemMessage(error), true);
    props.onChange();
  }
  const toggle = (serverId: string, p: string) => {
    const cur = grant(serverId)?.perms ?? [];
    let next = cur.includes(p) ? cur.filter((x) => x !== p) : [...cur, p];
    if (p === 'files.read' && !next.includes('files.read')) next = next.filter((x) => x !== 'files.write');
    void set(serverId, next);
  };
  return (
    <div class="access">
      <Show when={order().length} fallback={<p class="faint">Aucun serveur.</p>}>
        <For each={order()}>{(id) => {
          const s = () => servers[id];
          return (
            <div class="acc-row" classList={{ on: !!grant(id) }}>
              <div class="acc-h">
                <button type="button" class={`switch${grant(id) ? ' on' : ''}`} role="switch" aria-checked={!!grant(id)}
                  aria-label={`Accès à ${s()?.name}`} onClick={() => void set(id, grant(id) ? null : [])} />
                <strong>{s()?.name}</strong>
                <Show when={grant(id)}>
                  <div class="seg right" aria-label="Préréglages">
                    <For each={PRESETS}>{(pr) => (
                      <button type="button" class={JSON.stringify([...(grant(id)?.perms ?? [])].sort()) === JSON.stringify([...pr.perms].sort()) ? 'on' : ''}
                        onClick={() => void set(id, pr.perms)}>{pr.label}</button>
                    )}</For>
                  </div>
                </Show>
              </div>
              <Show when={grant(id)}>
                <div class="chips">
                  <span class="chip on locked" title="Toujours accordée : voir le serveur, sa console, ses joueurs, ses réglages et ses sauvegardes."><Icon name="eye" size="xs" />Lecture</span>
                  <For each={props.perms}>{(p) => (
                    <button type="button" class="chip" classList={{ on: (grant(id)!.perms ?? []).includes(p.name), warn: p.name === 'console' }}
                      aria-pressed={(grant(id)!.perms ?? []).includes(p.name)} title={p.doc} onClick={() => toggle(id, p.name)}>
                      <Icon name={(grant(id)!.perms ?? []).includes(p.name) ? 'check' : 'plus'} size="xs" />{p.label}
                    </button>
                  )}</For>
                </div>
              </Show>
            </div>
          );
        }}</For>
      </Show>
    </div>
  );
}

function Users() {
  const [res, { refetch }] = createResource(async () => {
    const { data, error } = await api.GET('/api/users');
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const me = () => { const a = auth(); return a.kind === 'user' ? a.me.id : ''; };
  const [open, setOpen] = createSignal('');
  const [name, setName] = createSignal('');
  const [role, setRole] = createSignal<'user' | 'admin'>('user');
  const [shown, setShown] = createSignal<{ who: string; pw: string }>();

  async function create(e: SubmitEvent) {
    e.preventDefault();
    const { data, error } = await api.POST('/api/users', { body: { username: name().trim(), role: role() } });
    if (error) return toast(problemMessage(error), true);
    setShown({ who: data.username, pw: data.password }); setName('');
    await refetch();
    const u = (val(res)?.users ?? []).find((x) => x.username === data.username);
    if (u && u.role === 'user') setOpen(u.id);
  }
  async function patch(u: User, body: { role?: 'admin' | 'user'; disabled?: boolean }) {
    const { error } = await api.PATCH('/api/users/{user}', { params: { path: { user: u.id } }, body });
    if (error) return toast(problemMessage(error), true);
    void refetch();
  }
  async function reset(u: User) {
    const { data, error } = await api.POST('/api/users/{user}/password', { params: { path: { user: u.id } } });
    if (error) return toast(problemMessage(error), true);
    setShown({ who: data.username, pw: data.password });
  }
  async function resetMFA(u: User) {
    const { error } = await api.DELETE('/api/users/{user}/2fa', { params: { path: { user: u.id } } });
    if (error) return toast(problemMessage(error), true);
    toast(`Double authentification retirée pour ${u.username} · ses sessions sont fermées`);
    void refetch();
  }
  async function remove(u: User) {
    const { error } = await api.DELETE('/api/users/{user}', { params: { path: { user: u.id } } });
    if (error) return toast(problemMessage(error), true);
    toast(`Compte ${u.username} supprimé`);
    void refetch();
  }

  return (
    <div class="panel panel-b col gap-10">
      <Show when={shown()}>
        <Reveal title={`Mot de passe de ${shown()!.who}`} value={shown()!.pw} onClose={() => setShown()}
          hint="Transmettez-le par un canal sûr ; il ne sera plus affiché. La personne pourra le changer dans Réglages → Mon compte." />
      </Show>
      <form class="row wrap" onSubmit={create}>
        <input class="input grow" placeholder="Nom du compte" maxLength={32} pattern="[A-Za-z0-9_.\-]{2,32}" value={name()} onInput={(e) => setName(e.currentTarget.value)} aria-label="Nom du nouveau compte" />
        <div class="seg" role="radiogroup" aria-label="Rôle">
          <button type="button" role="radio" aria-checked={role() === 'user'} class={role() === 'user' ? 'on' : ''} onClick={() => setRole('user')}>Utilisateur</button>
          <button type="button" role="radio" aria-checked={role() === 'admin'} class={role() === 'admin' ? 'on' : ''} onClick={() => setRole('admin')}>Administrateur</button>
        </div>
        <button class="btn primary" type="submit" disabled={name().trim().length < 2}><Icon name="plus" size="sm" />Créer le compte</button>
      </form>
      <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>
      <div class="users">
        <For each={val(res)?.users ?? []}>{(u) => (
          <div class="user-row" classList={{ dim: u.disabled }}>
            <div class="user-h">
              <span class="avatar">{u.username.slice(0, 1).toUpperCase()}</span>
              <div class="col">
                <strong>{u.username}<Show when={u.id === me()}> <span class="faint">(vous)</span></Show></strong>
                <span class="faint">
                  {u.role === 'admin' ? 'Administrateur · tous les serveurs' : `Utilisateur · ${(u.grants ?? []).length} serveur${(u.grants ?? []).length > 1 ? 's' : ''}`}
                  {u.disabled ? ' · désactivé' : ''}
                  {u.twoFactor ? ' · double authentification' : ''}
                </span>
              </div>
              <Show when={u.id !== me()}>
                <div class="row-actions right">
                  <Show when={u.role === 'user'}>
                    <button class={`btn sm${open() === u.id ? ' on' : ''}`} onClick={() => setOpen(open() === u.id ? '' : u.id)}><Icon name="shield" size="sm" />Accès</button>
                  </Show>
                  <ConfirmButton icon="crown" label={u.role === 'admin' ? 'Rendre utilisateur' : 'Rendre administrateur'}
                    confirm={u.role === 'admin' ? 'Retirer les droits admin ?' : 'Donner tous les droits ?'}
                    onConfirm={() => void patch(u, { role: u.role === 'admin' ? 'user' : 'admin' })} />
                  <Show when={u.disabled} fallback={<ConfirmButton icon="ban" label="Désactiver" confirm="Désactiver et déconnecter ?" onConfirm={() => void patch(u, { disabled: true })} />}>
                    <button class="btn ghost sm" onClick={() => void patch(u, { disabled: false })}><Icon name="check" size="sm" />Réactiver</button>
                  </Show>
                  <ConfirmButton label="" confirm="Nouveau mot de passe" icon="key" onConfirm={() => void reset(u)} />
                  <Show when={u.twoFactor}>
                    <ConfirmButton label="" confirm="Retirer la double authentification ?" icon="shield" onConfirm={() => void resetMFA(u)} />
                  </Show>
                  <ConfirmButton label="" confirm="Supprimer" icon="trash" onConfirm={() => void remove(u)} />
                </div>
              </Show>
            </div>
            <Show when={open() === u.id && u.role === 'user'}>
              <Access u={u} perms={val(res)?.perms ?? []} onChange={() => void refetch()} />
            </Show>
          </div>
        )}</For>
      </div>
    </div>
  );
}

type Hook = components['schemas']['WebhookDTO'];

/** Formulaire d'un webhook ; l'URL enregistrée n'est jamais relue, seulement remplacée. */
function HookEditor(props: { hook?: Hook; events: { kind: string; label: string }[]; onDone: () => void }) {
  const [name, setName] = createSignal(props.hook?.name ?? '');
  const [kind, setKind] = createSignal<'discord' | 'json'>(props.hook?.kind ?? 'discord');
  const [url, setUrl] = createSignal('');
  const [evs, setEvs] = createSignal<string[]>(props.hook?.events ?? ['server.crashed', 'backup.failed', 'automation.failed']);
  const [srvs, setSrvs] = createSignal<string[]>(props.hook?.servers ?? []);
  const [busy, setBusy] = createSignal(false);
  const flip = (list: string[], v: string) => (list.includes(v) ? list.filter((x) => x !== v) : [...list, v]);
  async function save(e: SubmitEvent) {
    e.preventDefault();
    setBusy(true);
    const body = { name: name().trim(), kind: kind(), events: evs(), servers: srvs(), ...(url().trim() ? { url: url().trim() } : {}) };
    const res = props.hook
      ? await api.PATCH('/api/notifications/{hook}', { params: { path: { hook: props.hook.id } }, body })
      : await api.POST('/api/notifications', { body: { ...body, enabled: true } });
    setBusy(false);
    if (res.error) return toast(problemMessage(res.error), true);
    toast(props.hook ? 'Webhook modifié' : 'Webhook ajouté · utilisez « Tester » pour vérifier');
    props.onDone();
  }
  return (
    <form class="auto-ed" onSubmit={save}>
      <div class="field">
        <div><label for="h-name">Nom</label></div>
        <div class="ctl"><input id="h-name" class="input" maxLength={48} placeholder="ex. #serveur sur Discord" value={name()} onInput={(e) => setName(e.currentTarget.value)} /></div>
      </div>
      <div class="field">
        <div><label for="h-url">Adresse</label><div class="hint">{kind() === 'discord' ? 'Discord : Paramètres du salon → Intégrations → Webhooks → Copier l’URL.' : 'Reçoit un POST JSON : event, text, at, error, server.'}</div></div>
        <div class="ctl col gap-6">
          <div class="seg" role="radiogroup" aria-label="Format">
            <button type="button" role="radio" aria-checked={kind() === 'discord'} class={kind() === 'discord' ? 'on' : ''} onClick={() => setKind('discord')}>Discord</button>
            <button type="button" role="radio" aria-checked={kind() === 'json'} class={kind() === 'json' ? 'on' : ''} onClick={() => setKind('json')}>JSON</button>
          </div>
          <input id="h-url" class="input mono" type="password" autocomplete="off" spellcheck={false} maxLength={2048} value={url()}
            placeholder={props.hook ? `${props.hook.host} · laisser vide pour garder l’adresse` : 'https://…'} onInput={(e) => setUrl(e.currentTarget.value)} />
          <span class="hint">Chiffrée dans Craftarr, jamais réaffichée : elle contient souvent un jeton.</span>
        </div>
      </div>
      <div class="field">
        <div><label>Événements</label></div>
        <div class="ctl"><div class="chips">
          <For each={props.events}>{(x) => (
            <button type="button" class="chip" classList={{ on: evs().includes(x.kind) }} aria-pressed={evs().includes(x.kind)} onClick={() => setEvs(flip(evs(), x.kind))}>
              <Icon name={evs().includes(x.kind) ? 'check' : 'plus'} size="xs" />{x.label}
            </button>
          )}</For>
        </div></div>
      </div>
      <div class="field">
        <div><label>Serveurs</label></div>
        <div class="ctl"><div class="chips">
          <button type="button" class="chip" classList={{ on: !srvs().length }} aria-pressed={!srvs().length} onClick={() => setSrvs([])}>Tous</button>
          <For each={order()}>{(id) => (
            <button type="button" class="chip" classList={{ on: srvs().includes(id) }} aria-pressed={srvs().includes(id)} onClick={() => setSrvs(flip(srvs(), id))}>{servers[id]?.name}</button>
          )}</For>
        </div></div>
      </div>
      <div class="row">
        <button class="btn ghost sm right" type="button" onClick={() => props.onDone()}>Annuler</button>
        <button class="btn primary sm" type="submit" disabled={busy() || !name().trim() || !evs().length || (!props.hook && !url().trim())}>{props.hook ? 'Enregistrer' : 'Ajouter'}</button>
      </div>
    </form>
  );
}

function Notifications() {
  const [res, { refetch }] = createResource(async () => {
    const { data, error } = await api.GET('/api/notifications');
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const [edit, setEdit] = createSignal<string>(); // '' = nouveau, id = modification
  const [testing, setTesting] = createSignal('');
  const label = (k: string) => val(res)?.events?.find((e) => e.kind === k)?.label ?? k;
  async function test(h: Hook) {
    setTesting(h.id);
    const { error } = await api.POST('/api/notifications/{hook}/test', { params: { path: { hook: h.id } } });
    setTesting('');
    if (error) toast(problemMessage(error), true); else toast('Message d’essai remis');
    void refetch();
  }
  async function toggle(h: Hook) {
    const { error } = await api.PATCH('/api/notifications/{hook}', { params: { path: { hook: h.id } }, body: { enabled: !h.enabled } });
    if (error) return toast(problemMessage(error), true);
    void refetch();
  }
  async function remove(h: Hook) {
    const { error } = await api.DELETE('/api/notifications/{hook}', { params: { path: { hook: h.id } } });
    if (error) return toast(problemMessage(error), true);
    toast('Webhook supprimé');
    void refetch();
  }
  const done = () => { setEdit(); void refetch(); };
  return (
    <div class="panel panel-b col gap-10">
      <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>
      <Show when={edit() === ''} fallback={
        <div class="row"><button class="btn primary" onClick={() => setEdit('')}><Icon name="plus" size="sm" />Ajouter un webhook</button></div>
      }>
        <HookEditor events={val(res)?.events ?? []} onDone={done} />
      </Show>
      <Show when={val(res) && !(val(res)!.webhooks ?? []).length && edit() !== ''}>
        <p class="faint">Aucun webhook. Craftarr peut prévenir un salon Discord ou n’importe quel service (Home Assistant, n8n…) d’un plantage, d’une sauvegarde ratée ou de l’arrivée d’un joueur.</p>
      </Show>
      <div class="autos">
        <For each={val(res)?.webhooks ?? []}>{(h) => (
          <>
            <div class="auto-row" classList={{ off: !h.enabled }}>
              <span class="auto-ic"><Icon name="bell" size="sm" /></span>
              <div class="col grow">
                <strong>{h.name} <span class="tag">{h.kind === 'discord' ? 'Discord' : 'JSON'}</span></strong>
                <span class="faint"><span class="mono">{h.host}</span> · {(h.servers ?? []).length ? (h.servers ?? []).map((id) => servers[id]?.name ?? 'serveur supprimé').join(', ') : 'tous les serveurs'}</span>
                <span class="faint">{(h.events ?? []).map(label).join(' · ')}</span>
                <Show when={h.lastAt}>
                  <span class="auto-st"><span class={`tag${h.lastOk ? ' ok' : ' err'}`}>{h.lastOk ? 'Remis' : 'Échec'} · {new Date(h.lastAt!).toLocaleString('fr-FR', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })}</span>
                    <Show when={!h.lastOk}><span class="faint auto-detail">{h.lastDetail}</span></Show></span>
                </Show>
              </div>
              <div class="row-actions">
                <button type="button" class={`switch${h.enabled ? ' on' : ''}`} role="switch" aria-checked={h.enabled} aria-label={`Activer ${h.name}`} onClick={() => void toggle(h)} />
                <button class="btn ghost sm" disabled={testing() === h.id} onClick={() => void test(h)}><Icon name="send" size="sm" />Tester</button>
                <button class="btn ghost sm icon" aria-label={`Modifier ${h.name}`} title="Modifier" onClick={() => setEdit(edit() === h.id ? undefined : h.id)}><Icon name="sliders" size="sm" /></button>
                <ConfirmButton label="" confirm="Supprimer" icon="trash" onConfirm={() => void remove(h)} />
              </div>
            </div>
            <Show when={edit() === h.id}><HookEditor hook={h} events={val(res)?.events ?? []} onDone={done} /></Show>
          </>
        )}</For>
      </div>
    </div>
  );
}

// ---- dépôt hors site ----

const OFF_EVERY = [0, 6, 12, 24, 48, 168];
const fmtB = (n: number) => (n >= 2 ** 40 ? `${(n / 2 ** 40).toFixed(2)} To` : fmtBytes(n));

function Offsite() {
  const [res, { refetch }] = createResource(async () => {
    const { data, error } = await api.GET('/api/offsite');
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const d = () => (res.error ? undefined : res.latest);
  const [repo, setRepo] = createSignal<string>();
  const [pw, setPw] = createSignal('');
  const [env, setEnv] = createSignal<string>(); // undefined : variables inchangées
  const [knobs, setKnobs] = createSignal<{ enabled: boolean; everyHours: number; keepDaily: number; keepWeekly: number; keepMonthly: number }>();
  const k = () => knobs() ?? (d()?.configured
    ? { enabled: d()!.enabled, everyHours: d()!.everyHours, keepDaily: d()!.keepDaily, keepWeekly: d()!.keepWeekly, keepMonthly: d()!.keepMonthly }
    : { enabled: true, everyHours: 24, keepDaily: 7, keepWeekly: 4, keepMonthly: 6 });
  const setK = (patch: Partial<ReturnType<typeof k>>) => setKnobs({ ...k(), ...patch });
  const repoVal = () => repo() ?? '';
  const [busy, setBusy] = createSignal(false);
  const [editing, setEditing] = createSignal(false);
  const open = () => editing() || (d() && !d()!.configured);

  async function save(e: SubmitEvent) {
    e.preventDefault();
    setBusy(true);
    const body = { ...k(), repository: repoVal().trim(), password: pw() || undefined, env: env() };
    const { data, error } = await api.PUT('/api/offsite', { body });
    setBusy(false);
    if (error) return toast(problemMessage(error), true);
    toast(data.created ? 'Dépôt distant créé et enregistré' : 'Dépôt hors site vérifié et enregistré');
    setPw(''); setEnv(undefined); setKnobs(undefined); setRepo(undefined); setEditing(false);
    void refetch();
  }
  async function forget() {
    const { error } = await api.DELETE('/api/offsite');
    if (error) return toast(problemMessage(error), true);
    toast('Dépôt hors site oublié (le dépôt distant n’est pas touché)');
    setEditing(false);
    void refetch();
  }
  const num = (key: 'keepDaily' | 'keepWeekly' | 'keepMonthly') => (
    <input class="input mono" type="number" min={0} max={1000} value={k()[key]} onInput={(e) => setK({ [key]: Math.max(0, Math.min(1000, Number(e.currentTarget.value) || 0)) })} />
  );

  return (
    <div class="panel panel-b col gap-10">
      <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>
      <Show when={d() && !d()!.available}><div class="note warn">restic est introuvable dans cette installation : sauvegardes et envois hors site sont indisponibles.</div></Show>
      <Show when={d()?.configured && !editing()}>
        <dl class="kv">
          <dt>Dépôt</dt><dd class="mono">{d()!.repository}</dd>
          <dt>Variables</dt><dd class="mono">{(d()!.envKeys ?? []).join(', ') || '—'}</dd>
          <dt>Envois</dt><dd>{d()!.enabled && d()!.everyHours ? `toutes les ${d()!.everyHours} h, pour chaque serveur qui a une nouvelle sauvegarde` : 'manuels seulement'}</dd>
          <dt>Rétention</dt><dd>{d()!.keepDaily} quotidiennes · {d()!.keepWeekly} hebdomadaires · {d()!.keepMonthly} mensuelles</dd>
        </dl>
        <div class="row">
          <button class="btn sm" onClick={() => { setRepo(d()!.repository.includes('***') ? '' : d()!.repository); setEditing(true); }}><Icon name="sliders" size="sm" />Modifier</button>
          <ConfirmButton label="Oublier ce dépôt" confirm="Oublier" icon="trash" onConfirm={() => void forget()} />
        </div>
      </Show>
      <Show when={open()}>
        <form class="col gap-10" onSubmit={save} autocomplete="off">
          <div class="field">
            <div><label for="o-repo">Dépôt restic</label><div class="hint">s3:…, b2:…, azure:…, gs:…, rest:…, swift:…, ou le chemin absolu d’un dossier monté dans le conteneur (NAS, disque USB).</div></div>
            <div class="ctl"><input id="o-repo" class="input mono" required maxLength={1024} spellcheck={false} placeholder="s3:s3.eu-west-3.amazonaws.com/mon-seau/craftarr"
              value={repoVal()} onInput={(e) => setRepo(e.currentTarget.value)} /></div>
          </div>
          <div class="field">
            <div><label for="o-pw">Mot de passe du dépôt</label><div class="hint">Chiffre les données à distance : sans lui, elles sont illisibles. Gardez-en une copie ailleurs.</div></div>
            <div class="ctl"><input id="o-pw" class="input" type="password" autocomplete="new-password" maxLength={256}
              placeholder={d()?.configured ? 'inchangé' : '8 caractères au moins'} value={pw()} onInput={(e) => setPw(e.currentTarget.value)} /></div>
          </div>
          <div class="field">
            <div><label for="o-env">Identifiants du stockage</label><div class="hint">Une variable par ligne, CLE=valeur (AWS_ACCESS_KEY_ID, B2_ACCOUNT_KEY, AZURE_ACCOUNT_KEY…). Chiffrées ; jamais réaffichées.</div></div>
            <div class="ctl"><textarea id="o-env" class="input mono" rows={3} spellcheck={false} maxLength={16384}
              placeholder={d()?.configured && (d()!.envKeys ?? []).length ? `inchangées (${(d()!.envKeys ?? []).join(', ')})` : 'AWS_ACCESS_KEY_ID=…\nAWS_SECRET_ACCESS_KEY=…'}
              value={env() ?? ''} onInput={(e) => setEnv(e.currentTarget.value)} /></div>
          </div>
          <div class="field">
            <div><label>Envois automatiques</label><div class="hint">Recopie les nouvelles sauvegardes de chaque serveur. « Envoyer » dans l’espace Sauvegardes d’un serveur envoie à la demande.</div></div>
            <div class="ctl row gap-6">
              <button type="button" class={`switch${k().enabled ? ' on' : ''}`} role="switch" aria-checked={k().enabled} aria-label="Envois automatiques" onClick={() => setK({ enabled: !k().enabled })} />
              <select class="input" value={k().everyHours} disabled={!k().enabled} onChange={(e) => setK({ everyHours: Number(e.currentTarget.value) })}>
                <For each={OFF_EVERY}>{(h) => <option value={h}>{h === 0 ? 'manuels seulement' : h === 168 ? 'une fois par semaine' : h === 24 ? 'une fois par jour' : `toutes les ${h} h`}</option>}</For>
              </select>
            </div>
          </div>
          <div class="field">
            <div><label>Rétention à distance</label><div class="hint">La dernière sauvegarde de chaque serveur est toujours gardée.</div></div>
            <div class="ctl row gap-6 off-keep">
              <label>Quotidiennes {num('keepDaily')}</label><label>Hebdomadaires {num('keepWeekly')}</label><label>Mensuelles {num('keepMonthly')}</label>
            </div>
          </div>
          <div class="row">
            <Show when={editing()}><button class="btn ghost sm right" type="button" onClick={() => { setEditing(false); setPw(''); setEnv(undefined); setKnobs(undefined); }}>Annuler</button></Show>
            <button class={`btn primary sm${editing() ? '' : ' right'}`} type="submit" disabled={busy() || !repoVal().trim() || (!d()?.configured && pw().length < 8)}>
              {busy() ? 'Vérification du dépôt…' : 'Vérifier et enregistrer'}
            </button>
          </div>
        </form>
      </Show>
      <Show when={(d()?.runs ?? []).length}>
        <div class="eyebrow mt-8">Derniers échanges</div>
        <div class="off-list">
          <For each={(d()?.runs ?? []).slice(0, 8)}>{(r) => (
            <div class="row off-row">
              <span class={`tag${r.status === 'success' ? ' ok' : r.status === 'failed' ? ' err' : ''}`}>{r.kind === 'send' ? 'Envoi' : 'Rapatriement'}</span>
              <span>{servers[r.serverId]?.name ?? 'serveur supprimé'}</span>
              <span class="faint">{new Date(r.startedAt).toLocaleString('fr-FR', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })}{r.kind === 'send' && r.status === 'success' ? ` · ${r.copied} copiée${r.copied > 1 ? 's' : ''}` : ''}</span>
              <Show when={r.status === 'failed'}><span class="faint auto-detail" title={r.message}>{r.message}</span></Show>
            </div>
          )}</For>
        </div>
      </Show>
    </div>
  );
}

// ---- stockage ----

function Storage() {
  const [res, { refetch }] = createResource(async () => {
    const { data, error } = await api.GET('/api/storage');
    if (error) throw new Error(problemMessage(error));
    return data;
  });
  const d = () => (res.error ? undefined : res.latest);
  const used = () => (d() && d()!.diskTotal ? (d()!.diskTotal - d()!.diskFree) / d()!.diskTotal : undefined);
  const rows = () => [...(d()?.servers ?? [])].sort((a, b) => b.server + b.profiles + b.other - (a.server + a.profiles + a.other));
  async function clean() {
    const { data, error } = await api.POST('/api/storage/cleanup');
    if (error) return toast(problemMessage(error), true);
    toast(data.removed ? `${data.removed} reste${data.removed > 1 ? 's' : ''} supprimé${data.removed > 1 ? 's' : ''} · ${fmtB(data.freed)} libérés` : 'Rien à nettoyer');
    void refetch();
  }
  const [checking, setChecking] = createSignal(false);
  async function check() {
    setChecking(true);
    const { data, error } = await api.POST('/api/storage/check');
    setChecking(false);
    if (error) return toast(problemMessage(error), true);
    toast(data.error || 'Le dépôt de sauvegarde est sain', !!data.error);
    void refetch();
  }
  async function purge(id: string, name: string) {
    const { error } = await api.DELETE('/api/storage/servers/{id}', { params: { path: { id } } });
    if (error) return toast(problemMessage(error), true);
    toast(`Fichiers de « ${name} » effacés`);
    void refetch();
  }
  return (
    <div class="panel panel-b col gap-10">
      <Show when={res.error}><div class="note err">{String(res.error?.message ?? res.error)}</div></Show>
      <Show when={!d() && res.loading}><p class="faint">Mesure de l’occupation du disque…</p></Show>
      <Show when={d()}>
        <Show when={used() !== undefined}>
          <div class="col gap-6">
            <div class="row"><strong>Disque des données</strong><span class="right mono">{fmtB(d()!.diskTotal - d()!.diskFree)} / {fmtB(d()!.diskTotal)} · {fmtB(d()!.diskFree)} libres</span></div>
            <DotBar value={used()} rows={2} pitch={5} tone={used()! > 0.9 ? 'err' : used()! > 0.8 ? 'warn' : undefined} label="Occupation du disque" />
          </div>
        </Show>
        <dl class="kv">
          <dt>Sauvegardes</dt><dd>{fmtB(d()!.repo)} <span class="faint">dépôt restic, dédupliqué et compressé</span></dd>
          <dt>Vérification du dépôt</dt><dd><span class={d()!.lastCheck?.error ? 'err-t' : ''}>{d()!.lastCheck ? `${d()!.lastCheck!.error ? 'endommagé' : 'sain'} · ${day(d()!.lastCheck!.at)}` : 'pas encore faite'}</span>{' '}
            <button class="btn ghost sm" type="button" disabled={checking()} onClick={() => void check()}>{checking() ? 'Vérification…' : 'Vérifier'}</button></dd>
          <dt>Cache des mods</dt><dd>{fmtB(d()!.cache)} <span class="faint">{d()!.cacheFiles} fichiers{d()!.cacheSaved ? ` · ${fmtB(d()!.cacheSaved)} économisés en les partageant avec les serveurs` : ''}</span></dd>
          <dt>Dossier</dt><dd class="mono">{d()!.dataDir}</dd>
        </dl>
        <table class="table store-tbl">
          <thead><tr><th>Serveur</th><th class="r">Installation</th><th class="r">Profils</th><th class="r">Autres</th><th class="r">Sauvegardes</th></tr></thead>
          <tbody>
            <For each={rows()}>{(s) => (
              <tr><td><a href={`/s/${s.id}`}>{s.name}</a></td><td class="r mono">{fmtB(s.server)}</td><td class="r mono">{s.profiles ? fmtB(s.profiles) : '—'}</td>
                <td class="r mono" title="Historique des fichiers, retour arrière des mises à jour">{s.other ? fmtB(s.other) : '—'}</td><td class="r mono">{s.backups}</td></tr>
            )}</For>
          </tbody>
        </table>
        <Show when={(d()!.deleted ?? []).length}>
          <div class="eyebrow mt-8">Serveurs supprimés</div>
          <p class="faint">Leurs fichiers sont restés sur le disque. Les effacer est définitif ; leurs sauvegardes restent dans le dépôt.</p>
          <For each={d()!.deleted ?? []}>{(x) => (
            <div class="row off-row"><span>{x.name}</span><span class="faint mono">{fmtB(x.size)}</span>
              <span class="right"><ConfirmButton label="Effacer les fichiers" confirm="Effacer définitivement" icon="trash" onConfirm={() => void purge(x.id, x.name)} /></span></div>
          )}</For>
        </Show>
        <div class="row">
          <span class="faint">{d()!.leftoverCount ? `${d()!.leftoverCount} reste${d()!.leftoverCount > 1 ? 's' : ''} d’opérations interrompues · ${fmtB(d()!.leftovers)}` : 'Aucun reste d’opération interrompue.'}</span>
          <button class="btn sm right" disabled={!d()!.leftoverCount} onClick={() => void clean()}><Icon name="trash" size="sm" />Nettoyer</button>
        </div>
      </Show>
    </div>
  );
}

const SECTIONS: { k: string; label: string; icon: IconName; intro: string; admin?: boolean }[] = [
  { k: 'me', label: 'Mon compte', icon: 'user', intro: 'Votre identité et votre mot de passe.' },
  { k: 'display', label: 'Affichage', icon: 'sun', intro: 'Réglages de ce navigateur seulement.' },
  { k: 'mfa', label: 'Double authentification', icon: 'shield', intro: 'Protège votre compte même si votre mot de passe fuit : un code de votre téléphone est demandé à chaque connexion.' },
  { k: 'keys', label: 'Clés d’API', icon: 'key', intro: 'Pour les scripts et services : chaque clé agit en votre nom, en lecture seule ou avec vos droits. Elle ne peut ni créer de clé, ni gérer les comptes.' },
  { k: 'notify', label: 'Notifications', icon: 'bell', intro: 'Prévenir un salon Discord ou un autre service des événements des serveurs.', admin: true },
  { k: 'users', label: 'Comptes', icon: 'shield', intro: 'Qui peut se connecter, et ce que chacun peut faire sur chaque serveur.', admin: true },
  { k: 'router', label: 'Sous-domaines', icon: 'globe', intro: 'Une adresse par serveur (survie.mc.exemple.fr) sur un seul port, et le réveil à la connexion des serveurs en veille. Les ports directs restent ouverts.', admin: true },
  { k: 'sources', label: 'Catalogues', icon: 'layers', intro: 'D’autres catalogues de modpacks que Modrinth et CurseForge, s’ils ont une API JSON.', admin: true },
  { k: 'offsite', label: 'Hors site', icon: 'cloud', intro: 'Une copie chiffrée des sauvegardes ailleurs que sur ce disque : un seau S3, B2, Azure ou Google Cloud, un serveur REST de restic ou un dossier monté.', admin: true },
  { k: 'update', label: 'Mise à jour', icon: 'download', intro: 'La version de Craftarr en service et celles qui sont publiées.', admin: true },
  { k: 'storage', label: 'Stockage', icon: 'disk', intro: 'Ce qui occupe le disque des données, et ce qui peut être libéré.', admin: true },
];

export function Instance() {
  const [sec, setSec] = createSignal('me');
  const visible = () => SECTIONS.filter((x) => !x.admin || isAdmin());
  const loc = useLocation();
  let list!: HTMLDivElement;
  // lien vers une section : elle est gardée en place pendant que celles du dessus se remplissent, sauf si l'on défile
  createEffect(() => {
    const el = loc.hash.startsWith('#sec-') && document.getElementById(loc.hash.slice(1));
    if (!el) return;
    const go = () => el.scrollIntoView({ block: 'start', behavior: 'instant' });
    const ro = new ResizeObserver(go), stop = () => ro.disconnect();
    const t = setTimeout(stop, 3000);
    requestAnimationFrame(go);
    ro.observe(list);
    for (const e of ['wheel', 'touchmove', 'keydown', 'pointerdown']) addEventListener(e, stop, { once: true, passive: true });
    onCleanup(() => { stop(); clearTimeout(t); for (const e of ['wheel', 'touchmove', 'keydown', 'pointerdown']) removeEventListener(e, stop); });
  });
  onMount(() => {
    const seen = new Map<string, boolean>();
    const io = new IntersectionObserver((es) => {
      for (const e of es) seen.set(e.target.id.slice(4), e.isIntersecting);
      const first = visible().find((x) => seen.get(x.k));
      if (first) setSec(first.k);
    }, { rootMargin: '-80px 0px -55% 0px' });
    visible().forEach((x) => { const el = document.getElementById(`sec-${x.k}`); if (el) io.observe(el); });
    // en bas de page, la dernière section ne peut pas atteindre le haut : on la désigne quand même
    const bottom = () => { if (innerHeight + scrollY >= document.documentElement.scrollHeight - 4) setSec(visible().at(-1)!.k); };
    addEventListener('scroll', bottom, { passive: true });
    onCleanup(() => { io.disconnect(); removeEventListener('scroll', bottom); });
  });
  return (
    <>
      <div class="page-h"><div><h1>Réglages</h1><p class="lede">Votre compte, vos clés d’API{isAdmin() ? ', les comptes, la sauvegarde hors site et le stockage de l’instance' : ''}.</p></div></div>
      <div class="settings">
        <nav class="settings-nav" aria-label="Sections">
          <For each={visible()}>{(x) => (
            <a href={`#sec-${x.k}`} class={sec() === x.k ? 'on' : ''} onClick={(e) => {
              e.preventDefault(); setSec(x.k); document.getElementById(`sec-${x.k}`)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
            }}><Icon name={x.icon} size="sm" />{x.label}</a>
          )}</For>
        </nav>
        <div class="col" ref={list}>
          <For each={visible()}>{(x) => (
            <section class="set-sec" id={`sec-${x.k}`}>
              <h2>{x.label}</h2><p>{x.intro}</p>
              {x.k === 'me' ? <Password /> : x.k === 'display' ? <Display /> : x.k === 'router' ? <RouterPanel /> : x.k === 'sources' ? <Sources /> : x.k === 'mfa' ? <TwoFactor /> : x.k === 'keys' ? <Keys /> : x.k === 'notify' ? <Notifications /> : x.k === 'offsite' ? <Offsite /> : x.k === 'storage' ? <Storage /> : x.k === 'update' ? <UpdatePanel /> : <Users />}
            </section>
          )}</For>
        </div>
      </div>
    </>
  );
}
