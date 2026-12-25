// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const emailSample = `---
title: Not shown
---

# Title

Some **bold**, *italic*, ~~struck~~, ` + "`code`" + ` and a [link](https://example.com/a?b=1&c=2).

## Lists

- one
- two
  - nested

1. first
2. second

- [x] done
- [ ] open

| Name | Count |
|:-----|------:|
| a    |     1 |
| bb   |    22 |

> quoted
> text

` + "```go\nfunc main() {}\n```" + `

Line one  
line two

---

Note.[^1]

[^1]: The footnote.

<style>p { color: red }</style>
<script>alert(1)</script>
<p class="x" id="y" style="position:fixed" onclick="x()">raw</p>
`

// gmailProperties are the CSS properties the mail body may use: ones Gmail
// keeps on an inline style attribute, on the web and in the Android app.
// A new property in emailStyles must be checked against Gmail before it
// is added here.
var gmailProperties = map[string]bool{
	"font-family": true, "font-size": true, "font-weight": true, "font-style": true,
	"line-height": true, "color": true, "background-color": true,
	"margin": true, "margin-top": true, "margin-bottom": true, "padding": true,
	"border": true, "border-left": true, "border-top": true, "border-radius": true,
	"border-collapse": true, "text-align": true, "text-decoration": true,
	"vertical-align": true, "white-space": true, "word-wrap": true,
	"list-style-type": true, "max-width": true, "height": true,
}

func renderEmailT(t *testing.T, src, baseDir string) (*Email, []string) {
	t.Helper()
	mail, notes, err := RenderEmail([]byte(src), baseDir)
	if err != nil {
		t.Fatalf("RenderEmail: %v", err)
	}
	return mail, notes
}

// elements returns every element of the fragment, the wrapper first.
func elements(t *testing.T, fragment string) []*nethtml.Node {
	t.Helper()
	nodes, err := nethtml.ParseFragment(strings.NewReader(fragment), &nethtml.Node{
		Type: nethtml.ElementNode, Data: "body", DataAtom: atom.Body,
	})
	if err != nil {
		t.Fatal(err)
	}
	var out []*nethtml.Node
	var walk func(*nethtml.Node)
	walk = func(n *nethtml.Node) {
		if n.Type == nethtml.ElementNode {
			out = append(out, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	return out
}

// TestEmailIsABodyFragmentWithInlineStylesOnly is the Gmail contract:
// one <div>, nothing a mail client strips, and only styles it keeps.
func TestEmailIsABodyFragmentWithInlineStylesOnly(t *testing.T) {
	mail, notes := renderEmailT(t, emailSample, "")
	if len(notes) != 0 {
		t.Errorf("notes for a document a mail can carry whole: %q", notes)
	}
	h := mail.HTML
	if !strings.HasPrefix(h, `<div style="`) || !strings.HasSuffix(h, "</div>\n") {
		t.Errorf("not a single <div> fragment:\n%s", h)
	}
	for _, banned := range []string{
		"<style", "<script", "<html", "<head", "<body", "<!DOCTYPE", "<link", "<meta",
		"class=", " id=", "onclick", "@media", "@page", "position", "alert(1)", "Not shown",
	} {
		if strings.Contains(strings.ToLower(h), strings.ToLower(banned)) {
			t.Errorf("mail body contains %q", banned)
		}
	}

	els := elements(t, h)
	if els[0].DataAtom != atom.Div || els[0].NextSibling != nil && strings.TrimSpace(els[0].NextSibling.Data) != "" {
		t.Errorf("fragment has more than its wrapper at the top level")
	}
	styled := map[atom.Atom]bool{}
	for _, el := range els {
		for _, a := range el.Attr {
			switch a.Key {
			case "style":
				styled[el.DataAtom] = true
				for decl := range strings.SplitSeq(a.Val, ";") {
					prop, val, ok := strings.Cut(decl, ":")
					if !ok || strings.TrimSpace(val) == "" {
						t.Errorf("<%s> has a malformed declaration %q in %q", el.Data, decl, a.Val)
						continue
					}
					if !gmailProperties[prop] {
						t.Errorf("<%s> uses %q, which is not on the list Gmail keeps", el.Data, prop)
					}
					if strings.ContainsAny(val, `"'`) || strings.Contains(val, "url(") {
						t.Errorf("<%s> style value %q has a quote or url()", el.Data, val)
					}
				}
			case "href", "src", "alt", "width", "height", "start", "align",
				"cellspacing", "cellpadding", "colspan", "rowspan":
			default:
				t.Errorf("<%s> carries attribute %q", el.Data, a.Key)
			}
		}
	}
	// Every element whose look a mail client would otherwise choose.
	for _, want := range []atom.Atom{
		atom.H1, atom.H2, atom.P, atom.A, atom.Ul, atom.Ol, atom.Li, atom.Table,
		atom.Th, atom.Td, atom.Blockquote, atom.Pre, atom.Code, atom.Hr,
	} {
		if !styled[want] {
			t.Errorf("no inline style on <%s>", want)
		}
	}

	for _, want := range []string{
		"<strong>bold</strong>", "<em>italic</em>", "<del>struck</del>",
		`<a href="https://example.com/a?b=1&amp;c=2" style="`,
		"text-align:right", "☑ done", "☐ open", "<sup>[1]</sup>", "raw</p>",
		"margin:24px 0 12px;margin-top:0\">Title</h1>",
	} {
		if !strings.Contains(h, want) {
			t.Errorf("mail body lacks %q\n%s", want, h)
		}
	}
	// A code block's <code> must not take the inline-code chip.
	if m := regexp.MustCompile(`<pre [^>]*><code style="([^"]*)"`).FindStringSubmatch(h); m == nil || strings.Contains(m[1], "background") {
		t.Errorf("code block <code> style: %v", m)
	}
}

