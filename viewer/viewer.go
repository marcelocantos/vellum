// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// Package viewer renders Markdown via a localhost view server (HTML) or a
// cache file (PDF) and opens the result. It also installs/uninstalls a macOS
// app bundle that registers vellum as the default handler for .md files.
package viewer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/marcelocantos/vellum/convert"
	"github.com/marcelocantos/vellum/internal/exttool"
)

// Format selects the rendered form for View.
type Format int

const (
	// FormatHTML is the fast default: full HTML opened in the browser.
	FormatHTML Format = iota
	// FormatPDF is the high-fidelity option: PDF via WeasyPrint/Prince.
	FormatPDF
)

// Cache health defaults. Pruned on every View after the current entry is
// ready: drop entries older than CacheMaxAge, then if total size still
// exceeds CacheMaxBytes drop oldest-by-mtime until under the cap. The
// entry about to be opened is never deleted.
const (
	CacheMaxBytes int64 = 50 * 1024 * 1024 // 50 MiB
	CacheMaxAge         = 7 * 24 * time.Hour

	// cacheTempCutoff is the age past which pruneCache deletes a ".tmp".
	// Younger temps are still being written (Markdown render, fragment
	// cache, PDF render). An hour is the longest plausible conversion
	// (WeasyPrint or Prince over a large document, diagrams included),
	// so a temp older than that is a crashed write. Tests pin the
	// duration; it is not a viewer setting.
	cacheTempCutoff = time.Hour
)

// ViewOptions configures a single View call.
type ViewOptions struct {
	// Format is the rendered form (HTML default, PDF optional).
	Format Format
	// Style and Backend are forwarded to convert for PDF mode; Style also
	// applies to HTML rendering on the view server.
	Style   *convert.Style
	Backend string
	// Open, when non-nil, opens the rendered path or view URL. Defaults to
	// OS open. Tests inject a no-op or recorder.
	Open func(path string) error
	// Convert, when non-nil, replaces convert.Convert for a PDF cache
	// miss (tests). It receives a temp in the cache directory; View
	// renames that onto the cache file after it returns. CheckDeps is
	// skipped.
	Convert func(ctx context.Context, inputPath, outputPath string) error
	// CacheDir overrides the default cache root (for tests).
	CacheDir string
	// MaxBytes overrides CacheMaxBytes (for tests). Zero means default;
	// negative disables the size cap.
	MaxBytes int64
	// MaxAge overrides CacheMaxAge (for tests). Zero means default;
	// negative disables age expiry.
	MaxAge time.Duration
	// Now, when non-nil, supplies the clock for age checks (tests).
	Now func() time.Time
	// ViewBaseURL is the view-server origin (e.g. http://127.0.0.1:18742).
	// Empty uses DefaultViewOrigin. Tests point this at an httptest.
	ViewBaseURL string
	// SkipEnsureServer, when true, does not auto-start serve-view (tests
	// that already run a Server, or callers that require brew services).
	SkipEnsureServer bool
}

