// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// The viewer's Markdown editor: CodeMirror 6 with the GFM Lezer parser,
// nested highlighting for fenced code (languages load on first use from
// their own chunks), list continuation, search, folding and multiple
// cursors. chrome.js imports this module the first time Edit is pressed
// and talks to it only through createEditor's handle.

import { Compartment, EditorSelection, EditorState, Prec, Text } from "@codemirror/state";
import {
  EditorView,
  crosshairCursor,
  drawSelection,
  dropCursor,
  highlightActiveLine,
  highlightActiveLineGutter,
  highlightSpecialChars,
  keymap,
  lineNumbers,
  rectangularSelection,
} from "@codemirror/view";
import { defaultKeymap, history, historyKeymap, indentWithTab } from "@codemirror/commands";
import {
  HighlightStyle,
  bracketMatching,
  foldable,
  foldedRanges,
  foldEffect,
  foldGutter,
  foldKeymap,
  forceParsing,
  indentOnInput,
  syntaxHighlighting,
  syntaxTree,
  unfoldEffect,
} from "@codemirror/language";
import { languages } from "@codemirror/language-data";
import { markdown, markdownLanguage } from "@codemirror/lang-markdown";
import { highlightSelectionMatches, searchKeymap, searchPanelOpen } from "@codemirror/search";
import { assignSectionKeys, foldSignature } from "../../viewer/section-identity.js";
import { closeBrackets, closeBracketsKeymap } from "@codemirror/autocomplete";
import { tags as t } from "@lezer/highlight";

const MONO = 'ui-monospace, SFMono-Regular, "SF Mono", Menlo, Consolas, "Liberation Mono", monospace';

// Colours follow the viewer's GitHub palette so the editor and the
// rendered page read as one product in either theme.
const palette = {
  light: {
    bg: "#ffffff",
    fg: "#1f2328",
    gutterBg: "#f6f8fa",
    gutterFg: "#8c959f",
    border: "#d1d9e0",
    // The active line is drawn over the selection layer, so it must be
    // translucent or it hides the selection on the cursor's line.
    activeLine: "rgba(208, 215, 222, 0.25)",
    activeGutter: "#f6f8fa",
    selection: "#b6d7ff",
    cursor: "#1f2328",
    match: "#fff8c5",
    heading: "#0550ae",
    emphasis: "#1f2328",
    link: "#0969da",
    url: "#57606a",
    code: "#953800",
    meta: "#6e7781",
    quote: "#57606a",
    keyword: "#cf222e",
    string: "#0a3069",
    number: "#0550ae",
    comment: "#6e7781",
    func: "#8250df",
    type: "#953800",
    invalid: "#cf222e",
  },
  dark: {
    bg: "#0d1117",
    fg: "#e6edf3",
    gutterBg: "#0d1117",
    gutterFg: "#6e7681",
    border: "#30363d",
    activeLine: "rgba(110, 118, 129, 0.1)",
    activeGutter: "#161b22",
    selection: "#264f78",
    cursor: "#e6edf3",
    match: "#3a3420",
    heading: "#79c0ff",
    emphasis: "#e6edf3",
    link: "#58a6ff",
    url: "#8b949e",
    code: "#ffa657",
    meta: "#8b949e",
    quote: "#8b949e",
    keyword: "#ff7b72",
    string: "#a5d6ff",
    number: "#79c0ff",
    comment: "#8b949e",
    func: "#d2a8ff",
    type: "#ffa657",
    invalid: "#f85149",
  },
};

