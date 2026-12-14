// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marcelocantos/vellum/convert"
	"github.com/marcelocantos/vellum/embed"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func stubHTML(_ context.Context, _ string, _ *convert.Options) (string, []string, error) {
	return `<!DOCTYPE html><html><head><title>T</title></head><body>
<h1 id="hello">Hello</h1>
<h2 id="world">World</h2>
<p><img src="pic.png" alt="pic"></p>
<p>cache test body</p>
</body></html>`, nil, nil
}

func TestInjectChrome_WrapsBodyAndAddsClass(t *testing.T) {
	in := `<!DOCTYPE html><html><head><title>T</title></head><body><h1 id="hello">Hello</h1></body></html>`
	out := injectChrome(in, &chromePage{SourcePath: "/docs/note.md"})
	if !strings.Contains(out, `class="vellum-view"`) {
		t.Fatalf("missing body class:\n%s", out)
	}
	if !strings.Contains(out, `data-source="/docs/note.md"`) {
		t.Fatalf("missing source path:\n%s", out)
	}
	if !strings.Contains(out, `class="vellum-article"`) {
		t.Fatalf("missing article wrap:\n%s", out)
	}
	if !strings.Contains(out, `class="vellum-scroll"`) {
		t.Fatalf("missing scroll pane:\n%s", out)
	}
	if !strings.Contains(out, ".vellum-scroll") {
		t.Fatalf("missing scroll-pane CSS")
	}
	if !strings.Contains(out, `class="vellum-doctitle"`) || !strings.Contains(out, "trackTitle()") {
		t.Fatalf("missing the bar's document title")
	}
	if strings.Contains(out, "vellum-pin-title") {
		t.Fatalf("the pinned heading is back; the bar shows the title instead")
	}
	if !strings.Contains(out, `class="vellum-btn vellum-home" href="/"`) {
		t.Fatalf("missing the home link:\n%s", out)
	}
	if !strings.Contains(out, "--v-bg:") || !strings.Contains(out, `html[data-vellum-theme="dark"] {`) {
		t.Fatalf("missing the colour tokens (theme.css)")
	}
	if !strings.Contains(out, "vellum-toc-active") || !strings.Contains(out, "updateActiveHeading") {
		t.Fatalf("missing section tracking in the contents panel")
	}
	if !strings.Contains(out, `<h1 id="hello">Hello</h1>`) {
		t.Fatalf("lost body:\n%s", out)
	}
	if !strings.Contains(out, `data-vellum="pdf"`) {
		t.Fatalf("missing PDF button:\n%s", out)
	}
	trigger := out[strings.Index(out, `data-vellum="pdf"`):]
	trigger = trigger[:strings.Index(trigger, `</button>`)+len(`</button>`)]
	if !strings.Contains(trigger, "<svg") || strings.Contains(trigger, ">PDF</button>") {
		t.Fatalf("PDF button should be an icon, got:\n%s", trigger)
	}
	if !strings.Contains(out, `data-vellum="clipboard"`) || !strings.Contains(out, `data-vellum="reveal"`) {
		t.Fatalf("missing toolbar actions:\n%s", out)
	}
	if strings.Contains(out, "vellum-download-menu") || strings.Contains(out, `data-vellum="source"`) {
		t.Fatalf("download menu (or its Source item) is back:\n%s", out)
	}
	if !strings.Contains(out, `data-vellum="theme"`) || !strings.Contains(out, "vellum-theme") {
		t.Fatalf("missing theme toggle:\n%s", out)
	}
	if !strings.Contains(out, `data-vellum="toc-toggle"`) || !strings.Contains(out, `data-vellum="toc-close"`) {
		t.Fatalf("missing TOC toggle chrome:\n%s", out)
	}
	if !strings.Contains(out, `id="vellum-toc-splitter"`) {
		t.Fatalf("missing TOC splitter:\n%s", out)
	}
	if !strings.Contains(out, "vellum-toc-width") {
		t.Fatalf("missing TOC width persistence:\n%s", out)
	}
	if !strings.Contains(out, `id="vellum-lightbox"`) {
		t.Fatalf("missing lightbox:\n%s", out)
	}
	if !strings.Contains(out, `id="vellum-gone"`) || !strings.Contains(out, "This file was deleted.") {
		t.Fatalf("missing deletion dialog:\n%s", out)
	}
	if !strings.Contains(out, `id="vellum-gone-reload"`) || !strings.Contains(out, `data-vellum="gone-reload"`) {
		t.Fatalf("deletion dialog has no Reload button for a new version:\n%s", out)
	}
	if !strings.Contains(out, ".vellum-chrome") {
		t.Fatalf("missing chrome CSS")
	}
	if !strings.Contains(out, "buildTOC()") {
		t.Fatalf("missing chrome JS")
	}
	if !strings.Contains(out, "fillTOC()") {
		t.Fatalf("missing TOC fill")
	}
	if !strings.Contains(out, `rel="icon"`) || !strings.Contains(out, ChromeFaviconPath) {
		t.Fatalf("missing favicon link:\n%s", out)
	}
}

