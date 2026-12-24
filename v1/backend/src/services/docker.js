const Docker = require('dockerode');
const path = require('path');
const fs = require('fs');
const { isMcVersion, mcVersionFromNeoForge, requiredJava, loaderVersionFromSetupConfig } = require('./mcVersion');

/** Calcule les options dockerode à partir de DOCKER_HOST (tcp://) ou du socket Unix. */
function dockerOptions() {
  const hostEnv = process.env.DOCKER_HOST;
  if (hostEnv && hostEnv.startsWith('tcp://')) {
    const url = new URL(hostEnv);
    return {
      host: url.hostname,
      port: Number(url.port) || 2375,
      protocol: 'http',
    };
  }
  return { socketPath: process.env.DOCKER_SOCKET || '/var/run/docker.sock' };
}

const docker = new Docker(dockerOptions());
const DATA_PATH = process.env.DATA_PATH || '/data';
// Réseau partagé avec les containers Minecraft (un par installation : dev et prod peuvent cohabiter)
const MC_NETWORK = process.env.CRAFTARR_NETWORK || 'craftarr';
// Journaux des containers Minecraft plafonnés : sans limite, un serveur bavard remplissait le disque
const LOG_CONFIG = { Type: 'json-file', Config: { 'max-size': '20m', 'max-file': '3' } };

/**
 * Chemin de DATA_PATH vu par l'hôte : le daemon Docker interprète les bind mounts des containers
 * Minecraft depuis l'hôte. Il est lu dans les montages de notre propre container, donc toujours
 * juste (Linux, Docker Desktop, dossier déplacé). HOST_DATA_PATH ne sert que de repli
 * (backend lancé hors Docker, ou inspection impossible).
 */
let hostDataPath = null;
async function getHostDataPath() {
  if (hostDataPath) return hostDataPath;
  try {
    const info = await docker.getContainer(require('os').hostname()).inspect();
    const mount = (info.Mounts || []).find(m => m.Destination === DATA_PATH);
    if (mount?.Source) {
      hostDataPath = mount.Source;
      return hostDataPath;
    }
  } catch { /* backend hors Docker */ }
  return process.env.HOST_DATA_PATH || DATA_PATH;
}

/** Dossier d'un serveur vu par l'hôte (les « / » conviennent aussi aux chemins Windows). */
async function hostServerDirOf(serverId) {
  return `${(await getHostDataPath()).replace(/[\\/]+$/, '')}/servers/${serverId}/server`;
}
// Délai max (s) laissé à Minecraft pour sauvegarder avant que Docker ne tue le process.
// Un gros modpack peut mettre bien plus de 30 s : un SIGKILL en pleine sauvegarde corrompt des chunks.
// Docker rend la main dès que le serveur s'est arrêté : ce n'est qu'un plafond.
const STOP_TIMEOUT = 120;

async function ensureNetwork() {
  const networks = await docker.listNetworks({ filters: { name: [MC_NETWORK] } });
  if (!networks.find(n => n.Name === MC_NETWORK)) {
    await docker.createNetwork({ Name: MC_NETWORK, Driver: 'bridge' });
    console.log(`[Docker] Réseau ${MC_NETWORK} créé`);
  }
}

/**
 * Extrait la version Minecraft depuis server-setup-config.yaml (ServerStarter).
 * Source de vérité fiable — évite d'utiliser une mc_version erronée stockée en DB.
 * Supporte plusieurs formats YAML rencontrés dans les server packs modernes.
 */
