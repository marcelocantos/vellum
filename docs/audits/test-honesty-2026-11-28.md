# Test honesty — 2026-11-28

Audit kind: `tests`. Repository: vellum, branch `filler/audit-all-2026-11-28`. Method: reading only. Nothing was compiled, tested, or run. Every finding is marked by reading.

Status: complete. The checklist below is the in-scope tree (`git ls-files`, vendored and generated files excluded). A box is ticked only after that file was read in full. Findings below are from those files plus the Go 1.27.4 `testing` source used to interpret the skip census.

Coverage: 278 of 278 in-scope files read in full. Excluded as vendored or generated: 154 (KaTeX fonts and `katex.min.css`, `viewer/editor/editor.js` and `viewer/editor/chunks/*`, `editor/package-lock.json`, `go.sum`, and binary fixtures).

## Findings

### The skip census exempts a skip only when the skip reason says pasteboard

Severity: high. The gate's own comment says a pasteboard skip is the one allowed exception, and any other skip is a lost test. The script does not look at the reason, so the exception does not work, and a test whose name contains `pasteboard` can skip for any reason and still balance the count.

By reading. `cvfile` lines 66–72 count `--- SKIP` lines and compare that count to how many lines from `grep -B1 -- "--- SKIP"` contain `pasteboard`. Go 1.27.4 prints the reason after the marker, not before it. `src/testing/testing.go` line 910 (Homebrew Go 1.27.4) says the buffered log is displayed after the `--- FAIL` line, and `flushToParent` (`testing.go` lines 897–914) concatenates `c.output` onto the marker. With `go test -v` the line immediately before `--- SKIP` is `=== RUN   TestName`.

`clipboard/clipboard_darwin_test.go` lines 39–40 and 50–59 require the reason to mention pasteboard, and the tests that call `requirePasteboard` are `TestWriteRoundTrip`, `TestWriteFragmentsHTMLAndStripsLineSeparators`, `TestFileRefRoundTrip`, `TestWriteSurvivesUnreachableTextKitAgent`, and `TestWriteKeepsAppKitRouteWithWindowServerDenied`. None of those names contain `pasteboard`, so a real pasteboard skip makes `all != pb` and fails the census. The census goes green on Colossus only because those tests do not skip there. A later test named `TestPasteboardSomething` that skips with `t.Skip("mmdc missing")` matches `pasteboard` on the `--- SKIP:` line itself and is exempt.

Smallest change, in `cvfile` `!skip-census`, replacing the `pb=` line and the equality test:

```sh
reasons=$(echo "$out" | awk '/--- SKIP:/{getline; print}')
bad=$(printf '%s\n' "$reasons" | grep -v pasteboard || true)
echo "skipped=$(echo "$out" | grep -c -- '--- SKIP' || true)"
if [ -n "$bad" ]; then
  echo "ERROR: non-pasteboard skip(s) with VELLUM_REQUIRE_DEPS=1"
  printf '%s\n' "$bad"
  exit 1
fi
```

That reads the reason line, which is the line `awk` takes with `getline` after `--- SKIP`. Confirm with `go test ./clipboard/ -count=1 -race -v` on a machine where the pasteboard skips, and with a throwaway `t.Skip("no pasteboard word")` that must fail the census. Left unrun.

### A Markdown to PDF test fails when the page text is missing, including when pdftotext is absent

Severity: high. `TestConvert_EndToEnd` is the end-to-end renderer check. A PDF that is a valid header and nothing else passes when `pdftotext` is not on `PATH`, and that path is a `return`, not a `t.Skip`, so the skip census cannot see it.

By reading. `convert/convert_test.go` lines 89–91:

```go
if _, err := exec.LookPath("pdftotext"); err != nil {
    t.Logf("pdftotext not on PATH; skipping textual content check")
    return
}
```

Lines 68–87 only require a non-empty file whose first bytes are `%PDF-`. The macOS gate's `!deps-present` (`cvfile` lines 19–21 and 50–51) requires `pdftotext` before `!test`, so a normal `cv gate` on Colossus does run the text check. The Windows half (`scripts/windows-gate.sh` lines 94–95) sets `VELLUM_REQUIRE_DEPS=1` and runs `go test`. It does not check that `pdftotext` exists, and this test never calls `testdeps.Need`. A missing or broken `pdftotext` leaves the test green.

Smallest change: at the start of `TestConvert_EndToEnd`, `testdeps.Need(t, "pdftotext")`, and delete the `LookPath` branch so a missing tool fails under `VELLUM_REQUIRE_DEPS=1` and skips (and therefore fails the census) otherwise.

### PDF import fails when the extracted words are not in the Markdown

Severity: high. The smoke test's text check cannot fail.

By reading. `importer/importer_test.go` lines 124–130:

```go
if !strings.Contains(r.Markdown, "PDF import") {
    t.Fatalf("md=%q", r.Markdown)
}
if !strings.Contains(r.Markdown, "VellumPDF") && !strings.Contains(r.Markdown, "Hello PDF") {
    t.Logf("md=%s", r.Markdown)
}
```

`PDF import` is the heading `ImportPDF` always writes (`importer/pdf.go` line 109), before it appends pdftotext output (lines 118–127). Empty extracted text still contains that heading. The words from the HTML fixture are only logged. Page images are asserted (lines 131–141), so a run that rasterises and then drops the text still passes. Lines 117–119 also turn a WeasyPrint failure into `t.Skip` after `testdeps.Need` already succeeded. On the gate that skip is not in the Windows allow-list and does not say pasteboard, so the census goes red. The log-instead-of-fail stands either way.

Smallest change: replace the `t.Logf` with `t.Fatalf("extracted text missing the document: %s", r.Markdown)`, and replace the WeasyPrint `t.Skipf` with `t.Fatalf`.

### An unknown fragment kind is a per-fragment error

Severity: medium. The failure message describes a check the test does not make. A silent drop or a successful render of kind `nope` passes.

By reading. `convert/fragment_test.go` lines 121–126:

```go
if _, err := RenderFragments(context.Background(), []Fragment{{ID: "0000000000000000", Kind: "nope"}}); err != nil {
    t.Fatalf("unknown kind must be a per-fragment error, got %v", err)
}
if r := results[ok.ID]; r.Err != nil {
    t.Fatal(r.Err)
}
```

The map from the unknown-kind call is discarded. `results` is the map from the earlier call (line 108). The test fails only when `RenderFragments` returns a non-nil error, which is the opposite of the property named in the message, and then rechecks the previous success.

Smallest change:

```go
unknown, err := RenderFragments(context.Background(), []Fragment{{ID: "0000000000000000", Kind: "nope"}})
if err != nil {
    t.Fatalf("unknown kind returned a call error %v; want a per-fragment error", err)
}
if r := unknown["0000000000000000"]; r.Err == nil {
    t.Fatalf("unknown kind result = %+v, want a per-fragment error", r)
}
```

### An HTML import that names an image fails when that image is not on disk

Severity: medium. The test's name is the property. The body cannot fail for it.

By reading. `importer/importer_test.go` lines 62–98 (`TestImportBytes_HTMLWithImageExtractsMedia`) call `ImportFile` and assert that the Markdown contains `Hi` and that `MediaDir` is non-empty. The comment on lines 94–95 says assets may be empty. `ImportFile` (`importer/importer.go` lines 83–105) calls `EnsureMediaDir` before pandoc and returns that directory even when pandoc extracts nothing. `MediaDir != ""` is true whenever the cache directory was created.

Smallest change, after the `ImportFile` error check:

```go
if len(r.Assets) != 1 {
    t.Fatalf("assets = %v, want the one png", r.Assets)
}
if !strings.Contains(r.Markdown, r.Assets[0]) {
    t.Fatalf("markdown does not reference %s:\n%s", r.Assets[0], r.Markdown)
}
```

### A legacy .doc file is rejected as an unrecognised binary, and the test says so

Severity: medium. Any error is treated as the desired rejection, and a nil error fails only when the returned text contains a NUL.

By reading. `convert/corpus_test.go` lines 301–316. `os.Stat` failure skips (line 304), which the macOS census would flag. On success:

```go
if err != nil {
    return // Rejecting it outright is the desired behaviour.
}
if res != nil && strings.ContainsRune(res.Content, 0) {
    t.Errorf(...)
}
```

`checkInferredText` (`convert/run.go` lines 608–624) rejects non-UTF-8 or a NUL when the format was inferred. The committed fixture `convert/testdata/corpus/visual/visual.doc` is an OLE compound file: 19456 bytes, header `D0 CF 11 E0`, 17407 NUL bytes, not valid UTF-8. `checkInferredText` therefore returns an error, and the test returns at line 311 before the only assertion. That assertion is dead for the fixture that is in the tree. Any other error (a read error, a pandoc error, a rejection with a different message) also returns success. A nil error whose content has no NUL passes, which is the regression that strips the zeros and hands the rest back. The manifest comment at `convert/testdata/corpus/visual/manifest.yaml` lines 50–55 still says the product returns the OLE bytes with a nil error.

Smallest change:

```go
if err == nil {
    t.Fatalf("legacy .doc returned nil error and %d bytes", len(res.Content))
}
if !strings.Contains(err.Error(), "not a recognised document format") {
    t.Fatalf("err = %v, want the inferred-binary rejection", err)
}
```

Add a second case that writes `[]byte{0xff, 0xfe, 'A'}` to a temp `note.doc` with no `from.format`, so the oracle is not "this fixture happens to contain a zero byte".

### The Windows gate runs the served-root refusal tests

Severity: high. The tests that pin "every route refuses a path outside the opened folder" are compiled out of the Windows half of `cv gate`.

By reading. `viewer/roots_test.go` line 4 is `//go:build !windows`. Lines 6–7 say the file is the symlink half. The body is the whole refusal suite. `TestServed_EveryRouteRefusesPathsOutsideItsRoots` (line 126) opens `docs/note.md`, then requires 403 and no `SECRET-BYTES` on view, edit, task toggle, watch, fragment, PDF, clipboard, and reveal for an outside markdown file, a symlink out, a directory symlink, and a missing path (lines 150–172). It also refuses raw `..`, `%2e%2e`, and double-encoded dots (lines 176–190), and checks the outside file was not written (lines 195–198). `TestServed_GrantsComeOnlyFromTheUser` (line 245) refuses same-origin and cross-site opens. `TestServed_GrantSurvivesRestart` (line 304) reloads `roots.json`. `TestHome_ListsOnlyServedDocuments` (line 429) hides a stale recent entry. None of those need a symlink to be a meaningful test, and all of them are in this file. `scripts/windows-gate.sh` runs `go test ./...` on the VM, so none of those run there. The Windows-only path test is `viewer/winpath_test.go` `TestWindowsURLPathToFS`, which checks six strings against `windowsURLPathToFS` (`viewer/server.go` lines 715–728) and does not open a route. `viewer/probe_test.go` line 4 is also `//go:build !windows`, so the reveal/watch swap-after-check (`TestRevealAndWatch_NoticeASwapAfterTheCheck`) never runs on Windows either. `viewer/pdf_attack_test.go` lines 86–91 call `os.Symlink` with no build tag, so the VM can create symlinks well enough for that test; the roots file is excluded anyway.

Smallest change: move the non-symlink route cases into a file with no build tag, and keep symlink setup under `//go:build !windows`. Until that split, the Windows gate does not decide 🎯T63.

### The Mermaid confine hook is what Windows runs, and a skip of that test is not an automatic pass

Severity: medium. One security test never runs on Windows, and the gate requires that it skip, for any reason.

By reading. `convert/mermaid_confine_test.go` lines 50–53:

```go
if runtime.GOOS == "windows" {
    t.Skip("shebang mmdc is the non-Windows launch")
}
```

`scripts/windows-gate.sh` lines 36–38 allow `TestMmdcCommand_ImportsTheConfineHook` by name, and lines 119–123 fail the gate if that test stops skipping. The allow-list does not look at the reason. A skip of `node not on PATH` for that same test is green. The assertion that Windows would care about is lines 64–79: `node --import` of the confine hook. `TestMermaid_RefusesARenderTheHookDidNotConfine` does have a Windows shim branch (lines 98–109) and does run on the VM. `TestMermaid_ConfinedMatchesUnconfinedAndFetchesNothing` (line 130) is a real differential: benign diagrams must match an unconfined `mmdc` pixel for pixel, hostile diagrams must not hit the probe and must not draw its blue, and two unconfined controls (lines 263–272) fail the test if the diagram would not have drawn blue anyway. A `quiet` case that errors still counts probe hits (lines 242–244) before returning. That test is not a self-compare. It runs on Windows when `mmdc` and `node` are present. The hook argv does not.

Smallest change: on Windows, write the `.cmd` shim the refusal test already builds, call `mmdcCommand`, and assert `cmd.Args` contains `--import` and the hook bytes. Then delete the name from `allowed_skips`.

### Browser journeys that can fail are not part of the gate

Severity: high for the security journey, medium for the layout and editor journeys. They are real checks. `cv gate` never runs them, so a failure there leaves the gate green.

By reading. `cvfile` line 85: `!gate: fmt vet test skip-census cli-contract windows`. `Makefile` lines 27–83 define `test-table-headers`, `test-table-layout`, `test-svg-fit`, `test-chrome`, `test-viewer-security`, `test-t3`, and `test-editor` as separate targets. None is a prerequisite of `gate` or `bullseye`. `scripts/viewer-security-journey.cjs` lines 237–266 check that a hostile document did not set `window.__pwned`, left no `javascript:` links, and did not cover the toolbar. The rest of that file exits 1 when CSP reports no violation, the editor save misses the disk, a task line other than the one clicked changes, or a path outside the opened folder is served. `waitFor` throws when its deadline passes. `editor/journey.cjs` throws from `check` when the editor's selection, scroll token, save bytes, or theme colour miss. `scripts/viewer-t3-journey.cjs` records the same kind of miss and exits 1. Its gateway is a local copy of the rules named in that file's header, not the T3 process. That journey is the browser oracle. The unit oracle is `activeContent` in `internal/safehtml/safehtml_test.go` lines 17–87, which parses with `golang.org/x/net/html` and a denylist. Inside an SVG it does not flag `<style>` or a `style` attribute (lines 15–16 and 36–38 and 57). That matches the sanitiser: `cleanSVGNode` (`internal/safehtml/safehtml.go` lines 424–440) keeps SVG style and drops `on*` attributes, and `TestDocument_KeepsInlineSVG` (lines 213–240) pins a kept `<style>` and `style="stroke:blue"`. It is not a test agreeing with itself by accident. It also cannot see a browser follow a `url()` inside that kept CSS. `viewer/pdf_attack_test.go` `TestPDF_EngineReachesNothingTheDocumentNames` (line 36) does put `@import` and `url()` in an SVG `<style>` (lines 145–147) and fails if the recorder is hit or a 7×5 outside image is embedded. That test is in `go test` and therefore in the gate, for WeasyPrint. Prince is added only when `LookPath` succeeds (lines 38–41). `FuzzDocument` (line 287) uses the same `activeContent` oracle. `go test` runs its seeds; `cv gate` has no `-fuzz` flag, so the fuzzer loop never runs. `TestServer_DocumentCSP` (`viewer/sanitize_test.go` lines 186–239) checks `default-src 'none'` and the tokens inside `script-src`. It does not look at `style-src` or `img-src`, so a later `style-src *` stays green.

