const { getDb } = require('../config/database');
const dockerService = require('../services/docker');
const metrics = require('../services/metrics');
const { createDiagnoser } = require('../services/logDiagnostics');
const serverLock = require('../services/serverLock');
const installProgress = require('../services/installer/progress');
const { hasServerPerm } = require('../middleware/permissions');

// Lignes produites par le relevé RCON de Craftarr (joueurs/TPS toutes les 15 s). Sur un serveur
// calme, elles remplissaient à elles seules les 200 dernières lignes : la console restait vide.
const RCON_NOISE = /Thread RCON (Client|Listener)|\[minecraft\/RconClient\]|RCON Client \/[\d.:]+ (started|shutting down)/;
const RECENT_LINES = 300;

// ─── Player log parsing ───────────────────────────────────────────────────────
// Cache UUID: serverId -> { playerName -> uuid }
const uuidCache = {};

let _io = null;
function setIo(io) { _io = io; }

// Raison de déconnexion (« lost connection: Timed out ») : la ligne arrive juste avant « left the game »
const pendingReason = {};

// ─── Sessions ─────────────────────────────────────────────────
function openSession(db, serverId, username) {
  // Une session restée ouverte (déconnexion manquée) est close maintenant
  db.prepare("UPDATE player_sessions SET left_at = datetime('now'), reason = COALESCE(reason, 'unknown') WHERE server_id = ? AND username = ? AND left_at IS NULL")
    .run(serverId, username);
  db.prepare("INSERT INTO player_sessions (server_id, username, joined_at) VALUES (?, ?, datetime('now'))").run(serverId, username);
}
function closeSession(db, serverId, username, reason) {
  db.prepare("UPDATE player_sessions SET left_at = datetime('now'), reason = ? WHERE server_id = ? AND username = ? AND left_at IS NULL")
    .run(reason || null, serverId, username);
}
/** Ferme toutes les sessions ouvertes d'un serveur (arrêt, crash) ou seulement celles des joueurs absents. */
function closeAllSessions(serverId, reason, keepOnline = null) {
  const db = getDb();
  const open = db.prepare('SELECT username FROM player_sessions WHERE server_id = ? AND left_at IS NULL').all(serverId);
  for (const { username } of open) {
    if (keepOnline && keepOnline.has(username)) continue;
    closeSession(db, serverId, username, reason);
    db.prepare('UPDATE players SET is_online = 0 WHERE server_id = ? AND username = ?').run(serverId, username);
  }
}

