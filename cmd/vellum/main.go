// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"syscall"

	"github.com/marcelocantos/vellum/config"
	"github.com/marcelocantos/vellum/convert"
	"github.com/marcelocantos/vellum/docs"
	"github.com/marcelocantos/vellum/internal/dataless"
	"github.com/marcelocantos/vellum/internal/exttool"
	"github.com/marcelocantos/vellum/internal/hint"
	vellummcp "github.com/marcelocantos/vellum/mcp"
	"github.com/marcelocantos/vellum/viewer"
)

const version = "0.61.0"

func main() {
	// First, so every read and every child process can open cloud-only
	// files (OneDrive, Google Drive, iCloud) even under launchd.
	if err := dataless.Enable(); err != nil {
		fmt.Fprintf(os.Stderr, "vellum: warning: cloud-only files may not open: %v\n", err)
	}
	err := run()
	// The Mermaid worker, and anything a command returned without waiting
	// for, ends with the command.
	exttool.StopAll()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	args := os.Args[1:]
	if len(args) > 0 {
		switch args[0] {
		case "convert":
			return runConvert(args[1:])
		case "publish":
			return runPublish(args[1:])
		case "import":
			return runImport(args[1:])
		case "view":
			return runView(args[1:])
		case "serve-view":
			return runServeView(args[1:])
		case "install-viewer":
			return runInstallViewer(args[1:])
		case "uninstall-viewer":
			return runUninstallViewer(args[1:])
		case "install-service":
			return runInstallService(args[1:])
		case "uninstall-service":
			return runUninstallService(args[1:])
		}
	}

	// Manual arg parsing to allow flags anywhere (Go's flag package
	// stops at the first non-flag argument).
	var (
		showHelp      bool
		showHelpAgent bool
		showVersion   bool
		mcpMode       bool
		toClipboard   bool
		openMode      bool
		asPDF         bool
		output        string
		backend       string
		template      string
		positional    []string
	)

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--help" || a == "-help":
			showHelp = true
		case a == "--help-agent" || a == "-help-agent":
			showHelpAgent = true
		case a == "--version" || a == "-version":
			showVersion = true
		case a == "--mcp" || a == "-mcp":
			mcpMode = true
		case a == "--to-clipboard" || a == "-to-clipboard":
			toClipboard = true
		case a == "--open" || a == "-open":
			openMode = true
		case a == "--pdf" || a == "-pdf":
			// Accepted with --open / view; rejected for other modes below.
			asPDF = true
		case a == "-o" || a == "--output":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			output = args[i]
		case strings.HasPrefix(a, "-o="):
			output = a[len("-o="):]
		case strings.HasPrefix(a, "--output="):
			output = a[len("--output="):]
		case a == "--backend":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			backend = args[i]
		case strings.HasPrefix(a, "--backend="):
			backend = a[len("--backend="):]
		case a == "--template":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			template = args[i]
		case strings.HasPrefix(a, "--template="):
			template = a[len("--template="):]
		case a == "-":
			// Stdin sentinel for --to-clipboard (and similar). Must not
			// fall through to the unknown-flag branch.
			positional = append(positional, a)
		case strings.HasPrefix(a, "-"):
			return unknownPublishFlag(a)
		default:
			positional = append(positional, a)
		}
	}

	if showHelp {
		printUsage()
		return nil
	}

	if showHelpAgent {
		printUsage()
		fmt.Println()
		fmt.Print(docs.AgentGuide)
		if !strings.HasSuffix(docs.AgentGuide, "\n") {
			fmt.Println()
		}
		return nil
	}

	if showVersion {
		fmt.Println(version)
		return nil
	}

	if mcpMode {
		return runMCP()
	}

	if openMode {
		// --open is a flag form of `vellum view`.
		viewArgs := append([]string{}, positional...)
		if asPDF {
			viewArgs = append([]string{"--pdf"}, viewArgs...)
		}
		if backend != "" {
			viewArgs = append([]string{"--backend", backend}, viewArgs...)
		}
		return runView(viewArgs)
	}
	if asPDF {
		return fmt.Errorf("--pdf is only valid with --open or the view subcommand")
	}

	if toClipboard {
		return runClipboard(positional, output, backend)
	}

	return runCLI(positional, output, backend, template)
}