func TestEmailPlainTextAlternative(t *testing.T) {
	mail, _ := renderEmailT(t, emailSample, "")
	want := `Title
=====

Some bold, italic, struck, code and a link (https://example.com/a?b=1&c=2).

Lists
-----

- one
- two
  - nested

1. first
2. second

- [x] done
- [ ] open

Name | Count
-----+------
a    | 1
bb   | 22

> quoted text

    func main() {}

Line one
line two

----------------------------------------

Note.[1]

raw

----------------------------------------

1. The footnote.
`
	if mail.Text != want {
		t.Errorf("plain text:\n%s\nwant:\n%s", mail.Text, want)
	}
	if strings.ContainsAny(mail.Text, "<>") && strings.Contains(mail.Text, "</") {
		t.Errorf("plain text carries markup:\n%s", mail.Text)
	}
}

// onePixelPNG is a valid image; only its bytes and extension matter here.
var onePixelPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89")

func TestEmailImages(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "img"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"img/a b.png", "img/pic.svg", "img/notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), onePixelPNG, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	src := `![first](img/a%20b.png) and again ![again](img/a%20b.png)

![web](https://example.com/x.png)

![vector](img/pic.svg) ![gone](img/missing.png) ![text](img/notes.txt)

![](data:image/png;base64,iVBORw0KGgo=)
`
	mail, notes := renderEmailT(t, src, dir)

	if len(mail.Attachments) != 1 {
		t.Fatalf("attachments = %+v, want the one PNG once", mail.Attachments)
	}
	att := mail.Attachments[0]
	if att.Path != filepath.Join(dir, "img", "a b.png") || att.ContentType != "image/png" || att.Filename != "a b.png" {
		t.Errorf("attachment = %+v", att)
	}
	if !regexp.MustCompile(`^img-[0-9a-f]{16}@vellum$`).MatchString(att.CID) {
		t.Errorf("cid = %q", att.CID)
	}
	if n := strings.Count(mail.HTML, `src="cid:`+att.CID+`"`); n != 2 {
		t.Errorf("%d references to the attachment, want 2\n%s", n, mail.HTML)
	}
	if !strings.Contains(mail.HTML, `src="https://example.com/x.png"`) {
		t.Errorf("web image was not left alone\n%s", mail.HTML)
	}
	// Nothing a mail client cannot load stays as an <img>.
	if n := strings.Count(mail.HTML, "<img"); n != 3 {
		t.Errorf("%d <img>, want 3\n%s", n, mail.HTML)
	}
	for _, alt := range []string{"[image: vector]", "[image: gone]", "[image: text]", "[image]"} {
		if !strings.Contains(mail.HTML, alt) {
			t.Errorf("no %q stand-in\n%s", alt, mail.HTML)
		}
	}
	joined := strings.Join(notes, "\n")
	for _, want := range []string{"SVG", "missing.png", "notes.txt", "data: image"} {
		if !strings.Contains(joined, want) {
			t.Errorf("notes do not mention %q:\n%s", want, joined)
		}
	}
	if len(notes) != 4 {
		t.Errorf("%d notes, want 4:\n%s", len(notes), joined)
	}

	// Same document, same ids: a retry attaches the same parts.
	again, _ := renderEmailT(t, src, dir)
	if again.HTML != mail.HTML {
		t.Errorf("second render differs")
	}

	// With no source file a relative image cannot be found, and says so.
	mail, notes = renderEmailT(t, "![rel](img/a%20b.png)", "")
	if len(mail.Attachments) != 0 || len(notes) != 1 || !strings.Contains(notes[0], "relative path") {
		t.Errorf("relative image without a base: attachments %+v notes %q", mail.Attachments, notes)
	}
}

func TestEmailReportsWhatAMailCannotCarry(t *testing.T) {
	src := "Inline $a_b + c_d$ here.\n\n$$\nx^2\n$$\n\n```mermaid\ngraph TD; A-->B;\n```\n\n" +
		"See [the notes](notes.md) and [top](#title).\n"
	mail, notes := renderEmailT(t, src, "")
	for _, want := range []string{"$a_b + c_d$</code>", "$$x^2$$</code>", "graph TD; A--&gt;B;</code></pre>", "the notes", "top"} {
		if !strings.Contains(mail.HTML, want) {
			t.Errorf("mail body lacks %q\n%s", want, mail.HTML)
		}
	}
	if strings.Contains(mail.HTML, "<a ") || strings.Contains(mail.HTML, "vellum-") || strings.Contains(mail.HTML, "data-") {
		t.Errorf("dead link or placeholder markup left in the body\n%s", mail.HTML)
	}
	joined := strings.Join(notes, "\n")
	for _, want := range []string{"2 math", "1 Mermaid", `"notes.md"`} {
		if !strings.Contains(joined, want) {
			t.Errorf("notes do not mention %q:\n%s", want, joined)
		}
	}
	if len(notes) != 3 {
		t.Errorf("%d notes, want 3 (an in-page link is dropped silently):\n%s", len(notes), joined)
	}
}

// A mail shows no inline SVG and follows only web, mail and phone links:
// the rest becomes readable text, and is reported.
func TestEmailReplacesWhatAMailCannotShowOrFollow(t *testing.T) {
	mail, notes := renderEmailT(t, "Chart: <svg viewBox=\"0 0 10 10\"><title>Sales</title>"+
		"<style>.a{fill:red}</style><rect width=\"9\" height=\"9\"/></svg>\n\n"+
		"[disk](file:///Users/a/x.pdf) [host](//example.com/p) [app](slack://c) <a href=\"obsidian://o\">note</a>\n\n"+
		"[w](https://example.com) [h](HTTP://example.com) [m](mailto:a@example.com) [t](tel:+1234)\n", "")
	for _, el := range elements(t, mail.HTML) {
		if el.Data == "svg" || el.Data == "rect" {
			t.Errorf("<%s> is in the mail:\n%s", el.Data, mail.HTML)
		}
	}
	links := 0
	for _, el := range elements(t, mail.HTML) {
		if el.Data == "a" {
			links++
		}
	}
	if links != 4 {
		t.Errorf("%d links, want the web, mail and phone ones only:\n%s", links, mail.HTML)
	}
	for _, part := range []string{mail.HTML, mail.Text} {
		if !strings.Contains(part, "[image: Sales]") || strings.Contains(part, "fill:red") {
			t.Errorf("the SVG has no readable placeholder:\n%s", part)
		}
		for _, dead := range []string{"file:", "//example.com/p)", "slack:", "obsidian:"} {
			if strings.Contains(part, dead) {
				t.Errorf("%q survives in:\n%s", dead, part)
			}
		}
		for _, label := range []string{"disk", "host", "app", "note"} {
			if !strings.Contains(part, label) {
				t.Errorf("the text of link %q is lost:\n%s", label, part)
			}
		}
	}
	joined := strings.Join(notes, "\n")
	for _, want := range []string{"inline SVG", `"file:///Users/a/x.pdf"`, `"//example.com/p"`, `"slack://c"`, `"obsidian://o"`} {
		if !strings.Contains(joined, want) {
			t.Errorf("notes do not mention %s:\n%s", want, joined)
		}
	}
	if len(notes) != 5 {
		t.Errorf("%d notes, want 5:\n%s", len(notes), joined)
	}
}

// Every link the sanitiser strips is reported, including one url.Parse
// cannot read, and a web address with a stray % is still a web address.
func TestEmailReportsEveryLinkItDrops(t *testing.T) {
	mail, notes := renderEmailT(t, `<a href="slack://channel?x=%zz#%zz">chat</a> `+
		`<a href="javascript:alert(1)">run</a> <a href="https://example.com/100%">sale</a>`+"\n", "")
	if !strings.Contains(mail.HTML, `href="https://example.com/100%`) {
		t.Errorf("the web link is lost:\n%s", mail.HTML)
	}
	joined := strings.Join(notes, "\n")
	for _, want := range []string{`"slack://channel?x=%zz#%zz" cannot be followed`, `"javascript:alert(1)" would run a script`} {
		if !strings.Contains(joined, want) {
			t.Errorf("notes do not mention %s:\n%s", want, joined)
		}
	}
	if len(notes) != 2 {
		t.Errorf("%d notes, want 2:\n%s", len(notes), joined)
	}
}

