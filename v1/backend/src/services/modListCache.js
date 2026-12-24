/** Cache mémoire des listes de mods de modpacks (évite de relire le pack à chaque ouverture). */
const TTL_MS = 60 * 60 * 1000; // 1 heure
const MAX_ENTRIES = 200;

const cache = new Map(); // clé → { at, promise }

/**
 * Résultat en cache, sinon celui de load(). Les demandes simultanées partagent le même chargement ;
 * un échec n'est jamais gardé (avant, une panne passagère affichait un pack vide pendant une heure).
 */
function cached(key, load) {
  const hit = cache.get(key);
  if (hit && Date.now() - hit.at < TTL_MS) return hit.promise;

  const entry = { at: Date.now(), promise: Promise.resolve().then(load) };
  cache.delete(key);
  cache.set(key, entry);
  entry.promise.catch(() => { if (cache.get(key) === entry) cache.delete(key); });
  if (cache.size > MAX_ENTRIES) cache.delete(cache.keys().next().value);
  return entry.promise;
}

module.exports = { cached };
