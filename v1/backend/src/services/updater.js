const cron = require('node-cron');
const path = require('path');
const fs = require('fs');
const { randomUUID: uuidv4 } = require('crypto');
const { getDb } = require('../config/database');
const backupService = require('./backup');
const dockerService = require('./docker');
const installer = require('./installer');
const { getSourceApiKey } = require('./sourceAggregator');
const curseforge = require('./curseforge');
const modrinth = require('./modrinth');
const serverLock = require('./serverLock');

const installProgress = require('./installer/progress');

const { execSync } = require('child_process');

let io;
function setIo(ioInstance) { io = ioInstance; }

const DATA_PATH = process.env.DATA_PATH || '/data';

async function checkServerUpdate(server, { strict = false } = {}) {
  const db = getDb();
  const sourceRow = db.prepare('SELECT * FROM api_sources WHERE id = ?').get(server.modpack_source);
  if (!sourceRow) return null;

  const apiKey = getSourceApiKey(sourceRow);
  let latestVersionId = null;
  let latestVersion = null;
  let downloadUrl = null;
  let changelog = null;

  try {
    if (server.modpack_source === 'curseforge') {
      if (!apiKey) return null;
      const files = await curseforge.getModpackFiles(apiKey, server.modpack_id);
      // Le plus récent CLIENT pack : un server pack a un autre id que celui enregistré
      // (modpack_version_id = client pack) → « mise à jour disponible » en boucle sinon
      const latest = files.find(f => !f.isServerPack);
      if (!latest) return null;
      latestVersionId = String(latest.id);
      latestVersion = latest.displayName || latest.fileName;
      downloadUrl = latest.downloadUrl;
    } else if (server.modpack_source === 'modrinth') {
      const versions = await modrinth.getVersions(apiKey, server.modpack_id);
      const latest = versions[0];
      if (!latest) return null;
      latestVersionId = latest.id;
      latestVersion = latest.versionNumber;
      changelog = latest.changelog;
      downloadUrl = latest.files.find(f => f.primary)?.url || latest.files[0]?.url;
    } else {
      return null;
    }
  } catch (err) {
    console.error(`[Updater] Erreur check update ${server.id}:`, err.message);
    if (strict) throw Object.assign(new Error('La source du modpack ne répond pas : réessayez dans quelques minutes'), { status: 502, expose: true });
    return null;
  }

  if (!latestVersionId) return null;
  const isNew = latestVersionId !== server.modpack_version_id;
  return isNew ? { latestVersionId, latestVersion, downloadUrl, changelog } : null;
}

// Fichiers "données utilisateur" à préserver lors d'une mise à jour (les mondes : backupService.getWorldDirs)
const USER_CONFIG_FILES = ['server.properties', 'ops.json', 'whitelist.json', 'banned-players.json', 'banned-ips.json', 'usercache.json'];
const USER_CONFIG_DIRS = ['config', 'plugins'];

/**
 * Copie les données utilisateur (monde + configs) de l'ancienne installation vers la nouvelle.
 * Le serveur est arrêté à ce moment-là : la copie est plus fraîche que le backup pré-update
 * (aucune perte de la progression faite pendant l'installation).
 */
async function copyUserData(oldDir, newDir) {
  for (const name of [...backupService.getWorldDirs(oldDir), ...USER_CONFIG_FILES, ...USER_CONFIG_DIRS]) {
    const src = path.join(oldDir, name);
    if (!fs.existsSync(src)) continue;
    // Asynchrone : copier un gros monde en synchrone figeait toute l'interface plusieurs minutes
    await fs.promises.cp(src, path.join(newDir, name), { recursive: true, force: true });
  }
}

function fixOwnership(dir) {
  // Node tourne en root, MC en uid=1000
  try {
    execSync(`chown -R 1000:1000 "${dir}"`);
  } catch {
    try { execSync(`chmod -R 755 "${dir}"`); } catch {}
  }
}

