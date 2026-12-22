/**
 * Vérification d'un modpack installé : chaque fichier prévu par le pack est cherché sur le serveur
 * et comparé (taille + empreinte). Les manquants et les abîmés sont ensuite retéléchargés un par un.
 *
 * États d'un fichier :
 *   ok · missing (absent) · corrupted (contenu différent) · replaced (autre version présente) ·
 *   disabled (désactivé ici) · removed (mis à la corbeille ici) · client (inutile sur un serveur)
 * Seuls missing et corrupted sont des anomalies : les choix faits dans Craftarr sont respectés.
 */
const fs = require('fs');
const path = require('path');
const { getDb } = require('../config/database');
const serverLock = require('./serverLock');
const { readModInfo } = require('./modJar');
const { expectedFiles, isSupported } = require('./packContents');
const { downloadPackFile, matches } = require('./installer/packFile');
const { safeJoin, runPool } = require('./installer/download');
const { readIgnoredProjects } = require('./installer/curseforge');

const DATA_PATH = process.env.DATA_PATH || '/data';
const PROBLEMS = new Set(['missing', 'corrupted']);

const baseDirOf = id => path.join(DATA_PATH, 'servers', id);
const serverDirOf = id => path.join(baseDirOf(id), 'server');
const reportFile = id => path.join(baseDirOf(id), 'pack-check.json');
const httpError = (status, message) => Object.assign(new Error(message), { status });

/** @type {Map<string, any>} Vérification ou réparation en cours (serverId → état) */
const jobs = new Map();
const verified = new Map(); // fichier → { key, ok } : pas de nouveau calcul d'empreinte si rien n'a bougé
const MAX_VERIFIED = 5000;

const listNames = dir => { try { return fs.readdirSync(dir); } catch { return []; } };
const isJar = name => /\.jar$/i.test(name);

/** Nom d'un mod sans sa version : « jei-1.21.1-neoforge-19.21.0.247.jar » → « jei ». */
function stem(name) {
  return name.toLowerCase()
    .replace(/\.jar(\.disabled)?$/, '')
    .replace(/[\s_+.[\]()-]+/g, ' ')
    .split(' ')
    .filter(w => w && !/^[a-z]{0,2}\d+x?[a-z]?\d*$/.test(w) && !['forge', 'fabric', 'neoforge', 'quilt', 'mc', 'minecraft', 'universal', 'all', 'release', 'beta', 'alpha'].includes(w))
    .join('');
}

/** Empreinte du dossier mods/ : dit si le dernier rapport est encore d'actualité. */
function modsSignature(id) {
  return listNames(path.join(serverDirOf(id), 'mods')).filter(n => /\.jar(\.disabled)?$/i.test(n)).sort().join('|');
}

async function isIntact(abs, file) {
  const st = fs.statSync(abs);
  const key = `${st.size}:${st.mtimeMs}:${file.sha512 || file.sha1 || file.crc || file.size}`;
  const hit = verified.get(abs);
  if (hit?.key === key) return hit.ok;
  const ok = await matches(abs, file);
  if (verified.size > MAX_VERIFIED) verified.clear();
  verified.set(abs, { key, ok });
  return ok;
}

