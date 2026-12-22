/**
 * Fichiers qu'un serveur doit contenir d'après son modpack (version installée), relus à la source :
 * index Modrinth, manifest CurseForge ou contenu du server pack. Rien n'est enregistré à
 * l'installation : les serveurs créés avant cette fonction sont vérifiables aussi.
 *
 * Chaque fichier : { path, name, title, projectId, pageUrl, thumbnailUrl, urls, archive, size, sha1,
 *                    sha512, crc, reason } — reason : pourquoi il ne va pas sur le serveur, ou null.
 */
const path = require('path');
const axios = require('axios');
const { getDb } = require('../config/database');
const { cached } = require('./modListCache');
const { readZipJson, listZip } = require('./remoteZip');
const { getSourceApiKey } = require('./sourceAggregator');
const curseforge = require('./curseforge');
const modrinth = require('./modrinth');
const cfExcludes = require('./cfExcludes');
const cfInstall = require('./installer/curseforge');

const SOURCES = new Set(['curseforge', 'modrinth']);
const isSupported = server => SOURCES.has(server.modpack_source) && !!server.modpack_id && !!server.modpack_version_id;

const fail = (status, message) => Object.assign(new Error(message), { status });

/** Jars d'une archive de pack sous l'un de ces dossiers, prêts à être récupérés un par un. */
function archiveJars(zip, prefixes) {
  const found = new Map(); // chemin sur le serveur → fichier (le dernier préfixe l'emporte)
  for (const prefix of prefixes) {
    for (const entry of zip?.entries || []) {
      if (!entry.name.startsWith(`${prefix}mods/`) || !/^[^/]+\.jar$/i.test(entry.name.slice(prefix.length + 5))) continue;
      const file = entry.name.slice(prefix.length);
      found.set(file, {
        path: file, name: path.posix.basename(file), size: entry.size, crc: entry.crc,
        archive: { url: zip.url, entry }, reason: null,
      });
    }
  }
  return [...found.values()];
}

/** Dossier des mods d'un server pack : à la racine, sinon dans l'unique sous-dossier qui en a. */
function serverPackPrefix(zip) {
  const prefixes = new Set();
  for (const { name } of zip?.entries || []) {
    const m = name.match(/^((?:[^/]+\/)?)mods\/[^/]+\.jar$/i);
    if (m) prefixes.add(m[1]);
  }
  if (prefixes.has('')) return '';
  return prefixes.size === 1 ? [...prefixes][0] : null;
}

