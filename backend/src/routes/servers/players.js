// Joueurs (historique, kick/ban/op) et whitelist.
const express = require('express');
const fs = require('fs');
const path = require('path');
const { getDb } = require('../../config/database');
const authMiddleware = require('../../middleware/auth');
const { DATA_PATH } = require('./common');
const playerData = require('../../services/playerData');
const playerFiles = require('../../services/playerFiles');
const rcon = require('../../services/rcon');

// Durée d'une session en secondes (session ouverte = jusqu'à maintenant)
const DURATION_SQL = "(strftime('%s', COALESCE(left_at, datetime('now'))) - strftime('%s', joined_at))";

const router = express.Router();

// Le pseudo finit dans une commande console : format vérifié sur toutes les routes
const badName = () => Object.assign(new Error('Pseudo invalide'), { status: 400 });
router.param('username', (req, res, next, username) => next(playerFiles.NAME_RE.test(username) ? undefined : badName()));

// ─── Players ──────────────────────────────────────────────────────────────────

// Sync is_op depuis ops.json pour un serveur donné
function syncOpsFromFile(serverId) {
  try {
    const db = getDb();
    const opsPath = path.join(DATA_PATH, 'servers', serverId, 'server', 'ops.json');
    if (!fs.existsSync(opsPath)) return;
    const opNames = new Set(playerFiles.readList(serverId, 'ops.json').map(o => (o.name || '').toLowerCase()));
    // Reset all then set ops
    db.prepare('UPDATE players SET is_op = 0 WHERE server_id = ?').run(serverId);
    for (const name of opNames) {
      if (name) db.prepare('UPDATE players SET is_op = 1 WHERE server_id = ? AND LOWER(username) = ?').run(serverId, name);
    }
  } catch {}
}

// GET /api/servers/:id/players
router.get('/:id/players', authMiddleware, (req, res, next) => {
  try {
    const db = getDb();
    const server = db.prepare('SELECT id FROM servers WHERE id = ?').get(req.params.id);
    if (!server) return res.status(404).json({ error: 'Serveur introuvable' });
    syncOpsFromFile(req.params.id);
    const players = db.prepare(`
      SELECT p.*,
        (SELECT COUNT(*) FROM player_events WHERE server_id = p.server_id AND player_name = p.username) AS event_count,
        (SELECT COUNT(*) FROM player_events WHERE server_id = p.server_id AND player_name = p.username AND type = 'join') AS join_count,
        (SELECT COUNT(*) FROM player_events WHERE server_id = p.server_id AND player_name = p.username AND type = 'death') AS death_count,
        (SELECT COALESCE(SUM(${DURATION_SQL}), 0) FROM player_sessions WHERE server_id = p.server_id AND username = p.username) AS playtime_seconds,
        (SELECT COUNT(*) FROM player_sessions WHERE server_id = p.server_id AND username = p.username) AS session_count,
        (SELECT joined_at FROM player_sessions WHERE server_id = p.server_id AND username = p.username AND left_at IS NULL ORDER BY id DESC LIMIT 1) AS online_since
      FROM players p WHERE p.server_id = ? ORDER BY p.is_online DESC, p.last_seen DESC
    `).all(req.params.id);
    res.json(players);
  } catch (err) { next(err); }
});

// GET /api/servers/:id/players/overview?days=30 — vue d'ensemble : totaux + sessions de la période
// (les graphiques par jour / heure sont calculés côté navigateur, dans le fuseau de l'utilisateur)
router.get('/:id/players/overview', authMiddleware, (req, res, next) => {
  try {
    const db = getDb();
    const id = req.params.id;
    const days = Math.min(Math.max(parseInt(req.query.days) || 30, 1), 365);
    const since = `-${days} days`;
    const totals = db.prepare(`
      SELECT
        (SELECT COUNT(*) FROM players WHERE server_id = ?) AS players,
        (SELECT COUNT(*) FROM players WHERE server_id = ? AND is_online = 1) AS online,
        (SELECT COUNT(*) FROM players WHERE server_id = ? AND first_seen >= datetime('now', ?)) AS new_players,
        (SELECT COALESCE(SUM(${DURATION_SQL}), 0) FROM player_sessions WHERE server_id = ?) AS playtime_all,
        (SELECT COUNT(*) FROM player_sessions WHERE server_id = ?) AS sessions_all,
        (SELECT COUNT(*) FROM player_events WHERE server_id = ? AND type = 'death' AND timestamp >= datetime('now', ?)) AS deaths,
        (SELECT COUNT(*) FROM player_events WHERE server_id = ? AND type = 'chat' AND timestamp >= datetime('now', ?)) AS messages,
        (SELECT COUNT(*) FROM player_events WHERE server_id = ? AND type = 'advancement' AND timestamp >= datetime('now', ?)) AS advancements
    `).get(id, id, id, since, id, id, id, since, id, since, id, since);
    const sessions = db.prepare(`
      SELECT username, joined_at, left_at, reason FROM player_sessions
      WHERE server_id = ? AND (left_at IS NULL OR left_at >= datetime('now', ?))
      ORDER BY joined_at LIMIT 20000
    `).all(id, since);
    const newPlayers = db.prepare(`SELECT username, first_seen FROM players WHERE server_id = ? AND first_seen >= datetime('now', ?)`).all(id, since);

    // Pic de joueurs simultanés (toutes périodes confondues)
    const edges = [];
    for (const r of db.prepare('SELECT joined_at, left_at FROM player_sessions WHERE server_id = ?').all(id)) {
      edges.push([r.joined_at, 1], [r.left_at || '9999', -1]);
    }
    edges.sort((a, b) => (a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : a[1] - b[1]));
    let cur = 0, peak = 0, peakAt = null;
    for (const [t, d] of edges) { cur += d; if (cur > peak) { peak = cur; peakAt = t; } }

    res.json({ days, totals: { ...totals, peak, peak_at: peakAt }, sessions, newPlayers });
  } catch (err) { next(err); }
});