function extractMcVersionFromSetupConfig(setupConfigPath) {
  try {
    const content = fs.readFileSync(setupConfigPath, 'utf8');
    // Format 1 : mcVersion: "1.21.1"  (ServerStarter classique)
    const m1 = content.match(/mcVersion:[ \t]*["']?(\d+\.\d[\d.]{0,8})["']?/i);
    if (m1 && isMcVersion(m1[1])) return m1[1];

    // Format 2 :  minecraft:\n    version: "1.21.1"
    const m2 = content.match(/^minecraft:\s*\n\s+version:\s*["']?(\d+\.\d[\d.]{0,8})["']?/im);
    if (m2 && isMcVersion(m2[1])) return m2[1];

    // Format 3 : version: "1.21.1"  (uniquement si valeur correspond à MC)
    for (const m of content.matchAll(/^\s*version:\s*["']?(\d+\.\d[\d.]{0,8})["']?/gm)) {
      if (isMcVersion(m[1])) return m[1];
    }

    // mcVersion vide (ex: Craftoria 2) → déduire du loaderVersion NeoForge
    const fromLoader = mcVersionFromNeoForge(content.match(/^\s*loaderVersion:\s*["']?([0-9][^\s"'#]*)/m)?.[1]);
    if (fromLoader) return fromLoader;
  } catch {}
  return null;
}

/**
 * Extrait la version NeoForge depuis startserver.sh / startserver.bat fournis par le server pack.
 * ATM11 et d'autres packs modernes définissent NEOFORGE_VERSION=26.1.2.12-beta dans ce script.
 * Retourne la version (ex: "26.1.2.12-beta") ou null.
 */
function detectNeoForgeVersionFromStartScript(serverDir) {
  const scripts = ['startserver.sh', 'startserver.bat', 'start.sh', 'start.bat'];
  // Cherche dans le répertoire racine et un sous-dossier (ATM11 place les fichiers dans ServerFiles-x.y.z/)
  const dirsToSearch = [serverDir];
  try {
    for (const entry of fs.readdirSync(serverDir, { withFileTypes: true })) {
      if (entry.isDirectory()) dirsToSearch.push(path.join(serverDir, entry.name));
    }
  } catch {}

  const found = [];
  for (const dir of dirsToSearch) {
    for (const script of scripts) {
      try {
        const content = fs.readFileSync(path.join(dir, script), 'utf8');
        const m = content.match(/NEOFORGE_VERSION\s*=\s*["']?([0-9][^\s"']+)["']?/);
        if (m) found.push(m[1].trim());
      } catch {}
    }
  }
  if (!found.length) return null;
  // Pick highest version (semver-like numeric sort, handles "26.1.2.12-beta" style)
  found.sort((a, b) => {
    const nums = v => v.replace(/-.*$/, '').split('.').map(n => parseInt(n, 10) || 0);
    const av = nums(a), bv = nums(b);
    for (let i = 0; i < Math.max(av.length, bv.length); i++) {
      const diff = (av[i] || 0) - (bv[i] || 0);
      if (diff !== 0) return diff;
    }
    return 0;
  });
  return found[found.length - 1];
}

function isNeoForgeInstalled(serverDir, version) {
  return fs.existsSync(path.join(serverDir, 'libraries', 'net', 'neoforged', 'neoforge', version, 'unix_args.txt'));
}

/**
 * Version NeoForge voulue par le pack et déjà installée sur disque.
 * Priorité au loaderVersion de server-setup-config.yaml(.done) : un autre NeoForge a pu être
 * installé à côté (ex: itzg en VERSION=LATEST) — ne pas prendre aveuglément le plus récent.
 */
function detectPackNeoForgeVersion(serverDir) {
  const fromConfig = loaderVersionFromSetupConfig(serverDir);
  if (fromConfig && isNeoForgeInstalled(serverDir, fromConfig)) return fromConfig;
  return detectInstalledNeoForgeVersion(serverDir);
}

/**
 * Détecte la version NeoForge déjà installée dans libraries/net/neoforged/neoforge/.
 * Utilisé après un setup thin pack (ServerStarter) pour passer la version exacte à itzg
 * et éviter une réinstallation inutile du loader.
 */
function detectInstalledNeoForgeVersion(serverDir) {
  try {
    const nfDir = path.join(serverDir, 'libraries', 'net', 'neoforged', 'neoforge');
    if (!fs.existsSync(nfDir)) return null;
    const versions = fs.readdirSync(nfDir).filter(v => isNeoForgeInstalled(serverDir, v));
    if (!versions.length) return null;
    versions.sort((a, b) => {
      const an = a.replace(/-.*/, '').split('.').map(Number);
      const bn = b.replace(/-.*/, '').split('.').map(Number);
      for (let i = 0; i < Math.max(an.length, bn.length); i++) {
        const d = (an[i] || 0) - (bn[i] || 0);
        if (d !== 0) return d;
      }
      return 0;
    });
    return versions[versions.length - 1];
  } catch { return null; }
}

/**
 * Détecte le JAR d'installation NeoForge bundlé dans le server pack.
 * ATM11 et d'autres packs incluent leur propre installer (ex: neoforge-26.1.2.10-beta-installer.jar).
 * Retourne le chemin absolu du JAR dans DATA_PATH (pour le bind-mount /data) ou null.
 */
function detectNeoForgeInstallerFromPack(serverDir) {
  try {
    const scan = (dir) => {
      for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
        if (entry.isDirectory()) {
          const found = scan(path.join(dir, entry.name));
          if (found) return found;
        } else if (/^neoforge-.+-installer\.jar$/.test(entry.name)) {
          return path.join(dir, entry.name);
        }
      }
      return null;
    };
    return scan(serverDir);
  } catch {
    return null;
  }
}

/**
 * Détecte un thin server pack (ServerStarter) à deux endroits :
 *  1. server-setup-config.yaml à la racine + startserver.sh → Craftoria / packs modernes
 *  2. ServerFiles-*\/startserver.sh → ATM et packs plus anciens
 * Retourne le chemin /data-relatif du startserver.sh, ou null si ce n'est pas un thin pack.
 */
function detectThinPackStartScript(serverDir) {
  try {
    // Cas 1 : startserver.sh ET server-setup-config.yaml à la racine
    const rootSh = path.join(serverDir, 'startserver.sh');
    const rootCfg = path.join(serverDir, 'server-setup-config.yaml');
    if (fs.existsSync(rootSh) && fs.existsSync(rootCfg)) {
      return '/data/startserver.sh';
    }

    // Cas 2 : ServerFiles-*/startserver.sh (ATM, etc.) — prendre le dossier le plus récent
    let latest = null;
    for (const entry of fs.readdirSync(serverDir, { withFileTypes: true })) {
      if (!entry.isDirectory() || !entry.name.startsWith('ServerFiles-')) continue;
      const sh = path.join(serverDir, entry.name, 'startserver.sh');
      if (fs.existsSync(sh)) {
        if (!latest || entry.name > latest.name) latest = entry;
      }
    }
    if (latest) return `/data/${latest.name}/startserver.sh`;

    return null;
  } catch {
    return null;
  }
}

// Variable itzg qui épingle la version exacte de chaque loader
const LOADER_VERSION_ENV = {
  neoforge: 'NEOFORGE_VERSION',
  forge: 'FORGE_VERSION',
  fabric: 'FABRIC_LOADER_VERSION',
  quilt: 'QUILT_LOADER_VERSION',
};

/** Lit serverDir/.craftarr-pack.json écrit par l'installeur (version MC + loader du pack), ou null. */
function readPackMeta(serverDir) {
  try {
    return JSON.parse(fs.readFileSync(path.join(serverDir, '.craftarr-pack.json'), 'utf8'));
  } catch {
    return null;
  }
}

/**
 * buildEnvVars(server, { javaVersion }) — javaVersion = Java de l'image choisie (voir requiredJava).
 */
function buildEnvVars(server, { javaVersion = null } = {}) {
  const serverDir = path.join(DATA_PATH, 'servers', server.id, 'server');

  // Détecte server-setup-config.yaml en premier — ServerStarter gère tout (NeoForge inclus)
  const setupConfigPath = path.join(serverDir, 'server-setup-config.yaml');
  const hasSetupConfig = fs.existsSync(setupConfigPath);

  // Si NeoForge est déjà installé (thin pack setup via ServerStarter), utiliser cette version
  // pour éviter qu'itzg réinstalle un loader différent. On ne se fie pas à run.sh :
  // ServerStarter ne le laisse pas toujours derrière lui (ex: Craftoria 2).
  const installedNeoForgeVersion = (server.loader_type === 'neoforge' && !hasSetupConfig)
    ? detectPackNeoForgeVersion(serverDir)
    : null;

  // Détecte la version NeoForge depuis startserver.sh/bat (ATM11 et packs similaires)
  const neoForgeVersionFromScript = (!installedNeoForgeVersion && server.loader_type === 'neoforge')
    ? detectNeoForgeVersionFromStartScript(serverDir)
    : null;

  // Détecte si un JAR d'installation NeoForge est bundlé dans le server pack
  const neoForgeInstallerPath = server.loader_type === 'neoforge'
    ? detectNeoForgeInstallerFromPack(serverDir)
    : null;
  // Converti le chemin absolu (DATA_PATH) en chemin /data vu depuis le container MC
  const neoForgeInstallerInContainer = neoForgeInstallerPath
    ? neoForgeInstallerPath.replace(serverDir, '/data')
    : null;

  const loaderType = server.loader_type?.toLowerCase() || 'forge';
  const packMeta = readPackMeta(serverDir);

  const env = [
    'EULA=TRUE',
    // Même fuseau que Craftarr : sans ça, l'heure des logs du jeu est en UTC
    ...(process.env.TZ ? [`TZ=${process.env.TZ}`] : []),
    `TYPE=${loaderType === 'vanilla' ? 'VANILLA' : loaderType.toUpperCase()}`,
    `MAX_MEMORY=${server.ram_mb}M`,
    `INIT_MEMORY=${Math.min(1024, Math.floor(server.ram_mb / 2))}M`,
    `MAX_PLAYERS=${server.max_players}`,
    `ONLINE_MODE=${server.online_mode !== 0 ? 'TRUE' : 'FALSE'}`,
    `ENABLE_RCON=true`,
    `RCON_PORT=25575`,
    `RCON_PASSWORD=${server.rcon_password}`,
    `MOTD=${server.motd || `${server.name} — Powered by Craftarr`}`,
    // mc-server-runner attend STOP_DURATION s après "stop" avant de tuer Java (défaut 60 s) :
    // on l'aligne juste sous le délai Docker pour que la sauvegarde puisse se terminer
    `STOP_DURATION=${STOP_TIMEOUT - 10}`,
    // Flags G1 d'Aikar (mcflags.emc.gs) : pauses GC plus courtes que le G1 par défaut.
    // itzg les écrit aussi dans user_jvm_args.txt pour les run.sh Forge/NeoForge.
    'USE_AIKAR_FLAGS=true',
  ];
  // Sans ça, Java garde pour toujours la mémoire qu'il a prise (jusqu'à MAX_MEMORY), même serveur vide.
  // GC périodique (toutes les 60 s, seulement si aucun GC n'a eu lieu et que la machine est peu chargée) :
  // le tas inutilisé est rendu au système. Option JDK 12+ : jamais pour les images Java 8.
  // MaxHeapFreeRatio=40 : sinon Java ne rend la mémoire que si le tas est vide à plus de 70 %
  // (après une pré-génération Chunky, 1,8 Go utilisés sur 6 Go restaient réservés pour toujours).
  if (javaVersion && javaVersion >= 17) {
    env.push('JVM_XX_OPTS=-XX:G1PeriodicGCInterval=60000 -XX:MinHeapFreeRatio=20 -XX:MaxHeapFreeRatio=40');
  }
  // glibc crée une zone mémoire par thread (≈100 threads Java) : jusqu'à ~2 Go gaspillés hors du tas
  env.push('MALLOC_ARENA_MAX=2');

  if (installedNeoForgeVersion) {
    // NeoForge déjà installé par ServerStarter — passer la version exacte pour qu'itzg ne réinstalle pas
    console.log(`[Docker] NeoForge déjà installé (libraries/) : ${installedNeoForgeVersion}`);
    env.push(`NEOFORGE_VERSION=${installedNeoForgeVersion}`);
    // Sans VERSION, itzg prend LATEST et installe un NeoForge d'une autre version MC
    const mc = mcVersionFromNeoForge(installedNeoForgeVersion) || (isMcVersion(server.mc_version) ? server.mc_version : null);
    if (mc) env.push(`VERSION=${mc}`);
  } else if (neoForgeVersionFromScript) {
    // Le server pack fournit son propre startserver.sh avec la version NeoForge exacte
    // (ex: ATM11 → NEOFORGE_VERSION=26.1.2.12-beta)
    console.log(`[Docker] NeoForge version (startserver script) : ${neoForgeVersionFromScript}`);
    env.push(`NEOFORGE_VERSION=${neoForgeVersionFromScript}`);
    // Dériver la version MC depuis la version NeoForge (21.1.x → 1.21.1, 26.1.2.x → 26.1.2)
    const derivedMc = mcVersionFromNeoForge(neoForgeVersionFromScript);
    if (derivedMc) {
      console.log(`[Docker] MC version déduite de NeoForge ${neoForgeVersionFromScript} : ${derivedMc}`);
      env.push(`VERSION=${derivedMc}`);
    }
  } else if (neoForgeInstallerInContainer) {
    // Utilise le JAR d'installation bundlé par le server pack
    console.log(`[Docker] NeoForge installer bundlé : ${neoForgeInstallerInContainer}`);
    env.push(`NEOFORGE_INSTALLER=${neoForgeInstallerInContainer}`);
    // Ne pas passer VERSION — le jar bundlé installe la bonne version
  } else if (hasSetupConfig) {
    // Extraire la version MC depuis server-setup-config.yaml pour que itzg installe le bon NeoForge
    const mcFromConfig = extractMcVersionFromSetupConfig(setupConfigPath);
    if (mcFromConfig) {
      console.log(`[Docker] MC version (server-setup-config.yaml) : ${mcFromConfig}`);
      env.push(`VERSION=${mcFromConfig}`);
    } else if (isMcVersion(server.mc_version)) {
      env.push(`VERSION=${server.mc_version}`);
    }
  } else if (packMeta?.loaderVersion && packMeta.loader === loaderType && LOADER_VERSION_ENV[loaderType]) {
    // Version exacte du loader déclarée par le pack (manifest CurseForge / index Modrinth) :
    // sans elle itzg installe le dernier loader, souvent incompatible avec les mods du pack.
    const mc = packMeta.mcVersion || (isMcVersion(server.mc_version) ? server.mc_version : null);
    console.log(`[Docker] Loader épinglé par le pack : ${loaderType} ${packMeta.loaderVersion} (MC ${mc || '?'})`);
    if (mc) env.push(`VERSION=${mc}`);
    env.push(`${LOADER_VERSION_ENV[loaderType]}=${packMeta.loaderVersion}`);
  } else if (isMcVersion(server.mc_version)) {
    // VERSION uniquement si c'est une vraie version Minecraft (ex: 1.21.1, 26.1.2)
    // Jamais les versions Forge (ex: 47.2.0) qui cassent mc-image-helper
    env.push(`VERSION=${server.mc_version}`);
  }

  if (server.seed) env.push(`SEED=${server.seed}`);
  // Pré-génération : un serveur vide (1.21.2+) se met en pause et Chunky n'avancerait plus
  if (server.pregen_enabled) env.push('PAUSE_WHEN_EMPTY_SECONDS=0');
  if (server.whitelist_enabled) env.push('WHITELIST=true');
  env.push(`DIFFICULTY=${server.difficulty || 'normal'}`);
  env.push(`VIEW_DISTANCE=${server.view_distance || 10}`);
  env.push(`SPAWN_PROTECTION=${server.spawn_protection ?? 16}`);
  // CurseForge API key pour ServerStarter et mc-image-helper
  const cfKey = require('./sourceAggregator').getCurseForgeKey(); // clé de l'UI, sinon env
  if (cfKey) env.push(`CF_API_KEY=${cfKey}`);

  // server-setup-config.yaml → ServerStarter (NE PAS combiner avec MODPACK)
  if (hasSetupConfig) {
    env.push('SERVER_SETUP_CONFIG=/data/server-setup-config.yaml');
  } else if (server.modpack_download_url && !/\.mrpack(\?|$)/i.test(server.modpack_download_url)) {
    // Pas pour les .mrpack : Craftarr a déjà installé les mods, itzg re-téléchargerait
    // et extrairait le pack brut (index + overrides) à chaque démarrage.
    env.push(`MODPACK=${server.modpack_download_url}`);
  }

  return env;
}

/**
 * Choisit le bon tag d'image itzg/minecraft-server selon la version MC et NeoForge.
 *
 * Java requis par version Minecraft :
 *  < 1.17          → Java 8   (Forge legacy, LaunchwWrapper, etc.)
 *  1.17            → Java 16
 *  1.18 – 1.20.4   → Java 17
 *  1.20.5 – 1.21.x → Java 21
 *  26.x (schéma annuel) / NeoForge 26.x → Java 25 (class file 69.0)
 *
 * Utiliser la mauvaise version Java provoque ClassCastException ou UnsupportedClassVersionError.
 */
function resolveMinecraftImage(mcVersion, neoforgeVersion) {
  const java = requiredJava(mcVersion, neoforgeVersion);
  // MINECRAFT_IMAGE_VERSION fige une version testée de l'image (tags <version>-javaXX) :
  // sans elle, une nouvelle version publiée par l'auteur peut changer le comportement des serveurs.
  const pinned = (process.env.MINECRAFT_IMAGE_VERSION || '').trim();
  return pinned ? `itzg/minecraft-server:${pinned}-java${java}` : `itzg/minecraft-server:java${java}`;
}

/**
 * Vérifie que l'image Docker est disponible localement.
 * Si elle est absente, la télécharge depuis Docker Hub avec progression dans les logs.
 */
async function ensureImage(imageName, onProgress) {
  const images = await docker.listImages({ filters: { reference: [imageName] } });
  if (images.length > 0) {
    console.log(`[Docker] Image ${imageName} déjà présente localement`);
    return;
  }
  console.log(`[Docker] Image ${imageName} absente — téléchargement en cours...`);
  await pullImage(imageName, onProgress);
  console.log(`[Docker] Image ${imageName} téléchargée avec succès`);
}

/**
 * Supprime les marqueurs d'installation itzg pour forcer la réinstallation du loader.
 * Nécessaire quand le conteneur est recréé avec une version différente :
 * itzg détecte "already installed" et réutilise l'ancienne version sinon.
 */
function clearLoaderInstallMarkers(serverDir) {
  const markers = [
    '.neoforge-manifest.json',
    '.forge-manifest.json',
    '.fabric-manifest.json',
    '.quilt-manifest.json',
    '.paper-manifest.json',
    '.run-neoforge.env',
    '.run-forge.env',
    '.install-fabric.env',
  ];
  for (const m of markers) {
    try {
      const p = path.join(serverDir, m);
      if (fs.existsSync(p)) {
        fs.unlinkSync(p);
        console.log(`[Docker] Marqueur supprimé : ${m}`);
      }
    } catch {}
  }
}

async function createServerContainer(server, onProgress) {
  await ensureNetwork();

  const serverDir = path.join(DATA_PATH, 'servers', server.id, 'server');
  const hostServerDir = await hostServerDirOf(server.id);
  const containerName = `mc-${server.id.slice(0, 8)}`;

  // Un ancien container du même nom (réinstallation, DB désynchronisée) ferait échouer la création
  // avec "Conflict: name already in use" — on l'arrête proprement (sauvegarde du monde) puis on le supprime.
  const stale = await docker.listContainers({ all: true, filters: { name: [`^/${containerName}$`] } });
  for (const c of stale) {
    console.log(`[Docker] Suppression de l'ancien container ${containerName} (${c.Id.slice(0, 12)})`);
    const old = docker.getContainer(c.Id);
    try { await old.stop({ t: STOP_TIMEOUT }); } catch {}
    await old.remove({ force: true });
  }

  // Supprime les marqueurs d'installation pour forcer itzg à réinstaller le bon loader
  clearLoaderInstallMarkers(serverDir);

  // Version NeoForge (installée, config ServerStarter, métadonnées du pack ou startserver.sh) pour choisir la bonne image Java
  const packMeta = readPackMeta(serverDir);
  const neoforgeVersion = server.loader_type === 'neoforge'
    ? (detectPackNeoForgeVersion(serverDir) || loaderVersionFromSetupConfig(serverDir)
      || (packMeta?.loader === 'neoforge' ? packMeta.loaderVersion : null)
      || detectNeoForgeVersionFromStartScript(serverDir))
    : null;

  const javaVersion = requiredJava(packMeta?.mcVersion || server.mc_version, neoforgeVersion);
  const image = resolveMinecraftImage(packMeta?.mcVersion || server.mc_version, neoforgeVersion);
  console.log(`[Docker] Image sélectionnée pour MC ${server.mc_version || '?'}${neoforgeVersion ? ` / NeoForge ${neoforgeVersion}` : ''} : ${image}`);
  await ensureImage(image, onProgress);

  const ramWarning = await hostRamWarning(server.ram_mb);
  if (ramWarning) console.warn(`[Docker] ${server.name || server.id} : ${ramWarning}`);

  const extensions = require('./extensions');
  const extCtx = { serverDir, javaVersion, packMeta };
  const exposedPorts = { '25565/tcp': {} };
  // RCON (25575) volontairement NON publié sur l'hôte : le backend y accède via le réseau
  // Docker interne (rcon.js → container_name:25575). Le publier exposait la console du
  // serveur à tout le réseau, protégée uniquement par le mot de passe RCON.
  // Une extension (routeur par sous-domaine) peut demander de ne pas publier le port de jeu
  const portBindings = extensions.publishGamePort(server) ? { '25565/tcp': [{ HostPort: String(server.port) }] } : {};
  if (hasVoiceChatMod(serverDir)) {
    // Simple Voice Chat : même numéro que le serveur, en UDP (voir ensureVoiceChatPort)
    exposedPorts[`${server.port}/udp`] = {};
    portBindings[`${server.port}/udp`] = [{ HostPort: String(server.port) }];
    console.log(`[Docker] Simple Voice Chat détecté — port UDP ${server.port} publié`);
  }

  const extPorts = extensions.ports(server, extCtx);
  Object.assign(exposedPorts, extPorts.exposed);
  Object.assign(portBindings, extPorts.bindings);

  const container = await docker.createContainer({
    name: containerName,
    Image: image,
    Env: [...buildEnvVars(server, { javaVersion }), ...extensions.env(server, extCtx)],
    Labels: { 'craftarr.server-id': server.id, ...extensions.labels(server) },
    ExposedPorts: exposedPorts,
    HostConfig: {
      Binds: [`${hostServerDir}:/data`],
      PortBindings: portBindings,
      RestartPolicy: { Name: 'unless-stopped' },
      LogConfig: LOG_CONFIG,
      Memory: server.ram_mb * 1024 * 1024 * 2,
      ...extensions.hostConfig(server),
    },
    // Laisse à Docker le temps d'un arrêt propre (voir STOP_TIMEOUT) même hors Craftarr (docker stop)
    StopTimeout: STOP_TIMEOUT,
    NetworkingConfig: {
      EndpointsConfig: { [MC_NETWORK]: {} },
    },
  });

  return { containerId: container.id, containerName };
}

/**
 * Java occupe en pratique MAX_MEMORY + ~25 % (métaspace, threads, buffers natifs des mods).
 * Si ça dépasse la RAM de la machine Docker, le système swappe : lag, "Can't keep up", voire OOM-kill.
 * Retourne un avertissement lisible, ou null.
 */
async function hostRamWarning(ramMb) {
  try {
    const hostMb = Math.floor((await docker.info()).MemTotal / 1024 / 1024);
    const expectedMb = Math.round(ramMb * 1.25 + 512);
    if (!hostMb || expectedMb <= hostMb * 0.9) return null;
    const suggested = Math.max(2048, Math.floor((hostMb * 0.9 - 512) / 1.25 / 512) * 512);
    return `RAM réglée à ${Math.round(ramMb / 1024 * 10) / 10} Go : Java utilisera ~${Math.round(expectedMb / 1024 * 10) / 10} Go `
      + `alors que la machine Docker n'a que ${Math.round(hostMb / 1024 * 10) / 10} Go au total (autres containers et système compris). `
      + `Risque de swap et de lag : ${Math.round(suggested / 1024 * 10) / 10} Go maximum conseillés.`;
  } catch {
    return null;
  }
}

/**
 * Certains modpacks (ex: DeceasedCraft) embarquent le mod "Default Server Properties"
 * qui remplace intégralement server.properties par default-server.properties à chaque
 * démarrage du serveur, écrasant la config RCON injectée par itzg via les variables
 * d'environnement (enable-rcon retombe à false → console/op/stats RCON en ECONNREFUSED).
 * On fusionne donc les réglages RCON directement dans default-server.properties,
 * à chaque démarrage pour couvrir aussi les réinstallations/mises à jour de pack.
 */
function ensureRconInDefaultServerProperties(server) {
  if (!server?.id || !server?.rcon_password) return;
  const file = path.join(DATA_PATH, 'servers', server.id, 'server', 'default-server.properties');
  try {
    if (!fs.existsSync(file)) return;
    let content = fs.readFileSync(file, 'utf8');
    const settings = {
      'enable-rcon': 'true',
      'rcon.port': '25575',
      'rcon.password': server.rcon_password,
      'broadcast-rcon-to-ops': 'true',
    };
    let changed = false;
    for (const [key, value] of Object.entries(settings)) {
      const line = `${key}=${value}`;
      // 'g' : java.util.Properties garde la dernière occurrence — il faut toutes les remplacer
      const re = new RegExp(`^${key.replace(/\./g, '\\.')}\\s*=.*$`, 'gm');
      if (re.test(content)) {
        const updated = content.replace(re, line);
        if (updated !== content) { content = updated; changed = true; }
      } else {
        if (content.length && !content.endsWith('\n')) content += '\n';
        content += `${line}\n`;
        changed = true;
      }
    }
    if (changed) {
      fs.writeFileSync(file, content, 'utf8');
      console.log(`[Docker] Config RCON fusionnée dans default-server.properties (mod Default Server Properties) pour ${server.id}`);
    }
  } catch (e) {
    console.warn(`[Docker] Impossible de patcher default-server.properties : ${e.message}`);
  }
}

/** Simple Voice Chat installé ? (jar "voicechat-*.jar" dans mods/) */
function hasVoiceChatMod(serverDir) {
  try {
    return fs.readdirSync(path.join(serverDir, 'mods')).some(f => /^voicechat-.*\.jar$/i.test(f));
  } catch { return false; }
}

/**
 * Simple Voice Chat écoute en UDP (24454 par défaut) — port jamais publié jusqu'ici, donc
 * chat vocal muet. On le fait écouter sur le MÊME numéro que le serveur Minecraft, en UDP
 * (pas de conflit avec le TCP) : createServerContainer publie ce port UDP, et les joueurs
 * n'ont rien à configurer (le client utilise l'adresse du serveur + ce port).
 */
function ensureVoiceChatPort(server) {
  if (!server?.id || !server?.port) return;
  const serverDir = path.join(DATA_PATH, 'servers', server.id, 'server');
  if (!hasVoiceChatMod(serverDir)) return;
  const file = path.join(serverDir, 'config', 'voicechat', 'voicechat-server.properties');
  try {
    let content = fs.existsSync(file) ? fs.readFileSync(file, 'utf8') : '';
    const line = `port=${server.port}`;
    if (/^port\s*=.*$/m.test(content)) {
      const updated = content.replace(/^port\s*=.*$/gm, line);
      if (updated === content) return;
      content = updated;
    } else {
      // Fichier absent (premier démarrage) : le mod complétera les autres clés
      if (content.length && !content.endsWith('\n')) content += '\n';
      content += `${line}\n`;
    }
    fs.mkdirSync(path.dirname(file), { recursive: true });
    fs.writeFileSync(file, content, 'utf8');
    console.log(`[Docker] Simple Voice Chat configuré sur le port UDP ${server.port} pour ${server.id}`);
  } catch (e) {
    console.warn(`[Docker] Impossible de configurer Simple Voice Chat : ${e.message}`);
  }
}

async function startContainer(containerId, server = null) {
  if (server) {
    ensureRconInDefaultServerProperties(server);
    ensureVoiceChatPort(server);
  }
  const container = docker.getContainer(containerId);
  await container.start();
}

async function stopContainer(containerId, timeout = STOP_TIMEOUT) {
  const container = docker.getContainer(containerId);
  await container.stop({ t: timeout });
}

async function restartContainer(containerId, server = null) {
  if (server) {
    ensureRconInDefaultServerProperties(server);
    ensureVoiceChatPort(server);
  }
  const container = docker.getContainer(containerId);
  await container.restart({ t: STOP_TIMEOUT });
}

async function removeContainer(containerId) {
  const container = docker.getContainer(containerId);
  try { await container.stop({ t: STOP_TIMEOUT }); } catch {}
  await container.remove({ force: true });
}

async function getContainerStats(containerId) {
  const container = docker.getContainer(containerId);
  return new Promise((resolve, reject) => {
    container.stats({ stream: false }, (err, data) => {
      if (err) return reject(err);
      if (!data) return resolve(null);

      const cpuDelta = data.cpu_stats.cpu_usage.total_usage - data.precpu_stats.cpu_usage.total_usage;
      const systemDelta = data.cpu_stats.system_cpu_usage - data.precpu_stats.system_cpu_usage;
      const numCpus = data.cpu_stats.online_cpus || 1;
      const cpuPercent = systemDelta > 0 ? (cpuDelta / systemDelta) * numCpus * 100 : 0;

      const st = data.memory_stats.stats || {};
      const memUsed = data.memory_stats.usage - (st.inactive_file ?? st.total_inactive_file ?? st.cache ?? 0);
      const memLimit = data.memory_stats.limit;

      resolve({
        cpu: Math.round(cpuPercent * 10) / 10,
        memUsed: Math.round(memUsed / 1024 / 1024),
        memLimit: Math.round(memLimit / 1024 / 1024),
        memPercent: memLimit > 0 ? Math.round((memUsed / memLimit) * 100) : 0,
      });
    });
  });
}

/**
 * État Docker du container ; « removed » uniquement si Docker confirme qu'il n'existe plus (404),
 * « unknown » si Docker ne répond pas : avant, une simple coupure (démarrage de la machine,
 * redémarrage de Docker) faisait passer tous les serveurs en « container disparu ».
 */
async function getContainerStatus(containerId) {
  try {
    const info = await docker.getContainer(containerId).inspect();
    return info.State.Status;
  } catch (err) {
    return err?.statusCode === 404 ? 'removed' : 'unknown';
  }
}

/** Ligne « […]: Done (12.3s)! » de Minecraft (jamais un message de chat « <Steve> … » qui la contient). */
function isDoneLine(line) {
  return /^[^<]*?[:)]\s+Done \([\d.,]+\s*m?s\)/.test(line);
}

/**
 * Le démarrage est-il terminé (ligne « Done » depuis le dernier lancement du container) ?
 * Rattrape la ligne quand le flux de logs était coupé à ce moment-là (redémarrage du backend…).
 */
async function hasFinishedStarting(containerId) {
  const info = await docker.getContainer(containerId).inspect();
  if (!info.State?.Running) return false;
  const since = Math.floor(Date.parse(info.State.StartedAt) / 1000) || 0;
  return (await getRecentLogs(containerId, 5000, since)).some(isDoneLine);
}

// Retourne une fonction stop() qui détruit le stream Docker.
// since: timestamp Unix (secondes) — si fourni, ne rejoue pas les anciennes lignes.
function streamContainerLogs(containerId, onData, onError, onEnd, { since = null } = {}) {
  const { PassThrough } = require('stream');
  const container = docker.getContainer(containerId);
  const opts = { follow: true, stdout: true, stderr: true };
  if (since != null) {
    opts.since = since;
  } else {
    opts.tail = 200;
  }

  let streamRef = null;
  let intentionallyStopped = false;
  const stop = () => {
    intentionallyStopped = true;
    try { streamRef?.destroy(); } catch {}
  };

  container.logs(opts, (err, stream) => {
    if (err) { if (!intentionallyStopped) onError?.(err); return; }
    streamRef = stream;

    // Docker renvoie un stream multiplexé : 8 octets de header + payload par chunk.
    const stdout = new PassThrough();
    const stderr = new PassThrough();
    docker.modem.demuxStream(stream, stdout, stderr);

    let lineBuffer = '';
    const processChunk = chunk => {
      lineBuffer += chunk.toString('utf8');
      const parts = lineBuffer.split('\n');
      lineBuffer = parts.pop();
      parts
        .map(l => l.replace(/[\x00-\x08\x0b-\x1f\x7f]/g, '').trim())
        .filter(Boolean)
        .forEach(onData);
    };

    stdout.on('data', processChunk);
    stderr.on('data', processChunk);
    stream.on('error', err => { if (!intentionallyStopped) (onError || console.error)(err); });
    stream.on('end', () => { if (!intentionallyStopped) onEnd?.(); });
  });

  return stop;
}

// Récupère les N dernières lignes de logs sans suivre (pour historique UI).
// Avec follow:false, dockerode retourne un Buffer (format multiplexé Docker), pas un stream.
function getRecentLogs(containerId, lines = 200, since = 0) {
  return new Promise((resolve) => {
    const container = docker.getContainer(containerId);
    container.logs({ follow: false, stdout: true, stderr: true, tail: lines, since }, (err, data) => {
      if (err || !data) return resolve([]);
      try {
        // Parse du format multiplexé Docker : header 8 octets + payload
        // Header[0] = type (1=stdout, 2=stderr), Header[4..7] = taille payload (big-endian)
        const buf = Buffer.isBuffer(data) ? data : Buffer.from(String(data));
        const result = [];
        let offset = 0;
        while (offset + 8 <= buf.length) {
          const size = buf.readUInt32BE(offset + 4);
          offset += 8;
          if (size === 0) continue;
          if (offset + size > buf.length) break;
          const payload = buf.slice(offset, offset + size).toString('utf8');
          offset += size;
          payload.split('\n').forEach(l => {
            const clean = l.replace(/[\x00-\x08\x0b-\x1f\x7f]/g, '').trim();
            if (clean) result.push(clean);
          });
        }
        resolve(result);
      } catch {
        resolve([]);
      }
    });
  });
}

async function pullImage(imageName, onProgress) {
  return new Promise((resolve, reject) => {
    docker.pull(imageName, (err, stream) => {
      if (err) return reject(err);
      docker.modem.followProgress(stream, (err, output) => {
        if (err) return reject(err);
        resolve(output);
      }, event => {
        if (event.status && onProgress) onProgress(event);
      });
    });
  });
}

async function removeContainerAndImage(containerId) {
  let imageToRemove = null;
  try {
    const info = await docker.getContainer(containerId).inspect();
    imageToRemove = info.Image; // sha256 digest
  } catch {}

  await removeContainer(containerId);

  if (imageToRemove) {
    try {
      const remaining = await docker.listContainers({ all: true });
      const stillUsed = remaining.some(c => c.ImageID === imageToRemove || c.Image === imageToRemove);
      if (!stillUsed) {
        await docker.getImage(imageToRemove).remove({ force: false });
        console.log(`[Docker] Image supprimée : ${imageToRemove.slice(0, 20)}…`);
      }
    } catch (e) {
      console.warn(`[Docker] Impossible de supprimer l'image : ${e.message}`);
    }
  }
}

module.exports = {
  ensureImage,
  docker,
  detectThinPackStartScript,
  createServerContainer,
  startContainer,
  stopContainer,
  restartContainer,
  removeContainer,
  removeContainerAndImage,
  getContainerStats,
  getContainerStatus,
  hasFinishedStarting,
  isDoneLine,
  hostServerDirOf,
  streamContainerLogs,
  getRecentLogs,
  hostRamWarning,
  // Exposé pour les tests uniquement
  _internals: { buildEnvVars, resolveMinecraftImage, ensureVoiceChatPort, dockerOptions },
};