// effectiveBackend resolves the backend name as: CLI flag > config > default.
// Returns the empty string when nothing is set so callers can use it directly
// — convert.ResolveBackend treats "" as DefaultBackend.
func effectiveBackend(flag, fromConfig string) string {
	if flag != "" {
		return flag
	}
	return fromConfig
}

// effectiveTemplate resolves the pptx template as: CLI flag > config >
// pandoc default. Empty means pandoc's default deck.
func effectiveTemplate(flag, fromConfig string) string {
	if flag != "" {
		return flag
	}
	return fromConfig
}

func runClipboard(args []string, output, backendFlag string) error {
	if len(args) == 0 {
		printUsage()
		return fmt.Errorf("no input specified (provide a .md file or '-' for stdin)")
	}
	if len(args) > 1 {
		return fmt.Errorf("--to-clipboard accepts a single input (file path or '-')")
	}
	if output != "" {
		return fmt.Errorf("--to-clipboard and -o are mutually exclusive")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	req := &convert.Request{
		To:      convert.Endpoint{Media: convert.MediaClipboard},
		Style:   cfg.Style,
		Backend: effectiveBackend(backendFlag, cfg.Backend),
	}
	if args[0] == "-" {
		src, err := io.ReadAll(os.Stdin)
		if err != nil {
			return fmt.Errorf("reading stdin: %w", err)
		}
		if len(src) == 0 {
			return fmt.Errorf("--to-clipboard: stdin is empty")
		}
		req.From = convert.Endpoint{Media: convert.MediaContent, Content: string(src)}
	} else {
		req.From = convert.Endpoint{Media: convert.MediaFile, Path: args[0]}
	}
	if _, err := convert.Run(context.Background(), req); err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Copied to clipboard.")
	return nil
}

func runView(args []string) error {
	var (
		showHelp   bool
		asPDF      bool
		backend    string
		positional []string
	)
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--help" || a == "-help":
			showHelp = true
		case a == "--pdf" || a == "-pdf":
			asPDF = true
		case a == "--backend":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			backend = args[i]
		case strings.HasPrefix(a, "--backend="):
			backend = a[len("--backend="):]
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("unknown flag for view: %s", a)
		default:
			positional = append(positional, a)
		}
	}
	if showHelp {
		printViewUsage()
		return nil
	}
	if len(positional) == 0 {
		printViewUsage()
		return fmt.Errorf("view: no input file specified")
	}
	if len(positional) > 1 {
		return fmt.Errorf("view: only one input file at a time")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	format := viewer.FormatHTML
	if asPDF {
		format = viewer.FormatPDF
	}
	path, err := viewer.View(context.Background(), positional[0], &viewer.ViewOptions{
		Format:  format,
		Style:   cfg.Style,
		Backend: effectiveBackend(backend, cfg.Backend),
	})
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, path)
	return nil
}

func runInstallViewer(args []string) error {
	for _, a := range args {
		switch a {
		case "--help", "-help":
			printInstallViewerUsage()
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return fmt.Errorf("unknown flag for install-viewer: %s", a)
			}
			return fmt.Errorf("install-viewer takes no arguments")
		}
	}
	appPath, err := viewer.InstallViewer(nil)
	if err != nil {
		return err
	}
	fmt.Printf("Installed %s and registered as default Markdown viewer.\n", appPath)
	fmt.Println("Double-click a .md file to open it rendered. Re-run after brew upgrades if the launcher path goes stale.")
	return nil
}

func runUninstallViewer(args []string) error {
	for _, a := range args {
		switch a {
		case "--help", "-help":
			printUninstallViewerUsage()
			return nil
		default:
			if strings.HasPrefix(a, "-") {
				return fmt.Errorf("unknown flag for uninstall-viewer: %s", a)
			}
			return fmt.Errorf("uninstall-viewer takes no arguments")
		}
	}
	if err := viewer.UninstallViewer(nil); err != nil {
		return err
	}
	fmt.Println("Removed Vellum Viewer.app. Previous default Markdown handler is not restored automatically — set it via Finder Get Info if needed.")
	return nil
}

