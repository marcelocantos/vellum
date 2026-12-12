// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/marcelocantos/vellum/internal/mdmath"
	"github.com/marcelocantos/vellum/internal/testdeps"
)

// placeholderRe matches the HTML comment placeholders injected by the math
// preprocessor, e.g. <!--MATH:0-->. A block placeholder carries one
// newline per source line it replaced (see lineCount).
var placeholderRe = regexp.MustCompile(`<!--MATH:(\d+)\n*-->`)

// hasPlaceholder reports whether out holds placeholder i of kind (MATH or
// MERMAID), with or without its line padding.
func hasPlaceholder(out, kind string, i int) bool {
	return regexp.MustCompile(`<!--` + kind + `:` + strconv.Itoa(i) + `\n*-->`).MatchString(out)
}

func TestMathPreprocessor_InlineMath(t *testing.T) {
	m := newMathPreprocessor()
	out := m.Extract("A quadratic: $x^2 + y^2 = z^2$ done.")

	if len(m.exprs) != 1 {
		t.Fatalf("expected 1 expr, got %d: %#v", len(m.exprs), m.exprs)
	}
	if m.exprs[0].DisplayMode {
		t.Errorf("inline math should not be display mode")
	}
	if got := m.exprs[0].Expr; got != "x^2 + y^2 = z^2" {
		t.Errorf("expression = %q, want %q", got, "x^2 + y^2 = z^2")
	}
	if !hasPlaceholder(out, "MATH", 0) {
		t.Errorf("output missing placeholder: %q", out)
	}
	if strings.Contains(out, "$") {
		t.Errorf("output still contains $: %q", out)
	}
}

func TestMathPreprocessor_BlockMath(t *testing.T) {
	m := newMathPreprocessor()
	src := "Before.\n\n$$\na = b + c\n$$\n\nAfter."
	out := m.Extract(src)

	if len(m.exprs) != 1 {
		t.Fatalf("expected 1 expr, got %d: %#v", len(m.exprs), m.exprs)
	}
	if !m.exprs[0].DisplayMode {
		t.Errorf("block math should be display mode")
	}
	if got := m.exprs[0].Expr; got != "a = b + c" {
		t.Errorf("expression = %q, want %q", got, "a = b + c")
	}
	if !hasPlaceholder(out, "MATH", 0) {
		t.Errorf("output missing placeholder: %q", out)
	}
}

func TestMathPreprocessor_MultilineMatrix(t *testing.T) {
	// The canonical hard case: a multi-line matrix with \\ row separators.
	// Source-level preprocessing must capture this verbatim so goldmark
	// never sees (and mangles) the backslashes.
	m := newMathPreprocessor()
	matrix := `\begin{pmatrix} a & b \\ c & d \end{pmatrix}`
	src := "A matrix:\n\n$$\n" + matrix + "\n$$\n\nDone."
	out := m.Extract(src)

	if len(m.exprs) != 1 {
		t.Fatalf("expected 1 expr, got %d: %#v", len(m.exprs), m.exprs)
	}
	if !m.exprs[0].DisplayMode {
		t.Errorf("expected display mode")
	}
	if got := m.exprs[0].Expr; got != matrix {
		t.Errorf("matrix expression mangled:\n  got:  %q\n  want: %q", got, matrix)
	}
	if !strings.Contains(m.exprs[0].Expr, `\\`) {
		t.Errorf("row separators lost: %q", m.exprs[0].Expr)
	}
	if !hasPlaceholder(out, "MATH", 0) {
		t.Errorf("output missing placeholder: %q", out)
	}
}

func TestMathPreprocessor_FencedCodeProtected(t *testing.T) {
	m := newMathPreprocessor()
	src := "Some shell:\n\n```bash\necho $VAR\nexport $PATH\n```\n\nDone."
	out := m.Extract(src)

	if len(m.exprs) != 0 {
		t.Errorf("math regex should not touch fenced code: %#v", m.exprs)
	}
	if !strings.Contains(out, "echo $VAR") {
		t.Errorf("fenced code body lost: %q", out)
	}
	if !strings.Contains(out, "export $PATH") {
		t.Errorf("fenced code body lost: %q", out)
	}
}

