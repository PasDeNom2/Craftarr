const { AUTH_SESSION, jsonResp, errResp, stdAuthErrors } = require('../helpers');

const JOB = {
  type: ['object', 'null'],
  properties: {
    state: { type: 'string', enum: ['running', 'done', 'failed'] },
    step: { type: 'string', enum: ['prepare', 'download', 'build', 'restart', 'done'] },
    code: { type: 'string', description: 'Cause de l\'échec (vide sinon)' },
    rolledBack: { type: 'boolean', description: 'Après un échec : l\'ancienne version est en service' },
    from: { type: 'string' },
    to: { type: 'string' },
    log: { type: 'array', items: { type: 'string' } },
  },
};
const STATUS = {
  type: 'object',
  properties: {
    current: { type: 'string', example: '2.13.0' },
    latest: { type: ['string', 'null'] },
    available: { type: 'boolean' },
    notes: { type: 'string' },
    publishedAt: { type: ['string', 'null'] },
    checkedAt: { type: ['integer', 'null'] },
    checkFailed: { type: 'boolean' },
    unsupported: { type: ['string', 'null'], description: 'Raison pour laquelle la mise à jour en un clic est impossible' },
    job: JOB,
  },
};

module.exports = {
  '/api/update': {
    get: {
      tags: ['Système'],
      summary: 'Version de Craftarr, dernière version publiée et mise à jour en cours (administrateur)',
      security: AUTH_SESSION,
      responses: { 200: jsonResp('État de la mise à jour', STATUS), ...stdAuthErrors },
    },
  },
  '/api/update/check': {
    post: {
      tags: ['Système'],
      summary: 'Rechercher maintenant une nouvelle version de Craftarr (administrateur)',
      security: AUTH_SESSION,
      responses: { 200: jsonResp('État de la mise à jour', STATUS), ...stdAuthErrors },
    },
  },
  '/api/update/start': {
    post: {
      tags: ['Système'],
      summary: 'Mettre à jour Craftarr vers la dernière version publiée (administrateur)',
      security: AUTH_SESSION,
      responses: {
        202: jsonResp('Mise à jour lancée', JOB),
        409: errResp('Déjà à jour, déjà en cours, serveur occupé ou installation non prise en charge'),
        502: errResp('GitHub injoignable'),
        ...stdAuthErrors,
      },
    },
  },
};
