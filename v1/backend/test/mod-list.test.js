const { test, before } = require('node:test');
const assert = require('node:assert');
const { useTempDataPath, src } = require('./helpers');

useTempDataPath();

// API CurseForge / Modrinth simulées
const calls = [];
let handler = () => { throw new Error('non simulé'); };
const axios = require('axios');
const request = method => async (url, a, b) => {
  calls.push(`${method} ${url}`);
  return { data: await handler(method, url, method === 'post' ? a : (a || b)) };
};
axios.create = () => ({ get: request('get'), post: request('post') });
let packIndex = null;
require.cache[require.resolve(src('services/remoteZip'))] = {
  id: 'remoteZip', filename: 'remoteZip', loaded: true, exports: { readZipJson: async () => packIndex },
};

let modrinth, curseforge;
before(() => {
  modrinth = require(src('services/modrinth'));
  curseforge = require(src('services/curseforge'));
});

test('Modrinth : contenu trié, type, mods client signalés, fichiers externes gardés', async () => {
  packIndex = { files: [
    { path: 'mods/b.jar', env: { server: 'unsupported' }, downloads: ['https://cdn.modrinth.com/data/BBB/versions/1/b.jar'] },
    { path: 'resourcepacks/a.zip', downloads: ['https://cdn.modrinth.com/data/AAA/versions/1/a.zip'] },
    { path: 'mods/zext.jar', downloads: ['https://example.org/zext.jar'] },
  ] };
  handler = (m, url) => (url === '/projects'
    ? [{ id: 'BBB', title: 'Bravo', slug: 'b' }, { id: 'AAA', title: 'Alpha', slug: 'a' }]
    : [{ version_number: '2.0', files: [{ filename: 'p.mrpack', url: 'u', primary: true }] }]);
  const r = await modrinth.getModList(null, 'pack1');
  assert.strictEqual(r.version, '2.0');
  assert.deepStrictEqual(r.mods.map(m => [m.name, m.kind, m.clientOnly]), [
    ['Alpha', 'resourcepack', false], ['Bravo', 'mod', true], ['zext', 'mod', false],
  ]);
});

test('demandes simultanées partagées, puis servies par le cache', async () => {
  calls.length = 0;
  await Promise.all([modrinth.getModList(null, 'pack2'), modrinth.getModList(null, 'pack2')]);
  await modrinth.getModList(null, 'pack2');
  assert.strictEqual(calls.length, 2);
});

test('un pack illisible est une erreur, jamais une liste vide gardée en cache', async () => {
  const saved = packIndex;
  packIndex = null;
  await assert.rejects(modrinth.getModList(null, 'pack3'), { status: 502 });
  packIndex = saved;
  assert.strictEqual((await modrinth.getModList(null, 'pack3')).mods.length, 3);
});

test('CurseForge : une seule page de fichiers lue, version précise respectée', async () => {
  packIndex = { files: [{ projectID: 7 }, { projectID: 7 }, { projectID: 8 }] };
  const file = (id, extra) => ({ id, fileName: `${id}.zip`, displayName: `v${id}`, fileDate: `2025-01-0${id}`, ...extra });
  handler = (m, url, body) => {
    if (m === 'post') return { data: body.modIds.map(id => ({ id, name: `Mod ${id}`, classId: id === 8 ? 12 : 6 })) };
    if (url.endsWith('/files/1')) return { data: file(1) };
    return { data: [file(3, { isServerPack: true }), file(1), file(2)], pagination: { totalCount: 400 } };
  };
  calls.length = 0;
  const latest = await curseforge.getModList('cle', '42');
  assert.strictEqual(latest.version, 'v2');
  assert.deepStrictEqual(latest.mods.map(m => m.kind), ['mod', 'resourcepack']);
  assert.strictEqual(calls.filter(c => c.startsWith('get')).length, 1);
  assert.strictEqual((await curseforge.getModList('cle', '42', '1')).version, 'v1');
  await assert.rejects(curseforge.getModList(null, '42'), { status: 400 });
});

test('le 401 d\'un service externe ne devient jamais le nôtre (il déconnectait l\'utilisateur)', () => {
  let sent;
  const res = { status(s) { sent = { s }; return this; }, json(b) { sent.b = b; } };
  const err = Object.assign(new Error('x'), { isAxiosError: true, status: 401, response: { status: 401 }, config: { baseURL: 'https://api.curseforge.com' } });
  require(src('middleware/errorHandler'))(err, {}, res, () => {});
  assert.strictEqual(sent.s, 502);
  assert.match(sent.b.error, /api\.curseforge\.com refuse la clé API/);
});
