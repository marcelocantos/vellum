# State-machines pass: vellum

Date: 2026-12-09. Lens: state-machines, version 1. Product kind: long-running
localhost daemon (`serve-view`: Markdown view server, HTTP MCP listener, and
T3 Code plugin listener) with a browser-hosted document UI (`viewer/chrome.js`,
`editor/src/main.js`), plus stateless CLI/MCP conversion commands.
Repository: vellum. Branch: `filler/lens-state-machines-2026-12-09`.
This pass is record-only: no builds or test runs, no product-code edits, no
bullseye targets filed.

## Question

Is each lifecycle in vellum an explicit state machine or reconciler that
converges on a goal, or is it scattered flags, handlers and step-by-step plans?

## Revision and scope

Checked `git diff --stat bc38e56..master` (`master` is `33f7797`, four commits
past tag `v0.50.0` at `bc38e56`): the 40 changed files are 35 removed
`.release-notes-*.md` files, `CLAUDE.md`, `bucket/vellum.json`,
`bullseye.yaml`, `docs/lenses/steady-state.md`, and 3 lines of
`scripts/release-publish.sh`. Zero `.go`, `.js`, `.css`, `.m.src`, or
`launchd/` product files differ between `bc38e56` and `master`.

Per `docs/lenses/steady-state.md`, both installed LaunchAgent binaries are
dirty builds of `bc38e56` (`vcs.modified=true`), whose uncommitted trees cannot
be recovered. All counts and citations below come from `master` (`33f7797`),
which carries the committed `v0.50.0` product code.

The lens applies to the daemon's lifecycles (view + T3 server, file watcher,
in-flight render jobs, optimistic-concurrency writes, browser document/editor
sessions, deferred fragment hydration) and setup/release flows. Stateless
converters (`convert.Run`, `adf/`, `importer/`, `clipboard/`, `internal/*`) are
out of scope.

## Lifecycles and structural numbers

Mutation sites count post-declaration writes (excluding initial declarations).
Representable states multiply the cardinalities of the state-bearing fields
(booleans/nullables = 2; enums = variant count).

