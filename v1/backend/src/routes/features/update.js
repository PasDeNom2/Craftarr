// Mise à jour de Craftarr depuis l'interface (administrateur, session uniquement).
const express = require('express');
const authMiddleware = require('../../middleware/auth');
const selfUpdate = require('../../services/selfUpdate');

const router = express.Router();

// GET /api/update — version en service, dernière version, avancement
router.get('/', authMiddleware, async (req, res) => {
  res.json(await selfUpdate.status());
});

// POST /api/update/check — recherche immédiate
router.post('/check', authMiddleware, async (req, res) => {
  await selfUpdate.check();
  res.json(await selfUpdate.status());
});

// POST /api/update/start — toujours vers la dernière version publiée (aucune version acceptée du client)
router.post('/start', authMiddleware, async (req, res) => {
  res.status(202).json(await selfUpdate.start());
});

module.exports = { mount: '/api/update', router };
