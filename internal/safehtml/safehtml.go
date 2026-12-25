// Copyright 2026 Marcelo Cantos
// SPDX-License-Identifier: Apache-2.0

// Package safehtml removes active content from HTML that a document
// brought with it, so a page that shows the document in a browser cannot
// run anything the document's author wrote.
//
// Document is an allow-list: it parses the HTML the way a browser does,
// keeps only the elements, attributes, URL schemes and style properties
// listed here, and serialises the tree again. Everything else is dropped
// (elements that only make sense with their content, such as script,
// style and iframe) or unwrapped (any other unknown element: its children
// stay). The list follows what GitHub shows for a README: formatting,
// tables, lists, images, links, details/summary.
//
// A document's own <svg> is the exception to the element list: a drawing
// stays a drawing, with its text, links and labels. Its attributes are an
// allow-list (see cleanSVGAttrs). A <style> element is dropped — in HTML
// it applies to the whole page — and style= is the same text-align list
// as the rest of the document.
//
// Rendered is for markup that vellum's own renderers produce from
// document text (KaTeX HTML, Mermaid SVG). It strips script, event
// handlers and javascript: URLs. Renderer stylesheets accept flat
// drawing rules scoped to their SVG, with an allow-list of declarations.
package safehtml

import (
	"bytes"
	"math"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/marcelocantos/vellum/internal/rasterfit"
)

// dropWithContent are elements removed together with everything inside
// them: their content is code, a separate document, or form state, never
// prose a reader should still see.
var dropWithContent = map[atom.Atom]bool{
	atom.Script: true, atom.Style: true, atom.Template: true,
	atom.Iframe: true, atom.Frame: true, atom.Frameset: true,
	atom.Object: true, atom.Embed: true, atom.Applet: true, atom.Param: true,
	atom.Noscript: true, atom.Noembed: true, atom.Noframes: true,
	atom.Math: true,
	atom.Head: true, atom.Title: true, atom.Meta: true, atom.Link: true, atom.Base: true,
	atom.Textarea: true, atom.Select: true, atom.Option: true, atom.Optgroup: true,
	atom.Datalist: true, atom.Xmp: true, atom.Plaintext: true,
	atom.Audio: true, atom.Video: true, atom.Source: true, atom.Track: true,
	atom.Canvas: true, atom.Picture: true, atom.Dialog: true,
}

// allowedElements may stay. Any element in neither map is unwrapped.
var allowedElements = map[atom.Atom]bool{
	atom.A: true, atom.Abbr: true, atom.B: true, atom.Bdi: true, atom.Bdo: true,
	atom.Blockquote: true, atom.Br: true, atom.Caption: true, atom.Cite: true,
	atom.Code: true, atom.Col: true, atom.Colgroup: true, atom.Dd: true,
	atom.Del: true, atom.Details: true, atom.Dfn: true, atom.Div: true,
	atom.Dl: true, atom.Dt: true, atom.Em: true, atom.Figcaption: true,
	atom.Figure: true, atom.H1: true, atom.H2: true, atom.H3: true,
	atom.H4: true, atom.H5: true, atom.H6: true, atom.Hr: true, atom.I: true,
	atom.Img: true, atom.Input: true, atom.Ins: true, atom.Kbd: true,
	atom.Li: true, atom.Mark: true, atom.Ol: true, atom.P: true, atom.Pre: true,
	atom.Q: true, atom.Rp: true, atom.Rt: true, atom.Ruby: true, atom.S: true,
	atom.Samp: true, atom.Small: true, atom.Span: true, atom.Strike: true,
	atom.Strong: true, atom.Sub: true, atom.Summary: true, atom.Sup: true,
	atom.Table: true, atom.Tbody: true, atom.Td: true, atom.Tfoot: true,
	atom.Th: true, atom.Thead: true, atom.Time: true, atom.Tr: true,
	atom.Tt: true, atom.U: true, atom.Ul: true, atom.Var: true, atom.Wbr: true,
}

