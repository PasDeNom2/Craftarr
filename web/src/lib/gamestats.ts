/* Noms du jeu et mesures, communs à la fiche et à l'historique d'un joueur. */
export const nb = (v: number) => v.toLocaleString('fr-FR', { maximumFractionDigits: 1 });
/** « minecraft:diamond_sword » → « Diamond sword » : les noms du jeu restent en anglais. */
export const label = (id: string) => { const s = id.replace(/^[^:]+:/, '').replace(/.*\//, '').replace(/_/g, ' '); return s.charAt(0).toUpperCase() + s.slice(1); };
export const MODES = ['Survie', 'Créatif', 'Aventure', 'Spectateur'];
export const DIST: Record<string, string> = { walk: 'marche', sprint: 'course', crouch: 'accroupi', swim: 'nage', walk_under_water: 'sous l’eau', walk_on_water: 'sur l’eau', climb: 'escalade', fly: 'vol', aviate: 'élytres', fall: 'chute',
  boat: 'bateau', minecart: 'wagonnet', horse: 'cheval', pig: 'cochon', strider: 'arpenteur', happy_ghast: 'ghast joyeux' };
/** Autres compteurs du jeu, tels que lus dans les statistiques. */
export const COUNTERS: Record<string, string> = {
  jump: 'sauts', open_chest: 'coffres ouverts', open_barrel: 'tonneaux ouverts', open_enderchest: 'coffres de l’Ender ouverts', open_shulker_box: 'boîtes de Shulker ouvertes',
  trigger_trapped_chest: 'coffres piégés ouverts', animals_bred: 'animaux élevés', fish_caught: 'poissons pêchés', traded_with_villager: 'échanges avec des villageois', talked_to_villager: 'villageois abordés',
  sleep_in_bed: 'nuits au lit', enchant_item: 'objets enchantés', interact_with_furnace: 'fours utilisés', interact_with_blast_furnace: 'hauts fourneaux utilisés', interact_with_smoker: 'fumoirs utilisés',
  interact_with_crafting_table: 'établis utilisés', interact_with_anvil: 'enclumes utilisées', interact_with_brewingstand: 'alambics utilisés', interact_with_beacon: 'balises utilisées', inspect_hopper: 'entonnoirs ouverts',
  inspect_dispenser: 'distributeurs ouverts', inspect_dropper: 'droppers ouverts', play_record: 'disques joués', play_noteblock: 'blocs musicaux joués', tune_noteblock: 'blocs musicaux accordés',
  eat_cake_slice: 'parts de gâteau mangées', fill_cauldron: 'chaudrons remplis', use_cauldron: 'chaudrons utilisés', bell_ring: 'cloches sonnées', raid_trigger: 'raids déclenchés', raid_win: 'raids gagnés', target_hit: 'cibles touchées', pot_flower: 'fleurs mises en pot',
};
/** « 1 h 05 », « 12 min », « 40 s ». */
export function span(ms: number) {
  const s = Math.round(ms / 1000), m = Math.floor(s / 60);
  return s < 60 ? `${s} s` : m < 60 ? `${m} min` : `${Math.floor(m / 60)} h ${String(m % 60).padStart(2, '0')}`;
}
export const meters = (m: number) => (m < 1000 ? `${nb(m)} m` : `${nb(m / 1000)} km`);