/**
 * Recrée le container ; ne le démarre que si start est vrai (un serveur arrêté avant la mise à
 * jour reste arrêté — avant, une mise à jour automatique relançait un serveur coupé volontairement).
 */
async function recreateAndStart(serverId, { start = true } = {}) {
  const db = getDb();
  const fresh = db.prepare('SELECT * FROM servers WHERE id = ?').get(serverId);
  const { containerId, containerName } = await dockerService.createServerContainer(fresh);
  db.prepare('UPDATE servers SET container_id = ?, container_name = ?, status = ?, needs_recreate = 0 WHERE id = ?')
    .run(containerId, containerName, start ? 'starting' : 'stopped', serverId);
  if (start) await dockerService.startContainer(containerId, fresh);
}

/**
 * Mise à jour d'un modpack sans risque de perdre le serveur :
 *   1. backup pré-update,
 *   2. arrêt du serveur,
 *   3. installation de la nouvelle version dans server.staging/ (l'ancienne reste intacte),
 *   4. bascule : server/ → server.old/, server.staging/ → server/, copie monde + configs,
 *   5. redémarrage ; server.old/ n'est supprimé qu'une fois le nouveau container démarré.
 * En cas d'échec, l'ancienne installation est remise en place et redémarrée.
 */
async function applyUpdate(server, updateInfo) {
  const release = serverLock.acquire(server.id, 'mise à jour');
  try {
    return await doApplyUpdate(server, updateInfo);
  } finally {
    installProgress.clear(server.id);
    release();
  }
}

