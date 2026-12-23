// Node characterisation of the three client lifecycles in viewer/chrome.js.
// Each named row is one transition or boundary. The test loads that file
// and editor/src/main.js; it does not copy them. Timers are fake.
//
// A moved constant or a moved condition fails the row that names it.
//
// | row | lifecycle | what it pins |
// | --- | --- | --- |
// | editor/open | editor | open mounts the buffer and clears the status |
// | editor/open-failure | editor | a failed source read shows the open-failed banner and does not mount |
// | editor/dirty | editor | a keystroke sets Unsaved changes / dirty and enables Save |
// | editor/save-success | editor | a 200 sets Saved / saved, adopts the stamp, and disables Save |
// | editor/save-409 | editor | a 409 sets Not saved / error and the conflict banner |
// | editor/save-error | editor | any other save failure sets Save failed / error |
// | editor/close-clean | editor | closing a clean editor hides it and does not reload |
// | editor/close-dirty | editor | closing a dirty editor shows the unsaved-changes banner and stays open |
// | editor/keystroke-during-save | editor | a keystroke during a save leaves Saving… with an empty kind after the response, and undo back to the snapshot leaves that text |
// | editor/reopen-while-loading | editor | while the first open is still loading, the load callback that runs first mounts and the other does not replace it |
// | editor/overlapping-reloads | editor | two reloads: the response that arrives last sets the buffer and the stamp |
// | editor/delete-while-open | editor | a watch delete while the editor is open leaves the watch closed and shows the deleted dialog at the end of the 2000ms grace period without closing the editor |
// | editor/rename-while-dirty | editor | a watch rename while the buffer is dirty requests navigation at the end of the 2000ms grace period and leaves the watch closed when the navigation does not happen |
// | editor/save-and-close-while-saving | editor | Save and close while a save is in flight leaves the unsaved-changes banner up and does not close |
// | editor/selection-press-1999 | editor | a selection captured on pointerdown is still used at 1999ms |
// | editor/selection-press-2000 | editor | that selection is ignored at 2000ms |
// | watch/reconnect-1000 | watch | the first reconnect waits 1000ms |
// | watch/reconnect-2000 | watch | the second reconnect waits 2000ms |
// | watch/reconnect-5000 | watch | the third reconnect waits 5000ms |
// | watch/reconnect-15000 | watch | the fourth reconnect waits 15000ms |
// | watch/open-resets-1000 | watch | a successful open resets the next wait to 1000ms |
// | watch/stamp-reloads | watch | a new stamp reloads the page |
// | watch/same-stamp-no-reload | watch | the current stamp does not reload |
// | watch/stamp-during-toggle | watch | a stamp during a task toggle does not reload until the toggle settles |
// | watch/own-earlier-write-stamp | watch | after two quick toggles, the watch reporting the first toggle's file state does not reload; a stranger's stamp does |
// | watch/stamp-while-editor-open | watch | a stamp while the editor is open does not reload the page |
// | watch/delete-grace-1999 | watch | a delete does not show the deleted dialog at 1999ms |
// | watch/delete-grace-2000 | watch | the deleted dialog shows at 2000ms |
// | watch/recreate-within-grace | watch | a new stamp within the grace period reloads as an edit, and no dialog follows |
// | watch/same-stamp-within-grace | watch | the current stamp within the grace period cancels the dialog without a reload |
// | watch/recreate-after-grace | watch | a new stamp after the deleted dialog shows offers Reload and does not reload |
// | watch/rename-grace-1999 | watch | a rename does not navigate at 1999ms |
// | watch/rename-then-stamp-stays | watch | a stamp within the grace period after a rename stays on the page and reloads as an edit |
// | deferred/retry-1000 | deferred | the first transient failure retries at 1000ms |
// | deferred/retry-3000 | deferred | the second transient failure retries at 3000ms |
// | deferred/retry-spent | deferred | a further transient failure does not schedule another retry |
// | deferred/404-no-retry | deferred | a 404 does not schedule a retry |
// | deferred/502-retries | deferred | a 502 schedules a retry |
// | deferred/503-retries | deferred | a 503 schedules a retry |
// | deferred/504-retries | deferred | a 504 schedules a retry |
// | deferred/typeerror-retries | deferred | a connection TypeError schedules a retry |
// | deferred/click-during-retry | deferred | a click during a retry wait does not fetch beside one that already holds data-vellum-loading, because load sets that flag before awaiting |
// | deferred/render-replaces | deferred | a 200 replaces the placeholder |

import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { describe, test } from "node:test";
import { fileURLToPath, pathToFileURL } from "node:url";
import vm from "node:vm";

const require = createRequire(new URL("../editor/package.json", import.meta.url));
const { JSDOM, VirtualConsole } = require("jsdom");

