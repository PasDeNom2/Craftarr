const { AUTH_ANY, jsonBody, jsonResp, errResp, pathParam, stdAuthErrors } = require('../helpers');

const serverId = pathParam('id', 'Identifiant UUID du serveur');
const STATE = {
  type: 'object',
  properties: {
    supported: { type: 'boolean', description: 'Le serveur vient d\'un modpack CurseForge ou Modrinth' },
    job: { type: ['object', 'null'], description: 'Opération en cours ou dernière opération (kind, running, done, total, current, error, result)' },
    report: { type: ['object', 'null'], description: 'Dernier rapport : summary, files (path, status, pageUrl…), extra, checkedAt' },
    stale: { type: 'boolean', description: 'Le dossier des mods a changé depuis le rapport' },
  },
};
const responses = {
  404: errResp('Serveur introuvable'),
  ...stdAuthErrors,
};
const busy = { 400: errResp('Serveur sans modpack ou paramètres invalides'), 409: errResp('Une opération est déjà en cours') };

module.exports = {
  '/api/servers/{id}/pack-check': {
    get: {
      tags: ['Mods'],
      summary: 'Lire le dernier contrôle du modpack et l\'opération en cours',
      security: AUTH_ANY,
      parameters: [serverId],
      responses: { 200: jsonResp('État du contrôle', STATE), ...responses },
    },
    post: {
      tags: ['Mods'],
      summary: 'Comparer les fichiers du serveur au contenu du modpack (en arrière-plan)',
      security: AUTH_ANY,
      parameters: [serverId],
      responses: { 202: jsonResp('Contrôle lancé', STATE), ...busy, ...responses },
    },
  },
  '/api/servers/{id}/pack-check/repair': {
    post: {
      tags: ['Mods'],
      summary: 'Retélécharger un par un les fichiers manquants ou abîmés (en arrière-plan)',
      security: AUTH_ANY,
      parameters: [serverId],
      requestBody: jsonBody({
        type: 'object',
        properties: { files: { type: 'array', items: { type: 'string' }, description: 'Chemins à remettre ; tous les fichiers manquants ou abîmés si absent' } },
      }),
      responses: { 202: jsonResp('Réparation lancée', STATE), ...busy, ...responses },
    },
  },
  '/api/servers/{id}/install-error': {
    delete: {
      tags: ['Serveurs'],
      summary: 'Masquer le message du dernier échec d\'installation ou de mise à jour',
      security: AUTH_ANY,
      parameters: [serverId],
      responses: { 200: jsonResp('Message masqué', { type: 'object', properties: { ok: { type: 'boolean' } } }), ...responses },
    },
  },
};
