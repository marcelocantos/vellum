# STABILITY

Vellum is pre-1.0. This document catalogues the interaction surface a
1.0 lock would promise to keep.

## Stability commitment

Vellum 1.0 will be a backwards-compatibility contract. After 1.0, breaking
any of the following means forking the product:

- The public Go API of packages that consumers import
- The CLI flags, subcommands, and stdout/stderr contract
- The MCP server info and the `convert` tool schema
- The Markdown extension syntax vellum recognises (math, Mermaid, `vellum:scale`, `vellum:toc`)
- The set of recognised environment variables
- The runtime dependency expectations (tool names, minimum versions)

Until 1.0, any of these may change between minor releases.

## Interaction surface catalogue

Snapshot as of **v0.61.0** (`const version` in `cmd/vellum`). Annotations:

- **stable** — after 1.0, breaking this promise means forking the product.
- **needs review** — may still be refined after 1.0. A needs-review row is not a failed gate.
- **fluid** — actively evolving, and may still be true after 1.0. A fluid row is not a failed gate.

### Go package API

Package paths are under `github.com/marcelocantos/vellum/…`.

**`convert`** — the Markdown → PDF pipeline.

- `func Convert(ctx context.Context, inputPath, outputPath string, opts *Options) error` — **stable** (viewer PDF path still calls this; CLI/MCP PDF go through `Run`)
- `func RenderFile(ctx context.Context, inputPath string, opts *Options) (html string, soft []string, err error)` — **needs review** (second return is non-fatal Mermaid diagnostics; not `*SoftError`)
- `func Render(ctx context.Context, src []byte, opts *Options) (html string, soft []string, err error)` — **needs review** (same)
- `type SoftError struct { Messages []string }` — **needs review** (added in v0.9.0; `Convert` / `Run` wrap `soft` into this after still producing output; CLI non-zero exit / MCP `errors`)
- `type Options struct { CSS string; HeadExtra string; KaTeXCSSHref string; Style *Style; Backend string; MermaidFormat string; Template string; Defer bool; SourceLines bool; Sanitize bool }` — **needs review** (`Sanitize` passes the document's HTML through an allow-list sanitiser (`internal/safehtml`) and scrubs rendered fragments; the view server sets it; `SourceLines` tags rendered blocks with `SourceLineAttr` / `SourceEndAttr` for the viewer's scroll mapping; `MermaidFormat` is `MermaidSVG` default or `MermaidPNG`; PDF sinks force PNG; `Template` selects the pptx reference deck, added in v0.25.0; `KaTeXCSSHref` overrides where a math document links KaTeX's stylesheet, added in v0.26.0 — empty links the copy `KaTeXAssetDir` lays out)
- `func ScrubFragments(results map[string]FragmentResult) map[string]FragmentResult` — **needs review** (strips script, event handlers and script URLs from rendered KaTeX/Mermaid fragments; the viewer applies it to everything it serves or copies)
- `func KaTeXAssetDir() (string, error)` — **needs review** (added in v0.26.0; the directory under `os.UserCacheDir()/vellum/katex/<version>/` holding vellum's copy of the KaTeX stylesheet and fonts, written on first use)
- `const TemplateDefault` / `func TemplatesDir() (string, error)` — **needs review** (added in v0.25.0. `"default"` selects the installed pandoc's deck. Bare template names resolve in the `templates` subdirectory of `$XDG_CONFIG_HOME/vellum` when set, otherwise `%APPDATA%\vellum` when available on Windows, with `~/.config/vellum` as the fallback.)
- `const MermaidSVG, MermaidPNG` — **needs review**
- `type Style struct { ... }` — **needs review** (14-field customisation surface; `toc` added in 🎯T38; field set likely to grow before 1.0)
- `type Backend interface` — **needs review** (added in v0.4.0; the surface is small but extension shape may evolve)
- `func ResolveBackend(name string) (Backend, error)` — **needs review** (same)
- `const BackendWeasyPrint, BackendPrince, DefaultBackend` — **needs review** (default name may change pre-1.0)
- `type Dep struct { Name, Purpose, Install string }` — **stable**
- `func RequiredDeps(backendName string) []Dep` — **stable** (signature changed in v0.4.0 to take backend name)
- `func CheckDeps(backendName string) error` — **stable** (signature changed in v0.4.0 to take backend name; `Run` calls it before any converter runs when a request has a PDF sink, so CLI and MCP share the check (🎯T30.5); viewer PDF calls it too; stdio MCP no longer checks at startup)
- `var PandocDep Dep` — **needs review** (added in v0.31.0; `Run` adds it to the up-front check only for rich-text sources and pptx sinks)

**`convert` (router)** — media-orthogonal `Run` (🎯T14).

- `func Run(ctx context.Context, req *Request) (*Result, error)` — **needs review**
- `type Media`, `Endpoint`, `Request`, `Result`, `FilePair` — **needs review**
- `Result.MediaDir`, `Result.Assets` — **needs review** (extracted import media; also on MCP `ConvertOutput`)
- `const MediaFile, MediaContent, MediaClipboard, MediaFileReference, MediaConfluence` — **needs review** (`MediaConfluence` publishes a Markdown file; the API token is read from the OS keychain, not from `Request`)
- `const FormatMarkdown, FormatHTML, FormatRTF, FormatPDF, FormatPPTX, FormatRich` — **needs review** (`FormatRTF` is inferred from `.rtf` for file input and output — 🎯T25. `FormatPPTX` added in v0.25.0 for file output — 🎯T47.)
- `const FormatEmail` — **needs review** (🎯T131; the mail-body sink, `content` and `file` media only, never inferred. The file sink writes the HTML to the path and the plain text beside it as `.txt`; the default name is `<input>.email.html`)
- `Result.Text`, `Result.Attachments` — **needs review** (🎯T131; set by `FormatEmail`: the plain-text alternative and the inline images; also on MCP `ConvertOutput` as `text` and `attachments`)
- `func RenderEmail(src []byte, baseDir string) (mail *Email, notes []string, err error)` — **needs review** (🎯T131; `notes` lists what the mail could not carry as written; `Run` reports them as a `*SoftError`)
- `type Email struct { HTML string; Text string; Attachments []Attachment }`, `type Attachment struct { CID string; Path string; ContentType string; Filename string }` — **needs review** (🎯T131; `HTML` is one `<div>` with inline styles only)
- `func FormatForPath(path string) string` — **needs review** (added in v0.25.0; the format a file extension implies, or empty)
- `Request.Template` — **needs review** (added in v0.25.0; pptx reference deck for this call)
- `Request.ConfluenceSpace`, `ConfluencePage`, `ConfluenceParent`, `ConfluenceTitle` — **needs review** (destination overrides for `MediaConfluence`; empty fields use the file's front matter)

**`mcp`** — the MCP server (streamable HTTP preferred; stdio fallback).

- `func Serve(ctx context.Context, version string) error` — **stable** (stdio fallback)
- `func HTTPHandler(version string, baseStyle *convert.Style, baseBackend, baseTemplate string) http.Handler` — **needs review** (streamable HTTP; mounted at `/mcp` on the brew-service daemon, 🎯T31; `baseTemplate` added in v0.25.0)
- **Single tool** `convert` with `from`/`to` media endpoints (+ optional `files` sugar) — **needs review** (replaced the four-tool surface: old `convert_to_clipboard`, `convert_from_clipboard`, `import` removed)
- `type Endpoint`, `FilePair`, `ConvertInput`, `ConvertOutput` — **needs review**

**`clipboard`** — system-clipboard read/write (added in v0.2.0; reads added in v0.5.0; file refs in 🎯T14). macOS `Write` tries AppKit `NSAttributedString` first, then falls back to pandoc HTML→RTF (🎯T23). Windows (v0.28.0) is pure-Go user32: `Write` puts CF_HTML, RTF (pandoc) and CF_UNICODETEXT on the clipboard in one transaction, reads RTF/HTML/PDF, and reads and writes CF_HDROP file lists. Linux returns `ErrUnsupported`.

- `type Payload struct { HTML string }` — **needs review** (single-field today; RTF + plain text are derived; may grow explicit fields)
- `type Route string` — **needs review** (`RouteAppKit` preferred; `RoutePandoc` fallback drops CSS, keeps structure)
- `const RouteAppKit, RoutePandoc` — **needs review**
- `type WriteReport struct { Route Route; Fallback string }` — **needs review** (`Fallback` is empty on the AppKit path; a non-empty value is a degraded paste that `convert.Run` surfaces as a soft error)
- `func Write(p Payload) (WriteReport, error)` — **needs review** (macOS: AppKit, pandoc fallback; Windows: always `RoutePandoc`; Linux returns `ErrUnsupported`)
- `func ReadRTF() ([]byte, error)` — **needs review** (added in v0.5.0; macOS and Windows)
- `func ReadHTML() ([]byte, error)` — **needs review** (same)
- `func ReadRichText() (data []byte, format string, err error)` — **needs review** (RTF preferred, HTML fallback; format is "rtf"/"html"/"")
- `func ReadPDF() ([]byte, error)` — **needs review** (public.pdf / com.adobe.pdf; PowerPoint slide copies)
- `func ReadImportable() (data []byte, format string, err error)` — **needs review** (RTF, then HTML, then PDF)
- `type FileRefPayload struct { Paths []string }` — **needs review** (Finder-style file references)
- `func WriteFileRefs(p FileRefPayload) error` — **needs review** (macOS: pasteboard-owned NSFilenamesPboardType so data survives process exit; Windows: CF_HDROP)
- `func ReadFileRefs() ([]string, error)` — **needs review**
- `const FormatRTF, FormatHTML, FormatPDF` — **needs review**
- `var ErrUnsupported error` — **stable**

**`embed`** — compile-time assets.

- `var GitHubCSS string` — **needs review** (exposed for the CLI binary's own use; may become unexported if no external consumer appears)
- `var HTMLTemplate string` — **needs review** (same)
- `func KaTeX() fs.FS` / `var KaTeXVersion string` / `const KaTeXCSSName, KaTeXFontsDir` — **needs review** (added in v0.26.0; the vendored KaTeX stylesheet and woff2 fonts, rooted at `katex.min.css`)

**`docs`** — embedded documentation.

- `var AgentGuide string` — **stable** (embedded text of `docs/agents-guide.md`)

**`config`** — on-disk configuration (added in v0.4.0).

- `type Config struct { Backend string; Style *convert.Style; Template string; Viewer *Viewer }` — **needs review** (`Template` added in v0.25.0; `Viewer` added in v0.45.0)
- `type Viewer struct { Folders []string }`, `func (*Config) ViewerFolders() ([]string, error)` — **fluid** (🎯T81, added in v0.45.0: `viewer.folders` in `config.yaml` lists folders `serve-view` always serves, with everything beneath them; `~` expands to the home folder, `/` serves everything; a path that is not absolute is an error, a folder that does not exist is skipped by the server)
- `func Path() (string, error)` — **needs review** (XDG-aware path resolution)
- `func Load() (*Config, error)` — **needs review** (missing file returns empty Config, not error)

**`importer`** — rich-text → Markdown via pandoc; PDF via Poppler (added in v0.5.0).

- `func ImportFile(ctx context.Context, inputPath string, opts *Options) (Result, error)` — **needs review**
- `func ImportBytes(ctx context.Context, data []byte, opts *Options) (Result, error)` — **needs review** (format required on bytes)
- `func ImportFileMarkdown(ctx context.Context, inputPath, format string) (string, error)` — **needs review** (legacy Markdown-only wrapper)
- `func ImportBytesMarkdown(ctx context.Context, data []byte, format string) (string, error)` — **needs review** (same)
- `type Options struct { Format string; MediaDir string }` — **needs review**
- `type Result struct { Markdown string; MediaDir string; Assets []string }` — **needs review**
- `func CheckDep() error` — **needs review** (lazy pandoc dependency check)
- `var PandocDep struct { Name, Purpose, Install string }` — **needs review**

**`adf`** — Markdown → Atlassian Document Format. Isolated goldmark+GFM parser; no network, no mmdc (🎯T26). Publish calls `Convert`; the library itself is not the sink.

- `func Convert(markdown string, args *ConvertArgs) (*Document, error)` — **needs review**
- `func ConvertJSON(markdown string, args *ConvertArgs) ([]byte, error)` — **needs review**
- `type Document`, `Node`, `Mark`, `ConvertArgs` — **needs review**
- `type ImagePolicy` / `const ImagePolicyExternal, ImagePolicyLink, ImagePolicyFail, ImagePolicyFile` — **needs review** (default external; no silent relative→link; `ImagePolicyFile` records a local PNG, JPEG, or SVG as `LocalFilePrefix` plus the path)
- `const LocalFilePrefix` — **needs review**
- Math residue: `$…$` / `$$…$$` rewritten to `latex` codeBlock (declared in `adf/doc.go`). Footnotes and definition lists are not specially mapped.

**`confluence`** — publish a Markdown file to a Confluence Cloud page (🎯T74). Pages are REST API v2; attachment upload is REST API v1. The page id is stored in front matter (`confluence.page`). The site, email, and API token live in the OS keychain (`com.marcelocantos.vellum` / `confluence`) and are not accepted as flags, config, or environment variables.

- `func Publish(ctx context.Context, req Request) (Result, error)` — **needs review**
- `func LoadCredential() (Credential, error)`, `func StoreCredential(Credential) error` — **needs review**
- `type Request`, `Result`, `Credential` — **needs review**
- `func NewFake() *Fake` — **needs review** (local stand-in for tests; not used by the command)

**`internal/pandoc`** — HTML → RTF/plain export helper shared by the RTF file writer and clipboard fallback. Rich-text import stays in `importer/`.

- `const Binary = "pandoc"` — **needs review**
- `func Available() error` — **needs review**
- `func HTMLToRTF(ctx context.Context, html, resourcePath string) (rtf []byte, warnings []string, err error)` — **needs review** (writes standalone RTF and reports pandoc warnings. Pandoc ignores CSS.)
- `func HTMLToPlain(html string) ([]byte, error)` — **needs review**

**`viewer`** — localhost view server (HTML) + cached PDF open; macOS default Markdown handler (added in v0.6.0; view server in v0.14.0). Cache filename is `sha256(absPath)[:8]+ext` (not mtime). A `.stamp` sidecar records source mtime+size so HTML/PDF re-render in place when Markdown changes (🎯T28). The view server renders with `Sanitize` (an allow-list for the document's own HTML and URLs), sends a Content-Security-Policy that admits only its own nonce'd scripts and the editor bundle, sandboxes every other response (raw files a document links to, fragments, source text), and sets `nosniff` everywhere; cache stamp v9 refreshes old HTML shells to derive raster fit hints and strip viewer-owned markers from inline SVG. HTML responses inject view chrome at serve time (TOC, figure lightbox, PDF/clipboard/Finder actions under `/_vellum/`); at serve time the server also measures each Mermaid diagram and each SVG that stands alone in its block (`internal/svgfit`; an SVG image or a document's own `<svg>` since v0.44.0 and v0.47.0 respectively, marking the block `data-vellum-figure`; a remote image is measured after load through `GET /_vellum/svg-fit`, which fetches only an image the named document shows) and writes `--vellum-svg-natural` and `--vellum-svg-ems` on it, from which `chrome.css` sizes it (natural width, or wider until small print reaches 0.75em or typical text 1em, within the panel's gutters; since v0.44.0); a standalone PNG, JPEG or WebP is measured after first paint on macOS with Vision, cached by content in process memory, and grown by that rule up to twice its CSS width (🎯T85); Windows, PDF, RTF and clipboard conversion keep their usual raster sizing; the convert-cache HTML file stays chrome-free (🎯T32). An open view tab watches the source over `/_vellum/watch` (WebSocket, 5-minute heartbeat) and reloads on stamp change after the file has been quiet for a moment (🎯T43). A rename redirects that tab; a deletion leaves the rendered page up and reports it; a missing file is a waiting page until the file appears. GFM task-list checkboxes can toggle the source via `POST /_vellum/task-toggle` after consent (🎯T34); the response is a source stamp that chrome adopts without `location.reload()` (🎯T44). A toggle names the task (`index`, `line`, the `checked` state the reader saw) and, in `X-Vellum-Stamp`, the source stamp the page was rendered from (the page carries it as `data-stamp`); the server re-parses the file and flips that marker only when all of them still match, else 409 (428 without a stamp, 400 without `line`/`checked`). chrome.js sends toggles one at a time. Watch-triggered reloads restore heading-anchor or Y scroll and the focused task checkbox (or element id) from sessionStorage. A modal CodeMirror 6 editor (embedded bundle under `/_vellum/editor/`, built from `editor/`) reads `GET /_vellum/edit` and saves with `PUT /_vellum/edit`, whose `X-Vellum-Stamp` must name the stamp on disk (409 with the current stamp, 428 without one); both reject a non-loopback Host or a foreign Origin / Sec-Fetch-Site. Atomic source writes (task toggle and editor save) follow symlinks and keep the file mode.

- `func View(ctx context.Context, inputPath string, opts *ViewOptions) (string, error)` — **needs review** (HTML opens `http://127.0.0.1:18742/…` view-server URL; PDF still opens a cache file)
- `type ViewOptions struct { Format Format; Style *convert.Style; Backend string; Open func(string) error; CacheDir string; MaxBytes int64; MaxAge time.Duration; Now func() time.Time; ViewBaseURL string; SkipEnsureServer bool }` — **needs review**
- `type Server struct { Addr string; CacheDir string; Style *convert.Style; Backend string; Roots []string; … }` — **needs review** (added in v0.14.0; `Roots` lists folders served from the start — every other folder is served only after a request to open a document in it carries the metadata browsers send for direct navigations (`Sec-Fetch-Site: none` with `Sec-Fetch-Mode: navigate` and `Sec-Fetch-Dest: document`; `vellum view` and `open <url>` do this by opening the browser; a request with no fetch metadata does not grant. A raw HTTP client can supply these headers), which grants its git work tree, or else its folder, or only the file itself for a document directly in the home folder or a filesystem root; grants persist in `roots.json` in the cache directory, newest 64. Every path-taking route resolves symlinks and `..`, refuses (403) a path outside the served roots, and opens through `os.Root`)
- `func (*Server) ListenAndServe(ctx context.Context) error` — **needs review** (loopback-only bind; with `Server.T3Addr` set it also runs the T3 Code listener and writes its discovery file, removed when ctx ends)
- `Server.T3Addr`, `Server.Log`, `Server.OpenURL`, `func (*Server) T3Handler() http.Handler`, `func (*Server) ViewAddr() string`, `func DefaultT3Addr(viewAddr string) string`, `const T3PluginID, T3PluginName, T3PluginPath` — **fluid** (🎯T78: the listener T3 Code's plugin gateway reaches. Routes: `/t3` (probe, declaring Markdown file links with `click: "activate"` and `hover: false`; and the panel-plugin protocol v1 socket, where an `activate` request opens the document in the browser when the reader is at this machine and declines otherwise, and a `surface` request for a link grants the document's folder and answers with a web card path), `/c/<token>` (the document page in embedded form; token = base64url of the path), `/c/f/<token>` (raster images; SVG only when the gateway's `X-T3-Gateway-Features` lists `plugin-policy`), and under `/c/_vellum/` the watch, task-toggle, edit, editor, fragment, favicon and KaTeX routes: a card and everything it loads live in the one directory `/c/`, because T3 grants only a card's directory. The probe and socket prove the plugin's identity to T3 (a `secret` in the 0600 discovery file, an HMAC `proof` on the probe when T3 sends `X-T3-Nonce`, and a `hello-ack` for the socket's first `hello` frame) Folder grants on this listener occur only over the plugin socket. The embedded page uses relative URLs only and carries its script policy in a `<meta>` element; every response also sends a `T3-Content-Security-Policy` header for a gateway that enforces one)
- `const StampParam, StampLineParam` — **needs review** (the stamp as `?stamp=` on a write and `?stampline=1` on `GET /_vellum/edit`, for a client whose headers a proxy drops; every 409 ends with a `stamp <stamp>` line)
- `func (*Server) Handler() http.Handler` — **needs review** (Markdown GET injects chrome; `/_vellum/pdf` GET, `/_vellum/clipboard` POST, `/_vellum/reveal` POST, `/_vellum/watch` GET/WebSocket, `/_vellum/task-toggle` POST, `/_vellum/edit` GET/PUT, `/_vellum/editor/` GET, `/_vellum/file-manager-icon` GET)
- `const TaskIndexAttr, TaskLineAttr`, `type Task`, `func Tasks(src []byte) ([]Task, error)` (package `convert`) — **needs review** (`SourceLines` renders put `data-task-index` / `data-task-line` on each GFM task list item and leave its checkbox enabled; `Tasks` lists the same checkboxes, in the same order, with the byte offset of each marker, after the same math and Mermaid extraction, so markers in code, diagrams and math are not tasks)
- `const SourceLineAttr, SourceEndAttr` (package `convert`) — **needs review** (`data-source-line` / `data-source-end`: a block's first and last source lines, 1-based)
- `const ChromeEditPath, ChromeEditorPrefix, EditorEntry, StampHeader` — **needs review** (editor endpoint, bundle prefix, entry module, stamp header)
- `const ChromeFileManagerIconPath` — **needs review** (the reveal button's icon: the Finder icon as PNG on macOS, a folder SVG elsewhere)
- `func ViewURL(origin, absPath string) string` — **needs review**
- `func EnsureViewServer(origin string) error` — **needs review**
- `func ProbeViewServer(origin string) error` — **needs review**
- `const DefaultViewAddr, HealthPath` — **needs review** (`127.0.0.1:18742`, `/healthz`)
- `const FormatHTML, FormatPDF` — **needs review**
- `const CacheMaxBytes, CacheMaxAge` — **needs review** (50 MiB / 7 days defaults)
- `func InstallViewer(opts *InstallOptions) (appPath string, err error)` — **needs review** (macOS only; v0.7.0 compiles a Cocoa document-handler binary at install time — shell-script CFBundleExecutable cannot receive Launch Services open-document Apple Events)
- `func UninstallViewer(opts *InstallOptions) error` — **needs review** (macOS only)
- `const BundleID, AppName` — **needs review**
- `func InstallService(opts *ServiceOptions) (string, error)`, `func UninstallService() error`, `func ServiceStatus() (string, error)`, `type ServiceOptions`, `const ServiceTaskName` — **needs review** (Windows only: per-user logon Scheduled Task running `serve-view`; added in v0.28.0)

### CLI surface

Binary: `vellum`.

**Usage**

    vellum [options] <input.md...>
    vellum convert --from <media> --to <media> [path|-]
    vellum --mcp

**Flags** (all accepted with single- or double-dash form)

| Flag             | Purpose                                             | Stability |
|------------------|-----------------------------------------------------|-----------|
| `--help`         | Print usage to stdout, exit 0                       | stable    |
| `--help-agent`   | Print usage + embedded agent guide, exit 0          | stable    |
| `--version`      | Print version string to stdout, exit 0              | stable    |
| `--mcp`          | Run as stdio MCP server (fallback; HTTP on the brew-service daemon is preferred) | stable    |
| `--to-clipboard` | Sugar: file or stdin (`-`) → clipboard rich (macOS, Windows) | needs review |
| `--open`         | Open via localhost view server (alias for `view`). Added in v0.6.0; server URL behaviour in v0.14.0. | needs review |
| `--pdf`          | With `--open`/`view`: high-fidelity PDF instead of HTML. Added in v0.6.0. | needs review |
| `-o <path>`      | Output path (single-input only)                     | stable    |
| `--output <path>`| Same as `-o`                                        | stable    |
| `-o=<path>`      | Same as `-o` (inline form)                          | stable    |
| `--output=<path>`| Same as `-o` (inline form)                          | stable    |
| `--backend <name>` | Renderer: `weasyprint` (default) or `prince` (added in v0.4.0) | needs review |
| `--backend=<name>` | Same as `--backend <name>` (inline form)          | needs review |
| `--template <t>` | PowerPoint reference deck for `.pptx` output. Takes a `.pptx` or `.potx` path, a bare name under `TemplatesDir()`, or `default` for the installed pandoc's deck (added in v0.25.0). | needs review |
| `--template=<t>` | Same as `--template <t>` (inline form)              | needs review |

**Subcommands**

| Subcommand        | Purpose                                              | Stability    |
|-------------------|------------------------------------------------------|--------------|
| `vellum convert --from/--to` | Media-orthogonal conversion (file, content, clipboard, file_reference). Added in v0.8.0. | needs review |
| `vellum import <file>` | Sugar: rich-text → Markdown (via `convert`). Added in v0.5.0. | needs review |
| `vellum import --from-clipboard` | Sugar: clipboard rich → Markdown (macOS, Windows). Added in v0.5.0. | needs review |
| `vellum import … -o <path>` | Write the Markdown to a file instead of stdout. | needs review |
| `vellum import … --from <fmt>` | Override pandoc format autodetection. | needs review |
| `vellum view <file>` | Open via localhost view server (HTML → `http://127.0.0.1:18742/…`) or PDF cache file. Added in v0.6.0; server behaviour in v0.14.0. | needs review |
| `vellum serve-view` | Run the localhost daemon: Markdown view + streamable HTTP MCP at `/mcp` (loopback only). Added in v0.14.0; MCP mount in 🎯T31. `--t3-addr host:port\|off` places or disables the T3 Code listener (🎯T78, fluid). Stops cleanly on SIGINT/SIGTERM. | needs review |
| `vellum install-viewer` | Install Vellum Viewer.app as default .md handler (macOS). Added in v0.6.0. | needs review |
| `vellum uninstall-viewer` | Remove Vellum Viewer.app. Added in v0.6.0. | needs review |
| `vellum install-service` | Windows: register and start the per-user logon Scheduled Task for `serve-view` (`--addr`, `--no-start`). Added in v0.28.0. | needs review |
| `vellum uninstall-service` | Windows: end and delete that task. Added in v0.28.0. | needs review |

**Positional arguments**

- One or more input `.md` files (bare form sugar for file→PDF). **stable**. With `-o`, a recognised output extension picks the format (`.pptx` writes a deck, `.html` a page); unknown or absent extensions still mean PDF (changed in v0.25.0: it used to force PDF under any name). **needs review**.

**Output contract**

- **stdout** (CLI mode, file sinks): one line per written path. Content sinks print the text body. **needs review** (content path added with v0.8.0).
- **stderr** (CLI mode): error messages prefixed `Error: `; status lines for clipboard sinks. Non-zero exit on failure. **needs review**.
- **stdout** (MCP stdio mode): JSON-RPC 2.0 messages only, as required by the MCP
  stdio transport. **stable**.
- **HTTP** (MCP streamable HTTP at `/mcp` on `serve-view`): JSON-RPC 2.0 over
  the MCP streamable HTTP transport. **needs review** (🎯T31).
- **stderr** (MCP mode): reserved for diagnostics. Currently unused beyond
  errors surfaced by the SDK itself. **stable**.
- **Exit codes**: `0` on success, `1` on any error. **stable**.

### MCP server surface

- Transport: stdio (`mcp.StdioTransport`). **stable**.
- Server info: `{ name: "vellum", version: <build version> }`. **stable**.
- Protocol version: whatever the embedded `github.com/modelcontextprotocol/go-sdk` version negotiates. **needs review** (SDK is pre-1.x on its own track; bumping it may shift the minimum protocol version).

**Tools**: single `convert` (media-orthogonal `from`/`to`; 🎯T14).
Removed: `convert_to_clipboard`, `convert_from_clipboard`, `import`.

**Tool: `convert`**

- **Description**: media-orthogonal convert across file, content,
  clipboard, and file_reference; formats inferred; content/clipboard
  PDF and pptx sinks refused; pptx is output-only. Optional `files`
  sugar for Markdown→PDF batch. Optional `style` / `backend` /
  `template`. **needs review**
- **Input schema**: **needs review**

  ```json
  {
    "from": { "media": "file|content|clipboard|file_reference", "path?": "…", "paths?": [], "content?": "…", "format?": "…" },
    "to":   { "media": "file|content|clipboard|file_reference", "path?": "…", "format?": "…" },
    "files": [{ "input": "…", "output?": "…" }],
    "style?": {},
    "backend?": "weasyprint|prince",
    "template?": "<.pptx path | bare name | default>"
  }
  ```

- **Structured output**: **needs review**

  ```json
  {
    "from_media": "…",
    "to_media": "…",
    "from_format": "…",
    "to_format": "…",
    "paths": ["…"],
    "content": "…",
    "errors": ["…"],
    "media_dir": "…",
    "assets": ["…"],
    "text": "…",
    "attachments": [{ "cid": "…", "path": "…", "content_type": "…", "filename": "…" }]
  }
  ```

  `text` / `attachments` are set by `to.format: "email"`: `content` is the HTML body, `text` its plain-text alternative, `attachments` the local images the body shows as `cid:` references. The text content then labels both parts. **needs review**

  `media_dir` / `assets` are set on rich-text and PDF import. **needs review**

- **Text content**: Markdown/HTML body when `to.media=content`; otherwise a short summary. **needs review**.
- **`isError`**: set to `true` when the conversion fails (or when a batch has no successful paths and only errors). **needs review**.
- **Platform**: `clipboard` and `file_reference` media work on macOS and Windows; Linux returns unsupported.

### Markdown syntax extensions

These are the extensions beyond CommonMark that vellum recognises. Anything
not listed here is either GFM (via goldmark's GFM extension) or not supported.

- **GFM** — tables, task lists, strikethrough, autolinks. **stable**.
- **Footnotes** — PHP Markdown Extra style. **stable**.
- **Definition lists** — PHP Markdown Extra style. **stable**.
- **Typographer** — goldmark's smart-punctuation transform. **stable**.
- **YAML front-matter** — `title` field extracted for `<title>`. **stable**.
- **Inline math** — `$...$` rendered via server-side KaTeX. **stable**.
- **Block math** — `$$...$$` rendered via server-side KaTeX. **stable**.
- **Code-block protection** — `$…$` inside code is not extracted as math, for every form of code CommonMark has: fences of ``` or `~~~` (indented up to three spaces, in lists and block quotes), indented code blocks, and code spans of any backtick count. Code is found by goldmark's own parse (`internal/mdmath`), shared by the HTML/PDF pipeline and the ADF converter. **stable**.
- **Mermaid** — ```` ```mermaid ```` fenced blocks via `mmdc`. HTML/view embed **SVG** (vector). PDF keeps **PNG** at 2× scale because Mermaid SVG `foreignObject` labels do not paint in Prince. **stable** (dual path, 🎯T17).
- **`<!-- vellum:scale N -->`** hint — applies a CSS `max-width: N * 100%` to the *next* Mermaid block. `N > 0`. **stable** (the comment syntax is stable; future hints may be added under the same `vellum:` prefix).
- **`<!-- vellum:toc -->`** hint — replaced with a static Contents list (nested heading links, depth h1–h3). Same effect as `style.toc: true` except placement follows the hint. **needs review** (🎯T38).

### Environment variables

- `VELLUM_VIEW_ADDR=<host:port>` — loopback listen address for `vellum serve-view`
  (default `127.0.0.1:18742`). Also the MCP HTTP origin (`/mcp` on the same
  listener). **needs review** (added in v0.14.0; MCP mount 🎯T31).
- `VELLUM_T3_ADDR=<host:port>|off` — loopback listen address of the T3 Code
  listener (`serve-view --t3-addr`). Default: the view port plus one on
  macOS, off elsewhere. **fluid** (🎯T78).
- `VELLUM_DEBUG_HTML=<path>` — if set, vellum writes the assembled HTML to
  this path before invoking the PDF backend (WeasyPrint default, or Prince).
  Intended for development only. Math documents link vellum's own KaTeX
  stylesheet (see *Embedded assets*); documents without math omit it.
  **needs review** (may be renamed with a `VELLUM_DEBUG_*` namespace if
  more debug hooks are added).

### Embedded assets

- GitHub-style Markdown CSS (chroma-compatible syntax highlighting classes).
  **needs review** (users may reasonably want to override this; the `Options.CSS`
  hook already allows it, but the embedded default may shift).
- HTML wrapper template. **stable** (layout choices are minimal; anything
  surfaced via CSS overrides rather than template edits).
- KaTeX stylesheet and woff2 fonts (`embed/katex`, vendored by
  `scripts/vendor-katex.sh`; `TestKaTeXVersionMatchesRenderer` pins them to
  the installed `katex` package). The viewer serves them at `/_vellum/katex/`;
  PDF and standalone HTML link the copy `convert.KaTeXAssetDir` writes under
  `os.UserCacheDir()/vellum/katex/<version>/`. Nothing is fetched from a CDN.
  **needs review** (added in v0.26.0).

### Runtime dependencies

Required external binaries on `PATH`:

- **One renderer backend** (selectable via config or per-call):
  - `weasyprint` — WeasyPrint 60 or later. **stable** (default).
  - `prince` — Prince 16.2 or later. **stable** (opt-in via `backend: prince`).
- `node` — **stable**. The embedded Mermaid hook requires `module.registerHooks`, available in Node 22.15.0+ on the 22.x line, 23.5.0+ on the 23.x line, and Node 24 and later. Diagrams fall back to source on older builds.
- `mmdc` — mermaid-cli. **stable**. A release whose `src/index.js` or `src/puppeteerIntercept.js` the confine hook does not recognise leaves diagrams as source. The installed Puppeteer version determines the required `chrome-headless-shell` build. Vellum launches it with `headless: "shell"` and `pipe: true` and shares one browser per process.
- `pandoc` — Pandoc 3.x. **needs review** (rich-text import with `--extract-media`, RTF file output, and pptx output via `--reference-doc`. Checked when needed.)
- `pdftoppm` / `pdftotext` — Poppler. **needs review** (PDF import: page images + text; lazily checked).

Required Node package (installed globally):

- `katex` — `npm install -g katex`. **stable** (renders the HTML; its stylesheet and fonts are embedded, see *Embedded assets*).

Bundling strategy may change (see *Out of scope for 1.0*), but the
dependency set itself is considered stable.

## Gaps and prerequisites

These are inputs to the agent's `## 1.0 judgment`. They do not authorize the cut.

- **Cross-platform coverage.** **Additive.** Releases ship darwin-arm64 and
  windows-arm64/amd64. The full suite runs with `VELLUM_REQUIRE_DEPS=1`
  on macOS and the Windows 11 arm64 VM. On macOS, the census uses
  `go test -json` to allow only skips with a recorded pasteboard reason
  for that package and test. On Windows, the gate allows no skips
  (🎯T69). Paste into Word and Outlook has not been checked yet (🎯T48).
- **Runtime dependency installer.** **Additive.** First-time setup of `mmdc` + its
  pinned Chromium is a consistent pain point. A `vellum doctor` or
  equivalent one-shot setup command can land later.
- **Custom CSS API smoke-test.** **Expandability.** `Options.CSS` is exposed but not
  exercised by the CLI. Either wire a `--css` flag or remove the
  field; leaving the bare string locks that shape.
- **`HeadExtra`.** **Expandability.** Currently a bare string append. Either keep (and
  document) or replace with a typed options struct. Leaving it locks that shape.
- **Error-shape consistency.** **Expandability.** Per-file errors in `ConvertOutput.Errors`
  are currently strings ("path: message"). A structured `{path, message}`
  object would revise that promise.
- **Audit logging.** **Additive.** `docs/audit-log.md` is new; the release skill
  appends to it. The convention can keep developing after the lock.
- **Binding / wrapper libraries.** **Additive.** None exist. If any land (e.g., a
  Node/Python wrapper that speaks streamable HTTP at `/mcp` or spawns
  `vellum --mcp`), catalogue their public surface here when they do.
- **Concurrent convert.** **Closure.** `convert.Convert` is not documented
  as safe for concurrent use. Each call writes to a distinct
  temp file and a caller-chosen output path, so parallel calls should
  work, and that promise is still unstated. A later finding that they must not run together is a situation the locked contract has not absorbed.

## Out of scope for 1.0

Features and changes explicitly deferred past 1.0.

- **Bundled Chromium.** Distributing a Chromium binary alongside
  vellum would solve the `mmdc` setup pain but adds ~200 MB to the
  release and introduces a security-update treadmill. Stays external.
- **Further writers.** EPUB and ADF as a `Run` sink (🎯T27) are deferred.
- **Additional renderers.** vellum now supports WeasyPrint (default) and
  Prince (opt-in). No plans to add wkhtmltopdf (deprecated/abandoned) or
  headless Chrome (Chromium footprint is prohibitive for a CLI tool).
- **Plugin architecture.** No goldmark extension plugin API, no custom
  preprocessor registration. Users who need this can fork.
- **Non-squash merges.** Release history is linear by policy. Not a
  stability concern but stated for the avoidance of doubt.

## 1.0 judgment

Evaluated at v0.25.0 (2026-10-02). That release changed the bare `-o`
rule: a recognised output extension picks the format, and an unknown or
absent extension still means PDF.

**Expandability.** A requirement not yet seen can be met by addition.

`Options.CSS`, `HeadExtra`, and `ConvertOutput.Errors` (`"path: message"`
strings) can each gain a typed field beside the current value. Media
(`file`, `content`, `clipboard`, `file_reference`), formats (`markdown`,
`html`, `rtf`, `pdf`, `pptx`, `rich`, `email`), and backends (`weasyprint`,
`prince`) can each gain a value. `Style` can gain fields. `--template`
and `FormatPPTX` can gain behavior beside the v0.25.0 rules. The `-o`
extension rule is the rule a lock would keep. The `FormatRTF` file sink
uses that rule.

No expandability concern would force a fork.

**Closure.** The risk is an unmapped part of the domain that the locked
contract could not absorb.

`convert.Convert` has no documented concurrency promise. Each call
writes a distinct temp file (`vellum-*.html`, `vellum-mmd-*`,
`vellum-reference-*`) and a caller-chosen output path. The promise a
lock can state is that parallel calls with distinct outputs are safe.
A later discovery that those calls must not overlap would be an
unmapped situation. Distinct temp files are what the code does today.

PowerPoint output is checked in LibreOffice headless. Microsoft
PowerPoint has not opened a deck, and `.potx` is accepted but untested.
The promise on the table is a pandoc reference-doc pptx sink. A
byte-level fix in the reference deck stays inside that promise. A
change to template resolution, or to how markdown is carved into
slides, would break callers who depend on today's decks. Nothing now
known requires that change.

No closure concern would force a fork. A setup command, the
audit-log convention, language bindings, EPUB, and ADF as a
`Run` sink can land later by addition.

## 1.0 readiness check

The cut requires the agent's `## 1.0 judgment`, under `/release` B.3a. The last breaking release is v0.25.0 (2026-10-02). The settling-period checklist, including a threshold scaled to surface size, no longer authorizes or blocks the cut.
