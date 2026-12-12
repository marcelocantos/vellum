// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/marcelocantos/vellum/embed"
	"github.com/marcelocantos/vellum/internal/fileurl"
	"github.com/marcelocantos/vellum/internal/testdeps"
)

const mathDoc = "# Math\n\nInline $E = mc^2$ and display:\n\n$$\\int_0^\\infty e^{-x^2}\\,dx = \\frac{\\sqrt{\\pi}}{2}$$\n"

var cssURLRe = regexp.MustCompile(`url\(([^)]*)\)`)

// networkFetchRe matches the attributes and CSS references a browser or
// PDF engine would fetch over the network: stylesheet and script links,
// src attributes and url() values with an http(s) scheme. An xmlns on
// KaTeX's inline SVG is an identifier, not a fetch, so a bare "://"
// is not evidence.
var networkFetchRe = regexp.MustCompile(`(?i)(<link[^>]+href|<script[^>]+src|\bsrc)=["']https?://|url\(["']?https?://`)

// The vendored stylesheet must resolve entirely inside the embedded tree:
// every url() is a woff2 font that ships with it, and nothing points at
// a host. This is what makes "no network" a property of the bytes rather
// than of whichever machine rendered the document.
func TestKaTeXAssetsSelfContained(t *testing.T) {
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(embed.KaTeXVersion) {
		t.Fatalf("embed.KaTeXVersion %q is not a release version", embed.KaTeXVersion)
	}
	tree := embed.KaTeX()
	css, err := fs.ReadFile(tree, embed.KaTeXCSSName)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(css, []byte("://")) {
		t.Fatalf("%s references a host", embed.KaTeXCSSName)
	}
	refs := cssURLRe.FindAllSubmatch(css, -1)
	if len(refs) == 0 {
		t.Fatalf("%s has no url() references; did vendoring strip the fonts?", embed.KaTeXCSSName)
	}
	seen := map[string]bool{}
	for _, m := range refs {
		ref := string(m[1])
		if !strings.HasPrefix(ref, embed.KaTeXFontsDir+"/") || !strings.HasSuffix(ref, ".woff2") {
			t.Errorf("stylesheet references %q; only %s/*.woff2 ships", ref, embed.KaTeXFontsDir)
			continue
		}
		if _, err := fs.Stat(tree, ref); err != nil {
			t.Errorf("stylesheet references %q, which is not embedded", ref)
		}
		seen[ref] = true
	}
	fonts, err := katexFontRefs()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fonts {
		if !seen[f] {
			t.Errorf("embedded font %q is not referenced by the stylesheet", f)
		}
	}
}

// The stylesheet must match the KaTeX that renders the HTML, or class
// names and metrics drift apart. Re-run scripts/vendor-katex.sh when
// this fails after an npm upgrade.
func TestKaTeXVersionMatchesRenderer(t *testing.T) {
	testdeps.Need(t, "node")
	cmd := exec.Command("node", "-e", katexResolveScript+`process.stdout.write(String(katex.version));`)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("resolving katex via node: %v: %s", err, stderr.String())
	}
	if got := strings.TrimSpace(string(out)); got != embed.KaTeXVersion {
		t.Fatalf("renderer is katex %s but embed/katex is %s; run scripts/vendor-katex.sh", got, embed.KaTeXVersion)
	}
}

