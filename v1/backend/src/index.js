require('dotenv').config();

// Génération/chargement des secrets persistants AVANT tout le reste
const { loadOrCreateSecrets, getJwtSecret } = require('./config/secrets');
loadOrCreateSecrets();
getJwtSecret(); // échoue immédiatement (et lisiblement) si le secret est invalide

const express = require('express');
const http = require('http');
const { Server } = require('socket.io');
const helmet = require('helmet');
const morgan = require('morgan');
const rateLimit = require('express-rate-limit');
const path = require('path');

const { initDb } = require('./config/database');
const { initSetupToken } = require('./routes/auth');
const errorHandler = require('./middleware/errorHandler');
const permissionsMiddleware = require('./middleware/permissions');

const authRoutes = require('./routes/auth').router;
const serverRoutes = require('./routes/servers');
const catalogRoutes = require('./routes/catalog');
const sourcesRoutes = require('./routes/sources');
const backupsRoutes = require('./routes/backups');
const vanillaRoutes = require('./routes/vanilla');
const settingsRoutes = require('./routes/settings');

const { setupLogsSocket, startLogStream, setIo: setLogsIo } = require('./websocket/logs');
const metrics = require('./services/metrics');
const installer = require('./services/installer');
const updater = require('./services/updater');

const PORT = process.env.PORT || 3000;

// ─── Init DB ────────────────────────────────────────────────
initDb();
require('./services/backup').migrateBackupLocation();

// Mises à jour coupées net (crash / redémarrage) : ancienne installation remise en place AVANT
// le reset ci-dessous ; leur container est recréé une fois le serveur HTTP démarré.
const interruptedUpdates = require('./services/updater').recoverInterruptedUpdates();

// Reset stuck installs/updates from a previous process crash
{
  const { getDb } = require('./config/database');
  const db = getDb();
  const at = new Date().toISOString();
  const reset = (status, kind, message) => db.prepare("UPDATE servers SET status = 'error', install_error = ? WHERE status = ?")
    .run(JSON.stringify({ kind, message, failures: [], at }), status).changes;
  const stuck = reset('installing', 'install', 'Installation interrompue par un arrêt de Craftarr')
    + reset('updating', 'update', 'Mise à jour interrompue par un arrêt de Craftarr');
  if (stuck > 0) console.log(`[Startup] ${stuck} serveur(s) bloqué(s) en installing/updating → réinitialisés à 'error'`);
}

// ─── Express ────────────────────────────────────────────────
const app = express();
const server = http.createServer(app);

app.use(helmet({ contentSecurityPolicy: false }));
// Pas de CORS : l'UI est servie sur la même origine (nginx en prod, proxy Vite en dev).
// L'ancien cors({ origin: '*' }) permettait à n'importe quel site d'appeler l'API.
app.use(express.json({ limit: '10mb' }));
// Express 5 : req.body vaut undefined sans corps JSON (Express 4 donnait {}) — les routes
// déstructurent req.body, on garde l'ancien comportement.
app.use((req, res, next) => { if (req.body === undefined) req.body = {}; next(); });
// Seules les erreurs et les modifications : l'interface interroge l'API en continu, les logs utiles
// (jeton de configuration, erreurs) étaient noyés
app.use(morgan('tiny', { skip: (req, res) => res.statusCode < 400 && ['GET', 'HEAD'].includes(req.method) }));

// Le backend n'est joignable que via nginx (1 proxy) : req.ip = vraie IP du client (X-Forwarded-For)
app.set('trust proxy', 1);

// 600/min : l'explorateur de fichiers, les métriques et plusieurs onglets ouverts dépassaient 200
const limiter = rateLimit({ windowMs: 60 * 1000, max: 600, standardHeaders: true });
app.use('/api/', limiter);

// Anti brute-force : 10 échecs / 15 min par IP sur la connexion et la création du compte admin.
// Les connexions réussies ne sont pas comptées (l'admin ne se bloque pas lui-même).
const authLimiter = rateLimit({
  windowMs: 15 * 60 * 1000,
  max: 10,
  standardHeaders: true,
  skipSuccessfulRequests: true,
  message: { error: 'Trop de tentatives — réessayez dans 15 minutes' },
});
app.use('/api/auth/login', authLimiter);
app.use('/api/auth/setup', authLimiter);
app.use('/api/auth/2fa/verify', authLimiter);

// Contrôle d'accès centralisé (rôles + permissions par serveur + journalisation)
app.use('/api', permissionsMiddleware);

// ─── Routes ─────────────────────────────────────────────────
app.use('/api/auth', authRoutes);
app.use('/api/servers', serverRoutes);
app.use('/api/catalog', catalogRoutes);
app.use('/api/sources', sourcesRoutes);
app.use('/api/servers', backupsRoutes);
app.use('/api/backups', require('./routes/backups').orphans);
app.use('/api/vanilla', vanillaRoutes);
app.use('/api/settings', settingsRoutes);

// Routes des fonctionnalités : routes/features/*.js exporte { mount: '/api/…', router } (ou un tableau).
// Chaque module protège lui-même ses routes (authMiddleware).
for (const f of require('fs').readdirSync(path.join(__dirname, 'routes', 'features')).filter(n => n.endsWith('.js')).sort()) {
  try {
    const mod = require(path.join(__dirname, 'routes', 'features', f));
    for (const { mount, router } of [].concat(mod)) app.use(mount, router);
  } catch (err) {
    console.error(`[Craftarr] Routes ${f} ignorées :`, err.message);
  }
}

