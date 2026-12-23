import { reduced } from './engine';
import { pending } from '../api/client';

/** Changement de page ou d'onglet : le nouveau contenu apparaît une fois ses premières données reçues, d'un seul
 *  fondu, au lieu de montrer un instant ses listes vides. Au plus 450 ms, même si le serveur est lent. */
export function hold(el: HTMLElement) {
  const token = String(performance.now());
  el.dataset.hold = token;
  const start = performance.now();
  let idle = 0;
  const check = () => {
    if (el.dataset.hold !== token) return; // un autre changement a pris le relais
    idle = pending() ? 0 : idle + 1;
    if (idle < 3 && performance.now() - start < 450) { requestAnimationFrame(check); return; }
    delete el.dataset.hold;
    if (!reduced()) el.animate([{ opacity: 0 }, { opacity: 1 }], { duration: 200, easing: 'ease-out' });
  };
  if (document.hidden) { delete el.dataset.hold; return; } // pas d'images dans un onglet caché
  requestAnimationFrame(check);
}