const chromePath = fileURLToPath(new URL("../viewer/chrome.js", import.meta.url));
const identityPath = fileURLToPath(new URL("../viewer/section-identity.js", import.meta.url));
const chromeSource = readFileSync(chromePath, "utf8");
const identitySource = readFileSync(identityPath, "utf8").replaceAll(/^export /gm, "");
const chromeScript = new vm.Script(chromeSource + "\n" + identitySource, {
  filename: chromePath,
  importModuleDynamically: vm.constants.USE_MAIN_CONTEXT_DEFAULT_LOADER,
});
const editorURL = pathToFileURL(fileURLToPath(new URL("../editor/src/main.js", import.meta.url))).href;
const viewURL = pathToFileURL(
  fileURLToPath(new URL("../editor/node_modules/@codemirror/view/dist/index.js", import.meta.url))
).href;
const commandsURL = pathToFileURL(
  fileURLToPath(new URL("../editor/node_modules/@codemirror/commands/dist/index.js", import.meta.url))
).href;

let EditorView;
let undo;
let isolateHistory;

async function loadEditorModule() {
  if (EditorView) return;
  EditorView = (await import(viewURL)).EditorView;
  const commands = await import(commandsURL);
  undo = commands.undo;
  isolateHistory = commands.isolateHistory;
}

function installClock(window) {
  let now = 1_700_000_000_000;
  let seq = 1;
  const timers = [];
  const rafs = [];

  function setTimeout(fn, ms) {
    const id = seq++;
    timers.push({ id, time: now + Number(ms || 0), fn, cleared: false });
    return id;
  }
  function clearTimeout(id) {
    const t = timers.find((item) => item.id === id);
    if (t) t.cleared = true;
  }
  function requestAnimationFrame(fn) {
    const id = seq++;
    rafs.push({ id, fn, cleared: false });
    return id;
  }
  function cancelAnimationFrame(id) {
    const r = rafs.find((item) => item.id === id);
    if (r) r.cleared = true;
  }
  function flushRAF(limit) {
    for (let i = 0; i < limit; i++) {
      const batch = rafs.splice(0, rafs.length).filter((item) => !item.cleared);
      if (!batch.length) return;
      for (const item of batch) item.fn(now);
    }
  }
  function tick(ms) {
    const end = now + ms;
    for (;;) {
      const due = timers
        .filter((item) => !item.cleared && item.time <= end)
        .sort((a, b) => a.time - b.time || a.id - b.id)[0];
      if (!due) break;
      now = due.time;
      due.cleared = true;
      due.fn();
    }
    now = end;
  }

  window.setTimeout = setTimeout;
  window.clearTimeout = clearTimeout;
  window.requestAnimationFrame = requestAnimationFrame;
  window.cancelAnimationFrame = cancelAnimationFrame;
  window.Date.now = () => now;
  globalThis.requestAnimationFrame = requestAnimationFrame;
  globalThis.cancelAnimationFrame = cancelAnimationFrame;
  return { tick, flushRAF, now: () => now };
}

function bridge(window) {
  globalThis.document = window.document;
  globalThis.window = window;
  globalThis.getComputedStyle = window.getComputedStyle.bind(window);
  for (const key of [
    "HTMLElement",
    "HTMLInputElement",
    "HTMLTextAreaElement",
    "Element",
    "Node",
    "Text",
    "Comment",
    "DocumentFragment",
    "Document",
    "DOMParser",
    "MutationObserver",
    "Range",
    "NodeFilter",
    "Window",
    "SVGElement",
    "InputEvent",
    "KeyboardEvent",
    "MouseEvent",
  ]) {
    if (window[key]) globalThis[key] = window[key];
  }
}

function polyfillLayout(window) {
  const rect = () => new window.DOMRect(0, 0, 8, 16);
  const list = () => {
    const item = rect();
    const out = [item];
    out.item = (i) => out[i] || null;
    return out;
  };
  const range = window.Range.prototype;
  if (typeof range.getClientRects !== "function") range.getClientRects = () => list();
  if (typeof range.getBoundingClientRect !== "function") range.getBoundingClientRect = () => rect();
  const element = window.Element.prototype;
  if (typeof element.getClientRects !== "function") element.getClientRects = () => list();
}

