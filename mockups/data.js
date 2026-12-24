/* Craftarr v2 — maquette : données réalistes (aucun appel réseau). */
window.C = window.C || {};
(function (C) {
  'use strict';
  const rng = (seed) => { let s = seed >>> 0 || 1; return () => ((s = (Math.imul(s, 1664525) + 1013904223) >>> 0) / 4294967296); };
  const hash = (str) => { let h = 2166136261; for (let i = 0; i < str.length; i++) { h ^= str.charCodeAt(i); h = Math.imul(h, 16777619); } return h >>> 0; };
  C.rng = rng; C.hash = hash;

  C.HOST = { cpu: 0.31, cores: 16, ram: { used: 22.1, max: 64 }, disk: { used: 412, max: 1000 }, cache: { blobs: 8214, size: 31.6, saved: 74.2 }, docker: '27.3.1', version: '2.0.0-maquette', schema: 14 };

  C.STATE = {
    running:  { label: 'En ligne',      tone: 'ok' },
    starting: { label: 'Démarrage',     tone: 'warn' },
    stopping: { label: 'Arrêt',         tone: 'warn' },
    stopped:  { label: 'Arrêté',        tone: 'idle' },
    sleeping: { label: 'En veille',     tone: 'sleep' },
    updating: { label: 'Mise à jour',   tone: 'warn' },
    crashed:  { label: 'Plantage',      tone: 'err' },
  };

  C.SERVERS = [
    { slug: 'atm10', name: 'All the Mods 10', short: 'ATM10', kind: 'Modpack', source: 'CurseForge', pack: 'All the Mods 10', version: '2.38', loader: 'NeoForge', loaderV: '21.1.77', mc: '1.21.1', state: 'running', players: { on: 7, max: 20 }, tps: 19.8, mspt: 31.4, cpu: 0.38, ram: { used: 9.4, max: 12 }, disk: 18.6, port: 25565, host: 'atm10.craftarr.lan', uptime: '2 j 4 h', biome: 'jungle', tech: 'halftone', n: 1, java: 21, update: { from: '2.38', to: '2.39', add: 3, replace: 9, remove: 2, keep: 148, mb: 38.2, cached: 271, configs: 3 } },
    { slug: 'survie', name: 'Survie Vanilla', short: 'Survie', kind: 'Paper', source: 'PaperMC', version: '1.21.4 #232', loader: 'Paper', loaderV: '232', mc: '1.21.4', state: 'running', players: { on: 3, max: 12 }, tps: 20.0, mspt: 8.2, cpu: 0.09, ram: { used: 3.1, max: 6 }, disk: 6.8, port: 25566, host: 'survie.craftarr.lan', uptime: '11 j 2 h', biome: 'plains', tech: 'dither', n: 2, java: 21 },
    { slug: 'create-above', name: 'Create: Above and Beyond', short: 'CAB', kind: 'Modpack', source: 'CurseForge', pack: 'Create: Above and Beyond', version: '1.5.1', loader: 'Forge', loaderV: '40.2.4', mc: '1.18.2', state: 'stopped', players: { on: 0, max: 10 }, tps: null, cpu: 0, ram: { used: 0, max: 8 }, disk: 9.2, port: 25567, host: 'cab.craftarr.lan', biome: 'desert', tech: 'hatch', n: 3, java: 17, since: 'arrêté il y a 3 j' },
    { slug: 'prominence', name: 'Prominence II', short: 'Prom II', kind: 'Modpack', source: 'Modrinth', pack: 'Prominence II: Hasturian Era', version: '3.1.8', loader: 'Fabric', loaderV: '0.16.9', mc: '1.20.1', state: 'sleeping', players: { on: 0, max: 16 }, tps: null, cpu: 0.004, ram: { used: 0.2, max: 10 }, disk: 11.4, port: 25568, host: 'prom.craftarr.lan', biome: 'nether', tech: 'scanline', n: 4, java: 17, since: 'en veille depuis 47 min · réveil à la connexion' },
    { slug: 'atelier', name: 'Atelier Créatif', short: 'Atelier', kind: 'Purpur', source: 'PurpurMC', version: '1.21.4 #2398', loader: 'Purpur', loaderV: '2398', mc: '1.21.4', state: 'updating', players: { on: 0, max: 30 }, tps: null, cpu: 0.22, ram: { used: 1.2, max: 4 }, disk: 2.1, port: 25569, host: 'atelier.craftarr.lan', biome: 'ocean', tech: 'riso', n: 5, java: 21, task: { label: 'Mise à jour Purpur 1.21.4 → 1.21.5', phase: 'Téléchargement des fichiers', p: 0.46, rate: '48,3 Mo/s', eta: '12 s' } },
    { slug: 'bmc4', name: 'Better MC 4', short: 'BMC4', kind: 'Modpack', source: 'CurseForge', pack: 'Better MC [FORGE] BMC4', version: '42', loader: 'Forge', loaderV: '47.3.0', mc: '1.20.1', state: 'crashed', players: { on: 0, max: 12 }, tps: null, cpu: 0, ram: { used: 0, max: 8 }, disk: 14.9, port: 25570, host: 'bmc4.craftarr.lan', biome: 'snow', tech: 'halftone', n: 6, java: 17, crash: { code: 137, reason: 'Mémoire insuffisante (OOM)', ago: 'il y a 12 min', hint: 'Le tas Java (8 Go) a atteint la limite du conteneur. Passez à 10 Go ou réduisez la distance de vue (12 → 8).' } },
  ];
  C.byslug = (s) => C.SERVERS.find((x) => x.slug === s);

  /* Historique 24 h (1 point / 20 min) pour les graphiques. */
  C.series = (slug, kind) => {
    const r = rng(hash(slug + kind)); const out = [];
    for (let i = 0; i < 72; i++) {
      const hr = (i / 3 + 14) % 24; const evening = Math.max(0, Math.sin(((hr - 12) / 12) * Math.PI));
      if (kind === 'players') out.push(Math.max(0, Math.round(evening * 11 + r() * 3 - 1)));
      else if (kind === 'tps') out.push(Math.min(20, 19.2 + r() * 0.8 - (r() < 0.05 ? 3 + r() * 4 : 0)));
      else out.push(0.2 + evening * 0.4 + r() * 0.12);
    }
    return out;
  };

  const NAMES = ['Aldric_', 'nyxelle', 'Koba', 'MarieCurieuse', 'Tuxedo_Pingu', 'z3phyr', 'LeBucheron', 'creeperkiller09', 'Hanae', 'Oxyde', 'pixel_paul', 'Vaelin', 'Brindille', 'Sork', 'Mathou', 'grumly', 'Ilyes_B', 'Capucine', 'NotchFan42', 'Elowen', 'Tidal', 'KrakenPapa', 'Juju', 'ferraille'];
  C.PLAYERS = NAMES.map((name, i) => {
    const r = rng(hash(name));
    return {
      name, uuid: (hash(name).toString(16) + 'a3f2c91e').slice(0, 8) + '-…',
      online: i < 7, since: i < 7 ? ['3 min', '18 min', '41 min', '1 h 12', '1 h 40', '2 h 05', '2 h 51'][i] : null,
      ping: i < 7 ? Math.round(18 + r() * 90) : null,
      total: Math.round(4 + r() * 210) + ' h', last: i < 7 ? 'maintenant' : ['hier', 'il y a 2 j', 'il y a 5 j', 'il y a 3 sem.', 'il y a 2 mois'][i % 5],
      op: i === 0 || i === 5, whitelisted: i < 18, banned: i === 22, dim: ['Overworld', 'Nether', 'Overworld', 'The End', 'Overworld', 'Overworld', 'Mining Dim.'][i % 7],
      pos: i < 7 ? `${Math.round((r() - 0.5) * 6000)}, ${Math.round(60 + r() * 60)}, ${Math.round((r() - 0.5) * 6000)}` : null,
    };
  });

  const MODS = ['Applied Energistics 2', 'Mekanism', 'Mekanism Generators', 'Mekanism Tools', 'Create', 'Create: Enchantment Industry', 'Ars Nouveau', 'Botania', 'Thermal Expansion', 'Thermal Foundation', 'Thermal Dynamics', 'Industrial Foregoing', 'Refined Storage', 'Pipez', 'Sophisticated Backpacks', 'Sophisticated Storage', 'Productive Bees', 'Mystical Agriculture', 'Mystical Agradditions', 'Apotheosis', 'Apothic Attributes', 'Ars Elemental', 'Occultism', 'Evilcraft', 'Powah!', 'Extreme Reactors', 'Bigger Reactors', 'Immersive Engineering', 'Silent Gear', 'Tinkers\' Construct', 'Twilight Forest', 'The Aether', 'Blue Skies', 'Deeper and Darker', 'Ad Astra', 'Oritech', 'Modern Industrialization', 'Functional Storage', 'Iron Chests', 'Iron Furnaces', 'Storage Drawers', 'Tom\'s Simple Storage', 'Laser IO', 'Flux Networks', 'XNet', 'RFTools Base', 'RFTools Builder', 'RFTools Utility', 'Integrated Dynamics', 'Integrated Tunnels', 'Cyclic', 'Draconic Evolution', 'Forbidden & Arcanus', 'Hostile Neural Networks', 'Ender IO', 'Justice Dire Things', 'Building Gadgets 2', 'Mining Gadgets', 'Chisel & Bits', 'Rechiseled', 'Macaw\'s Bridges', 'Macaw\'s Doors', 'Macaw\'s Roofs', 'Supplementaries', 'Quark', 'Farmer\'s Delight', 'Cooking for Blockheads', 'Pam\'s HarvestCraft 2', 'Croptopia', 'Waystones', 'Xaero\'s Minimap', 'Xaero\'s World Map', 'FTB Chunks', 'FTB Quests', 'FTB Teams', 'FTB Ultimine', 'FTB Ranks', 'Just Enough Items', 'Jade', 'Jade Addons', 'Patchouli', 'Curios API', 'GeckoLib', 'Architectury API', 'Cloth Config API', 'Kotlin for Forge', 'Balm', 'Bookshelf', 'Citadel', 'Moonlight Lib', 'Puzzles Lib', 'Collective', 'Placebo', 'Zeta', 'Resourceful Lib', 'Resourceful Config', 'Iceberg', 'Prism', 'Glodium', 'Lodestone', 'Searchables', 'Athena', 'TerraBlender', 'Biomes O\' Plenty', 'Oh The Biomes We\'ve Gone', 'Regions Unexplored', 'YUNG\'s Better Dungeons', 'YUNG\'s Better Mineshafts', 'YUNG\'s Better Strongholds', 'YUNG\'s API', 'Repurposed Structures', 'When Dungeons Arise', 'Alex\'s Mobs', 'Alex\'s Caves', 'Mowzie\'s Mobs', 'Artifacts', 'Cataclysm', 'L_Ender\'s Cataclysm', 'Ice and Fire', 'Productive Trees', 'Allthemodium', 'AllTheOres', 'AllTheTweaks', 'AllTheCompressed', 'All the Arcanist Gear', 'ModernFix', 'FerriteCore', 'Spark', 'Chunky', 'Clumps', 'Get It Together, Drops!', 'Fast Leaf Decay', 'Fast Workbench', 'Fast Furnace', 'Polymorph', 'Corpse', 'Gravestone', 'Pick Up Notifier', 'Trash Cans', 'Torchmaster', 'Utilitarian', 'Utility Belt', 'Simple Magnets', 'Elevator Mod', 'Fluxlike', 'Entangled', 'Comforts', 'Sleeping Bags', 'Dark Mode Everywhere', 'Configured', 'Catalogue', 'Controlling', 'Mouse Tweaks', 'Inventory Profiles Next', 'AppleSkin', 'Enchantment Descriptions', 'Enchanting Infuser', 'Easy Anvils', 'Easy Magic', 'Paraglider', 'Sophisticated Core', 'KubeJS', 'Rhino', 'LootJS', 'MoreJS', 'ProbeJS', 'Almost Unified', 'Polymorphic Energistics', 'AE2 Wireless Terminals', 'AE2 Things', 'ExtendedAE', 'Mega Cells', 'Applied Flux', 'Applied Botanics', 'Applied Mekanistics', 'Mob Grinding Utils', 'Ender Storage', 'Tesseract', 'Personal Mobs', 'Domum Ornamentum', 'Structurize', 'MineColonies', 'Blockui', 'Little Logistics', 'Steam \'n\' Rails', 'Create Crafts & Additions', 'Create Slice & Dice', 'Create Jetpack', 'Create: New Age', 'Create Stuff & Additions'];
  const AUTHORS = ['AlgorithmX2', 'aidancbrady', 'simibubi', 'baileyholl', 'Vazkii', 'TeamCoFH', 'Buuz135', 'raoulvdberge', 'p3pp3rf1y', 'JDKDigital', 'BlakeBr0', 'Shadows_of_Fire', 'klikli', 'McJty', 'TwilightForest', 'Benimatic', 'thedarkcolour', 'mezz', 'Snownee', 'TheIllusiveC4', 'Jaredlll08', 'shedaniel', 'AllTheMods', 'jt_prince', 'malte0811', 'TelepathicGrunt', 'YUNGNICKYOUNG', 'sbom_xela', 'Lucko', 'pop4959'];
  C.MODS = MODS.map((name, i) => {
    const r = rng(hash(name) + 7);
    const side = name.match(/Minimap|World Map|Jade|AppleSkin|Controlling|Mouse Tweaks|Dark Mode|Catalogue|Iceberg|Searchables|Enchantment Descriptions|Inventory Profiles/) ? 'client' : r() < 0.06 ? 'server' : 'both';
    const lib = /API|Lib|Core|Config|Kotlin|Balm|Bookshelf|Citadel|Placebo|Zeta|Prism|Glodium|Lodestone|Athena|Rhino|Resourceful|Blockui/.test(name);
    return { name, author: AUTHORS[hash(name) % AUTHORS.length], version: `${1 + Math.floor(r() * 12)}.${Math.floor(r() * 20)}.${Math.floor(r() * 30)}`, side, lib, size: (0.08 + r() * (lib ? 1.2 : 14)).toFixed(1).replace('.', ',') + ' Mo', enabled: !(i === 34 || i === 118), update: [1, 6, 15, 29, 40, 77, 88, 102, 150].includes(i) ? `${2 + Math.floor(r() * 9)}.${Math.floor(r() * 20)}.${Math.floor(r() * 30)}` : null, removedNext: name === 'Ad Astra' || name === 'Fluxlike', file: name.toLowerCase().replace(/[^a-z0-9]+/g, '-') + '.jar' };
  });

  /* Console : historique généré façon NeoForge. */
  C.makeLogs = (slug, count) => {
    const r = rng(hash(slug + 'logs')); const out = [];
    let t = 9 * 3600 + 12 * 60;
    const online = C.PLAYERS.slice(0, 7).map((p) => p.name);
    const chat = ['quelqu\'un a du fer ?', 'gg pour le réacteur', 'je relance la ME, ça lag', 'on fait le boss ce soir ?', 'qui a vidé mon coffre 😑', 'brb', 'le portail du Twilight est à 1200 -340', 'merci !!', 'les abeilles se multiplient trop', 'go nether', 'j\'ai trouvé un village de 3 cloches', 'craftarr a fait une sauvegarde, tkt'];
    const tpl = [
      [24, 'INFO', 'Server thread', 'minecraft/MinecraftServer', () => `<${online[Math.floor(r() * 7)]}> ${chat[Math.floor(r() * chat.length)]}`],
      [6, 'INFO', 'Server thread', 'minecraft/MinecraftServer', () => `${online[Math.floor(r() * 7)]} joined the game`],
      [5, 'INFO', 'Server thread', 'minecraft/MinecraftServer', () => `${online[Math.floor(r() * 7)]} left the game`],
      [4, 'INFO', 'Server thread', 'minecraft/MinecraftServer', () => `${online[Math.floor(r() * 7)]} has made the advancement [${['Diamonds!', 'Into Fire', 'We Need to Go Deeper', 'Hot Stuff', 'Cover Me with Diamonds', 'Monster Hunter'][Math.floor(r() * 6)]}]`],
      [7, 'WARN', 'Server thread', 'minecraft/MinecraftServer', () => `Can't keep up! Is the server overloaded? Running ${Math.round(2000 + r() * 3000)}ms or ${Math.round(40 + r() * 60)} ticks behind`],
      [9, 'INFO', 'Server thread', 'minecraft/MinecraftServer', () => `[Rcon: Saved the game]`],
      [5, 'INFO', 'Craftarr', 'craftarr/backup', () => `Sauvegarde incrémentale terminée · +${(r() * 90 + 4).toFixed(1)} Mo · save-off ${(0.2 + r() * 0.5).toFixed(1)} s`],
      [3, 'WARN', 'Server thread', 'ae2/GridNode', () => `Grid node tick took ${Math.round(40 + r() * 120)}ms at (${Math.round(r() * 2000)}, 64, ${Math.round(-r() * 2000)})`],
      [2, 'ERROR', 'Server thread', 'mekanism/Mekanism', () => `Error ticking block entity mekanism:digital_miner at (412, -12, 880): NullPointerException`],
      [3, 'INFO', 'Worker-Main-12', 'ftbchunks/FTBChunks', () => `Claimed ${Math.round(1 + r() * 8)} chunks for team "${['Les Ferrailleurs', 'Brindille & co', 'Oxyde Industries'][Math.floor(r() * 3)]}"`],
      [2, 'DEBUG', 'Netty Epoll Server IO #3', 'neoforge/NetworkRegistry', () => `Negotiated ${Math.round(40 + r() * 40)} payload channels with client`],
    ];
    const total = tpl.reduce((a, x) => a + x[0], 0);
    for (let i = 0; i < count; i++) {
      t += Math.floor(r() * 14); let k = r() * total, j = 0; while ((k -= tpl[j][0]) > 0) j++;
      const [, lvl, thread, src, f] = tpl[j];
      const hh = String(Math.floor(t / 3600) % 24).padStart(2, '0'), mm = String(Math.floor(t / 60) % 60).padStart(2, '0'), ss = String(t % 60).padStart(2, '0');
      out.push({ t: `${hh}:${mm}:${ss}`, lvl, thread, src, msg: f() });
    }
    C._logT = t; C._logR = r; C._logTpl = tpl; C._logTotal = total;
    return out;
  };

  C.BACKUPS = [
    { id: 'a91f2c03', when: 'Aujourd\'hui · 18:00', ago: 'il y a 38 min', trigger: 'Planifiée', added: '84,1 Mo', total: '6,84 Go', dur: '7,2 s', pause: '0,3 s', snap: true, off: true },
    { id: '7c2e8b19', when: 'Aujourd\'hui · 12:00', ago: 'il y a 6 h', trigger: 'Planifiée', added: '212 Mo', total: '6,81 Go', dur: '9,8 s', pause: '0,3 s', snap: true, off: true },
    { id: 'e04d77aa', when: 'Aujourd\'hui · 09:41', ago: 'il y a 9 h', trigger: 'Avant mise à jour', added: '31,4 Mo', total: '6,77 Go', dur: '5,1 s', pause: '0,2 s', snap: true, off: true },
    { id: '19be0f52', when: 'Aujourd\'hui · 06:00', ago: 'il y a 12 h', trigger: 'Planifiée', added: '58,0 Mo', total: '6,76 Go', dur: '6,4 s', pause: '0,3 s', snap: true, off: true },
    { id: '5530c1de', when: 'Hier · 23:12', ago: 'hier', trigger: 'Manuelle · Aldric_', added: '402 Mo', total: '6,74 Go', dur: '14,9 s', pause: '0,4 s', snap: true, off: true },
    { id: 'c8f0a6b7', when: 'Hier · 18:00', ago: 'hier', trigger: 'Planifiée', added: '96,6 Mo', total: '6,52 Go', dur: '7,9 s', pause: '0,3 s', snap: true, off: false },
    { id: '0b7d14e9', when: 'Lun. 2 déc. · 18:00', ago: 'il y a 6 j', trigger: 'Hebdomadaire', added: '1,21 Go', total: '6,31 Go', dur: '41 s', pause: '0,3 s', snap: true, off: true },
  ];

  C.ACTIVITY = [
    { day: 'Aujourd\'hui', items: [
      { icon: 'archive', tone: 'ok', text: '<b>All the Mods 10</b> · sauvegarde planifiée terminée (+84,1 Mo, pause 0,3 s)', who: 'Planificateur', at: '18:00', cat: 'backup' },
      { icon: 'alert', tone: 'err', text: '<b>Better MC 4</b> s’est arrêté de façon inattendue · code 137 (mémoire)', who: 'Docker', at: '18:26', cat: 'server' },
      { icon: 'download', tone: 'warn', text: '<b>Atelier Créatif</b> · mise à jour Purpur 1.21.5 en cours', who: 'alix', at: '18:35', cat: 'server' },
      { icon: 'players', tone: 'idle', text: '<b>Koba</b> a rejoint All the Mods 10', who: 'Joueurs', at: '18:33', cat: 'players' },
      { icon: 'moon', tone: 'sleep', text: '<b>Prominence II</b> mis en veille après 15 min sans joueur', who: 'Automatisation', at: '17:51', cat: 'server' },
      { icon: 'shield', tone: 'idle', text: 'Connexion de <b>alix</b> depuis 192.168.1.24 (2FA)', who: 'Sécurité', at: '17:40', cat: 'security' },
      { icon: 'content', tone: 'idle', text: '<b>All the Mods 10</b> · 3 configs modifiées (kubejs/server_scripts)', who: 'alix', at: '09:44', cat: 'server' },
      { icon: 'archive', tone: 'ok', text: '<b>All the Mods 10</b> · sauvegarde avant mise à jour (+31,4 Mo)', who: 'Craftarr', at: '09:41', cat: 'backup' },
    ] },
    { day: 'Hier', items: [
      { icon: 'archive', tone: 'ok', text: 'Copie hors site synchronisée · 5 serveurs · 1,84 Go transférés', who: 'restic', at: '23:30', cat: 'backup' },
      { icon: 'crown', tone: 'idle', text: '<b>z3phyr</b> promu opérateur sur All the Mods 10', who: 'Aldric_', at: '21:02', cat: 'players' },
      { icon: 'ban', tone: 'err', text: '<b>ferraille</b> banni de Survie Vanilla · « grief spawn »', who: 'alix', at: '20:15', cat: 'players' },
      { icon: 'play', tone: 'ok', text: '<b>Survie Vanilla</b> redémarré (redémarrage quotidien)', who: 'Planificateur', at: '05:00', cat: 'server' },
    ] },
  ];

  C.SCHEDULES = [
    { on: true, icon: 'archive', title: 'Sauvegarde incrémentale', when: 'Toutes les 6 h', cron: '0 */6 * * *', next: 'dans 5 h 22', last: 'OK · il y a 38 min' },
    { on: true, icon: 'restart', title: 'Redémarrage quotidien avec annonce', when: 'Chaque jour à 05:00 · annonce 5 min avant', cron: '0 5 * * *', next: 'demain 05:00', last: 'OK · aujourd’hui 05:00' },
    { on: true, icon: 'moon', title: 'Mise en veille automatique', when: 'Après 15 min sans joueur · réveil à la connexion', cron: 'événement', next: '—', last: 'jamais (joueurs présents)' },
    { on: true, icon: 'cloud', title: 'Copie hors site', when: 'Chaque nuit à 23:30', cron: '30 23 * * *', next: 'aujourd’hui 23:30', last: 'OK · hier 23:30' },
    { on: false, icon: 'send', title: 'Message « événement boss »', when: 'Samedi à 20:45', cron: '45 20 * * 6', next: 'désactivée', last: '—' },
  ];

  C.FILES = [
    { name: 'config', dir: true, n: 412 }, { name: 'defaultconfigs', dir: true, n: 38 }, { name: 'kubejs', dir: true, n: 61 }, { name: 'logs', dir: true, n: 14 }, { name: 'mods', dir: true, n: 214 }, { name: 'world', dir: true, n: 9 },
    { name: 'server.properties', size: '1,6 Ko', active: true }, { name: 'ops.json', size: '312 o' }, { name: 'whitelist.json', size: '1,9 Ko' }, { name: 'banned-players.json', size: '188 o' }, { name: 'user_jvm_args.txt', size: '402 o' }, { name: 'eula.txt', size: '158 o' },
  ];
  C.PROPS = `#Minecraft server properties
#Gérées par Craftarr — les clés marquées ⚑ sont pilotées depuis Réglages
allow-flight=true
difficulty=normal
enable-command-block=false
enable-rcon=true
gamemode=survival
level-name=world
level-seed=-4172144997902289642
max-players=20
max-tick-time=180000
motd=\\u00a76All the Mods 10 \\u00a77\\u2014 \\u00a7fsaison 3
online-mode=true
pvp=false
simulation-distance=8
spawn-protection=0
sync-chunk-writes=false
view-distance=10
white-list=true`;

  C.PACKS = [
    { name: 'All the Mods 10', by: 'ATMTeam', dl: '6,1 M', mc: '1.21.1', loader: 'NeoForge', mods: 452, biome: 'jungle', tech: 'halftone', cached: 0.93 },
    { name: 'Craftoria', by: 'TheLilly', dl: '1,2 M', mc: '1.21.1', loader: 'NeoForge', mods: 318, biome: 'plains', tech: 'riso', cached: 0.71 },
    { name: 'Vault Hunters 3rd Edition', by: 'iskall85', dl: '9,8 M', mc: '1.18.2', loader: 'Forge', mods: 214, biome: 'end', tech: 'scanline', cached: 0.12 },
    { name: 'Cobblemon Official', by: 'Cobblemon', dl: '3,4 M', mc: '1.21.1', loader: 'Fabric', mods: 91, biome: 'plains', tech: 'halftone', cached: 0.4 },
    { name: 'FTB Evolution', by: 'FTB', dl: '2,6 M', mc: '1.21.1', loader: 'NeoForge', mods: 298, biome: 'ocean', tech: 'dither', cached: 0.66 },
    { name: 'DawnCraft', by: 'DawnTeam', dl: '2,1 M', mc: '1.18.2', loader: 'Forge', mods: 228, biome: 'snow', tech: 'hatch', cached: 0.08 },
  ];
})(window.C);
