// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"

	"github.com/marcelocantos/vellum/internal/safehtml"
	nethtml "golang.org/x/net/html"
)

// FragmentKind names the subprocess a Fragment needs.
type FragmentKind string

const (
	// FragmentMermaid is a ```mermaid block rendered by mmdc.
	FragmentMermaid FragmentKind = "mermaid"
	// FragmentMath is a $…$ or $$…$$ expression rendered by KaTeX (node).
	FragmentMath FragmentKind = "math"
)

// Fragment is one Mermaid diagram or math expression whose subprocess
// render is split from the Markdown pass. Render with Options.Defer emits
// a placeholder per fragment instead of waiting on mmdc or node; the
// caller renders fragments later (RenderFragments) and substitutes them
// (ResolveFragments), or serves them one at a time by ID.
type Fragment struct {
	// ID is the content id: a hash of Kind, Source, and the render mode
	// (Format or Display). Equal content yields equal ids across documents,
	// so a rendered fragment is immutable and cacheable by ID alone.
	ID     string
	Kind   FragmentKind
	Source string
	// Display is set for $$ block math (KaTeX display mode).
	Display bool
	// Format is the mmdc output format for Mermaid (MermaidSVG or MermaidPNG).
	Format string
}

// FragmentResult is the rendered HTML of one Fragment, or the reason it
// failed. Rendered HTML is the inner element only: an <svg> or <img> for
// Mermaid (the .mermaid-svg wrapper stays in the page), a KaTeX span for
// math.
type FragmentResult struct {
	HTML string
	Err  error
}

// fragmentIDLen is the hex length of a fragment id (64 bits of SHA-256).
const fragmentIDLen = 16

// FragmentIDRe matches a well-formed Fragment.ID.
var FragmentIDRe = regexp.MustCompile(`^[0-9a-f]{16}$`)

func fragmentID(kind FragmentKind, mode, source string) string {
	h := sha256.New()
	h.Write([]byte(string(kind)))
	h.Write([]byte{0})
	h.Write([]byte(mode))
	h.Write([]byte{0})
	h.Write([]byte(source))
	return hex.EncodeToString(h.Sum(nil))[:fragmentIDLen]
}

func mathFragment(e mathExpr) Fragment {
	mode := "inline"
	if e.DisplayMode {
		mode = "display"
	}
	return Fragment{ID: fragmentID(FragmentMath, mode, e.Expr), Kind: FragmentMath, Source: e.Expr, Display: e.DisplayMode}
}

// mermaidSVGRevision is hashed into an SVG diagram's fragment id. Bump it
// when the rendered markup changes for the same source, so fragments a
// viewer cached under the old rendering are not served again. "own-id":
// each SVG carries its own id (mermaidSVGID) instead of mmdc's default.
const mermaidSVGRevision = "own-id"

func mermaidFragment(d mermaidDiagram, format string) Fragment {
	format = resolveMermaidFormat(format)
	mode := format
	if format == MermaidSVG {
		mode += "/" + mermaidSVGRevision
	}
	return Fragment{ID: fragmentID(FragmentMermaid, mode, d.source), Kind: FragmentMermaid, Source: d.source, Format: format}
}

// Placeholder markup emitted for deferred fragments. The element carries
// the fragment id; its text is the escaped source, which doubles as the
// visible loading state for math and as the failure fallback for both.
const (
	deferredClass        = "vellum-deferred"
	deferredAttr         = "data-vellum-fragment"
	deferredMermaidClass = deferredClass + " " + deferredClass + "-mermaid"
	deferredMathClass    = deferredClass + " " + deferredClass + "-math"
)

// fragmentPlaceholderRe matches one deferred placeholder. The body never
// contains a closing tag (it is escaped text or empty), so the lazy match
// stops at the placeholder's own close.
var fragmentPlaceholderRe = regexp.MustCompile(`(?s)<(?:span|div) class="` + deferredClass + ` ` + deferredClass + `-(mermaid|math)" ` + deferredAttr + `="([0-9a-f]{16})"[^>]*>(.*?)</(?:span|div)>`)

func mermaidPlaceholder(f Fragment) string {
	return `<div class="` + deferredMermaidClass + `" ` + deferredAttr + `="` + f.ID + `" role="img" aria-label="Diagram, loading"><pre>` + htmlEscapeText(f.Source) + `</pre></div>`
}

func mathPlaceholder(f Fragment) string {
	span := `<span class="` + deferredMathClass + `" ` + deferredAttr + `="` + f.ID + `">` + htmlEscapeText(f.Source) + `</span>`
	if f.Display {
		return `<div class="katex-display">` + span + `</div>`
	}
	return span
}

