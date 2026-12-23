/* Préférences d'affichage de ce navigateur : thème, animations, palette, langue, barre latérale. Appliquées avant
   le premier rendu par public/theme.js, qui lit les mêmes clés. */
import { createSignal } from 'solid-js';
import { crossfade } from '../motion/layout';

const read = (k: string) => { try { return localStorage.getItem(`craftarr.${k}`) ?? ''; } catch { return ''; } };
const write = (k: string, v: string) => { try { if (v) localStorage.setItem(`craftarr.${k}`, v); else localStorage.removeItem(`craftarr.${k}`); } catch { /* stockage indisponible */ } };
const root = document.documentElement;
const light = matchMedia('(prefers-color-scheme: light)');

export type Theme = 'system' | 'dark' | 'light';
const [themeS, setThemeS] = createSignal<Theme>((['dark', 'light'].includes(read('theme')) ? read('theme') : 'system') as Theme);
export const theme = themeS;
const [dark, setDark] = createSignal(root.dataset.theme !== 'light');
export { dark };
const paint = () => {
  const d = themeS() === 'system' ? !light.matches : themeS() === 'dark';
  root.dataset.theme = d ? 'dark' : 'light';
  setDark(d);
};
light.addEventListener('change', () => crossfade(paint));
export function setTheme(t: Theme) { setThemeS(t); write('theme', t === 'system' ? '' : t); crossfade(paint); }

/** Animations : celles du système, ou réduites partout. */
const [motionS, setMotionS] = createSignal(read('motion') === 'off');
export const calm = motionS;
export function setCalm(on: boolean) {
  setMotionS(on);
  write('motion', on ? 'off' : '');
  if (on) root.dataset.motion = 'off'; else delete root.dataset.motion;
}

/** Palette lisible sans distinguer le rouge du vert. */
const [cvdS, setCvdS] = createSignal(read('palette') === 'cvd');
export const cvd = cvdS;
export function setCvd(on: boolean) {
  setCvdS(on);
  write('palette', on ? 'cvd' : '');
  crossfade(() => { if (on) root.dataset.palette = 'cvd'; else delete root.dataset.palette; });
}

/** Barre latérale réduite aux icônes. */
const [slimS, setSlimS] = createSignal(read('side') === 'slim');
export const slim = slimS;
export function setSlim(on: boolean) { setSlimS(on); write('side', on ? 'slim' : ''); }

/** Langue de l'interface : chacune a ses propres fichiers, choisis par le serveur d'après ce cookie (à défaut, d'après le navigateur). */
export const lang = __EN__ ? 'en' : 'fr';
export function setLang(l: 'fr' | 'en') {
  document.cookie = `craftarr_lang=${l}; path=/; max-age=31536000; samesite=lax`;
  location.reload();
}