| Lifecycle | Where state lives | State-bearing fields | Mutation sites | Representable vs legal | Bug history (`git log`) | Transition coverage |
|---|---|---:|---:|---|---|---|
| Modal source editor (client) | `viewer/chrome.js:153,1387-1925`, `editor/src/main.js:159-168,246-280` | 12 (10 in `chrome.js`: `editorRoot.hidden`, `ed`, `editorModule`, `edStamp`, `edSaving`, `viewStale`, `edOpened`, `editorBanner` [4 kinds], `editorStateEl.dataset.kind` [4], `editorSaveBtn.disabled`; 2 in `main.js`: `dirty`, `saved`) | 40 in `chrome.js` across 9 functions (+ 4 in `main.js`) | 1,024 core (4,096 with `editorModule`, `edOpened`) vs **8** legal (`Closed`, `Loading`, `OpenFailed`, `Clean`, `Dirty`, `Saving`, `Conflict`, `ConfirmClose`) | 6 commits (`0b70cfc`, `6dc6bb9`, `34c5b1d`, `c7722b0`, `8f01267`, `b329e68`) | Happy path only in out-of-gate Playwright journeys (`editor/journey.cjs`, `scripts/viewer-t3-journey.cjs`); **0 executable tests in `cv gate`** |
| Document watch, reload & task-toggle session (client) | `viewer/chrome.js:350-365,512-708,748-769,1946-1961,2217-2312` | 9 (`waiting`, `loadStamp`, `pendingTask`, `consentEl.hidden`, `goneEl.hidden`, `toggleInFlight`, `watchedDuringToggle`, `closed`, `delay` [4]) + `toggleChain` | 22 direct writes (28 incl. helper calls) across 7 handlers | 256 (1,024 with backoff step) vs **6** legal (`Waiting`, `Viewing`, `ConsentPending`, `Toggling`, `Deleted`, `Navigating`) | 7 commits adding flags (`64d35df`, `528311b`, `1f0d7aa`, `92af72d`, `e070931`, `548d5f7`, `2447b84`/`8f01267`) | `viewer/task_test.go` only greps strings in `chromeJS`; 1 toggle + 1 reload in out-of-gate `viewer-t3-journey.cjs`; **0 executable tests in `cv gate`** |
| Deferred fragment hydration (client) | `viewer/chrome.js:1230-1369` | 6 per placeholder (`data-vellum-loading`, `.is-loading`, `.is-failed`, `aria-busy`, `.vellum-deferred-note`, `attempt` [3]) | 12 across 4 functions | 96 vs **4** active (`Pending`, `Loading`, `RetryWait`, `Failed`) + terminal `Rendered` | 2 commits (`4034bdb`, `b391c8b`) | Happy path in out-of-gate journeys; backoff, 502/503/504 retry, 404 stale id, and Retry click untested |
| File watch & quiescence (server) | `viewer/watch.go:143-446`, `watch_darwin.go:25-317`, `watch_other.go:18-136` | `pathMachine`: 8 (`subs`, `m.published`, `src`, `stop`, `state` [3], `deadline`, `published`, `reported`) + `pathNote`: 5; `kqWatch`: 4; `pollWatch`: 3 | `watch.go`: 23 across 7 methods; `watch_darwin.go`: 7 across 3 methods; `watch_other.go`: 7 across 2 methods | `pathMachine`: 96 (192 w/ `reported`) vs **6** legal; `pathNote`: 32 vs **6**; `kqWatch`: 16 vs **3**; `pollWatch`: 8 vs **2** | 3 commits (`64d35df` → `548d5f7` rewrite to kqueue machine; `5782c26` Windows rename); **0 bugs since `548d5f7`** | 10 / ~16 cells in `viewer/watch_test.go` (real FS + timers); 6 cells untested (unlink/rename while settling, `reconcile`, error backoff, same-stamp content in `Present`, unlink in `Absent`) |
| Optimistic-concurrency document writes (server) | `viewer/edit.go:119-203`, `viewer/task.go:59-124`, `viewer/server.go:117` | 2 (`Server.writeMu` + on-disk stamp) | 2 write endpoints (`handleTaskToggle` locks `writeMu`; `handleEdit` PUT does not) | 2 lock states × 2 writers; **lost-update race** open on `handleEdit` | 4 commits (`64d35df`, `92af72d`, `0b70cfc`, `2447b84`) | Sequential tests in `viewer/edit_test.go` and `viewer/task_test.go`; no concurrent PUT/PUT or PUT/toggle test |
| Render jobs & caches (server) | `viewer/lazy.go:146-242`, `viewer/fit_remote.go:37-117`, `viewer/server.go:557-656`, `viewer/actions.go:40-123`, `viewer/viewer.go:196-260` | `flightGroup`: 2 (`calls[k]`, `done`); `remoteFit`: 4 (`done`, `fit`, `ok`, `at`); on-disk cache: `<hash>.html`/`.pdf`, `.stamp`, `.tmp`, `frag-<id>.html` | `flightGroup`: 4; `remoteFit`: 5; cache writes in 4 functions (`renderMarkdown`, `handlePDF`, `writeCachedFragment`, `pruneCache`) | `flightGroup`: 4 vs **2**; `remoteFit`: 16 vs **3** (with 1h / 10m TTLs) | 3 commits (`b8a6760`, `b391c8b`, `619656d`); `eb50d05` tracks `🎯T111` (Mermaid timeout under load) | `flightGroup` coalescing tested (`lazy_test.go`); panic path, `remoteFit` TTL expiry & concurrency, and concurrent HTML/PDF cache misses untested |
| View server + T3 plugin + roots + auto-start | `viewer/server.go:129-131,319-374`, `viewer/t3.go:303-392,592-676`, `viewer/roots.go:164-217`, `viewer/ensure.go:21-57` | Daemon: 4 (`ctx`, view srv, T3 srv, manifest); roots: 2 (`grantsLoaded`, `granted`); `t3Activate`: 0 persistent (1s select) | Daemon: 6; roots: 2 (`loadGrantsLocked`, `grant`) | Daemon: 16 vs **4** (`Starting`, `Serving`, `ShuttingDown`, `Stopped`); roots: 4 vs **2** | `15bffe5`, `b62c02f`, `90a21a2` | `t3_test.go`, `roots_test.go`, `viewer_test.go` cover startup, advertise/remove, activate timeout/local/remote, grants |