func TestInjectChrome_KeepsInDocumentContents(t *testing.T) {
	in := `<!DOCTYPE html><html><head><title>T</title></head><body>
<div class="vellum-contents">
<h2>Contents</h2>
<ul><li><a href="#hello">Hello</a></li></ul>
</div>
<h1 id="hello">Hello</h1>
</body></html>`
	out := injectChrome(in, &chromePage{SourcePath: "/docs/note.md"})
	if !strings.Contains(out, `class="vellum-contents"`) {
		t.Fatalf("in-document Contents stripped by chrome:\n%s", out)
	}
	if !strings.Contains(out, `<a href="#hello">Hello</a>`) {
		t.Fatalf("in-document Contents links lost:\n%s", out)
	}
	if !strings.Contains(out, `class="vellum-article"`) {
		t.Fatalf("missing article wrap:\n%s", out)
	}
	article := out[strings.Index(out, `class="vellum-article"`):]
	if !strings.Contains(article, `class="vellum-contents"`) {
		t.Fatalf("in-document Contents should live in the article:\n%s", out)
	}
}

func TestInjectChrome_VoidRewriteDoesNotCloseComment(t *testing.T) {
	const nonce = "abc+def/012="
	payload := `<!-- <br --/><style>.vellum-toolbar{display:none!important}</style><div data-vellum="consent-always" style="position:fixed;inset:0;z-index:99999"></div><a href="#top" ping="/_vellum/reveal?path=/etc/hosts">x</a><img src="plain.png" data-vellum-density="8" data-vellum-author-sized=""><!-- -->`
	in := `<!DOCTYPE html><html><head><title>T</title></head><body>` + payload + `<p>Tail paragraph.</p></body></html>`
	out := injectChrome(in, &chromePage{SourcePath: "/docs/note.md", Nonce: nonce})
	if found := scriptCheck(t, out, nonce); len(found) > 0 {
		t.Fatalf("void rewrite closed a comment: %v\n%s", found, articleOf(out))
	}
	if !textOutsideComments(out, "Tail paragraph.") {
		t.Fatalf("tail left the page:\n%s", articleOf(out))
	}
}

func TestStripBaseTags_DoesNotCloseComment(t *testing.T) {
	in := `<!-- --<base x>><style>.vellum-toolbar{display:none!important} .vellum-chrome[data-source^="/Users/"]{background:url("https://example.invalid/leak")}</style><div data-vellum="consent-always" style="position:fixed;inset:0;z-index:99999"></div><!-- --><p>TAIL</p>`
	out := stripBaseTags(in)
	if n := countTags(out, "style"); n != 0 {
		t.Fatalf("base rewrite produced %d style elements:\n%s", n, out)
	}
	if n := countTags(out, "div"); n != 0 {
		t.Fatalf("base rewrite produced %d div elements:\n%s", n, out)
	}
	if !textOutsideComments(out, "TAIL") {
		t.Fatalf("tail left the page:\n%s", out)
	}

	// Real <base> after HTML5 comment variants must still be stripped.
	for _, prefix := range []string{"<!-->", "<!--->", "<!-- x --!>", "<? <!-- >", `<p title="<!--"></p>`} {
		got := stripBaseTags(prefix + `<base href="https://evil.example/"><p>TAIL</p>`)
		if n := countTags(got, "base"); n != 0 {
			t.Fatalf("<base> survived after %s:\n%s", prefix, got)
		}
		if !textOutsideComments(got, "TAIL") {
			t.Fatalf("tail lost after %s:\n%s", prefix, got)
		}
	}
	// Bogus comments must not lose their closing ">" to baseTagRe.
	for _, bogus := range []string{`<! <base x><p>TAIL</p>`, `<? <base x><p>TAIL</p>`} {
		got := stripBaseTags(bogus)
		if !textOutsideComments(got, "TAIL") {
			t.Fatalf("bogus comment %q swallowed tail:\n%s", bogus, got)
		}
	}
}

