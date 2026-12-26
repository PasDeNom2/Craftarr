/* Traduction à la compilation. Les sources sont en français ; `vite build --mode en` produit une seconde interface où
   chaque texte présent dans src/i18n/en.json est remplacé. Rien n'est chargé ni calculé en plus dans le navigateur.
   `node i18n.mjs` liste les textes qui n'ont pas encore de traduction.

   Un texte à trous s'écrit « {0} serveur{1} » : gabarits `${n} serveur${s}` comme texte JSX mêlé d'expressions ou de balises. */
import ts from 'typescript';
import { readFileSync, readdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';

const here = fileURLToPath(new URL('.', import.meta.url));
const letters = /\p{L}/u;
const decode = (s) => s.replace(/&nbsp;/g, '\u00a0').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&amp;/g, '&');
const jsxEsc = (s) => s.replace(/[{}<>&]/g, (c) => `&#${c.charCodeAt(0)};`);
const attrEsc = (s) => s.replace(/&/g, '&amp;').replace(/"/g, '&quot;');
/** Blancs d'un texte JSX : une ligne coupée ne compte pas. */
const cook = (s) => {
  const l = s.split('\n');
  return decode(l.map((x, i) => { let y = x; if (i) y = y.trimStart(); if (i < l.length - 1) y = y.trimEnd(); return y; }).filter((x) => x).join(' '));
};

/** Remplace les textes de `code` ; `look(clé, sorte)` renvoie la traduction ou undefined. */
export function rewrite(code, file, look) {
  const sf = ts.createSourceFile(file, code, ts.ScriptTarget.Latest, true, file.endsWith('x') ? ts.ScriptKind.TSX : ts.ScriptKind.TS);
  /** Code du nœud, traduit : les remplacements des enfants sont appliqués de droite à gauche. */
  const render = (from, to, nodes) => {
    const ed = [];
    nodes.forEach((n) => visit(n, ed));
    ed.sort((a, b) => b.s - a.s);
    let out = code.slice(from, to);
    for (const e of ed) out = out.slice(0, e.s - from) + e.t + out.slice(e.e - from);
    return out;
  };
  const one = (n) => render(n.getStart(sf), n.end, [n]);
  const fill = (tr, lit, hole) => tr.split(/(\{\d+\})/).map((p, i) => (i % 2 ? hole(Number(p.slice(1, -1))) : lit(p))).join('');

  const accord = (k) => ts.isJsxExpression(k) && k.expression && ts.isConditionalExpression(k.expression) && ts.isStringLiteral(k.expression.whenTrue) && /^\p{L}{1,3}$/u.test(k.expression.whenTrue.text) && k.expression.whenFalse.getText(sf) === "''";

  function jsxChildren(n, ed) {
    const kids = n.children;
    const has = (k) => ts.isJsxText(k) && cook(k.text).trim();
    const a = kids.findIndex(has);
    if (a < 0) return kids.forEach((k) => visit(k, ed));
    let b = kids.length - 1;
    while (!has(kids[b])) b--;
    // « connecté{n > 1 ? 's' : ''} » : l'accord final fait partie du texte, l'anglais n'en a pas toujours
    if (b + 1 < kids.length && /\p{L}$/u.test(cook(kids[b].text)) && accord(kids[b + 1])) b++;
    kids.forEach((k, i) => { if (i < a || i > b) visit(k, ed); });
    const holes = [];
    let key = '';
    for (const k of kids.slice(a, b + 1)) {
      if (ts.isJsxText(k)) key += cook(k.text);
      else { key += `{${holes.length}}`; holes.push(k); }
    }
    key = key.trim();
    const first = kids[a].text, last = kids[b].text ?? '';
    const s = kids[a].pos + (first.length - first.trimStart().length), e = kids[b].end - (last.length - last.trimEnd().length);
    const tr = letters.test(key.replace(/\{\d+\}/g, '')) ? look(key, 'jsx') : undefined;
    if (tr === undefined) return kids.slice(a, b + 1).forEach((k) => visit(k, ed));
    ed.push({ s, e, t: fill(tr, jsxEsc, (i) => one(holes[i])) });
  }

  function visit(n, ed) {
    if (ts.isImportDeclaration(n) || ts.isExportDeclaration(n) || ts.isTypeNode(n) || ts.isInterfaceDeclaration(n) || ts.isTypeAliasDeclaration(n)) return;
    // pluriel : « n > 1 » en français, « n !== 1 » en anglais
    if (ts.isConditionalExpression(n) && ts.isBinaryExpression(n.condition) && n.condition.operatorToken.kind === ts.SyntaxKind.GreaterThanToken
      && n.condition.right.getText(sf) === '1' && ts.isStringLiteral(n.whenTrue) && ts.isStringLiteral(n.whenFalse) && !n.whenFalse.text && look('', 'plural') !== undefined)
      ed.push({ s: n.condition.operatorToken.getStart(sf), e: n.condition.operatorToken.end, t: '!==' });
    if (ts.isJsxElement(n) || ts.isJsxFragment(n)) {
      if (ts.isJsxElement(n)) visit(n.openingElement, ed);
      return jsxChildren(n, ed);
    }
    if (ts.isStringLiteral(n) || ts.isNoSubstitutionTemplateLiteral(n)) {
      const p = n.parent;
      if ((ts.isPropertyAssignment(p) && p.name === n) || ts.isElementAccessExpression(p) || ts.isTaggedTemplateExpression(p)) return;
      const attr = ts.isJsxAttribute(p) ? p.name.getText(sf) : '';
      if (attr === 'class' || attr === 'href' || attr === 'id' || attr === 'for') return;
      const tr = letters.test(n.text) ? look(n.text, attr ? 'attr:' + attr : 'str', n) : undefined;
      if (tr !== undefined) ed.push({ s: n.getStart(sf), e: n.end, t: attr ? `"${attrEsc(tr)}"` : JSON.stringify(tr) });
      return;
    }
    if (ts.isTemplateExpression(n) && !ts.isTaggedTemplateExpression(n.parent)) {
      let key = n.head.text;
      n.templateSpans.forEach((s, i) => { key += `{${i}}${s.literal.text}`; });
      const tr = letters.test(key.replace(/\{\d+\}/g, '')) ? look(key, 'tpl', n) : undefined;
      if (tr !== undefined) {
        const q = (s) => s.replace(/[`\\]|\$\{/g, '\\$&').replace(/\n/g, '\\n');
        ed.push({ s: n.getStart(sf), e: n.end, t: '`' + fill(tr, q, (i) => '${' + one(n.templateSpans[i].expression) + '}') + '`' });
        return;
      }
    }
    ts.forEachChild(n, (c) => visit(c, ed));
  }
  return render(0, code.length, [sf]);
}

const dict = () => JSON.parse(readFileSync(join(here, 'src/i18n/en.json'), 'utf8'));

/** Greffon Vite de l'interface anglaise. */
export function english() {
  const en = dict();
  return {
    name: 'craftarr-english',
    enforce: 'pre',
    transform(code, id) {
      if (!/\/src\/.*\.tsx?$/.test(id) || id.endsWith('.d.ts')) return;
      return { code: rewrite(code, id, (k, kind) => (kind === 'plural' ? '' : en[k])), map: null };
    },
    transformIndexHtml: (html) => html.replace('lang="fr"', 'lang="en"'),
    generateBundle: { order: 'post', handler(_o, bundle) { const f = bundle['index.html']; if (f) f.fileName = 'index.en.html'; } },
  };
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const en = dict(), seen = new Set(), miss = [];
  const french = /[àâçéèêëîïôûùœ’«»…]|\b(le|la|les|un|une|des|du|de|et|ou|au|en|par|pour|sur|dans|pas|ce|est|sont|vos|votre|sans|avec)\b/iu;
  for (const f of readdirSync(join(here, 'src'), { recursive: true })) {
    if (!/\.tsx?$/.test(f) || f.endsWith('.d.ts')) continue;
    rewrite(readFileSync(join(here, 'src', f), 'utf8'), f, (k, kind) => {
      if (kind === 'plural') return undefined;
      seen.add(k);
      const ui = kind === 'jsx' || /^attr:(aria-label|title|label|placeholder|hint|confirm|done|alt|text)$/.test(kind);
      if (en[k] === undefined && (ui || french.test(k) || /^\p{Lu}\p{Ll}/u.test(k)) && !/^\/?api\/|^\.\.\//.test(k)) miss.push([f, k]);
      return undefined;
    });
  }
  const uniq = [...new Map(miss.map((m) => [m[1], m])).values()];
  uniq.forEach(([f, k]) => console.log(`${f}\t${JSON.stringify(k)}`));
  // une traduction doit garder les mêmes trous, sauf les accords (« supprimé{2} » → « deleted ») ; une clé inutilisée est à retirer
  const holes = (s) => s.match(/\{\d+\}/g) ?? [];
  const kept = (k, v) => holes(v).every((h) => k.includes(h)) && holes(k).every((h) => v.includes(h) || /\p{L}$/u.test(k.split(h)[0]));
  const bad = Object.entries(en).filter(([k, v]) => !kept(k, v) && !v.startsWith(' ')), old = Object.keys(en).filter((k) => !seen.has(k));
  if (bad.length) console.log('trous différents :', bad.map((x) => x[0]));
  if (old.length) console.log('inutilisées :', old);
  if (process.argv.includes('--check') && (uniq.length || bad.length)) process.exit(1);
}