// globalAttrs may appear on any allowed element. The data- attributes are
// the ones vellum's renderer emits for the viewer (source lines, task
// identity). Only renderer-marked elements may name task controls.
var globalAttrs = map[string]bool{
	"id": true, "class": true, "title": true, "lang": true, "dir": true,
	"align": true, "role": true, "style": true,
	"aria-label": true, "aria-hidden": true, "aria-describedby": true, "aria-labelledby": true,
	"data-source-line": true, "data-source-end": true,
	"data-task-index": true, "data-task-line": true,
}

var elementAttrs = map[atom.Atom]map[string]bool{
	atom.A: {"href": true, "name": true, "hreflang": true},
	atom.Img: {
		"src": true, "alt": true, "width": true, "height": true,
		// NoteImage replaces any document-supplied values before cleanAttrs.
		rasterfit.DensityAttr: true, rasterfit.AuthorSizedAttr: true,
	},
	atom.Ol:         {"start": true, "type": true, "reversed": true},
	atom.Ul:         {"type": true},
	atom.Li:         {"value": true},
	atom.Td:         {"colspan": true, "rowspan": true, "valign": true, "headers": true, "abbr": true},
	atom.Th:         {"colspan": true, "rowspan": true, "valign": true, "headers": true, "abbr": true, "scope": true},
	atom.Col:        {"span": true, "width": true},
	atom.Colgroup:   {"span": true, "width": true},
	atom.Table:      {"summary": true, "width": true, "border": true, "cellpadding": true, "cellspacing": true},
	atom.Details:    {"open": true},
	atom.Time:       {"datetime": true},
	atom.Blockquote: {"cite": true},
	atom.Q:          {"cite": true},
	atom.Del:        {"cite": true, "datetime": true},
	atom.Ins:        {"cite": true, "datetime": true},
	atom.Input:      {"type": true, "checked": true, "disabled": true},
}

// Schemes a URL attribute may name. A URL with no scheme (relative, or
// only a #fragment) is always allowed.
var (
	linkSchemes  = map[string]bool{"http": true, "https": true, "mailto": true, "tel": true, "file": true}
	imageSchemes = map[string]bool{"http": true, "https": true}
	citeSchemes  = map[string]bool{"http": true, "https": true}
)

// dataImageTypes are the image types a data: URL may carry in <img src>.
// An image is never a document: SVG loaded through <img> does not run
// script.
var dataImageTypes = map[string]bool{
	"image/png": true, "image/gif": true, "image/jpeg": true, "image/jpg": true,
	"image/webp": true, "image/avif": true, "image/bmp": true, "image/svg+xml": true,
}

// reservedClassPrefix marks classes the viewer's own chrome and
// placeholders use. A document may not claim them: they would let it
// dress its content up as the viewer's controls.
const reservedClassPrefix = "vellum-"

var bodyContext = &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}

// TaskProofAttr carries a per-render value on the renderer's task controls.
// It is consumed by DocumentWithTasks and never appears in the final HTML.
const TaskProofAttr = "data-vellum-task-proof"

// Document returns body (the HTML rendered for one Markdown document)
// with everything not on the allow-list removed.
func Document(body string) string {
	return DocumentWithTasks(body, "")
}

// DocumentWithTasks retains task identity only on elements marked by
// the renderer with the given proof.
func DocumentWithTasks(body, proof string) string {
	nodes, err := html.ParseFragment(strings.NewReader(body), bodyContext)
	if err != nil {
		// The reader is a string; parsing does not fail. Should it ever,
		// show the source as text rather than risk passing markup through.
		return html.EscapeString(body)
	}
	var b bytes.Buffer
	for _, n := range nodes {
		for _, kept := range cleanDocumentNode(n, proof) {
			_ = html.Render(&b, kept)
		}
	}
	return b.String()
}