func runServeView(args []string) error {
	var (
		showHelp bool
		addr     string
		t3Addr   = strings.TrimSpace(os.Getenv(t3AddrEnv))
	)
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--help" || a == "-help":
			showHelp = true
		case a == "--addr" || a == "--t3-addr":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			if a == "--addr" {
				addr = args[i]
			} else {
				t3Addr = args[i]
			}
		case strings.HasPrefix(a, "--addr="):
			addr = a[len("--addr="):]
		case strings.HasPrefix(a, "--t3-addr="):
			t3Addr = a[len("--t3-addr="):]
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("unknown flag for serve-view: %s", a)
		default:
			return fmt.Errorf("serve-view takes no positional arguments")
		}
	}
	if showHelp {
		printServeViewUsage()
		return nil
	}
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	folders, err := cfg.ViewerFolders()
	if err != nil {
		return err
	}
	srv := &viewer.Server{
		Addr:    addr,
		Style:   cfg.Style,
		Backend: cfg.Backend,
		MCP:     vellummcp.HTTPHandler(version, cfg.Style, cfg.Backend, cfg.Template),
		Log:     func(msg string) { fmt.Fprintln(os.Stderr, "vellum: "+msg) },
		Roots:   folders,
	}
	for _, f := range folders {
		if info, err := os.Stat(f); err != nil || !info.IsDir() {
			srv.Log("viewer.folders: " + f + " is not a folder here; skipped")
			continue
		}
		srv.Log("always serving " + f + " (viewer.folders)")
	}
	if rc := cfg.Viewer; rc != nil && rc.Remote != nil && rc.Remote.URL != "" {
		remoteFolders, err := cfg.RemoteFolders()
		if err != nil {
			return err
		}
		srv.Remote = &viewer.RemoteReader{URL: rc.Remote.URL, Addr: rc.Remote.Addr, Folders: remoteFolders, TaskWriteback: rc.Remote.TaskWriteback}
	}
	switch t3Addr {
	case t3AddrOff:
	case "":
		// T3 Code's plugin discovery has only been exercised on macOS;
		// elsewhere the listener starts when an address is given.
		if runtime.GOOS == "darwin" {
			srv.T3Addr = viewer.DefaultT3Addr(srv.ViewAddr())
		}
	default:
		srv.T3Addr = t3Addr
	}
	fmt.Fprintf(os.Stderr, "vellum server listening on %s (view + MCP %s%s)\n", srv.Origin(), srv.Origin(), viewer.MCPPath)
	// A stop signal ends the server cleanly, so the file that advertises
	// the T3 Code plugin is removed with it. stop then ends the renders
	// still running.
	ctx, stop := exttool.SignalContext(context.Background(), stopSignals...)
	defer stop()
	err = srv.ListenAndServe(ctx)
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// stopSignals end serve-view. SIGTERM is what launchd and a service
// manager send; it is never delivered on Windows, where Ctrl+C is.
var stopSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

const (
	// t3AddrEnv names the T3 Code listener's address (see --t3-addr).
	t3AddrEnv = "VELLUM_T3_ADDR"
	// t3AddrOff as that address turns the T3 Code plugin off.
	t3AddrOff = "off"
)

func printViewUsage() {
	fmt.Print(osText(`Usage: vellum view [options] <file.md>
       vellum --open [options] <file.md>

Open a Markdown file as rendered HTML on the localhost view server
(http://127.0.0.1:18742 by default), or as PDF via a cache file.
HTML mode converts one file per browser request — in-page .md links
stay on the server; the open tab watches the source and reloads when
it settles (scroll restored best-effort). A rename redirects the tab;
a deletion leaves the page up.
Never writes next to the source file.

Requires the view server (auto-started if needed). Prefer a persistent
daemon: {{service}}  (or: vellum serve-view). That
process also hosts streamable HTTP MCP at /mcp.

Options:
  --help              Show this help
  --pdf               Render PDF (high fidelity) instead of HTML
  --backend <name>    PDF backend: "weasyprint" (default) or "prince"
                      (only relevant with --pdf)

Examples:
  vellum view notes.md            # HTML → browser via view server
  vellum view --pdf notes.md      # PDF → {{pdfviewer}}
  vellum --open notes.md          # flag form of view

HTML cache lives under the user cache dir ({{cachedir}}),
managed by the view server. Pruned on each convert: entries older than
7 days are dropped; if total size still exceeds 50 MB, oldest entries
are evicted until under cap.
`))
}

