// Tailles et nombres affichés. Les unités suivent la langue de l'interface (« Go » en français, « GB » ailleurs).
const UNITS = { fr: ['o', 'Ko', 'Mo', 'Go', 'To'], ru: ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ'], uk: ['Б', 'КБ', 'МБ', 'ГБ', 'ТБ'] };
const DEFAULT_UNITS = ['B', 'KB', 'MB', 'GB', 'TB'];

let units = DEFAULT_UNITS;
/** Appelé par I18nProvider à chaque changement de langue. */
export function setFormatLang(lang) { units = UNITS[lang] || DEFAULT_UNITS; }

export const unitMB = () => units[2];
export const unitGB = () => units[3];

/** 1536 → « 1.5 Ko ». Une décimale au plus, sans zéro inutile. */
export function formatBytes(bytes) {
  let value = Number(bytes) || 0;
  let i = 0;
  while (value >= 1024 && i < units.length - 1) { value /= 1024; i++; }
  return `${+value.toFixed(i ? 1 : 0)} ${units[i]}`;
}

/** Mémoire en Mo → « 2.9 Go » ou « 512 Mo ». */
export const formatRam = mb => formatBytes((mb || 0) * 1024 * 1024);

/** 12 345 → « 12k », 3 400 000 → « 3.4M ». */
export function formatCount(n) {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`;
  if (n >= 1_000) return `${Math.round(n / 1_000)}k`;
  return String(n || 0);
}