// cleanDocumentNode returns what replaces n in its parent: n itself
// (cleaned), n's cleaned children (unwrapped), or nothing (dropped). n is
// detached from its parent first.
func cleanDocumentNode(n *html.Node, proof string) []*html.Node {
	if n.Parent != nil {
		n.Parent.RemoveChild(n)
	}
	switch n.Type {
	case html.TextNode:
		return []*html.Node{n}
	case html.CommentNode:
		// A document comment is not part of the page. The serialiser
		// leaves "<" intact, so a later rewrite of the text can close
		// the comment early and the rest becomes live markup. The only
		// comments that stay are the ones the pipeline substitutes
		// after this step.
		if pipelineComment(n.Data) {
			return []*html.Node{n}
		}
		return nil
	case html.ElementNode:
	default:
		return nil
	}
	if n.Namespace == svgNamespace && n.Data == svgRoot {
		return stableSVG(n)
	}
	// Other foreign content (MathML, or an SVG element with no <svg>
	// around it) is not allowed.
	if n.Namespace != "" || dropWithContent[n.DataAtom] {
		return nil
	}
	children := cleanChildren(n, proof)
	if !allowedElements[n.DataAtom] {
		return children
	}
	if n.DataAtom == atom.Input && !isCheckbox(n) {
		return nil
	}
	if proof != "" {
		marked := false
		for _, a := range n.Attr {
			if a.Namespace == "" && a.Key == TaskProofAttr && a.Val == proof {
				marked = true
				break
			}
		}
		if !marked {
			n.Attr = slices.DeleteFunc(n.Attr, func(a html.Attribute) bool {
				return a.Key == "data-task-index" || a.Key == "data-task-line"
			})
		}
	}
	// Capture the hints before cleanAttrs drops srcset and sizing styles.
	if n.DataAtom == atom.Img {
		rasterfit.NoteImage(n)
	}
	n.Attr = cleanAttrs(n.DataAtom, n.Attr, true)
	for _, c := range children {
		n.AppendChild(c)
	}
	return []*html.Node{n}
}

func cleanChildren(n *html.Node, proof string) []*html.Node {
	var kids []*html.Node
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		kids = append(kids, cleanDocumentNode(c, proof)...)
		c = next
	}
	return kids
}

// pipelineComment reports a comment the convert pipeline still has to
// read: a math or Mermaid placeholder (<!--MATH:N--> / <!--MERMAID:N-->,
// with the newlines that keep later source lines put), or a TOC hint.
// Anything else a document wrote is dropped.
func pipelineComment(data string) bool {
	if strings.Trim(data, " \t\n\r\f") == "vellum:toc" {
		return true
	}
	kind, rest, ok := strings.Cut(data, ":")
	if !ok || (kind != "MATH" && kind != "MERMAID") {
		return false
	}
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i == 0 {
		return false
	}
	for _, r := range rest[i:] {
		if r != '\n' {
			return false
		}
	}
	return true
}

func isCheckbox(n *html.Node) bool {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == "type" {
			return strings.EqualFold(strings.TrimSpace(a.Val), "checkbox")
		}
	}
	return false
}

func cleanAttrs(el atom.Atom, attrs []html.Attribute, allowImageHints bool) []html.Attribute {
	out := attrs[:0]
	for _, a := range attrs {
		if a.Namespace != "" {
			continue
		}
		key := strings.ToLower(a.Key)
		if isVellumData(key) && !(allowImageHints && el == atom.Img && (key == rasterfit.DensityAttr || key == rasterfit.AuthorSizedAttr)) {
			continue
		}
		if key == "id" && reservedID(a.Val) {
			continue
		}
		if !globalAttrs[key] && !elementAttrs[el][key] {
			continue
		}
		switch key {
		case "href":
			if !safeURL(a.Val, linkSchemes, false) {
				continue
			}
		case "src":
			if !safeURL(a.Val, imageSchemes, true) {
				continue
			}
		case "cite":
			if !safeURL(a.Val, citeSchemes, false) {
				continue
			}
		case "style":
			a.Val = cleanStyle(a.Val)
			if a.Val == "" {
				continue
			}
		case rasterfit.DensityAttr:
			d, err := strconv.ParseFloat(strings.TrimSpace(a.Val), 64)
			if err != nil || math.IsNaN(d) || math.IsInf(d, 0) || d < 1 || d > 8 {
				continue
			}
			a.Val = strconv.FormatFloat(d, 'f', -1, 64)
		case rasterfit.AuthorSizedAttr:
			if strings.TrimSpace(a.Val) != "" {
				continue
			}
			a.Val = ""
		case "class":
			a.Val = cleanClass(a.Val)
			if a.Val == "" {
				continue
			}
		case "id":
			if reservedID(a.Val) {
				continue
			}
		case "type":
			if el == atom.Input {
				a.Val = "checkbox"
			}
		}
		a.Key = key
		out = append(out, a)
	}
	return out
}