## Findings

Ranked by structural risk, concrete defects found in source, and bug history.

### 1. Client modal editor and document session (`viewer/chrome.js`) — flag soup, scattered DOM mutations, and 6 concrete edge-case bugs

**Symptoms matched:** flag soup, transitions inside event handlers, illegal
states representable (1,024 vs 8 for the editor; 256 vs 6 for watch/toggle),
repeated historical commits adding another flag (`loadStamp`, `waiting`,
`pendingTask`, `toggleInFlight`, `watchedDuringToggle`, `edSaving`, `viewStale`,
`edOpened`), and duplicated retry/backoff logic (`startWatch` at lines 620,
699–705 vs `hydrateDeferred` at lines 1237, 1325–1330).

Concrete illegal states and races present on `master`:

1. **Stuck `"Saving…"` status when typing during an in-flight save**
   (`viewer/chrome.js:1747, 1765-1767`; `editor/src/main.js:163-168, 274-277`).
   `saveEditor` calls `setEditorState("Saving…", "")`. If the user types while
   the PUT is in flight, `handle.markSaved(snap)` leaves `dirty === true`, so
   `updateDirty` sees `now === dirty` and returns without invoking `onDirty`,
   and line 1767 (`if (!handle.isDirty()) setEditorState("Saved", "saved")`) is
   skipped. `edSaving` returns to `0`, but the status stays `"Saving…"` until
   the next save or full undo.
2. **Stale `openEditor` race across close-and-reopen while loading**
   (`viewer/chrome.js:1682-1728`). Closing during `Promise.all([editorModule,
   fetchSource()])` and immediately reopening launches a second load with no
   generation token (unlike `tocFillGen` at line 962). Both completions see
   `editorIsOpen() === true && !ed`; the first to resolve wins, potentially
   mounting the earlier source, stamp, and selection.
3. **Unserialized `reloadEditorFromDisk()`** (`viewer/chrome.js:1781-1796`).
   Two rapid watch stamps while clean issue two concurrent `fetchSource()`
   calls with no generation guard; an older response can overwrite a newer
   buffer and `edStamp`.
4. **Watch `"delete"` and `"rename"` ignore `editorIsOpen()`**
   (`viewer/chrome.js:641-663`, `2284-2288`). Receiving `"delete"` permanently
   closes the watch socket (`closed = true`) and unhides `goneEl` while the
   editor is open; `document` keydown checks `goneEl` first (line 2285), so
   Escape dismisses the hidden `goneEl` instead of closing the editor.
   Receiving `"rename"` closes the socket and calls `location.replace(...)`
   even with unsaved edits; if `beforeunload` lets the user cancel, the watch
   socket is permanently dead.
5. **`"Save and close"` dead-ends when `edSaving > 0`**
   (`viewer/chrome.js:1742, 1840-1842`). `saveEditor()` immediately returns
   `Promise.resolve(false)`, leaving the unsaved-changes banner up with no
   action or feedback.
6. **External write dropped during `edSaving > 0`**
   (`viewer/chrome.js:1819-1830`). If our PUT commits on disk and an outside
   write lands before our HTTP response returns, `editorNoticeStamp` drops the
   external stamp on `if (!ed || edSaving || stamp === edStamp) return`; when
   our PUT response arrives, `edStamp` adopts our older stamp and the clean
   editor never follows the external write.

Related minor issues in the same file:
- Consent cancellation is duplicated in 3 handlers (`chrome.js:759-765`,
  `2219-2225`, `2292-2298`).
- Modal overlay precedence across 5 independent flags (`goneEl`, `consentEl`,
  `editorRoot`, `lightbox`, mobile `toc`) is ad hoc in `document.keydown`
  (`1931`, `2284-2312`), and `scheduleFocusScrollPane` (`303-304`, `314-315`)
  forgets `consentEl` and `goneEl`.