// ExtractFragments lists the fragments Render would defer for src, in
// source order (math first, then Mermaid), without running goldmark or
// any subprocess. The viewer uses it to find a fragment by id when the
// browser asks for one.
func ExtractFragments(src []byte, opts *Options) []Fragment {
	math := newMathPreprocessor()
	mermaidFmt := MermaidSVG
	if opts != nil && opts.MermaidFormat != "" {
		mermaidFmt = opts.MermaidFormat
	}
	mermaid := newMermaidPreprocessor(mermaidFmt)
	mermaid.Extract(math.Extract(strings.TrimPrefix(string(src), utf8BOM)))
	return append(math.fragments(), mermaid.fragments()...)
}

func (m *mathPreprocessor) fragments() []Fragment {
	out := make([]Fragment, 0, len(m.exprs))
	for _, e := range m.exprs {
		out = append(out, mathFragment(e))
	}
	return out
}

func (m *mermaidPreprocessor) fragments() []Fragment {
	out := make([]Fragment, 0, len(m.diagrams))
	for _, d := range m.diagrams {
		out = append(out, mermaidFragment(d, m.format))
	}
	return out
}

// defer replaces the math comment placeholders goldmark passed through
// with deferred placeholder elements.
func (m *mathPreprocessor) deferAll(html string) string {
	for i, p := range m.placeholders {
		html = replacePlaceholder(html, p, mathPlaceholder(mathFragment(m.exprs[i])))
	}
	return html
}

// deferAll replaces the Mermaid comment placeholders with the .mermaid-svg
// wrapper (scale hint applied) around a deferred placeholder element.
func (m *mermaidPreprocessor) deferAll(html string) string {
	for i, d := range m.diagrams {
		style := ""
		if d.scale != 1.0 {
			style = fmt.Sprintf(` style="max-width: %.0f%%"`, d.scale*100)
		}
		wrapped := `<div class="mermaid-svg"` + style + `>` + mermaidPlaceholder(mermaidFragment(d, m.format)) + `</div>`
		html = replacePlaceholder(html, m.placeholders[i], wrapped)
	}
	return html
}

// RenderFragments renders frags, deduplicated by ID. All math goes to one
// node process; Mermaid diagrams run concurrently, bounded by CPU count.
//
// A failed Mermaid diagram is reported in its FragmentResult.Err (the
// document still renders with a source fallback). A failed KaTeX batch
// is a hard error: the returned error is set and no math result exists,
// though Mermaid results are still returned.
func RenderFragments(ctx context.Context, frags []Fragment) (map[string]FragmentResult, error) {
	results := make(map[string]FragmentResult, len(frags))
	var math, mermaid []Fragment
	for _, f := range frags {
		if _, seen := results[f.ID]; seen {
			continue
		}
		results[f.ID] = FragmentResult{}
		switch f.Kind {
		case FragmentMath:
			math = append(math, f)
		case FragmentMermaid:
			mermaid = append(mermaid, f)
		default:
			results[f.ID] = FragmentResult{Err: fmt.Errorf("unknown fragment kind %q", f.Kind)}
		}
	}

	var mathErr error
	var mathWG sync.WaitGroup
	var mathOut []string
	if len(math) > 0 {
		exprs := make([]mathExpr, len(math))
		for i, f := range math {
			exprs[i] = mathExpr{Expr: f.Source, DisplayMode: f.Display}
		}
		mathWG.Go(func() {
			mathOut, mathErr = batchKaTeX(ctx, exprs)
		})
	}

	// renderMermaid shares one confined Chromium and draws each diagram
	// as a new page on it (🎯T111). Launching a browser per diagram is
	// what ran the Mermaid tests past the package timeout under load.
	// Calls still overlap up to the CPU count: the shared browser
	// serialises the pages, and tests that replace renderMermaidFn still
	// see concurrent calls.
	mermaidOut := make([]FragmentResult, len(mermaid))
	sem := make(chan struct{}, min(runtime.NumCPU(), len(mermaid)))
	var wg sync.WaitGroup
	for i, f := range mermaid {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			img, err := renderMermaidFn(ctx, f.Source, f.Format)
			mermaidOut[i] = FragmentResult{HTML: img, Err: err}
		})
	}
	wg.Wait()
	mathWG.Wait()

	for i, f := range mermaid {
		results[f.ID] = mermaidOut[i]
	}
	if mathErr != nil {
		for _, f := range math {
			delete(results, f.ID)
		}
		return results, mathErr
	}
	for i, f := range math {
		results[f.ID] = FragmentResult{HTML: mathOut[i]}
	}
	return results, nil
}