// safeURL reports whether raw, read the way a browser reads a URL, has no
// scheme or one in allowed. dataImages also admits data: URLs of the
// image types in dataImageTypes.
// normalizeURL is how a browser reads a URL before the scheme: it strips
// leading and trailing C0 controls and spaces, and removes tab and newline
// anywhere, so "java\tscript:" is a scheme.
func normalizeURL(raw string) string {
	s := strings.TrimFunc(raw, func(r rune) bool { return r <= ' ' })
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, s)
}

// splitScheme cuts a URL at the colon that ends its scheme, if it has one.
func splitScheme(raw string) (scheme, rest string, ok bool) {
	s := normalizeURL(raw)
	end := strings.IndexAny(s, ":/?#")
	if end < 0 || s[end] != ':' {
		return "", "", false
	}
	return strings.ToLower(s[:end]), s[end+1:], true
}

// Scheme is the scheme of raw as a browser reads it, in lower case, and ""
// for a relative reference. It answers for addresses url.Parse rejects.
func Scheme(raw string) string {
	scheme, _, _ := splitScheme(raw)
	return scheme
}

// LinkAllowed reports whether Document keeps a link to raw.
func LinkAllowed(raw string) bool { return safeURL(raw, linkSchemes, false) }

func safeURL(raw string, allowed map[string]bool, dataImages bool) bool {
	scheme, rest, ok := splitScheme(raw)
	if !ok {
		return true // relative reference: no scheme
	}
	// Anything before the first colon makes the URL absolute or
	// unreadable; either way only a listed scheme passes.
	if allowed[scheme] {
		return true
	}
	if dataImages && scheme == "data" {
		mediaType := rest
		if i := strings.IndexAny(mediaType, ";,"); i >= 0 {
			mediaType = mediaType[:i]
		}
		return dataImageTypes[strings.ToLower(strings.TrimSpace(mediaType))]
	}
	return false
}

// cleanStyle keeps the declarations a document's tables need (text-align,
// which Markdown table alignment renders as) and drops the rest: style is
// how a document would position content over the viewer's own controls.
func cleanStyle(style string) string {
	var kept []string
	for decl := range strings.SplitSeq(style, ";") {
		prop, val, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		prop = strings.ToLower(strings.TrimSpace(prop))
		val = strings.ToLower(strings.TrimSpace(val))
		if prop != "text-align" {
			continue
		}
		switch val {
		case "left", "right", "center", "justify", "start", "end":
			kept = append(kept, prop+":"+val)
		}
	}
	return strings.Join(kept, ";")
}

func reservedID(id string) bool {
	for tok := range strings.FieldsSeq(id) {
		if strings.HasPrefix(strings.ToLower(tok), reservedClassPrefix) {
			return true
		}
	}
	return false
}

// isVellumData reports the viewer's own data attributes. A document that
// brings one would be treated as a control (data-vellum) or as a value
// the viewer computed (data-vellum-*).
func isVellumData(key string) bool {
	k := strings.ToLower(key)
	return k == "data-vellum" || strings.HasPrefix(k, "data-vellum-")
}

func cleanClass(class string) string {
	var kept []string
	for c := range strings.FieldsSeq(class) {
		if strings.HasPrefix(strings.ToLower(c), reservedClassPrefix) {
			continue
		}
		kept = append(kept, c)
	}
	return strings.Join(kept, " ")
}