// ─── Modrinth ────────────────────────────────────────────────────────────────
async function modrinthFiles(server, apiKey) {
  const version = await modrinth.getVersion(apiKey, server.modpack_version_id);
  const pack = version.files.find(f => f.primary) || version.files[0];
  if (!pack?.url) throw fail(502, 'Fichier du modpack introuvable sur Modrinth');
  const [index, zip] = await Promise.all([
    readZipJson(pack.url, 'modrinth.index.json', pack.size),
    listZip(pack.url, pack.size),
  ]);
  if (!index) throw fail(502, 'Le contenu de ce modpack est illisible (format inhabituel ou source indisponible)');

  const files = (index.files || []).map(f => ({
    path: f.path,
    name: path.posix.basename(f.path),
    projectId: (f.downloads || []).map(u => u.match(/cdn\.modrinth\.com\/data\/([^/]+)\//)?.[1]).find(Boolean) || null,
    urls: f.downloads || [],
    size: f.fileSize || null,
    sha1: f.hashes?.sha1,
    sha512: f.hashes?.sha512,
    reason: f.env?.server === 'unsupported' ? 'client uniquement' : null,
  }));
  // Titres et icônes : confort seulement, la vérification marche sans
  const titles = new Map();
  const ids = [...new Set(files.map(f => f.projectId).filter(Boolean))];
  for (let i = 0; i < ids.length; i += 100) {
    try {
      const { data } = await axios.get('https://api.modrinth.com/v2/projects', { params: { ids: JSON.stringify(ids.slice(i, i + 100)) }, timeout: 15000 });
      for (const p of data) titles.set(p.id, p);
    } catch { break; }
  }
  for (const f of files) {
    const p = titles.get(f.projectId);
    f.title = p?.title || null;
    f.thumbnailUrl = p?.icon_url || null;
    f.pageUrl = f.projectId ? `https://modrinth.com/project/${p?.slug || f.projectId}` : f.urls[0] || null;
  }
  return { mode: 'modrinth', files: [...files, ...archiveJars(zip, ['overrides/', 'server-overrides/'])] };
}

// ─── CurseForge ──────────────────────────────────────────────────────────────
async function curseforgeClientFiles(server, apiKey, clientFile) {
  const manifest = await curseforge.getClientManifest(clientFile);
  if (!manifest) throw fail(502, 'Le contenu de ce modpack est illisible (format inhabituel ou source indisponible)');
  const wanted = (manifest.files || []).filter(f => f.required !== false);
  const modFiles = wanted.length ? await cfInstall.fetchModFilesBulk(apiKey, wanted.map(f => f.fileID)) : [];
  if (wanted.length && !modFiles.length) throw fail(502, 'CurseForge ne répond pas pour le moment : réessayez dans quelques minutes');
  const [projects, slug] = await Promise.all([
    curseforge.getModsInfo(apiKey, [...new Set(modFiles.map(f => f.modId))]).catch(() => new Map()),
    cfInstall.modpackSlug(apiKey, server.modpack_id),
  ]);
  const rules = await cfExcludes.getRules(slug);

  const files = modFiles.map(f => {
    const p = projects.get(String(f.modId));
    return {
      path: `mods/${f.fileName}`,
      name: f.fileName,
      title: p?.name || null,
      projectId: String(f.modId),
      pageUrl: p?.websiteUrl ? `${p.websiteUrl}/files/${f.id}` : null,
      thumbnailUrl: p?.thumbnailUrl || null,
      urls: curseforge.fileUrls(f),
      size: f.fileLength || null,
      sha1: (f.hashes || []).find(h => h.algo === 1)?.value,
      reason: cfInstall.clientOnlyReason(f, p?.slug, rules, new Set(), p?.classId),
    };
  });
  // Fichiers retirés de CurseForge depuis la sortie du pack
  const known = new Set(modFiles.map(f => String(f.id)));
  for (const f of wanted.filter(w => !known.has(String(w.fileID)))) {
    files.push({ path: `mods/fileID-${f.fileID}.jar`, name: `fileID ${f.fileID}`, projectId: String(f.projectID), urls: [], unknown: true, reason: null });
  }
  for (const url of curseforge.fileUrls(clientFile)) {
    const zip = await listZip(url, clientFile.fileSize);
    if (!zip) continue;
    files.push(...archiveJars(zip, [`${manifest.overrides || 'overrides'}/`]));
    break;
  }
  return files;
}

async function curseforgeFiles(server, apiKey) {
  if (!apiKey) throw fail(400, 'Clé API CurseForge manquante (Paramètres → Sources)');
  const { clientFile, serverPackFile } = await cfInstall.resolveCurseForgeFiles(apiKey, server);

  if (serverPackFile) {
    let zip = null;
    for (const url of curseforge.fileUrls(serverPackFile)) {
      zip = await listZip(url, serverPackFile.fileSize);
      if (zip) break;
    }
    const prefix = serverPackPrefix(zip);
    if (prefix !== null) {
      const files = archiveJars(zip, [prefix]);
      // Le pack client connaît le nom et la page de chaque mod
      const known = new Map((clientFile ? await curseforgeClientFiles(server, apiKey, clientFile).catch(() => []) : []).map(f => [f.name, f]));
      return {
        mode: 'server-pack',
        files: files.map(f => {
          const k = known.get(f.name);
          return k ? { ...f, title: k.title, pageUrl: k.pageUrl, thumbnailUrl: k.thumbnailUrl, projectId: k.projectId } : f;
        }),
      };
    }
    if (!zip && !clientFile) throw fail(502, 'Contenu du server pack illisible');
  }
  if (!clientFile) throw fail(502, 'Pack client introuvable sur CurseForge');
  return { mode: serverPackFile ? 'server-starter' : 'client-pack', files: await curseforgeClientFiles(server, apiKey, clientFile) };
}

/** Contenu attendu : { mode, files }. Mis en cache une heure (une version de pack ne change pas). */
async function expectedFiles(server) {
  if (!isSupported(server)) throw fail(400, 'Ce serveur ne vient pas d\'un modpack CurseForge ou Modrinth');
  const row = getDb().prepare('SELECT * FROM api_sources WHERE id = ?').get(server.modpack_source);
  const apiKey = row ? getSourceApiKey(row) : '';
  return cached(`expected:${server.modpack_source}:${server.modpack_id}:${server.modpack_version_id}`, () => (
    server.modpack_source === 'modrinth' ? modrinthFiles(server, apiKey) : curseforgeFiles(server, apiKey)
  ));
}

module.exports = { expectedFiles, isSupported, _internals: { archiveJars, serverPackPrefix } };