async function doApplyUpdate(server, updateInfo) {
  const db = getDb();
  const baseDir = path.join(DATA_PATH, 'servers', server.id);
  const serverDir = path.join(baseDir, 'server');
  const stagingDir = path.join(baseDir, 'server.staging');
  const oldDir = path.join(baseDir, 'server.old');
  // L'installation réécrit aussi mc_version / loader_type : tout restaurer en cas de rollback
  const previous = {
    modpack_version_id: server.modpack_version_id,
    modpack_version: server.modpack_version,
    mc_version: server.mc_version,
    loader_type: server.loader_type,
  };
  let swapped = false;
  const wasRunning = !!server.container_id && ['running', 'starting'].includes(server.status);

  const histId = uuidv4();
  db.prepare(`
    INSERT INTO update_history (id, server_id, from_version, to_version, status, changelog)
    VALUES (?, ?, ?, ?, 'pending', ?)
  `).run(histId, server.id, server.modpack_version, updateInfo.latestVersion, updateInfo.changelog || null);

  db.prepare('UPDATE servers SET status = ? WHERE id = ?').run('updating', server.id);
  installer.saveInstallError?.(server.id);
  if (io) {
    io.emit('server:status', { serverId: server.id, status: 'updating' });
    io.to(`server:${server.id}`).emit('server:update-start', { serverId: server.id, ...updateInfo });
  }
  installProgress.clear(server.id);
  installProgress.progress(server.id, 'backup', 'Sauvegarde du serveur avant la mise à jour', 3);
  // Journal de reprise : si le backend s'arrête en pleine mise à jour, recoverInterruptedUpdates()
  // remet l'ancienne installation en place au prochain démarrage (voir plus bas)
  writeUpdateState(baseDir, { histId, previous, phase: 'installing' });

  try {
    // 1. Backup complet pré-update (monde + inventaire + configs) — filet de sécurité
    const backup = await backupService.createBackup(server, 'pre-update');
    db.prepare('UPDATE update_history SET backup_id = ? WHERE id = ?').run(backup.id, histId);
    console.log(`[Updater] Backup pré-update créé: ${backup.filename}`);

    // 2. Arrêt et suppression du container existant (le monde est sauvegardé à l'arrêt)
    if (server.container_id) {
      installProgress.progress(server.id, 'backup', 'Arrêt du serveur', 12);
      try { await dockerService.stopContainer(server.container_id); } catch {}
      await dockerService.removeContainer(server.container_id);
      db.prepare('UPDATE servers SET container_id = NULL, container_name = NULL WHERE id = ?').run(server.id);
    }

    // 3. Installation fraîche dans le dossier de staging — server/ n'est pas touché
    db.prepare('UPDATE servers SET modpack_version_id = ?, modpack_version = ? WHERE id = ?')
      .run(updateInfo.latestVersionId, updateInfo.latestVersion, server.id);
    const serverWithNewVersion = db.prepare('SELECT * FROM servers WHERE id = ?').get(server.id);
    console.log(`[Updater] Installation fraîche de ${updateInfo.latestVersion} (staging)…`);
    await installer.freshInstallModpack(serverWithNewVersion, stagingDir);

    installProgress.progress(server.id, 'swap', 'Reprise du monde et des réglages', 84);
    // 4. Bascule + reprise des données utilisateur depuis l'ancienne installation
    if (fs.existsSync(oldDir)) fs.rmSync(oldDir, { recursive: true, force: true });
    fs.renameSync(serverDir, oldDir);
    fs.renameSync(stagingDir, serverDir);
    swapped = true;
    console.log('[Updater] Reprise du monde et des configs de l\'ancienne installation…');
    await copyUserData(oldDir, serverDir);
    fixOwnership(serverDir);

    // 5. Nouveau container avec les env vars de la nouvelle version
    installProgress.progress(server.id, 'container', 'Création du nouveau container', 92);
    await recreateAndStart(server.id, { start: wasRunning });
    writeUpdateState(baseDir, { histId, previous, phase: 'done' });
    await fs.promises.rm(oldDir, { recursive: true, force: true });
    clearUpdateState(baseDir);

    db.prepare('UPDATE update_history SET status = ? WHERE id = ?').run('success', histId);

    // 6. Nettoyage des anciens backups pré-update (garde les 15 derniers)
    await backupService.cleanOldBackups(server.id, 15, 'pre-update');

    if (io) io.to(`server:${server.id}`).emit('server:update-done', {
      serverId: server.id,
      version: updateInfo.latestVersion,
      changelog: updateInfo.changelog,
      status: wasRunning ? 'starting' : 'stopped',
    });
    if (io) io.emit('server:status', { serverId: server.id, status: wasRunning ? 'starting' : 'stopped' });
    installer.verifyPack?.(server.id);

    console.log(`[Updater] Serveur ${server.id} mis à jour vers ${updateInfo.latestVersion}`);
    require('./notify').notify({ serverName: server.name, level: 'success', title: 'Mise à jour réussie', message: `${server.modpack_version || '?'} → ${updateInfo.latestVersion}` });
  } catch (err) {
    console.error(`[Updater] Échec update serveur ${server.id}:`, err.message);
    db.prepare('UPDATE update_history SET status = ? WHERE id = ?').run('failed', histId);
    require('./notify').notify({ serverName: server.name, level: 'warn', title: 'Mise à jour annulée', message: `${updateInfo.latestVersion} : ${err.message}. L'ancienne version a été remise en place.` });

    // Rollback : remettre l'ancienne installation et la redémarrer
    try {
      if (swapped) {
        fs.rmSync(serverDir, { recursive: true, force: true });
        fs.renameSync(oldDir, serverDir);
      }
      fs.rmSync(stagingDir, { recursive: true, force: true });
      db.prepare('UPDATE servers SET modpack_version_id = ?, modpack_version = ?, mc_version = ?, loader_type = ? WHERE id = ?')
        .run(previous.modpack_version_id, previous.modpack_version, previous.mc_version, previous.loader_type, server.id);
      clearUpdateState(baseDir);
      await recreateAndStart(server.id, { start: wasRunning });
      console.log(`[Updater] Rollback effectué — ${server.id} remis sur ${previous.modpack_version}${wasRunning ? ' et relancé' : ''}`);
    } catch (rollbackErr) {
      db.prepare('UPDATE servers SET status = ? WHERE id = ?').run('error', server.id);
      console.error(`[Updater] Rollback impossible pour ${server.id}:`, rollbackErr.message);
    }
    // Après la remise en place : l'interface affichait « Mise à jour » sans jamais dire qu'elle avait échoué
    installer.saveInstallError?.(server.id, err, 'update');
    if (io) {
      const { status } = db.prepare('SELECT status FROM servers WHERE id = ?').get(server.id) || {};
      io.emit('server:status', { serverId: server.id, status });
      io.to(`server:${server.id}`).emit('server:update-error', { serverId: server.id, serverName: server.name, version: updateInfo.latestVersion, error: err.message });
    }
  }
}

