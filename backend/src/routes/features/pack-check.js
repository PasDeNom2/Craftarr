// Vérification du modpack installé et téléchargement des fichiers manquants.
const express = require('express');
const { getDb } = require('../../config/database');
const authMiddleware = require('../../middleware/auth');
const serverLock = require('../../services/serverLock');
const packCheck = require('../../services/packCheck');

const router = express.Router();

const wrap = fn => (req, res, next) => {
  try {
    const server = getDb().prepare('SELECT * FROM servers WHERE id = ?').get(req.params.id);
    if (!server) return res.status(404).json({ error: 'Serveur introuvable' });
    return fn(req, res, server);
  } catch (err) {
    if (err.status) return res.status(err.status).json({ error: err.message });
    return next(err);
  }
};

// GET /api/servers/:id/pack-check — dernier rapport et opération en cours
router.get('/:id/pack-check', authMiddleware, wrap((req, res, server) => {
  res.json(packCheck.state(server));
}));

// POST /api/servers/:id/pack-check — lance une vérification (en arrière-plan)
router.post('/:id/pack-check', authMiddleware, serverLock.requireIdle, wrap((req, res, server) => {
  packCheck.check(server);
  res.status(202).json(packCheck.state(server));
}));

// POST /api/servers/:id/pack-check/repair — { files?: [chemins] } : retélécharge ce qui manque
router.post('/:id/pack-check/repair', authMiddleware, serverLock.requireIdle, wrap((req, res, server) => {
  const files = req.body?.files;
  if (files !== undefined && (!Array.isArray(files) || !files.length || files.length > 2000 || files.some(f => typeof f !== 'string'))) {
    return res.status(400).json({ error: 'files doit être une liste de chemins' });
  }
  packCheck.repair(server, files || null);
  return res.status(202).json(packCheck.state(server));
}));

module.exports = { mount: '/api/servers', router };
