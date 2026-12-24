const express = require('express');
const { searchCatalog, getModpackDetail, getModpackVersions, getSourceApiKey } = require('../services/sourceAggregator');
const { getDb } = require('../config/database');
const authMiddleware = require('../middleware/auth');

const MOD_LIST_SERVICES = {
  modrinth: require('../services/modrinth'),
  curseforge: require('../services/curseforge'),
};

const router = express.Router();

// GET /api/catalog?query=&mcVersion=&limit=&offset=
router.get('/', authMiddleware, async (req, res, next) => {
  try {
    const { query = '', mcVersion, loader, category, source, limit = 20, offset = 0 } = req.query;
    const { data, hasMore, sources } = await searchCatalog({
      query: String(query).trim().slice(0, 200),
      mcVersion,
      loader,
      category,
      source: source || undefined,
      pageSize: Math.min(50, Math.max(1, Number(limit) || 20)),
      limit: Math.min(50, Math.max(1, Number(limit) || 20)),
      index: Math.max(0, Number(offset) || 0),
    });
    res.json({ data, total: data.length, hasMore, sources });
  } catch (err) {
    next(err);
  }
});

// GET /api/catalog/:source/:id
router.get('/:source/:id', authMiddleware, async (req, res, next) => {
  try {
    const { source, id } = req.params;
    const detail = await getModpackDetail(source, id);
    if (!detail) return res.status(404).json({ error: 'Modpack introuvable' });
    res.json(detail);
  } catch (err) {
    next(err);
  }
});

// GET /api/catalog/:source/:id/mods?version=<id> — contenu d'une version (la plus récente par défaut)
router.get('/:source/:id/mods', authMiddleware, async (req, res, next) => {
  try {
    const { source, id } = req.params;
    const service = MOD_LIST_SERVICES[source];
    const sourceRow = service && getDb().prepare('SELECT * FROM api_sources WHERE id = ?').get(source);
    if (!sourceRow) return res.status(404).json({ error: 'Liste des mods indisponible pour cette source' });
    const versionId = /^\w{1,32}$/.test(req.query.version || '') ? req.query.version : null;
    const { mods, version } = await service.getModList(getSourceApiKey(sourceRow), id, versionId);
    res.json({ mods, total: mods.length, version });
  } catch (err) {
    next(err);
  }
});

// GET /api/catalog/:source/:id/versions
router.get('/:source/:id/versions', authMiddleware, async (req, res, next) => {
  try {
    const { source, id } = req.params;
    const versions = await getModpackVersions(source, id);
    res.json(versions);
  } catch (err) {
    next(err);
  }
});

module.exports = router;
