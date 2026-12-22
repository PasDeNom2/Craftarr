const path = require('path');
const fs = require('fs');
const AdmZip = require('adm-zip');
const { getDb } = require('../../config/database');
const modrinth = require('../modrinth');
const { isMcVersion } = require('../mcVersion');
const { progress, tracker } = require('./progress');
const { downloadFile, safeJoin, runPool } = require('./download');
const { downloadPackFile, matches } = require('./packFile');
const { reportModProblems, writePackMeta, formatFailures, missingFilesError } = require('./utils');

const DATA_PATH = process.env.DATA_PATH || '/data';

/**
 * Télécharge et installe la version Modrinth choisie (ou la plus récente), puis enregistre
 * en base la version MC / le loader réellement installés (lus dans l'index du pack).
 */
async function installModrinthModpack(server, serverDir, apiKey) {
  const db = getDb();
  let selectedVersion;
  if (server.modpack_version_id) {
    // Par id : jamais de repli silencieux sur une autre version que celle choisie
    try {
      selectedVersion = await modrinth.getVersion(apiKey, server.modpack_version_id);
    } catch (err) {
      throw new Error(`Version Modrinth ${server.modpack_version_id} introuvable (${err.response?.status || err.message})`);
    }
  } else {
    selectedVersion = (await modrinth.getVersions(apiKey, server.modpack_id))[0];
  }
  if (!selectedVersion) throw new Error('Aucune version Modrinth trouvée pour ' + server.modpack_id);

  const primaryFile = selectedVersion.files.find(f => f.primary) || selectedVersion.files[0];
  if (!primaryFile?.url) throw new Error('Aucun fichier .mrpack trouvé pour la version ' + selectedVersion.id);

  progress(server.id, 'download', 'Téléchargement du modpack Modrinth', 30);
  const mrpackPath = path.join(DATA_PATH, 'servers', server.id, 'modpack.mrpack');
  await downloadFile(primaryFile.url, mrpackPath, (pct, bytes, totalBytes) =>
    progress(server.id, 'download', `Téléchargement : ${pct}%`, 30 + Math.floor(pct * 0.2), { bytes, totalBytes })
  );

  progress(server.id, 'extract', 'Extraction et installation des mods serveur', 50);
  const packMeta = await installMrpack(server, mrpackPath, serverDir, apiKey);
  fs.unlinkSync(mrpackPath);
  reportModProblems(server, serverDir);

  // L'index du pack fait foi (la liste mcVersions de la version Modrinth peut en contenir plusieurs)
  const mcVersion = packMeta?.mcVersion || selectedVersion.mcVersions?.find(isMcVersion) || server.mc_version;
  const loaderType = packMeta?.loader || selectedVersion.loaders?.[0] || server.loader_type;
  db.prepare('UPDATE servers SET mc_version = ?, loader_type = ?, modpack_download_url = ?, modpack_version = ?, modpack_version_id = ? WHERE id = ?')
    .run(mcVersion, loaderType, primaryFile.url, selectedVersion.versionNumber, selectedVersion.id, server.id);
}

/**
 * Installe un modpack au format .mrpack (Modrinth).
 * Parse modrinth.index.json, filtre les mods côté serveur,
 * télécharge les JARs et extrait overrides/ + server-overrides/.
 */
async function installMrpack(server, mrpackPath, serverDir, apiKey) {
  const modsDir = path.join(serverDir, 'mods');
  fs.mkdirSync(modsDir, { recursive: true });

  const zip = new AdmZip(mrpackPath);
  const indexEntry = zip.getEntry('modrinth.index.json');
  if (!indexEntry) {
    // Pas un .mrpack standard — extraction brute
    zip.extractAllTo(serverDir, true);
    return;
  }

  const index = JSON.parse(zip.readAsText('modrinth.index.json'));
  console.log(`[Installer] Modrinth index v${index.formatVersion}, ${index.files?.length || 0} fichiers`);

  // Version MC + loader exacts déclarés par le pack (dependencies: minecraft, fabric-loader, neoforge…)
  const deps = index.dependencies || {};
  const loaderKey = ['neoforge', 'forge', 'fabric-loader', 'quilt-loader'].find(k => deps[k]);
  const packMeta = {
    mcVersion: isMcVersion(deps.minecraft) ? deps.minecraft : null,
    loader: loaderKey ? loaderKey.replace('-loader', '') : null,
    loaderVersion: loaderKey ? deps[loaderKey] : null,
  };
  writePackMeta(serverDir, packMeta);

  // Extraire overrides/ puis server-overrides/ (le second écrase le premier, comme le fait Modrinth)
  for (const prefix of ['overrides/', 'server-overrides/']) {
    for (const entry of zip.getEntries()) {
      if (!entry.entryName.startsWith(prefix) || entry.isDirectory) continue;
      const dest = safeJoin(serverDir, entry.entryName.slice(prefix.length));
      fs.mkdirSync(path.dirname(dest), { recursive: true });
      fs.writeFileSync(dest, entry.getData());
    }
  }

  // Spécification Modrinth : env.server = "unsupported" → le fichier ne doit PAS être installé côté serveur
  // (mods de rendu, shaders… qui font crasher un serveur dédié). "optional" et "required" sont gardés.
  const serverFiles = (index.files || []).filter(f => f.env?.server !== 'unsupported');

  const clientOnlySkipped = (index.files?.length || 0) - serverFiles.length;
  if (clientOnlySkipped > 0) {
    console.log(`[Installer] ${clientOnlySkipped} mods client-only ignorés`);
  }
  progress(server.id, 'mods', `Téléchargement de ${serverFiles.length} mods serveur...`, 55);

  let downloaded = 0;
  const failures = [];
  const track = tracker(server.id, { total: serverFiles.length, base: 55, span: 25 });

  await runPool(serverFiles, 6, async (file) => {
    // Le chemin dans l'index est relatif à la racine du serveur (ex: "mods/mod.jar")
    const dest = safeJoin(serverDir, file.path);
    const name = path.basename(file.path);
    fs.mkdirSync(path.dirname(dest), { recursive: true });
    track.start(name);
    // Hash fourni par l'index → détecte les fichiers corrompus
    const spec = { urls: file.downloads || [], sha512: file.hashes?.sha512, sha1: file.hashes?.sha1, size: file.fileSize };
    try {
      if (!(fs.existsSync(dest) && await matches(dest, spec))) {
        await downloadPackFile(spec, dest, (pct, received) => track.bytes(name, received));
      }
      downloaded++;
      track.end(name, true, file.fileSize);
    } catch (err) {
      console.warn(`[Installer] ${err.message} (${file.path})`);
      if (fs.existsSync(dest)) { downloaded++; track.end(name); return; } // fichier déposé à la main : gardé
      failures.push({ name: file.path, url: file.downloads?.[0] || null, reason: 'téléchargement impossible' });
      track.end(name, false);
    }
  });

  console.log(`[Installer] Modrinth mods: ${downloaded} téléchargés, ${failures.length} échoués, ${clientOnlySkipped} client-only ignorés`);
  if (failures.length) {
    if (!server._install?.skipMissing) throw missingFilesError(failures);
    progress(server.id, 'warn', `${failures.length} fichier(s) manquant(s) ignoré(s) à votre demande : ${formatFailures(failures.map(f => f.name))}`, 80);
  }
  progress(server.id, 'mods_done', `${downloaded} mods installés`, 80);
  return packMeta;
}

module.exports = { installModrinthModpack, installMrpack };