`viewer/chrome_test.go` `TestChromeCSS_TablesBreakOutAndAutosize` (from line 237) asserts that `chromeCSS` contains particular source strings, including `760px` and `table-layout: auto`. It does not lay out a page. The layout journey is the thing that would fail if those declarations did not do what they say, and it is outside the gate.

Smallest change that makes the security claim honest: add a gate component that runs `make test-viewer-security` and fails the gate on a non-zero exit. The same for `test-chrome` and `test-table-layout` if the table and chrome claims are part of what "green" means. Leaving them optional is an owner decision; the gate as written does not decide them.

### Hygiene evidence fails when the claim it states is false

Severity: medium. Two declared correctness checks stay green for a claim the tree already contradicts, because the evidence is a substring the executor chose.

By reading.

- `hygiene.yaml` lines 45–50. `correctness.tests` says the gate is fmt, vet, race, skip-census, and the CLI contract. The evidence is `(?m)^!gate: fmt vet test skip-census cli-contract`. `cvfile` line 85 is `!gate: fmt vet test skip-census cli-contract windows`. The regex matches a prefix. Deleting `windows` from the gate line leaves the hygiene item satisfied.
- `hygiene.yaml` lines 109–120. `correctness.windows` says the VM run has 0 skips. `scripts/windows-gate.sh` lines 36–38 require one skip and fail if it disappears. The evidence is that `clipboard/clipboard_windows.go` contains `HTML Format`, which does not change when the allow-list grows.
- `hygiene.yaml` lines 122–130. `correctness.fuzzing` reason says there are no Fuzz targets. `internal/safehtml/safehtml_test.go` line 287 is `func FuzzDocument`. The evidence is only `absent: {make_target: fuzz}`.

Smallest change: anchor the gate evidence so the line must end with `windows`; point `correctness.windows` at `allowed_skips` and state the one allowed skip; change the fuzzing reason to "`FuzzDocument` seeds run under `go test`; the fuzz loop and a `make fuzz` target do not".

### `cv gate` fails when `--help-agent` exits non-zero

Severity: low. The contract command ignores the binary's status.

By reading. `cvfile` line 81: `./$binary --version && ./$binary --help >/dev/null && ./$binary --help-agent | head -5 >/dev/null` inside `sh -c` with no `pipefail`. `head` exiting 0 hides a non-zero status from `--help-agent` as long as five lines were written. `--version` and `--help` are not in a pipe and do fail the gate.

Smallest change: `set -o pipefail` in that `sh -c`, or drop the pipe and check a fixed string from `--help-agent` the way `cmd/vellum/main_test.go` `TestRun_HelpLong` checks `--help`.

### The AppKit clipboard route is still checked when the importer returns an error

Severity: low. The fetch check runs. The stylesheet check does not.

By reading. `clipboard/fetch_darwin_test.go` lines 18–30. `TestAppKitRichTextFetchesNothing` always asserts that the fixture recorded no HTTP requests. If `appKitRichText` returns an error, it logs and returns before the assertion that the RTF does not contain `\red255\green0\blue0`. An error that still applied the `file:` stylesheet passes.

Smallest change: on error, `t.Fatal(err)` when `VELLUM_REQUIRE_DEPS=1` is not the right switch (this is not a missing binary). Assert the colour is absent whenever `rtf` is non-nil, and `t.Fatalf` when the error is nil and the colour is present. If a nil importer is an acceptable environment, keep the log only when `rtf` is empty.

### The document page's style and image CSP directives are the ones the test names

Severity: medium. `TestServer_DocumentCSP` is the second layer behind the sanitiser. It fails when `script-src` loosens. It does not read `style-src` or `img-src`, so those directives can change and the test stays green.

By reading. `viewer/csp.go` lines 67–75 set a document page to `style-src 'self' 'unsafe-inline' https:` and `img-src * data: blob:`. The comment at lines 46–49 says images, fonts, and styles may come from anywhere a document links. `viewer/sanitize_test.go` lines 204–221 require `default-src 'none'`, ban a fixed token list inside `script-src` only, and check `connect-src`, `base-uri`, `form-action`, and `frame-ancestors`. A change of `style-src` to `*` or of `img-src` to add another scheme does not fail. `lockdownCSP` (line 30) is a different policy (`style-src 'unsafe-inline'`, `img-src 'self' data:`) and this test does not request a raw file, so it does not lock that one either. `TestServer_LinkedFilesAreSandboxed` (line 244) does check that linked HTML and SVG carry `sandbox` and `default-src 'none'`.

Smallest change, inside the directive loop of `TestServer_DocumentCSP`:

```go
if directives["style-src"] != "'self' 'unsafe-inline' https:" {
    t.Fatalf("style-src = %q", directives["style-src"])
}
if directives["img-src"] != "* data: blob:" {
    t.Fatalf("img-src = %q", directives["img-src"])
}
```


### Math placeholder substitution is done by the product, and the round-trip test is not that substitution

Severity: medium. The test named as a round trip builds the output it then checks.

By reading. `convert/katex_test.go` lines 156–191. `TestMathPreprocessor_ExtractRestoreRoundTrip` calls `Extract`, builds a fake `<span>` from each `m.exprs` entry, and runs `strings.Replace` itself (lines 172–175). It never calls `(*mathPreprocessor).ReplaceAll` (`convert/katex.go` lines 126–135). No other test calls that method. `TestRender_MathLinksLocalKaTeXCSS` (`convert/katexcss_test.go` lines 95–131) renders for real and checks the stylesheet link, the file bytes, and font files. It does not require the expression to appear as KaTeX HTML, so a document that still contains `<!--MATH:` passes it. `TestConvert_MathPDFOffline` (lines 152–178) requires `KaTeX_Main` and `KaTeX_Math` in `pdffonts` output, which fails if the engine never sees KaTeX markup. That is the check that actually renders. The round-trip test does not.

Smallest change: delete the hand-rolled loop and assert a literal on `Render` output:

```go
html, _, err := Render(context.Background(), []byte("Inline $a$ and block:\n\n$$\nb\n$$\n"), nil)
if err != nil {
    t.Fatal(err)
}
if strings.Contains(html, "<!--MATH:") || !strings.Contains(html, `class="katex"`) {
    t.Fatalf("math was not substituted:\n%s", html)
}
```

`testdeps.Need(t, "node")` belongs at the top, the same as the stylesheet test.

### A dollar sign inside inline code stays in the ADF code span

Severity: medium. The assertion that claims to protect `$notmath$` also passes when the dollars are gone.

By reading. `adf/convert_test.go` lines 355–365:

```go
if !strings.Contains(string(raw2), "$notmath$") && !strings.Contains(string(raw2), "notmath") {
    t.Fatalf("code-protected math mangled: %s", raw2)
}
```

The `&&` means the test fails only when both strings are absent. Text `notmath` with the dollars removed is a pass. The fenced `$also$` in the same fixture is not checked. `TestConvert_MathLeavesIndentedFenceAlone` (lines 414–425) does require a `$` and rejects `language":"latex"`, so those three sources are held. This one is not.

Smallest change: `if !strings.Contains(string(raw2), "$notmath$") || !strings.Contains(string(raw2), "$also$")`.

### The release anchor check fails when the named heading is not the destination

Severity: medium. `make verify-release` is the check of an installed release. The PDF half can pass when the internal link does not go to the heading the script names.

By reading. `scripts/pdf-anchor-check.py` lines 27–35. A named `/Dest (name)` that the file does not define exits 1. The following branch matches any `/Dest [ n n R /XYZ` and exits 0. `name` is not in that pattern. Lines 4–6 say Prince writes the explicit array. `scripts/verify-release.sh` line 96 asks for `second-heading`. A file with one XYZ destination for a different heading, and no `/Dest (second-heading)`, prints `#second-heading: explicit destination` and returns 0. The named-destination branch, used when WeasyPrint writes `/Dest (name)`, does use the name.

Smallest change, replacing lines 33–35:

```python
near = r".{0,200}"
named_explicit = re.search(
    r"/Dest\s*\[\s*\d+\s+\d+\s+R\s*/XYZ" + near + r"\(" + re.escape(name) + r"\)",
    objs,
) or re.search(
    r"\(" + re.escape(name) + r"\)" + near + r"/Dest\s*\[\s*\d+\s+\d+\s+R\s*/XYZ",
    objs,
)
if not named_explicit:
    sys.exit(f"no internal destination for #{name}")
print(f"#{name}: explicit destination")
```

Confirm with a PDF that has an XYZ destination for another name and none for `second-heading`: `python3 scripts/pdf-anchor-check.py that.pdf second-heading` must exit non-zero. Left unrun. This script is not part of `cv gate`.

### The release check's clipboard row fails when the clipboard is wrong

Severity: low. The row cannot fail.

By reading. `scripts/verify-release.sh` line 199 always calls `skp`. Lines 205–208 exit 0 when `fail` is 0. A release with a broken clipboard still prints PASS. The comment says the pasteboard tests in `cv gate` cover it, and those tests can fail. This row does not.

Smallest change: remove the row, so the summary does not list a check that did not run.


## Fakes

`convert/matrix_test.go` lines 51–63 install `fakeClipboard`. `clipboardWriteFn` and `clipboardWriteFileRefsFn` always return nil. `convert/run.go` lines 297–300 and 321–324 return those errors to the caller. No test in the files read so far installs a fake that returns an error, so a change that logged a clipboard write error and still returned success would not fail `TestMediaMatrix`. The fake also never returns a partial write or a Windows CF_HTML payload. Real pasteboard tests cover the macOS and Windows writers (`clipboard_darwin_test.go`, `clipboard_windows_test.go`); they do not cover the router's error branch.

`TestRender_DeferThenResolveMatchesDirectRender` (`convert/fragment_test.go` lines 182–208) compares two calls into the same package, with `renderMermaidFn` replaced by a function that echoes the source. The test fails when the two paths diverge. It passes when both paths are wrong in the same way. It is a differential check, not an oracle. Pin one expected wrapper string beside the equality.

`convert/convert_test.go` `backends` (lines 21–34) and `viewer/pdf_attack_test.go` lines 38–41 add Prince only when `prince` is on `PATH`, and they do not skip a named subtest when it is absent. `cvfile` lines 19–21 do not list `prince`. The Prince PDF path never runs in `cv gate` unless someone installed it on the gate host. That is an untested opt-in backend, not a test that passes while Prince is broken.

## Ranked untested paths

Ranked by how bad a silent failure is. This list is from the files read so far. It will grow.

1. Served-root refusal, grant persistence, and the reveal/watch swap, on Windows. The tests exist and are build-tagged off the Windows gate. A drive-letter or separator bug serves a file outside the opened folder and `cv gate` stays green. `viewer/roots_test.go:4`, `viewer/probe_test.go:4`.
2. Hostile documents in a real browser. Unit tests and `FuzzDocument` share `activeContent`. The Playwright security journey is outside `cv gate`. A payload the denylist does not name runs in Chrome and the gate stays green.
3. The Windows `node --import` confine hook argv. `TestMmdcCommand_ImportsTheConfineHook` always skips there, and the gate requires the skip. A hook that is not passed on Windows is invisible to the gate.
4. Prince as a PDF backend. Not in the converter list. `convert/backend_prince.go` is read: `Render` passes `--baseurl` and `--pdf-profile`, and `renderFetchless` adds `--no-network` and `--no-local-files` (lines 26–43). No test asserts those flags. A Prince-only break is invisible unless Prince happens to be on the gate host's `PATH`.
5. `shim.Command` on Windows (`internal/shim/shim.go` lines 28–43). `TestNpmShimScript` checks path parsing only. The `node <script> args...` argv is untested at this layer. The Windows mermaid refusal test is the integration check, and it does run on the VM.
6. `xdg.ConfigDir` when `XDG_CONFIG_HOME` is unset (`internal/xdg/xdg.go` lines 25–38). `config/config_test.go` always sets `XDG_CONFIG_HOME` (`TestPath_XDG` line 81, `TestLoad_File` line 28). The darwin `$HOME/.config/vellum` fallback and the Windows `%APPDATA%` path through `config.Path` are not exercised by that file. The Windows package test still covers `xdg.ConfigDir` itself.
7. Clipboard write errors inside `Run`. One return, no failing fake.
8. Dataless materialisation. `TestEnable_SetsTheProcessPolicy` checks the policy bit the kernel reports. It does not read a dataless file. The package comment says a File Provider fixture is not available. A policy that is set and still returns `EDEADLK` would not fail this test.
9. Table layout and SVG fit as drawn. `scripts/table-layout-journey.cjs`, `scripts/table-header-journey.cjs`, and `scripts/svg-fit-journey.cjs` compare drawn boxes to the column, the gutters, and hand-set growth factors. They can fail. They are not in `cv gate`.

10. A local T3 click whose browser open is still running after one second is reported as handled (`viewer/t3.go` lines 386–388). No test reaches that branch. A wrong `Handled` value would open the file twice or not at all.

11. Uninstalling the macOS viewer does not clear the default Markdown handler. `clearDefaultHandler` (`viewer/install_darwin.go` lines 266–270) returns nil after a `LookPath` and calls nothing. `setDefaultHandler` (lines 240–263) treats a partial `duti` failure as success. Both install tests set `SkipDefaultHandler`, so neither function is called.

## Tests that never run in a gate

Platform tags, by reading the build line or the `_darwin` filename:

- Darwin-only, run by the macOS half, not by `windows-gate.sh`: `clipboard/clipboard_darwin_test.go`, `clipboard/clipboard_sandbox_darwin_test.go`, `clipboard/fetch_darwin_test.go`, `cmd/vellum/rtf_darwin_test.go` (filename `rtf_darwin_test.go` is a GOOS constraint even though the source has no `//go:build` line), `viewer/install_darwin_test.go`, `internal/dataless/dataless_darwin_test.go`.
- Windows-only, run by `windows-gate.sh`, not by the macOS `go test`: `clipboard/clipboard_windows_test.go`, `viewer/service_windows_test.go`, `internal/xdg/xdg_windows_test.go`.
- `//go:build !windows`, so the Windows gate never compiles them: `viewer/roots_test.go`, `viewer/probe_test.go`, `viewer/edit_unix_test.go`.
- Always skipped on Windows, and the skip is required: `TestMmdcCommand_ImportsTheConfineHook`.
- Not in `!gate` at all: the Makefile journeys listed above, and `make verify-release` (`Makefile` lines 24–25), which talks to the installed release. This audit did not run it. Inside that script, line 199 always skips the clipboard, and `scripts/pdf-anchor-check.py` lines 33–35 treat any explicit XYZ destination as the named anchor.