/** Compare le dossier du serveur au contenu du pack. onStep(i, total, nom) suit l'avancement. */
async function compare(server, expected, onStep = (..._args) => {}) {
  const root = serverDirOf(server.id);
  const modsDir = path.join(root, 'mods');
  const ignored = readIgnoredProjects(root);
  const present = listNames(modsDir).filter(isJar);
  const planned = new Set(expected.files.map(f => f.name.toLowerCase()));
  const extras = present.filter(n => !planned.has(n.toLowerCase()));
  const trash = new Set(listNames(path.join(root, '.craftarr', 'trash', 'mods')).map(n => n.replace(/^\d{13}-/, '')));
  const byStem = new Map(extras.map(n => [stem(n), n]));
  const usedExtras = new Set();

  const files = new Array(expected.files.length);
  let step = 0;
  await runPool(expected.files.map((file, i) => ({ file, i })), 4, async ({ file, i }) => {
    const abs = safeJoin(root, file.path);
    const reason = file.reason || (file.projectId && ignored.has(file.projectId) ? 'client uniquement' : null);
    const entry = {
      path: file.path, name: file.name, title: file.title || null, size: file.size || null,
      pageUrl: file.pageUrl || null, thumbnailUrl: file.thumbnailUrl || null, reason, status: 'ok',
    };
    if (fs.existsSync(abs)) {
      // Un fichier de configuration est fait pour être modifié : seuls les jars sont comparés
      if (isJar(file.name) && !(await isIntact(abs, file))) entry.status = 'corrupted';
    } else if (fs.existsSync(`${abs}.disabled`)) entry.status = 'disabled';
    else if (reason) entry.status = 'client';
    else {
      const other = isJar(file.name) && stem(file.name) ? byStem.get(stem(file.name)) : null;
      if (other) { entry.status = 'replaced'; entry.replacedBy = other; usedExtras.add(other); }
      else entry.status = trash.has(file.name) ? 'removed' : 'missing';
    }
    files[i] = entry;
    onStep(++step, expected.files.length, file.name);
  });

  const summary = { expected: 0, ok: 0, missing: 0, corrupted: 0, replaced: 0, disabled: 0, removed: 0, client: 0, extra: 0 };
  for (const f of files) {
    summary[f.status]++;
    if (f.status !== 'client') summary.expected++;
  }
  const extra = extras.filter(n => !usedExtras.has(n)).sort();
  summary.extra = extra.length;
  return { mode: expected.mode, files, extra, summary };
}

function saveReport(server, result) {
  const report = {
    ...result, checkedAt: new Date().toISOString(),
    versionId: server.modpack_version_id, version: server.modpack_version, signature: modsSignature(server.id),
  };
  try { fs.writeFileSync(reportFile(server.id), JSON.stringify(report)); } catch (err) {
    console.warn('[PackCheck] Rapport non enregistré :', err.message);
  }
  return report;
}

/** Dernier rapport et opération en cours. stale : les mods ont changé depuis. */
function state(server) {
  const job = jobs.get(server.id) || null;
  let report = null;
  try { report = JSON.parse(fs.readFileSync(reportFile(server.id), 'utf8')); } catch { /* jamais vérifié */ }
  if (report && report.versionId !== server.modpack_version_id) report = null; // autre version du pack
  const stale = !!report && report.signature !== modsSignature(server.id);
  if (report) delete report.signature;
  return { supported: isSupported(server), job, report, stale };
}

async function runCheck(server, job) {
  const expected = await expectedFiles(server);
  return saveReport(server, await compare(server, expected, (done, total, current) => Object.assign(job, { done, total, current })));
}

/** Démarre une opération de fond ; une seule à la fois par serveur. */
function start(server, kind, work) {
  if (!isSupported(server)) throw httpError(400, 'Ce serveur ne vient pas d\'un modpack CurseForge ou Modrinth');
  if (jobs.get(server.id)?.running) throw httpError(409, 'Une vérification est déjà en cours sur ce serveur');
  const job = { kind, running: true, done: 0, total: 0, current: null, startedAt: Date.now(), error: null };
  jobs.set(server.id, job);
  return Promise.resolve().then(() => work(job)).then(
    result => { Object.assign(job, { running: false, current: null }); return result; },
    err => {
      Object.assign(job, { running: false, current: null, error: err.isAxiosError ? 'La source du modpack ne répond pas : réessayez dans quelques minutes' : err.message });
      console.warn(`[PackCheck] ${server.id.slice(0, 8)} : ${err.message}`);
    },
  );
}

const check = server => start(server, 'check', job => runCheck(server, job));

