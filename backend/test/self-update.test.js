// Mise à jour de Craftarr depuis l'interface : versions, droits, lancement et suivi (Docker et GitHub simulés).
const { describe, it, before, after, beforeEach } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const axios = require('axios');
const { useTempDataPath } = require('./helpers');

const dataDir = useTempDataPath();
const app = require('../src/index');
const { getDb } = require('../src/config/database');
const { signUserToken } = require('../src/config/secrets');
const { docker } = require('../src/services/docker');
const serverLock = require('../src/services/serverLock');
const { currentVersion, _internals } = require('../src/services/selfUpdate');

const stateDir = path.join(dataDir, 'update');
const orig = { get: axios.get, getContainer: docker.getContainer, listContainers: docker.listContainers, listImages: docker.listImages, createContainer: docker.createContainer };
let baseUrl, admin, alice, created, helperAlive, tag, labels;

const call = async (p, { method = 'GET', token = admin } = {}) => {
  const res = await fetch(baseUrl + p, { method, headers: { Authorization: `Bearer ${token}` } });
  return { status: res.status, body: await res.json() };
};
const writeState = job => {
  fs.mkdirSync(stateDir, { recursive: true });
  fs.writeFileSync(path.join(stateDir, 'status.json'), JSON.stringify(job));
};
const until = async fn => { for (let i = 0; i < 100 && !fn(); i++) await new Promise(r => setTimeout(r, 10)); assert.ok(fn()); };

before(async () => {
  const db = getDb();
  for (const [name, role] of [['root', 'admin'], ['alice', 'user']]) {
    db.prepare('INSERT INTO users (id, username, password_hash, role) VALUES (?, ?, ?, ?)').run(name, name, 'x', role);
    const token = signUserToken(db.prepare('SELECT * FROM users WHERE id = ?').get(name));
    if (role === 'admin') admin = token; else alice = token;
  }
  axios.get = async url => {
    if (url.includes('/tags')) return { data: [{ name: 'v1.0.0' }, { name: tag }, { name: 'nightly' }] };
    return { data: { commit: { message: `release: ${tag} — titre\n\n- nouveauté\n\nCo-Authored-By: x <y@z>`, committer: { date: '2026-01-01T00:00:00Z' } } } };
  };
  docker.getContainer = () => ({
    inspect: async () => ({ Config: { Labels: labels }, Mounts: [{ Destination: '/data', Source: '/opt/craftarr/data' }] }),
    remove: async () => {},
  });
  docker.listContainers = async ({ filters }) => (filters.label[0] === 'craftarr.updater' && helperAlive ? [{ Labels: { 'craftarr.updater': 'craftarr' } }] : []);
  docker.listImages = async () => [{ Id: 'x' }];
  docker.createContainer = async opts => ({ start: async () => { created = opts; helperAlive = true; } });
  await new Promise(r => { app.server.listen(0, '127.0.0.1', r); });
  baseUrl = `http://127.0.0.1:${app.server.address().port}`;
});

after(() => {
  axios.get = orig.get;
  Object.assign(docker, { getContainer: orig.getContainer, listContainers: orig.listContainers, listImages: orig.listImages, createContainer: orig.createContainer });
  app.server.close();
  app.server.closeAllConnections();
});

beforeEach(async () => {
  created = null; helperAlive = false; tag = 'v99.0.0';
  labels = {
    'com.docker.compose.project': 'craftarr',
    'com.docker.compose.project.working_dir': '/opt/craftarr',
    'com.docker.compose.project.config_files': '/opt/craftarr/docker-compose.yml',
  };
  fs.rmSync(stateDir, { recursive: true, force: true });
  await call('/api/update/check', { method: 'POST' });
});

describe('versions', () => {
  it('le fichier VERSION est au format X.Y.Z', () => assert.match(currentVersion, /^\d+\.\d+\.\d+$/));
  it('choisit la plus haute version stable, comparée par nombres', () => {
    assert.equal(_internals.highestVersion(['v2.9.0', 'v2.10.1', 'v2.10.0', 'v3.0.0-beta', 'test']), '2.10.1');
    assert.equal(_internals.highestVersion([]), null);
  });
  it('nettoie les notes de version', () => {
    assert.equal(_internals.releaseNotes('release: v2.1.0 — Titre\n\n- a\n\nCo-Authored-By: b <c>'), 'Titre\n\n- a');
  });
});

