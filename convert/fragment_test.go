// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"golang.org/x/net/html"
)

const fragmentDoc = "# T\n\nInline $x^2$ then\n\n$$\na = b\n$$\n\n```mermaid\ngraph TD\n  A --> B\n```\n\n<!-- vellum:scale 0.5 -->\n```mermaid\ngraph TD\n  A --> B\n```\n\ntail\n"

func TestRender_DeferEmitsPlaceholdersWithoutSubprocess(t *testing.T) {
	prev := renderMermaidFn
	t.Cleanup(func() { renderMermaidFn = prev })
	var calls atomic.Int32
	renderMermaidFn = func(context.Context, string, string) (string, error) {
		calls.Add(1)
		return "<svg></svg>", nil
	}

	html, soft, err := Render(context.Background(), []byte(fragmentDoc), &Options{Defer: true})
	if err != nil {
		t.Fatal(err)
	}
	if soft != nil {
		t.Fatalf("deferred render must not report soft errors: %v", soft)
	}
	if calls.Load() != 0 {
		t.Fatalf("deferred render ran mmdc %d times", calls.Load())
	}
	frags := ExtractFragments([]byte(fragmentDoc), nil)
	if len(frags) != 4 {
		t.Fatalf("want 4 fragments, got %d: %+v", len(frags), frags)
	}
	// Block math is extracted before inline math, so display comes first.
	display, inline, m1, m2 := frags[0], frags[1], frags[2], frags[3]
	if inline.Kind != FragmentMath || inline.Display || inline.Source != "x^2" {
		t.Fatalf("inline fragment: %+v", inline)
	}
	if display.Kind != FragmentMath || !display.Display || display.Source != "a = b" {
		t.Fatalf("display fragment: %+v", display)
	}
	if m1.Kind != FragmentMermaid || m1.Format != MermaidSVG || m1.Source != "graph TD\n  A --> B" {
		t.Fatalf("mermaid fragment: %+v", m1)
	}
	if m1.ID != m2.ID {
		t.Fatalf("same diagram source must share an id (scale is in the wrapper): %s vs %s", m1.ID, m2.ID)
	}
	for _, f := range frags {
		if !FragmentIDRe.MatchString(f.ID) {
			t.Fatalf("malformed id %q", f.ID)
		}
	}
	for _, want := range []string{
		`<span class="vellum-deferred vellum-deferred-math" data-vellum-fragment="` + inline.ID + `">x^2</span>`,
		`<div class="katex-display"><span class="vellum-deferred vellum-deferred-math" data-vellum-fragment="` + display.ID + `">a = b</span></div>`,
		`<div class="mermaid-svg"><div class="vellum-deferred vellum-deferred-mermaid" data-vellum-fragment="` + m1.ID + `" role="img" aria-label="Diagram, loading"><pre>graph TD
  A --&gt; B</pre></div></div>`,
		`<div class="mermaid-svg" style="max-width: 50%"><div class="vellum-deferred vellum-deferred-mermaid" data-vellum-fragment="` + m2.ID + `"`,
		`katex.min.css`,
		`<p>tail</p>`,
	} {
		if !strings.Contains(html, want) {
			t.Fatalf("missing %q in:\n%s", want, html)
		}
	}
	if strings.Contains(html, "<!--MATH:") || strings.Contains(html, "<!--MERMAID:") {
		t.Fatalf("comment placeholders leaked:\n%s", html)
	}
	if n := len(fragmentPlaceholderRe.FindAllString(html, -1)); n != 4 {
		t.Fatalf("placeholder regex finds %d, want 4", n)
	}
}

func TestFragmentID_DependsOnKindModeAndSource(t *testing.T) {
	a := mathFragment(mathExpr{Expr: "x"})
	b := mathFragment(mathExpr{Expr: "x", DisplayMode: true})
	c := mermaidFragment(mermaidDiagram{source: "x"}, MermaidSVG)
	d := mermaidFragment(mermaidDiagram{source: "x"}, MermaidPNG)
	e := mermaidFragment(mermaidDiagram{source: "x", scale: 2}, MermaidSVG)
	ids := map[string]bool{a.ID: true, b.ID: true, c.ID: true, d.ID: true}
	if len(ids) != 4 {
		t.Fatalf("ids collide: %v", ids)
	}
	if e.ID != c.ID {
		t.Fatalf("scale must not change the id")
	}
}