- **Deferred-fragment duplicate fetch during retry backoff**
  (`viewer/chrome.js:1322-1329, 1363`): `el.removeAttribute("data-vellum-loading")`
  runs *before* scheduling the transient 1 s / 3 s `setTimeout`, while
  `.is-loading` stays set. Clicking the placeholder during backoff passes both
  `!el.classList.contains("is-failed")` and `data-vellum-loading !== "1"`,
  launching a second concurrent fetch alongside the pending timer.

**Classification:** Characterisation ratchet is **mechanical**; consolidating
the editor/session flags and fixing the edge transitions is **design** (changes
observable edge-case behaviour; owner decides `delete`/`rename` semantics while
editing). To earn its place, the rewrite must **shrink** line count and places
to read by replacing the 23 scattered imperative DOM writes (`setEditorState`,
`showEditorBanner`, `hideEditorBanner`, `editorSaveBtn.disabled`) with one
`edState` (`phase` + `openGen`/`reloadGen`) and one `syncEditorUI()` function —
not by adding a verbose JS action/effect-table framework.

### 2. Server optimistic-concurrency lost-update race on `PUT /_vellum/edit` (`viewer/edit.go:166-182`)

**Symptom matched:** lost-update shape (state read, decided on, then written
without a lock from concurrent HTTP handler goroutines).

`Server.writeMu` (`viewer/server.go:115-117`) exists specifically to serialize
the stamp check and atomic write in `handleTaskToggle` (`viewer/task.go:92-120`).
`handleEdit` PUT (`viewer/edit.go:166-182`) performs `statServed` → `current !=
expected` → `writeServed` on the exact same Markdown files **without holding
`s.writeMu`**. Two concurrent `PUT /_vellum/edit` requests carrying the same
stamp, or a `PUT /_vellum/edit` racing a `POST /_vellum/task-toggle` with the
same stamp, can both pass the stamp check and silently overwrite each other.

**Classification:** **Mechanical** (once a concurrent characterisation test is
in place): acquiring `s.writeMu` around lines 166–182 of `viewer/edit.go`
matches `handleTaskToggle`, introduces no nested locks (`writeServed` does not
lock `writeMu`), and enforces the documented 409 contract under concurrency
with zero external behaviour change on serialized requests.

### 3. Server render-job & cache concurrency edge cases (`viewer/server.go`, `viewer/actions.go`, `viewer/viewer.go`, `viewer/lazy.go`, `viewer/fit_remote.go`)

**Symptoms matched:** missing cleanup on abnormal exit, concurrent writes to
shared cache paths without coalescing or unique temps, and wall-clock coupling
blocking transition tests.

1. **`renderMarkdown` fixed temp name + `pruneCache` deleting active temps**
   (`viewer/server.go:641`, `viewer/viewer.go:210`): `renderMarkdown` writes to
   fixed `cachePath + ".tmp"` (unlike `writeCachedFragment` in `lazy.go:128`,
   which uses `os.CreateTemp`), so two concurrent cache-miss GETs for the same
   Markdown file race on the same temp file; meanwhile `pruneCache`
   unconditionally removes every `*.tmp` file in the cache dir, including one
   currently being written by another request.
2. **`handlePDF` writes directly to `cachePath` with no temp file or flight
   coalescing** (`viewer/actions.go:89-115`): two concurrent PDF downloads of
   an uncached file run two WeasyPrint/Prince processes writing directly to
   `cachePath` simultaneously, while `http.ServeFile` (`actions.go:122`) can
   serve a partially written file.
3. **`flightGroup.do` leaks on panic** (`viewer/lazy.go:167-175`): `delete(g.calls,
   key)` and `close(c.done)` are not in a `defer`, so a panic in `fn()` leaves
   the key wedged forever and deadlocks all waiting goroutines.
4. **`remoteFits` bypasses `s.now()`** (`viewer/fit_remote.go:71, 88, 108`):
   calls `time.Now()` directly instead of `s.now()`, so the `remoteFitTTL`
   (1 h) and `remoteFitFailedTTL` (10 m) expiry transitions cannot be ratcheted
   in unit tests.

