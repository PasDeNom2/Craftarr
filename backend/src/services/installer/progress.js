let io;
function setIo(ioInstance) { io = ioInstance; }
function getIo() { return io; }

// Fin d'installation : diffusée à tous les clients (l'interface envoie alors l'icône / le monde
// choisis au déploiement, même si l'utilisateur a quitté la page du serveur entre-temps)
const BROADCAST_EVENTS = new Set(['install:done', 'install:error']);

// Dernière étape et question en attente de chaque installation : renvoyées à qui ouvre (ou recharge)
// la page en cours de route. Sans ça, la demande « pas de server pack » n'était jamais vue.
const REPLAYED_EVENTS = new Set(['install:progress', 'install:no-server-pack']);
/** @type {Map<string, Map<string, object>>} */
const current = new Map();

function remember(serverId, event, data) {
  if (BROADCAST_EVENTS.has(event)) { current.delete(serverId); return; }
  if (!REPLAYED_EVENTS.has(event)) return;
  // Une nouvelle étape veut dire que la question a reçu sa réponse
  const events = event === 'install:progress' ? new Map() : new Map(current.get(serverId));
  current.set(serverId, events.set(event, data));
}

/** Renvoie l'état de l'installation en cours à un client qui vient de s'abonner. */
function replay(socket, serverId) {
  for (const [event, data] of current.get(serverId) || []) socket.emit(event, { serverId, ...data });
}

function emit(serverId, event, data) {
  remember(serverId, event, data);
  if (!io) return;
  const target = BROADCAST_EVENTS.has(event) ? io : io.to(`server:${serverId}`);
  target.emit(event, { serverId, ...data });
}

function progress(serverId, step, message, percent) {
  // Un téléchargement signale chaque bloc reçu : « 96% » partait des dizaines de fois
  const last = /** @type {any} */ (current.get(serverId)?.get('install:progress'));
  if (last && last.step === step && last.message === message && last.percent === percent) return;
  emit(serverId, 'install:progress', { step, message, percent });
  console.log(`[Installer][${serverId.slice(0, 8)}] ${step}: ${message}`);
}

/**
 * Callback de progression d'un docker pull : n'émet qu'une ligne par couche,
 * au lieu d'une par événement "Downloading" (des centaines de lignes identiques).
 */
function pullProgress(serverId, step, label, percent) {
  const seen = new Set();
  return (evt) => {
    if (evt.status !== 'Downloading' || !evt.id || seen.has(evt.id)) return;
    seen.add(evt.id);
    progress(serverId, step, `${label}: ${evt.id}`, percent);
  };
}

module.exports = { setIo, getIo, emit, progress, pullProgress, replay };