const (
	// svgNamespace is how the parser marks an element in the SVG namespace.
	svgNamespace = "svg"
	svgRoot      = "svg"
)

// svgDrop are elements removed from a document's SVG with their content,
// in either namespace: they run script, load another document, or take
// input. Animation stays (see animatesLink).
var svgDrop = map[string]bool{
	"script": true, "iframe": true, "frame": true, "frameset": true,
	"object": true, "embed": true, "applet": true, "base": true,
	"meta": true, "link": true, "form": true, "portal": true,
	"handler": true, "listener": true, "discard": true,
	"input": true, "button": true, "select": true, "textarea": true,
	"math": true, "template": true, "noscript": true,
	"style": true,
}

// svgAnimation are the elements that change an attribute over time.
var svgAnimation = map[string]bool{
	"animate": true, "set": true, "animatemotion": true,
	"animatetransform": true, "animatecolor": true,
}

// svgDropAttrs are attributes with no use in a drawing that change where
// a link opens or what a script finds by name.
var svgDropAttrs = map[string]bool{
	"target": true, "name": true, "srcdoc": true, "http-equiv": true, "formtarget": true,
}

// animatesLink reports whether n, an animation element, rewrites an
// attribute the allow-list has already checked: a link's destination, or
// target, class, style, id, or a viewer control.
func animatesLink(n *html.Node) bool {
	for _, a := range n.Attr {
		if !strings.EqualFold(a.Key, "attributeName") {
			continue
		}
		name := strings.ToLower(strings.TrimSpace(a.Val))
		name = strings.TrimPrefix(name, "xlink:")
		switch name {
		case "href", "src", "srcset", "target", "class", "style", "id", "ping":
			return true
		}
		if strings.HasPrefix(name, "on") || strings.HasPrefix(name, "data-vellum") || strings.HasSuffix(name, ":href") {
			return true
		}
	}
	return false
}

// stableSVG cleans a document's <svg> and returns what replaces it. The
// cleaned markup is parsed and cleaned a second time: if that changes it,
// a browser may read it differently from how it was checked, and the
// drawing is dropped whole.
func stableSVG(n *html.Node) []*html.Node {
	first := renderNodes(cleanSVGNode(n))
	nodes, err := html.ParseFragment(strings.NewReader(first), bodyContext)
	if err != nil {
		return nil
	}
	var again []*html.Node
	for _, m := range nodes {
		if m.Type != html.ElementNode || m.Namespace != svgNamespace || m.Data != svgRoot {
			return nil
		}
		again = append(again, cleanSVGNode(m)...)
	}
	if renderNodes(again) != first {
		return nil
	}
	return again
}

func renderNodes(nodes []*html.Node) string {
	var b bytes.Buffer
	for _, n := range nodes {
		_ = html.Render(&b, n)
	}
	return b.String()
}

// cleanSVGNode is cleanDocumentNode for a node of a document's <svg>,
// the root included. SVG elements stay unless they are in svgDrop, and
// their attributes are an allow-list. HTML inside a foreignObject keeps
// the elements a document may use anywhere and the same attribute list
// as the rest of the document. Comments go: nothing in the page reads
// them here.
func cleanSVGNode(n *html.Node) []*html.Node {
	if n.Parent != nil {
		n.Parent.RemoveChild(n)
	}
	switch n.Type {
	case html.TextNode:
		return []*html.Node{n}
	case html.ElementNode:
	default:
		return nil
	}
	name := strings.ToLower(n.Data)
	switch n.Namespace {
	case svgNamespace:
		if svgDrop[name] || (svgAnimation[name] && animatesLink(n)) {
			return nil
		}
	case "":
		if svgDrop[name] || dropWithContent[n.DataAtom] {
			return nil
		}
	default:
		return nil
	}
	var kids []*html.Node
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		kids = append(kids, cleanSVGNode(c)...)
		c = next
	}
	if n.Namespace == "" && !allowedElements[n.DataAtom] {
		return kids
	}
	if n.Namespace == "" {
		xmlns := xhtmlNamespace(n.Attr)
		n.Attr = append(cleanAttrs(n.DataAtom, n.Attr, false), xmlns...)
	} else {
		n.Attr = cleanSVGAttrs(n)
	}
	for _, c := range kids {
		n.AppendChild(c)
	}
	return []*html.Node{n}
}