`clipboard_other.go` and `dataless_other.go` are `!darwin && !windows` and `!darwin`. No supported gate compiles the first. The second is the Windows stub and has no test. Both are no-ops on the reading so far.

## Appendix

Each ticked source file. Tests are included because this audit's subject is the tests.

### `Makefile`

`bullseye` is `cv bullseye`. `verify-release` calls `scripts/verify-release.sh`. The journey targets build a binary under `/tmp` and run a Playwright script. Nothing found in the file itself beyond the gate gap recorded above.

### `cvfile`

Defines fmt, vet, deps-present, test (`VELLUM_REQUIRE_DEPS=1 go test ./... -count=1 -race`), skip-census, windows, cli-contract, and `gate` as their aggregate. The skip-census and cli-contract findings are above. `bullseye` warns on a dirty tree and exits 0, and it ignores `bullseye.yaml`. That warning cannot fail the gate. Nothing else found.

### `hygiene.yaml`

Declared posture. The three evidence gaps are the finding above. It is not invoked by `cvfile`.

### `scripts/windows-gate.sh`

Copies the working tree to `hms-vm`, runs `go test ./... -count=1 -v` with `VELLUM_REQUIRE_DEPS=1`, and holds skips to `allowed_skips`. No `-race`, which the script says is because windows/arm64 has no race detector. The allow-list finding is above. The script wakes a Parallels VM. Not run.

### `internal/testdeps/testdeps.go`

`Need` and `NeedAny` skip when a binary is missing and `VELLUM_REQUIRE_DEPS` is unset, and `t.Fatalf` when it is set. That is a real ratchet. `StubPath` puts a non-program placeholder on `PATH` so a later exec fails. Nothing found.

### `internal/hint/hint.go`

Returns install strings. No test file. A wrong hint is user-visible and not dangerous. Low on the untested list. Nothing else found.

### `internal/pandoc/pandoc.go`

`HTMLToRTF`, `HTMLToRTFSandboxed` (`--sandbox`), `HTMLToPlain`, `ToFile`. Empty stdout is an error (line 133). Warnings are `[WARNING]` lines only. Callers in clipboard tests exercise the sandboxed path. `ToFile` warning surfacing is covered by pptx tests not yet ticked. Nothing found in this file.

### `internal/fileurl`

`FromPath` / `ToPath` with drive-letter tests that run on macOS. Nothing found.

### `internal/shim`

`NpmShimScript` is tested against a real npm `.cmd` body, including a missing script and a non-`.cmd` path. `Command`'s Windows branch is untested. Nothing else found.

### `internal/xdg`

`ConfigDir` honours `XDG_CONFIG_HOME`, then `%APPDATA%` on Windows, then `$HOME/.config/vellum`. Only the Windows cases are tested. The darwin fallback has no test in this package.

### `internal/dataless`

Darwin `Enable` calls `setiopolicy_np`. The test checks `getiopolicy_np` afterwards. The non-darwin file returns nil. Nothing found beyond the untested materialisation path.

### Clipboard tests ticked

`clipboard_test.go` compares `htmlBodyFragment` to literal fragments. `cfhtml_test.go` round-trips CF_HTML and checks four offset lines exist, plus the `-1` and raw fallbacks. The offset test does not check the numeric values, but `decodeCFHTML` returning the fragment is the real assertion. `fetch_test.go` counts HTTP hits and `\pict` and fails if pandoc fetches or embeds the wrong image. `pandoc_test.go` requires the `{\rtf` signature, the marker, a `\b` run before it, and no leaked CSS. `clipboard_windows_test.go` round-trips rich text, file refs (including a space and a non-ASCII name), PDF, and an ANSI drop list, under `//go:build windows`. `clipboard_darwin_test.go` and `clipboard_sandbox_darwin_test.go` hit the real pasteboard and fail on missing marker, missing bold, leaked RTF, or the wrong route. The sandbox child `TestMain` exits 1 on a write error rather than skipping. `fetch_darwin_test.go` is the finding above. Nothing else found.

### `convert` tests ticked

`run_test.go` checks format inference, disallowed pairs, empty requests, and a content-to-content identity that is the product's actual identity path, not a comparison of two renders. `matrix_test.go` checks all 16 media pairs for a marker the source contained, plus fallback reporting. The fake's nil errors are the finding above. `TestFormatInferenceGrid` is a table of `inferToFormat` against literals. `preflight_test.go` uses `StubPath` and asserts error substrings; the case "pdf import needs no pandoc" expects a nil error with an empty `PATH` for a `.pdf` input, which locks in "preflight does not demand poppler". Poppler is demanded later by `testdeps.Need` in `TestImportPDF_Smoke`. `pdf_shared_test.go` parses `Convert`, `WritePDF`, and `writeFileOutput` with `go/parser` and fails if PDF rendering is copied back inline. It does not render. `pdflocal_test.go` asserts outside bytes never appear and that reads are memoised. `sanitize_test.go` fails if script, `javascript:`, or `onerror` survive `Sanitize: true`, and if inline SVG parts are dropped. `tasks_test.go` ties `Tasks` offsets to rendered `data-task-index` values. `fragment_test.go`, `katexcss_test.go`, `corpus_test.go`, and `convert_test.go` hold the findings above. `TestKaTeXVersionMatchesRenderer` runs `node` to print `katex.version` and compares it to `embed.KaTeXVersion`. That fails closed when they differ. `TestCorpus_DocumentOrder` fails when a recorded known failure starts passing (`corpus_test.go` lines 159–164), which is a two-way ratchet. The visual manifest's only known failure is pandoc's RTF reader reordering `visual.rtf`.

### `importer/importer_test.go`

HTML and RTF imports assert authored words and emphasis. The image and PDF findings are above. Empty format and empty input must error. `AbsolutizeMedia` must rewrite the path it was given.

### `adf/gfm_parity_test.go`

One fixture is rendered to HTML and to ADF and both are compared to literals (`<th>Col A</th>`, heading texts, cell texts). Not a round-trip of one pipeline through the other. Nothing found.

### `mcp/server_test.go` and `mcp/endpoint_parity_test.go`

The server test connects an in-memory MCP client and fails if any advertised identifier is not a registered tool or a schema field, and if the tool list is not exactly `convert`. Quoted prose is the identifier channel; a bare word `import` would not match, which the comment states. The parity test fills every exported field and checks `toEndpoint` / `toFilePair` copied it. A new field fails the test. Nothing found.

### Viewer tests ticked

`sample_render_test.go` GETs three fixture documents and fails if named strings or an un-nonced `<script` are missing. `probe_test.go` is the Windows-excluded swap test; its assertions fail the reveal or the watch if the secret is served. `winpath_test.go` is the six-row drive-letter table. `service_windows_test.go` checks the scheduled-task XML for the logon type, least privilege, and escaped arguments. `edit_unix_test.go` fails if a write through a symlink replaces the symlink or changes mode `0640`. `roots_test.go` is ticked. The assertions are real 403 and secret checks; the finding is that the Windows gate never compiles the file. `pdf_attack_test.go` fails if a 7×5 outside image is embedded, if a permitted 9×4, 11×3, or 13×2 image is missing, or if the recorder sees a request. `sanitize_test.go` serves each hostile Markdown document and fails if `scriptCheck` finds an event handler, a `javascript:` URL, an HTML `<style>` in the article, or a script whose nonce is not the response's. The `t.Logf` in `inline_svg_test.go` line 63 runs only after `t.Failed()`. Nothing found in that file.

### `cmd/vellum/rtf_darwin_test.go`

Re-executes `TestRun_RTFByOutputExtension` under `sandbox-exec` denying the TextKit agent, and fails unless the child prints `--- PASS:`. The child, in `main_test.go` lines 196–249, requires an `{\rtf` signature, a `\pngblip` for the source-relative PNG, and a pandoc round trip that still contains `**bold phrase**` and `*italic phrase*`. `TestRun_PPTXByOutputExtension` requires two `ppt/slides/slide*.xml` entries and an error that names a missing template. `TestRun_BareMarkdownFailsFastWithoutBackend` requires the `required dependency "weasyprint"` wording and no `doc.pdf`. Help, version, no-args, and unknown-flag tests compare to literals. Nothing found.

### `internal/safehtml`

`Document` is an allow-list. `Rendered` strips script, event handlers, and non-image URLs from renderer output. `cleanSVGNode` keeps a drawing's `<style>` and `style` attributes. `TestDocument_RemovesActiveContent` fails when `activeContent` finds a denied construct in the output. `TestDocument_KeepsInlineSVG` compares a cleaned drawing to a literal. `FuzzDocument` uses the same denylist. The denylist and the sanitiser agree about SVG CSS on purpose, which the journey finding records. Nothing else found.

### `config`

`Load` returns an empty config when the file is missing, parses `template` and `style`, and errors on malformed YAML. `ViewerFolders` rejects a relative path, `~work`, and an empty entry, and expands `~` and `~/work`. Every test sets `XDG_CONFIG_HOME`. Nothing found.

### `convert/backend.go`, `backend_weasyprint.go`, `backend_prince.go`, `deps.go`

`ResolveBackend` maps empty and `weasyprint` to WeasyPrint and `prince` to Prince. WeasyPrint's fetchless mode is `--allowed-protocols=data`. Prince's is `--no-network --no-local-files`. `CheckDeps` lists every missing binary. `preflight` asks for the renderer only for a PDF file sink and for pandoc only for a rich-text source or an RTF or pptx sink. The Prince flags have no assertion. Nothing else found.

### `mcp/http_test.go`

A real streamable-HTTP client lists `convert` and round-trips `# Only`. The RTF subtest requires `{\rtf` and the marker bytes on disk. The mux test requires the client to use `/mcp`. Nothing found.

### `convert/mermaid_confine_test.go`

The Windows skip and the differential are in the findings above. `TestMmdcCommand_RefusesAShellScript` fails unless the error contains `unconfined`. Nothing else found.

### `convert/testdata/corpus/visual/visual.doc`

OLE compound document, 19456 bytes, 17407 NUL bytes, not UTF-8. Not a text file. Used only as the input of `TestUnknownExtensionIsNotSilentlyMarkdown`.


### `viewer/csp.go`

`documentCSP` is the page policy above. `lockdownCSP` sandboxes raw files. `homeCSP` has no script. `newNonce` ignores the error from `crypto/rand.Read` (line 42); the CSP test fails if the nonce is empty or reused, so a stuck zero nonce that still differs per call would pass. Nothing else found.

### `clipboard/cfhtml.go`, `pandoc.go`, `clipboard_other.go`

`encodeCFHTML` writes four 10-digit offsets. `decodeCFHTML` prefers StartHTML/EndHTML, then the fragment, then the raw bytes. The tests in `cfhtml_test.go` are already ticked. `pandocRichText` calls `HTMLToRTFSandboxed` and `HTMLToPlain` and returns the first error. `clipboard_other.go` returns `ErrUnsupported` on every operation. No supported gate compiles it. Nothing found.

### `adf/doc.go`, `math.go`, `types.go`

Package comment states the residue: math becomes a latex code block, raw HTML is not mapped, footnotes are not special. `extractMathAsLatexFences` rewrites spans from `mdmath.Find` into fenced blocks. Image policy defaults to external. No test in these three files. The parity and convert tests are separate. Nothing found here.

### `embed/embed.go`, `embed/template.html`, `convert/katexcss.go`, `go.mod`

`embed.KaTeX` panics if the vendored tree is missing. The HTML template interpolates title, CSS, and body with no escaping of its own; callers pass already-built HTML. `katexHead` links a file URL or a caller href. `katexInlineHead` rewrites font URLs to `data:`. `materialiseKaTeX` publishes the cache directory by rename. `go.mod` says `go 1.26.1`. Nothing found. The version pin is in the already-ticked `katexcss_test.go`.

### `importer/result.go`

`AbsolutizeMedia` rewrites Markdown and HTML image targets to absolute paths and appends image files found by a walk. The walk's error is discarded (line 135). `CollectAssets` returns its walk error. The importer tests check a rewrite of a path that exists. A walk error cannot fail `AbsolutizeMedia`'s caller through this function. Low, and not a test that swallows its own failure.


### `convert/mermaid.go` and `convert/mermaid_test.go`

`mmdcCommand` always launches `node --import <hook> <script>`. A missing confine token in stderr is an error (lines 181–183), which `TestMermaid_RefusesARenderTheHookDidNotConfine` checks. `ReplaceAll` discards the error from `RenderFragments` (line 109); the comment says Mermaid never hard-fails. The preprocessor tests compare extracted source and scale to literals. Soft-failure tests require the `mermaid-error` class and the error text. Format tests stub `renderMermaidFn` and require SVG or PNG. The concurrency test fails if renders do not overlap. Nothing found beyond the Windows hook-argv skip already recorded.

### `convert/pptx.go` and `convert/pptx_test.go`

`writePPTX` renders Mermaid to PNG, then pandoc. Template resolution is empty, a path, or a bare name under the config templates directory. `TestRunMarkdownToPPTXFile` requires 7 slides, the title, a media part, notes, `<m:oMath>`, `<a:tbl>`, and a Courier `func` run. `TestPPTXTemplateSelection` compares the theme XML to a pandoc-produced deck or to a renamed theme the test planted. That is pandoc's own default, which is the behaviour under test, not two calls to vellum. `TestPPTXMermaidBecomesPicture` stubs the renderer with a known PNG and only checks that some `ppt/media/` part exists (line 262). A wrong image in that part would pass. The failure subtest does require the source text and the soft error.

### `convert/katex.go`

`batchKaTeX` runs `node -e` with `throwOnError: false` and requires one HTML string per expression. `Extract` uses `mdmath.Find`. Nothing found in this file. The version pin is the already-ticked stylesheet test.

### `internal/mdmath`

`Find` uses a goldmark parse for code ranges and compares spans to literals in `mdmath_test.go`, including fenced, indented, and span forms. Nothing found.

### `importer/importer.go`, `pdf.go`, `cache.go`

`ImportFile` sends PDF to Poppler and everything else to pandoc `--extract-media`. `ImportPDF` writes the `# PDF import` heading itself. `BundleDir` ignores the error from `pruneImportCache` (line 65) and `HashFile` keys on path, size, and mtime, not bytes. No test in the files read so far fails if pruning does nothing. Low, and not one of the import assertions that cannot fail.

### Viewer PDF and clipboard confinement tests

`pdf_confine_test.go`, `pdf_grant_confine_test.go`, `pdf_svg_confine_test.go`, `pdf_mermaid_path_test.go`, and `clipboard_confine_test.go` fail if outside bytes, a 1×1 or 7×5 image, or pure blue pixels reach the PDF or the RTF, or if a grant appears. `pdf_mermaid_path_test.go` line 93 discards a `filepath.Glob` error; an empty match list is a pass, which is the right result when no image was drawn and a miss when `pdfimages` wrote somewhere else. `pdfimages` itself is fatal. Nothing else found.