function themeFor(dark) {
  const c = dark ? palette.dark : palette.light;
  const view = EditorView.theme(
    {
      "&": { height: "100%", backgroundColor: c.bg, color: c.fg, fontSize: "13.5px" },
      "&.cm-focused": { outline: "none" },
      ".cm-scroller": { fontFamily: MONO, lineHeight: "1.6" },
      ".cm-content": { caretColor: c.cursor, padding: "12px 0" },
      ".cm-line": { padding: "0 16px 0 8px" },
      ".cm-cursor, .cm-dropCursor": { borderLeftColor: c.cursor },
      "&.cm-focused > .cm-scroller > .cm-selectionLayer .cm-selectionBackground, .cm-selectionBackground, ::selection":
        { backgroundColor: c.selection },
      ".cm-activeLine": { backgroundColor: c.activeLine },
      ".cm-gutters": { backgroundColor: c.gutterBg, color: c.gutterFg, borderRight: "1px solid " + c.border },
      ".cm-activeLineGutter": { backgroundColor: c.activeGutter, color: c.fg },
      ".cm-selectionMatch": { backgroundColor: c.match },
      ".cm-searchMatch": { backgroundColor: c.match, outline: "1px solid " + c.border },
      ".cm-searchMatch.cm-searchMatch-selected": { backgroundColor: c.selection },
      ".cm-matchingBracket": { outline: "1px solid " + c.gutterFg },
      ".cm-panels": { backgroundColor: c.gutterBg, color: c.fg, borderColor: c.border },
      ".cm-panels input, .cm-panels button": { font: "inherit", fontSize: "12px" },
      ".cm-textfield": { backgroundColor: c.bg, color: c.fg, border: "1px solid " + c.border, borderRadius: "4px" },
      ".cm-button": { backgroundImage: "none", backgroundColor: c.bg, color: c.fg, border: "1px solid " + c.border, borderRadius: "4px" },
      ".cm-foldPlaceholder": { backgroundColor: c.activeGutter, border: "1px solid " + c.border, color: c.gutterFg },
    },
    { dark: dark }
  );
  const style = HighlightStyle.define([
    { tag: t.heading1, color: c.heading, fontWeight: "700", fontSize: "1.25em" },
    { tag: t.heading2, color: c.heading, fontWeight: "700", fontSize: "1.15em" },
    { tag: t.heading3, color: c.heading, fontWeight: "700", fontSize: "1.05em" },
    { tag: [t.heading4, t.heading5, t.heading6], color: c.heading, fontWeight: "700" },
    { tag: t.strong, color: c.emphasis, fontWeight: "700" },
    { tag: t.emphasis, color: c.emphasis, fontStyle: "italic" },
    { tag: t.strikethrough, textDecoration: "line-through" },
    { tag: t.link, color: c.link, textDecoration: "underline" },
    { tag: t.url, color: c.url },
    { tag: t.monospace, color: c.code },
    { tag: t.quote, color: c.quote, fontStyle: "italic" },
    { tag: [t.processingInstruction, t.contentSeparator, t.labelName], color: c.meta },
    { tag: [t.meta, t.documentMeta], color: c.meta },
    { tag: [t.keyword, t.operatorKeyword, t.modifier, t.controlKeyword], color: c.keyword },
    { tag: [t.string, t.special(t.string), t.regexp], color: c.string },
    { tag: [t.number, t.bool, t.null, t.atom], color: c.number },
    { tag: [t.comment, t.lineComment, t.blockComment], color: c.comment, fontStyle: "italic" },
    { tag: [t.function(t.variableName), t.function(t.propertyName)], color: c.func },
    { tag: [t.typeName, t.className, t.namespace, t.tagName], color: c.type },
    { tag: [t.attributeName, t.propertyName], color: c.number },
    { tag: t.invalid, color: c.invalid },
  ]);
  return [view, syntaxHighlighting(style)];
}

// A source fold belongs to its Markdown heading path and opening line.
// Fingerprint the line so the preference doesn't store snippets of code.
// Fences often have the same opener, so include their first line of code.
// Two lines with the same path and fingerprint are ordered among
// themselves, so a saved fold is not applied to the first of them.
function foldAnchors(state) {
  const { doc } = state;
  const collected = [];
  const path = [];
  let block = syntaxTree(state).topNode.firstChild;
  for (let n = 1; n <= doc.lines; n++) {
    const line = doc.line(n);
    while (block && block.to <= line.from) block = block.nextSibling;
    const heading = block && block.from <= line.to && /^(?:ATX|Setext)Heading(\d)$/.exec(block.name);
    if (heading && block.from >= line.from) {
      path.length = Number(heading[1]) - 1;
      path.push(line.text.trim());
    }
    if (!line.text.trim()) continue;
    let label = line.text;
    if (block && block.name === "FencedCode" && block.from >= line.from && block.from <= line.to && n < doc.lines) {
      label += "\n" + doc.line(n + 1).text;
    }
    collected.push({ from: line.from, base: [...path, foldSignature(label)] });
  }
  const keyed = assignSectionKeys(collected);
  const anchors = new Map();
  for (let i = 0; i < collected.length; i++) anchors.set(collected[i].from, keyed[i].key);
  return anchors;
}

