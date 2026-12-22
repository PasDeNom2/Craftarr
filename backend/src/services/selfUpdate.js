// @ts-check
/**
 * Mise à jour de Craftarr depuis l'interface.
 *
 * Les versions sont les tags vX.Y.Z du dépôt officiel. Le remplacement est confié à un container
 * temporaire (assets/self-update.sh) qui suit son avancement dans data/update/ : l'état survit au
 * redémarrage du backend, et l'interface le relit dès que la nouvelle version répond.
 */
const fs = require('fs');
const os = require('os');
const path = require('path');
const axios = require('axios');
const dockerService = require('./docker');
const { getDb } = require('../config/database');
const serverLock = require('./serverLock');

const REPO = 'PasDeNom2/Craftarr';
const API_URL = `https://api.github.com/repos/${REPO}`;
const GIT_URL = `https://github.com/${REPO}.git`;
// Client Docker + Compose + buildx + git
const HELPER_IMAGE = 'docker:29-cli';
const HELPER_LABEL = 'craftarr.updater';

const CHECK_TTL = 6 * 60 * 60 * 1000;
const RETRY_TTL = 10 * 60 * 1000;
const STATE_DIR = path.join(process.env.DATA_PATH || '/data', 'update');
const STATUS_FILE = path.join(STATE_DIR, 'status.json');
const LOG_FILE = path.join(STATE_DIR, 'update.log');

/** @typedef {{ version: string, notes: string, publishedAt: string | null }} Release */
/** @typedef {{ dir: string, data: string, project: string, socket: string, windows: boolean }} Install */

/** Version en service (fichier VERSION, modifié à chaque publication). */
const currentVersion = (() => {
  try { return fs.readFileSync(path.join(__dirname, '..', '..', 'VERSION'), 'utf8').trim(); } catch { return '0.0.0'; }
})();

/** @param {number} status @param {string} message @param {string} [code] */
const httpError = (status, message, code) => Object.assign(new Error(message), { status, code, expose: true });

/** Compare deux versions X.Y.Z. @param {string} a @param {string} b @returns {number} */
function compareVersions(a, b) {
  const [x, y] = [a, b].map(v => v.split('.').map(Number));
  for (let i = 0; i < 3; i++) if (x[i] !== y[i]) return x[i] - y[i];
  return 0;
}

/** Plus haute version stable parmi des noms de tags. @param {string[]} tags @returns {string | null} */
function highestVersion(tags) {
  return tags
    .map(t => /^v(\d+\.\d+\.\d+)$/.exec(t)?.[1])
    .filter(v => v !== undefined)
    .sort(compareVersions)
    .pop() || null;
}

/** Notes de version : message du commit publié, sans son préfixe ni ses signatures. @param {string} message */
function releaseNotes(message) {
  return message
    .replace(/^release:\s*v?[\d.]+\s*(?:[—–-]\s*)?/i, '')
    .replace(/^(co-authored-by|signed-off-by):.*$/gim, '')
    .trim();
}

// ─── Recherche d'une nouvelle version ────────────────────────
/** @type {{ release: Release | null, checkedAt: number, failed: boolean }} */
let cache = { release: null, checkedAt: 0, failed: false };
/** @type {Promise<void> | null} */
let checking = null;

/** Interroge GitHub (une seule requête à la fois). N'échoue jamais : le résultat est dans `cache`. */
function check() {
  checking ||= (async () => {
    try {
      const opts = { timeout: 8000, headers: { Accept: 'application/vnd.github+json', 'User-Agent': 'craftarr' } };
      const { data: tags } = await axios.get(`${API_URL}/tags?per_page=100`, opts);
      const version = highestVersion(tags.map((/** @type {{ name: string }} */ t) => t.name));
      let release = cache.release;
      if (version && version !== release?.version) {
        const { data } = await axios.get(`${API_URL}/commits/v${version}`, opts);
        release = {
          version,
          notes: releaseNotes(String(data.commit?.message || '')),
          publishedAt: data.commit?.committer?.date || null,
        };
      }
      cache = { release, checkedAt: Date.now(), failed: false };
    } catch (err) {
      console.warn('[Mise à jour] Recherche impossible :', /** @type {Error} */ (err).message);
      cache = { ...cache, checkedAt: Date.now(), failed: true };
    } finally {
      checking = null;
    }
  })();
  return checking;
}