func printServeViewUsage() {
	fmt.Print(osText(`Usage: vellum serve-view [--addr host:port] [--t3-addr host:port|off]

Run the localhost daemon (foreground): Markdown view server plus
streamable HTTP MCP at /mcp. Binds loopback only — default
127.0.0.1:18742 (override with --addr or VELLUM_VIEW_ADDR).

A second loopback listener serves T3 Code, which shows a Markdown file
link clicked in a chat as a card with the document in it. It defaults to
the view port plus one on macOS and is off elsewhere (--t3-addr or
VELLUM_T3_ADDR sets it; "off" disables it). While the T3 listener runs,
the daemon advertises it in $XDG_DATA_HOME/t3code/plugins when that
variable is an absolute path, otherwise ~/.local/share/t3code/plugins.
Enable it once in T3 Code under Settings → Plugins.

The server serves only folders a Markdown document was opened from
(vellum view, a typed URL, open <url>). To serve folders from the
start, list them in config.yaml:

  viewer:
    folders:
      - ~/work    # "/" serves everything

Each GET of a .md/.markdown path converts that one file to HTML (no
link-graph crawl). Relative .md links are rewritten to same-origin
URLs. An open tab watches the source over /_vellum/watch and reloads
after the file has been quiet for a moment. A rename redirects the tab;
a deletion leaves the rendered page up; a missing file is shown when it
appears. Served pages include view chrome (TOC, figure
lightbox, PDF/clipboard/{{filemanager}}, live reload, editable task lists under
/_vellum/). Chrome is not written into the convert cache.

MCP clients connect to http://127.0.0.1:18742/mcp (do not probe /mcp
with bare curl — it only accepts MCP JSON-RPC). Prefer this over
spawning vellum --mcp per session.

Install as a per-user background service:

  {{service}}

Or run in the foreground for debugging. {{click}} / vellum view open
URLs on this server.
`))
}

func printInstallViewerUsage() {
	fmt.Print(`Usage: vellum install-viewer

Generate ~/Applications/Vellum Viewer.app, register it with Launch
Services, and set it as the default handler for Markdown (.md, etc.).

The app executable is a small Cocoa binary (compiled with clang at
install time) that receives open-document Apple Events from Launch
Services and runs 'vellum --open'. A shell-script launcher cannot
receive those events — double-click would silently do nothing.

Requires macOS and Xcode Command Line Tools (clang). Setting the
default handler requires 'duti' on PATH (brew install duti). Without
duti the bundle is still installed and can be chosen via Finder Get
Info → Open with.

Re-run after 'brew upgrade vellum' so LSEnvironment points at the new
CLI path. Debug log: ~/Library/Logs/vellum-viewer.log
`)
}

func printUninstallViewerUsage() {
	fmt.Print(`Usage: vellum uninstall-viewer

Remove ~/Applications/Vellum Viewer.app. Does not restore the previous
default Markdown handler — use Finder Get Info to reassign if needed.
`)
}