// View opens inputPath in the OS viewer. HTML mode opens a localhost view
// server URL (one GET = one convert; in-page .md links stay on-origin). PDF
// mode still renders to a path-keyed cache file and opens that file.
//
// HTML conversion happens on the server when the browser loads (or reloads)
// the URL; View itself does not crawl the Markdown link graph. The server
// re-converts when the source stamp/mtime changes.
func View(ctx context.Context, inputPath string, opts *ViewOptions) (opened string, err error) {
	if opts == nil {
		opts = &ViewOptions{}
	}
	absInput, err := filepath.Abs(inputPath)
	if err != nil {
		return "", fmt.Errorf("resolving input path: %w", err)
	}
	info, err := os.Stat(absInput)
	if err != nil {
		return "", fmt.Errorf("stat input: %w", err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("input is a directory: %s", absInput)
	}

	if opts.Format != FormatPDF {
		return viewHTML(absInput, opts)
	}
	return viewPDF(ctx, absInput, info, opts)
}

func viewHTML(absInput string, opts *ViewOptions) (string, error) {
	origin := opts.ViewBaseURL
	if origin == "" {
		origin = DefaultViewOrigin()
	}
	if !opts.SkipEnsureServer {
		if err := EnsureViewServer(origin); err != nil {
			return "", err
		}
	} else if err := ProbeViewServer(origin); err != nil {
		return "", fmt.Errorf("view server not reachable at %s: %w", origin, err)
	}
	u := ViewURL(origin, absInput)
	openFn := opts.Open
	if openFn == nil {
		openFn = openPath
	}
	if err := openFn(u); err != nil {
		return u, fmt.Errorf("opening %s: %w", u, err)
	}
	return u, nil
}

func viewPDF(ctx context.Context, absInput string, info os.FileInfo, opts *ViewOptions) (string, error) {
	cacheRoot, err := resolveCacheDir(opts.CacheDir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		return "", fmt.Errorf("creating cache dir: %w", err)
	}

	cachePath := filepath.Join(cacheRoot, cacheName(absInput, ".pdf"))
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	maxAge := effectiveMaxAge(opts.MaxAge)

	unlock := lockPDFCache(cachePath)
	hit := freshPDFCache(cachePath, info, now, maxAge)
	unlock()
	opened := cachePath
	if !hit {
		var err error
		opened, err = renderToCache(ctx, absInput, cachePath, opts)
		if err != nil {
			var se *convert.SoftError
			if !errors.As(err, &se) {
				return "", err
			}
		}
	}

	_ = pruneCache(cacheRoot, cachePath, effectiveMaxBytes(opts.MaxBytes), maxAge, now())

	openFn := opts.Open
	if openFn == nil {
		openFn = openPath
	}
	if err := openFn(opened); err != nil {
		return opened, fmt.Errorf("opening %s: %w", opened, err)
	}
	return opened, nil
}

// freshPDFCache checks and touches an entry while its publish lock is held.
func freshPDFCache(path string, info os.FileInfo, now func() time.Time, maxAge time.Duration) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() || (maxAge >= 0 && now().Sub(st.ModTime()) > maxAge) || !stampMatches(path, info) {
		return false
	}
	_ = os.Chtimes(path, now(), now())
	return true
}

func effectiveMaxBytes(override int64) int64 {
	if override == 0 {
		return CacheMaxBytes
	}
	return override
}

func effectiveMaxAge(override time.Duration) time.Duration {
	if override == 0 {
		return CacheMaxAge
	}
	return override
}

// cacheEntry is one regular file in the view cache directory.
type cacheEntry struct {
	path    string
	size    int64
	modTime time.Time
}

// pruneCache removes age-expired entries, then drops oldest-by-mtime until
// total size is within maxBytes. keepPath is never deleted. maxAge < 0
// disables age pruning; maxBytes < 0 disables the size cap.
//
// A ".tmp" younger than cacheTempCutoff is left alone, including by the
// size cap: a render may still be writing it. An older ".tmp" is removed.
func pruneCache(dir, keepPath string, maxBytes int64, maxAge time.Duration, now time.Time) error {
	entries, err := listCacheEntries(dir)
	if err != nil {
		return err
	}
	keepBase := filepath.Base(keepPath)

	// Pass 1: drop abandoned write temps and age-expired entries.
	var kept []cacheEntry
	for _, e := range entries {
		if e.path == keepPath || filepath.Base(e.path) == keepBase {
			kept = append(kept, e)
			continue
		}
		if strings.HasSuffix(e.path, ".stamp") {
			// Stamps are companions of the rendered file; drop orphans here
			// and when the HTML/PDF is deleted below.
			rendered := strings.TrimSuffix(e.path, ".stamp")
			if _, err := os.Stat(rendered); err == nil {
				kept = append(kept, e)
				continue
			}
			_ = os.Remove(e.path)
			continue
		}
		if strings.HasSuffix(e.path, ".tmp") {
			if now.Sub(e.modTime) > cacheTempCutoff {
				_ = os.Remove(e.path)
			}
			continue
		}
		if maxAge >= 0 && now.Sub(e.modTime) > maxAge {
			_ = os.Remove(e.path)
			_ = os.Remove(stampPath(e.path))
			continue
		}
		kept = append(kept, e)
	}
	entries = kept

	// Pass 2: size cap — delete oldest first until under budget.
	if maxBytes < 0 {
		return nil
	}
	var total int64
	for _, e := range entries {
		total += e.size
	}
	if total <= maxBytes {
		return nil
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].modTime.Before(entries[j].modTime)
	})
	for _, e := range entries {
		if total <= maxBytes {
			break
		}
		if e.path == keepPath || filepath.Base(e.path) == keepBase {
			continue
		}
		if err := os.Remove(e.path); err != nil {
			continue
		}
		_ = os.Remove(stampPath(e.path))
		total -= e.size
	}
	return nil
}

