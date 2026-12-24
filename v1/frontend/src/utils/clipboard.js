/**
 * Copie un texte ; lève une erreur si c'est impossible. navigator.clipboard n'existe qu'en HTTPS ou
 * sur localhost : en http://192.168.x.x, tous les boutons « Copier » échouaient.
 */
export async function copyText(text) {
  if (navigator.clipboard?.writeText) {
    try { await navigator.clipboard.writeText(text); return; } catch { /* refusé : méthode classique */ }
  }
  const area = document.createElement('textarea');
  area.value = text;
  area.setAttribute('readonly', '');
  area.style.cssText = 'position:fixed;opacity:0';
  // Dans la fenêtre ouverte s'il y en a une : son piège à focus viderait la sélection
  (document.activeElement?.closest('[role="dialog"]') || document.body).appendChild(area);
  const previous = document.activeElement;
  area.select();
  const ok = document.execCommand('copy');
  area.remove();
  previous?.focus?.();
  if (!ok) throw new Error('copie impossible');
}