func runConvert(args []string) error {
	var (
		showHelp   bool
		fromMedia  string
		toMedia    string
		fromFmt    string
		toFmt      string
		output     string
		backend    string
		template   string
		space      string
		page       string
		parent     string
		title      string
		positional []string
	)
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--help" || a == "-help":
			showHelp = true
		case a == "--from":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			fromMedia = args[i]
		case strings.HasPrefix(a, "--from="):
			fromMedia = a[len("--from="):]
		case a == "--to":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			toMedia = args[i]
		case strings.HasPrefix(a, "--to="):
			toMedia = a[len("--to="):]
		case a == "--format":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			fromFmt = args[i]
		case strings.HasPrefix(a, "--format="):
			fromFmt = a[len("--format="):]
		case a == "--to-format":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			toFmt = args[i]
		case strings.HasPrefix(a, "--to-format="):
			toFmt = a[len("--to-format="):]
		case a == "-o" || a == "--output":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			output = args[i]
		case strings.HasPrefix(a, "-o="):
			output = a[len("-o="):]
		case strings.HasPrefix(a, "--output="):
			output = a[len("--output="):]
		case a == "--backend":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			backend = args[i]
		case strings.HasPrefix(a, "--backend="):
			backend = a[len("--backend="):]
		case a == "--template":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			template = args[i]
		case strings.HasPrefix(a, "--template="):
			template = a[len("--template="):]
		case a == "--space" || a == "--page" || a == "--parent" || a == "--title":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			switch a {
			case "--space":
				space = args[i]
			case "--page":
				page = args[i]
			case "--parent":
				parent = args[i]
			case "--title":
				title = args[i]
			}
		case strings.HasPrefix(a, "--space="):
			space = a[len("--space="):]
		case strings.HasPrefix(a, "--page="):
			page = a[len("--page="):]
		case strings.HasPrefix(a, "--parent="):
			parent = a[len("--parent="):]
		case strings.HasPrefix(a, "--title="):
			title = a[len("--title="):]
		case a == "-":
			positional = append(positional, a)
		case strings.HasPrefix(a, "-"):
			return unknownConvertFlag(a)
		default:
			positional = append(positional, a)
		}
	}
	if showHelp {
		printConvertUsage()
		return nil
	}
	if fromMedia == "" || toMedia == "" {
		printConvertUsage()
		return fmt.Errorf("convert: --from and --to are required")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	req := &convert.Request{
		From:             convert.Endpoint{Media: convert.Media(fromMedia), Format: fromFmt},
		To:               convert.Endpoint{Media: convert.Media(toMedia), Format: toFmt, Path: output},
		Style:            cfg.Style,
		Backend:          effectiveBackend(backend, cfg.Backend),
		Template:         effectiveTemplate(template, cfg.Template),
		ConfluenceSpace:  space,
		ConfluencePage:   page,
		ConfluenceParent: parent,
		ConfluenceTitle:  title,
	}

	switch convert.Media(fromMedia) {
	case convert.MediaFile:
		if len(positional) == 0 {
			return fmt.Errorf("convert: from file requires a path")
		}
		if len(positional) == 1 {
			req.From.Path = positional[0]
		} else {
			req.From.Paths = positional
		}
	case convert.MediaContent:
		var src []byte
		if len(positional) == 0 || (len(positional) == 1 && positional[0] == "-") {
			src, err = io.ReadAll(os.Stdin)
			if err != nil {
				return fmt.Errorf("reading stdin: %w", err)
			}
		} else if len(positional) == 1 {
			src, err = os.ReadFile(positional[0])
			if err != nil {
				return err
			}
		} else {
			return fmt.Errorf("convert: from content accepts at most one path or '-'")
		}
		if len(src) == 0 {
			return fmt.Errorf("convert: empty content")
		}
		req.From.Content = string(src)
	case convert.MediaClipboard, convert.MediaFileReference:
		if len(positional) > 0 {
			return fmt.Errorf("convert: from %s does not take a path", fromMedia)
		}
	default:
		return fmt.Errorf("convert: unknown --from media %q", fromMedia)
	}

	res, err := convert.Run(context.Background(), req)
	if printErr := printRunResult(res); printErr != nil && err == nil {
		return printErr
	}
	return err
}

func printRunResult(res *convert.Result) error {
	if res == nil {
		return nil
	}
	if res.Content != "" {
		fmt.Print(res.Content)
		if !strings.HasSuffix(res.Content, "\n") {
			fmt.Println()
		}
	}
	for _, p := range res.Paths {
		fmt.Println(p)
	}
	if res.Content == "" && len(res.Paths) == 0 {
		switch res.ToMedia {
		case convert.MediaClipboard:
			fmt.Fprintln(os.Stderr, "Copied to clipboard.")
		case convert.MediaFileReference:
			fmt.Fprintln(os.Stderr, "Placed file reference on clipboard.")
		}
	}
	if res.MediaDir != "" {
		fmt.Fprintln(os.Stderr, "Media dir:", res.MediaDir)
	}
	for _, a := range res.Assets {
		fmt.Fprintln(os.Stderr, "Asset:", a)
	}
	for _, a := range res.Attachments {
		fmt.Fprintf(os.Stderr, "Inline image: cid:%s %s (%s)\n", a.CID, a.Path, a.ContentType)
	}
	for _, e := range res.Errors {
		fmt.Fprintf(os.Stderr, "Error: %s\n", e)
	}
	return nil
}