func TestRenderFragments_DedupesAndBatchesMath(t *testing.T) {
	prev := renderMermaidFn
	t.Cleanup(func() { renderMermaidFn = prev })
	var mermaidCalls atomic.Int32
	renderMermaidFn = func(_ context.Context, src, format string) (string, error) {
		mermaidCalls.Add(1)
		if strings.Contains(src, "bad") {
			return "", errors.New("mmdc: nope")
		}
		return "<svg>" + format + "</svg>", nil
	}
	ok := mermaidFragment(mermaidDiagram{source: "graph TD"}, MermaidSVG)
	bad := mermaidFragment(mermaidDiagram{source: "bad"}, MermaidSVG)
	results, err := RenderFragments(context.Background(), []Fragment{ok, bad, ok, ok})
	if err != nil {
		t.Fatal(err)
	}
	if mermaidCalls.Load() != 2 {
		t.Fatalf("want 2 mmdc runs for 2 distinct diagrams, got %d", mermaidCalls.Load())
	}
	if r := results[ok.ID]; r.Err != nil || r.HTML != "<svg>svg</svg>" {
		t.Fatalf("ok result: %+v", r)
	}
	if r := results[bad.ID]; r.Err == nil || r.HTML != "" {
		t.Fatalf("bad result: %+v", r)
	}
}

// unknownKindIsPerFragmentError is the shipped outcome for a fragment
// whose kind this package does not render. The call still returns the
// other fragments. The unknown id is present and carries Err. A nil
// call error with the id missing is a silent drop. A nil call error
// with Err unset is a successful render of that kind. A non-nil call
// error fails the whole batch, including kinds that would have rendered.
func unknownKindIsPerFragmentError(results map[string]FragmentResult, callErr error, id string) error {
	if callErr != nil {
		return fmt.Errorf("unknown kind returned a call error %v; want a per-fragment error", callErr)
	}
	r, ok := results[id]
	if !ok {
		return fmt.Errorf("unknown kind %s was dropped; want a per-fragment error", id)
	}
	if r.Err == nil {
		return fmt.Errorf("unknown kind result = %+v, want a per-fragment error", r)
	}
	return nil
}

func TestRenderFragments_UnknownKindIsPerFragmentError(t *testing.T) {
	const id = "0000000000000000"
	// The old check discarded this call's map and failed only when the
	// call error was non-nil. A drop, and a rendered "nope", both have a
	// nil call error, so both passed.
	if err := unknownKindIsPerFragmentError(map[string]FragmentResult{}, nil, id); err == nil {
		t.Fatal("negative control: a dropped unknown kind still counts as a per-fragment error")
	}
	if err := unknownKindIsPerFragmentError(map[string]FragmentResult{id: {HTML: "<p>nope</p>"}}, nil, id); err == nil {
		t.Fatal("negative control: a rendered unknown kind still counts as a per-fragment error")
	}
	if err := unknownKindIsPerFragmentError(nil, errors.New("unknown fragment kind \"nope\""), id); err == nil {
		t.Fatal("negative control: failing the whole batch still counts as a per-fragment error")
	}

	prev := renderMermaidFn
	t.Cleanup(func() { renderMermaidFn = prev })
	renderMermaidFn = func(context.Context, string, string) (string, error) {
		return "<svg>ok</svg>", nil
	}
	ok := mermaidFragment(mermaidDiagram{source: "graph TD"}, MermaidSVG)
	results, err := RenderFragments(context.Background(), []Fragment{
		ok,
		{ID: id, Kind: "nope"},
	})
	if err := unknownKindIsPerFragmentError(results, err, id); err != nil {
		t.Fatal(err)
	}
	if r := results[ok.ID]; r.Err != nil || r.HTML != "<svg>ok</svg>" {
		t.Fatalf("known fragment was affected by the unknown kind: %+v", r)
	}
}

func TestDeferAll_NestedPlaceholderDoesNotSwallowTail(t *testing.T) {
	math := newMathPreprocessor()
	if got := math.Extract("see $x$."); !strings.Contains(got, "<!--MATH:0-->") {
		t.Fatalf("extract: %s", got)
	}
	assertPlaceholderNotNested(t, math.placeholders[0], math.deferAll, "vellum-deferred-math")

	mermaid := newMermaidPreprocessor(MermaidSVG)
	if mermaid.Extract("```mermaid\ngraph TD\n  A --> B\n```\n") == "```mermaid\ngraph TD\n  A --> B\n```\n" {
		t.Fatal("mermaid extract did nothing")
	}
	assertPlaceholderNotNested(t, mermaid.placeholders[0], mermaid.deferAll, "vellum-deferred-mermaid")
}