// GET /api/servers/:id/players/:username/profile — fiche complète d'un joueur
router.get('/:id/players/:username/profile', authMiddleware, (req, res, next) => {
  try {
    const db = getDb();
    const { id, username } = req.params;
    const player = db.prepare('SELECT * FROM players WHERE server_id = ? AND username = ?').get(id, username);
    if (!player) return res.status(404).json({ error: 'Joueur introuvable' });
    syncOpsFromFile(id);
    const summary = db.prepare(`
      SELECT COUNT(*) AS count, COALESCE(SUM(${DURATION_SQL}), 0) AS total, COALESCE(MAX(${DURATION_SQL}), 0) AS longest,
             MIN(joined_at) AS first, MAX(joined_at) AS last
      FROM player_sessions WHERE server_id = ? AND username = ?
    `).get(id, username);
    const sessions = db.prepare(`
      SELECT id, joined_at, left_at, reason, ${DURATION_SQL} AS duration FROM player_sessions
      WHERE server_id = ? AND username = ? ORDER BY id DESC LIMIT 500
    `).all(id, username);
    const eventCounts = Object.fromEntries(db.prepare(`
      SELECT type, COUNT(*) AS n FROM player_events WHERE server_id = ? AND player_name = ? GROUP BY type
    `).all(id, username).map(r => [r.type, r.n]));
    const world = playerData.readPlayerWorldData(id, username, player.uuid);
    if (!player.uuid && world.uuid) db.prepare('UPDATE players SET uuid = ? WHERE id = ?').run(world.uuid, player.id);
    res.json({
      player: { ...player, is_op: db.prepare('SELECT is_op FROM players WHERE id = ?').get(player.id).is_op, uuid: player.uuid || world.uuid },
      sessions: { ...summary, list: sessions },
      eventCounts,
      world,
    });
  } catch (err) { next(err); }
});

// GET /api/servers/:id/players/:username/events?type=chat&q=&before=<id>&limit=100
router.get('/:id/players/:username/events', authMiddleware, (req, res, next) => {
  try {
    const db = getDb();
    const limit = Math.min(parseInt(req.query.limit) || 100, 500);
    const where = ['server_id = ?', 'player_name = ?'];
    const args = [req.params.id, req.params.username];
    if (req.query.type) {
      const types = String(req.query.type).split(',').filter(Boolean).slice(0, 12);
      where.push(`type IN (${types.map(() => '?').join(',')})`);
      args.push(...types);
    }
    if (req.query.q) { where.push('detail LIKE ?'); args.push(`%${String(req.query.q).slice(0, 100)}%`); }
    if (req.query.before) { where.push('id < ?'); args.push(parseInt(req.query.before) || 0); }
    const offset = parseInt(req.query.offset) || 0;
    const events = db.prepare(`
      SELECT * FROM player_events WHERE ${where.join(' AND ')}
      ORDER BY id DESC LIMIT ? OFFSET ?
    `).all(...args, limit, offset);
    res.json(events);
  } catch (err) { next(err); }
});

// ─── Actions ──────────────────────────────────────────────────────────────────

/** Route sur un serveur existant ; les erreurs (RCON compris) remontent à l'interface. */
const onServer = fn => async (req, res, next) => {
  try {
    const server = getDb().prepare('SELECT * FROM servers WHERE id = ?').get(req.params.id);
    if (!server) return res.status(404).json({ error: 'Serveur introuvable' });
    const extra = await fn(server, req.params.username, req);
    res.json({ ok: true, ...extra });
  } catch (err) { next(err); }
};