### `adf/convert_test.go`

Core GFM types are required by name in the JSON. Image policies fail or emit `media` / `link` as the case says. Mermaid must be an extension whose source contains `flowchart TD`, and a top-level `codeBlock` language `mermaid` fails the test. `foundMermaidCodeOnly` is discarded (line 208); the top-level check is the one that fires. `T26_SCRATCH` writes are optional and the write errors that are ignored are not assertions. The dollar-sign hole is the finding above. `TestResidueDocDocumentsMath` only checks that `doc.go` contains the words "Declared residue", "KaTeX", and "latex".

### `convert/katex_test.go`

Extract tests compare expression text and display mode to literals, and fenced and inline code keep their dollars. `TestRender_MathLeavesEveryCodeFormAlone` renders with `Defer: true` and fails if a code form becomes `MATH:` or loses its source text. The round-trip finding is above.

### `convert/style_test.go`

Nil and empty styles must emit bookmark CSS and must not emit page numbers, a running head, or a TOC. Field tests require the CSS fragments the struct was given. Overlay tests require the override to win and the base value to stay. Nothing found. These tests do not render a page.

### `convert/anchors_test.go`

`TestConvert_PDFFragmentLinksJumpToHeadings` fails if a fragment is an external `/URI`, if there is no link annotation, or if no destination lands within 8 points of the heading's text-layer top. Streams that do not inflate are skipped (`pdfObjects`, lines 42–48); a PDF whose only links sit in such a stream has zero links and the test fails. Prince runs only when `backends` finds it. Nothing found.


### `convert/sourcelines.go` and `convert/sourcelines_test.go`

Blocks get `data-source-line` and `data-source-end` from goldmark segments. The test renders with `Defer: true` and requires exact line pairs for the heading, the paragraph, the blocks after math and mermaid, the list, the quote, the table, and the last paragraph, for both LF and CRLF. Off by default is a failed test if any `data-source-` attribute appears. Nothing found.

### `convert/fit_test.go`

`TestConvert_WideArtifactsFitPage` fails if `pdftotext -raw` loses `UNIQUE0`…`UNIQUE11`, the headers, or either SVG text marker. The oracle is extracted text. A clip that keeps the text objects in the file and hides them on the page would pass. The drawn-size journey is already on the untested list.

### `viewer/katex_test.go`

The page must link `/_vellum/katex/` plus the stylesheet name, the served CSS bytes must equal the embedded file, the font must start with `wOF2`, and the page must not match an `https?://` fetch. It does not require the expression `a^2 + b^2` in the HTML. A page that links KaTeX and never substitutes the math passes. The PDF font test in `katexcss_test.go` is the render check.

### `viewer/chroma_dark_test.go`

`scopeChromaCSS` is compared to a full literal. The dark theme must contain five pinned selectors, including the system theme and the `prefers-color-scheme` block. The gap filler must add `.nx` and must not repeat `.k`. Nothing found.

### `viewer/fmicon.go`, `fmicon_test.go`, `fmicon_other.go`

Non-darwin returns no icon. The test requires a PNG signature on darwin and the exact fallback SVG elsewhere. `TestInjectChrome_ToolbarIconButtons` requires each toolbar button to be a `<button class="vellum-btn">` with an `aria-label` and either an `<svg` or the file-manager icon URL. Nothing found.

### `viewer/fetch.go` and `viewer/service.go`

`fetchRemote` sends cross-site image fetch metadata, refuses a non-image content type before reading the body, and stops after five redirects or 16 MiB. No test calls `fetchRemote` directly in the files ticked so far; `pdf_attack_test.go` is the integration check. `service.go` is the task name and options. Nothing found.


### `viewer/pdf_mermaid_confine_test.go`

The PDF must contain a diagram image and zero pure-blue pixels, the viewer must not serve the outside path, and no request other than the PDF itself may reach the viewer. `pdfimages` failing is fatal. `filepath.Glob` error at line 106 is discarded; an empty list is `t.Fatal`, so a bad pattern fails closed. Nothing found.

### `convert/fragment.go`

`RenderFragments` stores an unknown kind as that fragment's `Err` (line 198), which is the finding above. A KaTeX batch error deletes the math results and returns the error; a Mermaid error stays on that fragment. `ResolveFragments` leaves an unknown id in place and turns `Err` into the source fallback. Nothing further found.

### `convert/toc.go` and `convert/toc_test.go`

A hint or `style.toc` injects one Contents list of h1–h3, the hint wins for placement, a fenced hint stays text, and the PDF test fails if `pdftotext` loses "Contents", "Alpha", "Beta", or the unique sentence. `testdeps.Need` skips only when pdftotext is absent and `VELLUM_REQUIRE_DEPS` is unset. Nothing found.

### `convert/tasks.go`, `viewer/task.go`, `viewer/task_test.go`

`Tasks` lists GFM checkboxes after the same math and Mermaid extraction as Render, and refuses a marker that does not match the source bytes. `toggleTask` flips one byte after index, line, and seen state match. The HTTP tests click the checkbox the page rendered and require the file to equal a literal, including the other task staying put, a 409 when the file moved, and a 500 when the write is stubbed to fail. The `chrome.js` checks are substring presence (`t.type !== "checkbox"`, `applyTaskToggle` must not call `reloadView`). They fail if those strings disappear. They do not click a checkbox in a browser. Nothing that cannot fail.

### `viewer/anchors_test.go` and `viewer/links.go`

Fragment hrefs are rewritten to the document path and resolved against `<base>` the way a browser would. The deferred-fragment case stubs `RenderFragments` with one SVG and requires the served markup to equal a literal, including `<use href="#m">` left alone. `rewriteMarkdownHrefs` is exercised in `viewer/viewer_test.go`, ticked below. Nothing found in these two files.

### `viewer/actions.go` and `viewer/actions_test.go`

PDF download checks content type, `report.pdf`, a body that starts `%PDF-`, one `ConvertPDF` call, and a cache hit. The converter stub writes `%PDF-1.4 fake`; `renderServedPDF` is not this test. An older `v5` stamp must be rendered again. Clipboard, reveal, favicon, and a missing path have status and body assertions. Nothing found.

### `viewer/edit.go` and `viewer/edit_test.go`

GET returns the file byte for byte with its stamp. PUT with that stamp writes the body and keeps mode `0640` off Windows. A stale stamp is 409 and leaves the other edit in place; the stamp the 409 names then overwrites. A missing stamp is 428. Cross-origin, cross-site, and a rebound host are 403 and the file stays `# Safe`. The editor entry must contain `createEditor` and every chunk it imports must be served as JavaScript. Nothing found.

### `convert/style.go`

`CSS` interpolates the caller's values and emits the bookmark rules by default. The tests already ticked compare those strings to literals. Nothing found.

### `convert/run.go`

Clipboard write and file-reference write errors are returned (lines 297–300 and 321–324). The matrix fake that never returns one is already on the untested list. `checkInferredText` rejects non-UTF-8 or a NUL when the format was guessed. An explicit `from.format` bypasses it. `runFilesSugar` records a per-file error and continues. Nothing found beyond the findings already recorded.

### `viewer/lazy.go` and `viewer/lazy_test.go`

The first page must contain the deferred placeholders and zero fragment renders. Each fragment response is compared to a predicted string: the stub's SVG after `safehtml.Rendered` plus the fit custom properties, or `<span class="katex">` plus the source. A second fetch must not call the stub again. A "boom" source is 500, `no-store`, and absent from the cache on both attempts. The clipboard HTML must contain the resolved markup and no placeholder. `stubFragments` stands in for mmdc and node; it does not hide a fault in `RenderFragments`, which these tests replace. `TestFlightGroup_CoalescesSameKey` sleeps 10ms so the other waiters queue, then fails if the function ran more or less than once. That can flake. It does not retry a failure into a pass. `writeCachedFragment` drops a write error on purpose (lines 127–140); a failed write is a miss next time, not a served partial, because the rename is the publish. Nothing found.



### `viewer/server.go`

The handler refuses a non-loopback host, a foreign Origin, and a cross-site request that is not a top-level GET of a route that changes nothing. A user-opened Markdown path grants its folder; the error from `grant` is discarded (line 450). A persist failure still leaves the in-memory grant, and the page is served. `serveMarkdown` rewrites links, reserves diagram boxes, and sets the document CSP. Tests already ticked cover edit, task, PDF, and CSP pieces. The homepage tests below cover the host and Origin checks on `/`. Nothing that cannot fail.

### `viewer/roots.go`

`confine` resolves the path and opens it through `os.Root`. `grant` persists `roots.json` after updating memory. `writeServed` ignores a `crypto/rand` error when naming its temp file (line 368); `O_EXCL` still refuses a collision. The refusal suite is `viewer/roots_test.go`, already ticked, and it does not run on Windows. Nothing further found.

### `viewer/viewer.go`

`View` opens the view URL or a stamped PDF cache. `stampMatches` requires mtime, size, and `v8`. `pruneCache` ignores a remove error and continues (lines 253–255), so a file that will not delete stays and the size cap is not met. The prune tests in `viewer/viewer_test.go`, ticked below, require the age and size drops, and that the keep file survives even over the cap. Nothing found in this file.

### `viewer/home.go` and `viewer/home_test.go`

The homepage lists recent Markdown and a tree, hides dotfiles and non-Markdown, drops a deleted document and an empty folder, refuses a foreign host and `Origin: null`, and rejects POST. Titles and order are required strings. `TestHomePath` skips only when `UserHomeDir` fails. `writeTree` returns on a `ReadDir` error (line 238), which would drop the tree the tests require. Nothing found.

### `convert/convert.go`

`Render` extracts math and Mermaid, optionally sanitises, defers or resolves fragments, injects the TOC, and wraps the template. `WritePDF` lets the engine fetch; `WriteSelfContainedPDF` requires a fetchless backend. `VELLUM_DEBUG_HTML` writes the page and ignores the error (line 350). The tests already ticked call `Render` and `Convert` and compare text. Nothing found.

### `viewer/fit.go`, `viewer/fit_test.go`, `viewer/chroma_dark.go`, `viewer/fmicon_darwin.go`

`fitFigures` and `fitDiagram` are compared to literals, including 300px and 10px text growing to 22.50em, a file change to 600px, and an outside SVG left untouched. A sentence, two images, an author width, and a Mermaid wrapper must stay unmarked. The embedded T3 page must carry the sized `src`. `chroma_dark.go` builds the CSS the already-ticked test compares to a literal. `platformFileManagerIcon` runs `sips` and returns false on any failure; the darwin test requires a PNG. `figures.go` is the fitter and is not ticked yet. Nothing found.


### `viewer/figures.go`

`fitFigures` walks the page and marks an SVG that stands alone. The tests in `fit_test.go` compare each case to a literal, including the ones that must stay unmarked. Nothing found.

### `viewer/fit_remote.go` and `viewer/fit_remote_test.go`

The first page must mark four remote images pending and fetch none. A same-origin ask must return 300 and 22.5 for the two SVGs, 204 for a 401 and a PNG, and 204 with no extra fetch for an image the document does not show. A second ask must not fetch again. The next page must carry the fitted style twice and no pending marker. Nothing found.

### `viewer/chrome.go` and `viewer/chrome_test.go`

`injectChrome` adds the toolbar, the article, and the scripts. The tests require those strings and require the cache file to stay chrome-free while the response has the PDF button. `TestChromeCSS_TablesBreakOutAndAutosize` requires exact CSS fragments, including the 760px measure. It fails if those strings move. It does not draw a table. That limit is already on the untested list. A document with no `<body>` is returned unchanged (line 97); the embedded template has one. Nothing that cannot fail.

### `viewer/ensure.go`

`EnsureViewServer` probes, starts `vellum serve-view` detached, and returns an error if the probe is still failing after five seconds. The loop is the product's startup wait, not a test that retries a failure into a pass. No test of this function is in the files ticked so far.

### `convert/mmdchook.mjs`

The hook rewrites mmdc's interceptor and `puppeteer.launch`, and writes the confine token only after both rewrites ran. A continue() count other than 1 throws. The tests already ticked require the token and refuse a render that did not print it. Nothing found.

### `viewer/install_other.go`, `viewer/detach_unix.go`, `viewer/detach_windows.go`, `viewer/service_other.go`

Non-darwin install and non-windows service return an unsupported error. `detach` sets `Setsid` off Windows and `CREATE_NEW_PROCESS_GROUP | DETACHED_PROCESS` on Windows. No test in the files ticked so far reads those flags. The macOS gate does not compile `detach_windows.go`; the Windows gate does not compile the other two. Nothing that cannot fail.


### `mcp/server.go`

One tool, `convert`. A `Run` error is `IsError` with the text, and the structured output is still returned. A nil error with no paths, no content, and a non-empty `Errors` is also `IsError` (line 185). The tests already ticked drive this handler. Nothing found.

### `clipboard/clipboard.go`

`Write` rejects empty HTML and returns the route report. `ReadImportable` tries RTF, then HTML, then PDF, and returns empty data with a nil error when none is present. `htmlBodyFragment` returns the input when there is no body. `clipboard_darwin.go` is ticked below. `clipboard_windows.go` is not. The tests already ticked cover the seams they stub. Nothing found.


### `clipboard/clipboard_darwin.go`

AppKit failure falls back to pandoc and the report names that fallback. `setData` failure is an error. `vellum_write_pasteboard` returns 1 when `declareTypes` reports a change count that is not positive (line 151), so the Go branch "no changeCount advance" cannot run. A write whose data landed is still a success, and the round-trip tests already ticked read the bytes back. Nothing that cannot fail.


### `clipboard/clipboard_windows.go`

One transaction writes CF_HTML, RTF, and Unicode text, and fails if the clipboard sequence number does not advance (lines 197–199). `openClipboard` tries fifty times, 20ms apart, then returns the error. That wait is for a lock another process holds. It does not turn a failed assertion into a pass. RTF is always the pandoc route, with an empty fallback, because Windows has no AppKit importer. The Windows tests already ticked read these formats back. Nothing found.


### `adf/convert.go`

`Convert` rewrites math to latex fences, then walks goldmark into ADF. Mermaid fences become a bodied extension whose source the ticked test requires. Raw HTML blocks and inline HTML are dropped with no error (lines 136–137 and 466–468). The ticked `convert_test.go` does not require that drop. Image policies fail or emit media or a link, and those cases are asserted. The dollar-sign hole is the finding above. Nothing further that cannot fail.

### `viewer/viewer_test.go`