func assertPlaceholderNotNested(t *testing.T, ph string, deferAll func(string) string, class string) {
	t.Helper()
	in := "<p>KEEP</p><!-- " + ph + "<p>TAIL</p>" + ph
	out := deferAll(in)
	if !strings.Contains(out, "<!-- "+ph) {
		t.Fatalf("nested placeholder was rewritten:\n%s", out)
	}
	if !elementClassOutsideComments(out, class) {
		t.Fatalf("real placeholder was not an element:\n%s", out)
	}
	if !textOutsideComments(out, "TAIL") {
		t.Fatalf("tail was swallowed:\n%s", out)
	}
}

func TestRender_Sanitize_NestedMathCommentDoesNotSwallowTail(t *testing.T) {
	cases := []struct {
		name, src string
		wantMath  bool
	}{
		{"real expression", "<!-- <!--MATH:0-->\n\n$x$\n\nTAIL\n", true},
		{"expression in noscript", "<!-- <!--MATH:0-->\n\n<noscript>$x$</noscript>\n\nTAIL\n", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out, _, err := Render(context.Background(), []byte(c.src), &Options{Defer: true, Sanitize: true})
			if err != nil {
				t.Fatal(err)
			}
			if !textOutsideComments(out, "TAIL") {
				t.Fatalf("tail was swallowed:\n%s", out)
			}
			gotMath := elementClassOutsideComments(out, "vellum-deferred-math")
			if gotMath != c.wantMath {
				t.Fatalf("deferred math = %v, want %v\n%s", gotMath, c.wantMath, out)
			}
		})
	}
}

func TestReplaceOutsideComments_HTML5CommentVariantsAndContexts(t *testing.T) {
	tagRe := regexp.MustCompile(`<tag>`)
	mark := func(string) string { return "<MARK>" }
	cases := []struct {
		name, in, want string
	}{
		{"abrupt empty comment", `<!--><tag>`, `<!--><MARK>`},
		{"abrupt dash comment", `<!---><tag>`, `<!---><MARK>`},
		{"bang comment close", `<!-- x --!><tag>`, `<!-- x --!><MARK>`},
		{"bang without two dashes stays in comment", `<!---!><tag>-->`, `<!---!><tag>-->`},
		{"unterminated comment", `<!-- <tag>`, `<!-- <tag>`},
		{"processing instruction", `<? <tag> ><tag>`, `<? <tag> ><MARK>`},
		{"bogus comment", `<! <tag> ><tag>`, `<! <tag> ><MARK>`},
		{"bogus comment with comment start", `<? <!-- ><tag>`, `<? <!-- ><MARK>`},
		{"comment start in attribute", `<p title="<!--"><tag>`, `<p title="<!--"><MARK>`},
		{"svg cdata protects inner tag and comment start", `<svg><![CDATA[<tag><!--]]></svg><tag>`, `<svg><![CDATA[<tag><!--]]></svg><MARK>`},
		{"svg cdata after text", `<svg>legend<![CDATA[<tag>]]></svg><tag>`, `<svg>legend<![CDATA[<tag>]]></svg><MARK>`},
		{"svg cdata after HTML label ending with void element", `<svg><foreignObject><br></foreignObject><![CDATA[<tag>]]></svg><tag>`, `<svg><foreignObject><br></foreignObject><![CDATA[<tag>]]></svg><MARK>`},
		{"nested HTML inside SVG label", `<svg><foreignObject><div><div></div><![CDATA[<tag>]]></div><tag></tag></foreignObject></svg>`, `<svg><foreignObject><div><div></div><![CDATA[<tag>]]></div><MARK></tag></foreignObject></svg>`},
		{"MathML annotation using an SVG title", `<math><annotation-xml><svg><title><![CDATA[<tag>]]></title></svg></annotation-xml></math><tag>`, `<math><annotation-xml><svg><title><![CDATA[<tag>]]></title></svg></annotation-xml></math><MARK>`},
		{"script rawtext protects inner tag and comment start", `<script>var s = "<!-- <tag>";</script><tag>`, `<script>var s = "<!-- <tag>";</script><MARK>`},
		{"style rawtext protects inner tag and comment start", `<style>/* <!-- <tag> */</style><tag>`, `<style>/* <!-- <tag> */</style><MARK>`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := ReplaceOutsideComments(c.in, tagRe, mark); got != c.want {
				t.Fatalf("got  %q\nwant %q", got, c.want)
			}
		})
	}

	// An unclosed quote inside a comment must not bleed across --> and
	// swallow a real attribute after the comment.
	hrefRe := regexp.MustCompile(`(?i)(\bhref\s*=\s*)(["'])([^"']*)(["'])`)
	bleed := `<!-- href=" --> <a href="other.md">x</a>`
	got := ReplaceOutsideComments(bleed, hrefRe, func(string) string { return `href="REWRITTEN"` })
	want := `<!-- href=" --> <a href="REWRITTEN">x</a>`
	if got != want {
		t.Fatalf("boundary bleed:\n got %q\nwant %q", got, want)
	}
}

