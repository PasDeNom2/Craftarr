import { createSignal, Show } from 'solid-js';
import { api, problemMessage } from '../api/client';
import { signedIn } from '../lib/session';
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
      const res = await api.POST('/api/setup', { body });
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
      <form class="auth-card panel" onSubmit={submit} novalidate>
        <div class="auth-head">
          <BrandMark />
          <h1 class="display">{setup() ? 'Bienvenue sur Craftarr' : ticket() ? 'Vérification' : 'Connexion'}</h1>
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
          <button class="btn primary auth-go" type="submit" disabled={busy() || !username() || !password()}>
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
      </form>
    </main>
  );
}