func TestMathPreprocessor_InlineCodeProtected(t *testing.T) {
	m := newMathPreprocessor()
	src := "Set `$VAR` and then compute $y = 2x$."
	out := m.Extract(src)

	if len(m.exprs) != 1 {
		t.Fatalf("expected exactly 1 math expr (not the code one), got %d: %#v",
			len(m.exprs), m.exprs)
	}
	if m.exprs[0].Expr != "y = 2x" {
		t.Errorf("expression = %q, want %q", m.exprs[0].Expr, "y = 2x")
	}
	if !strings.Contains(out, "`$VAR`") {
		t.Errorf("inline code `$VAR` was not preserved: %q", out)
	}
}

func TestMathPreprocessor_MixedInlineAndBlock(t *testing.T) {
	m := newMathPreprocessor()
	src := "Inline $a+b$ then block:\n\n$$\nx = y\n$$\n\nAnd another $c$."
	out := m.Extract(src)

	if len(m.exprs) != 3 {
		t.Fatalf("expected 3 exprs, got %d: %#v", len(m.exprs), m.exprs)
	}

	// Block math is extracted first, then inline. Ordering within the exprs
	// slice is implementation detail; gather by expression text instead.
	byExpr := map[string]mathExpr{}
	for _, e := range m.exprs {
		byExpr[e.Expr] = e
	}
	if e, ok := byExpr["a+b"]; !ok || e.DisplayMode {
		t.Errorf("inline a+b missing or wrong mode: %+v", e)
	}
	if e, ok := byExpr["x = y"]; !ok || !e.DisplayMode {
		t.Errorf("block x=y missing or wrong mode: %+v", e)
	}
	if e, ok := byExpr["c"]; !ok || e.DisplayMode {
		t.Errorf("inline c missing or wrong mode: %+v", e)
	}

	count := len(placeholderRe.FindAllString(out, -1))
	if count != 3 {
		t.Errorf("expected 3 placeholders in output, got %d: %q", count, out)
	}
}

// mathRoundTripSrc is the document the old round-trip test extracted
// and then substituted by hand.
const mathRoundTripSrc = "Inline $a$ and block:\n\n$$\nb\n$$\n\nTrailing $c$."

// copiedSubstitution is that hand-rolled substitution: Extract, then
// strings.Replace of a fake span. It never calls Render or ReplaceAll.
func copiedSubstitution(src string) string {
	m := newMathPreprocessor()
	out := m.Extract(src)
	for i, p := range m.placeholders {
		out = strings.Replace(out, p, fmt.Sprintf("<span class=\"k-%d\">%s</span>", i, m.exprs[i].Expr), 1)
	}
	return out
}

// productMathSubstituted is the shipped substitution. KaTeX markup is
// present, and neither the extract placeholder nor the deferred stand-in
// remains. copiedSubstitution removes the placeholder and still fails
// this check.
func productMathSubstituted(html string) error {
	body := html
	if i := strings.Index(html, "<body"); i >= 0 {
		body = html[i:]
	}
	if strings.Contains(body, "<!--MATH:") {
		return fmt.Errorf("extract placeholder still in the page")
	}
	if strings.Contains(body, "vellum-deferred-math") {
		return fmt.Errorf("deferred stand-in still in the page")
	}
	if n := strings.Count(body, `class="katex"`); n != 3 {
		return fmt.Errorf("page has %d rendered math expressions, want 3", n)
	}
	if !strings.Contains(body, `<span class="katex-display"><span class="katex">`) {
		return fmt.Errorf("page has no rendered display math")
	}
	return nil
}