function boot(opts = {}) {
  const jsdomErrors = [];
  const virtualConsole = new VirtualConsole();
  virtualConsole.on("jsdomError", (err) => {
    const message = String(err && err.message);
    if (message.includes("Not implemented: navigation")) throw err;
    jsdomErrors.push(message);
  });
  const html = `<!doctype html><html><body>
<div class="vellum-chrome" data-source="notes/doc.md" data-stamp="${opts.stamp || "s1/0"}" data-editor="${editorURL}">
<header class="vellum-toolbar">
<button type="button" data-vellum="edit">Edit</button>
<button type="button" data-vellum="theme">Theme</button>
<button type="button" class="vellum-doc" data-vellum="top"><span class="vellum-docname">doc.md</span><span class="vellum-doctitle"></span></button>
<button type="button" data-vellum="toc-toggle"></button>
<button type="button" data-vellum="toc-collapse"></button>
<button type="button" data-vellum="toc-expand"></button>
</header>
<aside class="vellum-toc" id="vellum-toc"><nav id="vellum-toc-nav"></nav></aside>
<div id="vellum-toc-splitter"></div>
<div class="vellum-scroll" id="vellum-scroll" tabindex="0">
<article class="vellum-article">
<p data-source-line="1" data-source-end="1">alpha beta gamma</p>
<ul data-source-line="2" data-source-end="2"><li data-task-index="0" data-task-line="2" class="task-list-item"><input type="checkbox" data-task-index="0" data-task-line="2"> task</li></ul>
<span class="vellum-deferred vellum-deferred-math" data-vellum-fragment="frag1">x^2</span>
</article></div>
<span id="vellum-status" hidden></span>
<div id="vellum-consent" hidden></div>
<div id="vellum-gone" hidden><div id="vellum-gone-title">This file was deleted.</div><div id="vellum-gone-text"></div><button id="vellum-gone-reload" data-vellum="gone-reload" hidden>Reload</button></div>
<div id="vellum-editor" hidden>
<span id="vellum-editor-title"></span>
<span id="vellum-editor-state"></span>
<button type="button" data-vellum="ed-close">Done</button>
<button type="button" data-vellum="ed-save">Save</button>
<div id="vellum-editor-banner" hidden></div>
<div id="vellum-editor-host"></div>
</div>
<div id="vellum-lightbox" hidden><span id="vellum-lightbox-level"></span>
<div id="vellum-lightbox-stage"><div id="vellum-lightbox-content"></div></div></div>
</div></body></html>`;
  const dom = new JSDOM(html, {
    url: "http://127.0.0.1:18742/notes/doc.md",
    runScripts: "outside-only",
    pretendToBeVisual: true,
    virtualConsole,
  });
  const window = dom.window;
  polyfillLayout(window);
  if (opts.consent) window.localStorage.setItem("vellum-task-edit", "1");
  const clock = installClock(window);
  const nav = { reloads: 0, replaces: [] };
  const sym = Object.getOwnPropertySymbols(window.location).find((s) => String(s) === "Symbol(impl)");
  const impl = window.location[sym];
  impl.reload = () => {
    nav.reloads++;
  };
  impl.replace = (url) => {
    nav.replaces.push(String(url));
  };
  window.matchMedia = () => ({ matches: false, addEventListener() {}, removeEventListener() {} });
  window.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  };
  const ios = [];
  window.IntersectionObserver = class {
    constructor(cb) {
      this.cb = cb;
      this.els = [];
      ios.push(this);
    }
    observe(el) {
      this.els.push(el);
    }
    unobserve(el) {
      this.els = this.els.filter((item) => item !== el);
    }
    disconnect() {}
  };
  const fetches = [];
  window.fetch = (url, options = {}) => {
    const rec = {
      url: String(url),
      method: options.method || "GET",
      body: options.body,
      loading: null,
    };
    try {
      const id = new URL(rec.url, "http://127.0.0.1:18742").searchParams.get("id");
      if (id) {
        const el = window.document.querySelector(`[data-vellum-fragment="${id}"]`);
        rec.loading = el ? el.getAttribute("data-vellum-loading") : null;
      }
    } catch (e) {}
    fetches.push(rec);
    return new Promise((resolve, reject) => {
      rec.resolve = resolve;
      rec.reject = reject;
    });
  };
  const sockets = [];
  window.WebSocket = class {
    constructor(url) {
      this.url = String(url);
      this.opened = false;
      sockets.push(this);
    }
    send() {}
    close() {
      if (this.shut) return;
      this.shut = true;
      if (this.onclose) this.onclose({});
    }
  };
  bridge(window);
  chromeScript.runInContext(dom.getInternalVMContext());

  const page = {
    window,
    document: window.document,
    dom,
    clock,
    fetches,
    sockets,
    nav,
    ios,
    jsdomErrors,
    intersect(el) {
      for (const io of ios) {
        if (io.els.includes(el)) io.cb([{ isIntersecting: true, target: el }]);
      }
    },
    close() {
      globalThis.requestAnimationFrame = () => 0;
      window.close();
    },
  };
  return page;
}

async function settle(page) {
  for (let i = 0; i < 8; i++) {
    await new Promise((resolve) => setImmediate(resolve));
    page.clock.flushRAF(8);
  }
}

function http(rec, status, body) {
  rec.resolve({
    ok: status >= 200 && status < 300,
    status,
    statusText: String(status),
    text: async () => body,
    json: async () => JSON.parse(body),
  });
}

function editorState(page) {
  const el = page.document.getElementById("vellum-editor-state");
  return { text: el.textContent, kind: el.dataset.kind || "" };
}

function banner(page) {
  const el = page.document.getElementById("vellum-editor-banner");
  return { hidden: el.hidden, text: el.textContent };
}

function editorHidden(page) {
  return page.document.getElementById("vellum-editor").hidden;
}

function editorView(page) {
  const host = page.document.getElementById("vellum-editor-host");
  const cm = host.querySelector(".cm-editor");
  if (!cm) return null;
  return EditorView.findFromDOM(cm);
}

function typeText(view, text, isolated) {
  view.dispatch({
    changes: { from: view.state.doc.length, insert: text },
    annotations: isolated ? isolateHistory.of("full") : undefined,
  });
}