func printConvertUsage() {
	fmt.Print(`Usage: vellum convert --from <media> --to <media> [path|-] [options]

Media-orthogonal conversion. Media: file | content | clipboard | file_reference | confluence.

Options:
  --from <media>      Source medium (required)
  --to <media>        Sink medium (required)
  --format <fmt>      Source format override (markdown, html, rtf, docx, …)
  --to-format <fmt>   Sink format override (markdown, html, pdf, rtf, pptx, email, …)
  -o <path>           Output path (file / file_reference sinks)
  --backend <name>    PDF backend: weasyprint (default) or prince
  --template <t>      PowerPoint reference deck for pptx output. Takes a .pptx
                      or .potx path, a bare name in the config directory's
                      templates folder, or "default" for the installed pandoc's
                      deck. The config directory is $XDG_CONFIG_HOME/vellum when
                      set, otherwise %APPDATA%\vellum when available on Windows,
                      with ~/.config/vellum as the fallback.
  --help              Show this help

Examples:
  vellum convert --from file --to file report.md -o report.pdf
  vellum convert --from file --to file report.md -o report.rtf
  vellum convert --from file --to file deck.md -o deck.pptx
  vellum convert --from file --to file deck.md --to-format pptx --template brand.pptx
  vellum convert --from file --to clipboard report.md
  echo '# Hi' | vellum convert --from content --to clipboard
  vellum convert --from clipboard --to content
  vellum convert --from file --to content notes.docx
  vellum convert --from file --to file_reference report.md -o report.pdf
  vellum convert --from file_reference --to content
  vellum convert --from file --to confluence --space SD notes.md
  vellum convert --from file --to file note.md --to-format email -o mail.html
  vellum convert --from file --to content note.md --to-format email

Shorthand (also available):
  vellum report.md                  → --from file --to file
  vellum --to-clipboard report.md   → --from file --to clipboard
  vellum import doc.docx            → --from file --to content
  vellum import --from-clipboard    → --from clipboard --to content

RTF file output uses pandoc and preserves structural formatting such as
bold and italic. Pandoc ignores CSS.

Email (--to-format email): a mail body, for a mail API's HTML field. The
output is one <div> with every style inline: no <style> block, no
classes, no page CSS. --to file writes it to -o (default
<input>.email.html) and the plain-text alternative beside it as .txt;
--to content prints the HTML alone. Local PNG, JPEG, GIF and WebP images
become cid: references, each listed on stderr as "Inline image:" with
the file to attach under that Content-ID. Math, Mermaid, SVG and data:
images and relative links cannot go in a mail: each is replaced by
readable text and reported, with a non-zero exit.

PowerPoint (pptx): headings at the slide level become slides, headings
above it section slides, a YAML title block the title slide; lists,
tables, images, code, math, Mermaid and ::: notes carry through.
Requires pandoc on PATH.

Disallowed: --to content|clipboard with --to-format pdf or pptx.
clipboard and file_reference require macOS or Windows.
`)
}

func runImport(args []string) error {
	// Thin alias → convert --from file|clipboard --to content|file.
	var (
		showHelp      bool
		fromClipboard bool
		output        string
		format        string
		positional    []string
	)

	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--help" || a == "-help":
			showHelp = true
		case a == "--from-clipboard" || a == "-from-clipboard":
			fromClipboard = true
		case a == "-o" || a == "--output":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			output = args[i]
		case strings.HasPrefix(a, "-o="):
			output = a[len("-o="):]
		case strings.HasPrefix(a, "--output="):
			output = a[len("--output="):]
		case a == "--from":
			if i+1 >= len(args) {
				return fmt.Errorf("%s requires an argument", a)
			}
			i++
			format = args[i]
		case strings.HasPrefix(a, "--from="):
			format = a[len("--from="):]
		case strings.HasPrefix(a, "-"):
			return fmt.Errorf("unknown flag for import: %s", a)
		default:
			positional = append(positional, a)
		}
	}

	if showHelp {
		printImportUsage()
		return nil
	}

	if fromClipboard && len(positional) > 0 {
		return fmt.Errorf("import: --from-clipboard and a file path are mutually exclusive")
	}
	if !fromClipboard && len(positional) == 0 {
		printImportUsage()
		return fmt.Errorf("import: no input specified (provide a file path or --from-clipboard)")
	}
	if !fromClipboard && len(positional) > 1 {
		return fmt.Errorf("import: only one input file at a time")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	req := &convert.Request{Style: cfg.Style, Backend: cfg.Backend}
	if fromClipboard {
		req.From = convert.Endpoint{Media: convert.MediaClipboard, Format: format}
	} else {
		req.From = convert.Endpoint{Media: convert.MediaFile, Path: positional[0], Format: format}
	}
	if output == "" {
		req.To = convert.Endpoint{Media: convert.MediaContent, Format: convert.FormatMarkdown}
	} else {
		req.To = convert.Endpoint{Media: convert.MediaFile, Path: output, Format: convert.FormatMarkdown}
	}
	res, err := convert.Run(context.Background(), req)
	if printErr := printRunResult(res); printErr != nil && err == nil {
		return printErr
	}
	return err
}