The server tests require one convert per GET, a second convert after the source mtime moves, a non-loopback bind error that contains `loopback`, and status codes for foreign hosts, foreign origins, and cross-site requests. Health answers 200 even to a foreign host. `View` must open the server URL, convert nothing until the GET, then once. Cache names are stable and ignore mtime. Prune tests use a real temp directory and `os.Stat`: an eight-day-old file goes, the oldest files go when the cap is exceeded, and the keep file stays. `TestServer_ReloadReconvertsOnMtime` sleeps 10ms and then sets the mtime two seconds ahead. That can flake on a coarse clock. It does not retry a failure into a pass. `TestView_OpensServerURLNotFile` looks for the words `Cache-Control` in the HTML body (lines 471–473), not in the response header, so a page that mentions those words passes when the header is absent. The prune tests discard `os.Chtimes` errors (lines 548–550 and 583); if the times do not move, the file stays and the test fails. Nothing that cannot fail.

### `viewer/t3.go`

The T3 listener grants a folder only from a link-surface request. Document pages are `/d/<token>`, raster images `/f/<token>`, and SVG only when `X-T3-Gateway-Features` contains `plugin-policy`. HTML is never served. Every response sets `T3-Content-Security-Policy` to the inert policy, which a document page then replaces. A click on this machine opens the view URL; a click elsewhere declines. If the open is still running after one second, the answer says handled (lines 386–388) so T3 does not also open the file. No test waits that second out. `serveT3` reports a bad address, a taken port, or a failed advertisement and leaves the view server up (lines 652–664). The probe's JSON encode error is discarded (line 251). Nothing that cannot fail.

### `viewer/t3_test.go`

The fixture is a real folder the server does not serve yet. Before a link request the document is 403 and `roots.json` is absent. After it, the card path, height, rewritten links, image URL, nonce meta, and inert image policy are required strings, and the page must not contain clipboard, PDF, reveal, or a raw `other.md` href. SVG and HTML are 415 unless the gateway names `plugin-policy`, and then the SVG is served under a policy that contains `sandbox` and `default-src 'none'` and does not contain `script-src`. Edit through query stamps writes the file. Activate opens only for a local client, declines on a failed open, and does not grant the folder. Advertise writes mode `0700` off Windows, removes only its own bytes, and the listener test requires the discovery file to appear and to disappear when the server stops. The five-second poll is a wait for startup; if the file never appears the test fails. Nothing that cannot fail.

### `viewer/watch.go`, `viewer/watch_darwin.go`, `viewer/watch_other.go`

A watch publishes `stamp <mtime-ns> <size>` after 50ms of quiet, and publishes `delete` and `rename` at once. The hub is one machine per path. macOS arms a kqueue on the file, or on the nearest existing directory while it is missing, and resolves a rename with `F_GETPATH`. An `EINTR` from `Kevent` continues the wait (darwin lines 108–120). That is the kernel call, not a test. Off macOS, `pollWatch` stats every 400ms and finds a rename with `os.SameFile`. `SameFile(info, info)` on stat pins the Windows identity (other lines 31–33). Nothing that cannot fail.

### `viewer/watch_test.go`

Each test dials the real handler. Stamps must equal `stamp ` plus `sourceStamp` of a fresh `Stat`, a second write must change that stamp, a remove must send `delete` and then nothing, a rename must send `rename ` plus the destination (the symlink-resolved path is also accepted, lines 337–339), and a burst of writes must end as one stamp of the final file with no extra message. A missing file and a missing parent must stay quiet, then stamp when the file appears. Non-Markdown and a missing query are 400, POST is 405, and a missing document page is 404, `no-store`, and contains `data-waiting` and `startWatch()`. The heartbeat test waits 250ms and fails if `WatchPingCount` is still 0. The stamp text is formatted by `sourceStamp`, the same function the publisher uses (`watch.go` lines 38–40), so a wrong encoding that both sides share would pass. A missed change, a missing `delete`, or a wrong rename path would not. A plain GET fails only when the status is 200 and `Upgrade` is empty (lines 548–550). Nothing that cannot fail.

### `viewer/service_windows.go`

`serviceTaskXML` builds the UTF-16 task document: interactive token, least privilege, logon trigger, `PT0S` limit, ignore-new, restart three times. The ticked Windows test locks those fields. `InstallService` then runs `schtasks /Create` and `/Run`. `UninstallService` ignores the `/End` error (line 91). `stopStrayServers` ignores the PowerShell error (line 121). Neither command is what the unit test runs. Nothing that cannot fail.

### `viewer/install_darwin.go` and `viewer/install_darwin_test.go`

`InstallViewer` writes the bundle, compiles the embedded applet with `$CC`, else `/usr/bin/clang`, else `clang`, registers it, and optionally runs `duti`. The bundle test requires the plist strings, an executable Mach-O magic, and that uninstall removes the directory. A short read of the magic is discarded (test lines 74–75); a failed read leaves a zero header and the test fails. The compiler test is a table against a fake `LookPath`: empty `CC` must be `/usr/bin/clang`, not the Homebrew clang. `TestOpenA_DeliversDocument` runs `open -W -a` on the temp bundle and fails unless the stub log contains `--open` and the file path. The five-second poll is a wait; a log that never matches fails. `clearDefaultHandler` and `setDefaultHandler` are the untested path above. Nothing that cannot fail.

### `convert/pdflocal.go`

`InlineResources` turns body resource URLs into data URLs through the caller's `Read` and `Fetch`, drops a reference those refuse, keeps `data:` and fragments, strips `<base>` and `srcset`, and leaves the head alone. A CSS `url()` that cannot be copied becomes `none`; a failed `@import` is removed through its semicolon. The comment at lines 319–320 says remote CSS urls stay as written. `decide` inlines `http` and `https` when `Fetch` succeeds (lines 223–224 and 262–274), and the already-ticked test requires the inlined bytes. Production `Read` is `readServed` (`viewer/actions.go` lines 159–164). Nothing that cannot fail.

### `internal/svgfit/svgfit.go`, `internal/svgfit/css.go`, `internal/svgfit/svgfit_test.go`

`Measure` reads a viewBox and a natural size, then font sizes from attributes, inline styles, and style rules of tags, ids, classes, and child or descendant combinators. `GrowEm` is `Width * min(0.75/Small, 1/Typical)`. The tests compare widths, heights, and text sizes to literals, within 0.01. A drawing with no viewBox, a zero or negative viewBox, or a body over `MaxBytes` must be refused. Hidden, defined, and titled text must not count. `TestGrowEm` builds a `Fit` and checks the scale against literals, including 0 when there is no text. A wrong size fails. Nothing that cannot fail.

### `cmd/vellum/main.go`

`run` dispatches subcommands and the flag form. Bare Markdown with `-o` takes the format from the output extension, and PDF when the extension is unknown or absent (lines 956–963). `serve-view` turns the T3 listener on for macOS when `VELLUM_T3_ADDR` is empty, and off when it is `off` (lines 398–408). A batch that produced no path and only errors is returned as an error by `convert.Run` (already ticked, `run.go` lines 200–201); a partial batch prints `res.Errors` and the process still exits 0 (`printRunResult`, lines 714–717). The ticked `main_test.go` checks help, version, no args, an unknown flag, pptx and rtf by extension, and a missing PDF backend. It does not execute `install-service` or `serve-view`. The help text says a pptx template named `default` is built-in (lines 732–734). Nothing that cannot fail.

### `viewer/chrome.js`

The page script watches the source, restores scroll, toggles tasks, hydrates deferred fragments, edits, and opens a lightbox. A fragment fetch retries only a 502, 503, 504, or a `TypeError`, twice, then shows the error (lines 1237 and 1321–1336). A 500 does not retry. While a task write is in flight a foreign stamp is remembered and applied after, and `applyTaskToggle` does not call `reloadView`. An embedded page refuses a non-Markdown local link and any scheme URL (lines 2240–2253), and builds a rename target with `documentURL` (lines 540–548), which is the base64url of the path. No test in `cv gate` runs this file. The ticked checks look for substrings (`startWatch`, `restoreScroll`, `t.type !== "checkbox"`). The journeys that would run it are outside the gate, which is the finding above. Nothing in this file can fail on its own.

### `viewer/applet_darwin.m.src`

The Cocoa applet takes a document from `openURLs`, `openFile`, or a non-flag argv, and runs `VELLUM_BIN` or a Homebrew path with `--open`. A non-zero exit is written to `~/Library/Logs/vellum-viewer.log` and does not change the process status: `main` returns 0 after `terminate`. `TestOpenA_DeliversDocument` checks the stub log, not this source as text. Nothing that cannot fail.

### `scripts/table-header-journey.cjs`

Starts `serve-view` on port 19843, scrolls a long table, and throws unless the header offset is 0 at rest, within 2px of the pane top when scrolled, and back inside the table at the bottom. The 150ms waits are not retries. A miss throws. Not part of `cv gate`.

### `scripts/table-layout-journey.cjs`

Chrome and Firefox, five widths. Fails if the page scrolls sideways, a table is off the prose or outside the 32px gutters, the wide table stays narrow at 1400px or more, a block is misplaced, the diagram is missing, or a code line overflows. `page.goto` is retried 50 times, 100ms apart, and then throws. That wait is for the server to listen. A failed measurement is not retried. Not part of `cv gate`.

### `scripts/svg-fit-journey.cjs`

Image widths are `min(room, natural * grow)` with `grow` written next to each fixture (`small` is `12/8`, `mixed` is `16/14`, `points` is 200px from 150pt). A private SVG the viewer is refused, and an author-sized image, must stay natural. Mermaid widths reapply 12px and 16px to text measured with `getScreenCTM`, using `svg.style.maxWidth` as the natural size (lines 352–360). A diagram that grew past reading size fails. The same 50-try listen wait as the table layout journey. Not part of `cv gate`. Nothing that cannot fail.

### `scripts/viewer-security-journey.cjs`

Real Chrome, a temporary HOME. Payloads must not set `__pwned`, leave `javascript:`, `data:`, or `vbscript:` links, hide the toolbar, overlay `position:fixed`, keep iframes, change the base, drop the tail, stop the theme script, or navigate away. CSP must refuse an injected script and report a violation. Theme must change; KaTeX and Mermaid must appear; editor Meta/Ctrl+S must write `Edited in the journey.` to disk; those features must not add CSP violations. An image outside the opened folder must have `naturalWidth` 0; a link to `../outside.md` must be 403 and must not show `SECRET-OUTSIDE`; opening that file directly must be 200. Linked HTML must have `window.__ran` null and origin `"null"`. Task boxes must be the quoted task and the real and loose ones, all enabled; toggling the quoted task must change only that line; two quick clicks both land; a write under a held-off watch socket must not be overwritten, and the box must stay unticked with a "changed on disk" status. Dialogs, beacon hits, and page errors must be empty. Inline SVG must be a real SVG, width 400, fill `rgb(10, 20, 30)`, text width greater than 20, xlink kept, foreignObject laid out, and the hijack href must not be `javascript:`. A second server with `viewer.folders: ["/"]` must load the outside image and serve the outside link and a reload as 200. `check` records failures and the process exits 1. `waitFor` throws on its deadline. The 800ms, 500ms, and 200ms waits are sleeps. Not part of `cv gate`. Nothing that cannot fail.

### `scripts/viewer-chrome-journey.cjs`

Chrome and Firefox. Checks the file name in the bar, the title after scroll, click-to-top, the TOC active link (the heading or its first word), a jump within 40px, the last section at the end, toggle visibility and title, three theme modes with exactly one icon, dark mermaid ids matching `^mmd-[0-9a-f]{12}$` with an invert filter and a transparent ground, a light filter of none, status dismiss, the homepage listing the document, no sideways overflow at 600 and 360, the panel overlay closing on an outside click, Escape, and a link, and a headingless document with no panel. The status test writes the status text itself and then checks that the click hides it. The startup `page.goto` is retried 50 times. A failed measurement is not retried. Not part of `cv gate`. Nothing that cannot fail.

### `editor/journey.cjs`

The editor journey, outside `cv gate`. It writes a fixture, starts `serve-view`, and throws unless the toolbar icons line up, scroll tokens match within the tolerances in `TOLERANCE` (1 paragraph, 3 code lines, 8 words), a page selection is the same text in the editor, the selection pixel is within 40 of `rgb(182, 215, 255)`, Go `func` is a different colour from the line, a heading's weight is at least 700, list continuation is on disk, the mode stays `0640`, an outside edit is followed, overwrite beats "Theirs", a dirty close can discard, dark background is `rgb(13, 17, 23)`, and the phone panel fills a 390px viewport. `check` throws. `waitFor` throws at 5s. Line 497 ignores a timeout on the reload marker; line 499 then requires the marker to be gone, so a stuck page still fails. Line 494 scrolls to `Paragraph B12` and the failure text says `Paragraph B18`; the check is the scroll result. Not part of `cv gate`. Nothing that cannot fail.

### `scripts/viewer-t3-journey.cjs`

Chrome and Firefox through a local gateway that copies the path, CSP, size, and WebSocket rules named in the header. The plugin socket is spoken to directly. Before a link request the document is 403. An activate from a non-local client must come back unhandled and must not unlock the document. After a link request the card shows the title, hides home, PDF, clipboard, and reveal, keeps edit, and must not run the document's script or an injected `onerror`. The image, KaTeX, and the diagram must appear. The bridge must ask for maximize and for 800×900. An outside link and a non-Markdown link must stay on the page. Ticking the second task must write only that box. A reload must leave Gamma within 80px. The editor save and overwrite must land on disk. The other note must open at `#part`. The SVG file must be 200 through the policy gateway and its script must not run; the legacy gateway must get 415. A save larger than 1 MiB must be 502 and must not touch the file. The discovery file must exist while the server runs and be gone after it exits. `check` accumulates and the process exits 1. The 50-try loops wait for the server or for bytes; a miss is still recorded. Not part of `cv gate`. Nothing that cannot fail.


### `editor/src/main.js`

`createEditor` mounts CodeMirror. Light selection is `#b6d7ff` (line 53), light background `#ffffff` (line 44), dark background `#0d1117` (line 72). Escape closes unless the search panel is open (lines 183–193). `setText` patches the differing span. No test in this file. `editor/journey.cjs`, outside `cv gate`, locks those colours and the Escape behaviour. Nothing that cannot fail.

### `editor/build.mjs`

esbuild writes `viewer/editor/` and `THIRD_PARTY_LICENSES.txt` from the bundled packages' licence files. No assertion. The bundle is generated and excluded from this checklist. Nothing that cannot fail.

### `editor/package.json`

Pins the CodeMirror packages, esbuild 0.28.2, and Playwright 1.65.1. The only script is `build`. No test. Nothing that cannot fail.

### `docs/embed.go`

Embeds `agents-guide.md` as `AgentGuide` for `--help-agent`. No test in this file. Nothing that cannot fail.

### `scripts/verify-release.sh`