// ─── Installation en place ───────────────────────────────────
/**
 * Retrouve l'installation d'après nos propres containers (étiquettes posées par Docker Compose).
 * @returns {Promise<Install>}
 */
async function findInstall() {
  const { docker } = dockerService;
  let info;
  try { info = await docker.getContainer(os.hostname()).inspect(); } catch { throw httpError(409, 'Craftarr ne tourne pas dans Docker', 'not_docker'); }
  const labels = info.Config?.Labels || {};
  const project = labels['com.docker.compose.project'];
  const ownDir = labels['craftarr.install-dir']; // posé par une mise à jour précédente sous Windows
  const dir = ownDir || labels['com.docker.compose.project.working_dir'];
  const data = (info.Mounts || []).find(m => m.Destination === '/data')?.Source;
  if (!project || !dir || !data) throw httpError(409, 'Craftarr n\'a pas été installé avec Docker Compose', 'not_compose');

  // Fichiers Compose choisis à la main : impossible de garantir le même résultat
  const files = (labels['com.docker.compose.project.config_files'] || '').split(',').map(f => f.split(/[\\/]/).pop() || '');
  if (!ownDir && files.some(f => f && !/^docker-compose(\.override)?\.ya?ml$/.test(f))) {
    throw httpError(409, 'Installation avec des fichiers Compose personnalisés', 'custom_compose');
  }

  // Socket Docker réel (différent de /var/run/docker.sock avec Docker « rootless »)
  const proxies = await docker.listContainers({
    filters: { label: [`com.docker.compose.project=${project}`, 'com.docker.compose.service=docker-proxy'] },
  });
  const socket = proxies[0]?.Mounts?.find(m => m.Destination === '/var/run/docker.sock')?.Source || '/var/run/docker.sock';
  return { dir, data, project, socket, windows: /^[a-z]:[\\/]/i.test(dir) };
}

/** Options du container temporaire. @param {Install} install @param {string} to */
function helperOptions(install, to) {
  // Sous Linux et macOS, même chemin des deux côtés : « ./data » garde son sens pour Compose
  const dir = install.windows ? '/craftarr' : install.dir;
  const mount = (/** @type {string} */ Source, /** @type {string} */ Target) => ({ Type: /** @type {'bind'} */ ('bind'), Source, Target });
  return {
    name: `${install.project}-updater`,
    Image: HELPER_IMAGE,
    Entrypoint: ['sh', '-c', fs.readFileSync(path.join(__dirname, '..', 'assets', 'self-update.sh'), 'utf8')],
    Cmd: [],
    WorkingDir: '/tmp',
    Labels: { [HELPER_LABEL]: install.project },
    Env: [
      `UPD_DIR=${dir}`,
      'UPD_DATA=/craftarr-data',
      'UPD_STATE=/craftarr-data/update',
      `UPD_PROJECT=${install.project}`,
      `UPD_REPO=${GIT_URL}`,
      `UPD_FROM=${currentVersion}`,
      `UPD_TO=${to}`,
      ...(install.windows ? [`UPD_WIN_DIR=${install.dir}`, `UPD_WIN_DATA=${install.data}`] : []),
    ],
    HostConfig: {
      AutoRemove: true,
      SecurityOpt: ['label=disable'], // SELinux : accès au dossier d'installation
      Mounts: [
        mount(install.dir, dir),
        mount(install.data, '/craftarr-data'),
        mount(install.socket, '/var/run/docker.sock'),
      ],
    },
  };
}

// ─── Avancement ──────────────────────────────────────────────
let launching = false;

/** @param {Record<string, any>} job */
function writeStatus(job) {
  fs.mkdirSync(STATE_DIR, { recursive: true });
  // Remplacement, pas écriture directe : le fichier précédent appartient à root
  fs.writeFileSync(`${STATUS_FILE}.new`, JSON.stringify({ ...job, updatedAt: Date.now() }));
  fs.renameSync(`${STATUS_FILE}.new`, STATUS_FILE);
}

/** @returns {Record<string, any> | null} */
function readStatus() {
  try { return JSON.parse(fs.readFileSync(STATUS_FILE, 'utf8')); } catch { return null; }
}