// A damaged cache generation needs a complete replacement. Leave its
// path available to readers that already hold links into that generation.
func TestMaterialiseKaTeX_RewritesStaleSameVersionStylesheet(t *testing.T) {
	base := t.TempDir()
	dir, err := materialiseKaTeXIn(base)
	if err != nil {
		t.Fatal(err)
	}
	cssPath := filepath.Join(dir, embed.KaTeXCSSName)
	if err := os.WriteFile(cssPath, []byte("STALE-NOT-THE-EMBED"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, embed.KaTeXFontsDir)); err != nil {
		t.Fatal(err)
	}
	rewritten, err := materialiseKaTeXIn(base)
	if err != nil {
		t.Fatal(err)
	}
	if rewritten == dir {
		t.Fatal("replacement reused the damaged generation's directory")
	}
	if stale, err := os.ReadFile(cssPath); err != nil || string(stale) != "STALE-NOT-THE-EMBED" {
		t.Fatalf("replacement altered the previous generation: %q, %v", stale, err)
	}
	onDisk, err := os.ReadFile(filepath.Join(rewritten, embed.KaTeXCSSName))
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := fs.ReadFile(embed.KaTeX(), embed.KaTeXCSSName)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(onDisk, embedded) {
		t.Fatal("stale same-version stylesheet was reused")
	}
	fonts, err := katexFontRefs()
	if err != nil {
		t.Fatal(err)
	}
	if len(fonts) == 0 {
		t.Fatal("embedded KaTeX tree has no fonts")
	}
	if _, err := os.Stat(filepath.Join(rewritten, filepath.FromSlash(fonts[0]))); err != nil {
		t.Fatalf("rewrite left %s missing: %v", fonts[0], err)
	}
}

func TestMaterialiseKaTeX_ConcurrentProcesses(t *testing.T) {
	const childCache = "VELLUM_TEST_KATEX_CHILD_CACHE"
	if base := os.Getenv(childCache); base != "" {
		dir, err := materialiseKaTeXIn(base)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Println(dir)
		return
	}
	base := t.TempDir()
	versionDir := filepath.Join(base, "vellum", "katex", embed.KaTeXVersion)
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// An old binary would return this directory without inspecting the bytes.
	if err := os.WriteFile(filepath.Join(versionDir, embed.KaTeXCSSName), []byte("old embed"), 0o644); err != nil {
		t.Fatal(err)
	}
	testBinary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	type result struct {
		output []byte
		err    error
	}
	results := make(chan result, 2)
	for range cap(results) {
		go func() {
			cmd := exec.CommandContext(ctx, testBinary, "-test.run=^TestMaterialiseKaTeX_ConcurrentProcesses$")
			cmd.Env = append(os.Environ(), childCache+"="+base)
			output, err := cmd.CombinedOutput()
			results <- result{output, err}
		}()
	}
	paths := make([]string, 0, cap(results))
	for range cap(results) {
		r := <-results
		if r.err != nil {
			t.Fatalf("cache worker failed: %v\n%s", r.err, r.output)
		}
		firstLine, _, _ := strings.Cut(string(r.output), "\n")
		paths = append(paths, strings.TrimSpace(firstLine))
	}
	if paths[0] != paths[1] || filepath.Dir(paths[0]) != versionDir {
		t.Fatalf("workers should share a fresh tree under %s, got %q", versionDir, paths)
	}
	entries, err := os.ReadDir(versionDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("want the legacy stylesheet and one published tree, got %v", entries)
	}
	embedded, err := fs.ReadFile(embed.KaTeX(), embed.KaTeXCSSName)
	if err != nil {
		t.Fatal(err)
	}
	if css, err := os.ReadFile(filepath.Join(paths[0], embed.KaTeXCSSName)); err != nil || !bytes.Equal(css, embedded) {
		t.Fatalf("published stylesheet does not match the embed: %v", err)
	}
	for _, m := range cssURLRe.FindAllSubmatch(embedded, -1) {
		if _, err := os.Stat(filepath.Join(paths[0], string(m[1]))); err != nil {
			t.Errorf("published font %s: %v", m[1], err)
		}
	}
}