// ─── Reprise après interruption ───────────────────────────────────────────────
const STATE_FILE = '.update-state.json';

function writeUpdateState(baseDir, state) {
  try { fs.writeFileSync(path.join(baseDir, STATE_FILE), JSON.stringify({ ...state, at: Date.now() })); }
  catch (err) { console.warn('[Updater] Journal de reprise non écrit :', err.message); }
}
function clearUpdateState(baseDir) {
  try { fs.rmSync(path.join(baseDir, STATE_FILE), { force: true }); } catch {}
}

/**
 * Au démarrage : une mise à jour coupée net (crash, redémarrage du backend/de la machine) laissait
 * le serveur en erreur, parfois sans dossier server/ (renommé server.old pendant la bascule).
 * Ici on annule proprement : ancienne installation remise en place, versions restaurées en base,
 * container recréé. Si la mise à jour était en fait terminée (phase « done »), on ne fait que nettoyer.
 * Retourne les ids des serveurs remis en place (leur container est à recréer).
 */
function recoverInterruptedUpdates() {
  const db = getDb();
  const root = path.join(DATA_PATH, 'servers');
  const recovered = [];
  let dirs = [];
  try { dirs = fs.readdirSync(root); } catch { return recovered; }

  for (const id of dirs) {
    const baseDir = path.join(root, id);
    const stateFile = path.join(baseDir, STATE_FILE);
    if (!fs.existsSync(stateFile)) continue;
    let state = {};
    try { state = JSON.parse(fs.readFileSync(stateFile, 'utf8')); } catch {}
    const serverDir = path.join(baseDir, 'server');
    const oldDir = path.join(baseDir, 'server.old');
    const stagingDir = path.join(baseDir, 'server.staging');
    try {
      if (state.phase === 'done') {
        // Nouvelle version installée et démarrée : il ne restait que le ménage
        fs.rmSync(oldDir, { recursive: true, force: true });
        if (state.histId) db.prepare("UPDATE update_history SET status = 'success' WHERE id = ? AND status = 'pending'").run(state.histId);
      } else {
        // Ancienne installation intacte dans server.old → elle redevient server/
        if (fs.existsSync(oldDir)) {
          fs.rmSync(serverDir, { recursive: true, force: true });
          fs.renameSync(oldDir, serverDir);
        }
        fs.rmSync(stagingDir, { recursive: true, force: true });
        const p = state.previous || {};
        if (p.modpack_version_id !== undefined) {
          db.prepare('UPDATE servers SET modpack_version_id = ?, modpack_version = ?, mc_version = ?, loader_type = ? WHERE id = ?')
            .run(p.modpack_version_id, p.modpack_version, p.mc_version, p.loader_type, id);
        }
        db.prepare("UPDATE servers SET status = 'stopped' WHERE id = ?").run(id);
        if (state.histId) db.prepare("UPDATE update_history SET status = 'failed' WHERE id = ?").run(state.histId);
        recovered.push(id);
        console.log(`[Updater] Mise à jour interrompue de ${id.slice(0, 8)} annulée — ancienne installation remise en place`);
      }
      fs.rmSync(stateFile, { force: true });
    } catch (err) {
      console.error(`[Updater] Reprise impossible pour ${id.slice(0, 8)} :`, err.message);
    }
  }
  return recovered;
}

