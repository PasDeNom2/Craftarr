// @ts-check
/** @typedef {import('../types').HttpError} HttpError */

/**
 * Middleware Express de gestion centralisée des erreurs.
 * @param {HttpError} err
 * @param {import('express').Request} req
 * @param {import('express').Response} res
 * @param {import('express').NextFunction} next
 * @returns {void}
 */
function errorHandler(err, req, res, next) {
  console.error('[ERROR]', err.message || err);
  // Erreur d'un service externe (CurseForge, Modrinth…) : ne jamais renvoyer SON code. Un 401 de
  // CurseForge déconnectait l'utilisateur de Craftarr.
  if (err.isAxiosError) {
    const upstream = err.response?.status;
    const host = (() => { try { return new URL(err.config?.baseURL || err.config?.url).hostname; } catch { return 'service externe'; } })();
    res.status(502).json({
      error: [401, 403].includes(upstream)
        ? `${host} refuse la clé API : vérifiez-la dans Paramètres → Sources`
        : `${host} ne répond pas correctement (${upstream || err.code || 'réseau'}) : réessayez dans un instant`,
    });
    return;
  }
  const status = err.status || err.statusCode || 500;
  const message = status >= 500 && err.expose !== true
    ? 'Erreur interne du serveur'
    : (err.message || 'Erreur interne du serveur');
  res.status(status).json({ error: message });
}

module.exports = errorHandler;