func listCacheEntries(dir string) ([]cacheEntry, error) {
	dents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []cacheEntry
	for _, d := range dents {
		if d.IsDir() {
			continue
		}
		info, err := d.Info()
		if err != nil {
			continue
		}
		out = append(out, cacheEntry{
			path:    filepath.Join(dir, d.Name()),
			size:    info.Size(),
			modTime: info.ModTime(),
		})
	}
	return out, nil
}

type pdfCacheLock struct {
	mu   sync.Mutex
	refs int // holders and waiters, guarded by pdfCacheLocks.Mutex
}

var pdfCacheLocks = struct {
	sync.Mutex
	byPath map[string]*pdfCacheLock
}{byPath: make(map[string]*pdfCacheLock)}

// lockPDFCache keeps a cached PDF's rename, stamp and open from racing
// another request for the same path. The registry mutex is released before
// taking the path lock, so another document can publish independently.
func lockPDFCache(path string) func() {
	pdfCacheLocks.Lock()
	entry := pdfCacheLocks.byPath[path]
	if entry == nil {
		entry = &pdfCacheLock{}
		pdfCacheLocks.byPath[path] = entry
	}
	entry.refs++
	pdfCacheLocks.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		pdfCacheLocks.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(pdfCacheLocks.byPath, path)
		}
		pdfCacheLocks.Unlock()
	}
}

// publishCache moves a finished temp onto cachePath and returns the path
// to read. Replacing a file another process holds open fails on Windows,
// and that holder can be a download or a PDF viewer for as long as the
// open lasts, so retrying the rename cannot finish this request. The
// temp, which holds the complete write, is then the path to read.
// The HTTP callers remove it once they have read or sent it. View
// leaves it for the PDF viewer it opened, and pruneCache removes it
// after cacheTempCutoff. The caller stamps
// cachePath only when this returns cachePath, so a temp left in place
// does not record the new source against the previous bytes. Any other
// rename error removes the temp.
func publishCache(tmpName, cachePath string) (string, error) {
	if err := os.Rename(tmpName, cachePath); err != nil {
		if renameDestInUse(err) {
			return tmpName, nil
		}
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("finalising cache: %w", err)
	}
	return cachePath, nil
}