The installed-release check, not part of `cv gate`. Version, codesign team, identifier, and hardened runtime must match. `post-release-check.sh` must pass. Markdown to PDF must have one page, the fixture words, an image, a KaTeX font, and an internal `#second-heading` (`pdf-anchor-check.py`, the finding above). HTML must contain the words, a mermaid node, and `class="katex"`, and must not name a CDN. A successful docx write fails the script until someone adds an assertion (lines 111–112); the documented refusal is a skip. pptx and docx-to-md require the marker words. A PATH without weasyprint must exit non-zero with the required-dependency text and no PDF. MCP `tools/list` and three converts are checked. The viewer page, the `#second-heading` resolution against `<base>`, and `/_vellum/katex/` are checked. `set -uo pipefail` has no `-e`; a failed `pdftotext` leaves the page count empty and the PDF row fails. The clipboard row always skips (line 199). Nothing else here cannot fail.

### `scripts/post-release-check.sh`

Restarts `com.marcelocantos.vellum-view-release`, requires the same pid after `VELLUM_RELEASE_SETTLE` seconds (default 60), and requires MCP `serverInfo` `vellum <version>`. A missing pid, a changed pid, or a wrong version exits 1. The settle sleep is a wait, not a retry of a failure. Not part of `cv gate`. Nothing that cannot fail.

### `scripts/pdf-anchor-check.py`

Exits 1 when `#name` is an external URI, when there is no link annotation, or when a named `/Dest (name)` is undefined. The explicit `/Dest [ … /XYZ` branch (lines 33–35) does not use `name`. That is the finding above.

### `scripts/mcp-call.py`

Posts MCP `initialize`, then the named method, and prints `result`. A transport error or a JSON-RPC error returns 1. No assertion of its own. Nothing that cannot fail.

### `scripts/confluence-layout-capture.py`

Writes geometry JSON and a screenshot for a published page. A missing marker or content selector throws. `page_errors`, `request_failures`, and `render_stable` are recorded and do not change the exit code. The docstring says it does not judge the page. Not part of `cv gate`. Nothing that claims to fail.

### `scripts/release-publish.sh`

Requires the three dist archives, refuses an existing GitHub tag, creates the release, runs the tap unless `--skip-tap`, writes the scoop manifest, and unless `--skip-brew` upgrades and runs `verify-release.sh`. A version mismatch exits 1. `git log` into empty notes is ignored (line 67) and replaced with a one-line note. Not a product test. Nothing that cannot fail.

### `scripts/release-package.sh`

Builds darwin-arm64 and the two Windows zips. Refuses to package when the Developer ID is missing or the signature is not the team, the identifier, hardened, and timestamped (lines 29–43). Not a product test. Nothing that cannot fail.

### `scripts/release-scoop.sh`

Hashes the Windows zips into `bucket/vellum.json` and runs `json.tool`. The notes hardcode `katex@0.16.45`, the same text as `embed/katex/VERSION`. A missing zip exits 1. Not a product test. Nothing that cannot fail.

### `scripts/vendor-katex.sh`

Copies `katex.min.css` and woff2 fonts from the installed package into `embed/katex/` and writes `VERSION`. Exits 1 when the CSS is absent. The comment names `TestKaTeXAssetsSelfContained`. Nothing that cannot fail.

### `scripts/release-common.sh`

`release_version` reads `const version` from `cmd/vellum/main.go`. `require_gh` exits 1 without `gh` or an auth status. Nothing that cannot fail.

### `scripts/release-tap.sh`

Runs `tapper push --version` for the tag. Exits 1 when tapper is missing. Nothing that cannot fail.

### `scripts/release-signing.sh`

Sets `SIGN_IDENTITY`, `SIGN_TEAM` (`N29CRQ669R`), and `SIGN_IDENTIFIER` (`com.marcelocantos.vellum`). No command. Nothing that cannot fail.

### `scripts/with-cc.sh`

On Darwin, exports `CC=/usr/bin/clang` when `CC` is empty, then execs the arguments. Nothing that cannot fail.

### `launchd/install.sh`

Renders a plist for `vellum-view` or `vellum-view-release`, lints it, and bootstraps it. `LAUNCHD_SKIP_LOAD=1` exits after the render. Bootstrap is retried 10 times, then run once more so a lasting failure exits. For `vellum-view` it stops the Homebrew `vellum` service. Not a test. Nothing that cannot fail.

### `launchd/run-view.sh`

Prefers `./vellum`, signs it as `com.marcelocantos.vellum.dev` when the identity file loads, and a failed sign is logged and the binary still starts (lines 42–48). Sets `VELLUM_T3_ADDR` to `127.0.0.1:18747` when unset. Falls through to the Homebrew binary, then `vellum` on `PATH`. Not a test. Nothing that cannot fail.

### `launchd/com.marcelocantos.vellum-view.plist`

LaunchAgent template: `run-view.sh`, keep-alive, logs under `~/.local/var/log/vellum-view.log`. Placeholders `@REPO@`, `@HOME@`, `@USER@`. No test. Nothing that cannot fail.

### `launchd/com.marcelocantos.vellum-view-release.plist`

LaunchAgent template: `/opt/homebrew/bin/vellum serve-view --addr 127.0.0.1:18744`, private `HOME`, `VELLUM_T3_ADDR=off`, shared `XDG_CONFIG_HOME` and Puppeteer cache. No test. Nothing that cannot fail.

### `tapper.yaml`

Homebrew tap push. `test` is `vellum --version` only. `skip_checksum: true`. No product assertion beyond the binary starting. Nothing that cannot fail in this repo's gate.

### `tapper/install.rb`

Installs the binary as `vellum-bin` and a wrapper that prepends Homebrew and user tool directories to `PATH`. No test. Nothing that cannot fail.

### `tapper/formula_includes.rb`

Formula dependencies: mermaid-cli, node, pandoc, poppler, weasyprint. The service block runs `serve-view`. Caveats tell the user `brew services start vellum` on 127.0.0.1:18742. No test. Nothing that cannot fail.

### `bucket/vellum.json`

Scoop manifest for 0.49.0, with hashes and a note to install `katex@0.16.45`. No test. Nothing that cannot fail.

### `.gitignore`

Ignores the built binary, `dist/`, `.cv/`, editor `node_modules`, and `*.pdf`. No test. Nothing that cannot fail.

### `embed/katex/VERSION`

The single line `0.16.45`. The vendoring script and the scoop note use that version. The version pin test is in the already-ticked KaTeX tests. Nothing that cannot fail.

### `embed/katex/LICENSE`

MIT licence for KaTeX, Khan Academy, 2013–2020. No test. Nothing that cannot fail.

### `embed/github.css`

Print and PDF stylesheet. Tables are `width: 100%` and `table-layout: fixed` (lines 101–112). Images and mermaid are `max-width: 100%`. `@page` is A4 with 1cm margins. No assertion in this file. The viewer overrides tables on screen in `chrome.css`. Nothing that cannot fail.

### `viewer/chrome.css`

Screen chrome. The article measure is 760px and the gutter 32px (lines 452–453). Screen tables are `max-content`, `table-layout: auto`, and centred with an rtl containing block so Firefox does not scroll sideways (lines 588–672). SVG growth uses `--vellum-svg-natural` and `--vellum-svg-ems` (lines 692–699). Dark mermaid uses `--v-diagram-filter`. Print hides the chrome (lines 1146–1179). No assertion here. `viewer/chrome_test.go` locks some of these strings, and the journeys outside the gate measure the drawing. Nothing that cannot fail.

### `viewer/theme.css`

Colour tokens for light, dark, and system-dark. Dark diagram filter is `invert(0.93) hue-rotate(180deg)` (lines 71 and 102). Comment says the values follow `editor/src/main.js`. No test in this file. Nothing that cannot fail.

### `viewer/home.css`

Homepage layout. States it has no script and follows the system theme. No test. Nothing that cannot fail.

### `viewer/favicon.svg`

The 32px mark, two strokes, `aria-label="Vellum"`. No test. Nothing that cannot fail.

### `internal/safehtml/testdata/fuzz/FuzzDocument/50a46b82fbb4fa1d`

A go-fuzz seed whose input is `<svg><mAth>`. The oracle is `FuzzDocument` in the already-ticked sanitiser test. The seed is an input, not an assertion. Nothing that cannot fail.

### `test/verify-release/doc.md`

The fixture `verify-release.sh` converts. It contains the marker words the script searches for: `Verify Release Fixture`, `Second Heading`, `tableCellOmega`, `codeSentinel42`, `MermaidNodeAlpha`, and the Euler formula. No assertion in the file. Nothing that cannot fail.

### `test/verify-release/README.md`

Says those markers are what the script keys on, and names the styled docx. No test. Nothing that cannot fail.

### `test/viewer-smoke.md`

A manual script: task toggles, the top bar, the editor, live reload, rename, and delete. Nothing executes it. Nothing that cannot fail.


### `.release-notes-v0.17.0.md`

Local `cv release` replaces GitHub Actions. The viewer TOC splitter is resizable. No test. Nothing that cannot fail.

### `.release-notes-v0.18.0.md`

Adds `style.toc` and a `<!-- vellum:toc -->` hint. Renames the notices file to `NOTICE`. No test. Nothing that cannot fail.

### `.release-notes-v0.19.0.md`

Adds the watch socket and editable task checkboxes. No test. Nothing that cannot fail.

### `.release-notes-v0.20.0.md`

The viewer tab favicon. No test. Nothing that cannot fail.

### `.release-notes-v0.21.0.md`

A task checkbox toggles only when the box is clicked. No test. Nothing that cannot fail.

### `.release-notes-v0.22.0.md`

A task toggle keeps focus. HTML without math no longer links the jsDelivr stylesheet. No test. Nothing that cannot fail.

### `.release-notes-v0.23.0.md`

One system watcher per path; quiet period, rename, delete, and a waiting page. No test. Nothing that cannot fail.

### `.release-notes-v0.24.0.md`

First paint skips mmdc and KaTeX; fragments render on demand. No test. Nothing that cannot fail.

### `.release-notes-v0.25.0.md`

Markdown to pptx through pandoc. This note says a reference deck is built into the binary and that `default` selects it. v0.39.0 says that deck was removed. Historical. No test. No test. Nothing that cannot fail.

### `.release-notes-v0.26.0.md`

KaTeX 0.16.45 is vendored. `pdffonts` joins the gate's converters. No test. Nothing that cannot fail.

### `.release-notes-v0.26.1.md`

yaml.v3 and x/sys bumps. Says the gate is local, not GitHub Actions. No test. Nothing that cannot fail.

### `.release-notes-v0.27.0.md`

Release builds are darwin-arm64 only. `make bullseye` delegates to `cv bullseye`. No test. Nothing that cannot fail.

### `.release-notes-v0.28.0.md`

Windows CLI, MCP, clipboard, and `install-service`. Says the Windows suite has 0 skips. No test. Nothing that cannot fail.

### `.release-notes-v0.29.0.md`

Docs only. Says Windows green means 0 skips. The current gate allows one named skip; that is a later change, and this note describes v0.29.0. No test. Nothing that cannot fail.

### `.release-notes-v0.30.0.md`

Marks `docs/HANDOVER.md` historical. No code changes. No test. Nothing that cannot fail.

### `.release-notes-v0.31.0.md`

PDF conversions check tools before starting. Stdio `--mcp` no longer refuses to start when WeasyPrint is missing. No test. Nothing that cannot fail.

### `.release-notes-v0.32.0.md`

Adds `make verify-release`. Describes a supervisord program; the current agent is launchd. Historical for that sentence. No test. Nothing that cannot fail.

### `.release-notes-v0.33.0.md`

Same-page viewer links resolve against the document. Says `make verify-release` checks them. No test. Nothing that cannot fail.

### `.release-notes-v0.34.0.md`

PDF tables use fixed layout. The viewer gains a Source download. No test. Nothing that cannot fail.

### `.release-notes-v0.35.0.md`

Rebuilt with Go 1.27.3. No test. Nothing that cannot fail.

### `.release-notes-v0.36.0.md`

A leading H1 stays under the toolbar and shrinks. No test. Nothing that cannot fail.

### `.release-notes-v0.37.0.md`

Viewer tables leave the prose column and size to content. No test. Nothing that cannot fail.

### `.release-notes-v0.38.0.md`

Pinned table headings. macOS builds default to Apple's clang. No test. Nothing that cannot fail.

### `.release-notes-v0.39.0.md`

PowerPoint uses installed pandoc's reference deck. Removes `embed.ReferencePPTX`. No test. Nothing that cannot fail.

### `.release-notes-v0.40.0.md`

Adds the source editor and drops `/_vellum/source`. No test. Nothing that cannot fail.

### `.release-notes-v0.41.0.md`

Escape closes the editor in one press unless search is open. No test. Nothing that cannot fail.

### `.release-notes-v0.42.0.md`

Firefox no longer scrolls the page sideways because of a wide table. No test. Nothing that cannot fail.

### `.release-notes-v0.43.0.md`

Homepage, section tracking, dark diagrams, Developer ID signing, the sanitiser, served folders, and mermaid confinement. No test. Nothing that cannot fail.

### `.release-notes-v0.44.0.md`

SVG growth in the viewer, and the T3 listener. No test. Nothing that cannot fail.

### `.release-notes-v0.45.0.md`

`viewer.folders` in config. The refusal text names opening the document URL. No test. Nothing that cannot fail.

### `.release-notes-v0.46.0.md`

Inline SVG is kept, with script and event handlers removed. No test. Nothing that cannot fail.

### `.release-notes-v0.47.0.md`

Standalone SVG of more kinds grows to reading size. The dev LaunchAgent signs the checkout build. No test. Nothing that cannot fail.

### `.release-notes-v0.48.0.md`

`max-width: 100%` no longer counts as an author size for SVG fit. No test. Nothing that cannot fail.

### `.release-notes-v0.49.0.md`

The process allows dataless files to download. The plist key is no longer required. No test. Nothing that cannot fail.


### `convert/testdata/corpus/README.md`

Says fixtures come from textutil and LibreOffice, not pandoc, and that `TestCorpus_ProvenanceIsUntainted` fails if a manifest names pandoc. Lines 89–91 say the Mermaid tests only fake `renderMermaidFn`. Many tests do (`convert/mermaid_test.go`, `fragment_test.go`, `pptx_test.go`). `TestMmdcCommand_ImportsTheConfineHook` and the sample-diagram subtests call the real `mmdc` when it is present. Lines 94–96 say the `.doc` test pins a clear rejection. The ticked corpus test accepts any error and fails a nil error only when the text contains a NUL. No assertion in this file.

### `convert/testdata/corpus/media/manifest.yaml`

Ground truth for `media.docx`: one asset, the words Media Case, omicron, and sigma, headings recoverable. The ticked corpus test reads this file. Nothing that cannot fail.

### `convert/testdata/corpus/media/source.html`

HTML with an inlined 8×8 PNG data URI. The manifest is the oracle. Nothing that cannot fail.

### `convert/testdata/corpus/styled/manifest.yaml`

Ground truth for LibreOffice docx and odt. The odt heading list is only `Beta Section`, with a note that the producer demoted the H1. Words include cellKappa, which `verify-release.sh` also searches for in the docx import. Nothing that cannot fail.