// replacePlaceholder replaces the first HTML comment token that equals
// placeholder. A copy inside a larger comment, an attribute value, a
// rawtext element, or an SVG CDATA section is not a comment token of
// its own and is left untouched.
func replacePlaceholder(html, placeholder, replacement string) string {
	if placeholder == "" {
		return html
	}
	comments, _ := scanHTMLSpans(html)
	for _, sp := range comments {
		if html[sp[0]:sp[1]] == placeholder {
			return html[:sp[0]] + replacement + html[sp[1]:]
		}
	}
	return html
}

// ReplaceOutsideComments rewrites re's matches in html except those
// inside HTML comments (including abruptly-closed <!--> / <!--->,
// --!>, unterminated comments, and bogus comments such as <?x> and
// <!x>), SVG/MathML CDATA sections, and HTML rawtext/RCDATA element
// bodies. Each outside chunk is rewritten on its own so an unclosed
// construct inside a comment cannot match across the boundary and
// swallow markup after it.
func ReplaceOutsideComments(html string, re *regexp.Regexp, repl func(string) string) string {
	_, spans := scanHTMLSpans(html)
	if len(spans) == 0 {
		return re.ReplaceAllStringFunc(html, repl)
	}
	var b strings.Builder
	b.Grow(len(html))
	prev := 0
	for _, sp := range spans {
		if prev < sp[0] {
			b.WriteString(re.ReplaceAllStringFunc(html[prev:sp[0]], repl))
		}
		b.WriteString(html[sp[0]:sp[1]])
		prev = sp[1]
	}
	if prev < len(html) {
		b.WriteString(re.ReplaceAllStringFunc(html[prev:], repl))
	}
	return b.String()
}

type htmlScope struct {
	tag       string
	ns        string
	htmlPoint bool
}

// scanHTMLSpans tokenises s with the HTML5 tokeniser and returns:
//   - comments: exact byte spans of every CommentToken;
//   - skipped: sorted, non-overlapping spans of comments, foreign CDATA
//     sections, and HTML rawtext/RCDATA bodies.
func scanHTMLSpans(s string) (comments, skipped [][2]int) {
	z := nethtml.NewTokenizer(strings.NewReader(s))
	var stack []htmlScope
	pos := 0
	rawTextNext := false

	inForeign := func() bool {
		return len(stack) > 0 && stack[len(stack)-1].ns != ""
	}
	inHTMLRules := func() bool {
		return len(stack) == 0 || stack[len(stack)-1].ns == "" || stack[len(stack)-1].htmlPoint
	}

	for {
		z.AllowCDATA(inForeign())
		tt := z.Next()
		if tt == nethtml.ErrorToken {
			break
		}
		raw := z.Raw()
		start := pos
		pos += len(raw)

		if rawTextNext {
			rawTextNext = false
			if tt == nethtml.TextToken {
				skipped = append(skipped, [2]int{start, pos})
				continue
			}
		}

		switch tt {
		case nethtml.CommentToken:
			sp := [2]int{start, pos}
			comments = append(comments, sp)
			skipped = append(skipped, sp)
		case nethtml.TextToken:
			// The tokenizer coalesces leading text and CDATA.
			if inForeign() && bytes.Contains(raw, []byte("<![CDATA[")) {
				skipped = append(skipped, [2]int{start, pos})
			}
		case nethtml.StartTagToken, nethtml.SelfClosingTagToken:
			token := z.Token()
			tag := token.Data
			// Foreign breakout tokens are processed as HTML, even when
			// self-closing. A font breaks out only with these attributes.
			if !inHTMLRules() && (foreignBreakoutTags[tag] || foreignFontBreakout(token)) {
				for inForeign() && !inHTMLRules() {
					stack = stack[:len(stack)-1]
				}
			}
			htmlRules := inHTMLRules()
			if inForeign() {
				parent := stack[len(stack)-1]
				switch {
				case parent.ns == "math" && parent.htmlPoint && parent.tag != "annotation-xml" &&
					(tag == "mglyph" || tag == "malignmark"):
					htmlRules = false
				case parent.ns == "math" && parent.tag == "annotation-xml" && tag == "svg":
					htmlRules = true
				}
			}
			if htmlRules {
				if tag == "svg" || tag == "math" {
					if tt == nethtml.StartTagToken {
						stack = append(stack, htmlScope{tag: tag, ns: tag})
					}
				} else {
					rawTextNext = isHTMLRawTextTag(tag)
					if len(stack) != 0 && !htmlVoidTags[tag] {
						stack = append(stack, htmlScope{tag: tag})
					}
				}
			} else {
				z.NextIsNotRawText()
				if tt == nethtml.StartTagToken {
					ns := stack[len(stack)-1].ns
					stack = append(stack, htmlScope{tag: tag, ns: ns, htmlPoint: isForeignHTMLIntegrationPoint(ns, token)})
				}
			}
		case nethtml.EndTagToken:
			nameBytes, _ := z.TagName()
			tag := string(nameBytes)
			if !inHTMLRules() && (tag == "br" || tag == "p") {
				for len(stack) > 0 && stack[len(stack)-1].ns != "" && !stack[len(stack)-1].htmlPoint {
					stack = stack[:len(stack)-1]
				}
				continue
			}
			for i := len(stack) - 1; i >= 0; i-- {
				if stack[i].tag == tag {
					stack = stack[:i]
					break
				}
			}
		}
	}
	return comments, skipped
}

