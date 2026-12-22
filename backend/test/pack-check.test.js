const { test, before, after } = require('node:test');
const assert = require('node:assert/strict');
const crypto = require('node:crypto');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const zlib = require('node:zlib');
const AdmZip = require('adm-zip');
const { useTempDataPath, src } = require('./helpers');

const DATA = useTempDataPath();
process.env.ENCRYPTION_KEY = 'x'.repeat(32);
const { initDb, getDb } = require(src('config/database'));

/** Jar Fabric minimal : assez pour que son identifiant soit lu. */
const jar = (id, extra = '') => {
  const zip = new AdmZip();
  zip.addFile('fabric.mod.json', Buffer.from(JSON.stringify({ schemaVersion: 1, id, version: '1.0' })));
  zip.addFile('data.txt', Buffer.from(extra || id));
  return zip.toBuffer();
};
const sha1 = buf => crypto.createHash('sha1').update(buf).digest('hex');

const JARS = { a: jar('alpha'), b: jar('beta'), c: jar('gamma'), nested: jar('delta') };
const pack = new AdmZip();
pack.addFile('mods/', Buffer.alloc(0));
pack.addFile('mods/nested.jar', JARS.nested);
const PACK = pack.toBuffer();

let base;
const srv = http.createServer((req, res) => {
  if (req.url === '/pack.zip') {
    const m = (req.headers.range || '').match(/bytes=(\d+)-(\d+)/);
    if (req.method === 'HEAD' || !m) { res.writeHead(200, { 'content-length': PACK.length, 'accept-ranges': 'bytes' }); return res.end(req.method === 'HEAD' ? undefined : PACK); }
    const part = PACK.subarray(+m[1], +m[2] + 1);
    res.writeHead(206, { 'content-length': part.length });
    return res.end(part);
  }
  const body = JARS[req.url.slice(1).replace('.jar', '')];
  if (!body) { res.writeHead(404); return res.end(); }
  res.writeHead(200, { 'content-length': body.length });
  return res.end(body);
});

// Contenu du pack fourni par le test au lieu des API de CurseForge / Modrinth
let files = [];
const contentsPath = require.resolve(src('services/packContents'));
require.cache[contentsPath] = /** @type {any} */ ({
  id: contentsPath, filename: contentsPath, loaded: true,
  exports: { isSupported: s => s.modpack_source === 'modrinth', expectedFiles: async () => ({ mode: 'modrinth', files }) },
});
const axios = require('axios');
const realGet = axios.get;
const packCheck = require(src('services/packCheck'));
const { listZip } = require(src('services/remoteZip'));

const ID = '11111111-2222-4333-8444-555555555555';
const mods = path.join(DATA, 'servers', ID, 'server', 'mods');
const server = () => /** @type {any} */ (getDb().prepare('SELECT * FROM servers WHERE id = ?').get(ID));
const file = (name, key, extra = {}) => ({ path: `mods/${name}`, name, urls: [`${base}/${key}.jar`], sha1: JARS[key] && sha1(JARS[key]), size: JARS[key]?.length, reason: null, ...extra });
const statusOf = report => Object.fromEntries(report.files.map(f => [f.name, f.status]));

before(async () => {
  initDb();
  // Pas de réseau : l'API Modrinth ne connaît aucun fichier
  axios.get = /** @type {any} */ ((url, opts) => (String(url).includes('modrinth.com') ? Promise.reject(new Error('hors ligne')) : realGet(url, opts)));
  await new Promise(r => { srv.listen(0, '127.0.0.1', () => r(undefined)); });
  base = `http://127.0.0.1:${/** @type {any} */ (srv.address()).port}`;
  getDb().prepare(`INSERT INTO servers (id, name, modpack_id, modpack_name, modpack_source, modpack_version_id, port, rcon_port, rcon_password, ram_mb, max_players, status)
    VALUES (?, 'S', 'p', 'P', 'modrinth', 'v1', 25565, 25575, 'x', 2048, 20, 'stopped')`).run(ID);
});
after(() => { axios.get = realGet; srv.close(); });

function reset(content = {}) {
  fs.rmSync(path.join(DATA, 'servers', ID), { recursive: true, force: true });
  fs.mkdirSync(mods, { recursive: true });
  for (const [name, data] of Object.entries(content)) fs.writeFileSync(path.join(mods, name), data);
}