**Classification:** **Mechanical** (local fixes guarded by unit tests; no
architecture or wire-format change). Adding a full `flightGroup` to
`cachedHTML` / `handlePDF` is optional; unique temp files + atomic rename +
skipping young `.tmp` files in `pruneCache` already eliminates corruption.

### 4. Server file watcher (`viewer/watch.go`, `watch_darwin.go`, `watch_other.go`) — already an explicit state machine; test gaps only

`pathMachine` (`watch.go:143-446`) was explicitly designed as a 3-state machine
(`watchAbsent`, `watchSettling`, `watchPresent`) in `548d5f7` and has had
**zero** lifecycle bugs in git history since then. Rewriting its 61-line
`loop()` into an effect-enum + lookup-table would **increase** line count and
machinery, failing the lens's shrink-code rule. No table rewrite is proposed.

Two small items are worth noting:
- **Transition coverage gap:** `viewer/watch_test.go` drives real OS kqueue /
  polling with 50 ms–2 s waits and misses 6 transitions (`Settling` +
  `unlinked`/`renamed`, `reconcile` fallback when `stamp()` fails after
  timeout, `src.wait` error/reopen backoff, spurious same-stamp `content` in
  `Present`, `Absent` + `unlinked`). A deterministic table test over
  `pathMachine` with a fake `pathSource` closes all 6 without slowing the gate.
- **Minor state hygiene:** `pathNote` uses 4 booleans + 1 string (32
  representable values for 6 event kinds), and `run()` resets `state =
  watchAbsent` on error (`watch.go:377`) without clearing `published` /
  `m.published` (so a subscriber joining during the 400 ms reopen backoff gets
  the pre-error stamp). Cleaning `pathNote` into a tagged enum only pays off if
  net lines stay flat or fall.

## Proposed targets

Desired states for intake. Not filed. Ratchets come first; implementation
targets depend on their ratchet.

1. **Client lifecycle characterisation ratchet (Mechanical).**
   A fast, deterministic Node test suite wired into `cv gate` (no browser
   required) that drives the existing `viewer/chrome.js` editor, watch/reload,
   task-toggle, and deferred-fragment lifecycles through every transition they
   allow today, pinning boundary constants on both sides (`RETRY_DELAYS_MS` cap
   of 2 retries, watch backoff steps `1000/2000/5000/15000 ms`,
   `SEL_PRESS_TTL_MS` 2000 ms). Verified by mutating both conditions and
   constants in `chrome.js` and confirming each mutation fails a named row.
   Trade-off: adds a Node test step to `cv gate` (Node is already a required
   dependency for KaTeX/mmdc).

2. **Server lifecycle characterisation ratchet (Mechanical).**
   Added to `go test ./viewer/...` (`cv gate`):
   - deterministic table test covering every `(watchState, event)` cell of
     `pathMachine` via a fake `pathSource`, pinning `watchQuiescence` (50 ms)
     and reopen backoff (400 ms) on both sides;
   - concurrency tests for `PUT /_vellum/edit` vs `PUT /_vellum/edit` and
     `POST /_vellum/task-toggle` with the same stamp, `flightGroup.do`
     including panic recovery, `remoteFit` TTL boundaries (`1h` / `10m`), and
     concurrent cache-miss `cachedHTML`/`handlePDF` + `pruneCache`.

3. **Close server write & cache concurrency races (Mechanical; depends on Target 2).**
   - Acquire `s.writeMu` around the stat-check-write critical section in
     `handleEdit` PUT (`viewer/edit.go:166-182`).
   - Wrap `flightGroup.do` cleanup (`delete` + `close`) in `defer`
     (`viewer/lazy.go:167-175`).
   - Use `s.now()` in `viewer/fit_remote.go` (`knownRemoteFit`,
     `measureRemote`).
   - Use `os.CreateTemp` + rename in `renderMarkdown` (`viewer/server.go:641`)
     and `handlePDF` (`viewer/actions.go:89-115`), and leave recent `.tmp`
     files untouched in `pruneCache` (`viewer/viewer.go:210`).
   - Acceptance: Target 2's concurrency and TTL tests pass under `-race`;
     structural mutation sites unchanged or fewer.