// svgAttrs are the attributes a drawing may carry. Anything else — event
// handlers, viewer controls, ping, srcset, a link target — is dropped.
var svgAttrs = map[string]bool{
	"id": true, "class": true, "style": true, "lang": true, "title": true, "role": true,
	"aria-label": true, "aria-hidden": true, "aria-describedby": true, "aria-labelledby": true,
	"viewbox": true, "preserveaspectratio": true,
	"width": true, "height": true, "x": true, "y": true,
	"x1": true, "y1": true, "x2": true, "y2": true,
	"cx": true, "cy": true, "r": true, "rx": true, "ry": true,
	"dx": true, "dy": true, "d": true, "points": true, "pathlength": true,
	"transform": true,
	"fill":      true, "stroke": true, "stroke-width": true, "stroke-linecap": true,
	"stroke-linejoin": true, "stroke-dasharray": true, "stroke-dashoffset": true,
	"stroke-miterlimit": true, "stroke-opacity": true, "fill-opacity": true,
	"fill-rule": true, "clip-rule": true, "opacity": true, "color": true,
	"visibility": true, "display": true,
	"offset": true, "stop-color": true, "stop-opacity": true,
	"gradientunits": true, "gradienttransform": true, "spreadmethod": true,
	"markerwidth": true, "markerheight": true, "markerunits": true,
	"refx": true, "refy": true, "orient": true,
	"marker-end": true, "marker-start": true, "marker-mid": true,
	"clip-path": true, "clippathunits": true,
	"font-size": true, "font-family": true, "font-weight": true, "font-style": true,
	"text-anchor": true, "dominant-baseline": true, "letter-spacing": true,
	"lengthadjust": true, "textlength": true,
	"attributename": true, "attributetype": true, "from": true, "to": true,
	"values": true, "dur": true, "repeatcount": true, "repeatdur": true,
	"begin": true, "end": true, "calcmode": true, "keytimes": true,
	"keysplines": true, "additive": true, "accumulate": true, "by": true,
	"type": true, "restart": true,
}

func xhtmlNamespace(attrs []html.Attribute) []html.Attribute {
	var out []html.Attribute
	for _, a := range attrs {
		if a.Namespace == "" && strings.EqualFold(a.Key, "xmlns") && a.Val == "http://www.w3.org/1999/xhtml" {
			out = append(out, a)
		}
	}
	return out
}

// fragmentOnly reports a same-document fragment (#id), not a path or a URL.
func fragmentOnly(raw string) bool {
	s := normalizeURL(raw)
	return strings.HasPrefix(s, "#") && !strings.ContainsAny(s[1:], ":/?\\")
}

// svgImageURL is an image reference that is not itself a document.
// data:image/svg+xml is allowed on <img> (it does not run there) and
// refused on an SVG <image>, which can.
func svgImageURL(raw string) bool {
	if !safeURL(raw, imageSchemes, true) {
		return false
	}
	s := strings.ToLower(normalizeURL(raw))
	return !strings.HasPrefix(s, "data:") || !strings.Contains(s, "svg")
}

// svgRefOK is the URL check for href / xlink:href on one SVG element.
func svgRefOK(el, val string) bool {
	switch el {
	case "a":
		return safeURL(val, linkSchemes, false)
	case "image":
		return svgImageURL(val)
	default:
		return fragmentOnly(val)
	}
}