func isHTMLRawTextTag(tag string) bool {
	switch tag {
	case "iframe", "noembed", "noframes", "noscript", "plaintext", "script", "style", "textarea", "title", "xmp":
		return true
	}
	return false
}

func isForeignHTMLIntegrationPoint(ns string, token nethtml.Token) bool {
	tag := token.Data
	switch ns {
	case "svg":
		return tag == "desc" || tag == "foreignobject" || tag == "title"
	case "math":
		switch tag {
		case "mi", "mo", "mn", "ms", "mtext":
			return true
		case "annotation-xml":
			for _, attr := range token.Attr {
				if attr.Key == "encoding" {
					return strings.EqualFold(attr.Val, "text/html") || strings.EqualFold(attr.Val, "application/xhtml+xml")
				}
			}
		}
	}
	return false
}

func foreignFontBreakout(token nethtml.Token) bool {
	if token.Data == "font" {
		for _, attr := range token.Attr {
			switch attr.Key {
			case "color", "face", "size":
				return true
			}
		}
	}
	return false
}

var htmlVoidTags = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

// foreignBreakoutTags matches HTML5's "in foreign content" breakout start tags.
var foreignBreakoutTags = map[string]bool{
	"b": true, "big": true, "blockquote": true, "body": true, "br": true,
	"center": true, "code": true, "dd": true, "div": true, "dl": true,
	"dt": true, "em": true, "embed": true, "h1": true, "h2": true,
	"h3": true, "h4": true, "h5": true, "h6": true, "head": true,
	"hr": true, "i": true, "img": true, "li": true, "listing": true,
	"menu": true, "meta": true, "nobr": true, "ol": true, "p": true,
	"pre": true, "ruby": true, "s": true, "small": true, "span": true,
	"strong": true, "strike": true, "sub": true, "sup": true, "table": true,
	"tt": true, "u": true, "ul": true, "var": true,
}

// ResolveFragments substitutes rendered fragments into html. A
// placeholder whose id is absent from results is left in place, so a
// partially rendered document can be completed later. A result with Err
// becomes the source-as-code fallback (<pre class="mermaid-error"> or
// <span class="katex-error">), is logged to stderr, and is reported in
// soft with its 1-based position among fragments of the same kind, in
// document order.
func ResolveFragments(html string, results map[string]FragmentResult) (string, []string) {
	var soft []string
	counts := map[string]int{}
	out := ReplaceOutsideComments(html, fragmentPlaceholderRe, func(m string) string {
		sub := fragmentPlaceholderRe.FindStringSubmatch(m)
		kind, id, escapedSource := sub[1], sub[2], sub[3]
		counts[kind]++
		res, ok := results[id]
		if !ok {
			return m
		}
		if res.Err == nil {
			return res.HTML
		}
		switch kind {
		case "mermaid":
			// 1-based index for human-facing messages.
			msg := fmt.Sprintf("mermaid diagram %d: %v", counts[kind], res.Err)
			fmt.Fprintln(os.Stderr, "Error:", msg)
			soft = append(soft, msg)
			escapedSource = strings.TrimSuffix(strings.TrimPrefix(escapedSource, "<pre>"), "</pre>")
			return `<pre class="mermaid-error">` + escapedSource + `</pre>`
		default:
			msg := fmt.Sprintf("math expression %d: %v", counts[kind], res.Err)
			fmt.Fprintln(os.Stderr, "Error:", msg)
			soft = append(soft, msg)
			return `<span class="katex-error">` + escapedSource + `</span>`
		}
	})
	return out, soft
}

// ScrubFragments returns results with every rendered fragment passed
// through safehtml.Rendered: KaTeX and mmdc escape what the document
// wrote, and this strips script, event handlers and script URLs should
// either of them ever let one through.
func ScrubFragments(results map[string]FragmentResult) map[string]FragmentResult {
	out := make(map[string]FragmentResult, len(results))
	for id, r := range results {
		if r.HTML != "" {
			r.HTML = safehtml.Rendered(r.HTML)
		}
		out[id] = r
	}
	return out
}