// The same bytes under two names, in one document or across a batch, are
// one MIME part: a repeated Content-ID is not a valid message.
func TestRunEmailAttachesIdenticalImagesOnce(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"a.png": string(onePixelPNG), "b.png": string(onePixelPNG),
		"one.md": "![a](a.png) ![b](b.png)\n", "two.md": "![b](b.png)\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res, err := Run(t.Context(), &Request{
		From: Endpoint{Media: MediaFile, Paths: []string{filepath.Join(dir, "one.md"), filepath.Join(dir, "two.md")}},
		To:   Endpoint{Media: MediaFile, Format: "email"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Attachments) != 1 || res.Text != "" {
		t.Errorf("attachments = %+v, text = %q", res.Attachments, res.Text)
	}
	mail, _ := renderEmailT(t, "![a](a.png) ![b](b.png)\n", dir)
	if len(mail.Attachments) != 1 || strings.Count(mail.HTML, "cid:"+mail.Attachments[0].CID) != 2 {
		t.Errorf("attachments = %+v for\n%s", mail.Attachments, mail.HTML)
	}
}

func TestRunEmailKeepsItsSource(t *testing.T) {
	src := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(src, []byte("# Hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Run(t.Context(), &Request{
		From: Endpoint{Media: MediaFile, Path: src, Format: "markdown"},
		To:   Endpoint{Media: MediaFile, Format: "email", Path: strings.TrimSuffix(src, ".txt") + ".html"},
	})
	if err == nil || !strings.Contains(err.Error(), "over its source") {
		t.Errorf("err = %v", err)
	}
	if got, _ := os.ReadFile(src); string(got) != "# Hi\n" {
		t.Errorf("the source now reads %q", got)
	}
}