func allowXMLNS(a html.Attribute) bool {
	if a.Namespace != "xmlns" && !strings.EqualFold(a.Key, "xmlns") {
		return false
	}
	switch a.Val {
	case "http://www.w3.org/2000/svg", "http://www.w3.org/1999/xlink":
		return true
	default:
		return a.Namespace == "xmlns" && (a.Val == "http://www.w3.org/2000/svg" || a.Val == "http://www.w3.org/1999/xlink")
	}
}

func cleanSVGAttrs(n *html.Node) []html.Attribute {
	el := strings.ToLower(n.Data)
	paintAnimation := false
	if svgAnimation[el] {
		for _, a := range n.Attr {
			if strings.EqualFold(a.Key, "attributeName") {
				paintAnimation = svgPaintAttrs[strings.ToLower(strings.TrimSpace(a.Val))]
				break
			}
		}
	}
	out := n.Attr[:0]
	for _, a := range n.Attr {
		if allowXMLNS(a) {
			out = append(out, a)
			continue
		}
		if a.Namespace != "" && a.Namespace != "xlink" {
			continue
		}
		key := strings.ToLower(a.Key)
		// Inline drawings and their HTML labels cannot claim viewer markers.
		if isVellumData(key) || strings.HasPrefix(key, "on") || svgDropAttrs[key] {
			continue
		}
		if key == "href" {
			if !svgRefOK(el, a.Val) {
				continue
			}
			out = append(out, a)
			continue
		}
		if !svgAttrs[key] {
			continue
		}
		switch key {
		case "style":
			a.Val = cleanStyle(a.Val)
			if a.Val == "" {
				continue
			}
		case "class":
			a.Val = cleanClass(a.Val)
			if a.Val == "" {
				continue
			}
		case "id":
			if reservedID(a.Val) {
				continue
			}
		case "from", "to", "by", "values":
			if paintAnimation {
				values := strings.Split(a.Val, ";")
				for i, value := range values {
					values[i] = paintValue(value)
					if values[i] == "" {
						return nil
					}
				}
				a.Val = strings.Join(values, ";")
			}
		default:
			if svgPaintAttrs[key] {
				a.Val = paintValue(a.Val)
				if a.Val == "" {
					continue
				}
			}
		}
		out = append(out, a)
	}
	return out
}

// renderedDrop are elements stripped from renderer output wherever they
// appear, in any namespace: they run script, load another document, or
// (the SVG animation elements) can rewrite an attribute such as href
// after the scrub has looked at it.
var renderedDrop = map[string]bool{
	"script": true, "iframe": true, "frame": true, "frameset": true,
	"object": true, "embed": true, "applet": true, "base": true,
	"meta": true, "link": true, "form": true, "portal": true,
	"handler": true, "listener": true,
	"animate": true, "set": true, "animatemotion": true,
	"animatetransform": true, "animatecolor": true, "discard": true,
	"noscript": true, "math": true, "template": true,
	"input": true, "button": true, "select": true, "textarea": true,
	"xmp": true, "plaintext": true, "noembed": true, "noframes": true,
}

// renderedURLAttrs are attributes that a browser dereferences as a URL.
var renderedURLAttrs = map[string]bool{
	"href": true, "src": true, "action": true, "formaction": true,
	"data": true, "background": true, "poster": true, "codebase": true,
	"srcset": true, "lowsrc": true, "dynsrc": true, "ping": true,
}

// Rendered returns fragment (HTML or SVG from one of vellum's renderers)
// without script elements, event handlers, or URLs outside http, https,
// mailto, fragment-only references and data: images.
func Rendered(fragment string) string {
	// These elements parse differently with scripting on than the Go
	// parser does. Escaping the fragment keeps that difference from
	// turning the text into live elements. KaTeX and Mermaid do not emit
	// them.
	lower := strings.ToLower(fragment)
	for _, tag := range []string{"<noscript", "<math", "<xmp", "<plaintext", "<noembed", "<noframes"} {
		if strings.Contains(lower, tag) {
			return html.EscapeString(fragment)
		}
	}
	out := renderScrubbed(fragment)
	if out == "" {
		return ""
	}
	// A second parse must not reveal elements the first check did not
	// see. When it does, the fragment is not the renderer's markup.
	if renderScrubbed(out) != out {
		return html.EscapeString(fragment)
	}
	return out
}

