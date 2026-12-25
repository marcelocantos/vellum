// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

package convert

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yuin/goldmark"
	meta "github.com/yuin/goldmark-meta"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/renderer/html"
	nethtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/marcelocantos/vellum/internal/safehtml"
)

// FormatEmail is the mail-body sink: an HTML fragment styled with inline
// style attributes only, a plain-text alternative, and local images as
// inline (cid) attachments. See RenderEmail.
const FormatEmail = "email"

// Email is a Markdown document rendered for a mail message.
type Email struct {
	// HTML is the text/html part: a single <div>, not a page. Every style
	// is an inline style attribute. It has no <style>, <script>, <head>,
	// class or id, because mail clients (Gmail first) drop or ignore them.
	HTML string
	// Text is the text/plain part of the same multipart/alternative.
	Text string
	// Attachments are the local images HTML shows. Each must be attached
	// to the message inline with its Content-ID, or the image is broken.
	Attachments []Attachment
}

// Attachment is one inline image of an Email. HTML refers to it as
// src="cid:<CID>"; the MIME part needs "Content-ID: <CID>" (in angle
// brackets) and "Content-Disposition: inline".
type Attachment struct {
	CID         string
	Path        string // absolute path of the image file
	ContentType string
	Filename    string
}

// emailMD is the Markdown renderer for mail. It differs from md (pages)
// where a mail client would drop the result: no heading ids, and no
// syntax highlighting, which arrives as classes a mail client ignores.
var emailMD = goldmark.New(
	goldmark.WithExtensions(
		extension.GFM,
		extension.Footnote,
		extension.DefinitionList,
		extension.Typographer,
		meta.Meta,
	),
	goldmark.WithRendererOptions(html.WithUnsafe()),
)

// Inline styles. Only properties Gmail keeps (web and Android): fonts,
// sizes, margins, padding, borders, background colours. Font names are
// unquoted so the style attribute needs no escaped quotes. Body text has
// no colour of its own, so a client's dark mode stays readable.
const (
	emailSans   = "-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,Helvetica,Arial,sans-serif"
	emailMono   = "ui-monospace,SFMono-Regular,Menlo,Consolas,Liberation Mono,monospace"
	emailBorder = "#d0d7de"
	emailMuted  = "#59636e"
	emailCodeBg = "#f6f8fa"

	emailWrapperStyle = "font-family:" + emailSans + ";font-size:14px;line-height:1.5"
	emailCodeStyle    = "font-family:" + emailMono + ";font-size:0.9em;background-color:#eff1f3;padding:1px 4px;border-radius:4px"
	emailMissingStyle = "color:" + emailMuted + ";font-style:italic"
)

var emailStyles = map[atom.Atom]string{
	atom.H1:         "font-size:1.6em;font-weight:bold;line-height:1.25;margin:24px 0 12px",
	atom.H2:         "font-size:1.35em;font-weight:bold;line-height:1.25;margin:24px 0 12px",
	atom.H3:         "font-size:1.15em;font-weight:bold;line-height:1.25;margin:20px 0 8px",
	atom.H4:         "font-size:1em;font-weight:bold;line-height:1.25;margin:16px 0 8px",
	atom.H5:         "font-size:0.9em;font-weight:bold;line-height:1.25;margin:16px 0 8px",
	atom.H6:         "font-size:0.85em;font-weight:bold;line-height:1.25;margin:16px 0 8px;color:" + emailMuted,
	atom.P:          "margin:0 0 12px",
	atom.A:          "color:#0969da;text-decoration:underline",
	atom.Ul:         "margin:0 0 12px;padding:0 0 0 28px",
	atom.Ol:         "margin:0 0 12px;padding:0 0 0 28px",
	atom.Li:         "margin:0 0 4px",
	atom.Blockquote: "margin:0 0 12px;padding:0 0 0 12px;border-left:3px solid " + emailBorder + ";color:" + emailMuted,
	atom.Pre: "font-family:" + emailMono + ";font-size:13px;line-height:1.45;background-color:" + emailCodeBg +
		";border:1px solid " + emailBorder + ";border-radius:6px;padding:12px;margin:0 0 12px;" +
		// Wrap long lines: a phone mail client cannot scroll a block sideways.
		"white-space:pre-wrap;word-wrap:break-word",
	atom.Code:  emailCodeStyle,
	atom.Kbd:   emailCodeStyle,
	atom.Table: "border-collapse:collapse;margin:0 0 12px",
	atom.Th:    "border:1px solid " + emailBorder + ";padding:6px 12px;font-weight:bold;background-color:" + emailCodeBg,
	atom.Td:    "border:1px solid " + emailBorder + ";padding:6px 12px;vertical-align:top",
	atom.Hr:    "border:0;border-top:1px solid " + emailBorder + ";height:0;margin:20px 0",
	atom.Img:   "max-width:100%;height:auto",
	atom.Dt:    "font-weight:bold;margin:12px 0 0",
	atom.Dd:    "margin:0 0 8px 20px",
}

