const { getDb } = require('../config/database');
const { decrypt } = require('../config/encryption');
const curseforge = require('./curseforge');
const modrinth = require('./modrinth');
const { fetchCustomSource } = require('./sourceMapper');

function getActiveSources() {
  const db = getDb();
  return db.prepare('SELECT * FROM api_sources WHERE enabled = 1').all();
}

function getSourceApiKey(source) {
  if (!source.api_key_encrypted) {
    // Fallback sur les env vars pour les sources built-in
    if (source.id === 'curseforge') return process.env.CURSEFORGE_API_KEY || '';
    if (source.id === 'modrinth') return process.env.MODRINTH_API_KEY || '';
    return '';
  }
  return decrypt(source.api_key_encrypted) || '';
}

/**
 * Clé CurseForge effective : celle saisie dans l'UI (Réglages → Sources), sinon CURSEFORGE_API_KEY.
 * Utilisée aussi pour ServerStarter et itzg (CF_API_KEY), qui ne lisaient que la variable d'env.
 */
function getCurseForgeKey() {
  try {
    const row = getDb().prepare("SELECT * FROM api_sources WHERE id = 'curseforge'").get();
    if (row) return getSourceApiKey(row);
  } catch {}
  return process.env.CURSEFORGE_API_KEY || '';
}

// Pourquoi une source n'a rien renvoyé : affiché dans le catalogue au lieu d'un simple « aucun résultat »
function failureReason(err) {
  const status = err.response?.status;
  if (status === 401 || status === 403) return 'bad_key';
  if (status === 429) return 'rate_limit';
  return 'unreachable';
}

async function fetchFromSource(source, searchParams) {
  const apiKey = getSourceApiKey(source);

  if (source.id === 'curseforge' || (source.format === 'curseforge' && source.is_builtin)) {
    if (!apiKey) throw Object.assign(new Error('clé API manquante'), { reason: 'no_key' });
    const { data, pagination } = await curseforge.searchModpacks(apiKey, searchParams);
    // L'API refuse d'aller au-delà de 10 000 résultats
    const end = (searchParams.index || 0) + data.length;
    return { data, hasMore: data.length > 0 && end < Math.min(pagination?.totalCount ?? Infinity, 10000) };
  }

  if (source.id === 'modrinth' || source.format === 'modrinth') {
    const { data, pagination } = await modrinth.searchModpacks(apiKey, searchParams);
    return { data, hasMore: data.length > 0 && (searchParams.index || 0) + data.length < (pagination?.total ?? 0) };
  }

  // Source personnalisée : tout arrive en une fois (« Afficher plus » la rechargeait à l'infini)
  if (searchParams.index) return { data: [], hasMore: false };
  return { data: await fetchCustomSource(source, searchParams.query), hasMore: false };
}

/** Lien collé dans la recherche (modrinth.com/modpack/…, curseforge.com/minecraft/modpacks/…), ou null. */
function parseModpackLink(query) {
  const m = String(query || '').match(/modrinth\.com\/(?:modpack|project)\/([\w-]+)/i);
  if (m) return { source: 'modrinth', slug: m[1] };
  const c = String(query || '').match(/curseforge\.com\/minecraft\/modpacks\/([\w-]+)/i);
  return c ? { source: 'curseforge', slug: c[1].toLowerCase() } : null;
}

/** Le modpack visé par un lien collé, demandé directement à sa source. */
async function findByLink(source, slug) {
  const apiKey = getSourceApiKey(source);
  if (source.id === 'modrinth') {
    const pack = await modrinth.getModpack(apiKey, slug).catch(err => {
      if (err.response?.status === 404) return null;
      throw err;
    });
    return { data: pack ? [pack] : [], hasMore: false };
  }
  if (!apiKey) throw Object.assign(new Error('clé API manquante'), { reason: 'no_key' });
  return { data: (await curseforge.searchModpacks(apiKey, { slug, pageSize: 1 })).data, hasMore: false };
}