### `convert/testdata/corpus/styled/source.html`

The same body as the visual source: Alpha Heading, emboldened, slanted, lists, and the four cell names. Nothing that cannot fail.

### `convert/testdata/corpus/visual/source.html`

The textutil source. Same words as the styled source. Nothing that cannot fail.

### `convert/testdata/corpus/visual/visual.rtf`

Apple textutil RTF of that source. Headings are bold font sizes, not heading styles. The corpus test compares the import with the manifest, not with this file as a second converter. Nothing that cannot fail.

### `test/svg-fit/svg-fit.md`

The page the SVG journey opens. States the growth rule (12px small print, 16px typical text) and the expected widths: wide 1400px at 14px, small print 360px growing to 540px, reading-size stays 360px, no-text stays natural. Also a scale hint, an inline SVG, a linked image, a figure, and `max-width: 100%`. The journey checks the drawing. This file has no assertion.

### `test/svg-fit/no-text.svg`

240×120 viewBox, no text, a circle and a rectangle. Nothing that cannot fail.

### `test/svg-fit/reading-size.svg`

360×100 viewBox, two labels at `font-size="16"`. Nothing that cannot fail.

### `test/svg-fit/small-print.svg`

360×90 viewBox, labels at `font-size="8"`. Nothing that cannot fail.

### `test/svg-fit/wide-architecture.svg`

1400×160 viewBox, labels at `font-size="14"`. Nothing that cannot fail.

### `test/confluence/README.md`

Describes eight scenarios and says a green ADF unit suite is not the visual gate. The capture script is the helper, and this file says a missing marker, an incomplete image, or `render_stable: false` needs a person to look. The script throws on a missing marker and still exits 0 when the render is unstable or an image is incomplete. No scenario is executed by `cv gate`. Nothing that cannot fail.

### `test/confluence/table-shapes.md`

C01. Short, unequal, nine-column, and aligned tables. No test reads it in `cv gate`. Nothing that cannot fail.

### `test/confluence/table-content.md`

C02. Long tokens, emphasis, code, and a link inside cells. Nothing that cannot fail.

### `test/confluence/raster-media.md`

C03. Expects `../desk-photo.jpg` at 900×600 and `../line-art.png` at 520×360. Those files are not in this checklist's unticked set; they are binary fixtures if present. Nothing that cannot fail.

### `test/confluence/vector-diagrams.md`

C04. Points at `pipeline.svg`, the portrait SVG, the badge, and one mermaid flowchart. Nothing that cannot fail.

### `test/confluence/media-in-tables.md`

C05. Images inside a table and the same diagram again below it. Nothing that cannot fail.

### `test/confluence/rich-structure.md`

C06. Lists, tasks, code, math, a footnote, and a raw `<aside>`. Nothing that cannot fail.

### `test/confluence/integrated-report.md`

C07. A mixed page: a table, `pipeline.svg`, the desk photo, another table, and a JSON block. Nothing that cannot fail.

### `test/confluence/missing-media.md`

C08. An image whose path is `assets/does-not-exist.png`. Nothing that cannot fail.

### `test/confluence/assets/portrait-process.svg`

320×800, four labelled boxes, font-size 23 and 30. Nothing that cannot fail.

### `test/confluence/assets/status-badge.svg`

64×64 circle and check. Nothing that cannot fail.

### `test/pipeline.svg`

520×160 pipeline drawing: Markdown, goldmark, chrome, WeasyPrint. Used as a fixture by the confluence pages and by `test/sample.md`. Nothing that cannot fail.

### `test/sample.md`

A long showcase titled `mpe2pdf Feature Showcase`. `viewer/sample_render_test.go` requires the title, `Incomplete task`, `GFM tables`, and `Definition for term 1` in a render. `convert/mermaid_confine_test.go` renders each mermaid block confined and unconfined and compares them. The file itself has no assertion. A missing marker fails those tests. Nothing that cannot fail.

### `LICENSE`

Apache-2.0 terms, ending at the appendix boilerplate. No test. Nothing that cannot fail.

### `NOTICE`

Third-party module list. It names `gopkg.in/yaml.v3` at `v3.0.0-20200313102051-9f266ea9e77c` and `golang.org/x/sys` at `v0.41.0`. `go.mod` lines 13–14 require `golang.org/x/sys v0.49.0` and `gopkg.in/yaml.v3 v3.0.1`. No test checks the list. Nothing that cannot fail. The version lines are a claim the module file contradicts.

### `CLAUDE.md`

Architecture and release notes for agents. Lines 58–61 say the skip census allows only a skip whose reason names pasteboard. The census counts the line before `--- SKIP`, which is the test name. That is finding A. The file has no test of its own.


### `docs/audit-log.md`

Append-only diary of releases from v0.1.0 through v0.11.0. Each entry names a commit or `pending`, an outcome, and deferred targets. No test reads it. Nothing that cannot fail.

### `README.md`

User guide: requirements, install, CLI, the macOS viewer, MCP, PowerPoint, style, the comparison table, SVG sizing, and the pipeline. No test asserts the guide. Nothing that cannot fail.

### `STABILITY.md`

Interaction-surface catalogue, snapshot as of v0.49.0, plus a 1.0 judgment evaluated at v0.25.0 (2026-10-02). No test checks a catalogue row against the code. Nothing that cannot fail. Lines 336–339 say the Windows suite runs with 0 skips; `scripts/windows-gate.sh` requires one named mermaid skip. That contradiction is for the docs report.

### `docs/HANDOVER.md`

Historical handover. Lines 1–9 freeze it at v0.1.0 (`103795e`) and say not to implement against it. The body still describes Prince as the only PDF engine, an empty `mcp/` package, and no test suite. No test reads it. Nothing that cannot fail.

### `docs/audits/entropy-audit-2026-08-22.md`

Entropy audit of the tree at `f30a79f` (v0.13.0, 2026-08-22). Findings ENT-001 through ENT-012; the file itself marks ENT-004, ENT-008, ENT-010, and ENT-011 resolved. No test executes those claims. Nothing that cannot fail.

### `docs/agents-guide.md`

Agent guide embedded by `docs/embed.go` and printed by `--help-agent`. It describes media, the import cache, the viewer, T3, PowerPoint templates, and style. No test asserts the guide text. Nothing that cannot fail. Claims that name only a macOS config or cache path are for the docs report.

### `bullseye.yaml`

Ledger of followable work, from 🎯T1 through 🎯T87 (there is no 🎯T82). No test reads it. Nothing that cannot fail. Verdicts for the targets that are not achieved are in the ledger report. This audit does not edit the file.

### `viewer/editor/THIRD_PARTY_LICENSES.txt`

MIT licence text for the CodeMirror, Lezer, and related packages in the editor bundle, ending with `w3c-keyname` 2.2.8. No test. Nothing that cannot fail.

## Coverage

Read in full: 278 files. Not yet read: 0. Skimmed: 0. The checklist is the list. Every in-scope file was read in full.

## Checklist

- [x] `.gitignore`
- [x] `.release-notes-v0.17.0.md`
- [x] `.release-notes-v0.18.0.md`
- [x] `.release-notes-v0.19.0.md`
- [x] `.release-notes-v0.20.0.md`
- [x] `.release-notes-v0.21.0.md`
- [x] `.release-notes-v0.22.0.md`
- [x] `.release-notes-v0.23.0.md`
- [x] `.release-notes-v0.24.0.md`
- [x] `.release-notes-v0.25.0.md`
- [x] `.release-notes-v0.26.0.md`
- [x] `.release-notes-v0.26.1.md`
- [x] `.release-notes-v0.27.0.md`
- [x] `.release-notes-v0.28.0.md`
- [x] `.release-notes-v0.29.0.md`
- [x] `.release-notes-v0.30.0.md`
- [x] `.release-notes-v0.31.0.md`
- [x] `.release-notes-v0.32.0.md`
- [x] `.release-notes-v0.33.0.md`
- [x] `.release-notes-v0.34.0.md`
- [x] `.release-notes-v0.35.0.md`
- [x] `.release-notes-v0.36.0.md`
- [x] `.release-notes-v0.37.0.md`
- [x] `.release-notes-v0.38.0.md`
- [x] `.release-notes-v0.39.0.md`
- [x] `.release-notes-v0.40.0.md`
- [x] `.release-notes-v0.41.0.md`
- [x] `.release-notes-v0.42.0.md`
- [x] `.release-notes-v0.43.0.md`
- [x] `.release-notes-v0.44.0.md`
- [x] `.release-notes-v0.45.0.md`
- [x] `.release-notes-v0.46.0.md`
- [x] `.release-notes-v0.47.0.md`
- [x] `.release-notes-v0.48.0.md`
- [x] `.release-notes-v0.49.0.md`
- [x] `CLAUDE.md`
- [x] `LICENSE`
- [x] `Makefile`
- [x] `NOTICE`
- [x] `README.md`
- [x] `STABILITY.md`
- [x] `adf/convert.go`
- [x] `adf/convert_test.go`
- [x] `adf/doc.go`
- [x] `adf/gfm_parity_test.go`
- [x] `adf/math.go`
- [x] `adf/types.go`
- [x] `bucket/vellum.json`
- [x] `bullseye.yaml`
- [x] `clipboard/cfhtml.go`
- [x] `clipboard/cfhtml_test.go`
- [x] `clipboard/clipboard.go`
- [x] `clipboard/clipboard_darwin.go`
- [x] `clipboard/clipboard_darwin_test.go`
- [x] `clipboard/clipboard_other.go`
- [x] `clipboard/clipboard_sandbox_darwin_test.go`
- [x] `clipboard/clipboard_test.go`
- [x] `clipboard/clipboard_windows.go`
- [x] `clipboard/clipboard_windows_test.go`
- [x] `clipboard/fetch_darwin_test.go`
- [x] `clipboard/fetch_test.go`
- [x] `clipboard/pandoc.go`
- [x] `clipboard/pandoc_test.go`
- [x] `cmd/vellum/main.go`
- [x] `cmd/vellum/main_test.go`
- [x] `cmd/vellum/rtf_darwin_test.go`
- [x] `config/config.go`
- [x] `config/config_test.go`
- [x] `convert/anchors_test.go`
- [x] `convert/backend.go`
- [x] `convert/backend_prince.go`
- [x] `convert/backend_weasyprint.go`
- [x] `convert/convert.go`
- [x] `convert/convert_test.go`
- [x] `convert/corpus_test.go`
- [x] `convert/deps.go`
- [x] `convert/fit_test.go`
- [x] `convert/fragment.go`
- [x] `convert/fragment_test.go`
- [x] `convert/katex.go`
- [x] `convert/katex_test.go`
- [x] `convert/katexcss.go`
- [x] `convert/katexcss_test.go`
- [x] `convert/matrix_test.go`
- [x] `convert/mermaid.go`
- [x] `convert/mermaid_confine_test.go`
- [x] `convert/mermaid_test.go`
- [x] `convert/mmdchook.mjs`
- [x] `convert/pdf_shared_test.go`
- [x] `convert/pdflocal.go`
- [x] `convert/pdflocal_test.go`
- [x] `convert/pptx.go`
- [x] `convert/pptx_test.go`
- [x] `convert/preflight_test.go`
- [x] `convert/run.go`
- [x] `convert/run_test.go`
- [x] `convert/sanitize_test.go`
- [x] `convert/sourcelines.go`
- [x] `convert/sourcelines_test.go`
- [x] `convert/style.go`
- [x] `convert/style_test.go`
- [x] `convert/tasks.go`
- [x] `convert/tasks_test.go`
- [x] `convert/testdata/corpus/README.md`
- [x] `convert/testdata/corpus/media/manifest.yaml`
- [x] `convert/testdata/corpus/media/source.html`
- [x] `convert/testdata/corpus/styled/manifest.yaml`
- [x] `convert/testdata/corpus/styled/source.html`
- [x] `convert/testdata/corpus/visual/manifest.yaml`
- [x] `convert/testdata/corpus/visual/source.html`
- [x] `convert/testdata/corpus/visual/visual.doc`
- [x] `convert/testdata/corpus/visual/visual.rtf`
- [x] `convert/toc.go`
- [x] `convert/toc_test.go`
- [x] `cvfile`
- [x] `docs/HANDOVER.md`
- [x] `docs/agents-guide.md`
- [x] `docs/audit-log.md`
- [x] `docs/audits/entropy-audit-2026-08-22.md`
- [x] `docs/embed.go`
- [x] `editor/build.mjs`
- [x] `editor/journey.cjs`
- [x] `editor/package.json`
- [x] `editor/src/main.js`
- [x] `embed/embed.go`
- [x] `embed/github.css`
- [x] `embed/katex/LICENSE`
- [x] `embed/katex/VERSION`
- [x] `embed/template.html`
- [x] `go.mod`
- [x] `hygiene.yaml`
- [x] `importer/cache.go`
- [x] `importer/importer.go`
- [x] `importer/importer_test.go`
- [x] `importer/pdf.go`
- [x] `importer/result.go`
- [x] `internal/dataless/dataless.go`
- [x] `internal/dataless/dataless_darwin.go`
- [x] `internal/dataless/dataless_darwin_test.go`
- [x] `internal/dataless/dataless_other.go`
- [x] `internal/fileurl/fileurl.go`
- [x] `internal/fileurl/fileurl_test.go`
- [x] `internal/hint/hint.go`
- [x] `internal/mdmath/mdmath.go`
- [x] `internal/mdmath/mdmath_test.go`
- [x] `internal/pandoc/pandoc.go`
- [x] `internal/safehtml/safehtml.go`
- [x] `internal/safehtml/safehtml_test.go`
- [x] `internal/safehtml/testdata/fuzz/FuzzDocument/50a46b82fbb4fa1d`
- [x] `internal/shim/shim.go`
- [x] `internal/shim/shim_test.go`
- [x] `internal/svgfit/css.go`
- [x] `internal/svgfit/svgfit.go`
- [x] `internal/svgfit/svgfit_test.go`
- [x] `internal/testdeps/testdeps.go`
- [x] `internal/xdg/xdg.go`
- [x] `internal/xdg/xdg_windows_test.go`
- [x] `launchd/com.marcelocantos.vellum-view-release.plist`
- [x] `launchd/com.marcelocantos.vellum-view.plist`
- [x] `launchd/install.sh`
- [x] `launchd/run-view.sh`
- [x] `mcp/endpoint_parity_test.go`
- [x] `mcp/http_test.go`
- [x] `mcp/server.go`
- [x] `mcp/server_test.go`
- [x] `scripts/confluence-layout-capture.py`
- [x] `scripts/mcp-call.py`
- [x] `scripts/pdf-anchor-check.py`
- [x] `scripts/post-release-check.sh`
- [x] `scripts/release-common.sh`
- [x] `scripts/release-package.sh`
- [x] `scripts/release-publish.sh`
- [x] `scripts/release-scoop.sh`
- [x] `scripts/release-signing.sh`
- [x] `scripts/release-tap.sh`
- [x] `scripts/svg-fit-journey.cjs`
- [x] `scripts/table-header-journey.cjs`
- [x] `scripts/table-layout-journey.cjs`
- [x] `scripts/vendor-katex.sh`
- [x] `scripts/verify-release.sh`
- [x] `scripts/viewer-chrome-journey.cjs`
- [x] `scripts/viewer-security-journey.cjs`
- [x] `scripts/viewer-t3-journey.cjs`
- [x] `scripts/windows-gate.sh`
- [x] `scripts/with-cc.sh`
- [x] `tapper.yaml`
- [x] `tapper/formula_includes.rb`
- [x] `tapper/install.rb`
- [x] `test/confluence/README.md`
- [x] `test/confluence/assets/portrait-process.svg`
- [x] `test/confluence/assets/status-badge.svg`
- [x] `test/confluence/integrated-report.md`
- [x] `test/confluence/media-in-tables.md`
- [x] `test/confluence/missing-media.md`
- [x] `test/confluence/raster-media.md`
- [x] `test/confluence/rich-structure.md`
- [x] `test/confluence/table-content.md`
- [x] `test/confluence/table-shapes.md`
- [x] `test/confluence/vector-diagrams.md`
- [x] `test/pipeline.svg`
- [x] `test/sample.md`
- [x] `test/svg-fit/no-text.svg`
- [x] `test/svg-fit/reading-size.svg`
- [x] `test/svg-fit/small-print.svg`
- [x] `test/svg-fit/svg-fit.md`
- [x] `test/svg-fit/wide-architecture.svg`
- [x] `test/verify-release/README.md`
- [x] `test/verify-release/doc.md`
- [x] `test/viewer-smoke.md`
- [x] `viewer/actions.go`
- [x] `viewer/actions_test.go`
- [x] `viewer/anchors_test.go`
- [x] `viewer/applet_darwin.m.src`
- [x] `viewer/chroma_dark.go`
- [x] `viewer/chroma_dark_test.go`
- [x] `viewer/chrome.css`
- [x] `viewer/chrome.go`
- [x] `viewer/chrome.js`
- [x] `viewer/chrome_test.go`
- [x] `viewer/clipboard_confine_test.go`
- [x] `viewer/csp.go`
- [x] `viewer/detach_unix.go`
- [x] `viewer/detach_windows.go`
- [x] `viewer/edit.go`
- [x] `viewer/edit_test.go`
- [x] `viewer/edit_unix_test.go`
- [x] `viewer/editor/THIRD_PARTY_LICENSES.txt`
- [x] `viewer/ensure.go`
- [x] `viewer/favicon.svg`
- [x] `viewer/fetch.go`
- [x] `viewer/figures.go`
- [x] `viewer/fit.go`
- [x] `viewer/fit_remote.go`
- [x] `viewer/fit_remote_test.go`
- [x] `viewer/fit_test.go`
- [x] `viewer/fmicon.go`
- [x] `viewer/fmicon_darwin.go`
- [x] `viewer/fmicon_other.go`
- [x] `viewer/fmicon_test.go`
- [x] `viewer/home.css`
- [x] `viewer/home.go`
- [x] `viewer/home_test.go`
- [x] `viewer/inline_svg_test.go`
- [x] `viewer/install_darwin.go`
- [x] `viewer/install_darwin_test.go`
- [x] `viewer/install_other.go`
- [x] `viewer/katex_test.go`
- [x] `viewer/lazy.go`
- [x] `viewer/lazy_test.go`
- [x] `viewer/links.go`
- [x] `viewer/pdf_attack_test.go`
- [x] `viewer/pdf_confine_test.go`
- [x] `viewer/pdf_grant_confine_test.go`
- [x] `viewer/pdf_mermaid_confine_test.go`
- [x] `viewer/pdf_mermaid_path_test.go`
- [x] `viewer/pdf_svg_confine_test.go`
- [x] `viewer/probe_test.go`
- [x] `viewer/roots.go`
- [x] `viewer/roots_test.go`
- [x] `viewer/sample_render_test.go`
- [x] `viewer/sanitize_test.go`
- [x] `viewer/server.go`
- [x] `viewer/service.go`
- [x] `viewer/service_other.go`
- [x] `viewer/service_windows.go`
- [x] `viewer/service_windows_test.go`
- [x] `viewer/t3.go`
- [x] `viewer/t3_test.go`
- [x] `viewer/task.go`
- [x] `viewer/task_test.go`
- [x] `viewer/theme.css`
- [x] `viewer/viewer.go`
- [x] `viewer/viewer_test.go`
- [x] `viewer/watch.go`
- [x] `viewer/watch_darwin.go`
- [x] `viewer/watch_other.go`
- [x] `viewer/watch_test.go`
- [x] `viewer/winpath_test.go`