// 🎯T95: math placeholder substitution is done by Render, which calls
// ResolveFragments. The old test performed that substitution itself, so
// a broken product still passed.
func TestRender_SubstitutesMathPlaceholders(t *testing.T) {
	copied := copiedSubstitution(mathRoundTripSrc)
	if strings.Contains(copied, "<!--MATH:") {
		t.Fatal("negative control setup: copied substitution left a placeholder, so the old assertion would have failed")
	}
	if !strings.Contains(copied, "Inline ") || !strings.Contains(copied, "Trailing ") {
		t.Fatal("negative control setup: copied substitution lost the prose the old test checked")
	}
	if err := productMathSubstituted(copied); err == nil {
		t.Fatal("negative control: substitution copied into the test still counts as the product's")
	}

	testdeps.Need(t, "node")
	html, _, err := Render(context.Background(), []byte(mathRoundTripSrc), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := productMathSubstituted(html); err != nil {
		body := html
		if i := strings.Index(html, "<body"); i >= 0 {
			body = html[i:]
		}
		t.Fatalf("math substitution: %v\n%s", err, body)
	}
	body := html
	if i := strings.Index(html, "<body"); i >= 0 {
		body = html[i:]
	}
	if !strings.Contains(body, "Inline ") || !strings.Contains(body, "Trailing ") {
		t.Fatalf("surrounding text lost:\n%s", body)
	}
}

func TestMathPreprocessor_NoMath(t *testing.T) {
	m := newMathPreprocessor()
	src := "Just plain text with no dollar signs.\n\nAnd a second paragraph."
	out := m.Extract(src)
	if out != src {
		t.Errorf("Extract mutated dollar-free source:\n  in:  %q\n  out: %q", src, out)
	}
	if len(m.exprs) != 0 {
		t.Errorf("expected no exprs, got %d", len(m.exprs))
	}
}

// Defect hunt 2026-11-20 finding 4: a $ inside any form of CommonMark
// code stays in the code; it never becomes a math placeholder that
// goldmark then escapes into the code block's text.
func TestRender_MathLeavesEveryCodeFormAlone(t *testing.T) {
	for _, c := range []struct{ src, keep string }{
		{" ```\n $E = mc^2$\n ```\n", "$E = mc^2$"},
		{"~~~\n$E = mc^2$\n~~~\n", "$E = mc^2$"},
		{"    price is $5 and $10\n", "price is $5 and $10"},
		{"``$x$`` and `` $y$ ``\n", "$x$"},
		{"- item\n\n      cost $5 and $10\n", "cost $5 and $10"},
		{"> ~~~\n> $z$\n> ~~~\n", "$z$"},
	} {
		html, _, err := Render(context.Background(), []byte(c.src), &Options{Defer: true})
		if err != nil {
			t.Fatal(err)
		}
		body := html[strings.Index(html, "<body"):]
		if strings.Contains(body, "MATH:") || strings.Contains(body, "vellum-deferred") || !strings.Contains(body, c.keep) {
			t.Errorf("%q: code was rewritten:\n%s", c.src, body)
		}
	}
	// Math outside the code still renders.
	html, _, err := Render(context.Background(), []byte("~~~\n$a$\n~~~\n\nthen $b$\n"), &Options{Defer: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(html, "vellum-deferred-math") != 1 || !strings.Contains(html, ">b</span>") {
		t.Errorf("math after code lost:\n%s", html[strings.Index(html, "<body"):])
	}
	testCodeFormDollarsInHTML(t)
}

func TestRender_DisplayMathNextToCode(t *testing.T) {
	testdeps.Need(t, "node")
	src := "$$\na=1\n$$\n```\n$x$\n$$\n```\n" +
		"$$\n~~~\n$y$\n~~~\n$$\n$$\nb=2\n$$\n"
	rendered, _, err := Render(context.Background(), []byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	body := rendered[strings.Index(rendered, "<body"):]
	if strings.Count(body, `<div class="katex-display">`) != 2 ||
		strings.Count(body, `class="katex"`) != 2 || strings.Contains(body, `class="katex-error"`) {
		t.Fatalf("display math lost or malformed:\n%s", body)
	}
	code := codeElementTexts(body)
	if !mdmath.PayloadHeld(code, "$x$") || !mdmath.PayloadHeld(code, "$$") || !mdmath.PayloadHeld(code, "$y$") {
		t.Fatalf("dollars lost from code: %q", code)
	}
}

// Code is no longer swapped out for <!--CODE:n--> sentinels and searched
// for afterwards, so a document that contains that text keeps it where
// it was (defect hunt 2026-11-20 finding 8, first case).
func TestMathPreprocessor_CodeSentinelTextIsJustText(t *testing.T) {
	m := newMathPreprocessor()
	src := "<!--CODE:0-->\n\n`secret` and $x$\n"
	out := m.Extract(src)
	if !strings.HasPrefix(out, "<!--CODE:0-->\n\n`secret` and <!--MATH:0-->") {
		t.Fatalf("sentinel-shaped text moved: %q", out)
	}
}