const normalizeName = s => String(s || '').toLowerCase().normalize('NFD').replace(/[\u0300-\u036f]/g, '').replace(/[^\p{L}\p{N}]+/gu, ' ').trim();

/** 0 = nom exact, 1 = commence par, 2 = contient tous les mots, 3 = le reste. */
function matchRank(name, query) {
  const n = normalizeName(name);
  if (n === query) return 0;
  if (n.startsWith(query)) return 1;
  return query.split(' ').every(w => n.includes(w)) ? 2 : 3;
}

/**
 * Recherche dans toutes les sources actives.
 * Retourne { data, hasMore, sources: [{ id, name, status, count }] } — status : ok, no_key,
 * bad_key, rate_limit ou unreachable. Une source en panne n'empêche pas les autres.
 */
async function searchCatalog(searchParams = {}) {
  let sources = getActiveSources();
  const link = parseModpackLink(searchParams.query);
  if (link) {
    sources = sources.filter(s => s.id === link.source);
  } else if (searchParams.source) {
    // Plusieurs sources possibles, séparées par des virgules (cocher les deux ne donnait aucun résultat)
    const wanted = String(searchParams.source).split(',');
    sources = sources.filter(s => wanted.includes(s.id));
  }
  const results = await Promise.allSettled(
    sources.map(source => (link ? findByLink(source, link.slug) : fetchFromSource(source, searchParams)))
  );

  const seen = new Map(); // source:id → modpack
  let hasMore = false;
  const report = results.map((r, i) => {
    const { id, name } = sources[i];
    if (r.status === 'rejected') {
      const status = r.reason?.reason || failureReason(r.reason || {});
      console.warn(`[Catalogue] ${name} : ${status} (${r.reason?.message})`);
      return { id, name, status, count: 0 };
    }
    hasMore = hasMore || r.value.hasMore;
    for (const item of r.value.data) {
      const key = `${item.source}:${item.id}`;
      if (!seen.has(key)) seen.set(key, { ...item, _sourceName: name });
    }
    return { id, name, status: 'ok', count: r.value.data.length };
  });

  const query = link ? '' : normalizeName(searchParams.query);
  const data = [...seen.values()]
    .map(item => ({ item, rank: query ? matchRank(item.name, query) : 0 }))
    .sort((a, b) => a.rank - b.rank || (b.item.downloadCount || 0) - (a.item.downloadCount || 0))
    .map(({ item }) => item);
  return { data, hasMore, sources: report };
}

async function getModpackDetail(sourceId, modpackId) {
  const db = getDb();
  const source = db.prepare('SELECT * FROM api_sources WHERE id = ?').get(sourceId);
  if (!source) throw new Error(`Source inconnue : ${sourceId}`);

  const apiKey = getSourceApiKey(source);

  if (sourceId === 'curseforge') {
    return curseforge.getModpack(apiKey, modpackId);
  }
  if (sourceId === 'modrinth') {
    return modrinth.getModpack(apiKey, modpackId);
  }
  throw new Error(`Detail non supporté pour la source : ${sourceId}`);
}

async function getModpackVersions(sourceId, modpackId) {
  const db = getDb();
  const source = db.prepare('SELECT * FROM api_sources WHERE id = ?').get(sourceId);
  if (!source) throw new Error(`Source inconnue : ${sourceId}`);

  const apiKey = getSourceApiKey(source);

  if (sourceId === 'curseforge') {
    // Les server packs ne sont pas des versions à proposer : l'installeur prend celui de la version choisie
    return (await curseforge.getModpackFiles(apiKey, modpackId)).filter(f => !f.isServerPack);
  }
  if (sourceId === 'modrinth') {
    return modrinth.getVersions(apiKey, modpackId);
  }
  return [];
}

module.exports = {
  searchCatalog, getModpackDetail, getModpackVersions, getSourceApiKey, getCurseForgeKey,
  _internals: { parseModpackLink, matchRank, normalizeName },
};
