import { defineConfig, type Plugin } from 'vite';
import solid from 'vite-plugin-solid';
import { english } from './i18n.mjs';
import { brotliCompressSync, gzipSync, constants } from 'node:zlib';

/* Pré-compression brotli + gzip des fichiers produits : le binaire Go sert directement la bonne variante,
   sans compresser à la volée (0 CPU par requête). */
function precompress(): Plugin {
  return {
    name: 'craftarr-precompress',
    apply: 'build',
    enforce: 'post',
    // en tout dernier : Vite écrit encore dans les fichiers (préchargements) à l'étape précédente
    generateBundle: { order: 'post', handler(_opts, bundle) {
      for (const [name, f] of Object.entries(bundle)) {
        if (!/\.(js|css|html|svg|json)$/.test(name)) continue; // les polices woff/woff2 sont déjà compressées
        const src = f.type === 'chunk' ? Buffer.from(f.code) : Buffer.from(f.source as Uint8Array | string);
        if (src.length < 1024) continue;
        this.emitFile({ type: 'asset', fileName: name + '.br', source: brotliCompressSync(src, { params: { [constants.BROTLI_PARAM_QUALITY]: 11 } }) });
        this.emitFile({ type: 'asset', fileName: name + '.gz', source: gzipSync(src, { level: 9 }) });
      }
    } },
  };
}

/* Deux interfaces : `vite build` (français), puis `vite build --mode en` (anglais, ajoutée au même dossier). */
export default defineConfig(({ mode }) => ({
  plugins: [mode === 'en' && english(), solid(), precompress()],
  define: { __EN__: JSON.stringify(mode === 'en') },
  server: {
    port: 5173,
    // en développement, l'API Go tourne à côté (CRAFTARR_ADDR=127.0.0.1:8080)
    proxy: { '/api': { target: 'http://127.0.0.1:8080', ws: true } },
  },
  build: {
    target: 'es2022',
    outDir: 'dist',
    emptyOutDir: mode !== 'en',
    assetsInlineLimit: 0, // aucune donnée en ligne : compatible avec la CSP stricte
    modulePreload: { polyfill: false },
    reportCompressedSize: true,
  },
}));
