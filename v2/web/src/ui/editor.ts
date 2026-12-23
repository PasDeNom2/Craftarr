/* Éditeur de texte (CodeMirror), chargé seulement à l'ouverture d'un fichier. Il vit dans un shadow root : ses
   styles passent par adoptedStyleSheets, la seule voie permise par la CSP (pas de <style> dans la page). */
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands';
import { HighlightStyle, StreamLanguage, bracketMatching, indentUnit, syntaxHighlighting, type StreamParser } from '@codemirror/language';
import { javascript, json } from '@codemirror/legacy-modes/mode/javascript';
import { properties } from '@codemirror/legacy-modes/mode/properties';
import { shell } from '@codemirror/legacy-modes/mode/shell';
import { toml } from '@codemirror/legacy-modes/mode/toml';
import { xml } from '@codemirror/legacy-modes/mode/xml';
import { yaml } from '@codemirror/legacy-modes/mode/yaml';
import { highlightSelectionMatches, search, searchKeymap } from '@codemirror/search';
import { Compartment, EditorState } from '@codemirror/state';
import { EditorView, drawSelection, highlightActiveLine, highlightActiveLineGutter, keymap, lineNumbers } from '@codemirror/view';
import { tags as t } from '@lezer/highlight';

const MODES: [RegExp, StreamParser<unknown>][] = [
  [/\.(json5?|mcmeta)$/i, json], [/\.(js|zs|snbt)$/i, javascript], [/\.(ya?ml)$/i, yaml], [/\.toml$/i, toml],
  [/\.(properties|cfg|conf|ini|lang|secret)$/i, properties], [/\.sh$/i, shell], [/\.(xml|html)$/i, xml],
];

const colors = HighlightStyle.define([
  { tag: [t.comment, t.meta], color: 'var(--text-3)', fontStyle: 'italic' },
  { tag: [t.string, t.special(t.string)], color: 'var(--ok)' },
  { tag: [t.number, t.bool, t.null, t.atom], color: 'var(--warn)' },
  { tag: [t.propertyName, t.definition(t.variableName), t.attributeName], color: 'var(--info, var(--text))' },
  { tag: [t.keyword, t.heading, t.tagName], color: 'var(--signal)' },
]);

const theme = EditorView.theme({
  '&': { height: '100%', color: 'var(--text)', backgroundColor: 'transparent', fontSize: '12.5px' },
  '&.cm-focused': { outline: 'none' },
  '.cm-scroller': { fontFamily: 'var(--font-mono)', lineHeight: '20px', overflow: 'auto' },
  '.cm-gutters': { backgroundColor: 'transparent', color: 'var(--text-3)', border: '0' },
  '.cm-activeLine, .cm-activeLineGutter': { backgroundColor: 'var(--hover)' },
  '.cm-cursor': { borderLeftColor: 'var(--signal)' },
  '&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground': { background: 'var(--signal-soft, rgba(128,128,128,.35))' },
  '.cm-panels': { backgroundColor: 'var(--surface)', color: 'var(--text)', borderColor: 'var(--line)' },
  '.cm-searchMatch': { backgroundColor: 'rgba(255, 190, 60, .3)' },
  '.cm-textfield, .cm-button': { background: 'var(--surface-2, transparent)', color: 'var(--text)', border: '1px solid var(--line)', borderRadius: '6px', padding: '3px 8px' },
});

export type Editor = { set: (text: string, path: string, readOnly: boolean) => void; destroy: () => void };

export function createEditor(host: HTMLElement, label: string, onChange: (text: string) => void): Editor {
  const root = host.shadowRoot ?? host.attachShadow({ mode: 'open' });
  const lang = new Compartment(), lock = new Compartment();
  let quiet = false, current = '';
  const extensions = [
    lineNumbers(), history(), drawSelection(), bracketMatching(), highlightActiveLine(), highlightActiveLineGutter(), highlightSelectionMatches(),
    search({ top: true }), indentUnit.of('  '), keymap.of([...defaultKeymap, ...historyKeymap, ...searchKeymap, indentWithTab]),
    syntaxHighlighting(colors), theme, lang.of([]), lock.of([]), EditorView.contentAttributes.of({ 'aria-label': label }),
    EditorView.updateListener.of((u) => { if (u.docChanged && !quiet) onChange(u.state.doc.toString()); }),
  ];
  const view = new EditorView({ parent: root, root, state: EditorState.create({ doc: '', extensions }) });
  return {
    set(text, path, readOnly) {
      quiet = true;
      if (path !== current) {
        // autre fichier : historique d'annulation neuf
        current = path;
        view.setState(EditorState.create({ doc: text, extensions }));
        const mode = MODES.find(([re]) => re.test(path))?.[1];
        view.dispatch({ effects: lang.reconfigure(mode ? StreamLanguage.define(mode) : []) });
      } else if (view.state.doc.toString() !== text) {
        view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: text } });
      }
      view.dispatch({ effects: lock.reconfigure([EditorState.readOnly.of(readOnly), EditorView.editable.of(!readOnly)]) });
      quiet = false;
    },
    destroy: () => view.destroy(),
  };
}