async function checkAllServers() {
  const db = getDb();
  const servers = db.prepare('SELECT * FROM servers WHERE auto_update = 1').all();
  for (const server of servers) {
    // Jamais pendant une autre opération, ni sur un serveur en erreur (on ne l'empirerait pas)
    if (serverLock.busyReason(server) || !['running', 'stopped'].includes(server.status)) continue;
    const update = await checkServerUpdate(server);
    if (!update) continue;
    console.log(`[Updater] Nouvelle version disponible pour ${server.name}: ${update.latestVersion}`);
    if (io) io.emit('server:update-available', { serverId: server.id, serverName: server.name, ...update });

    // Des joueurs connectés : on ne les coupe pas, la mise à jour est retentée au prochain passage
    if (server.status === 'running') {
      // RCON muet : on ne sait pas s'il y a du monde, donc on ne coupe pas le serveur
      const players = await require('./rcon').getPlayerList(server, { strict: true }).then(r => r.names).catch(() => null);
      if (!players) {
        console.log(`[Updater] ${server.name} : liste des joueurs indisponible, mise à jour reportée`);
        continue;
      }
      if (players.length) {
        console.log(`[Updater] ${server.name} : ${players.length} joueur(s) connecté(s), mise à jour reportée`);
        if (io) io.to(`server:${server.id}`).emit('log', {
          serverId: server.id,
          line: `[Craftarr] Mise à jour ${update.latestVersion} disponible — reportée tant que des joueurs sont connectés`,
          timestamp: Date.now(),
        });
        continue;
      }
    }
    try {
      await applyUpdate(server, update);
    } catch (err) {
      console.error(`[Updater] ${server.name} :`, err.message);
    }
  }
}

function scheduleUpdater() {
  const raw = parseInt(process.env.UPDATE_CHECK_INTERVAL_HOURS || '6', 10);
  if (raw === 0) {
    console.log('[Updater] Vérification automatique désactivée (UPDATE_CHECK_INTERVAL_HOURS=0)');
    return;
  }
  // Une valeur hors 1-23 donnait une expression cron invalide et arrêtait le backend au démarrage
  const hours = Math.min(23, Math.max(1, Number.isNaN(raw) ? 6 : raw));
  const cronExpr = `0 */${hours} * * *`;
  cron.schedule(cronExpr, () => checkAllServers().catch(err => console.error('[Updater]', err.message)));
  console.log(`[Updater] Planifié toutes les ${hours}h (cron: ${cronExpr})`);
}

/**
 * Résout l'URL de téléchargement CurseForge pour une mise à jour.
 * Gère le cas downloadUrl=null via le CDN forgecdn, et préfère le server pack si disponible.
 */
async function resolveCurseForgeDownloadUrl(server, targetFile, allFiles) {
  const db = getDb();
  const sourceRow = db.prepare('SELECT * FROM api_sources WHERE id = ?').get(server.modpack_source);
  const { getSourceApiKey } = require('./sourceAggregator');
  const apiKey = getSourceApiKey(sourceRow);

  const serverPacks = (allFiles || []).filter(f => f.isServerPack);
  let resolvedFile = targetFile;

  // Chercher un server pack associé à ce fichier client
  if (targetFile.serverPackFileId) {
    let sp = serverPacks.find(f => String(f.id) === String(targetFile.serverPackFileId));
    if (!sp && apiKey) {
      try {
        sp = await curseforge.getFileById(apiKey, server.modpack_id, targetFile.serverPackFileId);
      } catch {}
    }
    if (sp) resolvedFile = sp;
  }
  // Pas de repli sur le server pack d'une autre version : l'installeur utilisera le client pack

  return resolvedFile.downloadUrl || buildCdnUrl(resolvedFile.id, resolvedFile.fileName);
}

function buildCdnUrl(fileId, fileName) {
  const id = parseInt(fileId, 10);
  return `https://mediafilez.forgecdn.net/files/${Math.floor(id / 1000)}/${id % 1000}/${encodeURIComponent(fileName)}`;
}

module.exports = {
  scheduleUpdater, checkServerUpdate, applyUpdate, resolveCurseForgeDownloadUrl, setIo,
  recoverInterruptedUpdates, recreateAndStart,
};
