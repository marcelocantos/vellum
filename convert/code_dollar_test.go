// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/marcelocantos/vellum/internal/mdmath"
	"github.com/marcelocantos/vellum/internal/testdeps"
)

func testCodeFormDollarsInHTML(t *testing.T) {
	t.Helper()
	// The swallowed form: KaTeX's error quotes the fence, so the dollars
	// are on the page but not inside code.
	quoted := `<div class="katex-display"><span class="katex-error">` + "```\n$x$\n```" + `</span></div>`
	if mdmath.PayloadHeld(codeElementTexts(quoted), "$x$") {
		t.Fatal("negative control: a math error that quotes $x$ still counts as code")
	}

	for _, f := range mdmath.CodeForms() {
		t.Run(f.Name, func(t *testing.T) {
			html, _, err := Render(context.Background(), []byte(f.Src), &Options{Defer: true})
			if err != nil {
				t.Fatal(err)
			}
			if !mdmath.PayloadHeld(codeElementTexts(html), f.Payload) {
				body := html
				if i := strings.Index(html, "<body"); i >= 0 {
					body = html[i:]
				}
				t.Fatalf("%q not in code:\n%s", f.Payload, body)
			}
			if strings.Count(html, "vellum-deferred-math") != 1 || !strings.Contains(html, ">y</span>") {
				t.Fatalf("math outside code missing:\n%s", html[strings.Index(html, "<body"):])
			}
		})
	}
}

// The PDF is the HTML page on paper. One document of every row: the
// dollars are still in the text, and the fence markers are not, which is
// what a math error prints when it quotes the source instead of letting
// the code render.
func TestConvert_CodeFormDollarsSurvivePDF(t *testing.T) {
	testdeps.Need(t, "pdftotext")
	src, _ := mdmath.JoinedCodeForms()
	for _, backend := range backends(t) {
		t.Run(backend, func(t *testing.T) {
			dir := t.TempDir()
			in := filepath.Join(dir, "code.md")
			out := filepath.Join(dir, "code.pdf")
			if err := os.WriteFile(in, []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := Convert(context.Background(), in, out, &Options{Backend: backend}); err != nil {
				t.Fatal(err)
			}
			txt := filepath.Join(dir, "code.txt")
			if o, err := exec.Command("pdftotext", "-raw", out, txt).CombinedOutput(); err != nil {
				t.Fatalf("pdftotext: %v: %s", err, o)
			}
			got, err := os.ReadFile(txt)
			if err != nil {
				t.Fatal(err)
			}
			text := string(got)
			for _, p := range []string{"$x$", "$$"} {
				if !strings.Contains(text, p) {
					t.Errorf("PDF missing %q:\n%s", p, text)
				}
			}
			if strings.Contains(text, "`") || strings.Contains(text, "~~~") {
				t.Fatalf("PDF shows code syntax, so math quoted the source:\n%s", text)
			}
		})
	}
}

func codeElementTexts(s string) []string {
	root, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return nil
	}
	var out []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "code" {
			out = append(out, htmlText(n))
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}

func htmlText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}