function parsePlayerEvent(serverId, line) {
  try {
    const db = getDb();

    // Extraction du message après l'en-tête de log (vanilla/Fabric, Forge/NeoForge, Paper)
    const headerMatch = line.match(/^\[[^\]]*\](?: \[[^\]]*\])*: (.*)$/);
    if (!headerMatch) {
      // Ligne hors format standard : on conserve uniquement la détection d'UUID
      const uuidMatch = line.match(/UUID of player (\S+) is ([0-9a-f-]{36})/i);
      if (uuidMatch) {
        if (!uuidCache[serverId]) uuidCache[serverId] = {};
        uuidCache[serverId][uuidMatch[1]] = uuidMatch[2];
      }
      return;
    }
    const msg = headerMatch[1];

    // Chat testé en premier pour empêcher toute injection via un message joueur
    const chatMatch = msg.match(/^(?:\[Not Secure\] )?<([^>]+)> (.+)$/);
    if (chatMatch) {
      db.prepare(`INSERT INTO player_events (server_id, player_name, type, detail) VALUES (?, ?, 'chat', ?)`).run(serverId, chatMatch[1], chatMatch[2]);
      return;
    }

    // Correspondance UUID : "UUID of player Steve is 069a79f4-..."
    const uuidMatch = msg.match(/^UUID of player (\S+) is ([0-9a-f-]{36})/i);
    if (uuidMatch) {
      if (!uuidCache[serverId]) uuidCache[serverId] = {};
      uuidCache[serverId][uuidMatch[1]] = uuidMatch[2];
      return;
    }

    // « Steve[/1.2.3.4:5678] logged in with entity id 123 at (x, y, z) »
    const loginMatch = msg.match(/^([.*]?\w{1,16})\[\/([^\]]+)\] logged in with entity id/);
    if (loginMatch) {
      const ip = loginMatch[2].replace(/:\d+$/, '');
      db.prepare('UPDATE players SET last_ip = ? WHERE server_id = ? AND username = ?').run(ip, serverId, loginMatch[1]);
      (pendingReason[serverId] ||= {})['ip:' + loginMatch[1]] = ip;
      return;
    }

    // « Steve lost connection: Timed out »
    const lostMatch = msg.match(/^([.*]?\w{1,16}) lost connection: (.+)$/);
    if (lostMatch) {
      (pendingReason[serverId] ||= {})[lostMatch[1]] = lostMatch[2].trim().slice(0, 200);
      return;
    }

    // Succès : « Steve has made the advancement [Stone Age] »
    const advMatch = msg.match(/^([.*]?\w{1,16}) has (?:made the advancement|completed the challenge|reached the goal) \[(.+)\]$/);
    if (advMatch) {
      db.prepare(`INSERT INTO player_events (server_id, player_name, type, detail) VALUES (?, ?, 'advancement', ?)`).run(serverId, advMatch[1], advMatch[2]);
      return;
    }

    // Connexion
    const joinMatch = msg.match(/^([.*]?\w{1,16}) joined the game$/);
    if (joinMatch) {
      const username = joinMatch[1];
      const uuid = uuidCache[serverId]?.[username] || null;
      db.prepare(`
        INSERT INTO players (server_id, username, uuid, first_seen, last_seen, is_online)
        VALUES (?, ?, ?, datetime('now'), datetime('now'), 1)
        ON CONFLICT(server_id, username) DO UPDATE SET last_seen = datetime('now'), is_online = 1, uuid = COALESCE(excluded.uuid, uuid)
      `).run(serverId, username, uuid);
      const ip = pendingReason[serverId]?.['ip:' + username];
      if (ip) { db.prepare('UPDATE players SET last_ip = ? WHERE server_id = ? AND username = ?').run(ip, serverId, username); delete pendingReason[serverId]['ip:' + username]; }
      db.prepare(`INSERT INTO player_events (server_id, player_name, type, detail) VALUES (?, ?, 'join', NULL)`).run(serverId, username);
      openSession(db, serverId, username);
      _io?.emit('player:status', { serverId, username, is_online: 1 });
      require('../services/events').emit('player:join', { serverId, username });
      return;
    }

    // Déconnexion
    const leaveMatch = msg.match(/^([.*]?\w{1,16}) left the game$/);
    if (leaveMatch) {
      const username = leaveMatch[1];
      const reason = pendingReason[serverId]?.[username] || null;
      if (pendingReason[serverId]) delete pendingReason[serverId][username];
      db.prepare(`UPDATE players SET is_online = 0, last_seen = datetime('now') WHERE server_id = ? AND username = ?`).run(serverId, username);
      db.prepare(`INSERT INTO player_events (server_id, player_name, type, detail) VALUES (?, ?, 'leave', ?)`).run(serverId, username, reason);
      closeSession(db, serverId, username, reason);
      _io?.emit('player:status', { serverId, username, is_online: 0 });
      require('../services/events').emit('player:leave', { serverId, username, reason });
      return;
    }

    // Commande : « Steve issued server command: /cmd »
    const cmdMatch = msg.match(/^([.*]?\w{1,16}) issued server command: (.+)$/);
    if (cmdMatch) {
      db.prepare(`INSERT INTO player_events (server_id, player_name, type, detail) VALUES (?, ?, 'command', ?)`).run(serverId, cmdMatch[1], cmdMatch[2]);
      return;
    }

    // Morts (ancrées au début du message pour éviter les faux positifs)
    const deathPatterns = [
      /^([.*]?\w{1,16}) was (.+)$/,
      /^([.*]?\w{1,16}) died(?: (.+))?$/,
      /^([.*]?\w{1,16}) fell (.+)$/,
      /^([.*]?\w{1,16}) drowned(?: .+)?$/,
      /^([.*]?\w{1,16}) burned(?: .+)?$/,
      /^([.*]?\w{1,16}) blew up(?: .+)?$/,
      /^([.*]?\w{1,16}) hit the ground(?: .+)?$/,
      /^([.*]?\w{1,16}) suffocated(?: .+)?$/,
      /^([.*]?\w{1,16}) went up in flames(?: .+)?$/,
      /^([.*]?\w{1,16}) starved(?: .+)?$/,
    ];
    for (const pat of deathPatterns) {
      const m = msg.match(pat);
      if (m) {
        // Considéré comme une mort uniquement si le joueur existe en base
        const player = db.prepare('SELECT id FROM players WHERE server_id = ? AND username = ?').get(serverId, m[1]);
        if (player) {
          db.prepare(`INSERT INTO player_events (server_id, player_name, type, detail) VALUES (?, ?, 'death', ?)`).run(serverId, m[1], msg);
          return;
        }
      }
    }
  } catch {
    // Never crash the log stream due to parsing errors
  }
}