function foldedAnchors(state) {
  const anchors = foldAnchors(state);
  const folds = [];
  foldedRanges(state).between(0, state.doc.length, (from) => {
    const anchor = anchors.get(state.doc.lineAt(from).from);
    if (anchor) folds.push(anchor);
  });
  return { folds: folds, present: [...anchors.values()] };
}

// createEditor mounts an editor into opts.parent. Callbacks:
//   onSave()          Mod-s
//   onClose()         Escape, unless the search panel is open
//   onFolds(anchors)  the reader folded or unfolded source
//   onDirty(dirty)    the buffer started or stopped differing from the
//                     last text passed to markSaved / setText
export function createEditor(opts) {
  const theme = new Compartment();
  let eol = detectEOL(opts.doc || "");
  let saved = Text.of(splitLines(opts.doc || ""));
  let dirty = false;
  const pending = new Set(Array.isArray(opts.folds) ? opts.folds : []);
  let restoring = false;

  function restoreFolds() {
    const { state } = view;
    if (pending.size) {
      const effects = [];
      for (const [from, anchor] of foldAnchors(state)) {
        if (!pending.has(anchor)) continue;
        const range = foldable(state, from, state.doc.lineAt(from).to);
        if (!range) continue;
        pending.delete(anchor);
        effects.push(foldEffect.of(range));
      }
      if (effects.length) {
        restoring = true;
        try {
          view.dispatch({ effects });
        } finally {
          restoring = false;
        }
      }
    }
    if (opts.onFolds) {
      const now = foldedAnchors(view.state);
      opts.onFolds(now.folds, now.present);
    }
  }

  function updateDirty(state) {
    const now = !state.doc.eq(saved);
    if (now === dirty) return;
    dirty = now;
    if (opts.onDirty) opts.onDirty(dirty);
  }

  const appKeys = keymap.of([
    {
      key: "Mod-s",
      preventDefault: true,
      run: function () {
        if (opts.onSave) opts.onSave();
        return true;
      },
    },
  ]);
  // Escape closes the editor, whatever is selected: CodeMirror's own
  // binding would first collapse the selection, which reads as Escape
  // doing nothing. The open search panel still takes it to close itself.
  const escapeKey = Prec.highest(
    keymap.of([
      {
        key: "Escape",
        run: function (view) {
          if (searchPanelOpen(view.state)) return false;
          if (opts.onClose) opts.onClose();
          return true;
        },
      },
    ])
  );

  const view = new EditorView({
    parent: opts.parent,
    state: EditorState.create({
      doc: saved,
      extensions: [
        lineNumbers(),
        highlightActiveLineGutter(),
        highlightSpecialChars(),
        history(),
        foldGutter(),
        drawSelection(),
        dropCursor(),
        EditorState.allowMultipleSelections.of(true),
        indentOnInput(),
        bracketMatching(),
        closeBrackets(),
        rectangularSelection(),
        crosshairCursor(),
        highlightActiveLine(),
        highlightSelectionMatches(),
        EditorView.lineWrapping,
        markdown({ base: markdownLanguage, codeLanguages: languages, addKeymap: true }),
        appKeys,
        keymap.of([
          ...closeBracketsKeymap,
          ...defaultKeymap,
          ...searchKeymap,
          ...historyKeymap,
          ...foldKeymap,
          indentWithTab,
        ]),
        escapeKey,
        theme.of(themeFor(Boolean(opts.dark))),
        EditorView.contentAttributes.of({ "aria-label": "Markdown source", spellcheck: "true" }),
        EditorView.updateListener.of(function (u) {
          if (u.docChanged) updateDirty(u.state);
          if (restoring) return;
          if (u.transactions.some(tr => tr.effects.some(e => e.is(foldEffect) || e.is(unfoldEffect)))) {
            pending.clear();
            if (opts.onFolds) {
              const now = foldedAnchors(u.state);
              opts.onFolds(now.folds, now.present);
            }
          } else if (u.docChanged) {
            pending.clear();
          } else if (pending.size && syntaxTree(u.startState) !== syntaxTree(u.state)) {
            // A nested language may have loaded after the editor opened.
            queueMicrotask(restoreFolds);
          }
        }),
      ],
    }),
  });

  // Parse before reading anchors, including when nothing is folded, so a
  // fold whose heading the tree has not seen yet is not treated as gone.
  forceParsing(view, view.state.doc.length);
  restoreFolds();
  return {
    view: view,
    // The buffer with the file's own line endings restored.
    getText: function () {
      return view.state.doc.sliceString(0, view.state.doc.length, eol);
    },
    // Replace the buffer with text from disk. Only the span that differs
    // is replaced, so the cursor and scroll position survive an outside
    // edit elsewhere in the file, and the change is one undo step.
    setText: function (text) {
      eol = detectEOL(text);
      const next = splitLines(text).join("\n");
      const prev = view.state.doc.toString();
      let start = 0;
      const max = Math.min(prev.length, next.length);
      while (start < max && prev.charCodeAt(start) === next.charCodeAt(start)) start++;
      let end = 0;
      while (
        end < max - start &&
        prev.charCodeAt(prev.length - 1 - end) === next.charCodeAt(next.length - 1 - end)
      ) {
        end++;
      }
      if (start < prev.length - end || start < next.length - end) {
        view.dispatch({
          changes: { from: start, to: prev.length - end, insert: next.slice(start, next.length - end) },
        });
      }
      saved = view.state.doc;
      updateDirty(view.state);
    },
    // The buffer as an immutable value, for markSaved.
    snapshot: function () {
      return view.state.doc;
    },
    // Record snap (from snapshot, taken when a save began) as what is on
    // disk; edits typed while the save was in flight stay dirty.
    markSaved: function (snap) {
      saved = snap || view.state.doc;
      updateDirty(view.state);
    },
    isDirty: function () {
      return dirty;
    },
    setDark: function (dark) {
      view.dispatch({ effects: theme.reconfigure(themeFor(Boolean(dark))) });
    },
    // Scroll so source line x (1-based, fractional: 12.5 is halfway
    // through line 12, which matters for long wrapped lines) is at the top,
    // with the cursor at the start of the first visual line shown.
    scrollToLine: function (x) {
      const doc = view.state.doc;
      const n = Math.max(1, Math.min(doc.lines, Math.floor(x) || 1));
      const line = doc.line(n);
      const frac = Math.max(0, Math.min(1, x - n));
      const pos = line.from + Math.round(frac * line.length);
      // The first line scrolls to the very top, above the content padding.
      const margin = pos === 0 ? 32 : 0;
      view.dispatch({
        selection: { anchor: pos },
        effects: EditorView.scrollIntoView(pos, { y: "start", yMargin: margin }),
      });
      // Snap the cursor back to its visual line start once wrapping is laid out.
      requestAnimationFrame(function () {
        const main = view.state.selection.main;
        if (!main.empty || main.head !== pos) return;
        view.dispatch({ selection: view.moveToLineBoundary(EditorSelection.cursor(pos), false) });
      });
    },
    // The source line (fractional, as scrollToLine takes it) at the top
    // of the editor's viewport.
    topLine: function () {
      const h = view.scrollDOM.getBoundingClientRect().top - view.documentTop;
      if (h <= 0) return 1;
      const block = view.lineBlockAtHeight(h);
      const number = view.state.doc.lineAt(block.from).number;
      const frac = block.height > 0 ? (h - block.top) / block.height : 0;
      return number + Math.max(0, Math.min(0.999, frac));
    },
    // Select [from, to) (offsets into the buffer, "\n" line endings),
    // scrolling only if it is not already in view.
    select: function (from, to) {
      const len = view.state.doc.length;
      const a = Math.max(0, Math.min(len, from));
      const b = Math.max(a, Math.min(len, to));
      view.dispatch({
        selection: EditorSelection.single(a, b),
        effects: EditorView.scrollIntoView(EditorSelection.range(a, b), { y: "nearest", yMargin: 24 }),
      });
    },
    lineCount: function () {
      return view.state.doc.lines;
    },
    focus: function () {
      view.focus();
    },
    destroy: function () {
      pending.clear();
      view.destroy();
    },
  };
}

function detectEOL(text) {
  return text.indexOf("\r\n") >= 0 ? "\r\n" : "\n";
}

function splitLines(text) {
  return text.split(/\r\n|\r|\n/);
}
