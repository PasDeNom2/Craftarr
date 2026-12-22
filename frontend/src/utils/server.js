/** Installation ou mise à jour en cours : le serveur ne peut pas être démarré ni modifié. */
export const isInstalling = server => ['installing', 'updating'].includes(server?.status);

/** Serveur issu d'un modpack en ligne (mise à jour et vérification possibles). */
export const isModpack = server => ['curseforge', 'modrinth'].includes(server?.modpack_source);

/** Adresse à donner aux joueurs. */
export function serverAddress(server) {
  return server.join_address || `${window.location.hostname}${server.port === 25565 ? '' : `:${server.port}`}`;
}
