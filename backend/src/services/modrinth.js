const axios = require('axios');
const { cached } = require('./modListCache');
const { readZipJson } = require('./remoteZip');

const BASE_URL = 'https://api.modrinth.com/v2';

function createClient(apiKey) {
  const headers = { 'Accept': 'application/json' };
  if (apiKey) headers['Authorization'] = apiKey;
  return axios.create({ baseURL: BASE_URL, headers, timeout: 15000 });
}

async function searchModpacks(apiKey, { query = '', mcVersion, loader, category, limit = 20, index = 0, offset = index, sortBy } = {}) {
  const client = createClient(apiKey);
  const facets = [['project_type:modpack']];
  // Chaque valeur multiple = OR dans le même tableau de facets
  if (mcVersion) facets.push(mcVersion.split(',').map(v => `versions:${v.trim()}`));
  if (loader)    facets.push(loader.split(',').map(l => `categories:${l.trim()}`));
  if (category)  facets.push(category.split(',').map(c => `categories:${c.trim()}`));

  const res = await client.get('/search', {
    params: {
      query: query || undefined,
      facets: JSON.stringify(facets),
      limit,
      offset,
      // Trier par popularité pendant une recherche noyait le pack demandé sous les plus connus
      index: sortBy || (query ? 'relevance' : 'downloads'),
    }
  });

  return {
    data: res.data.hits.map(normalizeModpack),
    pagination: { total: res.data.total_hits, index: offset, pageSize: limit },
  };
}

async function getModpack(apiKey, projectId) {
  const client = createClient(apiKey);
  const [project, members] = await Promise.all([
    client.get(`/project/${projectId}`),
    client.get(`/project/${projectId}/members`).catch(() => ({ data: [] })),
  ]);
  return normalizeModpackDetail(project.data, members.data);
}

function normalizeVersion(v) {
  return {
    id: v.id,
    name: v.name,
    versionNumber: v.version_number,
    mcVersions: v.game_versions || [],
    loaders: v.loaders || [],
    datePublished: v.date_published,
    downloadCount: v.downloads,
    files: v.files.map(f => ({
      filename: f.filename,
      url: f.url,
      primary: f.primary,
      size: f.size,
    })),
    changelog: v.changelog || null,
  };
}

async function getVersions(apiKey, projectId) {
  const client = createClient(apiKey);
  const res = await client.get(`/project/${projectId}/version`);
  return res.data.map(normalizeVersion);
}

/** Une version précise (par id), sans dépendre de la liste complète du projet. */
async function getVersion(apiKey, versionId) {
  const client = createClient(apiKey);
  const res = await client.get(`/version/${versionId}`);
  return normalizeVersion(res.data);
}

const unreadablePack = () => Object.assign(
  new Error('Le contenu de ce modpack est illisible (format inhabituel ou source indisponible)'),
  { status: 502, expose: true },
);

/** Type de contenu d'après son dossier dans le pack. */
function kindOf(filePath) {
  const folder = String(filePath || '').split('/')[0];
  return { resourcepacks: 'resourcepack', shaderpacks: 'shader', datapacks: 'datapack' }[folder] || 'mod';
}

/** Contenu d'un modpack, pour une version donnée ou la plus récente : { version, mods }. */
async function getModList(apiKey, projectId, versionId = null) {
  return cached(`modrinth:${projectId}:${versionId || 'latest'}`, () => loadModList(createClient(apiKey), projectId, versionId));
}

async function loadModList(client, projectId, versionId) {
  const version = versionId
    ? (await client.get(`/version/${versionId}`)).data
    : (await client.get(`/project/${projectId}/version`, { params: { include_changelog: false } })).data[0];
  const packs = (version?.files || []).filter(f => f.filename?.endsWith('.mrpack'));
  const pack = packs.find(f => f.primary) || packs[0];
  // Seul modrinth.index.json est lu, pas le pack entier (parfois des centaines de Mo)
  const index = pack && await readZipJson(pack.url, 'modrinth.index.json', pack.size);
  if (!index) throw unreadablePack();

  const byProject = new Map(); // projet Modrinth → { kind, clientOnly }
  const external = []; // hébergés ailleurs (CurseForge, GitHub…) : listés par nom de fichier
  for (const file of index.files || []) {
    const extra = { kind: kindOf(file.path), clientOnly: file.env?.server === 'unsupported' };
    const id = (file.downloads || []).map(url => url.match(/cdn\.modrinth\.com\/data\/([^/]+)\//)?.[1]).find(Boolean);
    if (id) byProject.set(id, extra);
    else if (/\.jar$/i.test(file.path || '')) {
      const name = file.path.split('/').pop().replace(/\.jar$/i, '');
      external.push({ id: `file:${file.path}`, name, summary: '', thumbnailUrl: null, downloadCount: 0, websiteUrl: null, ...extra });
    }
  }

  const ids = [...byProject.keys()];
  const batches = [];
  for (let i = 0; i < ids.length; i += 100) batches.push(ids.slice(i, i + 100));
  const pages = await Promise.all(batches.map(b => client.get('/projects', { params: { ids: JSON.stringify(b) } })));

  const mods = pages.flatMap(r => r.data || []).map(p => ({
    id: p.id,
    name: p.title,
    summary: p.description || '',
    thumbnailUrl: p.icon_url || null,
    downloadCount: p.downloads || 0,
    websiteUrl: `https://modrinth.com/project/${p.slug}`,
    ...byProject.get(p.id),
  }));
  return { version: version.version_number, mods: [...mods, ...external].sort((a, b) => a.name.localeCompare(b.name)) };
}

function normalizeModpack(hit) {
  return {
    id: hit.project_id,
    source: 'modrinth',
    name: hit.title,
    summary: hit.description,
    description: null,
    thumbnailUrl: hit.icon_url || null,
    screenshots: (hit.gallery || []).map(g => g.url || g),
    downloadCount: hit.downloads || 0,
    categories: hit.categories || [],
    mcVersions: [...(hit.versions || [])].reverse(), // de la plus récente à la plus ancienne
    latestVersion: hit.latest_version || null,
    latestVersionId: hit.latest_version || null,
    hasServerPack: false,
    websiteUrl: `https://modrinth.com/modpack/${hit.slug}`,
    authors: hit.author ? [hit.author] : [],
    slug: hit.slug,
  };
}

function normalizeModpackDetail(project, members) {
  return {
    id: project.id,
    source: 'modrinth',
    name: project.title,
    summary: project.description,
    description: project.body || null,
    thumbnailUrl: project.icon_url || null,
    screenshots: (project.gallery || []).map(g => g.url),
    downloadCount: project.downloads || 0,
    categories: project.categories || [],
    mcVersions: [...(project.game_versions || [])].reverse(),
    latestVersion: null,
    latestVersionId: null,
    hasServerPack: false,
    websiteUrl: `https://modrinth.com/modpack/${project.slug}`,
    authors: members.map(m => m.user?.username || m.username).filter(Boolean),
    slug: project.slug,
    changelog: null,
    sourceLinks: project.source_url ? [project.source_url] : [],
    license: project.license?.id || null,
  };
}

async function testConnection(apiKey) {
  try {
    const client = createClient(apiKey);
    await client.get('/search', { params: { query: 'test', limit: 1, facets: '[["project_type:modpack"]]' } });
    return { ok: true };
  } catch (err) {
    return { ok: false, error: err.message };
  }
}

module.exports = { searchModpacks, getModpack, getVersions, getVersion, getModList, testConnection };