func renderScrubbed(fragment string) string {
	nodes, err := html.ParseFragment(strings.NewReader(fragment), bodyContext)
	if err != nil {
		return html.EscapeString(fragment)
	}
	var b bytes.Buffer
	for _, n := range nodes {
		if scrubRendered(n, false) {
			_ = html.Render(&b, n)
		}
	}
	return b.String()
}

// scrubRendered cleans n in place and reports whether n itself stays.
func scrubRendered(n *html.Node, math bool) bool {
	switch n.Type {
	case html.ElementNode:
	case html.TextNode:
		return true
	default:
		return false
	}
	if renderedDrop[strings.ToLower(n.Data)] {
		return false
	}
	out := n.Attr[:0]
	el := strings.ToLower(n.Data)
	if el == "style" {
		return scrubDiagramStyle(n)
	}
	if n.Parent == nil && n.Namespace == "" && el == "span" {
		for _, a := range n.Attr {
			if a.Namespace == "" && a.Key == "class" {
				classes := strings.Fields(a.Val)
				math = slices.Contains(classes, "katex") || slices.Contains(classes, "katex-display")
				break
			}
		}
	}
	for _, a := range n.Attr {
		key := strings.ToLower(a.Key)
		if strings.HasPrefix(key, "on") || isVellumData(key) || key == "ping" || key == "target" || key == "formtarget" {
			continue
		}
		if key == "id" && reservedID(a.Val) {
			continue
		}
		if key == "class" {
			a.Val = cleanClass(a.Val)
			if a.Val == "" {
				continue
			}
		}
		if key == "style" {
			a.Val = fragmentInlineStyle(a.Val, math)
			if a.Val == "" {
				continue
			}
		}
		if n.Namespace == svgNamespace && svgPaintAttrs[key] {
			a.Val = paintValue(a.Val)
			if a.Val == "" {
				continue
			}
		}
		if renderedURLAttrs[key] && !renderedURL(el, key, a.Val) {
			continue
		}
		out = append(out, a)
	}
	n.Attr = out
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if !scrubRendered(c, math) {
			n.RemoveChild(c)
		}
		c = next
	}
	return true
}

func scrubDiagramStyle(n *html.Node) bool {
	svg := n.Parent
	if n.Namespace != svgNamespace || svg == nil || svg.Namespace != svgNamespace || svg.Data != svgRoot {
		return false
	}
	var id string
	for _, attr := range svg.Attr {
		if attr.Namespace == "" && attr.Key == "id" {
			id = attr.Val
			break
		}
	}
	var source strings.Builder
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == html.TextNode {
			source.WriteString(child.Data)
		}
	}
	sheet := diagramStyles(source.String(), id)
	if sheet == "" {
		return false
	}
	n.Attr = nil
	for n.FirstChild != nil {
		n.RemoveChild(n.FirstChild)
	}
	n.AppendChild(&html.Node{Type: html.TextNode, Data: sheet})
	return true
}

// renderedURL reports whether val is safe as key on an element named el
// in renderer output. Each URL in a list attribute is checked; <use> may
// only point at a fragment of the same drawing, and a link may not be a
// data: document.
func renderedURL(el, key, val string) bool {
	if key == "href" || strings.HasSuffix(key, ":href") {
		switch el {
		case "use":
			return fragmentOnly(val)
		case "a":
			return safeURL(val, linkSchemes, false)
		case "image":
			return svgImageURL(val)
		}
	}
	switch key {
	case "srcset":
		for part := range strings.SplitSeq(val, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			u, _, _ := strings.Cut(part, " ")
			if !safeURL(u, imageSchemes, true) {
				return false
			}
		}
		return true
	case "ping":
		for part := range strings.FieldsSeq(val) {
			if !safeURL(part, linkSchemes, false) {
				return false
			}
		}
		return true
	default:
		return safeURL(val, linkSchemes, true)
	}
}