// serverId → container suivi (null tant que le container n'est pas créé)
const activeStreams = new Map();

/** « Démarrage » → « En ligne ». */
function markRunning(io, serverId) {
  const { changes } = getDb().prepare("UPDATE servers SET status = 'running' WHERE id = ? AND status = 'starting'").run(serverId);
  if (!changes) return;
  io.emit('server:status', { serverId, status: 'running' });
  require('../services/events').emit('server:started', { serverId });
}

/**
 * Rattrape un serveur resté « Démarrage » alors que le flux de logs a manqué la suite :
 * démarrage terminé, ou container arrêté entre-temps.
 */
async function settleStarting(io, server) {
  if (serverLock.busyReason(server)) return;
  const state = await dockerService.getContainerStatus(server.container_id);
  if (state === 'running') {
    if (await dockerService.hasFinishedStarting(server.container_id)) markRunning(io, server.id);
  } else if (['exited', 'dead', 'removed'].includes(state)) {
    const { changes } = getDb().prepare("UPDATE servers SET status = 'error' WHERE id = ? AND status = 'starting' AND container_id = ?")
      .run(server.id, server.container_id);
    if (changes) io.emit('server:status', { serverId: server.id, status: 'error' });
  }
}

function setupLogsSocket(io) {
  io.on('connection', socket => {
    socket.on('logs:subscribe', async ({ serverId }) => {
      if (!serverId) return;
      if (!hasServerPerm(socket.user, serverId, 'view')) {
        socket.emit('logs:error', { serverId, error: 'Permission refusée' });
        return;
      }
      const alreadySubscribed = socket.rooms.has(`server:${serverId}`);
      socket.join(`server:${serverId}`);
      const status = getDb().prepare('SELECT status FROM servers WHERE id = ?').get(serverId)?.status;
      if (status === 'installing' || status === 'updating') installProgress.replay(socket, serverId);

      // Envoie les 200 dernières lignes uniquement au premier abonnement (évite les doublons)
      if (!alreadySubscribed) {
        const db = getDb();
        const srv = db.prepare('SELECT container_id FROM servers WHERE id = ?').get(serverId);
        if (srv?.container_id) {
          // On remonte loin puis on retire le bruit RCON pour envoyer les vraies dernières lignes
          dockerService.getRecentLogs(srv.container_id, 5000).then(lines => {
            lines.filter(l => !RCON_NOISE.test(l)).slice(-RECENT_LINES)
              .forEach(line => socket.emit('log', { serverId, line, timestamp: Date.now() }));
          }).catch(() => {});
        }
      }

      // Lance (ou attend) le stream si pas encore actif
      if (!activeStreams.has(serverId)) {
        startLogStream(io, serverId);
      }

      // Push immédiat des métriques sans attendre le prochain tick du polling
      metrics.pushImmediate(socket, serverId);
    });

    socket.on('logs:unsubscribe', ({ serverId }) => {
      socket.leave(`server:${serverId}`);
    });

  });

  // Filet de sécurité : tout serveur en marche doit avoir son flux (événements joueurs, statut),
  // même si le flux a été coupé (erreur Docker, redémarrage automatique du container…)
  setInterval(() => {
    try {
      const active = getDb().prepare("SELECT id, status, container_id FROM servers WHERE status IN ('starting', 'running') AND container_id IS NOT NULL").all();
      for (const server of active) {
        if (!activeStreams.has(server.id)) startLogStream(io, server.id);
        if (server.status === 'starting') settleStarting(io, server).catch(() => {});
      }
    } catch {}
  }, 15_000).unref();
}