## Excluded (vendored, generated, or binary)

- `convert/testdata/corpus/media/media.docx`
- `convert/testdata/corpus/styled/styled.docx`
- `convert/testdata/corpus/styled/styled.odt`
- `convert/testdata/corpus/visual/visual.docx`
- `convert/testdata/corpus/visual/visual.odt`
- `editor/package-lock.json`
- `embed/katex/fonts/KaTeX_AMS-Regular.woff2`
- `embed/katex/fonts/KaTeX_Caligraphic-Bold.woff2`
- `embed/katex/fonts/KaTeX_Caligraphic-Regular.woff2`
- `embed/katex/fonts/KaTeX_Fraktur-Bold.woff2`
- `embed/katex/fonts/KaTeX_Fraktur-Regular.woff2`
- `embed/katex/fonts/KaTeX_Main-Bold.woff2`
- `embed/katex/fonts/KaTeX_Main-BoldItalic.woff2`
- `embed/katex/fonts/KaTeX_Main-Italic.woff2`
- `embed/katex/fonts/KaTeX_Main-Regular.woff2`
- `embed/katex/fonts/KaTeX_Math-BoldItalic.woff2`
- `embed/katex/fonts/KaTeX_Math-Italic.woff2`
- `embed/katex/fonts/KaTeX_SansSerif-Bold.woff2`
- `embed/katex/fonts/KaTeX_SansSerif-Italic.woff2`
- `embed/katex/fonts/KaTeX_SansSerif-Regular.woff2`
- `embed/katex/fonts/KaTeX_Script-Regular.woff2`
- `embed/katex/fonts/KaTeX_Size1-Regular.woff2`
- `embed/katex/fonts/KaTeX_Size2-Regular.woff2`
- `embed/katex/fonts/KaTeX_Size3-Regular.woff2`
- `embed/katex/fonts/KaTeX_Size4-Regular.woff2`
- `embed/katex/fonts/KaTeX_Typewriter-Regular.woff2`
- `embed/katex/katex.min.css`
- `go.sum`
- `test/desk-photo.jpg`
- `test/line-art.png`
- `viewer/editor/chunks/c-2EE7THFJ.js`
- `viewer/editor/chunks/c-2FF7JI4L.js`
- `viewer/editor/chunks/c-3SHKYACS.js`
- `viewer/editor/chunks/c-5IFHGN4Y.js`
- `viewer/editor/chunks/c-5KV67CYP.js`
- `viewer/editor/chunks/c-5SFKP4GN.js`
- `viewer/editor/chunks/c-5XXEXM3X.js`
- `viewer/editor/chunks/c-63FQB6G3.js`
- `viewer/editor/chunks/c-63KNST7S.js`
- `viewer/editor/chunks/c-6CCSUSJS.js`
- `viewer/editor/chunks/c-6DM4N4GZ.js`
- `viewer/editor/chunks/c-6GFCFNBM.js`
- `viewer/editor/chunks/c-6HWTIGRA.js`
- `viewer/editor/chunks/c-6NI2SSA6.js`
- `viewer/editor/chunks/c-6Z732BRC.js`
- `viewer/editor/chunks/c-7D5UZEDC.js`
- `viewer/editor/chunks/c-7KUYSYG4.js`
- `viewer/editor/chunks/c-7O35QTRG.js`
- `viewer/editor/chunks/c-AH7A7RPP.js`
- `viewer/editor/chunks/c-B6K3NDOD.js`
- `viewer/editor/chunks/c-BEKDNVVF.js`
- `viewer/editor/chunks/c-BI54DG3W.js`
- `viewer/editor/chunks/c-BKBHAGB4.js`
- `viewer/editor/chunks/c-BTO6HYMB.js`
- `viewer/editor/chunks/c-BULEIKQJ.js`
- `viewer/editor/chunks/c-C4NIXMGE.js`
- `viewer/editor/chunks/c-CG73LQTK.js`
- `viewer/editor/chunks/c-CRW47YUR.js`
- `viewer/editor/chunks/c-CS72TVDP.js`
- `viewer/editor/chunks/c-CVW6JLJM.js`
- `viewer/editor/chunks/c-CWJW7EWW.js`
- `viewer/editor/chunks/c-D4VKPOGP.js`
- `viewer/editor/chunks/c-D5FXCYY5.js`
- `viewer/editor/chunks/c-D6VVY7N7.js`
- `viewer/editor/chunks/c-DEQNABGW.js`
- `viewer/editor/chunks/c-DNQOQTSP.js`
- `viewer/editor/chunks/c-DRIIWGLP.js`
- `viewer/editor/chunks/c-DRJX5FGR.js`
- `viewer/editor/chunks/c-DVJNP45H.js`
- `viewer/editor/chunks/c-DZKKH7G3.js`
- `viewer/editor/chunks/c-EB25C7BN.js`
- `viewer/editor/chunks/c-EDCZSLBG.js`
- `viewer/editor/chunks/c-EKB67IB4.js`
- `viewer/editor/chunks/c-ET6TQIVF.js`
- `viewer/editor/chunks/c-FBBGISUQ.js`
- `viewer/editor/chunks/c-FGG7TB5Z.js`
- `viewer/editor/chunks/c-FMP7IHQ2.js`
- `viewer/editor/chunks/c-FT3ZMJXH.js`
- `viewer/editor/chunks/c-G2SBU4DX.js`
- `viewer/editor/chunks/c-G4JEY7Z3.js`
- `viewer/editor/chunks/c-GJLP23ES.js`
- `viewer/editor/chunks/c-HIRUIDCR.js`
- `viewer/editor/chunks/c-HRTKJWSN.js`
- `viewer/editor/chunks/c-IDEUZ2S5.js`
- `viewer/editor/chunks/c-IFZ35MCM.js`
- `viewer/editor/chunks/c-IMUBNVGC.js`
- `viewer/editor/chunks/c-JG676U2D.js`
- `viewer/editor/chunks/c-JOOPS4JY.js`
- `viewer/editor/chunks/c-K4E2XXKV.js`
- `viewer/editor/chunks/c-KD4WZBYX.js`
- `viewer/editor/chunks/c-KGEBWS32.js`
- `viewer/editor/chunks/c-KNVLYCAB.js`
- `viewer/editor/chunks/c-L3ATDX3F.js`
- `viewer/editor/chunks/c-L5BFPDBI.js`
- `viewer/editor/chunks/c-L66BGMOA.js`
- `viewer/editor/chunks/c-LDYAYLWD.js`
- `viewer/editor/chunks/c-MAVPNVSK.js`
- `viewer/editor/chunks/c-NN6UABBF.js`
- `viewer/editor/chunks/c-NOA7P42H.js`
- `viewer/editor/chunks/c-NXLLU7CQ.js`
- `viewer/editor/chunks/c-NYSAIPOD.js`
- `viewer/editor/chunks/c-O7AH5QP4.js`
- `viewer/editor/chunks/c-OC4V4KVN.js`
- `viewer/editor/chunks/c-OG5AYERU.js`
- `viewer/editor/chunks/c-OPTOB3WT.js`
- `viewer/editor/chunks/c-OQSJGIPE.js`
- `viewer/editor/chunks/c-PPQYCPS6.js`
- `viewer/editor/chunks/c-PXEZSOFO.js`
- `viewer/editor/chunks/c-QBETEFMT.js`
- `viewer/editor/chunks/c-QWBVK2TC.js`
- `viewer/editor/chunks/c-RHN3WFYP.js`
- `viewer/editor/chunks/c-RK427VRX.js`
- `viewer/editor/chunks/c-RKPFCRDV.js`
- `viewer/editor/chunks/c-RVOJBXXD.js`
- `viewer/editor/chunks/c-RY7QWPM3.js`
- `viewer/editor/chunks/c-SAAPK2TP.js`
- `viewer/editor/chunks/c-SR4VF3H5.js`
- `viewer/editor/chunks/c-SXOO3VJF.js`
- `viewer/editor/chunks/c-T6SNMSB6.js`
- `viewer/editor/chunks/c-TNVALYYB.js`
- `viewer/editor/chunks/c-TP22S55G.js`
- `viewer/editor/chunks/c-U4YQIYFE.js`
- `viewer/editor/chunks/c-UFWKSZOF.js`
- `viewer/editor/chunks/c-UHHJRXCY.js`
- `viewer/editor/chunks/c-UKZPOYRL.js`
- `viewer/editor/chunks/c-UM6T3GIM.js`
- `viewer/editor/chunks/c-UO4XUYYY.js`
- `viewer/editor/chunks/c-UWMH5XIR.js`
- `viewer/editor/chunks/c-V6IU2NGC.js`
- `viewer/editor/chunks/c-VEGFX3ZP.js`
- `viewer/editor/chunks/c-VELGXNEX.js`
- `viewer/editor/chunks/c-VMKVG2HJ.js`
- `viewer/editor/chunks/c-VNMVUXZK.js`
- `viewer/editor/chunks/c-VS34RZU3.js`
- `viewer/editor/chunks/c-VZFDDI4B.js`
- `viewer/editor/chunks/c-W2KHSGT3.js`
- `viewer/editor/chunks/c-WDTWPCQ2.js`
- `viewer/editor/chunks/c-WFXRXVYE.js`
- `viewer/editor/chunks/c-WJQ3XTYK.js`
- `viewer/editor/chunks/c-WSSHEP5P.js`
- `viewer/editor/chunks/c-X36VHJAH.js`
- `viewer/editor/chunks/c-XDA6EBSM.js`
- `viewer/editor/chunks/c-XDQWXS4F.js`
- `viewer/editor/chunks/c-XXJEYCD5.js`
- `viewer/editor/chunks/c-YRBBHQVC.js`
- `viewer/editor/chunks/c-ZB7NUE4X.js`
- `viewer/editor/chunks/c-ZBCOSFHP.js`
- `viewer/editor/chunks/c-ZL57NL55.js`
- `viewer/editor/chunks/c-ZR3K4JHB.js`
- `viewer/editor/chunks/c-ZWJDTQF2.js`
- `viewer/editor/chunks/c-ZYYLOPEQ.js`
- `viewer/editor/chunks/c-ZZBQEZDT.js`
- `viewer/editor/chunks/c-ZZOX256K.js`
- `viewer/editor/editor.js`