/** Dernières lignes du journal. */
function readLog(lines = 60) {
  try {
    return fs.readFileSync(LOG_FILE, 'utf8').split(/\r?\n/).filter(Boolean).slice(-lines).map(l => l.slice(0, 500));
  } catch { return []; }
}

async function helperRunning() {
  const found = await dockerService.docker.listContainers({ filters: { label: [HELPER_LABEL] } });
  // Une autre installation (développement à côté de la production) peut se mettre à jour en même temps
  const mine = (await findInstall()).project;
  return found.some(c => c.Labels?.[HELPER_LABEL] === mine);
}

/** Mise à jour en cours ou dernière mise à jour. */
async function currentJob() {
  let job = readStatus();
  if (!job) return null;
  if (job.state === 'running' && !launching) {
    const alive = await helperRunning().catch(() => true); // Docker injoignable : on ne conclut rien
    // Relu après coup : le container a pu finir entre les deux
    job = readStatus() || job;
    if (!alive && job.state === 'running') {
      job = { ...job, state: 'failed', code: 'interrupted', rolledBack: false };
      writeStatus(job);
    }
  }
  return { ...job, log: readLog() };
}

async function status() {
  const age = Date.now() - cache.checkedAt;
  if (age > (cache.failed ? RETRY_TTL : CHECK_TTL)) {
    const pending = check();
    if (!cache.checkedAt) await pending; // ensuite, réponse immédiate et rafraîchissement en arrière-plan
  }
  let unsupported = null;
  try { await findInstall(); } catch (err) { unsupported = /** @type {any} */ (err).code || 'docker'; }
  const { release } = cache;
  return {
    current: currentVersion,
    latest: release?.version || null,
    available: !!release && compareVersions(release.version, currentVersion) > 0,
    notes: release?.notes || '',
    publishedAt: release?.publishedAt || null,
    checkedAt: cache.checkedAt || null,
    checkFailed: cache.failed,
    unsupported,
    job: await currentJob(),
  };
}

/** Lance la mise à jour vers la dernière version publiée. */
async function start() {
  if (launching || (await currentJob())?.state === 'running') throw httpError(409, 'Une mise à jour est déjà en cours');
  launching = true;
  try {
    await check();
    const to = cache.release?.version;
    if (cache.failed || !to) throw httpError(502, 'Impossible de joindre GitHub pour vérifier la dernière version');
    if (compareVersions(to, currentVersion) <= 0) throw httpError(409, 'Craftarr est déjà à jour');
    const install = await findInstall();

    // Le redémarrage du backend couperait une installation ou une sauvegarde en cours
    const servers = /** @type {any[]} */ (getDb().prepare('SELECT id, name, status FROM servers').all());
    const busy = servers.find(s => serverLock.busyReason(s));
    if (busy) throw httpError(409, `Une opération est en cours sur « ${busy.name} » : attendez qu'elle se termine`);

    const job = { state: 'running', step: 'prepare', code: '', rolledBack: false, from: currentVersion, to };
    fs.rmSync(LOG_FILE, { force: true });
    writeStatus(job);
    launch(install, job).finally(() => { launching = false; });
    return { ...job, log: [] };
  } catch (err) {
    launching = false;
    throw err;
  }
}

/** Télécharge l'image du container temporaire puis le démarre. @param {Install} install @param {Record<string, any>} job */
async function launch(install, job) {
  try {
    await dockerService.ensureImage(HELPER_IMAGE);
    const opts = helperOptions(install, job.to);
    // Reste d'une mise à jour coupée net (machine redémarrée)
    await dockerService.docker.getContainer(opts.name).remove({ force: true }).catch(() => {});
    const container = await dockerService.docker.createContainer(opts);
    await container.start();
    console.log(`[Mise à jour] ${job.from} → ${job.to} : container ${opts.name} démarré`);
  } catch (err) {
    console.error('[Mise à jour] Démarrage impossible :', /** @type {Error} */ (err).message);
    fs.writeFileSync(LOG_FILE, `${/** @type {Error} */ (err).message}\n`);
    writeStatus({ ...job, state: 'failed', code: 'helper', rolledBack: true });
  }
}

module.exports = {
  status, check, start, currentVersion,
  _internals: { compareVersions, highestVersion, releaseNotes, helperOptions, findInstall, STATE_DIR },
};