func printImportUsage() {
	fmt.Print(`Usage: vellum import [options] <file>
       vellum import --from-clipboard [options]

Alias for: vellum convert --from file|clipboard --to content|file
(with --to-format markdown). Prefer 'vellum convert' for new scripts.

Read a rich-text file (or the system clipboard's rich-text content) and
write GitHub-Flavoured Markdown to stdout (or to -o).

Options:
  --help              Show this help
  --from-clipboard    Read the system clipboard's rich-text content
                      (RTF preferred, HTML fallback). macOS and Windows.
  --from <fmt>        Input format override (e.g., rtf, docx, html, odt,
                      epub, latex). Defaults to pandoc's auto-detection
                      based on file extension.
  -o <path>           Write Markdown to <path> instead of stdout.

Examples:
  vellum import doc.rtf
  vellum import doc.docx -o doc.md
  vellum import --from-clipboard > snippet.md
  vellum import --from-clipboard -o snippet.md

Requires pandoc on PATH (https://pandoc.org/).
`)
}

func printUsage() {
	fmt.Print(osText(`Usage: vellum [options] <input.md...>
       vellum convert --from <media> --to <media> [path|-]
       vellum publish [--space KEY] <file.md>
       vellum --mcp
       vellum import [options] <file>
       vellum view [options] <file.md>
       vellum serve-view [--addr host:port]
       vellum install-viewer | uninstall-viewer       (macOS)
       vellum install-service | uninstall-service     (Windows)

Document preparation — media-orthogonal conversion (file, content,
clipboard, file_reference), Markdown viewing, and MCP server.

Options:
  --help              Show this help message
  --help-agent        Show this help plus the embedded agent guide
  --version           Print version number
  --mcp               Run as an MCP server on stdio (fallback; prefer
                      {{servicepkg}} + HTTP at /mcp)
  --to-clipboard      Sugar: file|stdin → clipboard (macOS, Windows)
  --open              Alias for 'view': open via localhost view server
  -o <path>           Output path (single input file only); a .pptx
                      extension writes a PowerPoint deck instead of PDF
  --backend <name>    Renderer backend: "weasyprint" (default) or "prince"
  --template <t>      PowerPoint reference deck for .pptx output

Subcommands:
  convert             Media-orthogonal conversion (--from / --to). See
                      "vellum convert --help".
  publish             Publish a Markdown file to a Confluence page. See
                      "vellum publish --help". The API token is read from
                      the OS keychain.
  import              Alias: rich-text → Markdown. See "vellum import --help".
  view                Open Markdown via the localhost view server
                      (HTML default; --pdf for PDF). See "vellum view --help".
  serve-view          Run the localhost daemon: Markdown view + HTTP MCP
                      at /mcp ({{servicepkg}})
  install-viewer      macOS: install Vellum Viewer.app as the default .md
                      handler
  uninstall-viewer    macOS: remove Vellum Viewer.app
  install-service     Windows: run serve-view at logon (per-user
                      Scheduled Task); macOS uses brew services
  uninstall-service   Windows: remove that Scheduled Task

Examples:
  vellum report.md                       # produces report.pdf
  vellum deck.md -o deck.pptx            # PowerPoint deck via pandoc
  vellum convert --from file --to clipboard report.md
  echo '# Hi' | vellum convert --from content --to clipboard
  vellum convert --from clipboard --to content
  vellum import doc.docx                 # → Markdown on stdout
  vellum view notes.md                   # rendered HTML in browser
  vellum serve-view                      # localhost view + MCP daemon

Renderer (default WeasyPrint, optional Prince) must be on PATH for PDF
output. pandoc must be on PATH for rich-text import and pptx output.
`))
}

