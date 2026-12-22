const { test, before } = require('node:test');
const assert = require('node:assert/strict');
const { useTempDataPath, src } = require('./helpers');

useTempDataPath();
process.env.ENCRYPTION_KEY = 'x'.repeat(32);
delete process.env.CURSEFORGE_API_KEY;
const { initDb, getDb } = require(src('config/database'));
const curseforge = require(src('services/curseforge'));
const modrinth = require(src('services/modrinth'));
const { searchCatalog, _internals: { parseModpackLink } } = require(src('services/sourceAggregator'));

const pack = (source, name, downloadCount = 0) => ({ source, id: name, name, downloadCount });
before(() => initDb());

test('une source sans clé est signalée, l\'autre répond quand même', async () => {
  modrinth.searchModpacks = /** @type {any} */ (async () => ({ data: [pack('modrinth', 'Un')], pagination: { total: 1 } }));
  const r = await searchCatalog({ query: '', pageSize: 20, index: 0 });
  assert.equal(r.data.length, 1);
  assert.equal(r.hasMore, false);
  assert.deepEqual(r.sources.map(s => [s.id, s.status]).sort(), [['curseforge', 'no_key'], ['modrinth', 'ok']]);
});

test('clé refusée et source injoignable : jamais « aucun résultat » sans explication', async () => {
  getDb().prepare("UPDATE api_sources SET api_key_encrypted = ? WHERE id = 'curseforge'").run(require(src('config/encryption')).encrypt('cle'));
  curseforge.searchModpacks = async () => { throw Object.assign(new Error('403'), { response: { status: 403 } }); };
  modrinth.searchModpacks = async () => { throw new Error('ECONNREFUSED'); };
  const r = await searchCatalog({ query: 'x', pageSize: 20, index: 0 });
  assert.deepEqual(r.data, []);
  assert.deepEqual(Object.fromEntries(r.sources.map(s => [s.id, s.status])), { curseforge: 'bad_key', modrinth: 'unreachable' });
});

test('le nom exact passe devant les packs plus téléchargés', async () => {
  curseforge.searchModpacks = /** @type {any} */ (async () => ({ data: [pack('curseforge', 'Super Create World', 9e6), pack('curseforge', 'Autre', 9e7)], pagination: { totalCount: 2 } }));
  modrinth.searchModpacks = /** @type {any} */ (async () => ({ data: [pack('modrinth', 'Create+', 5)], pagination: { total: 1 } }));
  const r = await searchCatalog({ query: 'create', pageSize: 20, index: 0 });
  assert.deepEqual(r.data.map(p => p.name), ['Create+', 'Super Create World', 'Autre']);
});

test('lien collé : le pack est demandé à sa source', async () => {
  assert.deepEqual(parseModpackLink('https://www.curseforge.com/minecraft/modpacks/all-the-mods-10/files'), { source: 'curseforge', slug: 'all-the-mods-10' });
  assert.deepEqual(parseModpackLink('https://modrinth.com/modpack/fabulously-optimized'), { source: 'modrinth', slug: 'fabulously-optimized' });
  assert.equal(parseModpackLink('create'), null);
  modrinth.getModpack = /** @type {any} */ (async (_key, slug) => pack('modrinth', slug));
  const r = await searchCatalog({ query: 'modrinth.com/modpack/fabulously-optimized' });
  assert.deepEqual(r.data.map(p => p.name), ['fabulously-optimized']);
});