app.get('/api/health', (req, res) => res.json({ ok: true }));
app.get('/api/openapi.json', (req, res) => res.json(require('./openapi').buildOpenApiSpec()));

app.use('/api', (req, res) => res.status(404).json({ error: 'Route inconnue' }));
app.use(errorHandler);

// ─── Socket.io ──────────────────────────────────────────────
const io = new Server(server, {
  transports: ['websocket', 'polling'],
});

// Authentification socket via JWT ou clé API
io.use((socket, next) => {
  // Token uniquement via auth ou en-têtes (pas en query string : il finirait dans les logs d'accès)
  const rawApiKey = socket.handshake.headers?.['x-api-key'];
  const xApiKey = typeof rawApiKey === 'string' ? rawApiKey.trim() : '';
  const authHeader = socket.handshake.headers?.authorization;
  const bearer = typeof authHeader === 'string' && authHeader.startsWith('Bearer ') ? authHeader.slice(7) : '';
  const credential = socket.handshake.auth?.token || xApiKey || bearer;
  if (!credential) return next(new Error('Token manquant'));
  try {
    const { user, apiKey } = require('./config/secrets').verifyCredential(credential);
    socket.user = user;
    if (apiKey) socket.apiKey = apiKey;
    next();
  } catch {
    next(new Error('Token invalide'));
  }
});

// Injection io dans les services
metrics.setIo(io);
const pregen = require('./services/pregen');
pregen.setIo(io);
installer.setIo(io);
updater.setIo(io);

// Setup handlers WebSocket
setupLogsSocket(io);
setLogsIo(io);

app.set('io', io);

// ─── Démarrage ──────────────────────────────────────────────
const { getDb } = require('./config/database');
const dockerService = require('./services/docker');
const rcon = require('./services/rcon');

async function reconcileServerStates() {
  const db = getDb();
  // Au démarrage de la machine, Docker peut répondre après nous
  for (let i = 0; i < 30; i++) {
    try { await dockerService.docker.ping(); break; } catch {
      if (i === 0) console.warn('[Craftarr] Docker ne répond pas encore, nouvel essai…');
      await new Promise(r => setTimeout(r, 2000));
    }
  }
  const activeServers = db.prepare("SELECT * FROM servers WHERE status IN ('starting', 'running') AND container_id IS NOT NULL").all();

  // Remettre tous les joueurs offline par défaut — la synchro RCON ci-dessous corrigera ensuite
  db.prepare('UPDATE players SET is_online = 0').run();

  for (const server of activeServers) {
    const state = await dockerService.getContainerStatus(server.container_id);
    if (state === 'unknown') continue; // Docker injoignable : statut inchangé
    if (state !== 'running') require('./websocket/logs').closeAllSessions(server.id, 'server_stop');
    if (state === 'removed') {
      db.prepare("UPDATE servers SET status = 'error' WHERE id = ?").run(server.id);
      console.log(`[Craftarr] Serveur ${server.id.slice(0, 8)} — container disparu, statut mis en erreur`);
    } else if (state === 'running') {
      // Relance le stream de logs pour capturer les événements joueurs dès le démarrage
      startLogStream(io, server.id);
      // Synchro des joueurs en ligne via RCON
      rcon.getPlayerList(server, { strict: true }).then(({ names }) => {
        require('./websocket/logs').closeAllSessions(server.id, 'unknown', new Set(names));
        for (const username of names) {
          db.prepare('UPDATE players SET is_online = 1 WHERE server_id = ? AND username = ?').run(server.id, username);
        }
      }).catch(() => {});
    }
  }
}

if (require.main === module) {
  server.listen(PORT, async () => {
    console.log(`[Craftarr] Backend démarré sur le port ${PORT}`);
    initSetupToken();
    // En arrière-plan : l'attente de Docker ne doit pas retarder les autres services
    reconcileServerStates().catch(err => console.error('[Craftarr] Synchronisation avec Docker impossible :', err.message));
    // Serveurs dont la mise à jour a été annulée au démarrage : on relance l'ancienne installation
    for (const id of interruptedUpdates) {
      updater.recreateAndStart(id)
        .then(() => startLogStream(io, id))
        .catch(err => {
          console.error(`[Startup] Relance de ${id.slice(0, 8)} impossible :`, err.message);
          getDb().prepare("UPDATE servers SET status = 'error' WHERE id = ?").run(id);
        });
    }
    metrics.startPolling();
    pregen.start();
    // Coupe-circuit des crashs en boucle (arrête un serveur qui redémarre sans fin)
    const crashGuard = require('./services/crashGuard');
    crashGuard.setIo(io);
    crashGuard.start();
    updater.scheduleUpdater();
    // Extensions (planificateur, veille, journal…) : abonnements au bus et tâches de fond
    require('./services/extensions').init({ events: require('./services/events'), io, app });
    require('./services/backup').scheduleBackups();
  });

  // ─── Arrêt propre ───────────────────────────────────────────
  const shutdown = (signal) => {
    console.log(`[Craftarr] ${signal} reçu, arrêt propre...`);
    metrics.stopPolling();
    pregen.stop();
    const exit = () => {
      try { getDb().close(); } catch {}
      console.log('[Craftarr] Serveur arrêté.');
      process.exit(0);
    };
    // io.close() ferme aussi les WebSockets : ouverts, ils bloquaient l'arrêt jusqu'au SIGKILL de Docker
    io.close(exit);
    setTimeout(exit, 5000).unref();
  };
  process.on('SIGTERM', () => shutdown('SIGTERM'));
  process.on('SIGINT', () => shutdown('SIGINT'));
}

app.app = app;
app.server = server;
module.exports = app;
