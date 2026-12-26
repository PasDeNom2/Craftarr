import { render } from 'solid-js/web';
import { Route, Router, type RouteSectionProps } from '@solidjs/router';
import { Match, Switch, lazy, onMount } from 'solid-js';
import '@fontsource-variable/inter/wght.css';
import '@fontsource/jetbrains-mono/latin-300.css';
import '@fontsource/jetbrains-mono/latin-400.css';
import '@fontsource/jetbrains-mono/latin-500.css';
import './styles/design.css';
import './styles/app.css';
import { setUnauthorizedHandler } from './api/client';
import { auth, refreshAuth, sessionExpired } from './lib/session';
import { AuthPage } from './routes/Auth';
import { Shell } from './routes/Shell';
import { animateLayout } from './motion/layout';
import { NotFound } from './routes/Pages';
import { Fleet } from './routes/Fleet';

const NewServer = lazy(() => import('./routes/NewServer').then((m) => ({ default: m.NewServer })));
const Workspace = lazy(() => import('./routes/Workspace').then((m) => ({ default: m.Workspace })));
const Instance = lazy(() => import('./routes/Instance').then((m) => ({ default: m.Instance })));
const Activity = lazy(() => import('./routes/Activity').then((m) => ({ default: m.Activity })));
const Docs = lazy(() => import('./routes/Docs').then((m) => ({ default: m.Docs })));
setUnauthorizedHandler(sessionExpired);
animateLayout(document.getElementById('root')!);
// fichier de l'interface introuvable alors que Craftarr répond : il a été mis à jour depuis l'ouverture de l'onglet, la page est rechargée
addEventListener('vite:preloadError', async () => {
  if (Date.now() - Number(sessionStorage.getItem('craftarr-reload')) < 10_000 || !(await fetch('/api/healthz').catch(() => undefined))?.ok) return;
  sessionStorage.setItem('craftarr-reload', String(Date.now()));
  location.reload();
});
// pages chargées d'avance, une fois l'écran affiché : en changer n'attend plus le réseau
setTimeout(() => { for (const p of [NewServer, Workspace, Instance, Activity]) void p.preload(); }, 1500);

const currentUser = () => { const a = auth(); return a.kind === 'user' ? a.me : undefined; };
const offlineMessage = () => { const a = auth(); return a.kind === 'offline' ? a.message : ''; };

/* Pas de <Suspense> dans l'application : il active les « transitions » de Solid, qui préparent la page suivante en
   coulisses et perdent parfois une donnée arrivée à ce moment (panneau vide jusqu'au rechargement). motion/hold.ts
   évite l'éclair de contenu vide à sa place. */

/** Racine : l'état d'authentification décide de ce qui s'affiche ; l'URL garde la page demandée. */
function Root(props: RouteSectionProps) {
  onMount(() => void refreshAuth());
  return (
    <Switch>
      <Match when={auth().kind === 'loading'}><div class="boot" aria-busy="true" /></Match>
      <Match when={auth().kind === 'setup'}><AuthPage mode="setup" /></Match>
      <Match when={auth().kind === 'anon'}><AuthPage mode="login" /></Match>
      <Match when={auth().kind === 'offline'}>
        <main class="auth"><div class="auth-card panel"><div class="empty">
          <h1 class="display">Hors ligne</h1>
          <p>{offlineMessage()}</p>
          <button class="btn" type="button" onClick={() => void refreshAuth()}>Réessayer</button>
        </div></div></main>
      </Match>
      <Match when={currentUser()}>
        {(me) => <Shell me={me()}>{props.children}</Shell>}
      </Match>
    </Switch>
  );
}

render(
  () => (
    <Router root={Root}>
      <Route path="/" component={Fleet} />
      <Route path="/new" component={NewServer} />
      <Route path="/s/:id/:space?" component={Workspace} />
      <Route path="/activity" component={Activity} />
      <Route path="/docs" component={Docs} />
      <Route path="/settings" component={Instance} />
      <Route path="*" component={NotFound} />
    </Router>
  ),
  document.getElementById('root')!,
);