// En marche (ou en démarrage), Minecraft possède ops.json / whitelist.json / banned-players.json
const isUp = server => ['running', 'starting'].includes(server.status);
const reasonOf = (req, fallback) => String(req.body?.reason || fallback).replace(/[\r\n]+/g, ' ').slice(0, 200);
const recordEvent = (server, username, type, detail = null) => getDb()
  .prepare('INSERT INTO player_events (server_id, player_name, type, detail) VALUES (?, ?, ?, ?)').run(server.id, username, type, detail);

// POST /api/servers/:id/players/:username/kick
router.post('/:id/players/:username/kick', authMiddleware, onServer(async (server, username, req) => {
  const reason = reasonOf(req, 'Kicked by admin');
  await rcon.sendCommand(server, `kick ${username} ${reason}`);
  recordEvent(server, username, 'kick', reason);
}));

// POST /api/servers/:id/players/:username/warn — message en jeu si le serveur tourne, toujours historisé
router.post('/:id/players/:username/warn', authMiddleware, onServer(async (server, username, req) => {
  const reason = reasonOf(req, 'Warning from admin');
  if (isUp(server)) await rcon.sendCommand(server, `tell ${username} [WARNING] ${reason}`);
  recordEvent(server, username, 'warn', reason);
}));

// POST /api/servers/:id/players/:username/ban
router.post('/:id/players/:username/ban', authMiddleware, onServer(async (server, username, req) => {
  const reason = reasonOf(req, 'Banned by admin');
  if (isUp(server)) await rcon.sendCommand(server, `ban ${username} ${reason}`);
  else {
    const created = `${new Date().toISOString().slice(0, 19).replace('T', ' ')} +0000`;
    await playerFiles.add(server, 'banned-players.json', username, { created, source: 'Craftarr', expires: 'forever', reason });
  }
  getDb().prepare('UPDATE players SET is_banned = 1, ban_reason = ? WHERE server_id = ? AND username = ?').run(reason, server.id, username);
  recordEvent(server, username, 'ban', reason);
}));

// DELETE /api/servers/:id/players/:username/ban
router.delete('/:id/players/:username/ban', authMiddleware, onServer(async (server, username) => {
  if (isUp(server)) await rcon.sendCommand(server, `pardon ${username}`);
  else playerFiles.remove(server, 'banned-players.json', username);
  getDb().prepare('UPDATE players SET is_banned = 0, ban_reason = NULL WHERE server_id = ? AND username = ?').run(server.id, username);
  recordEvent(server, username, 'unban');
}));

// POST /api/servers/:id/players/:username/op
router.post('/:id/players/:username/op', authMiddleware, onServer(async (server, username) => {
  if (isUp(server)) await rcon.sendCommand(server, `op ${username}`);
  else await playerFiles.add(server, 'ops.json', username, { level: 4, bypassesPlayerLimit: false });
  getDb().prepare('UPDATE players SET is_op = 1 WHERE server_id = ? AND username = ?').run(server.id, username);
}));

// DELETE /api/servers/:id/players/:username/op
router.delete('/:id/players/:username/op', authMiddleware, onServer(async (server, username) => {
  if (isUp(server)) await rcon.sendCommand(server, `deop ${username}`);
  else playerFiles.remove(server, 'ops.json', username);
  getDb().prepare('UPDATE players SET is_op = 0 WHERE server_id = ? AND username = ?').run(server.id, username);
}));

// GET /api/servers/:id/whitelist
router.get('/:id/whitelist', authMiddleware, (req, res) => {
  const server = getDb().prepare('SELECT id FROM servers WHERE id = ?').get(req.params.id);
  if (!server) return res.status(404).json({ error: 'Serveur introuvable' });
  res.json(playerFiles.readList(server.id, 'whitelist.json'));
});

// POST /api/servers/:id/whitelist { username }
router.post('/:id/whitelist', authMiddleware, onServer(async (server, _, req) => {
  const username = String(req.body?.username || '').trim();
  if (!playerFiles.NAME_RE.test(username)) throw badName();
  if (isUp(server)) {
    const reply = await rcon.sendCommand(server, `whitelist add ${username}`);
    if (/does not exist/i.test(reply)) throw Object.assign(new Error(`Aucun compte Minecraft nommé « ${username} »`), { status: 404 });
  } else await playerFiles.add(server, 'whitelist.json', username);
}));

// DELETE /api/servers/:id/whitelist/:username
router.delete('/:id/whitelist/:username', authMiddleware, onServer(async (server, username) => {
  if (isUp(server)) await rcon.sendCommand(server, `whitelist remove ${username}`);
  else playerFiles.remove(server, 'whitelist.json', username);
}));

module.exports = router;