test('chaque état est reconnu, et les choix de l\'utilisateur ne sont pas des anomalies', async () => {
  reset({ 'a.jar': JARS.a, 'b.jar': 'abîmé', 'c.jar.disabled': JARS.c, 'jei-1.21.1-neoforge-19.22.jar': 'x', 'perso.jar': 'x' });
  const trash = path.join(mods, '..', '.craftarr', 'trash', 'mods');
  fs.mkdirSync(trash, { recursive: true });
  fs.writeFileSync(path.join(trash, '1700000000000-retire.jar'), 'x');
  files = [
    file('a.jar', 'a'), file('b.jar', 'b'), file('c.jar', 'c'),
    file('jei-1.21.1-neoforge-19.21.0.247.jar', 'a'), file('retire.jar', 'a'), file('absent.jar', 'a'),
    file('shaders.jar', 'a', { reason: 'client uniquement' }),
  ];
  const report = await packCheck.check(server());
  assert.deepEqual(statusOf(report), {
    'a.jar': 'ok', 'b.jar': 'corrupted', 'c.jar': 'disabled', 'jei-1.21.1-neoforge-19.21.0.247.jar': 'replaced',
    'retire.jar': 'removed', 'absent.jar': 'missing', 'shaders.jar': 'client',
  });
  assert.deepEqual(report.extra, ['perso.jar']);
  assert.equal(report.summary.expected, 6);
});

test('la réparation remet les manquants et les abîmés, garde l\'abîmé dans la corbeille', async () => {
  reset({ 'a.jar': JARS.a, 'b.jar': 'abîmé' });
  files = [file('a.jar', 'a'), file('b.jar', 'b'), file('c.jar', 'c')];
  const r = await packCheck.repair(server());
  assert.deepEqual(r, { installed: ['b.jar', 'c.jar'], failed: [], restartRequired: false });
  assert.ok(fs.readFileSync(path.join(mods, 'b.jar')).equals(JARS.b));
  assert.equal(fs.readdirSync(path.join(mods, '..', '.craftarr', 'trash', 'mods')).length, 1);
  const { report, stale } = packCheck.state(server());
  assert.equal(report.summary.ok, 3);
  assert.equal(stale, false);
  fs.rmSync(path.join(mods, 'c.jar'));
  assert.equal(packCheck.state(server()).stale, true);
});

test('un mod introuvable est signalé avec sa page, sans bloquer les autres', async () => {
  reset();
  files = [file('perdu.jar', 'inconnu', { pageUrl: 'https://exemple.test/perdu' }), file('a.jar', 'a')];
  const r = await packCheck.repair(server());
  assert.deepEqual(r.installed, ['a.jar']);
  assert.equal(r.failed[0].pageUrl, 'https://exemple.test/perdu');
  assert.equal(packCheck.state(server()).report.summary.missing, 1);
});

test('jamais deux versions du même mod', async () => {
  reset({ 'alpha-renomme.jar': JARS.a });
  files = [file('a.jar', 'a')];
  const r = await packCheck.repair(server());
  assert.deepEqual(r.installed, []);
  assert.match(r.failed[0].error, /autre version de ce mod est déjà présente/);
  assert.deepEqual(fs.readdirSync(mods), ['alpha-renomme.jar']);
});

test('un mod désactivé ou retiré n\'est remis que sur demande', async () => {
  reset({ 'c.jar.disabled': JARS.c });
  files = [file('c.jar', 'c')];
  assert.deepEqual((await packCheck.repair(server())).installed, []);
  assert.deepEqual((await packCheck.repair(server(), ['mods/c.jar'])).installed, ['c.jar']);
  assert.deepEqual(fs.readdirSync(mods), ['c.jar']);
});

test('un fichier peut être repris seul dans l\'archive du pack', async () => {
  reset();
  const zip = await listZip(`${base}/pack.zip`);
  const entry = zip.entries.find(e => e.name === 'mods/nested.jar');
  assert.equal(entry.crc, zlib.crc32(JARS.nested));
  files = [{ path: 'mods/nested.jar', name: 'nested.jar', size: entry.size, crc: entry.crc, archive: { url: zip.url, entry }, reason: null }];
  assert.deepEqual((await packCheck.repair(server())).installed, ['nested.jar']);
  assert.equal(packCheck.state(server()).report.summary.ok, 1);
});

test('nom sans version : assez précis pour ne pas confondre deux mods', () => {
  const { stem } = packCheck._internals;
  assert.equal(stem('jei-1.21.1-neoforge-19.21.0.247.jar'), stem('jei-1.21.1-neoforge-19.22.jar'));
  assert.notEqual(stem('create-1.20.1-0.5.1.jar'), stem('create-stuff-additions1.20.1_v2.0.jar'));
  assert.equal(stem('3dskinlayers-forge-1.6.jar'), '3dskinlayers');
});
