/** Nombre à décimales fixes, écrit selon la langue. */
export const dec = (v: number, d = 1) => v.toLocaleString('fr-FR', { minimumFractionDigits: d, maximumFractionDigits: d, useGrouping: false });