async function openEditor(page, text = "alpha beta gamma\n", stamp = "s1") {
  await loadEditorModule();
  page.document.querySelector('[data-vellum="edit"]').click();
  const rec = page.fetches.find((item) => item.url.includes("stampline") && !item.answered);
  assert.ok(rec, "open did not fetch the source");
  rec.answered = true;
  http(rec, 200, `stamp ${stamp}\n${text}`);
  await settle(page);
  const view = editorView(page);
  assert.ok(view, "editor did not mount");
  return view;
}

function clickSave(page) {
  const before = page.fetches.length;
  page.document.querySelector('[data-vellum="ed-save"]').click();
  const rec = page.fetches.slice(before).find((item) => item.method === "PUT");
  assert.ok(rec, "save did not PUT");
  return rec;
}

// Mod-s reaches saveEditor while the Save button is disabled (a clean buffer).
function pressSave(page) {
  const before = page.fetches.length;
  new vm.Script(
    `document.getElementById("vellum-editor").dispatchEvent(new KeyboardEvent("keydown", { key: "s", metaKey: true, bubbles: true }))`
  ).runInContext(page.dom.getInternalVMContext());
  const rec = page.fetches.slice(before).find((item) => item.method === "PUT");
  assert.ok(rec, "save did not PUT");
  return rec;
}

// Listeners chrome.js registered run in the page realm. dispatchEvent from
// this module does not invoke them; the page's own dispatchEvent does.
function emit(page, el, type) {
  el.setAttribute("data-probe-fire", type);
  new vm.Script(
    `(() => {
      const el = document.querySelector("[data-probe-fire]");
      el.dispatchEvent(new Event(el.getAttribute("data-probe-fire"), { bubbles: true }));
      el.removeAttribute("data-probe-fire");
    })()`
  ).runInContext(page.dom.getInternalVMContext());
}

function clickBanner(page, label) {
  const buttons = [...page.document.querySelectorAll("#vellum-editor-banner button")];
  const btn = buttons.find((item) => item.textContent === label);
  assert.ok(btn, `banner has no ${label}; saw ${buttons.map((item) => item.textContent).join(", ")}`);
  btn.click();
}

function fragmentFetches(page) {
  return page.fetches.filter((item) => item.url.includes("/fragment"));
}

function armFragment(page) {
  const el = page.document.querySelector(".vellum-deferred");
  const before = fragmentFetches(page).length;
  page.intersect(el);
  const fetches = fragmentFetches(page);
  assert.equal(fetches.length, before + 1, "intersect did not fetch");
  return fetches.at(-1);
}

async function failFragment(page, rec, how) {
  if (how === "typeerror") rec.reject(new page.window.TypeError("Failed to fetch"));
  else http(rec, how, "upstream");
  await settle(page);
}

function assertRetryBoundary(page, ms) {
  const n = fragmentFetches(page).length;
  page.clock.tick(ms - 1);
  assert.equal(fragmentFetches(page).length, n, `fragment retried at ${ms - 1}ms`);
  page.clock.tick(1);
  assert.equal(fragmentFetches(page).length, n + 1, `fragment did not retry at ${ms}ms`);
}

function assertReconnectBoundary(page, ms) {
  const n = page.sockets.length;
  page.sockets.at(-1).close();
  page.clock.tick(ms - 1);
  assert.equal(page.sockets.length, n, `watch reconnected at ${ms - 1}ms`);
  page.clock.tick(1);
  assert.equal(page.sockets.length, n + 1, `watch did not reconnect at ${ms}ms`);
}

// Advance through the earlier backoff steps so the next close is the named wait.
function burnReconnects(page, count) {
  const waits = [1000, 2000, 5000, 15000];
  for (let i = 0; i < count; i++) {
    page.sockets.at(-1).close();
    page.clock.tick(waits[i]);
  }
}

function selectWords(page) {
  const text = page.document.querySelector("p").firstChild;
  const range = page.document.createRange();
  range.setStart(text, 0);
  range.setEnd(text, "alpha beta".length);
  const sel = page.window.getSelection();
  sel.removeAllRanges();
  sel.addRange(range);
}

async function openFromPress(page, ms) {
  await loadEditorModule();
  selectWords(page);
  emit(page, page.document.querySelector('[data-vellum="edit"]'), "pointerdown");
  // The click clears the live selection. Only the pointerdown capture remains.
  page.window.getSelection().removeAllRanges();
  page.clock.tick(ms);
  page.document.querySelector('[data-vellum="edit"]').click();
  const rec = page.fetches.find((item) => item.url.includes("stampline") && !item.answered);
  assert.ok(rec, "open did not fetch the source");
  rec.answered = true;
  http(rec, 200, "stamp s1\nalpha beta gamma\n");
  await settle(page);
  const view = editorView(page);
  assert.ok(view, "editor did not mount");
  return view.state.selection.main;
}