func renderToCache(ctx context.Context, absInput, cachePath string, opts *ViewOptions) (string, error) {
	// PDF only — HTML is served by Server (one GET = one convert).
	// The engine writes a unique temp beside the cache file. Rename
	// publishes one complete PDF, so a reader of cachePath (an HTTP
	// download of the same document) never sees a partial render.
	cOpts := &convert.Options{Style: opts.Style, Backend: opts.Backend}
	if opts.Convert == nil {
		if err := convert.CheckDeps(opts.Backend); err != nil {
			return "", err
		}
	}
	info, err := os.Stat(absInput)
	if err != nil {
		return "", fmt.Errorf("stamp stat source: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(cachePath), filepath.Base(cachePath)+".*.tmp")
	if err != nil {
		return "", fmt.Errorf("writing cache: %w", err)
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("writing cache: %w", err)
	}
	var convErr error
	if opts.Convert != nil {
		convErr = opts.Convert(ctx, absInput, tmpName)
	} else {
		convErr = convert.Convert(ctx, absInput, tmpName, cOpts)
	}
	if convErr != nil {
		var se *convert.SoftError
		if !errors.As(convErr, &se) {
			_ = os.Remove(tmpName)
			return "", convErr
		}
	}
	unlock := lockPDFCache(cachePath)
	defer unlock()
	served, err := publishCache(tmpName, cachePath)
	if err != nil {
		return "", err
	}
	// A soft error still produced a PDF. Leave the stamp stale so the
	// next view renders again.
	if convErr != nil {
		return served, convErr
	}
	if served == cachePath {
		if err := writeStamp(cachePath, info); err != nil {
			return "", err
		}
	}
	return served, nil
}

func cacheName(absPath string, ext string) string {
	sum := sha256.Sum256([]byte(absPath))
	return hex.EncodeToString(sum[:8]) + ext
}

// stampFormat versions the cache layout. A stamp from another format
// never matches, so an entry written by an older vellum (for HTML, a whole
// page with diagrams inline rather than the deferred shell) is re-rendered
// instead of served. Bump when the cached bytes change meaning (v3: the
// KaTeX stylesheet is linked from ChromeKaTeXPrefix, not a CDN; v4: blocks
// carry convert.SourceLineAttr for the editor's scroll mapping; v5: the
// document's HTML is sanitised, so a v4 page may still hold raw script;
// v6: a PDF's Mermaid diagrams are drawn by a confined renderer and its
// engine fetches nothing (🎯T66, 🎯T68), so a v5 PDF may hold pixels of an
// image file from anywhere on disk; v7: each SVG diagram has its own id
// (convert's mermaidSVGID), and a v6 shell names fragments that were
// rendered with the shared one; v8: a document's inline SVG is kept, and
// a v7 page has it removed; v9: image fit hints survive sanitisation and
// the document's inline SVG has no viewer-owned markers).
const stampFormat = "v9"

func stampPath(cachePath string) string {
	return cachePath + ".stamp"
}

// writeStamp records the source info a cache entry was made from. info
// must be taken before the source was read, so a write during the render
// leaves a stale stamp (a re-render), never a fresh stamp on old bytes.
func writeStamp(cachePath string, info os.FileInfo) error {
	body := strconv.FormatInt(info.ModTime().UnixNano(), 10) + " " + strconv.FormatInt(info.Size(), 10) + " " + stampFormat + "\n"
	if err := os.WriteFile(stampPath(cachePath), []byte(body), 0o644); err != nil {
		return fmt.Errorf("writing cache stamp: %w", err)
	}
	return nil
}

func stampMatches(cachePath string, source os.FileInfo) bool {
	data, err := os.ReadFile(stampPath(cachePath))
	if err != nil {
		return false
	}
	fields := strings.Fields(string(data))
	if len(fields) != 3 || fields[2] != stampFormat {
		return false
	}
	mtime, err1 := strconv.ParseInt(fields[0], 10, 64)
	size, err2 := strconv.ParseInt(fields[1], 10, 64)
	if err1 != nil || err2 != nil {
		return false
	}
	return mtime == source.ModTime().UnixNano() && size == source.Size()
}

func resolveCacheDir(override string) (string, error) {
	if override != "" {
		return override, nil
	}
	base, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("resolving user cache dir: %w", err)
	}
	return filepath.Join(base, "vellum", "view"), nil
}

func openPath(path string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", path)
	case "linux":
		cmd = exec.Command("xdg-open", path)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", "", path)
	default:
		return fmt.Errorf("viewer: open not supported on %s", runtime.GOOS)
	}
	out, err := exttool.Open(cmd, commandLimit)
	if err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// commandLimit is how long a system command that only hands something on
// (open, a server launch, sips) may take before it is called stuck.
const commandLimit = 30 * time.Second
