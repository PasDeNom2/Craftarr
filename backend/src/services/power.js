/**
 * Démarrage, arrêt et redémarrage d'un serveur, partagés par l'API et le planificateur.
 * L'appelant détient le verrou du serveur (serverLock) et diffuse les événements.
 */
const { getDb } = require('../config/database');

const byId = id => getDb().prepare('SELECT * FROM servers WHERE id = ?').get(id);
const setStatus = (id, status) => getDb().prepare('UPDATE servers SET status = ? WHERE id = ?').run(status, id);

/** Appel Docker dont l'erreur peut être montrée dans l'interface (port occupé : message clair). */
async function dockerCall(server, fn) {
  try {
    return await fn();
  } catch (err) {
    if (/port is already allocated|address already in use|ports are not available/i.test(err.message || '')) {
      throw Object.assign(
        new Error(`Le port ${server.port} est déjà utilisé par un autre programme sur cette machine : changez le port du serveur, ou libérez-le`),
        { status: 409 },
      );
    }
    err.expose = true;
    throw err;
  }
}

/**
 * Remplace le container par un nouveau, avec les paramètres actuels. Retourne le serveur à jour.
 * En cas d'échec de création, le serveur passe en erreur avant de relancer l'exception.
 */
async function recreateContainer(server) {
  const docker = require('./docker');
  const db = getDb();
  if (server.container_id) await docker.removeContainer(server.container_id).catch(() => {});
  db.prepare("UPDATE servers SET container_id = NULL, container_name = NULL, status = 'stopped' WHERE id = ?").run(server.id);

  let created;
  try {
    created = await dockerCall(server, () => docker.createServerContainer(byId(server.id)));
  } catch (err) {
    setStatus(server.id, 'error');
    throw err;
  }
  db.prepare('UPDATE servers SET container_id = ?, container_name = ?, needs_recreate = 0 WHERE id = ?')
    .run(created.containerId, created.containerName, server.id);
  return byId(server.id);
}

/** Recrée le container puis le démarre. */
async function recreate(server) {
  const fresh = await recreateContainer(server);
  await dockerCall(fresh, () => require('./docker').startContainer(fresh.container_id, fresh));
  setStatus(server.id, 'starting');
}

/** Paramètres modifiés, ou container supprimé en dehors de Craftarr (docker prune…) : à recréer. */
async function mustRecreate(server) {
  if (server.needs_recreate) return true;
  return await require('./docker').getContainerStatus?.(server.container_id) === 'removed';
}

async function start(server) {
  if (await mustRecreate(server)) return recreate(server);
  await dockerCall(server, () => require('./docker').startContainer(server.container_id, server));
  setStatus(server.id, 'starting');
}

async function restart(server) {
  if (await mustRecreate(server)) return recreate(server);
  await dockerCall(server, () => require('./docker').restartContainer(server.container_id, server));
  // « starting » : le flux de logs repasse en « running » sur la ligne Done
  setStatus(server.id, 'starting');
}

async function stop(server) {
  await dockerCall(server, () => require('./docker').stopContainer(server.container_id));
  setStatus(server.id, 'stopped');
  getDb().prepare('UPDATE players SET is_online = 0 WHERE server_id = ?').run(server.id);
}

module.exports = { start, stop, restart, recreate };