/**
 * Démarre le stream Docker pour un serveur.
 * Si le container_id n'est pas encore connu (installation en cours),
 * réessaie toutes les 3 secondes jusqu'à 40 fois (~2 min).
 */
function startLogStream(io, serverId, { attempt = 0, since = Date.now() } = {}) {
  const db = getDb();
  const server = db.prepare('SELECT container_id FROM servers WHERE id = ?').get(serverId);
  // Déjà suivi (un container recréé a un nouvel identifiant : on suit alors le nouveau)
  if (attempt === 0 && activeStreams.has(serverId) && activeStreams.get(serverId) === (server?.container_id || null)) return;

  if (!server?.container_id) {
    if (attempt >= 40) {
      // Abandon après ~2 minutes
      console.warn(`[Logs] Abandon stream ${serverId.slice(0, 8)} après ${attempt} tentatives`);
      activeStreams.delete(serverId);
      return;
    }
    // Réessai dans 3 secondes
    activeStreams.set(serverId, null);
    setTimeout(() => {
      if (activeStreams.get(serverId) === null) startLogStream(io, serverId, { attempt: attempt + 1 });
    }, 3000).unref();
    return;
  }

  console.log(`[Logs] Démarrage stream pour serveur ${serverId.slice(0, 8)} (tentative ${attempt + 1})`);

  // Un container recréé remplace l'ancien : la fin du flux précédent ne concerne plus ce serveur
  const containerId = server.container_id;
  const isCurrent = () => activeStreams.get(serverId) === containerId;
  activeStreams.set(serverId, containerId);

  // since : pas de relecture des anciens logs (évite les événements joueurs en double)
  const diagnose = createDiagnoser();
  dockerService.streamContainerLogs(
    containerId,
    line => {
      if (RCON_NOISE.test(line)) return;
      io.to(`server:${serverId}`).emit('log', { serverId, line, timestamp: Date.now() });
      const hint = diagnose(line);
      if (hint) {
        console.warn(`[Logs] ${serverId.slice(0, 8)} ${hint}`);
        io.to(`server:${serverId}`).emit('log', { serverId, line: hint, timestamp: Date.now() });
      }
      parsePlayerEvent(serverId, line);
      if (dockerService.isDoneLine(line)) markRunning(io, serverId);
    },
    err => {
      console.error(`[Logs] Erreur stream ${serverId.slice(0, 8)}:`, err.message);
      if (!isCurrent()) return;
      activeStreams.delete(serverId);
      if (err.statusCode === 404 || /no such container/i.test(err.message || '')) {
        const db = getDb();
        db.prepare("UPDATE servers SET status = 'error' WHERE id = ? AND status IN ('starting', 'running')")
          .run(serverId);
        io.emit('server:status', { serverId, status: 'error' });
      }
    },
    async () => {
      const endedAt = Date.now();
      const state = await dockerService.getContainerStatus(containerId);
      if (!isCurrent()) return;
      // Flux coupé (proxy Docker, relance automatique après un crash…) mais serveur toujours là :
      // on reprend à l'instant de la coupure
      if (['running', 'restarting', 'unknown'].includes(state)) {
        setTimeout(() => {
          if (!isCurrent()) return;
          activeStreams.delete(serverId);
          startLogStream(io, serverId, { since: endedAt });
        }, state === 'running' ? 200 : 3000).unref();
        return;
      }
      const db = getDb();
      const changed = db.prepare("UPDATE servers SET status = 'stopped' WHERE id = ? AND status = 'running'")
        .run(serverId);
      if (changed.changes > 0) {
        io.emit('server:status', { serverId, status: 'stopped' });
      }
      require('../services/events').emit('server:stopped', { serverId });
      // Tous les joueurs sont offline quand le serveur s'arrête
      closeAllSessions(serverId, 'server_stop');
      db.prepare('UPDATE players SET is_online = 0 WHERE server_id = ?').run(serverId);
      activeStreams.delete(serverId);
    },
    { since: since / 1000 }
  );
}

module.exports = { setupLogsSocket, startLogStream, setIo, closeAllSessions, parsePlayerEvent };
