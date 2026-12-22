/** @type {import('tailwindcss').Config} */
// Toutes les couleurs pointent vers les variables CSS de src/index.css :
// changer de thème (data-theme) change réellement toute l'interface.
// Les variables --*-rgb contiennent des virgules (« 255, 255, 255 ») : seule la forme rgba(…, alpha)
// est valide. Avec « rgb(… / alpha) », le navigateur ignorait la couleur (bordures blanches, états gris).
const rgbVar = (name) => `rgba(var(${name}), <alpha-value>)`;
// Couleur unie acceptant une opacité (bg-surface-2/60, border-line/60…)
const solidVar = (name) => `color-mix(in srgb, var(${name}) calc(<alpha-value> * 100%), transparent)`;

module.exports = {
  content: ['./index.html', './src/**/*.{js,jsx,ts,tsx}'],
  theme: {
    extend: {
      colors: {
        bg: { DEFAULT: solidVar('--bg'), 2: solidVar('--bg-2') },
        surface: { DEFAULT: solidVar('--surface'), 2: solidVar('--surface-2'), 3: solidVar('--surface-3') },
        fg: { DEFAULT: 'var(--fg)', 2: 'var(--fg-2)', 3: 'var(--fg-3)' },
        line: { DEFAULT: solidVar('--line'), strong: solidVar('--line-strong') },
        // Voile neutre qui suit le thème : blanc en sombre, noir en clair (bg-tint/[0.06]…)
        tint: rgbVar('--tint-rgb'),
        // Couleur inverse du texte (texte posé sur un fond --fg)
        inverse: 'var(--inverse)',
        accent: { DEFAULT: 'var(--accent)', hover: 'var(--accent-hover)', ink: 'var(--accent-ink)' },
        success: rgbVar('--success-rgb'),
        danger: rgbVar('--danger-rgb'),
        warn: rgbVar('--warn-rgb'),
        info: rgbVar('--info-rgb'),
        purple: rgbVar('--purple-rgb'),
        orange: rgbVar('--orange-rgb'),
      },
      fontFamily: {
        sans: ['Geist', 'Inter', 'system-ui', 'sans-serif'],
        mono: ['"Geist Mono"', '"JetBrains Mono"', 'Consolas', 'monospace'],
      },
      borderRadius: {
        xl: '10px',
        '2xl': '12px',
        '3xl': '16px',
      },
    },
  },
  plugins: [],
};