// emailImageTypes are the image files a mail client shows inline. SVG is
// absent on purpose: Gmail and Outlook do not draw it.
var emailImageTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
}

// RenderEmail renders Markdown as a mail body. baseDir resolves relative
// image paths; pass "" when the source has no file (relative images are
// then reported and replaced by their alt text).
//
// notes lists what the mail cannot carry as written, each one already
// degraded to something readable: math and Mermaid kept as source,
// images that could not be attached, links that only work beside the
// source file. An empty notes means the mail shows the whole document.
func RenderEmail(src []byte, baseDir string) (mail *Email, notes []string, err error) {
	math := newMathPreprocessor()
	mermaid := newMermaidPreprocessor(MermaidSVG)
	processed := mermaid.Extract(math.Extract(strings.TrimPrefix(string(src), utf8BOM)))

	var buf bytes.Buffer
	if err := emailMD.Convert([]byte(processed), &buf); err != nil {
		return nil, nil, fmt.Errorf("rendering markdown: %w", err)
	}
	// The document's own HTML goes through the viewer's allow-list first:
	// no script, no <style>, no positioning. Placeholders are added after,
	// as Render does, so only the document's markup is filtered.
	raw := buf.String()
	body := mermaid.deferAll(math.deferAll(safehtml.Document(raw)))

	nodes, err := nethtml.ParseFragment(strings.NewReader(body), &nethtml.Node{
		Type: nethtml.ElementNode, Data: "body", DataAtom: atom.Body,
	})
	if err != nil {
		return nil, nil, fmt.Errorf("parsing rendered markdown: %w", err)
	}
	root := &nethtml.Node{Type: nethtml.ElementNode, Data: "div", DataAtom: atom.Div}
	for _, n := range nodes {
		root.AppendChild(n)
	}

	e := &emailRenderer{baseDir: baseDir, cids: map[string]string{}}
	e.noteDroppedLinks(raw)
	e.normalise(root)
	text := emailText(root)
	e.style(root, false)
	if first := firstElementChild(root); first != nil {
		setStyle(first, strings.TrimSuffix(getAttr(first, "style")+";margin-top:0", ";"))
	}
	root.Attr = []nethtml.Attribute{{Key: "style", Val: emailWrapperStyle}}

	var out bytes.Buffer
	if err := nethtml.Render(&out, root); err != nil {
		return nil, nil, fmt.Errorf("rendering mail body: %w", err)
	}
	if n := len(math.exprs); n > 0 {
		e.note("%d math expression(s) left as LaTeX source: mail clients cannot show KaTeX", n)
	}
	if n := len(mermaid.diagrams); n > 0 {
		e.note("%d Mermaid diagram(s) left as source: render the diagram to a PNG and reference that image to show it", n)
	}
	return &Email{HTML: out.String() + "\n", Text: text, Attachments: e.attachments}, e.notes, nil
}

type emailRenderer struct {
	baseDir     string
	attachments []Attachment
	cids        map[string]string // absolute path → cid
	notes       []string
}

func (e *emailRenderer) note(format string, args ...any) {
	e.notes = append(e.notes, "email: "+fmt.Sprintf(format, args...))
}

// mailSchemes are the link schemes a mail recipient can follow.
var mailSchemes = map[string]bool{"http": true, "https": true, "mailto": true, "tel": true}

// noteDroppedLinks reports the links in the unsanitised markup whose
// address the allow-list removes (slack:, javascript: …): the tree
// normalise sees no longer says they were links. file: stays on that list,
// so normalise reports it itself.
func (e *emailRenderer) noteDroppedLinks(raw string) {
	z := nethtml.NewTokenizer(strings.NewReader(raw))
	for {
		tt := z.Next()
		if tt == nethtml.ErrorToken {
			return
		}
		if tt != nethtml.StartTagToken && tt != nethtml.SelfClosingTagToken {
			continue
		}
		tok := z.Token()
		if tok.DataAtom != atom.A {
			continue
		}
		for _, a := range tok.Attr {
			if a.Key != "href" || safehtml.LinkAllowed(a.Val) {
				continue
			}
			switch safehtml.Scheme(a.Val) {
			case "javascript", "vbscript":
				e.note("link %q would run a script, which no mail allows; its text is kept without the link", a.Val)
			default:
				e.noteDeadLink(a.Val)
			}
		}
	}
}

