/**
 * Listes de joueurs d'un serveur arrêté : ops.json, whitelist.json, banned-players.json.
 * Serveur en marche, c'est Minecraft qui possède ces fichiers : passer par RCON.
 */
const crypto = require('crypto');
const fs = require('fs');
const path = require('path');
const { getDb } = require('../config/database');
const { uuidFor } = require('./playerData');

const DATA_PATH = process.env.DATA_PATH || '/data';
// Java : 1 à 16 caractères ; Bedrock (Floodgate) : même chose avec un préfixe « . » ou « * »
const NAME_RE = /^[.*]?\w{1,16}$/;

const fileOf = (serverId, name) => path.join(DATA_PATH, 'servers', serverId, 'server', name);
const sameName = username => entry => (entry?.name || '').toLowerCase() === username.toLowerCase();

function readList(serverId, name) {
  try {
    const list = JSON.parse(fs.readFileSync(fileOf(serverId, name), 'utf8'));
    return Array.isArray(list) ? list : [];
  } catch { return []; }
}

function writeList(serverId, name, list) {
  const file = fileOf(serverId, name);
  fs.mkdirSync(path.dirname(file), { recursive: true });
  fs.writeFileSync(file, JSON.stringify(list, null, 2));
}

/** UUID d'un joueur sur un serveur en online-mode=false (même calcul que Minecraft : MD5, version 3). */
function offlineUuid(username) {
  const h = crypto.createHash('md5').update(`OfflinePlayer:${username}`).digest();
  h[6] = (h[6] & 0x0f) | 0x30;
  h[8] = (h[8] & 0x3f) | 0x80;
  return dashed(h.toString('hex'));
}

const dashed = hex => hex.replace(/^(.{8})(.{4})(.{4})(.{4})(.{12})$/, '$1-$2-$3-$4-$5');

/**
 * UUID réel du joueur : déjà vu sur le serveur, sinon Mojang (ou calcul hors ligne).
 * Minecraft ignore une entrée sans UUID valide : avant, un joueur ajouté serveur arrêté ne l'était pas vraiment.
 */
async function resolveUuid(server, username) {
  const row = getDb().prepare('SELECT uuid FROM players WHERE server_id = ? AND LOWER(username) = LOWER(?)').get(server.id, username);
  const known = uuidFor(server.id, username, row?.uuid);
  if (known) return known;
  if (server.online_mode === 0) return offlineUuid(username);

  let res;
  try {
    res = await fetch(`https://api.mojang.com/users/profiles/minecraft/${encodeURIComponent(username)}`, { signal: AbortSignal.timeout(8000) });
  } catch {
    throw Object.assign(new Error('Mojang est injoignable : démarrez le serveur, puis réessayez'), { status: 503, expose: true });
  }
  if (res.ok && res.status !== 204) return dashed((await res.json()).id);
  if (res.status === 404 || res.status === 204) throw Object.assign(new Error(`Aucun compte Minecraft nommé « ${username} »`), { status: 404 });
  throw Object.assign(new Error(`Mojang a répondu ${res.status} : réessayez plus tard`), { status: 503, expose: true });
}

/** Ajoute le joueur à la liste s'il n'y est pas. */
async function add(server, name, username, extra = {}) {
  if (readList(server.id, name).some(sameName(username))) return;
  const uuid = await resolveUuid(server, username);
  writeList(server.id, name, [...readList(server.id, name), { uuid, name: username, ...extra }]);
}

function remove(server, name, username) {
  const list = readList(server.id, name);
  const next = list.filter(e => !sameName(username)(e));
  if (next.length !== list.length) writeList(server.id, name, next);
}

module.exports = { NAME_RE, readList, add, remove };