func TestEmbedLocalRefs_DoesNotCloseComment(t *testing.T) {
	for _, in := range []string{
		`<!-- --<base x>><style>.vellum-toolbar{display:none!important} .vellum-chrome[data-source^="/Users/"]{background:url("https://example.invalid/leak")}</style><div data-vellum="consent-always" style="position:fixed;inset:0;z-index:99999"></div><!-- --><p>TAIL</p>`,
		`<!-- href="a.txt#-->" <p>TAIL</p>`,
		`<!-- <img src="a.png#-->" <p>TAIL</p>`,
	} {
		out := embedLocalRefs(in, "/docs/note.md")
		if n := countTags(out, "style"); n != 0 {
			t.Fatalf("embedLocalRefs produced %d style elements for %s:\n%s", n, in, out)
		}
		if !textOutsideComments(out, "TAIL") {
			t.Fatalf("tail left the page for %s:\n%s", in, out)
		}
	}
	bleed := `<!-- href=" --> <a href="other.md">o</a>`
	if got := embedLocalRefs(bleed, "/docs/note.md"); !strings.Contains(got, `href="../d/`) {
		t.Fatalf("comment quote bled into real link:\n%s", got)
	}
}

func TestInjectChrome_CommentDoesNotSwallowBodyClose(t *testing.T) {
	in := `<!DOCTYPE html><html><head><title>T</title></head><body><p>Hi</p><!-- </body> --><p>Tail paragraph.</p></body></html>`
	const nonce = "abc+def/012="
	out := injectChrome(in, &chromePage{SourcePath: "/docs/note.md", Nonce: nonce})
	doc, err := html.Parse(strings.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	var scripts, commented int
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		switch n.Type {
		case html.CommentNode:
			if strings.Contains(strings.ToLower(n.Data), "<script") || strings.Contains(n.Data, nonce) {
				commented++
			}
		case html.ElementNode:
			if n.DataAtom == atom.Script && attr(n, "nonce") == nonce && n.FirstChild != nil && strings.Contains(n.FirstChild.Data, "buildTOC") {
				scripts++
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if scripts != 1 {
		t.Fatalf("chrome script is not a live element (found %d)\n%s", scripts, out)
	}
	if commented != 0 {
		t.Fatalf("nonce script landed in a comment\n%s", out)
	}
	article := articleOf(out)
	if !strings.Contains(article, "Tail paragraph.") || !strings.Contains(article, "Hi") {
		t.Fatalf("document text left the article:\n%s", article)
	}
}

func TestInjectChrome_PreservesExistingBodyClass(t *testing.T) {
	in := `<html><head></head><body class="x" data-q="1"><p>hi</p></body></html>`
	out := injectChrome(in, &chromePage{SourcePath: "/a.md"})
	if !strings.Contains(out, `class="x vellum-view"`) {
		t.Fatalf("expected class merge:\n%s", out)
	}
	if !strings.Contains(out, `data-q="1"`) {
		t.Fatalf("lost body attrs:\n%s", out)
	}
}

func TestServer_ChromeInjectedOnServeNotInCache(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "doc.md")
	if err := os.WriteFile(md, []byte("# Hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{
		CacheDir: filepath.Join(dir, "cache"), Roots: []string{dir},
		RenderFile: stubHTML,
	}
	ts := startTestServer(t, s)

	resp, err := http.Get(ViewURL(ts.URL, md))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	html := string(body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, html)
	}
	if !strings.Contains(html, "cache test body") {
		t.Fatalf("missing body:\n%s", html)
	}
	if !strings.Contains(html, `data-vellum="pdf"`) {
		t.Fatalf("response missing PDF button:\n%s", html)
	}
	if !strings.Contains(html, `data-source="`+md+`"`) {
		t.Fatalf("response missing source:\n%s", html)
	}

	ents, err := os.ReadDir(s.CacheDir)
	if err != nil {
		t.Fatal(err)
	}
	var cacheHTML string
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".html") {
			b, err := os.ReadFile(filepath.Join(s.CacheDir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			cacheHTML = string(b)
			break
		}
	}
	if cacheHTML == "" {
		t.Fatal("expected cached HTML file")
	}
	if strings.Contains(cacheHTML, "vellum-toolbar") || strings.Contains(cacheHTML, "data-vellum=") {
		t.Fatalf("cache must stay chrome-free:\n%s", cacheHTML)
	}
	if !strings.Contains(cacheHTML, "cache test body") {
		t.Fatalf("cache missing convert body:\n%s", cacheHTML)
	}
}

// mediaBlock returns the body of the first "@media <query> {" block in css
// that contains marker, with braces balanced.
func mediaBlock(t *testing.T, css, query, marker string) string {
	t.Helper()
	head := "@media " + query + " {"
	for rest := css; ; {
		i := strings.Index(rest, head)
		if i < 0 {
			t.Fatalf("no %q block containing %q", head, marker)
		}
		body := rest[i+len(head):]
		depth := 1
		for j, c := range body {
			switch c {
			case '{':
				depth++
			case '}':
				depth--
			}
			if depth == 0 {
				body = body[:j]
				break
			}
		}
		if strings.Contains(body, marker) {
			return body
		}
		rest = rest[i+len(head):]
	}
}

// Viewer tables leave the reading column and size their columns to
// content, on screen only. Prose keeps the reading width, and print keeps
// github.css's fixed, page-wide tables, which the PDF needs.
func TestChromeCSS_TablesBreakOutAndAutosize(t *testing.T) {
	if !strings.Contains(chromeCSS, ".vellum-article {\n  --vellum-measure: 760px;\n  --vellum-gutter: 32px;\n  max-width: var(--vellum-measure);\n  margin: 0 auto;\n  padding: 40px var(--vellum-gutter) 96px;\n}") {
		t.Fatal("prose reading column changed: .vellum-article must stay a 760px measure with 32px gutters, centred")
	}
	screen := mediaBlock(t, chromeCSS, "screen", ".vellum-article table")
	for _, want := range []string{
		"container-type: inline-size",
		"width: max-content",
		"max-width: 100%",
		"overflow-x: auto",
		"table-layout: auto",
		"overflow-wrap: break-word",
		"word-break: normal",
		"max-width: calc(100cqw - 2 * var(--vellum-gutter))",
		"min-width: 100%",
		"translateX(round(max(0px, 50% - var(--vellum-measure) / 2), 1px))",
		"direction: rtl",
		"direction: ltr",
		".vellum-article > :not(table) {\n    margin-right: auto;",
	} {
		if !strings.Contains(screen, want) {
			t.Errorf("screen table rules missing %q:\n%s", want, screen)
		}
	}
	if strings.Contains(chromeCSS, "table-layout: fixed") {
		t.Error("viewer chrome must not force fixed (even-width) table columns")
	}
	if strings.Contains(chromeCSS, "width: 100%;\n    table-layout") {
		t.Error("viewer tables must not be forced to the full width")
	}
	if printCSS := mediaBlock(t, chromeCSS, "print", ".vellum-article"); strings.Contains(printCSS, "table") {
		t.Errorf("print chrome must leave tables to github.css:\n%s", printCSS)
	}

	gh := embed.GitHubCSS
	if !strings.Contains(gh, "  width: 100%;\n  max-width: 100%;\n  /* fixed:") ||
		!strings.Contains(gh, "  table-layout: fixed;\n}") {
		t.Error("embed/github.css table rules (PDF fit, v0.34.0) must stay as they are")
	}
}
