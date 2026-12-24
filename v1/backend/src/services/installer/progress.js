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

// Étape technique → grande phase affichée à l'écran
const PHASES = {
  prepare: 'prepare', resolve: 'prepare', backup: 'prepare',
  download: 'pack', extract: 'pack', parse: 'pack',
  mods: 'mods', thin_setup: 'mods', thin_setup_done: 'mods', mods_done: 'mods', pregen: 'mods', swap: 'mods',
  container: 'java',
  start: 'start', done: 'start',
};
const MAX_WARNINGS = 20;
const IMAGE_BYTES = 350 * 1024 * 1024; // taille habituelle de l'image Java compressée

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

/** État de l'installation en cours (réponses HTTP : tableau de bord, page du serveur), ou null. */
function snapshot(serverId) {
  const events = current.get(serverId);
  if (!events) return null;
  return { ...events.get('install:progress'), question: events.get('install:no-server-pack') || null };
}

/** Oublie l'état d'une opération terminée (une mise à jour n'émet pas install:done). */
function clear(serverId) { current.delete(serverId); }

function emit(serverId, event, data) {
  remember(serverId, event, data);
  if (!io) return;
  const target = BROADCAST_EVENTS.has(event) ? io : io.to(`server:${serverId}`);
  target.emit(event, { serverId, ...data });
}

/**
 * Signale une étape. detail (facultatif) : { done, total, bytes, totalBytes, speed, current, failed }.
 * « warn » et « info » ne sont pas des étapes : la phase en cours reste affichée et
 * l'avertissement rejoint la liste, au lieu de remplacer le message.
 */
function progress(serverId, step, message, percent, detail = null) {
  // Un téléchargement signale chaque bloc reçu : « 96% » partait des dizaines de fois
  const last = /** @type {any} */ (current.get(serverId)?.get('install:progress'));
  if (last && last.step === step && last.message === message && last.percent === percent && !detail) return;
  const warnings = last?.warnings || [];
  emit(serverId, 'install:progress', {
    step,
    phase: PHASES[step] || last?.phase || 'prepare',
    // Un avertissement est affiché dans sa liste : l'étape en cours garde son message
    message: step === 'warn' && last ? last.message : message,
    // La barre ne recule jamais (certaines étapes facultatives portent un pourcentage plus bas)
    percent: Math.max(last?.percent || 0, percent),
    detail,
    warnings: step === 'warn' && !warnings.includes(message) ? [...warnings, message].slice(-MAX_WARNINGS) : warnings,
    startedAt: last?.startedAt || Date.now(),
  });
  if (!last || last.message !== message || step === 'warn') console.log(`[Installer][${serverId.slice(0, 8)}] ${step}: ${message}`);
}

/**
 * Suivi d'un lot de téléchargements : fichiers faits / total, octets, débit et fichiers en cours.
 * Au plus un envoi toutes les 400 ms. base et span : part de la barre générale (en %).
 */
function tracker(serverId, { step = 'mods', total, base, span, label = 'Mods' }) {
  const active = new Map(); // nom → octets reçus
  const samples = []; // [instant, octets] sur ~5 s
  let done = 0;
  let failed = 0;
  let bytes = 0;
  let lastSent = 0;

  const send = (force) => {
    const now = Date.now();
    if (!force && now - lastSent < 400) return;
    lastSent = now;
    const received = bytes + [...active.values()].reduce((a, b) => a + b, 0);
    samples.push([now, received]);
    while (samples.length > 2 && now - samples[0][0] > 5000) samples.shift();
    const [t0, b0] = samples[0];
    const speed = now - t0 > 500 ? Math.max(0, Math.round((received - b0) / ((now - t0) / 1000))) : null;
    const finished = done + failed;
    progress(serverId, step, `${label} : ${done}/${total}`, base + Math.floor((total ? finished / total : 1) * span), {
      done, total, failed, bytes: received, speed, current: [...active.keys()].slice(0, 6),
    });
  };

  return {
    start(name) { active.set(name, 0); send(false); },
    bytes(name, received) { if (active.has(name)) { active.set(name, received); send(false); } },
    end(name, ok = true, size = null) {
      bytes += size ?? active.get(name) ?? 0;
      active.delete(name);
      if (ok) done++; else failed++;
      send(done + failed >= total);
    },
  };
}

/**
 * Callback de progression d'un docker pull : n'émet qu'une ligne par couche,
 * au lieu d'une par événement "Downloading" (des centaines de lignes identiques).
 */
function pullProgress(serverId, step, label, percent, span = 0) {
  const layers = new Map(); // couche → { got, size }
  let lastSent = 0;
  return (evt) => {
    if (!evt.id) return;
    const known = layers.get(evt.id);
    if (evt.status === 'Downloading' && evt.progressDetail?.total) {
      layers.set(evt.id, { got: evt.progressDetail.current || 0, size: evt.progressDetail.total });
    } else if (known && ['Download complete', 'Pull complete'].includes(evt.status)) {
      known.got = known.size;
    } else return;
    if (Date.now() - lastSent < 400) return;
    lastSent = Date.now();
    const sum = key => [...layers.values()].reduce((a, l) => a + l[key], 0);
    // Docker découvre les couches au fur et à mesure : rapporté à une taille plausible de l'image, sinon
    // la première petite couche terminée remplissait toute la part de la barre
    const [bytes, totalBytes] = [sum('got'), sum('size')];
    progress(serverId, step, label, percent + Math.floor((bytes / Math.max(totalBytes, IMAGE_BYTES)) * span), { bytes, totalBytes });
  };
}

module.exports = { setIo, getIo, emit, progress, pullProgress, replay, snapshot, clear, tracker };