func (e *emailRenderer) noteDeadLink(href string) {
	e.note("link %q cannot be followed from a mail (only http, https, mailto and tel can); its text is kept without the link", href)
}

// normalise rewrites what no mail client can use into plain markup, so
// the HTML and the plain-text part are built from the same tree: math and
// Mermaid placeholders become their source, task checkboxes become box
// characters, and links to places inside the document lose their anchor.
func (e *emailRenderer) normalise(n *nethtml.Node) {
	var next *nethtml.Node
	for c := n.FirstChild; c != nil; c = next {
		next = c.NextSibling
		if c.Type == nethtml.CommentNode {
			n.RemoveChild(c)
			continue
		}
		if c.Type != nethtml.ElementNode {
			continue
		}
		class := getAttr(c, "class")
		switch {
		case c.Namespace == "svg" && c.Data == "svg":
			// Gmail and Outlook draw no inline SVG, and its text and
			// stylesheet would arrive as loose words.
			e.note("an inline SVG is not shown by mail clients; convert it to PNG and reference that file")
			span := elem(atom.Span, "span")
			span.AppendChild(textNode(svgLabel(c)))
			span.Attr = []nethtml.Attribute{{Key: emailMissingAttr, Val: "1"}}
			n.InsertBefore(span, c)
			n.RemoveChild(c)
			continue
		case hasAttr(c, deferredAttr) && strings.Contains(class, deferredClass+"-mermaid"):
			// <div placeholder><pre>source</pre></div> → <pre><code>source</code></pre>
			pre := elem(atom.Pre, "pre")
			code := elem(atom.Code, "code")
			code.AppendChild(textNode(nodeText(c)))
			pre.AppendChild(code)
			n.InsertBefore(pre, c)
			n.RemoveChild(c)
			continue
		case hasAttr(c, deferredAttr) && strings.Contains(class, deferredClass+"-math"):
			delim := "$"
			if n.DataAtom == atom.Div && strings.Contains(getAttr(n, "class"), "katex-display") {
				delim = "$$"
			}
			code := elem(atom.Code, "code")
			code.AppendChild(textNode(delim + nodeText(c) + delim))
			n.InsertBefore(code, c)
			n.RemoveChild(c)
			continue
		case c.DataAtom == atom.Input:
			box := "☐ "
			if hasAttr(c, "checked") {
				box = "☑ "
			}
			if n.DataAtom == atom.Li || (n.DataAtom == atom.P && n.Parent != nil && n.Parent.DataAtom == atom.Li) {
				li := n
				if li.DataAtom != atom.Li {
					li = n.Parent
				}
				li.Attr = append(li.Attr, nethtml.Attribute{Key: emailTaskAttr, Val: "1"})
			}
			// goldmark writes a space after the box; the character brings its own.
			if next != nil && next.Type == nethtml.TextNode {
				next.Data = strings.TrimLeft(next.Data, " ")
			}
			n.InsertBefore(textNode(box), c)
			n.RemoveChild(c)
			continue
		case c.DataAtom == atom.A:
			href := strings.TrimSpace(getAttr(c, "href"))
			switch {
			case strings.Contains(class, "footnote-backref"):
				n.RemoveChild(c)
				continue
			case strings.Contains(class, "footnote-ref"):
				ref := textNode("[" + nodeText(c) + "]")
				n.InsertBefore(ref, c)
				n.RemoveChild(c)
				continue
			case href == "" || strings.HasPrefix(href, "#"):
				// A mail has no anchors to jump to.
				e.normalise(c)
				unwrap(n, c)
				continue
			case !hasScheme(href):
				e.note("link %q is relative, so it leads nowhere from a mail; its text is kept without the link", href)
				e.normalise(c)
				unwrap(n, c)
				continue
			case !mailLink(href):
				e.noteDeadLink(href)
				e.normalise(c)
				unwrap(n, c)
				continue
			}
		}
		e.normalise(c)
	}
}

// mailLink reports whether a recipient can follow href. A //host address
// is not one: a mail has no scheme to lend it.
func mailLink(href string) bool { return mailSchemes[safehtml.Scheme(href)] }