func TestRunEmail(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	src := filepath.Join(dir, "note.md")
	if err := os.WriteFile(src, []byte("# Hi\n\n![p](p.png)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "p.png"), onePixelPNG, 0o644); err != nil {
		t.Fatal(err)
	}

	t.Run("content", func(t *testing.T) {
		res, err := Run(ctx, &Request{
			From: Endpoint{Media: MediaContent, Content: "# Hi\n\n**there**\n"},
			To:   Endpoint{Media: MediaContent, Format: "email"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if res.ToFormat != FormatEmail || !strings.HasPrefix(res.Content, `<div style="`) ||
			res.Text != "Hi\n==\n\nthere\n" || len(res.Paths) != 0 {
			t.Errorf("result = %+v", res)
		}
	})

	t.Run("file", func(t *testing.T) {
		res, err := Run(ctx, &Request{
			From: Endpoint{Media: MediaFile, Path: src},
			To:   Endpoint{Media: MediaFile, Format: "email"},
		})
		if err != nil {
			t.Fatal(err)
		}
		htmlPath, textPath := filepath.Join(dir, "note.email.html"), filepath.Join(dir, "note.email.txt")
		if len(res.Paths) != 2 || res.Paths[0] != htmlPath || res.Paths[1] != textPath {
			t.Fatalf("paths = %q", res.Paths)
		}
		html, _ := os.ReadFile(htmlPath)
		text, _ := os.ReadFile(textPath)
		if len(res.Attachments) != 1 || !strings.Contains(string(html), "cid:"+res.Attachments[0].CID) {
			t.Errorf("attachments %+v not referenced by\n%s", res.Attachments, html)
		}
		if string(text) != res.Text || res.Text != "Hi\n==\n\n[image: p]\n" {
			t.Errorf("text file %q, result text %q", text, res.Text)
		}
		if res.Content != "" {
			t.Errorf("file sink returned content")
		}
	})

	t.Run("notes are a soft error that keeps the output", func(t *testing.T) {
		res, err := Run(ctx, &Request{
			From: Endpoint{Media: MediaContent, Content: "![x](gone.png)\n"},
			To:   Endpoint{Media: MediaContent, Format: "email"},
		})
		var soft *SoftError
		if !errors.As(err, &soft) || res == nil || !strings.Contains(res.Content, "[image: x]") || len(res.Errors) != 1 {
			t.Errorf("err = %v, result = %+v", err, res)
		}
	})

	t.Run("refused", func(t *testing.T) {
		for _, tc := range []struct {
			to   Endpoint
			want string
		}{
			{Endpoint{Media: MediaClipboard, Format: "email"}, "needs to.media content or file"},
			{Endpoint{Media: MediaFileReference, Format: "email", Path: filepath.Join(dir, "x.html")}, "needs to.media content or file"},
			{Endpoint{Media: MediaFile, Format: "email", Path: filepath.Join(dir, "x.txt")}, "must name the HTML file"},
			{Endpoint{Media: MediaFile, Format: "email", Path: filepath.Join(dir, "x.TXT")}, "must name the HTML file"},
		} {
			_, err := Run(ctx, &Request{From: Endpoint{Media: MediaFile, Path: src}, To: tc.to})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("to %+v: err = %v, want %q", tc.to, err, tc.want)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "x.txt")); err == nil {
			t.Errorf("a refused request wrote x.txt")
		}
	})
}
