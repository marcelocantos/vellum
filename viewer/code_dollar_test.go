// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package viewer

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/marcelocantos/vellum/internal/mdmath"
)

// The viewer serves the same render as the page: dollars stay in code
// elements, and a math placeholder still exists for the $y$ outside them.
func TestView_CodeFormDollarsStayInCode(t *testing.T) {
	src, forms := mdmath.JoinedCodeForms()
	dir := t.TempDir()
	path := filepath.Join(dir, "code.md")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Server{CacheDir: filepath.Join(dir, "cache"), Roots: []string{dir}}
	ts := startTestServer(t, s)

	resp, err := http.Get(ViewURL(ts.URL, path))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", resp.StatusCode, body)
	}
	page := string(body)
	texts := viewCodeTexts(page)
	want := map[string]int{}
	for _, f := range forms {
		want[f.Payload]++
	}
	got := map[string]int{}
	for _, text := range texts {
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if _, ok := want[line]; ok {
				got[line]++
			}
		}
	}
	for p, n := range want {
		if got[p] != n {
			t.Errorf("%q in code %d times, want %d\n%s", p, got[p], n, page)
		}
	}
	if !strings.Contains(page, "vellum-deferred-math") || !strings.Contains(page, ">y</span>") {
		t.Fatalf("math outside code missing from the viewer page")
	}
}

func viewCodeTexts(s string) []string {
	root, err := html.Parse(strings.NewReader(s))
	if err != nil {
		return nil
	}
	var out []string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "code" {
			var b strings.Builder
			var text func(*html.Node)
			text = func(n *html.Node) {
				if n.Type == html.TextNode {
					b.WriteString(n.Data)
				}
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					text(c)
				}
			}
			text(n)
			out = append(out, b.String())
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return out
}