func TestMaterialiseKaTeX_RefusesLinkedCache(t *testing.T) {
	base := t.TempDir()
	outside := t.TempDir()
	marker := filepath.Join(outside, "keep")
	if err := os.WriteFile(marker, []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	vellum := filepath.Join(base, "vellum")
	if err := os.Mkdir(vellum, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(vellum, "katex")); err != nil {
		t.Fatal(err)
	}
	if _, err := materialiseKaTeXIn(base); err == nil {
		t.Error("materialised assets through a linked cache directory")
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 1 || entries[0].Name() != filepath.Base(marker) {
		t.Fatalf("changed files outside the cache: %v, %v", entries, err)
	}
}

// A math document links vellum's own copy of the stylesheet, laid out
// under the user cache directory, and nothing on the network.
func TestRender_MathLinksLocalKaTeXCSS(t *testing.T) {
	testdeps.Need(t, "node")
	html, _, err := Render(context.Background(), []byte(mathDoc), nil)
	if err != nil {
		t.Fatal(err)
	}
	if m := networkFetchRe.FindString(html); m != "" {
		t.Fatalf("math HTML fetches %q from the network:\n%s", m, html)
	}
	m := regexp.MustCompile(`<link rel="stylesheet" href="(file://[^"]+)">`).FindStringSubmatch(html)
	if m == nil {
		t.Fatalf("math HTML does not link a file:// KaTeX stylesheet:\n%s", html)
	}
	linked, ok := fileurl.ToPath(m[1])
	if !ok {
		t.Fatalf("not a file URL: %q", m[1])
	}
	if filepath.Base(linked) != embed.KaTeXCSSName {
		t.Fatalf("linked %q, want %s", linked, embed.KaTeXCSSName)
	}
	if !strings.Contains(linked, string(filepath.Separator)+embed.KaTeXVersion+string(filepath.Separator)) {
		t.Fatalf("linked %q is not under the %s version directory", linked, embed.KaTeXVersion)
	}
	onDisk, err := os.ReadFile(linked)
	if err != nil {
		t.Fatalf("linked stylesheet is not on disk: %v", err)
	}
	embedded, _ := fs.ReadFile(embed.KaTeX(), embed.KaTeXCSSName)
	if !bytes.Equal(onDisk, embedded) {
		t.Fatal("stylesheet on disk differs from the embedded one")
	}
	for _, m := range cssURLRe.FindAllSubmatch(onDisk, -1) {
		font := filepath.Join(filepath.Dir(linked), string(m[1]))
		if _, err := os.Stat(font); err != nil {
			t.Errorf("font %s is not beside the stylesheet: %v", m[1], err)
		}
	}
}

// A sink that serves the assets itself (the view server) links its own
// route instead, and then no cache directory is involved.
func TestRender_MathHonoursKaTeXCSSHref(t *testing.T) {
	testdeps.Need(t, "node")
	html, _, err := Render(context.Background(), []byte(mathDoc), &Options{KaTeXCSSHref: "/_vellum/katex/katex.min.css"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, `<link rel="stylesheet" href="/_vellum/katex/katex.min.css">`) {
		t.Fatalf("math HTML does not link the given href:\n%s", html)
	}
	if strings.Contains(html, "file://") || networkFetchRe.MatchString(html) {
		t.Fatalf("math HTML links something besides the given href:\n%s", html)
	}
}

// With every outbound HTTP route pointed at a closed port, the PDF still
// embeds KaTeX's fonts, which can only have come from vellum's own copy.
func TestConvert_MathPDFOffline(t *testing.T) {
	testdeps.Need(t, "node", "pdffonts")
	for _, v := range []string{"http_proxy", "https_proxy", "HTTP_PROXY", "HTTPS_PROXY"} {
		t.Setenv(v, "http://127.0.0.1:9")
	}
	t.Setenv("no_proxy", "")
	t.Setenv("NO_PROXY", "")
	for _, backend := range backends(t) {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			in := filepath.Join(dir, "math.md")
			out := filepath.Join(dir, "math.pdf")
			if err := os.WriteFile(in, []byte(mathDoc), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := Convert(context.Background(), in, out, &Options{Backend: backend}); err != nil {
				t.Fatalf("Convert: %v", err)
			}
			fonts, err := exec.Command("pdffonts", out).CombinedOutput()
			if err != nil {
				t.Fatalf("pdffonts: %v: %s", err, fonts)
			}
			if !strings.Contains(string(fonts), "KaTeX_Main") || !strings.Contains(string(fonts), "KaTeX_Math") {
				t.Fatalf("PDF lacks KaTeX fonts, so its stylesheet was not applied:\n%s", fonts)
			}
		})
	}
}
