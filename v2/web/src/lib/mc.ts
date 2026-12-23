/* Connaissances de Minecraft utiles à la console : commandes proposées, codes couleur, erreurs connues. */

/** Commandes de base : nom, puis forme des arguments (« joueur » déclenche la liste des connectés). */
export const COMMANDS: [string, string][] = [
  ['advancement', 'grant|revoke joueur …'], ['ban', 'joueur [raison]'], ['ban-ip', 'adresse'], ['banlist', ''], ['bossbar', 'add|remove|set …'],
  ['clear', 'joueur [objet]'], ['clone', 'début fin destination'], ['damage', 'joueur montant'], ['data', 'get|merge|modify …'], ['datapack', 'list|enable|disable'],
  ['defaultgamemode', 'survival|creative|adventure|spectator'], ['deop', 'joueur'], ['difficulty', 'peaceful|easy|normal|hard'], ['effect', 'give|clear joueur …'],
  ['enchant', 'joueur enchantement [niveau]'], ['execute', '…'], ['experience', 'add|set|query joueur …'], ['fill', 'début fin bloc'], ['forceload', 'add|remove|query'],
  ['function', 'nom'], ['gamemode', 'survival|creative|adventure|spectator joueur'], ['gamerule', 'règle [valeur]'], ['give', 'joueur objet [nombre]'], ['help', ''],
  ['kick', 'joueur [raison]'], ['kill', 'joueur'], ['list', ''], ['locate', 'structure|biome|poi …'], ['loot', '…'], ['me', 'action'], ['msg', 'joueur message'], ['op', 'joueur'],
  ['pardon', 'joueur'], ['pardon-ip', 'adresse'], ['particle', 'nom …'], ['playsound', 'son source joueur'], ['recipe', 'give|take joueur …'], ['reload', ''], ['ride', '…'],
  ['save-all', '[flush]'], ['save-off', ''], ['save-on', ''], ['say', 'message'], ['schedule', '…'], ['scoreboard', 'objectives|players …'], ['seed', ''], ['setblock', 'position bloc'],
  ['setidletimeout', 'minutes'], ['setworldspawn', '[position]'], ['spawnpoint', 'joueur [position]'], ['spectate', 'cible joueur'], ['spreadplayers', '…'], ['stop', ''],
  ['stopsound', 'joueur'], ['summon', 'entité [position]'], ['tag', 'joueur add|remove|list'], ['team', 'add|join|leave|list …'], ['teleport', 'joueur destination'], ['tellraw', 'joueur texte'],
  ['tick', 'query|rate|freeze|unfreeze'], ['time', 'set day|noon|night|midnight'], ['title', 'joueur title|subtitle|actionbar texte'], ['tp', 'joueur destination'], ['trigger', 'objectif'],
  ['weather', 'clear|rain|thunder'], ['whitelist', 'on|off|list|add|remove|reload'], ['worldborder', 'get|set|center …'], ['xp', 'add|set|query joueur …'],
];

export type Suggestion = { text: string; hint: string };

