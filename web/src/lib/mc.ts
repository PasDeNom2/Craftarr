/* Connaissances de Minecraft utiles à la console : commandes proposées, codes couleur, erreurs connues. */
import type { components } from '../api/schema';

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

// mod : le serveur suit aussi ces erreurs et sait quels mods sont en cause (issueText) ; ici, seule la ligne est expliquée
const RULES: { re: RegExp; skip?: RegExp; mod?: boolean; hint: (m: RegExpExecArray) => string }[] = [
  { mod: true, re: /UnsupportedClassVersionError(?:.*class file version (\d+)\.0)?/, hint: (m) => {
    const java = { 61: 17, 65: 21, 69: 25 }[m[1] ?? ''];
    return java ? `Mauvaise version de Java : un mod exige Java ${java}. Retirez-le, ou choisissez une version de Minecraft qui l’utilise.` : 'Mauvaise version de Java : un mod demande une version plus récente que celle du serveur.';
  } },
  { mod: true, re: /Missing or unsupported mandatory dependencies/i, hint: () => 'Un mod manque ou n’est pas dans la bonne version. L’espace Contenu liste les dépendances manquantes.' },
  { mod: true, re: /Found duplicate mods|Duplicate mods found|DuplicateModsFoundException|Mod ID .* is provided by multiple/i, hint: () => 'Le même mod est présent en double. Retirez l’ancien fichier dans l’espace Contenu.' },
  { mod: true, re: /Incompatible mods? (?:found|set)|requires .* which is missing/i, skip: /\b(recommends|suggests)\b/i, hint: () => 'Un mod requis manque ou n’est pas dans la bonne version : la ligne indique lequel.' },
  { mod: true, re: /MixinApplyError|Caused by: \S*InvalidInjectionException|Mixin apply(?: for mod \S+)? failed/, skip: /\/WARN\]/, hint: () => 'Conflit entre deux mods. C’est souvent un mod ajouté à la main, ou une version que le modpack ne prévoit pas.' },
  { re: /OutOfMemoryError|Could not reserve enough space for .* object heap/, hint: () => 'Mémoire insuffisante. Augmentez la mémoire du serveur dans ses réglages.' },
  { re: /FAILED TO BIND TO PORT|Address already in use/i, hint: () => 'Port déjà utilisé par un autre programme. Changez-le dans les réglages du serveur.' },
  { mod: true, re: /Failed to create mod instance|has failed to load correctly|Could not execute entrypoint stage/, hint: () => 'Ce mod n’arrive pas à se charger sur le serveur.' },
  { re: /Failed to (?:download|install) .*(?:neoforge|forge|fabric)|Failed to run (?:neo)?forge installer/i, hint: () => 'L’installation du loader a échoué, souvent à cause du réseau. Redémarrez le serveur pour réessayer.' },
];

/** Explication d'une ligne de console, si l'erreur est connue ; mod : le serveur en nomme les mods de son côté. */
export function diagnose(raw: string): { text: string; mod: boolean } | undefined {
  for (const r of RULES) {
    const m = r.re.exec(raw);
    if (m && !r.skip?.test(raw)) return { text: r.hint(m), mod: !!r.mod };
  }
  return undefined;
}

export type Issue = components['schemas']['Issue'];
type ModRef = components['schemas']['ModRef'];

/** « Nom (fichier.jar) », au mieux de ce qui est connu. */
const modName = (m: ModRef) => {
  const n = m.name || m.id;
  return n && m.file ? `${n} (${m.file})` : n || m.file || '';
};
const names = (l: ModRef[] | null | undefined) => {
  const all = [...new Set((l ?? []).map(modName).filter(Boolean))];
  return all.length > 8 ? [...all.slice(0, 8), '…'].join(', ') : all.join(', ');
};

/** Ce qu'un mod peut exiger sans que ce soit un mod : le jeu et son loader (diag.Platform). */
const PLATFORMS = new Set(['minecraft', 'fabricloader', 'quilt_loader', 'forge', 'neoforge']);

/** Phrase d'un problème trouvé par le serveur dans la console, avec les mods concernés. */
export function issueText(i: Issue): string {
  const l = names(i.mods), many = (i.mods?.length ?? 0) > 1;
  switch (i.kind) {
    case 'disabled': return many ? `Mods désactivés par Craftarr, car ils ne fonctionnent que dans le jeu et empêchaient le démarrage : ${l}.` : `Mod désactivé par Craftarr, car il ne fonctionne que dans le jeu et empêchait le démarrage : ${l}.`;
    case 'client': return many ? `Ces mods ne fonctionnent que dans le jeu, pas sur un serveur : ${l}. Désactivez-les dans l’espace Contenu.` : `Ce mod ne fonctionne que dans le jeu, pas sur un serveur : ${l}. Désactivez-le dans l’espace Contenu.`;
    case 'missing': {
      const p = PLATFORMS.has(i.needs?.[0]?.id ?? '') ? i.needs![0]!.name : '';
      if (p) return many ? `Ces mods ne sont pas faits pour cette version de ${p} : ${l}. Retirez-les, ou choisissez la bonne version dans l’espace Contenu.` : `Ce mod n’est pas fait pour cette version de ${p} : ${l}. Retirez-le, ou choisissez la bonne version dans l’espace Contenu.`;
      return `${names(i.needs)} manque ou n’est pas dans la bonne version. Demandé par : ${l}. L’espace Contenu peut l’ajouter.`;
    }
    case 'conflict': return `Ces mods sont incompatibles entre eux : ${l}. Retirez l’un des deux.`;
    case 'duplicate': return `Le même mod est présent en double : ${l}. Retirez l’ancien fichier dans l’espace Contenu.`;
    case 'java': return l ? `Java ${i.java ?? ''} est exigé par : ${l}. Retirez ce mod, ou choisissez une version de Minecraft qui l’utilise.` : `Un mod exige Java ${i.java ?? ''}. Retirez-le, ou choisissez une version de Minecraft qui l’utilise.`;
    case 'mixin': return `Conflit avec un autre mod ou avec cette version du jeu : ${l}. C’est souvent un mod ajouté à la main.`;
    default: return many ? `Ces mods n’arrivent pas à se charger : ${l}. La console en donne la raison.` : `Ce mod n’arrive pas à se charger : ${l}. La console en donne la raison.`;
  }
}