func TestReplacePlaceholder_HTML5VariantsAndContexts(t *testing.T) {
	const ph = "<!--MATH:0-->"
	cases := []struct {
		name, in, want string
	}{
		{"after abrupt empty comment", `<!-->` + ph, `<!-->OK`},
		{"after abrupt dash comment", `<!--->` + ph, `<!--->OK`},
		{"after bang comment", `<!-- x --!>` + ph, `<!-- x --!>OK`},
		{"after bogus comment", `<?x>` + ph, `<?x>OK`},
		{"skips attribute copy", `<p title="` + ph + `"></p>` + ph, `<p title="` + ph + `"></p>OK`},
		{"skips script copy", `<script>x="` + ph + `"</script>` + ph, `<script>x="` + ph + `"</script>OK`},
		{"skips svg cdata copy", `<svg><![CDATA[` + ph + `]]></svg>` + ph, `<svg><![CDATA[` + ph + `]]></svg>OK`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := replacePlaceholder(c.in, ph, "OK"); got != c.want {
				t.Fatalf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}

func TestScanHTMLSpans_AgreesWithParsedComments(t *testing.T) {
	for _, input := range []string{
		`<p><!--><!---><!-- note --!><?named><!memo><!-- final`,
		`<svg>label<![CDATA[<!-- caption -->]]><!-- visible comment --></svg>`,
		`<svg><foreignObject><div><div></div><![CDATA[caption]]></div></foreignObject></svg>`,
		`<math><annotation-xml><svg><title><!-- title note --></title></svg></annotation-xml></math>`,
	} {
		doc, err := html.Parse(strings.NewReader(input))
		if err != nil {
			t.Fatal(err)
		}
		var want []string
		var collect func(*html.Node)
		collect = func(n *html.Node) {
			if n.Type == html.CommentNode {
				want = append(want, n.Data)
			}
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				collect(child)
			}
		}
		collect(doc)
		var got []string
		spans, _ := scanHTMLSpans(input)
		for _, span := range spans {
			tokenizer := html.NewTokenizer(strings.NewReader(input[span[0]:span[1]]))
			if tokenizer.Next() != html.CommentToken {
				t.Fatalf("non-comment span %q", input[span[0]:span[1]])
			}
			got = append(got, tokenizer.Token().Data)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: comments %q, want parsed comments %q", input, got, want)
		}
	}
}

func TestRender_Unsanitized_AbruptAndBangCommentsKeepMath(t *testing.T) {
	for _, prefix := range []string{"<!-->", "<!--->", "<!-- x --!>"} {
		t.Run(prefix, func(t *testing.T) {
			src := prefix + "\n\n$x$\n\nTAIL\n"
			out, _, err := Render(context.Background(), []byte(src), &Options{Defer: true})
			if err != nil {
				t.Fatal(err)
			}
			if !elementClassOutsideComments(out, "vellum-deferred-math") {
				t.Fatalf("math placeholder was skipped after %s:\n%s", prefix, out)
			}
			if !textOutsideComments(out, "TAIL") {
				t.Fatalf("tail was lost after %s:\n%s", prefix, out)
			}
		})
	}
}

func textOutsideComments(page, want string) bool {
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		return false
	}
	var ok bool
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode && strings.Contains(n.Data, want) {
			ok = true
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return ok
}

func elementClassOutsideComments(page, class string) bool {
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		return false
	}
	var ok bool
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			for _, a := range n.Attr {
				if a.Key == "class" && strings.Contains(a.Val, class) {
					ok = true
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return ok
}

func TestResolveFragments_IgnoresPlaceholderInComment(t *testing.T) {
	const id = "0123456789abcdef"
	html := `<!-- <div class="vellum-deferred vellum-deferred-mermaid" data-vellum-fragment="` + id + `"></div> -->` +
		`<p>keep</p>` +
		`<div class="vellum-deferred vellum-deferred-math" data-vellum-fragment="` + id + `">x^2</div>`
	out, soft := ResolveFragments(html, map[string]FragmentResult{id: {HTML: "<svg>filled</svg>"}})
	if soft != nil {
		t.Fatalf("soft=%v", soft)
	}
	if strings.Contains(out, "<!-- <svg>filled</svg>") || strings.Contains(out, "<!--<svg>filled</svg>") {
		t.Fatalf("filled a placeholder inside a comment:\n%s", out)
	}
	if !strings.Contains(out, `<!-- <div class="vellum-deferred vellum-deferred-mermaid" data-vellum-fragment="`+id+`"></div> -->`) {
		t.Fatalf("comment was rewritten:\n%s", out)
	}
	if !strings.Contains(out, "<svg>filled</svg>") {
		t.Fatalf("real placeholder was not filled:\n%s", out)
	}
}

func TestResolveFragments_PartialAndFallbacks(t *testing.T) {
	html, _, err := Render(context.Background(), []byte(fragmentDoc), &Options{Defer: true})
	if err != nil {
		t.Fatal(err)
	}
	frags := ExtractFragments([]byte(fragmentDoc), nil)
	display, inline, mermaid := frags[0], frags[1], frags[2]

	// Only the mermaid fragment resolved: math placeholders stay put.
	partial, soft := ResolveFragments(html, map[string]FragmentResult{mermaid.ID: {HTML: "<svg>ok</svg>"}})
	if soft != nil {
		t.Fatalf("soft=%v", soft)
	}
	if n := strings.Count(partial, `<div class="mermaid-svg"><svg>ok</svg></div>`); n != 1 {
		t.Fatalf("want the unscaled wrapper filled once, got %d:\n%s", n, partial)
	}
	if !strings.Contains(partial, `<div class="mermaid-svg" style="max-width: 50%"><svg>ok</svg></div>`) {
		t.Fatalf("scaled duplicate not filled:\n%s", partial)
	}
	if n := len(fragmentPlaceholderRe.FindAllString(partial, -1)); n != 2 {
		t.Fatalf("want 2 math placeholders left, got %d", n)
	}

	// Failures become source fallbacks with 1-based per-kind numbering.
	failed, soft := ResolveFragments(partial, map[string]FragmentResult{
		inline.ID:  {HTML: `<span class="katex">x</span>`},
		display.ID: {Err: errors.New("node: boom")},
	})
	// Numbering follows document order, where the display block is second.
	if len(soft) != 1 || !strings.Contains(soft[0], "math expression 2: node: boom") {
		t.Fatalf("soft=%v", soft)
	}
	if !strings.Contains(failed, `<div class="katex-display"><span class="katex-error">a = b</span></div>`) {
		t.Fatalf("display fallback:\n%s", failed)
	}
	if !strings.Contains(failed, `<p>Inline <span class="katex">x</span> then</p>`) {
		t.Fatalf("inline math:\n%s", failed)
	}
	if len(fragmentPlaceholderRe.FindAllString(failed, -1)) != 0 {
		t.Fatalf("placeholders remain:\n%s", failed)
	}

	// Mermaid failure keeps the escaped source, without the loading <pre>.
	mf, soft := ResolveFragments(html, map[string]FragmentResult{mermaid.ID: {Err: fmt.Errorf("mmdc: exit 1")}})
	if len(soft) != 2 || !strings.HasPrefix(soft[0], "mermaid diagram 1: mmdc") || !strings.HasPrefix(soft[1], "mermaid diagram 2: mmdc") {
		t.Fatalf("soft=%v", soft)
	}
	if n := strings.Count(mf, `<pre class="mermaid-error">graph TD
  A --&gt; B</pre>`); n != 2 {
		t.Fatalf("want 2 mermaid fallbacks, got %d:\n%s", n, mf)
	}
}

func TestRender_DeferThenResolveMatchesDirectRender(t *testing.T) {
	prev := renderMermaidFn
	t.Cleanup(func() { renderMermaidFn = prev })
	renderMermaidFn = func(_ context.Context, src, _ string) (string, error) {
		return "<svg>" + htmlEscapeText(src) + "</svg>", nil
	}
	// No math: the direct path would need node. Two diagrams, one scaled.
	doc := "a\n\n```mermaid\ngraph TD\n```\n\n<!-- vellum:scale 0.5 -->\n```mermaid\ngraph LR\n```\n"
	direct, soft, err := Render(context.Background(), []byte(doc), &Options{})
	if err != nil || soft != nil {
		t.Fatalf("direct: %v %v", err, soft)
	}
	shell, _, err := Render(context.Background(), []byte(doc), &Options{Defer: true})
	if err != nil {
		t.Fatal(err)
	}
	results, err := RenderFragments(context.Background(), ExtractFragments([]byte(doc), nil))
	if err != nil {
		t.Fatal(err)
	}
	resolved, soft := ResolveFragments(shell, results)
	if soft != nil {
		t.Fatalf("soft=%v", soft)
	}
	if resolved != direct {
		t.Fatalf("two-stage render differs from direct:\n--- direct\n%s\n--- resolved\n%s", direct, resolved)
	}
}