/** Propositions pour ce qui est tapé : commandes, puis arguments connus et joueurs connectés. */
export function suggest(input: string, players: string[]): Suggestion[] {
  const v = input.replace(/^\//, '');
  if (!v || v.endsWith('  ')) return [];
  const words = v.split(' ');
  if (words.length === 1) {
    const q = words[0]!.toLowerCase();
    return COMMANDS.filter(([c]) => c.startsWith(q) && c !== q).slice(0, 8).map(([c, h]) => ({ text: c, hint: h }));
  }
  const cmd = COMMANDS.find(([c]) => c === words[0]!.toLowerCase());
  if (!cmd) return [];
  const shape = cmd[1].split(' ')[words.length - 2] ?? '';
  const last = words.at(-1)!.toLowerCase(), head = words.slice(0, -1).join(' ');
  const opts = shape.replace(/[[\]]/g, '') === 'joueur' || shape === 'cible' ? [...players, '@a', '@p', '@r'] : shape.includes('|') ? shape.replace(/[[\]…]/g, '').split('|') : [];
  return opts.filter((o) => o.toLowerCase().startsWith(last) && o.toLowerCase() !== last).slice(0, 8).map((o) => ({ text: `${head} ${o}`, hint: '' }));
}

const COLORS: Record<string, string> = { 0: '000', 1: '00a', 2: '0a0', 3: '0aa', 4: 'a00', 5: 'a0a', 6: 'fa0', 7: 'aaa', 8: '555', 9: '55f', a: '5f5', b: '5ff', c: 'f55', d: 'f5f', e: 'ff5', f: 'fff' };

/** Découpe un texte sur ses codes « §x » : couleurs et styles rendus par des classes. */
export function styled(text: string): { t: string; c: string }[] {
  const out: { t: string; c: string }[] = [];
  let color = '', style = '';
  text.split(/§([0-9a-fk-or])/i).forEach((p, i) => {
    if (i % 2) {
      const k = p.toLowerCase();
      if (COLORS[k]) { color = `mc-${COLORS[k]}`; style = ''; }
      else if (k === 'r') { color = ''; style = ''; }
      else if (k === 'l') style += ' mc-b'; else if (k === 'o') style += ' mc-i'; else if (k === 'n') style += ' mc-u'; else if (k === 'm') style += ' mc-s';
    } else if (p) out.push({ t: p, c: (color + style).trim() });
  });
  return out;
}

const RULES: { re: RegExp; skip?: RegExp; hint: (m: RegExpExecArray) => string }[] = [
  { re: /UnsupportedClassVersionError(?:.*class file version (\d+)\.0)?/, hint: (m) => {
    const java = { 61: 17, 65: 21, 69: 25 }[m[1] ?? ''];
    return java ? `Mauvaise version de Java : un mod exige Java ${java}. Retirez-le, ou choisissez une version de Minecraft qui l’utilise.` : 'Mauvaise version de Java : un mod demande une version plus récente que celle du serveur.';
  } },
  { re: /Missing or unsupported mandatory dependencies|Mod loading has failed/i, hint: () => 'Un mod manque ou n’est pas dans la bonne version. L’espace Contenu liste les dépendances manquantes.' },
  { re: /Found duplicate mods|Duplicate mods found|DuplicateModsFoundException|Mod ID .* is provided by multiple/i, hint: () => 'Le même mod est présent en double. Retirez l’ancien fichier dans l’espace Contenu.' },
  { re: /Incompatible mods? (?:found|set)|requires .* which is missing/i, skip: /\b(recommends|suggests)\b/i, hint: () => 'Un mod requis manque ou n’est pas dans la bonne version : la ligne indique lequel.' },
  { re: /MixinApplyError|Caused by: \S*InvalidInjectionException|Mixin apply(?: for mod \S+)? failed/, skip: /\/WARN\]/, hint: () => 'Conflit entre deux mods. C’est souvent un mod ajouté à la main, ou une version que le modpack ne prévoit pas.' },
  { re: /OutOfMemoryError|Could not reserve enough space for .* object heap/, hint: () => 'Mémoire insuffisante. Augmentez la mémoire du serveur dans ses réglages.' },
  { re: /FAILED TO BIND TO PORT|Address already in use/i, hint: () => 'Port déjà utilisé par un autre programme. Changez-le dans les réglages du serveur.' },
  { re: /Attempted to load class net\/minecraft\/client|Dist\.CLIENT|invalid dist DEDICATED_SERVER/i, hint: () => 'Un mod fait pour le jeu seulement (affichage, shaders…) est installé sur le serveur. Retirez-le.' },
  { re: /Failed to (?:download|install) .*(?:neoforge|forge|fabric)|Failed to run (?:neo)?forge installer/i, hint: () => 'L’installation du loader a échoué, souvent à cause du réseau. Redémarrez le serveur pour réessayer.' },
];

/** Explication d'une ligne de console, si l'erreur est connue. */
export function diagnose(raw: string): string | undefined {
  for (const r of RULES) {
    const m = r.re.exec(raw);
    if (m && !r.skip?.test(raw)) return r.hint(m);
  }
  return undefined;
}