// svgLabel names an inline SVG by its own title or aria-label.
func svgLabel(svg *nethtml.Node) string {
	name := strings.TrimSpace(getAttr(svg, "aria-label"))
	for c := svg.FirstChild; c != nil && name == ""; c = c.NextSibling {
		if c.Type == nethtml.ElementNode && c.Data == "title" {
			name = strings.TrimSpace(nodeText(c))
		}
	}
	if name == "" {
		return "[image]"
	}
	return "[image: " + name + "]"
}

// emailMissingAttr marks a placeholder normalise made, for style.
const emailMissingAttr = "data-vellum-email-missing"

// emailTaskAttr marks a task-list item between normalise and style. It
// never reaches the output: style replaces every attribute it knows.
const emailTaskAttr = "data-vellum-email-task"

// style puts the inline style on every element and removes the attributes
// a mail client ignores (class, id, role, data-*). inPre is set inside a
// code block, where <code> takes the block's look.
func (e *emailRenderer) style(n *nethtml.Node, inPre bool) {
	var next *nethtml.Node
	for c := n.FirstChild; c != nil; c = next {
		next = c.NextSibling
		if c.Type != nethtml.ElementNode {
			continue
		}
		if c.DataAtom == atom.Img {
			e.image(n, c)
			continue
		}
		task := hasAttr(c, emailTaskAttr)
		missing := hasAttr(c, emailMissingAttr)
		align := textAlign(getAttr(c, "style"))
		kept := c.Attr[:0]
		for _, a := range c.Attr {
			switch a.Key {
			case "class", "id", "style", "role", "title", "tabindex":
				continue
			}
			if strings.HasPrefix(a.Key, "data-") || strings.HasPrefix(a.Key, "aria-") {
				continue
			}
			kept = append(kept, a)
		}
		c.Attr = kept

		css := emailStyles[c.DataAtom]
		if missing {
			css = emailMissingStyle
		}
		switch c.DataAtom {
		case atom.Code:
			if inPre {
				css = "font-family:" + emailMono
			}
		case atom.Ul, atom.Ol:
			if n.DataAtom == atom.Li {
				css = "margin:4px 0 0;padding:0 0 0 28px"
			}
		case atom.Li:
			if task {
				css += ";list-style-type:none"
			}
		case atom.Th:
			if align == "" {
				align = "left" // clients centre header cells by default
			}
		case atom.Table:
			c.Attr = append(c.Attr,
				nethtml.Attribute{Key: "cellspacing", Val: "0"},
				nethtml.Attribute{Key: "cellpadding", Val: "0"})
		}
		if align != "" {
			css += ";text-align:" + align
		}
		if css = strings.TrimPrefix(css, ";"); css != "" {
			setStyle(c, css)
		}
		e.style(c, inPre || c.DataAtom == atom.Pre)
		if c.DataAtom == atom.Blockquote {
			// The quote's rule ends with its last line, not a margin below it.
			if last := lastElementChild(c); last != nil && last.DataAtom == atom.P {
				setStyle(last, getAttr(last, "style")+";margin-bottom:0")
			}
		}
	}
}

// image points a local image at an inline attachment, leaves a web image
// alone, and replaces anything a mail cannot show with its alt text.
func (e *emailRenderer) image(parent, img *nethtml.Node) {
	src := strings.TrimSpace(getAttr(img, "src"))
	alt := getAttr(img, "alt")
	missing := func(format string, args ...any) {
		e.note(format, args...)
		label := "[image]"
		if alt != "" {
			label = "[image: " + alt + "]"
		}
		span := elem(atom.Span, "span")
		setStyle(span, emailMissingStyle)
		span.AppendChild(textNode(label))
		parent.InsertBefore(span, img)
		parent.RemoveChild(img)
	}

	lower := strings.ToLower(src)
	switch {
	case src == "":
		missing("an image has no usable source (file: and cid: URLs are not read; use a path or an http(s) URL); its alt text is shown instead")
		return
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"):
		// The client fetches it (Gmail through its image proxy).
	case strings.HasPrefix(lower, "data:"):
		missing("a data: image is not shown by Gmail; save it to a file and reference the file; its alt text is shown instead")
		return
	default:
		cid, err := e.attach(src)
		if err != nil {
			missing("image %q: %v; its alt text is shown instead", src, err)
			return
		}
		src = "cid:" + cid
	}

	attrs := []nethtml.Attribute{{Key: "src", Val: src}, {Key: "alt", Val: alt}}
	for _, k := range []string{"width", "height"} {
		if v := getAttr(img, k); v != "" {
			attrs = append(attrs, nethtml.Attribute{Key: k, Val: v})
		}
	}
	img.Attr = append(attrs, nethtml.Attribute{Key: "style", Val: emailStyles[atom.Img]})
}

