import { For, createResource, createSignal, onCleanup, Show } from 'solid-js';
import { api, problemMessage } from '../api/client';
import type { components } from '../api/schema';
import { refreshAuth, signedIn } from '../lib/session';
import { BrandMark } from '../ui/Brand';
import { Icon } from '../ui/Icon';

/** Connexion (avec second facteur si le compte l'a activé), ou création du compte administrateur au
    premier lancement (mode « setup »). */
export function AuthPage(props: { mode: 'login' | 'setup' }) {
  const [username, setUsername] = createSignal('');
  const [password, setPassword] = createSignal('');
  const [confirm, setConfirm] = createSignal('');
  const [ticket, setTicket] = createSignal('');
  const [code, setCode] = createSignal('');
  const [recovery, setRecovery] = createSignal(false);
  const [error, setError] = createSignal('');
  const [busy, setBusy] = createSignal(false);
  const setup = () => props.mode === 'setup';
  const [status] = createResource(setup, async () => (await api.GET('/api/setup')).data);
  const [first, setFirst] = createSignal(new URLSearchParams(location.hash.slice(1)).get('code') ?? ''); // code de premier démarrage, prérempli par le lien de setup.sh

  // reprise de l'ancienne version : le même appel la lance puis donne son avancement
  const [job, setJob] = createSignal<components['schemas']['ImportState']>();
  let timer: number | undefined;
  onCleanup(() => clearTimeout(timer));
  async function resume(retry = false) {
    setError('');
    const res = await api.POST('/api/setup/import', { body: { code: first().trim(), retry } });
    if (res.error && (res.response.status !== 503 || job()?.state !== 'running')) return setError(problemMessage(res.error)); // coupure en cours de route : on redemande
    if (res.data) setJob(res.data);
    if (job()?.state === 'running') timer = window.setTimeout(() => void resume(), 1500);
  }
  /** Craftarr redémarre après la reprise : la page de connexion s'ouvre dès qu'il répond. */
  async function finish() {
    setBusy(true);
    for (let i = 0; i < 40; i++) {
      const res = await api.GET('/api/session').catch(() => undefined);
      if (res?.data && (await api.GET('/api/setup').catch(() => undefined))?.data?.needed === false && i > 2) break;
      await new Promise((r) => { timer = window.setTimeout(r, 1500); });
    }
    void refreshAuth();
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    setError('');
    if (ticket()) return void second();
    if (setup()) {
      if (password().length < 10) return setError('Mot de passe : 10 caractères minimum.');
      if (password() !== confirm()) return setError('Les deux mots de passe ne correspondent pas.');
    }
    setBusy(true);
    const body = { username: username().trim(), password: password() };
    if (setup()) {
      const res = await api.POST('/api/setup', { body: { ...body, code: first().trim() } });
      setBusy(false);
      if (res.data) return signedIn(res.data);
      return setError(problemMessage(res.error));
    }
    const res = await api.POST('/api/auth/login', { body });
    setBusy(false);
    setPassword('');
    if (res.error) return setError(problemMessage(res.error));
    if (res.data.user) return signedIn(res.data.user);
    if (res.data.mfaRequired && res.data.ticket) {
      setTicket(res.data.ticket);
      queueMicrotask(() => document.getElementById('mfa-code')?.focus());
    }
  }

  async function second() {
    setBusy(true);
    const res = await api.POST('/api/auth/mfa', { body: { ticket: ticket(), code: code().trim() } });
    setBusy(false);
    setCode('');
    if (res.data?.user) return signedIn(res.data.user);
    const msg = problemMessage(res.error);
    // ticket expiré ou trop d'essais : retour au mot de passe
    if (/reconnectez-vous/i.test(msg)) back();
    setError(msg);
  }

  function back() { setTicket(''); setCode(''); setRecovery(false); }

  return (
    <main class="auth">
      <Show when={job()} fallback={<Form />}>{(j) => (
        <section class="auth-card panel" aria-live="polite">
          <div class="auth-head"><BrandMark />
            <h1 class="display">{j().state === 'running' ? 'Reprise en cours' : j().state === 'done' ? 'Tout est repris' : 'Reprise interrompue'}</h1>
            <p class="muted">{j().state === 'running' ? 'Vos comptes, serveurs et mondes sont copiés. Vous pouvez laisser cette page ouverte.'
              : j().state === 'done' ? 'Connectez-vous avec votre compte et votre mot de passe habituels.' : 'Rien n’est perdu : l’ancienne installation n’a pas été modifiée.'}</p>
          </div>
          <Show when={j().state === 'running'}><p class="mono faint auth-line">{j().line}</p></Show>
          <Show when={j().error}><p class="auth-err" role="alert"><Icon name="alert" size="sm" />{j().error}</p></Show>
          <Show when={j().state !== 'running' && j().notes?.length}><ul class="auth-notes"><For each={j().notes}>{(n) => <li>{n}</li>}</For></ul></Show>
          <Show when={error()}><p class="auth-err" role="alert"><Icon name="alert" size="sm" />{error()}</p></Show>
          <Show when={j().state === 'done'}><button class="btn primary auth-go" type="button" disabled={busy()} onClick={() => void finish()}>{busy() ? 'Redémarrage…' : 'Se connecter'}</button></Show>
          <Show when={j().state === 'failed'}><button class="btn primary auth-go" type="button" onClick={() => void resume(true)}>Réessayer</button></Show>
        </section>
      )}</Show>
    </main>
  );

  function Form() { return (
      <form class="auth-card panel" onSubmit={submit} novalidate>
        <div class="auth-head">
          <BrandMark />
          <h1 class="display">{setup() ? 'Bienvenue sur Craftarr' : ticket() ? 'Vérification' : 'Se connecter'}</h1>
          <p class="muted">
            {setup()
              ? 'Créez le compte administrateur de cette instance. Il pourra ensuite inviter d’autres personnes.'
              : ticket()
                ? recovery() ? 'Saisissez l’un de vos codes de secours. Il ne servira qu’une fois.' : 'Saisissez le code à 6 chiffres de votre application d’authentification.'
                : 'Accédez à vos serveurs Minecraft.'}
          </p>
        </div>
        <Show when={!ticket()} fallback={
          <label class="auth-f">
            <span>{recovery() ? 'Code de secours' : 'Code'}</span>
            <input id="mfa-code" class="input mono auth-code" name="code" required autocomplete="one-time-code" autocapitalize="off" spellcheck={false}
              inputmode={recovery() ? 'text' : 'numeric'} maxLength={recovery() ? 19 : 6} placeholder={recovery() ? 'XXXX-XXXX-XXXX-XXXX' : '000000'}
              value={code()} onInput={(e) => setCode(e.currentTarget.value)} />
          </label>
        }>
          <Show when={setup() && status()?.codeRequired}>
            <label class="auth-f">
              <span>Code de premier démarrage</span>
              <input class="input mono" name="code" autocomplete="off" autocapitalize="characters" spellcheck={false} required placeholder="XXXX-XXXX"
                value={first()} onInput={(e) => setFirst(e.currentTarget.value)} />
              <small class="faint">Affiché dans les journaux de Craftarr : <span class="mono">docker compose logs craftarr</span></small>
            </label>
          </Show>
          <label class="auth-f">
            <span>Nom de compte</span>
            <input class="input" name="username" autocomplete="username" autocapitalize="off" spellcheck={false} required
              value={username()} onInput={(e) => setUsername(e.currentTarget.value)} />
          </label>
          <label class="auth-f">
            <span>Mot de passe</span>
            <input class="input" type="password" name="password" autocomplete={setup() ? 'new-password' : 'current-password'} required
              value={password()} onInput={(e) => setPassword(e.currentTarget.value)} />
            <Show when={setup()}><small class="faint">10 caractères minimum.</small></Show>
          </label>
          <Show when={setup()}>
            <label class="auth-f">
              <span>Confirmer le mot de passe</span>
              <input class="input" type="password" name="confirm" autocomplete="new-password" required
                value={confirm()} onInput={(e) => setConfirm(e.currentTarget.value)} />
            </label>
          </Show>
        </Show>
        <Show when={error()}>
          <p class="auth-err" role="alert"><Icon name="alert" size="sm" />{error()}</p>
        </Show>
        <Show when={ticket()} fallback={
          <button class="btn primary auth-go" type="submit" disabled={busy() || !username() || !password() || (setup() && status()?.codeRequired && !first().trim())}>
            {busy() ? 'Un instant…' : setup() ? 'Créer le compte' : 'Se connecter'}
          </button>
        }>
          <button class="btn primary auth-go" type="submit" disabled={busy() || code().trim().length < 6}>{busy() ? 'Un instant…' : 'Vérifier'}</button>
          <div class="row auth-alt">
            <button type="button" class="linkish" onClick={() => { setRecovery(!recovery()); setCode(''); document.getElementById('mfa-code')?.focus(); }}>
              {recovery() ? 'Utiliser l’application' : 'Utiliser un code de secours'}
            </button>
            <button type="button" class="linkish right" onClick={back}>Retour</button>
          </div>
        </Show>
        <Show when={setup() && status()?.previous}>
          <div class="auth-prev">
            <p class="muted">Une installation de l’ancienne version a été trouvée. Ses comptes, serveurs, mondes et sauvegardes peuvent être copiés ici ; ses serveurs seront arrêtés pendant ce temps.</p>
            <button class="btn auth-go" type="button" disabled={busy() || (status()?.codeRequired && !first().trim())} onClick={() => void resume()}><Icon name="download" size="sm" />Reprendre mon installation</button>
          </div>
        </Show>
      </form>
  ); }
}
