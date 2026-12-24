const fs = require('fs');
const path = require('path');
const zlib = require('zlib');
const crypto = require('crypto');
const axios = require('axios');
const { downloadAny } = require('./download');
const { readListedEntry } = require('../remoteZip');

const MODRINTH = 'https://api.modrinth.com/v2';

const expectedHash = f => (f.sha512 ? { sha512: f.sha512 } : f.sha1 ? { sha1: f.sha1 } : {});

/** Hash d'un fichier lu en flux (les gros mods ne passent pas entiers en mémoire). */
function hashFile(file, algo) {
  return new Promise((resolve, reject) => {
    let crc = 0;
    const hash = algo === 'crc' ? null : crypto.createHash(algo);
    fs.createReadStream(file)
      .on('data', (/** @type {Buffer} */ chunk) => { if (hash) hash.update(chunk); else crc = zlib.crc32(chunk, crc); })
      .on('error', reject)
      .on('end', () => resolve(hash ? hash.digest('hex') : crc));
  });
}

/** Le fichier sur le disque est-il exactement celui du pack ? (true si le pack ne donne aucun repère) */
async function matches(file, expected) {
  if (expected.size && fs.statSync(file).size !== expected.size) return false;
  const algo = ['sha512', 'sha1', 'crc'].find(a => expected[a] !== undefined && expected[a] !== null);
  if (!algo) return true;
  const actual = await hashFile(file, algo);
  return algo === 'crc' ? actual === expected.crc : actual === String(expected[algo]).toLowerCase();
}

/** Même fichier (même hash) publié sur Modrinth par son auteur, ou null. */
async function modrinthTwin(file) {
  const algo = file.sha512 ? 'sha512' : file.sha1 ? 'sha1' : null;
  if (!algo) return null;
  try {
    const { data } = await axios.get(`${MODRINTH}/version_file/${file[algo]}`, { params: { algorithm: algo }, timeout: 10000 });
    return data.files?.find(f => f.hashes?.[algo] === file[algo])?.url || null;
  } catch { return null; }
}

/**
 * Télécharge un fichier du pack en essayant tout ce qui peut le fournir :
 *   1. les adresses données par le pack, 2. l'archive du pack, 3. le même fichier sur Modrinth.
 */
async function downloadPackFile(file, dest, onProgress = null) {
  let lastErr = new Error('aucune adresse de téléchargement');
  if (file.urls?.length) {
    try { return await downloadAny(file.urls, dest, onProgress, expectedHash(file)); } catch (err) { lastErr = err; }
  }
  if (file.archive) {
    try {
      const data = await readListedEntry(file.archive.url, file.archive.entry);
      if (zlib.crc32(data) !== file.archive.entry.crc) throw new Error('fichier corrompu dans l\'archive du pack');
      fs.writeFileSync(`${dest}.part`, data);
      fs.renameSync(`${dest}.part`, dest);
      return undefined;
    } catch (err) {
      fs.rmSync(`${dest}.part`, { force: true });
      lastErr = err;
    }
  }
  const twin = await modrinthTwin(file);
  if (twin) {
    console.log(`[Installer] ${path.basename(dest)} récupéré sur Modrinth (indisponible à la source)`);
    return downloadAny([twin], dest, onProgress, expectedHash(file));
  }
  throw lastErr;
}

module.exports = { downloadPackFile, matches, hashFile, modrinthTwin };