// attach records the image file src names and returns its Content-ID.
// The id is a hash of the bytes, so the same image is attached once and
// two renders of one document agree.
func (e *emailRenderer) attach(src string) (string, error) {
	p := src
	if u, err := url.PathUnescape(src); err == nil {
		p = u
	}
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) {
		if e.baseDir == "" {
			return "", fmt.Errorf("a relative path needs a source file to be relative to (use from.media file, or an absolute path)")
		}
		p = filepath.Join(e.baseDir, p)
	}
	p = filepath.Clean(p)
	if cid, ok := e.cids[p]; ok {
		return cid, nil
	}
	ext := strings.ToLower(filepath.Ext(p))
	ctype, ok := emailImageTypes[ext]
	if !ok {
		if ext == ".svg" {
			return "", fmt.Errorf("mail clients do not show SVG; convert it to PNG")
		}
		return "", fmt.Errorf("not a PNG, JPEG, GIF or WebP file")
	}
	f, err := os.Open(p)
	if err != nil {
		return "", fmt.Errorf("cannot read %s", p)
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a file", p)
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", fmt.Errorf("cannot read %s", p)
	}
	cid := "img-" + hex.EncodeToString(h.Sum(nil))[:16] + "@vellum"
	e.cids[p] = cid
	e.attachments = addAttachments(e.attachments, Attachment{
		CID: cid, Path: p, ContentType: ctype, Filename: filepath.Base(p),
	})
	return cid, nil
}

// addAttachments appends those of more whose Content-ID is new: the same
// bytes under another path are one MIME part.
func addAttachments(to []Attachment, more ...Attachment) []Attachment {
	for _, a := range more {
		if !slices.ContainsFunc(to, func(b Attachment) bool { return b.CID == a.CID }) {
			to = append(to, a)
		}
	}
	return to
}

// hasScheme reports whether href names its own destination (https:,
// mailto:, tel:, …) and not a place relative to the source file.
func hasScheme(href string) bool {
	return strings.HasPrefix(href, "//") || safehtml.Scheme(href) != ""
}

// textAlign returns the text-align value in a style attribute the
// sanitiser already reduced to that one property (GFM column alignment).
func textAlign(style string) string {
	for decl := range strings.SplitSeq(style, ";") {
		prop, val, ok := strings.Cut(decl, ":")
		if ok && strings.TrimSpace(prop) == "text-align" {
			return strings.TrimSpace(val)
		}
	}
	return ""
}

func elem(a atom.Atom, name string) *nethtml.Node {
	return &nethtml.Node{Type: nethtml.ElementNode, Data: name, DataAtom: a}
}

func textNode(s string) *nethtml.Node {
	return &nethtml.Node{Type: nethtml.TextNode, Data: s}
}

func getAttr(n *nethtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasAttr(n *nethtml.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return true
		}
	}
	return false
}

func setStyle(n *nethtml.Node, css string) {
	css = strings.TrimPrefix(css, ";")
	for i, a := range n.Attr {
		if a.Namespace == "" && a.Key == "style" {
			n.Attr[i].Val = css
			return
		}
	}
	n.Attr = append(n.Attr, nethtml.Attribute{Key: "style", Val: css})
}

func firstElementChild(n *nethtml.Node) *nethtml.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == nethtml.ElementNode {
			return c
		}
	}
	return nil
}

func lastElementChild(n *nethtml.Node) *nethtml.Node {
	for c := n.LastChild; c != nil; c = c.PrevSibling {
		if c.Type == nethtml.ElementNode {
			return c
		}
	}
	return nil
}

// unwrap replaces c in parent with c's children.
func unwrap(parent, c *nethtml.Node) {
	for k := c.FirstChild; k != nil; k = c.FirstChild {
		c.RemoveChild(k)
		parent.InsertBefore(k, c)
	}
	parent.RemoveChild(c)
}

// nodeText is the text inside n, markup dropped.
func nodeText(n *nethtml.Node) string {
	var b strings.Builder
	var walk func(*nethtml.Node)
	walk = func(n *nethtml.Node) {
		if n.Type == nethtml.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}