func runCLI(args []string, output, backendFlag, templateFlag string) error {
	if len(args) == 0 {
		printUsage()
		return fmt.Errorf("no input files specified")
	}

	if output != "" && len(args) > 1 {
		return fmt.Errorf("-o flag is only allowed with a single input file")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	backendName := effectiveBackend(backendFlag, cfg.Backend)

	req := &convert.Request{
		Style:    cfg.Style,
		Backend:  backendName,
		Template: effectiveTemplate(templateFlag, cfg.Template),
	}
	if len(args) == 1 {
		req.From = convert.Endpoint{Media: convert.MediaFile, Path: args[0]}
		// With -o, the output extension decides the format (.pptx is a
		// deck, .html a page); PDF stays the default when the extension
		// is unknown or absent. Forcing pdf here used to write a PDF
		// under whatever name the user gave.
		req.To = convert.Endpoint{Media: convert.MediaFile, Path: output}
		if output == "" || convert.FormatForPath(output) == "" {
			req.To.Format = convert.FormatPDF
		}
	} else {
		req.From = convert.Endpoint{Media: convert.MediaFile, Paths: args}
		req.To = convert.Endpoint{Media: convert.MediaFile, Format: convert.FormatPDF}
	}
	res, err := convert.Run(context.Background(), req)
	if printErr := printRunResult(res); printErr != nil && err == nil {
		return printErr
	}
	return err
}

func runMCP() error {
	// No startup dependency gate: every convert call goes through
	// convert.Run, which checks the binaries that call needs before any
	// converter runs (🎯T30.5). A server that refused to start without
	// mmdc or WeasyPrint also refused DOCX → Markdown, which needs neither.
	// The backend for each call comes from the tool input or the config
	// file, as before; --backend only ever fed the old startup check.
	return vellummcp.Serve(context.Background(), version)
}

// osText fills per-OS placeholders in help text.
func osText(s string) string {
	return strings.NewReplacer(
		"{{service}}", hint.StartViewer(),
		"{{servicepkg}}", hint.Pick("brew services", "install-service"),
		"{{pdfviewer}}", hint.Pick("Preview", "the default PDF viewer"),
		"{{cachedir}}", hint.Pick("…/Caches/vellum/view on macOS", `%LOCALAPPDATA%\vellum\view on Windows`),
		"{{filemanager}}", hint.FileManager(),
		"{{click}}", hint.Pick("Cmd-click", "Ctrl-click"),
	).Replace(s)
}

func runInstallService(args []string) error {
	opts := &viewer.ServiceOptions{}
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--help", "-help":
			printInstallServiceUsage()
			return nil
		case "--no-start":
			opts.NoStart = true
		case "--addr":
			if i+1 >= len(args) {
				return fmt.Errorf("--addr needs a value")
			}
			i++
			opts.Addr = args[i]
		default:
			return fmt.Errorf("unknown argument for install-service: %s", a)
		}
	}
	cmdline, err := viewer.InstallService(opts)
	if err != nil {
		return err
	}
	fmt.Printf("Registered Scheduled Task %q (runs at logon):\n  %s\n", viewer.ServiceTaskName, cmdline)
	if !opts.NoStart {
		fmt.Println("Started. View server: " + viewer.DefaultViewOrigin())
	}
	fmt.Println("Re-run after moving or upgrading vellum.exe to a new path.")
	return nil
}

func runUninstallService(args []string) error {
	for _, a := range args {
		if a == "--help" || a == "-help" {
			printInstallServiceUsage()
			return nil
		}
		return fmt.Errorf("uninstall-service takes no arguments")
	}
	if err := viewer.UninstallService(); err != nil {
		return err
	}
	fmt.Printf("Removed Scheduled Task %q and stopped the view server it ran.\n", viewer.ServiceTaskName)
	return nil
}

func printInstallServiceUsage() {
	fmt.Print(`Usage: vellum install-service [--addr host:port] [--no-start]
       vellum uninstall-service

Windows: register a per-user Scheduled Task that runs 'vellum
serve-view' at logon (least privilege, in your desktop session so the
clipboard works, no time limit, restart on failure, no console
window), and start it now unless --no-start. Re-running replaces it.
This is the Windows counterpart of 'brew services start vellum'.

On macOS use: brew services start vellum
`)
}