4. **Consolidate `viewer/chrome.js` editor, watch/toggle, and deferred-fragment state (Design — owner decision required; depends on Target 1).**
   - Replace the 10 scattered editor flags and 23 imperative DOM writes with a
     single `edState` object (`phase` enum + `openGen`/`reloadGen` + `dirty` +
     `viewStale`) and one `syncEditorUI()` projection; unify modal overlay
     precedence and deduplicate the 3 consent-cancel handlers; replace the
     deferred-fragment boolean/class mix with one `data-vellum-state`
     (`pending | loading | retrying | failed`).
   - Fixes all 6 concrete editor/watch bugs and the deferred-fragment
     retry-click race listed in Finding 1.
   - Owner decision required on desired transitions when `"delete"` or
     `"rename"` arrives over `/_vellum/watch` while the editor has unsaved
     edits (e.g. show an in-editor banner and keep the buffer saveable, rather
     than unhiding `goneEl` underneath or forcing `location.replace`).
   - Acceptance: `chrome.js` editor/session state-bearing fields fall from
     12 → ≤6, mutation sites from 40 → ≤15, representable core states from
     1,024 → ≤16, **and** total lines of `viewer/chrome.js` for those sections
     fall; Target 1 updated to pin the fixed transitions.

## Not findings

- **Server `ListenAndServe` + `serveT3` + `t3Activate` (`viewer/server.go`,
  `viewer/t3.go`):** clean context cancellation, `t3Done` join before return,
  content-verified discovery file removal, and a 20-line single-select
  `t3Activate` budget.
- **T3 plugin WebSocket (`serveT3Socket`) & HTTP MCP sessions
  (`mcp/server.go`):** request/response loop and SDK-managed HTTP sessions
  (`SessionTimeout: 30m`); framework-owned lifecycles.
- **`EnsureViewServer` (`viewer/ensure.go`):** linear probe → detached spawn →
  50 ms readiness poll; naturally converges on port-bind exclusivity.
- **`Server` granted roots (`viewer/roots.go`):** 2 fields (`grantsLoaded`,
  `granted`), 2 mutation sites under `rootsMu`.
- **Small browser UI toggles in `viewer/chrome.js`:** theme cycle (already an
  explicit 3-value enum with pure `nextTheme`), splitter drag (single boolean),
  TOC BFS fill (generation counter `tocFillGen`), lightbox (2 booleans).
- **Install, service, launchd, and release scripts (`viewer/install_darwin.go`,
  `viewer/service_windows.go`, `launchd/run-view*.sh`,
  `scripts/release-publish.sh`, `scripts/post-release-check.sh`):** linear
  operator-invoked commands or OS-supervised startup wrappers.
- **Stateless converters (`convert.Run`, `adf/`, `importer/`, `clipboard/`,
  `internal/*`):** pure or single-shot pipelines with no persistent lifecycle.

## Seen, not examined

- `viewer/install_darwin.go:143, 158`: `writeAppBundle` runs `os.RemoveAll`
  on `Vellum Viewer.app` before `compileApplet` succeeds, so a `clang` failure
  destroys a previously working app bundle instead of swapping a staged build.
- `viewer/applet_darwin.m.src:18, 60`: `openedAny` is written and never read.
- `scripts/release-publish.sh:54-57`: aborts if the GitHub tag release already
  exists, so a failure in `release-tap.sh` or `release-scoop.sh` cannot be
  recovered by rerunning `release-publish.sh` from the start.
- `viewer/fit.go:87` (`s.fits`) and `viewer/fit_remote.go:54` (`s.remote.byURL`):
  unbounded in-memory maps with no eviction of expired/old entries (already
  noted in `docs/lenses/steady-state.md`).
- `viewer/server.go:636` / `viewer/actions.go:92` vs `docs/lenses/write-path.md`:
  disk write amplification and cache pruning I/O belong to the `write-path`
  lens, not `state-machines`.