/** Mods actifs : id principal → fichier. */
async function activeMods(modsDir) {
  const ids = new Map();
  for (const name of listNames(modsDir).filter(isJar)) {
    const id = readModInfo(path.join(modsDir, name))?.ids?.[0];
    if (id) ids.set(id, name);
    await new Promise(resolve => setImmediate(resolve)); // l'interface reste réactive avec 400 mods
  }
  return ids;
}

/**
 * Retélécharge les fichiers manquants ou abîmés, puis revérifie tout.
 * only : chemins choisis (un mod retiré ou désactivé peut ainsi être remis), sinon toutes les anomalies.
 */
function repair(server, only = null) {
  return start(server, 'repair', job => serverLock.withLock(server.id, 'réparation du modpack', async () => {
    const expected = await expectedFiles(server);
    const { files } = await compare(server, expected);
    const wanted = only && new Set(only);
    const todo = expected.files.filter((f, i) => (wanted
      ? wanted.has(f.path) && !['ok', 'client'].includes(files[i].status)
      : PROBLEMS.has(files[i].status)));

    const root = serverDirOf(server.id);
    const trash = path.join(root, '.craftarr', 'trash', 'mods');
    const tmp = path.join(baseDirOf(server.id), 'pack-repair');
    const installed = [];
    const failed = [];
    const active = todo.length ? await activeMods(path.join(root, 'mods')) : new Map();
    Object.assign(job, { done: 0, total: todo.length });
    fs.rmSync(tmp, { recursive: true, force: true });
    fs.mkdirSync(tmp, { recursive: true });
    try {
      // Un par un : l'écran suit chaque fichier, et la source n'est pas saturée de demandes
      for (const [i, file] of todo.entries()) {
        Object.assign(job, { current: file.name, percent: 0 });
        const dest = safeJoin(root, file.path);
        const part = path.join(tmp, `${i}-${file.name.replace(/[^\w.+-]/g, '_')}`);
        try {
          if (file.unknown) throw new Error('retiré de CurseForge');
          const disabled = `${dest}.disabled`;
          if (fs.existsSync(disabled) && await matches(disabled, file)) {
            fs.renameSync(disabled, dest); // simplement réactivé
            installed.push(file.name);
            job.done = i + 1;
            continue;
          }
          await downloadPackFile(file, part, pct => { job.percent = pct; });
          const id = isJar(file.name) ? readModInfo(part)?.ids?.[0] : null;
          if (id && active.has(id) && active.get(id) !== file.name) {
            throw new Error(`une autre version de ce mod est déjà présente (${active.get(id)})`);
          }
          if (id) active.set(id, file.name);
          fs.mkdirSync(path.dirname(dest), { recursive: true });
          if (fs.existsSync(dest)) { // abîmé : mis à la corbeille, jamais effacé
            fs.mkdirSync(trash, { recursive: true });
            fs.renameSync(dest, path.join(trash, `${Date.now()}-${file.name}`));
          }
          fs.renameSync(part, dest);
          installed.push(file.name);
        } catch (err) {
          failed.push({ path: file.path, name: file.name, title: file.title || null, pageUrl: file.pageUrl || null, error: err.message });
        }
        job.done = i + 1;
      }
    } finally {
      fs.rmSync(tmp, { recursive: true, force: true });
    }
    job.current = null;
    // Relu en base : l'état du serveur a pu changer pendant les téléchargements
    const { status } = /** @type {any} */ (getDb().prepare('SELECT status FROM servers WHERE id = ?').get(server.id) || {});
    job.result = { installed, failed, restartRequired: installed.length > 0 && ['running', 'starting'].includes(status) };
    console.log(`[PackCheck] ${server.id.slice(0, 8)} : ${installed.length} fichier(s) remis, ${failed.length} échec(s)`);
    saveReport(server, await compare(server, expected));
    return job.result;
  }));
}

module.exports = { check, repair, state, isSupported, _internals: { compare, stem, jobs } };
