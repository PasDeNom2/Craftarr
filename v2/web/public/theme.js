/* Applique avant le premier rendu les préférences d'affichage mémorisées (voir src/lib/prefs.ts). */
(function () {
  try {
    var d = document.documentElement, g = function (k) { return localStorage.getItem('craftarr.' + k); };
    var t = g('theme');
    if (t !== 'light' && t !== 'dark') t = matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark';
    d.dataset.theme = t;
    if (g('motion') === 'off') d.dataset.motion = 'off';
    if (g('palette') === 'cvd') d.dataset.palette = 'cvd';
  } catch (e) {}
})();