describe('/api/update', () => {
  it('annonce la nouvelle version et ses notes', async () => {
    const { status, body } = await call('/api/update');
    assert.equal(status, 200);
    assert.deepEqual([body.current, body.latest, body.available, body.unsupported, body.job], [currentVersion, '99.0.0', true, null, null]);
    assert.equal(body.notes, 'titre\n\n- nouveauté');
  });

  it('est réservée aux administrateurs', async () => {
    assert.equal((await call('/api/update', { token: alice })).status, 403);
    assert.equal((await call('/api/update/start', { method: 'POST', token: alice })).status, 403);
    assert.equal(created, null);
  });

  it('lance un container temporaire vers la dernière version, une seule fois', async () => {
    const { status, body } = await call('/api/update/start', { method: 'POST' });
    assert.equal(status, 202);
    assert.equal(body.to, '99.0.0');
    await until(() => created);
    assert.ok(created.Env.includes('UPD_TO=99.0.0'));
    assert.deepEqual(created.HostConfig.Mounts.map(m => [m.Source, m.Target]), [
      ['/opt/craftarr', '/opt/craftarr'], ['/opt/craftarr/data', '/craftarr-data'], ['/var/run/docker.sock', '/var/run/docker.sock'],
    ]);
    assert.equal((await call('/api/update')).body.job.state, 'running');
    assert.equal((await call('/api/update/start', { method: 'POST' })).status, 409);
  });

  it('refuse si Craftarr est à jour', async () => {
    tag = `v${currentVersion}`;
    assert.equal((await call('/api/update/start', { method: 'POST' })).status, 409);
    assert.equal(created, null);
  });

  it('refuse pendant une opération sur un serveur', async () => {
    const id = '11111111-1111-1111-1111-111111111111';
    const cols = getDb().prepare('PRAGMA table_info(servers)').all().filter(c => c.notnull && c.dflt_value === null && !['id', 'name'].includes(c.name));
    getDb().prepare(`INSERT INTO servers (id, name${cols.map(c => `, ${c.name}`).join('')}) VALUES (?, ?${', ?'.repeat(cols.length)})`)
      .run(id, 'Survie', ...cols.map(c => (/INT/i.test(c.type) ? 1 : 'x')));
    const release = serverLock.acquire(id, 'backup');
    const { status, body } = await call('/api/update/start', { method: 'POST' });
    release();
    getDb().prepare('DELETE FROM servers').run();
    assert.equal(status, 409);
    assert.match(body.error, /Survie/);
  });

  it('signale une installation non prise en charge', async () => {
    labels['com.docker.compose.project.config_files'] = '/opt/craftarr/docker-compose.yml,/opt/craftarr/perso.yml';
    assert.equal((await call('/api/update')).body.unsupported, 'custom_compose');
    labels = {};
    assert.equal((await call('/api/update')).body.unsupported, 'not_compose');
    assert.equal((await call('/api/update/start', { method: 'POST' })).status, 409);
  });

  it('une mise à jour dont le container a disparu est déclarée interrompue', async () => {
    writeState({ state: 'running', step: 'build', from: '1.0.0', to: '99.0.0' });
    const { body } = await call('/api/update');
    assert.deepEqual([body.job.state, body.job.code], ['failed', 'interrupted']);
  });
});

it('sous Windows, monte le dossier sur un chemin Linux et transmet les chemins d\'origine', () => {
  const o = _internals.helperOptions({ dir: 'C:\\Craftarr', data: 'C:\\Craftarr\\data', project: 'p', socket: '/s', windows: true }, '2.0.0');
  assert.deepEqual([o.HostConfig.Mounts[0].Source, o.HostConfig.Mounts[0].Target], ['C:\\Craftarr', '/craftarr']);
  assert.ok(o.Env.includes('UPD_WIN_DATA=C:\\Craftarr\\data'));
});
