# vellum agent guide

vellum has three directions:

1. **Markdown → PDF.** GitHub-flavoured Markdown (with KaTeX math and
   Mermaid diagrams) is typeset to PDF via WeasyPrint (default, BSD-3)
   or Prince (opt-in, proprietary).
2. **Markdown → PowerPoint.** The same Markdown becomes a `.pptx` deck
   via pandoc's pptx writer, with Mermaid diagrams as pictures and a
   selectable reference deck (`template`).
3. **Rich text → Markdown.** RTF, DOCX, HTML, ODT, EPUB, LaTeX, and
   anything else pandoc supports is converted back to GitHub-Flavoured
   Markdown via pandoc. Source can be a file or the system clipboard.

All three run as either a command-line tool or as a single MCP
(Model Context Protocol) `convert` tool over streamable HTTP (preferred)
or stdio (fallback).

## Installation

**Installing vellum is a multi-step process. All of the following steps
must succeed before vellum is usable — do not stop after `brew install`.**

1. **Install the binary.**

   ```sh
   brew install marcelocantos/tap/vellum
   ```

   Or, if Homebrew is not available:

   ```sh
   go install github.com/marcelocantos/vellum/cmd/vellum@latest
   ```

2. **Install the runtime dependencies.** vellum shells out to external
   tools. Neither the HTTP daemon nor stdio `--mcp` gates startup on
   them (Markdown view still works). Every conversion, CLI or MCP,
   checks what that call needs before any converter runs: a PDF needs
   the selected backend, `node`, and `mmdc`; pandoc is needed only for
   rich-text import and pptx output, and poppler only for PDF import:

   ```sh
   # Renderer: WeasyPrint (default, BSD-3). Alternatively/additionally
   # install Prince — proprietary, opt-in via --backend prince or config.
   brew install weasyprint
   # Optional: Prince from https://www.princexml.com/download/

   brew install node
   npm install -g katex
   brew install mermaid-cli

   # Pandoc for the inverse direction (rich text → Markdown via
   # rich-text import / clipboard → Markdown via convert).
   brew install pandoc
   # Poppler for PDF import (pdftoppm page images + pdftotext).
   brew install poppler
   ```

   Install mermaid-cli on Windows with `npm install -g @mermaid-js/mermaid-cli`.
   See [Mermaid confinement](#mermaid-confinement) for the Node and
   browser requirements.

3. **Start the daemon and register vellum as an HTTP MCP server.**

   ```sh
   brew services start vellum      # macOS
   vellum install-service          # Windows (per-user logon Scheduled Task)
   ```

   Confirm one `vellum` process is listening (do **not** use bare
   `curl` against `/mcp` — MCP only accepts POST with a JSON-RPC body,
   so plain `curl` returns nothing and reads as "server not ready"):

   ```sh
   lsof -iTCP:18742 -sTCP:LISTEN
   ```

   vellum speaks streamable HTTP at `http://127.0.0.1:18742/mcp` on
   the same loopback listener as the Markdown view server.

   **Grok Build:**

   ```sh
   grok mcp add --transport http vellum http://localhost:18742/mcp
   ```

   **Claude Code** (one command — global install for all projects):

   ```sh
   claude mcp add --scope user --transport http vellum http://127.0.0.1:18742/mcp
   ```

   **Other MCP clients** (for example `.mcp.json` in a project):

   ```json
   {
     "mcpServers": {
       "vellum": {
         "transport": "http",
         "url": "http://127.0.0.1:18742/mcp"
       }
     }
   }
   ```

   Stdio-only clients can spawn `vellum --mcp`, or route through a
   gateway such as [mcpbridge](https://github.com/marcelocantos/mcpbridge):

   ```sh
   claude mcp add --scope user vellum -- mcpbridge http://127.0.0.1:18742/mcp
   ```

   Prefer the HTTP registration: one brew-service process serves every
   agent session. Do not add a per-session `vellum --mcp` stdio
   server when the daemon is already running.

   The Homebrew formula installs a thin shell wrapper as `vellum` that
   prepends the canonical tool dirs (`#{HOMEBREW_PREFIX}/bin`,
   `/usr/local/bin`, `$HOME/.cargo/bin`, etc.) before exec'ing the real
   binary, so `weasyprint`, `node`, `mmdc`, and `prince` resolve
   regardless of how the client or launchd environment was set up.
   The binary also sets its own macOS policy to download cloud-only
   files (OneDrive, Google Drive, iCloud Drive) when it reads them, so
   the service opens them without a `MaterializeDatalessFiles` plist key.

4. **Restart the agent session.** MCP client config changes are only
   picked up on session start. The current session will not see vellum
   until it is restarted.

5. **Verify the install.** After the session restart, confirm that
   vellum is reachable end-to-end:

   - Check the binary: `vellum --version` should print the installed
     version.
   - Check the runtime deps: `vellum --help-agent` prints this guide.
     Neither MCP transport checks deps at startup. Each conversion
     (CLI or MCP) fails up front, listing every missing tool with its
     install command: a PDF checks the selected backend plus `node`
     and `mmdc`; pandoc is checked only for rich-text import and pptx
     output, and poppler only for PDF import.
   - Call a tool: convert a trivial one-line Markdown string with
     `convert` (`from.media=content`, `to.media=content`) or write a
     one-line `.md` file to PDF (`from.media=file`, `to.media=file`)
     and confirm the structured result. If the call returns an error,
     report the error text verbatim — it almost always names the
     missing dependency or the bad input.

If any of these steps fails, installation is not complete. Report the
failing step and its error to the user — do not proceed as if vellum
is ready.

## Preferred invocation

When running inside an AI agent, prefer the MCP interface over the CLI.
Connect to the brew-service HTTP endpoint
(`http://127.0.0.1:18742/mcp`) and call the single `convert` tool.
The CLI (`vellum convert --from … --to …`) is fine for interactive use;
MCP returns structured results (paths, content, errors) that are easier
to consume programmatically.

## Tool schema

The MCP server exposes **one** tool: `convert`. Media (transport) is
orthogonal to document format.

### Media

| Media | Meaning |
|-------|---------|
| `file` | Path on disk (read or write) |
| `content` | Inline text in the request/response |
| `clipboard` | System pasteboard rich text (RTF+HTML+plain out; RTF/HTML in) |
| `file_reference` | Finder pasteboard file URLs (macOS) or CF_HDROP file lists (Windows) |
| `confluence` | Publish the Markdown file to a Confluence page. The page id is written into the file. The API token is read from the OS keychain, not from the tool arguments. |

### `convert` — unified media conversion

```json
{
  "from": {
    "media": "file|content|clipboard|file_reference",
    "path": "…",
    "paths": ["…"],
    "content": "…",
    "format": "…"
  },
  "to": {
    "media": "file|content|clipboard|file_reference|confluence",
    "path": "…",
    "format": "…"
  },
  "files": [{ "input": "…", "output": "…" }],
  "style": { },
  "backend": "weasyprint|prince",
  "template": "default | /abs/brand.pptx | brand"
}
```

Provide **either** `from`+`to`, **or** `files` (legacy Markdown→PDF batch
sugar). Formats are inferred aggressively when omitted:

| Situation | Default |
|-----------|---------|
| `from.media=file` | Extension (`.md`→markdown, `.docx`→docx, `.pdf`→pdf, …) |
| `from.media=content` | `markdown` |
| `from.media=clipboard` | RTF, else HTML, else PDF (e.g. PowerPoint `com.adobe.pdf`) |
| `to.media=clipboard` | rich (RTF+HTML+plain) |
| `to.media=content` | `markdown` |
| `to.media=file` from markdown | `pdf` |
| `to.media=file` with `path` ending `.rtf` | `rtf` (Rich Text Format) |
| `to.media=file` with `path` ending `.pptx` | `pptx` (PowerPoint deck) |
| `to.format=email` (never inferred) | mail body: HTML fragment + plain text, see [Email output](#email-output) |
| `to.media=file` from rich-text / pdf | `markdown` |

RTF file output uses `pandoc` on PATH. Select it with a `.rtf` output path
or `to.format=rtf`. Structural formatting such as bold and italic is
preserved. Pandoc ignores CSS.

**Rich import:** RTF/DOCX/HTML/… via pandoc with `--extract-media`; PDF
via Poppler (`pdftoppm` page PNGs + `pdftotext`). Media is written under
`os.UserCacheDir()/vellum/import` (`~/Library/Caches/vellum/import` on
macOS, `%LocalAppData%\vellum\import` on Windows), or under
`VELLUM_IMPORT_CACHE` when that variable is set. When an import opens a
bundle, the cache tries to remove other bundles unused for more than 7
days, then evicts the oldest remaining bundles to reach 200 MiB. The
current bundle is kept. Markdown image links are rewritten to **absolute
paths**. The result includes `media_dir` and `assets`. Requires `pandoc` (office formats)
and `poppler` (PDF) on PATH when those paths are used.

**Disallowed (intractable):** `to.media` of `content` or `clipboard`
with `format` `pdf` or `pptx` (binary *out*). PDF *input* is allowed;
pptx input is not (pandoc has no PowerPoint reader). `clipboard` and
`file_reference` require macOS or Windows (Windows: CF_HTML + RTF +
Unicode text out; RTF, HTML, PDF in; CF_HDROP file lists).

#### Examples

Markdown string → clipboard (typical agent path — **no temp file**):

```json
{
  "name": "convert",
  "arguments": {
    "from": { "media": "content", "content": "## Status\n\n- Item one\n" },
    "to": { "media": "clipboard" }
  }
}
```

Clipboard rich text → Markdown:

```json
{
  "name": "convert",
  "arguments": {
    "from": { "media": "clipboard" },
    "to": { "media": "content" }
  }
}
```

File → PDF:

```json
{
  "name": "convert",
  "arguments": {
    "from": { "media": "file", "path": "/abs/path/to/report.md" },
    "to": { "media": "file", "path": "/abs/path/to/report.pdf" }
  }
}
```

Markdown string → PowerPoint deck (pandoc's default template):

```json
{
  "name": "convert",
  "arguments": {
    "from": { "media": "content", "content": "---\ntitle: Review\n---\n\n# Agenda\n\n- One\n- Two\n" },
    "to": { "media": "file", "path": "/abs/path/to/review.pptx" }
  }
}
```

File → PowerPoint deck with a branded template:

```json
{
  "name": "convert",
  "arguments": {
    "from": { "media": "file", "path": "/abs/path/to/deck.md" },
    "to": { "media": "file", "path": "/abs/path/to/deck.pptx" },
    "template": "/abs/path/to/brand.pptx"
  }
}
```

DOCX → Markdown content:

```json
{
  "name": "convert",
  "arguments": {
    "from": { "media": "file", "path": "/abs/path/to/doc.docx" },
    "to": { "media": "content" }
  }
}
```

Markdown → PDF as Finder file reference:

```json
{
  "name": "convert",
  "arguments": {
    "from": { "media": "file", "path": "/abs/in.md" },
    "to": { "media": "file_reference", "path": "/abs/out.pdf" }
  }
}
```

Legacy batch sugar (Markdown → PDF files):

```json
{
  "name": "convert",
  "arguments": {
    "files": [
      { "input": "/abs/a.md" },
      { "input": "/abs/b.md", "output": "/abs/out/b.pdf" }
    ]
  }
}
```

Response shape:

```json
{
  "from_media": "content",
  "to_media": "clipboard",
  "from_format": "markdown",
  "to_format": "rich",
  "paths": [],
  "content": "",
  "errors": [],
  "media_dir": "",
  "assets": []
}
```

When `to.media` is `content`, the Markdown (or HTML) is in `content` and
also in the tool's text message.

Rich-text import paths require `pandoc` on `PATH`. Clipboard writes
commit the pasteboard before return — no race window for paste.
macOS `Write` prefers AppKit (`NSAttributedString`); if that importer
is unavailable it falls back to pandoc HTML→RTF (structure preserved,
CSS dropped) and the fallback reason is a soft error in `errors`.
Windows has no CSS-aware HTML→RTF importer, so its RTF always comes
from pandoc (route `pandoc`, no fallback reported).

**Migration** from older tool names (removed):

| Old | New |
|-----|-----|
| `convert_to_clipboard({content})` | `from: {media:content, content}, to: {media:clipboard}` |
| `convert_to_clipboard({input})` | `from: {media:file, path}, to: {media:clipboard}` |
| `convert_from_clipboard({})` | `from: {media:clipboard}, to: {media:content}` |
| `import({input})` | `from: {media:file, path}, to: {media:content}` |
| `convert({files:[…]})` | still accepted as sugar; or `from`/`to` file media |

## CLI: convert and sugars

Primary form:

```sh
vellum convert --from <media> --to <media> [path|-] [-o path]
```

Shorthands (expand into the same router):

| Command | Expands to |
|---------|------------|
| `vellum report.md` | `--from file --to file` (PDF) |
| `vellum deck.md -o deck.pptx` | `--from file --to file` (PowerPoint; the `-o` extension picks the format) |
| `vellum --to-clipboard report.md` | `--from file --to clipboard` |
| `echo '# Hi' \| vellum --to-clipboard -` | `--from content --to clipboard` |
| `vellum import doc.docx` | `--from file --to content` |
| `vellum import --from-clipboard` | `--from clipboard --to content` |

## CLI: view and install-viewer (macOS)

These are CLI-only (not MCP tools) — humans double-click Markdown; agents
already work with files and `convert`.

- `vellum serve-view` — localhost daemon (default `127.0.0.1:18742`;
  override with `--addr` or `VELLUM_VIEW_ADDR`). Binds loopback only.
  Hosts the Markdown view server **and** streamable HTTP MCP at
  `/mcp`. Prefer a persistent daemon: `brew services start vellum`.
  Each GET of a `.md`/`.markdown` path converts that one file to HTML
  (no link-graph crawl). Relative `.md` links are rewritten to
  same-origin URLs so clicks stay in the browser; an open tab watches
  the source over `GET …/watch` (WebSocket) and reloads after a change
  has been quiet for a moment (5-minute protocol heartbeat; heading-anchor
  scroll restore). A rename redirects the tab; a deletion leaves the
  rendered page up and reports it; a missing file stays on a waiting
  page until it appears. Served HTML is wrapped with view
  chrome (one top bar: homepage link, contents toggle, the file's name
  or the document's title, and icon buttons for editing, clipboard, PDF
  download and Finder; a contents panel that marks the section being
  read; dark / system / light theme with dark-mode syntax highlighting
  and recoloured Mermaid diagrams; figure lightbox; editable GFM task
  lists). A Mermaid diagram, or any SVG that stands alone in its block
  (a document's own `<svg>`, an SVG image, linked, in a `<figure>` or
  `<picture>`, as a `data:` URL, or from the web when the viewer can
  fetch it), is drawn at its natural width or wider until its small
  print reaches 12px or its typical text reaches 16px, never wider than
  the panel less its gutters, and centred on the text column when wider
  than it. A remote one is measured after the page loads. An SVG in a
  sentence, one with a `width` or `height` (a style width for `<svg>`),
  a diagram with a `vellum:scale` hint and an SVG with no `viewBox` keep
  their size. `max-width: 100%` or more, `max-width: none` and `auto`
  widths and heights in a style do not count as sizing, so
  `max-width: 100%; height: auto` still grows. The raw source is reached through
  the editor (pencil); there is no separate source view.
  Task-list boxes toggle the source on the box itself (click or
  Space), not the label text. The toggle POST returns a source stamp
  that chrome adopts without a full reload, so keyboard focus stays on
  the box. An external file-change still reloads the view and restores
  scroll plus the focused checkbox. Chrome is injected per response; the convert-cache file
  stays chrome-free. Actions live under `/_vellum/` (`GET …/pdf`,
  `POST …/clipboard`, `POST …/reveal`, `GET …/watch`,
  `POST …/task-toggle`, `GET`/`PUT …/edit`). The pencil button (or `e`) opens a
  modal CodeMirror editor on the Markdown source, served offline from
  `…/editor/`, scrolled to what the page showed and with any page
  selection selected in the source; closing it scrolls the
  page to what the editor showed (view HTML tags blocks with
  `data-source-line` / `data-source-end`). `GET …/edit` returns the raw source with its stamp in
  `X-Vellum-Stamp`; `PUT …/edit` writes the body only when that header
  names the stamp on disk (409 with the current stamp otherwise, 428
  without one). Both refuse requests whose Host is not loopback or whose
  Origin / Sec-Fetch-Site is foreign.
  A client whose headers do not survive a proxy names the stamp as
  `&stamp=…` instead, asks for it with `GET …/edit?…&stampline=1` (the
  body then starts with a line `stamp <stamp>`), and reads it from the
  last line of a write's answer or of a 409 (`stamp <stamp>`).
  **T3 Code.** `serve-view` also runs a loopback listener for the plugin
  build of T3 Code (the view port plus one on macOS, off elsewhere;
  `--t3-addr` / `VELLUM_T3_ADDR`, `off` to disable). While the listener runs,
  its advertisement is written in
  `$XDG_DATA_HOME/t3code/plugins` when that variable is an absolute path,
  otherwise `~/.local/share/t3code/plugins`. Once the user enables
  **Vellum** in T3's Settings → Plugins, a Markdown file link clicked at
  this machine opens in the browser (the view listener), and one clicked
  on any other T3 client opens as a card showing the document, with edit
  and save. That listener has `/t3` (T3's probe and protocol socket),
  `/d/<token>` (a document, token = base64url of its path), `/f/<token>`
  (a raster image, or an SVG file when the request carries
  `X-T3-Gateway-Features: plugin-policy`) and the watch, task-toggle,
  edit, fragment and editor
  routes; nothing else. A request to it never grants a folder: only T3's
  link request does.
  Every route except `/healthz` refuses a Host that is not loopback or
  `localhost`, and a foreign Origin. A cross-site request is served only
  when it is a top-level `GET` navigation (a link followed from another
  page) to a route that changes nothing; subresource loads, fetches,
  frames and every action route (`/mcp`, clipboard, reveal, task-toggle,
  edit) get 403 (🎯T57).
  **Served folders.** The server serves only folders a Markdown document
  was opened from. To show a document, open its URL and nothing more:
  `open "http://127.0.0.1:18742/abs/path/doc.md"` (percent-encode spaces).
  No `vellum view` call is needed first. A `GET` of a `.md`/`.markdown`
  URL that no page made (a browser opened by `open`, a typed URL, a
  bookmark, `curl`) serves the git work tree the document is in, or else
  its folder, from then on. Only a Markdown URL does this: opening an
  image, SVG, HTML or PDF URL from a folder not yet served gets 403, as
  does anything a page links to or loads from such a folder, so open a
  Markdown document from that folder first. A reload repeats the request
  as it was first made, so reloading a tab that was reached by a link
  (from another document or another site) is refused too while its
  folder is not served; a tab opened before v0.43.0, which introduced
  the rule, can be in that state. Open the URL afresh. Each server keeps
  its own list (the newest 64, kept across restarts).
  The user can opt out: `viewer.folders` in `config.yaml` lists folders
  served from the start with everything beneath them (`~` is the home
  folder, `/` is everything; a folder missing on this machine is
  skipped; a path that is not absolute stops `serve-view`). It is read
  when `serve-view` starts. Do not add it for the user unasked: it lets
  any viewed document link to and load files from those folders.
- `vellum view <file.md>` / `vellum --open <file.md>` — open the file
  as an `http://127.0.0.1:18742/…` URL on the view server (**not**
  `file://`). HTML default (browser, fast); pass `--pdf` for
  Preview-quality typography via a cache file. If the server is down,
  `view` auto-starts `serve-view` when it can; prefer
  `brew services start vellum` for a lasting daemon. Cache health
  (server-side): entries older than 7 days are dropped; if the cache
  still exceeds 50 MB, oldest entries are evicted until under the cap.
- `vellum install-viewer` — write `~/Applications/Vellum Viewer.app`
  (Cocoa document handler, compiled with clang at install time — shell
  scripts cannot receive Launch Services open-document Apple Events),
  register it with Launch Services, and set it as the default Markdown
  handler via `duti` (install with `brew install duti` if missing).
  Requires Xcode CLT. Re-run after `brew upgrade vellum`. Debug log:
  `~/Library/Logs/vellum-viewer.log`.
- `vellum uninstall-viewer` — remove the app bundle. Does not restore
  the previous default handler.

## Input rules

- File paths should be absolute when calling MCP. Relative paths are
  resolved against the server's working directory but this is fragile.
- Prefer `from.media=content` when the agent already has the text —
  **do not write a temporary `.md` file first**.
- Multiple files: `from.paths` with `to.media=file` (or `file_reference`),
  or the `files` sugar for Markdown→PDF.
- `to.media=file` without `to.path` defaults the output next to the
  source (`.pdf` from markdown, `.md` from rich-text).

## Email output

`to.format: "email"` (CLI `--to-format email`) turns Markdown, or any
source `convert` can import, into the body of a mail message. Use it when
the result goes to a mail API that takes an HTML body, such as a Gmail
connector's `htmlBody`.

```json
{ "from": { "media": "content", "content": "# Hi\n\nSee the **table**." },
  "to":   { "media": "content", "format": "email" } }
```

```sh
vellum convert --from file --to file note.md --to-format email -o mail.html
vellum convert --from file --to content note.md --to-format email
```

The result has three parts:

| Field | What it is | Where it goes in the message |
|-------|------------|------------------------------|
| `content` | An HTML fragment: one `<div>`, every style an inline `style` attribute. No `<style>` block, `<head>`, class, id, script or page/print CSS. | the `text/html` part |
| `text` | The same document as plain text: underlined headings, link addresses in brackets, list and quote markers, aligned table columns, indented code. | the `text/plain` part |
| `attachments` | The local images the HTML shows, each `{ "cid", "path", "content_type", "filename" }`. | inline attachments |

With `to.media: "content"` the HTML and the text come back in the
result. With `to.media: "file"` the HTML is written to `to.path` and the
text beside it with a `.txt` extension (`mail.html` and `mail.txt`);
without `to.path` they are `<input>.email.html` and `<input>.email.txt`.
The CLI's content sink prints the HTML alone; use the file sink to get
the text from the CLI. Other sinks (`clipboard`, `file_reference`,
`confluence`) refuse the format.

**Images.** A local PNG, JPEG, GIF or WebP image becomes
`<img src="cid:…">` and one entry in `attachments`. Attach each file to
the message with `Content-ID: <cid>` and `Content-Disposition: inline`,
or the image is broken. If the mail API cannot attach inline images,
host the image and reference it by `https://` URL: those are left for
the mail client to fetch. A relative image path needs `from.media: "file"`
(it is resolved beside the source file); with inline content use an
absolute path.

**What a mail cannot carry.** Each of these is replaced by something
readable and reported in `errors`, with `isError` set (CLI: a non-zero
exit); the body is still returned, so decide whether to send it.

| In the Markdown | In the mail |
|-----------------|-------------|
| `$…$` / `$$…$$` math | the LaTeX source, as code |
| a Mermaid block | its source, as a code block |
| an SVG, `data:`, `file:`, missing or unreadable image | its alt text, as `[image: alt]` |
| an inline `<svg>` | its title or `aria-label`, as `[image: …]` |
| a relative link (`other.md`) | its text, without the link |
| any link but `http`, `https`, `mailto` or `tel` (`file:`, `//host`, `slack:`) | its text, without the link |

Not reported: in-page links (`#section`) lose their anchor, task boxes
become ☑ and ☐, footnote references become `[1]`, raw HTML is cut down
to the viewer's allow-list, and code is not syntax-coloured. `style`,
`backend` and `template` do not apply, and there is no table of
contents.

## PowerPoint output

A `to.path` ending in `.pptx`, or `to.format: "pptx"`, writes a
PowerPoint deck through pandoc's pptx writer (`pandoc` must be on PATH).
Only `file` and `file_reference` sinks accept it.

How Markdown maps to slides (pandoc's rules):

| Markdown | Slide |
|----------|-------|
| YAML title block (`title`, `subtitle`, `author`, `date`) | Title slide |
| Heading above the slide level | Section slide |
| Heading at the slide level | New slide, heading as title |
| Heading below the slide level | Heading inside the slide |
| `---` horizontal rule | New slide |
| Lists, tables, images, code, `$math$`, footnotes, links | Slide body (math is native Office math) |
| ```` ```mermaid ```` block | PNG picture (rendered by `mmdc`); failure keeps the source as code + soft error |
| `::: notes … :::` | Speaker notes |
| `::: incremental` / `::: nonincremental` | Per-list build behaviour |
| `::: columns` containing `::: column` divs | Two-column slide |

The slide level is the highest heading level that is directly followed
by content. A deck with `#` sections and `##` slides gets section
slides for each `#`; a deck of only `#` headings gets one slide per
`#`. Write the title block so the first slide is a title slide, not a
section slide. Images with relative paths resolve against the source
file's directory, so use `from.media=file` for decks that reference
local images, or absolute paths / data URIs with `from.media=content`.
A referenced image that does not exist is a hard error from pandoc.

Templates: `template` selects the reference deck whose slide master,
layouts and theme the output inherits.

| `template` value | Meaning |
|------------------|---------|
| omitted | The value in `config.yaml` if configured, otherwise the installed pandoc's default deck |
| `"default"` | Installed pandoc's default deck |
| `/abs/path/brand.pptx` | That file (a `.pptx` or `.potx`) |
| `brand` | `brand.pptx`, then `brand.potx`, in the config directory's `templates` subdirectory |

Per-call `template` outranks `template:` in the user's `config.yaml`,
which outranks pandoc's default. A missing template is a hard error that
names the path looked for. A usable template needs pandoc's layout
names in its slide master (Title Slide, Section Header, Title and
Content, Two Content, Comparison, Content with Caption, Blank); any deck
saved from PowerPoint with those layouts intact works.

pptx is output-only: a `.pptx` *source* is rejected with an explicit
message rather than handed to pandoc.

## Style overrides

`convert` accepts an optional `style` object.
CSS-valued fields take any valid CSS for their property; booleans take
true/false. Empty fields fall through to the user's config file
`config.yaml`. The config directory is `$XDG_CONFIG_HOME/vellum` when set,
otherwise `%APPDATA%\vellum` when available on Windows, with
`~/.config/vellum` as the fallback. Settings absent from `config.yaml`
fall through to vellum's built-in defaults.

Fields:

| Field                   | Example       | Notes                                  |
|-------------------------|---------------|----------------------------------------|
| `font_size`             | `12px`        | Body font size                         |
| `line_height`           | `1.4`         | Body line height                       |
| `font_family`           | `Georgia, serif` | Body font family                    |
| `code_font_family`      | `Menlo, monospace` | Applied to `code` and `pre`       |
| `page_size`             | `Letter`      | `@page size`                           |
| `page_margin`           | `1.2cm`       | `@page margin`                         |
| `page_first_top_margin` | `2cm`         | `@page :first margin-top`              |
| `page_numbers`          | `true`        | Page number at bottom-centre (default off) |
| `running_head`          | `true`        | Current H1 text at top-centre (default off) |
| `bookmarks`             | `false`       | PDF outline from H1..H6 (default **on**); set false to suppress |
| `toc`                   | `true`        | Static in-document Contents list (default off); `<!-- vellum:toc -->` also requests one and wins for placement |
| `hyphenate`             | `true`        | Auto-hyphenate body text (default off; plug-and-play on WeasyPrint, needs dictionary on Prince) |
| `lang`                  | `en-GB`       | BCP-47 language tag; required for hyphenation |
| `pdfa`                  | `PDF/A-3b`    | Emit PDF/A-compliant archival PDF (default off) |

Example with per-call overrides:

```json
{
  "name": "convert",
  "arguments": {
    "files": [{"input": "/abs/path/to/report.md"}],
    "style": {"font_size": "12px", "page_margin": "1.2cm"}
  }
}
```

Reach for `style` overrides when a specific document needs a different
look than the user's default — e.g., a wide-table document that benefits
from a smaller font, or a print-targeted document on US Letter rather
than A4. For persistent preferences, edit the config file instead.

## Mermaid output format

Mermaid fenced blocks are rendered with `mmdc` before the PDF backend
sees the document:

- **HTML, content, view, and clipboard** sinks embed **SVG** (vector).
- **PDF** conversion forces **PNG at 2× scale** because Mermaid SVG
  `foreignObject` labels do not paint in Prince.

Soft-fail behaviour is unchanged: a failed diagram becomes a
`<pre class="mermaid-error">` fallback, is logged, and surfaces as a
soft error (CLI non-zero exit / MCP `errors`).

## Mermaid confinement

mmdc's Chromium renders each diagram on a `file:` page. Without the
confine hook, a path, a `file:` URL, or an http URL in the diagram is
fetched and its pixels are in the picture. Vellum runs one confined
Chromium per process.

**Environment.** The hook requires `module.registerHooks`, available
in Node 22.15.0+ on the 22.x line, 23.5.0+ on the 23.x line, and Node 24
and later. With older builds, diagrams fall back to their source.
Install the `chrome-headless-shell` that the installed mermaid-cli's
Puppeteer expects. The worker launches it with `headless: "shell"` and
`pipe: true`. For example, Homebrew mermaid-cli 12.2.0 ships with
Puppeteer 25.16.0, which expects chrome-headless-shell 156.0.8078.47.
If the browser is missing, use the Puppeteer version in the installation
and the shell version in the error to install it into Vellum's Puppeteer
cache. [Browser installation example](../README.md#chromium-for-mmdc)

On Windows, Vellum reads npm's `mmdc.cmd` shim to locate mermaid-cli.
On macOS, it follows the Node shebang. Vellum preloads the hook with
`node --import <data URL>` and evaluates the worker as an ES module.
Both scripts come directly from the Vellum binary, leaving no cache
or temporary script for another process to replace before import.

Each launch draws 16 random bytes into `VELLUM_MMDC_CONFINED_TOKEN`.
The hook removes that variable from the environment and returns the
token only after it has rewritten both
`/@mermaid-js/mermaid-cli/src/puppeteerIntercept.js` and
`src/index.js`, and a browser has launched through those rewrites.
`VELLUM_MMDC_ENTRY` is that `index.js`. A ready message with any
other token is refused.

**What confinement stops.** A diagram that names an image by absolute
path, by a path that climbs out of mmdc, by a protocol-relative path,
by a `file:` URL, or by an http URL — as an image shape, an HTML
`img`, or an SVG image — is answered with a 1×1 transparent PNG.
Chromium does not open the file and does not send the request. An
mmdc the hook does not recognise (another directory layout, or a
release that moves the two rewritten lines) never reports the token.
Vellum refuses that output, and the diagram falls back to its source.

**What confinement does not stop.** DNS lookups: interception does
not see name resolution. WebSocket and WebRTC: those need script, and
Mermaid's strict security level does not run it. `data:` and `blob:`
URLs, and the render page itself, which are how the diagram's own
pixels are drawn. mermaid-cli's own allow-listed install assets,
which its interceptor still serves. This boundary assumes the Node
runtime, launch environment and mermaid-cli installation are trusted.
It protects against diagram content and leaves OS-level process
isolation to the operating system.

## Mermaid scale hint

Mermaid diagrams can overflow the PDF page when they are dense. To
scale a specific diagram, add a `vellum:scale` HTML comment immediately
before the fenced code block:

    <!-- vellum:scale 0.75 -->
    ```mermaid
    graph LR
      A --> B --> C
    ```

The scale is a CSS scale factor (1.0 = default). Values below 1.0
shrink the diagram; values above 1.0 enlarge it. Only use this when a
diagram does not fit; most diagrams render correctly at 1.0.

## Table of contents

Convert can emit a static Contents list (nested `ul`/`li`/`a` to heading
IDs, depth h1–h3). No JavaScript. The same block appears in PDF, HTML
file, clipboard, and the viewer article. The `email` format has none.

Two ways to request it:

- `style.toc: true` (config.yaml, MCP `style`, or a per-call overlay)
  injects the list at the front of the body.
- A `<!-- vellum:toc -->` HTML comment in the Markdown, on its own
  line, is replaced in place. If both are set, the hint wins for
  placement and only one list is emitted.

PDF adds dotted leaders and page numbers via paged-media CSS
(`leader` + `target-counter`). HTML keeps the nested links;
those CSS functions are ignored there. Documents with no headings get
no Contents block. The generated “Contents” heading is not listed in
the list. PDF reader bookmarks (`style.bookmarks`) stay independent.

    # Report

    <!-- vellum:toc -->

    ## Background

## Security notes

- vellum invokes local binaries: the renderer (`weasyprint` by
  default, optionally `prince`), `node` (KaTeX math HTML), `mmdc`
  (Mermaid diagrams), and lazily `pandoc` (rich-text import, pptx
  output, clipboard fallback) and `pdftoppm`/`pdftotext` (PDF import). Math
  and Mermaid rendering run locally. Assembled HTML links KaTeX's
  stylesheet only when the document contains math, and that stylesheet
  and its fonts are vellum's own embedded copy (served by the viewer at
  `/_vellum/katex/`, or a `file://` link to the user cache directory for
  PDF and HTML output). Nothing is fetched from a CDN.
- Neither renderer executes JavaScript from the input HTML during
  typesetting (Prince's JS engine is off by default; WeasyPrint has none).
- KaTeX runs in `throwOnError: false` mode, so malformed math
  expressions render as an error span rather than crashing the build.
- Mermaid and math rendering are performed server-side before the PDF
  backend sees the document. HTML/view sinks carry static SVG (and
  KaTeX HTML); the PDF path embeds Mermaid as PNG data URIs. Mermaid's
  Chromium is confined: see [Mermaid confinement](#mermaid-confinement).
  An unrecognised mermaid-cli, or a Node without `module.registerHooks`,
  makes the diagram fall back to its source.

## Error handling

If a conversion fails, the error message includes the underlying
tool's stderr output (from weasyprint/prince, node, mmdc, or pandoc).
Report it verbatim to the user — the stderr text is the most useful
diagnostic.

Common failure modes:

- A required dependency is missing. Neither the HTTP brew-service
  daemon nor stdio `vellum --mcp` gates startup on deps. Each
  conversion, CLI or MCP, checks before any converter runs: a PDF
  needs the selected backend (`weasyprint` by default, or `prince`)
  plus `node` and `mmdc`, and fails with `required dependency …
  not found on PATH` rather than an exec error. pandoc is checked
  only when rich-text import or pptx output is requested; poppler
  only on PDF import.
  Missing tools are listed with install instructions when a check
  runs.
- The `katex` node package is not installed globally. Fix with
  `npm install -g katex`.
- A Mermaid diagram fails to render (invalid syntax, missing
  Chromium for `mmdc`, etc.). The document still builds with a
  `<pre class="mermaid-error">` fallback for that diagram, but the
  failure is logged to stderr (1-based diagram index), returned as a
  soft error, and surfaces in the MCP `errors` array; the CLI exits
  non-zero after writing output.
- A Mermaid diagram is still too tall for one PDF page after width
  fitting. Wide tables and images scale/wrap to the printable width
  automatically; for a dense diagram that overflows vertically, try
  the `vellum:scale` hint.