const rows = [
  {
    name: "editor/open",
    async run(page) {
      const view = await openEditor(page);
      assert.equal(editorHidden(page), false);
      assert.equal(page.document.getElementById("vellum-editor-title").textContent, "doc.md");
      assert.deepEqual(editorState(page), { text: "", kind: "" });
      assert.equal(page.document.querySelector('[data-vellum="ed-save"]').disabled, true);
      assert.equal(view.state.doc.toString(), "alpha beta gamma\n");
    },
  },
  {
    name: "editor/open-failure",
    async run(page) {
      await loadEditorModule();
      page.document.querySelector('[data-vellum="edit"]').click();
      const rec = page.fetches.find((item) => item.url.includes("stampline"));
      http(rec, 500, "unavailable");
      await settle(page);
      assert.equal(editorView(page), null);
      assert.equal(editorHidden(page), false);
      assert.match(banner(page).text, /Could not open the editor: unavailable/);
      assert.equal(banner(page).hidden, false);
    },
  },
  {
    name: "editor/dirty",
    async run(page) {
      const view = await openEditor(page);
      typeText(view, "!");
      assert.deepEqual(editorState(page), { text: "Unsaved changes", kind: "dirty" });
      assert.equal(page.document.querySelector('[data-vellum="ed-save"]').disabled, false);
    },
  },
  {
    name: "editor/save-success",
    async run(page) {
      const view = await openEditor(page);
      typeText(view, "!");
      const rec = clickSave(page);
      assert.match(editorState(page).text, /^Saving…$/);
      assert.equal(editorState(page).kind, "");
      http(rec, 200, "wrote\nstamp s2");
      await settle(page);
      assert.deepEqual(editorState(page), { text: "Saved", kind: "saved" });
      assert.equal(page.document.querySelector('[data-vellum="ed-save"]').disabled, true);
      assert.equal(view.state.doc.toString().endsWith("!"), true);
      const again = pressSave(page);
      assert.match(again.url, /[?&]stamp=s2(?:&|$)/);
    },
  },
  {
    name: "editor/save-409",
    async run(page) {
      await openEditor(page);
      const rec = pressSave(page);
      http(rec, 409, "changed\nstamp s9");
      await settle(page);
      assert.deepEqual(editorState(page), { text: "Not saved", kind: "error" });
      assert.match(banner(page).text, /changed on disk/);
      for (const label of ["Overwrite", "Reload from disk", "Keep editing"]) {
        assert.ok(banner(page).text.includes(label), label);
      }
    },
  },
  {
    name: "editor/save-error",
    async run(page) {
      await openEditor(page);
      const rec = pressSave(page);
      http(rec, 500, "disk full");
      await settle(page);
      assert.deepEqual(editorState(page), { text: "Save failed: disk full", kind: "error" });
    },
  },
  {
    name: "editor/close-clean",
    async run(page) {
      await openEditor(page);
      page.document.querySelector('[data-vellum="ed-close"]').click();
      assert.equal(editorHidden(page), true);
      assert.equal(page.nav.reloads, 0);
      assert.equal(banner(page).hidden, true);
    },
  },
  {
    name: "editor/close-dirty",
    async run(page) {
      const view = await openEditor(page);
      typeText(view, "!");
      page.document.querySelector('[data-vellum="ed-close"]').click();
      assert.equal(editorHidden(page), false);
      assert.match(banner(page).text, /unsaved changes/);
      assert.equal(banner(page).hidden, false);
    },
  },
  {
    name: "editor/keystroke-during-save",
    async run(page) {
      const view = await openEditor(page, "hello\n");
      typeText(view, "!");
      const snap = view.state.doc.toString();
      const rec = clickSave(page);
      typeText(view, "?", true);
      assert.equal(view.state.doc.toString(), snap + "?");
      assert.deepEqual(editorState(page), { text: "Saving…", kind: "" });
      http(rec, 200, "wrote\nstamp s2");
      await settle(page);
      assert.deepEqual(editorState(page), { text: "Saving…", kind: "" });
      assert.equal(undo(view), true);
      assert.equal(view.state.doc.toString(), snap);
      assert.equal(page.document.querySelector('[data-vellum="ed-save"]').disabled, true);
      assert.deepEqual(editorState(page), { text: "Saving…", kind: "" });
    },
  },
  {
    name: "editor/reopen-while-loading",
    async run(page) {
      await loadEditorModule();
      page.document.querySelector('[data-vellum="edit"]').click();
      const first = page.fetches.find((item) => item.url.includes("stampline"));
      assert.ok(first);
      await settle(page);
      page.document.querySelector('[data-vellum="ed-close"]').click();
      assert.equal(editorHidden(page), true);
      page.document.querySelector('[data-vellum="edit"]').click();
      const second = page.fetches.filter((item) => item.url.includes("stampline") && item !== first).at(-1);
      assert.ok(second);
      first.answered = true;
      http(first, 200, "stamp old\nFIRST\n");
      await settle(page);
      assert.equal(editorView(page).state.doc.toString(), "FIRST\n");
      second.answered = true;
      http(second, 200, "stamp new\nSECOND\n");
      await settle(page);
      assert.equal(editorView(page).state.doc.toString(), "FIRST\n");
      const save = pressSave(page);
      assert.match(save.url, /[?&]stamp=old(?:&|$)/);
    },
  },
  {
    name: "editor/overlapping-reloads",
    async run(page) {
      await openEditor(page, "original\n", "s1");
      const sock = page.sockets[0];
      const before = page.fetches.length;
      sock.onmessage({ data: "stamp s2" });
      sock.onmessage({ data: "stamp s3" });
      const loads = page.fetches.slice(before).filter((item) => item.url.includes("stampline"));
      assert.equal(loads.length, 2);
      http(loads[1], 200, "stamp newer\nNEWER\n");
      await settle(page);
      assert.equal(editorView(page).state.doc.toString(), "NEWER\n");
      http(loads[0], 200, "stamp older\nOLDER\n");
      await settle(page);
      assert.equal(editorView(page).state.doc.toString(), "OLDER\n");
      const save = pressSave(page);
      assert.match(save.url, /[?&]stamp=older(?:&|$)/);
      assert.equal(page.nav.reloads, 0);
    },
  },
  {
    name: "editor/delete-while-open",
    async run(page) {
      await openEditor(page);
      const n = page.sockets.length;
      page.sockets[0].onmessage({ data: "delete" });
      page.clock.tick(2000);
      assert.equal(page.document.getElementById("vellum-gone").hidden, false);
      assert.equal(editorHidden(page), false);
      page.clock.tick(20000);
      assert.equal(page.sockets.length, n, "watch reconnected after delete");
    },
  },
  {
    name: "editor/rename-while-dirty",
    async run(page) {
      const view = await openEditor(page);
      typeText(view, "!");
      const n = page.sockets.length;
      page.sockets[0].onmessage({ data: "rename notes/other.md" });
      page.clock.tick(2000);
      assert.deepEqual(page.nav.replaces, ["notes/other.md"]);
      const prevented = new vm.Script(
        `(() => { const ev = new Event("beforeunload", { cancelable: true }); window.dispatchEvent(ev); return ev.defaultPrevented; })()`
      ).runInContext(page.dom.getInternalVMContext());
      assert.equal(prevented, true);
      assert.equal(editorHidden(page), false);
      page.clock.tick(20000);
      assert.equal(page.sockets.length, n, "watch reconnected after rename");
    },
  },
  {
    name: "editor/save-and-close-while-saving",
    async run(page) {
      const view = await openEditor(page);
      typeText(view, "!");
      const rec = clickSave(page);
      page.document.querySelector('[data-vellum="ed-close"]').click();
      assert.match(banner(page).text, /unsaved changes/);
      const puts = page.fetches.filter((item) => item.method === "PUT").length;
      clickBanner(page, "Save and close");
      await settle(page);
      assert.equal(page.fetches.filter((item) => item.method === "PUT").length, puts);
      assert.equal(editorHidden(page), false);
      assert.equal(banner(page).hidden, false);
      assert.match(banner(page).text, /unsaved changes/);
      http(rec, 200, "wrote\nstamp s2");
      await settle(page);
      assert.equal(editorHidden(page), false);
    },
  },
  {
    name: "editor/selection-press-1999",
    async run(page) {
      const sel = await openFromPress(page, 1999);
      assert.equal(page.window.document.getElementById("vellum-editor-host") && editorView(page).state.sliceDoc(sel.from, sel.to), "alpha beta");
    },
  },
  {
    name: "editor/selection-press-2000",
    async run(page) {
      const sel = await openFromPress(page, 2000);
      assert.equal(sel.from, sel.to, "pointerdown selection was still used at 2000ms");
    },
  },
  {
    name: "watch/reconnect-1000",
    async run(page) {
      assertReconnectBoundary(page, 1000);
    },
  },
  {
    name: "watch/reconnect-2000",
    async run(page) {
      burnReconnects(page, 1);
      assertReconnectBoundary(page, 2000);
    },
  },
  {
    name: "watch/reconnect-5000",
    async run(page) {
      burnReconnects(page, 2);
      assertReconnectBoundary(page, 5000);
    },
  },
  {
    name: "watch/reconnect-15000",
    async run(page) {
      burnReconnects(page, 3);
      assertReconnectBoundary(page, 15000);
    },
  },
  {
    name: "watch/open-resets-1000",
    async run(page) {
      page.sockets[0].close();
      page.clock.tick(1000);
      const sock = page.sockets.at(-1);
      sock.onopen({});
      const n = page.sockets.length;
      sock.close();
      page.clock.tick(999);
      assert.equal(page.sockets.length, n, "reset wait was shorter than 1000ms");
      page.clock.tick(1);
      assert.equal(page.sockets.length, n + 1, "successful open did not reset the wait to 1000ms");
    },
  },
  {
    name: "watch/stamp-reloads",
    async run(page) {
      page.sockets[0].onmessage({ data: "stamp s2" });
      assert.equal(page.nav.reloads, 1);
    },
  },
  {
    name: "watch/same-stamp-no-reload",
    async run(page) {
      page.sockets[0].onmessage({ data: "stamp s1" });
      assert.equal(page.nav.reloads, 0);
    },
  },
  {
    name: "watch/stamp-during-toggle",
    consent: true,
    async run(page) {
      const input = page.document.querySelector("input[data-task-index]");
      input.checked = true;
      emit(page, input, "change");
      await settle(page);
      const post = page.fetches.find((item) => item.method === "POST");
      assert.ok(post, "toggle did not POST");
      page.sockets[0].onmessage({ data: "stamp other" });
      assert.equal(page.nav.reloads, 0, "reloaded while the toggle was in flight");
      http(post, 200, "ok\nstamp s1/9");
      await settle(page);
      assert.equal(page.nav.reloads, 1, "did not reload after the toggle settled");
    },
  },
  {
    name: "watch/own-earlier-write-stamp",
    consent: true,
    async run(page) {
      const input = page.document.querySelector("input[data-task-index]");
      input.checked = true;
      emit(page, input, "change");
      await settle(page);
      http(page.fetches.filter((item) => item.method === "POST").at(-1), 200, "ok\nstamp a/1");
      await settle(page);
      input.checked = false;
      emit(page, input, "change");
      await settle(page);
      http(page.fetches.filter((item) => item.method === "POST").at(-1), 200, "ok\nstamp b/2");
      await settle(page);
      // The watch is only now reporting the first write.
      page.sockets[0].onmessage({ data: "stamp a" });
      await settle(page);
      assert.equal(page.nav.reloads, 0, "reloaded for the page's own earlier write");
      page.sockets[0].onmessage({ data: "stamp stranger" });
      await settle(page);
      assert.equal(page.nav.reloads, 1, "did not reload for someone else's edit");
    },
  },
  {
    name: "task/foreign-checkbox-writes-nothing",
    consent: true,
    async run(page) {
      // A checkbox the document's own HTML carries, with a task's
      // attributes, is not a task vellum rendered: ticking it sends no write.
      const article = page.document.querySelector("article");
      const forged = page.document.createElement("input");
      forged.type = "checkbox";
      forged.setAttribute("data-task-index", "0");
      forged.setAttribute("data-task-line", "2");
      article.appendChild(forged);
      forged.checked = true;
      emit(page, forged, "change");
      await settle(page);
      assert.equal(page.fetches.filter((item) => item.method === "POST").length, 0, "a checkbox vellum did not render as a task sent a write");
      // The real one still does.
      const real = page.document.querySelector("li.task-list-item input");
      real.checked = true;
      emit(page, real, "change");
      await settle(page);
      assert.equal(page.fetches.filter((item) => item.method === "POST").length, 1, "the rendered task did not send its write");
    },
  },
  {
    name: "watch/own-stamps-forgotten-once-caught-up",
    consent: true,
    async run(page) {
      const tick = async (checked, stamp) => {
        const input = page.document.querySelector("input[data-task-index]");
        input.checked = checked;
        emit(page, input, "change");
        await settle(page);
        http(page.fetches.filter((item) => item.method === "POST").at(-1), 200, "ok\nstamp " + stamp);
        await settle(page);
      };
      await tick(true, "a/1");
      await tick(false, "b/2");
      // The watch reports the page's own earlier write, then the latest:
      // neither reloads, and the earlier stamp is forgotten once the
      // latest has been seen.
      page.sockets[0].onmessage({ data: "stamp a" });
      await settle(page);
      page.sockets[0].onmessage({ data: "stamp b" });
      await settle(page);
      assert.equal(page.nav.reloads, 0, "reloaded for the page's own writes");
      // Someone restores the file to the first write's stamp: that is an edit.
      page.sockets[0].onmessage({ data: "stamp a" });
      await settle(page);
      assert.equal(page.nav.reloads, 1, "an old stamp of our own, seen again after the watch caught up, was taken for our own write");
    },
  },
  {
    name: "watch/stamp-while-editor-open",
    async run(page) {
      await openEditor(page);
      page.sockets[0].onmessage({ data: "stamp s2" });
      await settle(page);
      assert.equal(page.nav.reloads, 0);
      assert.equal(editorHidden(page), false);
    },
  },
  {
    name: "watch/delete-grace-1999",
    async run(page) {
      page.sockets[0].onmessage({ data: "delete" });
      page.clock.tick(1999);
      assert.equal(page.document.getElementById("vellum-gone").hidden, true, "deleted dialog before the grace period ended");
    },
  },
  {
    name: "watch/delete-grace-2000",
    async run(page) {
      page.sockets[0].onmessage({ data: "delete" });
      page.clock.tick(2000);
      assert.equal(page.document.getElementById("vellum-gone").hidden, false, "no deleted dialog at 2000ms");
      assert.equal(page.document.getElementById("vellum-gone-title").textContent, "This file was deleted.");
      assert.equal(page.nav.reloads, 0);
    },
  },
  {
    name: "watch/recreate-within-grace",
    async run(page) {
      page.sockets[0].onmessage({ data: "delete" });
      page.clock.tick(1999);
      page.sockets[0].onmessage({ data: "stamp s2" });
      assert.equal(page.nav.reloads, 1, "a file back within the grace period did not reload as an edit");
      page.clock.tick(20000);
      assert.equal(page.document.getElementById("vellum-gone").hidden, true, "deleted dialog after the file came back");
    },
  },
  {
    name: "watch/same-stamp-within-grace",
    async run(page) {
      page.sockets[0].onmessage({ data: "delete" });
      page.sockets[0].onmessage({ data: "stamp s1" });
      page.clock.tick(20000);
      assert.equal(page.nav.reloads, 0);
      assert.equal(page.document.getElementById("vellum-gone").hidden, true);
    },
  },
  {
    name: "watch/recreate-after-grace",
    async run(page) {
      page.sockets[0].onmessage({ data: "delete" });
      page.clock.tick(2000);
      page.sockets[0].onmessage({ data: "stamp s2" });
      assert.equal(page.nav.reloads, 0, "the page reloaded by itself after the file was gone");
      assert.equal(page.document.getElementById("vellum-gone-title").textContent, "A new version of this file exists.");
      assert.equal(page.document.getElementById("vellum-gone-reload").hidden, false);
    },
  },
  {
    name: "watch/rename-grace-1999",
    async run(page) {
      page.sockets[0].onmessage({ data: "rename notes/other.md" });
      page.clock.tick(1999);
      assert.deepEqual(page.nav.replaces, [], "followed a rename before the grace period ended");
      page.clock.tick(1);
      assert.deepEqual(page.nav.replaces, ["notes/other.md"]);
    },
  },
  {
    name: "watch/rename-then-stamp-stays",
    async run(page) {
      page.sockets[0].onmessage({ data: "rename notes/doc.md~" });
      page.clock.tick(500);
      page.sockets[0].onmessage({ data: "stamp s2" });
      page.clock.tick(20000);
      assert.deepEqual(page.nav.replaces, [], "followed the old file aside instead of staying on the saved one");
      assert.equal(page.nav.reloads, 1);
    },
  },
  {
    name: "deferred/retry-1000",
    async run(page) {
      const rec = armFragment(page);
      assert.equal(rec.loading, "1", "load did not set data-vellum-loading before fetch");
      await failFragment(page, rec, 502);
      assertRetryBoundary(page, 1000);
    },
  },
  {
    name: "deferred/retry-3000",
    async run(page) {
      let rec = armFragment(page);
      await failFragment(page, rec, 502);
      page.clock.tick(1000);
      rec = fragmentFetches(page).at(-1);
      await failFragment(page, rec, 502);
      assertRetryBoundary(page, 3000);
    },
  },
  {
    name: "deferred/retry-spent",
    async run(page) {
      let rec = armFragment(page);
      await failFragment(page, rec, 502);
      page.clock.tick(1000);
      rec = fragmentFetches(page).at(-1);
      await failFragment(page, rec, 502);
      page.clock.tick(3000);
      rec = fragmentFetches(page).at(-1);
      await failFragment(page, rec, 502);
      const n = fragmentFetches(page).length;
      page.clock.tick(20000);
      assert.equal(fragmentFetches(page).length, n, "a third transient failure scheduled another retry");
      const el = page.document.querySelector(".vellum-deferred");
      assert.equal(el.classList.contains("is-failed"), true);
      assert.equal(el.getAttribute("data-vellum-loading"), null);
    },
  },
  {
    name: "deferred/404-no-retry",
    async run(page) {
      const rec = armFragment(page);
      await failFragment(page, rec, 404);
      const n = fragmentFetches(page).length;
      page.clock.tick(5000);
      assert.equal(fragmentFetches(page).length, n);
      const el = page.document.querySelector(".vellum-deferred");
      assert.equal(el.classList.contains("is-failed"), true);
      assert.match(el.title, /no longer in the document/);
    },
  },
  {
    name: "deferred/502-retries",
    async run(page) {
      await failFragment(page, armFragment(page), 502);
      assertRetryBoundary(page, 1000);
    },
  },
  {
    name: "deferred/503-retries",
    async run(page) {
      await failFragment(page, armFragment(page), 503);
      assertRetryBoundary(page, 1000);
    },
  },
  {
    name: "deferred/504-retries",
    async run(page) {
      await failFragment(page, armFragment(page), 504);
      assertRetryBoundary(page, 1000);
    },
  },
  {
    name: "deferred/typeerror-retries",
    async run(page) {
      await failFragment(page, armFragment(page), "typeerror");
      assertRetryBoundary(page, 1000);
    },
  },
  {
    name: "deferred/click-during-retry",
    async run(page) {
      const rec = armFragment(page);
      await failFragment(page, rec, 502);
      const el = page.document.querySelector(".vellum-deferred");
      const n = page.fetches.length;
      el.click();
      const clickFetch = page.fetches[n];
      assert.ok(clickFetch, "click during the retry wait did not fetch");
      assert.equal(clickFetch.loading, "1", "load did not set data-vellum-loading before awaiting");
      assert.equal(page.fetches.length, n + 1);
      page.clock.tick(1000);
      assert.equal(page.fetches.length, n + 1, "the retry timer fetched beside the click");
    },
  },
  {
    name: "deferred/render-replaces",
    async run(page) {
      const el = page.document.querySelector(".vellum-deferred");
      const rec = armFragment(page);
      http(rec, 200, `<span id="rendered-frag">done</span>`);
      await settle(page);
      assert.equal(page.document.body.contains(el), false);
      assert.equal(page.document.getElementById("rendered-frag").textContent, "done");
    },
  },
];

describe("viewer lifecycles", { concurrency: false }, () => {
  for (const row of rows) {
    test(row.name, async () => {
      const page = boot({ consent: row.consent });
      try {
        await row.run(page);
      } finally {
        page.close();
      }
    });
  }
});
